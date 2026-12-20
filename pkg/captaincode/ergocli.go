package captaincode

// The ergo leg: Amazon Ergo through Kiro CLI, Amazon's coding agent.
// Ergo has no coding-agent binary of its own. Kiro CLI runs it headless
// (`kiro-cli chat --v3 --no-interactive --model amazon-ergo`). This leg
// does not use OpenRouter and does not call Bedrock itself. The login is
// Kiro's stored login or KIRO_API_KEY.
//
// Event shapes follow the Kiro headless page (checked 12 December 2026):
// stream-json lines, and a terminal runError record from CLI 3.5.0 on.
// This build has not run that CLI live.
//
//	{"type":"message","role":"assistant","content":"…"}
//	{"type":"tool_use","tool_name":"run_command","parameters":{"command":"…"}}
//	{"type":"result","usage":{"input_tokens":1,"output_tokens":2}}
//	{"type":"runError","data":{"message":"…","sessionId":"…"}}

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

// ergoCLIModel is CAPTAIN_ERGO_MODEL, else the Kiro model id amazon-ergo.
// That id is the one Kiro's model-governance rule uses.
func ergoCLIModel() string {
	if m := strings.TrimSpace(os.Getenv(specs[LegErgo].EnvPrefix() + "_MODEL")); m != "" {
		return m
	}
	if m := strings.TrimSpace(specs[LegErgo].Model); m != "" {
		return m
	}
	return "amazon-ergo"
}

func ergoBin() string {
	if p, err := exec.LookPath("kiro-cli"); err == nil {
		return p
	}
	return "kiro-cli"
}

func ergoCLIEnv(base []string, task, steerTask string) []string {
	env := append([]string(nil), base...)
	env = append(env, GateWorkerEnv(LegErgo, task, steerTask)...)
	return dropOpenRouterEnv(append(env, WorkerGuardEnv(task)...))
}

