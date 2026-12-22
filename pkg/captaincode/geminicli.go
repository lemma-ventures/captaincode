package captaincode

// The gemini-cli leg: Google's Gemini CLI on this host, driven headless
// (`gemini -p … --output-format stream-json`). It is not the gemini leg,
// which reaches Gemini through opencode and OpenRouter. This leg uses the
// CLI's own login or GEMINI_API_KEY. It never calls OpenRouter.
//
// Event shapes are the public headless page for Gemini CLI 0.73.0
// and actual 0.73.0 streaming output:
//
//	{"type":"init","session_id":"…","model":"…"}
//	{"type":"message","role":"assistant","content":"…"}
//	{"type":"tool_use","tool_name":"run_shell_command","parameters":{"command":"…"}}
//	{"type":"error","message":"…"}
//	{"type":"result","response":"…","stats":{"models":{"…":{"tokens":{"prompt":1,"candidates":2,"total":3}}}}}

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const geminiCarbonModel = "gemini-4-carbon"

const geminiNeonModel = "gemini-4-neon"

// geminiTopLevel is the highest thinking level each Gemini 4 model takes.
// Probed through the CLI on 2026-12-21: both models accept LOW, MEDIUM,
// HIGH and MAX; Neon accepts XHIGH, and Carbon refuses it ("Thinking level
// XHIGH is not supported for this model"). AA scores each at these levels.
// MAX is accepted but its effect is not measured, so it is not used.
var geminiTopLevel = map[string]string{
	geminiNeonModel:   "XHIGH",
	geminiCarbonModel: "HIGH",
}

var geminiLevelOrder = []string{"LOW", "MEDIUM", "HIGH", "XHIGH"}

// geminiLegTarget is the model and thinking level a carbon or neon run asks
// for at a captain effort, capped at the model's own top level. Without it
// the CLI sends no level for a model it does not know (its chat-base
// profile) and the API picks one. nil when the effort is unset or the leg
// is pinned to a model whose levels were not probed.
func geminiLegTarget(leg Leg, effort Effort) *ModelTarget {
	model := geminiLegModel(leg)
	top, ok := geminiTopLevel[model]
	if !ok {
		return nil
	}
	level := ""
	switch effort {
	case EffortLow:
		level = "LOW"
	case EffortMedium:
		level = "MEDIUM"
	case EffortHigh:
		level = "HIGH"
	case EffortXHigh, EffortMax:
		level = top
	default:
		return nil
	}
	if slices.Index(geminiLevelOrder, level) > slices.Index(geminiLevelOrder, top) {
		level = top
	}
	return &ModelTarget{Model: model, Effort: level}
}

// geminiCLIModel is CAPTAIN_GEMINI_CLI_MODEL, else the registry value.
// "auto" means the CLI's own default: captain does not pass -m.
func geminiCLIModel() string { return geminiLegModel(LegGeminiCLI) }

// geminiLegModel is the model a Gemini CLI leg runs: CAPTAIN_<LEG>_MODEL,
// else its registry value. carbon and neon pin their Gemini 4 model on the
// same CLI and login as gemini-cli (2026-12-21: off OpenRouter).
func geminiLegModel(leg Leg) string {
	if m := strings.TrimSpace(os.Getenv(specs[leg].EnvPrefix() + "_MODEL")); m != "" {
		return m
	}
	return specs[leg].Model
}

// geminiLeg is the leg a Gemini CLI run reports as: gemini-cli unless a
// carbon or neon run names itself.
func geminiLeg(legs []Leg) Leg {
	if len(legs) > 0 && legs[0] != "" {
		return legs[0]
	}
	return LegGeminiCLI
}

func geminiBin() string {
	if p, err := exec.LookPath("gemini"); err == nil {
		return p
	}
	return "gemini"
}

// geminiPrivacyEnv turns OpenTelemetry export off for this process. The
// CLI's own default is already off. A project settings file can turn it on,
// and these names override that file.
var geminiPrivacyEnv = []string{
	"GEMINI_TELEMETRY_ENABLED=false",
	"GEMINI_TELEMETRY_LOG_PROMPTS=false",
}

func geminiCLIEnv(base []string, task, steerTask string, leg ...Leg) []string {
	env := append([]string(nil), base...)
	env = append(env, geminiPrivacyEnv...)
	env = append(env, GateWorkerEnv(geminiLeg(leg), task, steerTask)...)
	return dropOpenRouterEnv(append(env, WorkerGuardEnv(task)...))
}

