package captaincode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// openShellAttachedEnvKeys are the settings attached.py reads, on top of
// openShellEnvKeys. The MCP token never passes here: only the path of the
// file that holds it, which attached.py reads and sends to the worker on
// stdin.
var openShellAttachedEnvKeys = []string{"CAPTAIN_OPENSHELL_PROFILE", "CAPTAIN_OPENSHELL_IMAGE",
	"CAPTAIN_OPENSHELL_PROVIDER", "CAPTAIN_OPENSHELL_POLICY", "CAPTAIN_OPENSHELL_MCP_URL",
	"CAPTAIN_OPENSHELL_MCP_TOOLS", "CAPTAIN_OPENSHELL_MCP_TOKEN_FILE", "CAPTAIN_OPENSHELL_DEMO_WAIVER",
	"CAPTAIN_OPENSHELL_SHIELD_AUDIT"}

// OpenShellAttached reports whether /openshell answers on an existing
// OpenShell gateway with an MCP server (attached.py) instead of running the
// pilot's edit task.
func OpenShellAttached() bool {
	return os.Getenv("CAPTAIN_OPENSHELL_ATTACH") == "1"
}

type openShellAttachedReport struct {
	Verdict   string          `json:"verdict"`
	Error     string          `json:"error"`
	Cleanup   string          `json:"cleanup"`
	Sandbox   string          `json:"sandbox"`
	Profile   string          `json:"profile"`
	MCPURL    string          `json:"mcp_url"`
	Waiver    string          `json:"waiver"`
	Seconds   float64         `json:"seconds"`
	TimedOut  bool            `json:"timed_out"`
	Checked   bool            `json:"policy_checked"`
	TokenRead bool            `json:"token_readable_by_agent"`
	Shield    *attachedShield `json:"shield"`
	Worker    *struct {
		Usage struct {
			Steps     int            `json:"steps"`
			ToolCalls map[string]int `json:"tool_calls"`
			CostUSD   float64        `json:"cost_usd"`
		} `json:"usage"`
	} `json:"worker"`
}

// attachedShield is attached.py's account of the sandbox's rows in Shield's
// audit. ChargedUSD is what priced responses cost, by source: "provider" for
// the provider's usage.cost, "list_price" for Shield's price of an Anthropic
// reply's token counts. CommittedUSD is what a capped Shield holds against its
// cap, kept reservations included: an upper bound, not a bill. It is nil when
// Shield has no cap.
type attachedShield struct {
	Requests        int                `json:"requests"`
	Refused         int                `json:"refused"`
	PricedResponses int                `json:"priced_responses"`
	ChargedUSD      float64            `json:"charged_usd"`
	ChargedBySource map[string]float64 `json:"charged_by_source"`
	CommittedUSD    *float64           `json:"committed_usd"`
}

// cost puts the Shield account on res the way the pilot's runner does: the
// charge is the bill only when every forwarded request was priced; otherwise
// a capped Shield's commitment is charged as an estimate, and an uncapped one
// leaves the cost unknown.
func (s *attachedShield) cost(res *Result) {
	switch {
	case s == nil || !s.valid():
	case s.Requests > 0 && s.PricedResponses == s.Requests:
		res.CostUSD = s.ChargedUSD
		res.CostSource = "shield:" + strings.Join(slices.Sorted(maps.Keys(s.ChargedBySource)), "+")
	case s.CommittedUSD != nil && *s.CommittedUSD > 0:
		res.CostCommitted = *s.CommittedUSD
	}
}

// valid reports whether the account holds only what attached.py writes:
// the two sources Shield prices by, amounts of 0 or more and under 1000, as
// response.py accepts, and a total that is the sum of its sources. attached.json comes from the pilot checkout, and a
// price source reaches the ledger, so anything else leaves the cost unknown.
func (s *attachedShield) valid() bool {
	amount := func(usd float64) bool { return usd >= 0 && usd < 1000 }
	if s.Requests < 0 || s.Refused < 0 || s.PricedResponses < 0 || s.PricedResponses > s.Requests || !amount(s.ChargedUSD) {
		return false
	}
	var sum float64
	for source, usd := range s.ChargedBySource {
		if (source != "provider" && source != "list_price") || !amount(usd) {
			return false
		}
		sum += usd
	}
	// attached.py rounds the total and each source to a micro-dollar.
	if math.Abs(sum-s.ChargedUSD) > 1e-6*float64(len(s.ChargedBySource)+1) {
		return false
	}
	return s.CommittedUSD == nil || amount(*s.CommittedUSD)
}