// ergoCLICmdArgs builds one headless Kiro CLI invocation. Ordinary runs use the Ergo model.
// The prompt goes on stdin, not argv: a task that starts with "-" must not
// become a flag, and Kiro reads a piped stdin when no positional is set.
// A typed turn trusts tools for the session. A sent turn does not: Kiro
// denies a tool that still needs approval instead of waiting. The process
// working directory is the workspace. Kiro's headless page lists no --cwd.
func ergoCLICmdArgs(task string, target *ModelTarget) []string {
	model := ergoCLIModel()
	effort := strings.TrimSpace(os.Getenv("CAPTAIN_ERGO_EFFORT"))
	if target != nil {
		model = target.Model
		effort = target.Effort
	}

	args := []string{
		"chat", "--v3", "--no-interactive",
		"--output-format", "stream-json",
		"--model", model,
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	if !IsSentTurn(task) {
		args = append(args, "--trust-all-tools")
	}
	return args
}

type ergoEvent struct {
	Type       string          `json:"type"`
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	Text       string          `json:"text"`
	Delta      string          `json:"delta"`
	Message    string          `json:"message"`
	ToolName   string          `json:"tool_name"`
	Tool       string          `json:"tool"`
	Parameters json.RawMessage `json:"parameters"`
	Input      json.RawMessage `json:"input"`
	Data       json.RawMessage `json:"data"`
	SessionID  string          `json:"sessionId"`
	Model      string          `json:"model"`
	Usage      struct {
		Input  *int `json:"input_tokens"`
		Output *int `json:"output_tokens"`
	} `json:"usage"`
}

type ergoData struct {
	Message   string `json:"message"`
	Text      string `json:"text"`
	Content   string `json:"content"`
	SessionID string `json:"sessionId"`
	Model     string `json:"model"`
	Usage     struct {
		Input  *int `json:"input_tokens"`
		Output *int `json:"output_tokens"`
	} `json:"usage"`
}

func parseErgoData(raw json.RawMessage) ergoData {
	var d ergoData
	if len(raw) == 0 {
		return d
	}
	if json.Unmarshal(raw, &d) == nil && (d.Message != "" || d.Text != "" || d.Content != "" || d.SessionID != "" || d.Usage.Input != nil || d.Usage.Output != nil) {
		return d
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		d.Text = s
	}
	return d
}

func ergoChunk(ev ergoEvent) string {
	if ev.Text != "" {
		return ev.Text
	}
	if ev.Delta != "" {
		return ev.Delta
	}
	if t := jsonText(ev.Content); t != "" {
		return t
	}
	d := parseErgoData(ev.Data)
	if d.Text != "" {
		return d.Text
	}
	return d.Content
}

func ergoToolName(ev ergoEvent) string {
	if ev.ToolName != "" {
		return ev.ToolName
	}
	return ev.Tool
}

func ergoToolStatus(ev ergoEvent) string {
	tool := ergoToolName(ev)
	raw := ev.Parameters
	if len(raw) == 0 {
		raw = ev.Input
	}
	if len(raw) == 0 {
		raw = ev.Data
	}
	detail := pickDetail(raw, "command", "cmd", "path", "file_path", "pattern", "query", "url")
	n := strings.ToLower(tool)
	if n == "run_command" || n == "execute_pwsh" || strings.Contains(n, "shell") || strings.Contains(n, "bash") || strings.Contains(n, "terminal") {
		return workerStatus("shell", unwrapShell(detail))
	}
	return workerStatus(n, detail)
}

func ergoCLIAuthError(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not signed in") || strings.Contains(m, "not logged in") ||
		strings.Contains(m, "kiro login") || strings.Contains(m, "unauthenticated") ||
		strings.Contains(m, "unauthorized") || strings.Contains(m, "invalid api key") ||
		strings.Contains(m, "kiro_api_key") || strings.Contains(m, " 401")
}

func classifyErgoCLIFailure(msg string) error {
	switch {
	case codexCLIRateLimited(msg):
		return rateLimited(LegErgo, msg)
	case ergoCLIAuthError(msg):
		return loginNeeded(LegErgo, "kiro-cli login", msg)
	case transientProviderError(msg) || codexCLIOutage(msg):
		return fmt.Errorf("kiro-cli: %w: %s", ErrProviderDown, truncateStr(msg, 160))
	}
	return fmt.Errorf("kiro-cli error: %s", truncateStr(msg, 300))
}

func ergoTokens(in, out *int) (int, *TokenUsage) {
	if in == nil && out == nil {
		return 0, nil
	}
	n := 0
	var inCopy, outCopy *int
	if in != nil {
		v := *in
		inCopy = &v
		if v >= 0 {
			n += v
		}
	}
	if out != nil {
		v := *out
		outCopy = &v
		if v >= 0 {
			n += v
		}
	}
	return n, &TokenUsage{Input: inCopy, Output: outCopy, Source: "kiro-cli", Scope: "run"}
}

// runErgoCLIStream runs one task through Kiro CLI on Amazon Ergo.
func runErgoCLIStream(dir, task string, base, ceil time.Duration, onDelta, onStatus func(string), steer *Steer, target *ModelTarget) (result Result, runErr error) {
	if IsReadOnlyTurn(task) {
		return Result{}, fmt.Errorf("ergo cli does not enforce the remote read-only tool policy")
	}
	start := time.Now()
	ctx := context.Background()
	prog := &progress{}
	var capped *atomic.Bool
	if base > 0 {
		var cancel context.CancelFunc
		ctx, cancel, prog, capped = progressCtx(base, ceil)
		defer cancel()
	}
	ctx, stopped, detachStop := interruptible(ctx, steer, LegErgo)
	defer detachStop()
	cmd := exec.CommandContext(ctx, ergoBin(), ergoCLICmdArgs(task, target)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(task)
	cmd.Env = ergoCLIEnv(os.Environ(), task, steerTaskOf(steer))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("kiro-cli pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Result{}, fmt.Errorf("kiro-cli: %w: Kiro CLI is not installed - see https://kiro.dev/docs/cli/", ErrProviderDown)
		}
		return Result{}, fmt.Errorf("kiro-cli start: %w", err)
	}
	prog.watch(cmd.Process.Pid, "ergo", onStatus)
	prog.armFrozen()
	defer TrackWorker(cmd.Process, "ergo")()
	scanDone := make(chan struct{})
	defer close(scanDone)
	go func() {
		select {
		case <-ctx.Done():
			stdout.Close()
		case <-scanDone:
		}
	}()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var acc strings.Builder
	var detail *TokenUsage
	var firstOutput *int64
	tokens := 0
	model := ergoCLIModel()
	session := ""
	defer func() {
		result.TokenUsage, result.FirstOutputMs = detail, firstOutput
		result.Tokens = tokens
		if result.Model == "" {
			result.Model = model
		}
		if result.SessionID == "" {
			result.SessionID = session
		}
	}()
	failed, haveFailed := "", false
	afterTool := false
	for sc.Scan() {
		prog.touch()
		var ev ergoEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			session = ev.SessionID
		}
		if ev.Model != "" {
			model = ev.Model
		}
		d := parseErgoData(ev.Data)
		if d.SessionID != "" {
			session = d.SessionID
		}
		if d.Model != "" {
			model = d.Model
		}
		switch ev.Type {
		case "message", "assistant", "text":
			role := strings.ToLower(ev.Role)
			if role == "user" {
				continue
			}
			chunk := ergoChunk(ev)
			if chunk == "" {
				continue
			}
			if firstOutput == nil {
				ms := time.Since(start).Milliseconds()
				firstOutput = &ms
			}
			if afterTool && acc.Len() > 0 {
				chunk = "\n\n" + strings.TrimLeft(chunk, "\n")
			}
			afterTool = false
			acc.WriteString(chunk)
			if onDelta != nil {
				onDelta(chunk)
			}
		case "tool_use", "tool_call":
			prog.toolStart()
			afterTool = true
			if onStatus != nil {
				if s := StatusInput(ergoToolStatus(ev), string(ev.Parameters)); s != "" {
					onStatus(s)
				}
			}
		case "tool_result":
			prog.toolEnd()
			if steer != nil {
				steer.RecordStep(Step{Tool: ergoToolName(ev), Output: jsonText(ev.Content)})
			}
		case "result", "end":
			in, out := ev.Usage.Input, ev.Usage.Output
			if in == nil && out == nil {
				in, out = d.Usage.Input, d.Usage.Output
			}
			if n, usage := ergoTokens(in, out); usage != nil {
				tokens = n
				detail = usage
			}
		case "runError":
			msg := ev.Message
			if msg == "" {
				msg = d.Message
			}
			if msg == "" {
				msg = jsonText(ev.Content)
			}
			if msg == "" {
				msg = "runError"
			}
			failed, haveFailed = msg, true
		case "error":
			// A plain error is a warning until the process exits non-zero.
			// runError above is already fatal and keeps its own message.
			if haveFailed {
				continue
			}
			msg := ev.Message
			if msg == "" {
				msg = d.Message
			}
			if msg != "" {
				failed = msg
			}
		}
	}
	prog.snapshotKids()
	waitErr := waitBounded(cmd, 2*time.Second)
	reportLeftovers(prog, onStatus)
	if stopped.Load() {
		return Result{Text: strings.TrimSpace(acc.String()), Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: model, SessionID: session},
			fmt.Errorf("kiro-cli stopped after %s: %w", time.Since(start).Round(time.Second), ErrInterrupted)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (capped != nil && capped.Load()) {
		why := prog.frozeSuffix()
		if partial := strings.TrimSpace(acc.String()); partial != "" {
			return Result{Text: partial, Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: model, SessionID: session},
				fmt.Errorf("kiro-cli did not finish within %s%s: %w", time.Since(start).Round(time.Second), why, ErrWorkerTimeout)
		}
		return Result{}, fmt.Errorf("kiro-cli did not finish within %s%s: %w", time.Since(start).Round(time.Second), why, ErrWorkerTimeout)
	}
	if haveFailed {
		return Result{}, classifyErgoCLIFailure(failed)
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return Result{}, classifyErgoCLIFailure(msg)
		}
		if failed != "" {
			return Result{}, classifyErgoCLIFailure(failed)
		}
		return Result{}, fmt.Errorf("kiro-cli: %w", waitErr)
	}
	return Result{Text: acc.String(), Tokens: tokens, TokenUsage: detail, FirstOutputMs: firstOutput,
		DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: model, SessionID: session}, nil
}