// dropOpenRouterEnv removes OpenRouter credentials from a child environment.
// gemini-cli and ergo do not call OpenRouter. The child does not need that key.
func dropOpenRouterEnv(env []string) []string {
	out := env[:0]
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.Contains(strings.ToLower(name), "openrouter") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// geminiCLICmdArgs builds one headless Gemini CLI invocation.
// A typed turn auto-approves tools. A sent turn uses plan mode so the CLI
// does not wait for a person. A model of "auto" is the CLI default.
func geminiCLICmdArgs(task string, target *ModelTarget, leg ...Leg) []string {
	model := geminiLegModel(geminiLeg(leg))
	if target != nil {
		model = target.Model
	}

	args := []string{"-p", task, "--output-format", "stream-json"}
	if model != "" && !strings.EqualFold(model, "auto") {
		args = append(args, "-m", model)
	}
	if IsSentTurn(task) {
		return append(args, "--approval-mode", "plan")
	}
	return append(args, "--approval-mode", "yolo", "--skip-trust")
}

type geminiEvent struct {
	Type       string          `json:"type"`
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	Text       string          `json:"text"`
	Delta      json.RawMessage `json:"delta"`
	Message    string          `json:"message"`
	SessionID  string          `json:"session_id"`
	Model      string          `json:"model"`
	ToolName   string          `json:"tool_name"`
	Parameters json.RawMessage `json:"parameters"`
	Response   string          `json:"response"`
	Stats      struct {
		Models map[string]struct {
			API struct {
				TotalRequests int `json:"totalRequests"`
			} `json:"api"`
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
			Cached       int `json:"cached"`
			Tokens       *struct {
				Prompt     int `json:"prompt"`
				Candidates int `json:"candidates"`
				Cached     int `json:"cached"`
				Thoughts   int `json:"thoughts"`
				Total      int `json:"total"`
			} `json:"tokens"`
		} `json:"models"`
	} `json:"stats"`
}

// jsonText reads a JSON string, or an object with text or content.
func jsonText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Text    string `json:"text"`
		Content string `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Text != "" {
			return obj.Text
		}
		return obj.Content
	}
	return ""
}

func geminiChunk(ev geminiEvent) string {
	if ev.Text != "" {
		return ev.Text
	}
	if delta := jsonText(ev.Delta); delta != "" {
		return delta
	}
	return jsonText(ev.Content)
}

func geminiToolStatus(ev geminiEvent) string {
	tool := ev.ToolName
	detail := pickDetail(ev.Parameters, "command", "cmd", "path", "file_path", "pattern", "query", "url")
	n := strings.ToLower(tool)
	if strings.Contains(n, "shell") || strings.Contains(n, "bash") || strings.Contains(n, "command") || strings.Contains(n, "terminal") {
		return workerStatus("shell", unwrapShell(detail))
	}
	return workerStatus(n, detail)
}

func geminiCLIAuthError(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not logged in") || strings.Contains(m, "not signed in") ||
		strings.Contains(m, "unauthenticated") || strings.Contains(m, "authentication") ||
		strings.Contains(m, "invalid api key") || strings.Contains(m, "api key not valid") ||
		strings.Contains(m, "gemini_api_key") || strings.Contains(m, "status\":401") ||
		strings.Contains(m, " 401")
}

func classifyGeminiCLIFailure(msg string, leg ...Leg) error {
	switch {
	case codexCLIRateLimited(msg):
		return rateLimited(geminiLeg(leg), msg)
	case geminiCLIAuthError(msg):
		return loginNeeded(geminiLeg(leg), "gemini", msg)
	case transientProviderError(msg) || codexCLIOutage(msg):
		return fmt.Errorf("gemini -p: %w: %s", ErrProviderDown, truncateStr(msg, 160))
	}
	return fmt.Errorf("gemini -p error: %s", truncateStr(msg, 300))
}

func geminiUsage(ev geminiEvent) (int, *TokenUsage, []string) {
	var prompt, cand, cached, thoughts, total int
	var models []string
	for name, m := range ev.Stats.Models {
		// A picker entry with no requests or tokens does not establish execution.
		active := m.API.TotalRequests > 0 || m.InputTokens+m.OutputTokens+m.Cached+m.TotalTokens > 0
		if t := m.Tokens; t != nil {
			active = active || t.Prompt+t.Candidates+t.Cached+t.Thoughts+t.Total > 0
		}
		if active || len(ev.Stats.Models) == 1 {
			models = append(models, name)
		}
		if m.Tokens == nil {
			prompt += m.InputTokens
			cand += m.OutputTokens
			cached += m.Cached
			total += m.TotalTokens
			continue
		}
		prompt += m.Tokens.Prompt
		cand += m.Tokens.Candidates
		cached += m.Tokens.Cached
		thoughts += m.Tokens.Thoughts
		total += m.Tokens.Total
	}
	if len(ev.Stats.Models) == 0 {
		return 0, nil, nil
	}
	if total == 0 {
		total = prompt + cand + cached + thoughts
	}
	slices.Sort(models)
	in, out := prompt, cand
	return total, &TokenUsage{Input: &in, Output: &out, CacheRead: &cached, Source: "gemini-cli", Scope: "run"}, models
}

func steerTaskOf(steer *Steer) string {
	if steer == nil {
		return ""
	}
	return steer.Task()
}

// runGeminiCLIStream runs one task through `gemini -p` and folds stream-json
// into a Result. Time bounds follow the other CLI legs.
func runGeminiCLIStream(dir, task string, base, ceil time.Duration, onDelta, onStatus func(string), steer *Steer, target *ModelTarget) (result Result, runErr error) {
	return runGeminiCLIStreamLeg(LegGeminiCLI, dir, task, base, ceil, onDelta, onStatus, steer, target)
}

// runGeminiCLIStreamLeg is runGeminiCLIStream for any leg on the Gemini CLI
// transport: the leg picks the model (geminiLegModel) and owns the run's
// rate-limit, login and stop records.
func runGeminiCLIStreamLeg(leg Leg, dir, task string, base, ceil time.Duration, onDelta, onStatus func(string), steer *Steer, target *ModelTarget) (result Result, runErr error) {
	if IsReadOnlyTurn(task) {
		return Result{}, fmt.Errorf("gemini cli does not enforce the remote read-only tool policy")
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
	ctx, stopped, detachStop := interruptible(ctx, steer, leg)
	defer detachStop()
	cmd := exec.CommandContext(ctx, geminiBin(), geminiCLICmdArgs(task, target, leg)...)
	cmd.Dir = dir
	cmd.Env = geminiCLIEnv(os.Environ(), task, steerTaskOf(steer), leg)
	if target != nil {
		home, cleanup, err := geminiThinkingHome(*target)
		if err != nil {
			return Result{}, err
		}
		defer cleanup()
		cmd.Env = append(cmd.Env, "GEMINI_CLI_HOME="+home)
	}

	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("gemini pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Result{}, fmt.Errorf("gemini -p: %w: the Gemini CLI is not installed - npm install -g @google/gemini-cli", ErrProviderDown)
		}
		return Result{}, fmt.Errorf("gemini start: %w", err)
	}
	prog.watch(cmd.Process.Pid, "gemini-cli", onStatus)
	prog.armFrozen()
	defer TrackWorker(cmd.Process, "gemini-cli")()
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
	model := ""
	var substituted string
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
		var ev geminiEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "init":
			if ev.SessionID != "" {
				session = ev.SessionID
			}
			if ev.Model != "" {
				model = ev.Model
			}
		case "message", "assistant", "text":
			role := strings.ToLower(ev.Role)
			if role == "user" {
				continue
			}
			chunk := geminiChunk(ev)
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
				if s := StatusInput(geminiToolStatus(ev), string(ev.Parameters)); s != "" {
					onStatus(s)
				}
			}
		case "tool_result":
			prog.toolEnd()
			if steer != nil {
				steer.RecordStep(Step{Tool: ev.ToolName, Output: jsonText(ev.Content)})
			}
		case "result":
			n, usage, used := geminiUsage(ev)
			if n > 0 {
				tokens = n
			}
			if usage != nil {
				detail = usage
			}
			if len(used) == 1 {
				model = used[0]
			}
			if target != nil && len(used) > 0 && (len(used) != 1 || used[0] != target.Model) {
				substituted = strings.Join(used, ", ")
			}
			if acc.Len() == 0 && ev.Response != "" {
				acc.WriteString(ev.Response)
			}
		case "error":
			msg := ev.Message
			if msg == "" {
				msg = jsonText(ev.Content)
			}
			if msg != "" {
				failed, haveFailed = msg, true
			}
		}
	}
	prog.snapshotKids()
	waitErr := waitBounded(cmd, 2*time.Second)
	reportLeftovers(prog, onStatus)
	if stopped.Load() {
		return Result{Text: strings.TrimSpace(acc.String()), Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: model, SessionID: session},
			fmt.Errorf("gemini -p stopped after %s: %w", time.Since(start).Round(time.Second), ErrInterrupted)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (capped != nil && capped.Load()) {
		why := prog.frozeSuffix()
		if partial := strings.TrimSpace(acc.String()); partial != "" {
			return Result{Text: partial, Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: model, SessionID: session},
				fmt.Errorf("gemini -p did not finish within %s%s: %w", time.Since(start).Round(time.Second), why, ErrWorkerTimeout)
		}
		return Result{}, fmt.Errorf("gemini -p did not finish within %s%s: %w", time.Since(start).Round(time.Second), why, ErrWorkerTimeout)
	}
	if haveFailed && waitErr != nil {
		return Result{}, classifyGeminiCLIFailure(failed, leg)
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return Result{}, classifyGeminiCLIFailure(msg, leg)
		}
		if haveFailed {
			return Result{}, classifyGeminiCLIFailure(failed, leg)
		}
		return Result{}, fmt.Errorf("gemini -p: %w", waitErr)
	}
	if substituted != "" {
		model = substituted
	}
	if target != nil && model != "" && model != target.Model {
		return Result{}, fmt.Errorf("Gemini CLI reported %s for /max, which requested %s", model, target.Model)
	}
	return Result{Text: acc.String(), Tokens: tokens, TokenUsage: detail, FirstOutputMs: firstOutput,
		DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: model, SessionID: session}, nil
}