func (s *attachedShield) summary() string {
	if !s.valid() {
		return "Shield: the Shield account in attached.json is not valid, so the cost is unknown"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Shield: %d model requests, %d refused, %d priced: $%.4f charged", s.Requests, s.Refused, s.PricedResponses, s.ChargedUSD)
	sources := slices.Sorted(maps.Keys(s.ChargedBySource))
	if len(sources) == 1 {
		fmt.Fprintf(&b, " (%s)", sources[0])
	} else if len(sources) > 1 {
		parts := make([]string, len(sources))
		for i, source := range sources {
			parts[i] = fmt.Sprintf("%s $%.4f", source, s.ChargedBySource[source])
		}
		fmt.Fprintf(&b, " (%s)", strings.Join(parts, ", "))
	}
	if unpriced := s.Requests - s.PricedResponses; unpriced > 0 {
		fmt.Fprintf(&b, "; %d unpriced", unpriced)
	}
	if s.CommittedUSD != nil {
		fmt.Fprintf(&b, "; $%.4f committed against its cap", *s.CommittedUSD)
	}
	return b.String()
}

// SandboxLeftError names a sandbox the gateway did not confirm deleted. The
// worker in it can read the MCP token, so this reaches the user however the
// run ended.
type SandboxLeftError struct{ Sandbox, Record string }

func (e *SandboxLeftError) Error() string {
	return fmt.Sprintf("openshell: sandbox %s was not confirmed deleted and may still be running; record %s", e.Sandbox, e.Record)
}

// WithSandboxLeft is cause, plus the sandbox err names when it names one. A
// caller that replaces a stopped run's error would otherwise drop the name.
func WithSandboxLeft(cause, err error) error {
	var left *SandboxLeftError
	if errors.As(err, &left) {
		return errors.Join(left, cause)
	}
	return cause
}

// runAttachedOpenShell answers one /openshell turn with attached.py. It
// lands nothing: the answer is text, so the result is AnswerOnly and carries
// no export.
func runAttachedOpenShell(ctx context.Context, task string, steer *Steer) (Result, error) {
	ctx, stopped, detach := interruptible(ctx, steer, LegOpenShell)
	defer detach()
	pilot := strings.TrimSpace(os.Getenv("CAPTAIN_OPENSHELL_PILOT"))
	if pilot == "" {
		return openShellRefused(errors.New("openshell: set CAPTAIN_OPENSHELL_PILOT to the examples/openshell-pilot directory of a Captain checkout you trust"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return openShellRefused(err)
	}
	base := filepath.Join(home, ".captaincode", "openshell")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return openShellRefused(err)
	}
	state, err := os.MkdirTemp(base, time.Now().UTC().Format("20060102T150405Z")+"-attached-")
	if err != nil {
		return openShellRefused(err)
	}
	prompt := filepath.Join(state, "prompt.txt")
	if err := writeOpenShellFile(prompt, []byte(task)); err != nil {
		return openShellRefused(err)
	}
	log, err := os.OpenFile(filepath.Join(state, "attached.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return openShellRefused(err)
	}
	defer log.Close()
	start := time.Now()
	cmd := exec.CommandContext(ctx, "python3", "-B", filepath.Join(pilot, "attached.py"), "--state", state,
		"--prompt-file", prompt, "--timeout", fmt.Sprint(int(workerTimeout().Seconds())))
	cmd.Env = openShellEnv()
	for _, key := range openShellAttachedEnvKeys {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	out := &cappedWriter{w: log, n: openShellFileLimit}
	cmd.Stdout, cmd.Stderr = out, out
	// SIGTERM to the whole group, not SIGKILL: attached.py deletes its
	// sandbox on the way out, and its openshell exec child must stop too, or
	// the worker keeps running with the token until its own timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = openShellWaitDelay
	runErr := cmd.Run()
	res := Result{DurationMs: time.Since(start).Milliseconds(), AnswerOnly: true}
	data, err := readOpenShellFile(filepath.Join(state, "attached.json"), openShellFileLimit)
	var report openShellAttachedReport
	if err == nil {
		err = json.Unmarshal(data, &report)
	}
	if err != nil {
		return res, fmt.Errorf("openshell: attached run left no readable report (%v): %w; log %s", runErr, err, state)
	}
	report.Shield.cost(&res)
	answerFile := filepath.Join(state, "answer.txt")
	answer, answerErr := readOpenShellFile(answerFile, openShellAnswerLimit)
	if answerErr == nil {
		res.Text = strings.TrimSpace(string(answer))
	}
	res.Text = strings.TrimSpace(res.Text + "\n\n" + attachedSummary(report, state))
	var ended error
	switch {
	case stopped.Load() || errors.Is(ctx.Err(), context.Canceled):
		ended = ErrInterrupted
	case report.TimedOut || ctx.Err() != nil:
		ended = fmt.Errorf("openshell: attached run reached its time limit: %w\n%s", context.DeadlineExceeded, attachedSummary(report, state))
	case report.Verdict != "pass":
		ended = fmt.Errorf("openshell: attached run failed: %s\n%s", report.Error, attachedSummary(report, state))
	case answerErr != nil:
		// A passing turn without its answer is not a success. The answer is
		// neither cut, which could drop what matters, nor lost: the file stays.
		ended = attachedAnswerError(answerFile, answerErr)
	case strings.TrimSpace(string(answer)) == "":
		// OpenCode emitted no text, for example after one MCP call and
		// nothing else. The summary alone is not an answer.
		ended = fmt.Errorf("openshell: the attached run passed but produced no answer; record %s", state)
	}
	if report.Sandbox != "" && report.Cleanup != "deleted" {
		return res, errors.Join(&SandboxLeftError{Sandbox: report.Sandbox, Record: state}, ended)
	}
	if ended == nil && runErr != nil {
		ended = fmt.Errorf("openshell: attached run failed: %w; record %s", runErr, state)
	}
	return res, ended
}

// attachedAnswerError says why a passing turn's answer was not delivered and
// where it is.
func attachedAnswerError(file string, err error) error {
	if info, statErr := os.Stat(file); statErr == nil && info.Mode().IsRegular() && info.Size() > openShellAnswerLimit {
		return fmt.Errorf("openshell: the answer is %d bytes, over the %d-byte limit for a turn, and was not delivered; read it in %s",
			info.Size(), openShellAnswerLimit, file)
	}
	return fmt.Errorf("openshell: the attached run passed but its answer could not be read (%v); record %s", err, filepath.Dir(file))
}

// attachedSummary is the statistics line under the answer: what ran, where,
// what Shield counted and that the sandbox is gone.
func attachedSummary(r openShellAttachedReport, state string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OpenShell (attached, %s): %s via MCP %s", r.Profile, r.Verdict, r.MCPURL)
	if r.Waiver != "" {
		fmt.Fprintf(&b, "\nwaiver: %s", r.Waiver)
	}
	// Each attached turn is a fresh sandbox given the typed message alone,
	// so a follow-up that leans on an earlier answer must restate it.
	b.WriteString("\ncontext: the sandbox saw this message only, not earlier turns")
	if r.TokenRead {
		b.WriteString("\nthe agent could read the MCP token (OpenCode has bash): revoke it now")
	}
	if r.Shield != nil {
		b.WriteString("\n" + r.Shield.summary())
	} else {
		b.WriteString("\nShield: no audit read (set CAPTAIN_OPENSHELL_SHIELD_AUDIT)")
	}
	if r.Worker != nil {
		fmt.Fprintf(&b, "\nworker: %d steps, tool calls %v", r.Worker.Usage.Steps, r.Worker.Usage.ToolCalls)
	}
	fmt.Fprintf(&b, "\nsandbox %s: %s; %.0fs; record %s", r.Sandbox, r.Cleanup, r.Seconds, state)
	return b.String()
}
