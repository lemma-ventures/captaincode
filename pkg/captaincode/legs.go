package captaincode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrRateLimited signals the leg hit its subscription window; the policy
// layer cools the leg down and re-dispatches one lane over.
var ErrRateLimited = errors.New("rate limited")

// Workspace is the project one request works in: the directory captain's
// worker wrappers (claude -p, cursor-agent, codex, opencode sessions) run in,
// so they read the USER's repo. One brain serves every captain-code TUI on
// the machine at once, so the workspace travels with the request (the TUI
// sends it as the X-Captain-Cwd header) instead of living in the brain's
// environment - a brain pinned to one folder made every other TUI's workers
// explore the wrong repo (live 2026-07-19 and again 2026-09-12).
type Workspace struct {
	Dir string
	// Origin is the folder of the TUI the request came from, where replies
	// go; Dir moves when the task names another repository, Origin does not.
	Origin string
	// Session is the TUI session that sent the request, when its sidebar
	// said so ("" = unknown): a reply goes to that session first.
	Session string
	// SentBy names who sent this turn with `captain send` ("" = the user
	// typed it): the worker prompt then says so (sentTurnContract).
	SentBy     string
	PresenceID string
	ReadOnly   bool
	// MayPublish: the user's turn asked for a release or a publish;
	// DirtyBefore: the folder had uncommitted changes when the turn started
	// (workerguard.go).
	MayPublish  bool
	DirtyBefore bool
	MaxTarget   *CLISelection // explicit /max request, resolved before dispatch
	Effort      Effort        // how hard the worker thinks on this request ("" = the transport's default); see effort.go
	// Class is the request's triage class ("" = not triaged). The claude
	// leg reads it to pick Fable for high-complexity work at max effort
	// (fable.go).
	Class Class
	// ClaudeModel pins claude -p --model for this run ("" = the leg's own
	// choice): Fable 5.2 for /fable or high-complexity work (fable.go).
	ClaudeModel string
	Brains      []string     // other repositories the task names, whose brains are read alongside Dir's (reporefs.go)
	Steer       *Steer       // the turn's /btw handle: notes sent while a worker runs reach it here (steer.go); nil = none
	Pool        Pool         // the turn's /oss and /deterministic constraints (pool.go)
	Asked       []AskedSkill // the turn's skill words, e.g. /noslop (skills.go)
	// Named is the leg the user named for this run (a forced /leg, a
	// workflow stage); "" when the brain routed it. A named leg whose
	// login is gone fails instead of rerouting (loginerr.go).
	Named Leg
	// Typed is the user's last turn exactly as typed, leg and control
	// commands included ("/repeat 5 /frontier /claude-cli ..."), before the
	// brain strips them; a /repeat round carries the line that started its
	// loop. "" when unknown (an internal turn). The worker log writes it
	// beside the task, so a client can offer the whole prompt again.
	Typed string
}

// WithEffort is this workspace with the request's effort set.
func (ws Workspace) WithEffort(e Effort) Workspace { ws.Effort = e; return ws }

// At is this workspace moved to another folder (a team worker's worktree),
// keeping everything that belongs to the request - effort, brains, steering.
func (ws Workspace) At(dir string) Workspace { ws.Dir = dir; return ws }

// DefaultWorkspace is the launcher's CAPTAIN_CWD (empty = the brain's own
// cwd): the CLI paths and the fallback for a caller that sent no workspace.
func DefaultWorkspace() Workspace { return Workspace{Dir: os.Getenv("CAPTAIN_CWD")} }

// RepairDefaultWorkspace points CAPTAIN_CWD at captain's own folder when it
// names one that does not exist, and says what it changed ("" when nothing
// did). Every call that names no project runs in that folder, and opencode
// refuses a missing one, so the round digests, titles and triage of a brain
// pinned to a folder a machine does not have all failed in a second (a
// brain migrated with CAPTAIN_CWD=~/.buzz, the Buzz Nest, 2026-10-22).
// Pinning the brain to Buzz stays an option: set CAPTAIN_CWD to the Nest on
// a machine that has one.
func RepairDefaultWorkspace() string {
	dir := strings.TrimSpace(os.Getenv("CAPTAIN_CWD"))
	if dir == "" {
		return ""
	}
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return ""
	}
	fallback := umbrellaDir()
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		return fmt.Sprintf("CAPTAIN_CWD %s does not exist, and %s cannot be created: %v", dir, fallback, err)
	}
	_ = os.Setenv("CAPTAIN_CWD", fallback)
	return fmt.Sprintf("CAPTAIN_CWD %s does not exist - calls without a project run in %s", dir, fallback)
}

// WorkerTimeout exposes the per-worker hard cap (reroute chains bound on it).
func WorkerTimeout() time.Duration { return workerTimeout() }

// workerTimeout bounds every worker dispatch so a leg can NEVER hang the UI
// indefinitely. This is the hard backstop for the whole class of "stuck" bugs -
// most importantly a headless opencode-serve worker that calls the interactive
// `question` tool (which blocks forever waiting for a TUI answer nobody can give).
// Tune with CAPTAIN_WORKER_TIMEOUT (e.g. "25m"); default 15m - a research-paper
// audit with repo reading routinely runs past 8m, and the stall watchdog (4m of
// NO activity) is what catches genuinely wedged runs, so the hard cap only needs
// to bound work that is actually progressing.
func workerTimeout() time.Duration {
	if v := os.Getenv("CAPTAIN_WORKER_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 15 * time.Minute
}

// ErrWorkerStalled signals the worker's session showed NO event-bus activity
// for StallTimeout while its /message call was still pending - the turn is
// wedged server-side (observed live 2026-07-18: a tool part stuck "running"
// forever after the model emitted a mangled tool call; zero part updates for
// 11+ minutes). Distinct from the hard Timeout so callers can retry: a stalled
// turn did nothing recently, so re-running it is safe and is exactly the
// manual recovery that fixed the incident.
var ErrWorkerStalled = errors.New("worker stalled")

// ErrOpencodeStoreBusy: opencode could not write its own session database -
// another opencode process held the SQLite lock past opencode's 5 s busy
// timeout ("database is locked"). Every opencode process on the machine (the
// TUIs, the brain's serve, its workers) shares ~/.local/share/opencode/
// opencode.db; it happened only under a burst of hundreds of processes
// (2026-10-10). Not the model's failure, and worth one retry.
var ErrOpencodeStoreBusy = errors.New("opencode's session database was locked")

// storeBusyBackoff is the wait before retrying a run opencode could not save.
var storeBusyBackoff = 3 * time.Second

// localServeUnreachable: the dial to captain's own opencode serve failed or
// timed out - a connection never made, so the run never started.
func localServeUnreachable(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	return strings.Contains(m, "dial tcp 127.0.0.1:") && (strings.Contains(m, "timed out") || strings.Contains(m, "connection refused"))
}

// opencodeStoreBusy spots the SQLite lock timeout in an opencode error.
func opencodeStoreBusy(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "database is locked") || strings.Contains(s, "locktimeouterror") || strings.Contains(s, "sqlite_busy")
}

// ErrContextOverflow signals the task/conversation exceeds the worker model's
// context window (opencode: ContextOverflowError, "too large to compact").
// Non-retryable - the same input will overflow again; the caller must shrink
// the prompt, start a new session, or pick a bigger-context leg. Observed live
// 2026-07-18: a 200k-token TUI conversation replayed through the wrapper
// overflowed codex on every attempt and the fork's SDK blind-retried a 502.
var ErrContextOverflow = errors.New("context overflow")

// firstEventTimeout is how long a worker may produce NOTHING before it counts
// as stalled. A provider that accepts the message and never streams anything is
// dead on arrival; the full stall window (meant for quiet tool runs) just delays
// the reroute. Tune with CAPTAIN_WORKER_FIRST_EVENT_TIMEOUT; default 90s.
func firstEventTimeout() time.Duration {
	if v := os.Getenv("CAPTAIN_WORKER_FIRST_EVENT_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 90 * time.Second
}

// blindTimeout caps a run whose event stream never connected: with no activity
// sensor the only safe assumption is that silence means trouble. Tune with
// CAPTAIN_WORKER_BLIND_TIMEOUT; default 3m.
func blindTimeout() time.Duration {
	if v := os.Getenv("CAPTAIN_WORKER_BLIND_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 3 * time.Minute
}

// idleTimeout is how long a worker that HAS produced output may stay silent
// while no tool is running. A model streams or it is dead; the long stall
// window exists for tool runs (a build, a test suite), not for a dropped
// stream. Tune with CAPTAIN_WORKER_IDLE_TIMEOUT; default 90s.
// Which stall window fired. The error text used to be chosen by comparing
// the window with the full stall timeout, so every shorter window - the idle
// one included - read "the model never started generating", and that label
// also switched off the one fresh-session retry a mid-run stall gets. A glm
// run that had worked for twelve minutes was failed with nothing kept
// (2026-10-03).
const (
	stallKindSilent int32 = iota // no session activity for the full window
	stallKindFirst               // no output at all yet
	stallKindIdle                // output seen, no tool running, then quiet
)

// stallWhat names what a stall of kind looked like, for the error text.
func stallWhat(kind int32) string {
	switch kind {
	case stallKindFirst:
		return "the model never started generating"
	case stallKindIdle:
		return "the model went quiet between steps"
	}
	return "no session activity"
}

// idleWindow is how long a worker that has been producing may stay quiet
// with no tool running: idleTimeout, or half again the longest silence it
// has already shown in this run, whichever is longer. glm on NIM thinks for
// 1.5-3 minutes between steps without a single event; a fixed 90s killed it
// mid-task (2026-10-03).
func idleWindow(longestGap time.Duration) time.Duration {
	if w := longestGap * 3 / 2; w > idleTimeout() {
		return w
	}
	return idleTimeout()
}

// legIdleFloor is a leg's own minimum idle window, for a model known to
// think for minutes between steps. It is a longer wait, not a cap: kept on
// the Gemini CLI route (2026-12-21) because the model, not the route, thinks
// for minutes. Gemini 4 Carbon on OpenRouter went quiet
// for more than 90s after reading a large batch of files: five long runs were
// killed 19-23 minutes in with nothing kept (11-14 Nov). The floor also raises
// that leg's no-activity window, which otherwise caps the idle one.
func legIdleFloor(leg Leg) time.Duration {
	if leg == LegCarbon || leg == LegNeon { // Neon: the same Gemini 4 family, until its own runs say otherwise
		return 5 * time.Minute
	}
	return 0
}

// idleWindowFor is idleWindow, raised to the leg's own floor.
func idleWindowFor(leg Leg, longestGap time.Duration) time.Duration {
	if w, f := idleWindow(longestGap), legIdleFloor(leg); f > w {
		return f
	}
	return idleWindow(longestGap)
}

func idleTimeout() time.Duration {
	if v := os.Getenv("CAPTAIN_WORKER_IDLE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 90 * time.Second
}

// workerStallTimeout is how long a worker session may stay silent (no events
// at all on the opencode bus) before the watchdog aborts it. Distinct from
// workerTimeout: that caps TOTAL turn time; this catches a turn that stopped
// making progress. Only meaningful when the event stream is connected. Tune
// with CAPTAIN_WORKER_STALL_TIMEOUT (e.g. "2m"); default 4m - long enough for
// a quiet tool run (a several-minute bash emits nothing between start and
// finish), short enough that a wedge self-heals well before the hard cap.
func workerStallTimeout() time.Duration {
	if v := os.Getenv("CAPTAIN_WORKER_STALL_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 4 * time.Minute
}

// ErrProviderDown signals the upstream provider is temporarily unavailable
// (503/502/"service temporarily unavailable" - live 2026-07-19: xAI grok-4.5
// bursts). Transient: the policy layer cools the leg briefly (minutes, not
// the 30m rate-limit window) so routing steers around the outage.
var ErrProviderDown = errors.New("provider temporarily unavailable")

// ErrProviderAuth is a provider rejecting the leg's credentials (401/403,
// "Authorization failed"). It wraps ErrProviderDown so the task reroutes like
// any provider fault - kimi's NIM key was rejected and the turn simply ended
// with the error instead of trying the next leg (live 2026-09-12) - but the
// policy layer benches the leg for longer: a bad key does not heal in ten
// minutes, and harnessFault keeps it off the model's reliability stats.
var ErrProviderAuth = fmt.Errorf("%w: credentials rejected", ErrProviderDown)

// ErrProviderBilling: the provider refuses for money, not for load - a
// depleted plan, a 402, "purchase credits". A quota window reopens by itself
// in minutes or hours; this reopens when someone pays, so the leg is benched
// for the rest of the day and the reason names the fix (Hugging Face's
// "depleted your monthly included credits" on ds4-flash, 2026-09-20). The
// task reroutes like any provider fault.
var ErrProviderBilling = fmt.Errorf("%w: billing", ErrProviderDown)

// providerBillingError spots a refusal for money.
func providerBillingError(msg string) bool {
	m := strings.ToLower(msg)
	for _, p := range []string{
		"402", "payment required", "depleted your monthly", "purchase pre-paid credits", "purchase credits",
		"insufficient credits", "insufficient_quota", "billing", "add credits", "out of credits", "credit balance is too low",
	} {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

// ErrProviderNotConfigured is opencode serving no such model for the leg:
// "ProviderModelNotFoundError: Model not found: openrouter/qwen/…". In
// practice the provider was never authenticated, so its models never entered
// the registry - nine legs failed this way in one run while doctor called
// them ready (2026-09-22). It wraps ErrProviderAuth: the task reroutes, the
// policy layer benches the leg like a bad key (this heals when someone runs
// `opencode auth login`, not in ten minutes), and harnessFault keeps it off
// the model's reliability stats - the model never ran.
var ErrProviderNotConfigured = fmt.Errorf("%w: provider not configured", ErrProviderAuth)

// ErrModelNotServed is a provider refusing the leg's model itself: Hugging
// Face's router answered "The requested model 'stepfun-ai/Step-3.5-Flash' is
// not supported by any provider you have enabled" (HTTP 400, not retryable)
// and the /quality turn that auto had routed to step ended on it instead of
// trying the next leg (2026-12-01). The model is gone from the host, or the
// account enables no provider that serves it: no retry on the same leg
// helps, and the task's next leg will. It wraps ErrProviderDown, so the task
// reroutes and the leg is benched (for longer than an outage: this heals
// when the host or the account changes, not in minutes).
var ErrModelNotServed = fmt.Errorf("%w: model not served", ErrProviderDown)

// modelNotServed spots a host refusing the model it was asked for.
func modelNotServed(msg string) bool {
	m := strings.ToLower(msg)
	for _, p := range []string{
		"not supported by any provider", // Hugging Face router
		"no endpoints found for",        // OpenRouter
		"model_not_supported",
	} {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

// providerNotConfigured spots a model the serve cannot resolve. Narrow on
// purpose: only opencode's own resolution failure, never a provider's 404 for
// some other resource.
func providerNotConfigured(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "providermodelnotfounderror") ||
		strings.Contains(m, "providerinitfailederror") ||
		strings.Contains(m, "model not found") ||
		strings.Contains(m, "provider not found")
}

// providerAuthError recognizes a credential rejection in a provider error.
func providerAuthError(msg string) bool {
	m := strings.ToLower(msg)
	for _, p := range []string{
		"authorization failed", "unauthorized", "forbidden", "invalid api key",
		"invalid_api_key", "incorrect api key", "authentication", "statuscode\":401",
		"statuscode\":403", "status\":401", "status\":403",
		// The error NAME carries the class when the message does not: xAI's
		// "API key is missing" matched nothing here and surfaced as a raw
		// blob, so grok was retried every turn instead of benched (2026-09-22).
		"providerautherror",
		"api key is missing", "missing api key", "no api key", "api key not found",
		"api key is not set",
	} {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

// ErrSessionNotFound signals a persisted thread's opencode session no longer
// exists server-side (deleted, or the server lost state) - a dangling
// ThreadRef. The caller must clear it and retry with a fresh session rather
// than treat this like an ordinary failure, or the leg stays permanently
// broken until a manual `/new`.
var ErrSessionNotFound = errors.New("opencode session not found")

type Result struct {
	SessionID         string
	TokenUsage        *TokenUsage
	TTFTMs            *int64 // first streamed text since dispatch; nil if not observed
	FirstOutputMs     *int64 // completed-message timing, not TTFT
	ToolSchema        *ToolSchemaUsage
	OpenShellAttempts *OpenShellAttemptUsage
	AdvisoryReview    *AdvisoryReview
	Export            *VerifiedExport
	// AnswerOnly marks a sandbox answer that changes no repository file (an
	// attached /openshell turn): it is delivered without an export.
	AnswerOnly bool
	Text       string
	Tokens     int
	CostUSD    float64 // real $ cost when the leg reports it (claude -p); 0 for subscription legs with no per-call price
	// CostCommitted is Shield's reserved bill when the provider bill is
	// incomplete, plus a strict-cap director reservation. It is not an invoice.
	CostCommitted float64
	// CostSource says where CostUSD came from when the transport knows
	// better than "runtime": CostSourceOpencode is opencode's per-message
	// bill for the whole run. Empty means the runtime's own report.
	CostSource string
	DurationMs int64
	Streamed   bool // output was already live-printed; don't reprint
	// Partial marks output salvaged from a run that hit its time cap. Eight
	// minutes of a paper audit must not evaporate because the ninth was not
	// allowed (live 2026-07-30: claude and codex both hit the cap on a
	// research-paper review and the turn delivered nothing at all).
	Partial bool
	// Nudged marks output that took a second worker call to produce (a
	// narration-only first try, re-asked for the deliverable). Tokens,
	// CostUSD and DurationMs then cover BOTH calls; the brain charges the
	// second as its own "repair" attempt so the turn's bill is the whole
	// turn and not just its last call (ROADMAP M1.2).
	Nudged bool
	// Log is the on-disk worker log the brain streamed this run into (empty
	// when logging is off) - what the agent said and did survives a dead
	// turn, a discarded result or a killed brain.
	Log string
	// Headers carries HTTP response headers the adapter exposed (M2.3). The
	// opencode error JSON embeds upstream x-ratelimit-* headers; extracting
	// them here lets the brain record quota telemetry proactively — a
	// response carrying x-ratelimit-remaining-requests:5 tells the routing
	// gate the leg is about to hit its limit BEFORE the window closes.
	Headers http.Header
	// Model is the model the provider reported running ("" when the
	// transport does not say). The name captain computes from its own
	// configuration (ModelIDAt) is a guess: claude's `opus` alias hid which
	// Opus ran, so its scores could not follow an upgrade (SCORING.md).
	Model           string
	RequestedTarget ModelTarget // model and effort requested for this worker
}

// ErrEmptyOutput signals the worker finished "successfully" and produced no
// text. That is never a usable answer - the user sees a turn that ran for
// minutes and said nothing (live 2026-07-31: "grok wrapper done in 1m30s (0
// chars)"). Treated as a failure so the caller reroutes and the scorecard
// records it.
// ErrRefused: the worker declined the task. Distinct from a provider fault -
// the leg is healthy, its POLICY does not fit this work - so it reroutes but
// must not be treated as unreliability.
var ErrRefused = errors.New("worker refused the task")

var ErrEmptyOutput = errors.New("worker returned an empty answer")

// ErrWorkerTimeout signals the worker exceeded CAPTAIN_WORKER_TIMEOUT. When the
// Result carries text, that text is real work: callers should prefer delivering
// it (marked partial) over discarding it.
var ErrWorkerTimeout = errors.New("worker timed out")

type Dispatcher interface {
	Run(leg Leg, task string) (Result, error)
}

// legModels maps opencode-transport legs to provider/model pairs. Derived
// from the registry (applyRegistry) then adjusted by env overrides.
var legModels = map[Leg]struct{ Provider, Model string }{}

// LegModelPins returns every API-backed leg with its pinned provider/model -
// the legs that have no local binary to upgrade (`captain upgrade` shows them
// so the inventory is complete: grok and codex are MODEL PINS, not CLIs).
func LegModelPins() []struct{ Leg, Provider, Model string } {
	out := make([]struct{ Leg, Provider, Model string }, 0, len(legModels))
	for _, l := range []Leg{LegFree, LegGrok, LegGrokMax, LegLuna, LegMimo, LegKolibri, LegCodex, LegGLM, LegMiniMax, LegQwen, LegDeepSeek, LegMistral, LegDSFlash, LegGemini, LegKimi} {
		if mm, ok := legModels[l]; ok {
			out = append(out, struct{ Leg, Provider, Model string }{string(l), mm.Provider, mm.Model})
		}
	}
	return out
}

// applyLegModelEnv lets ops pin leg models without recompiling:
// <PREFIX>_PROVIDER / <PREFIX>_MODEL per registry leg (CAPTAIN_FREE_MODEL,
// CAPTAIN_GLM_PROVIDER, …; the zen free catalog rotates!).
func applyLegModelEnv() {
	for leg, mm := range legModels {
		sp := specs[leg]
		prefix := sp.EnvPrefix()
		if p := strings.TrimSpace(os.Getenv(prefix + "_PROVIDER")); p != "" {
			mm.Provider = p
		}
		if m := strings.TrimSpace(os.Getenv(prefix + "_MODEL")); m != "" {
			mm.Model = m
		}
		legModels[leg] = mm
	}
}

// directorModels overrides legModels when a leg acts as DIRECTOR (planner/
// judge) rather than worker. A worker's own bands - cheap and frontier - are
// the registry's Tiers (tiers.go). Two reasons a worker model can't judge:
//   - agentic tuning: coding-agent models keep narrating tool calls as prose
//     ("invoke Glob with pattern...") instead of returning plain JSON even
//     with tools disabled (observed live with xAI's grok-build-0.1) -
//     grok-4.7 is xAI's plain reasoning model and complies reliably. It's
//     also the default director on merit (4.7 replaced 4.6 on 2026-09-21).
//   - capability: gpt-5.3-codex-spark is the latency-optimized variant
//     (~56% SWE-Pro vs standard Codex's ~72%) - too weak to plan/assess, so
//     a codex director runs the standard model instead.
//
// Legs absent here use legModels. The claude leg needs no entry: as director
// it runs Claude Opus 5.5 via claude -p - the strongest judge on the Max
// subscription's own models, at the price of ~2 Max-quota calls per managed
// task. Cursor is not opencode-served; its /frontier model is
// cursorFrontierModel().
var directorModels = map[Leg]struct{ Provider, Model string }{
	LegGrok: {"xai", "grok-4.7"},
}

// ModelSpec returns the opencode provider/model a worker leg runs, so a
// frontend (the opencode fork) can execute the leg the brain selected. Claude
// has no opencode mapping (it runs via claude -p) and returns ok=false.
func ModelSpec(leg Leg) (provider, model string, ok bool) {
	mm, found := legModels[leg]
	return mm.Provider, mm.Model, found
}

func modelFor(leg Leg, asDirector bool) (struct{ Provider, Model string }, bool) {
	return modelForEffort(leg, asDirector, "")
}

// modelForEffort is modelFor with the request's effort: the effort's band
// (tiers.go) swaps in the leg's sibling on the same provider, so "/frontier
// /grok" runs grok-4.7 rather than the grok-build burner and "/save /codex"
// runs gpt-6-luna.
func modelForEffort(leg Leg, asDirector bool, effort Effort) (struct{ Provider, Model string }, bool) {
	if asDirector {
		if mm, ok := directorModels[leg]; ok {
			return mm, true
		}
	}
	mm, ok := legModels[leg]
	if !ok {
		return mm, false
	}
	if m := tierModel(leg, TierOf(effort)); m != "" {
		mm.Model = m
	}
	return mm, true
}

// cursorFrontierModel is the cursor-agent --model for /frontier (EffortMax):
// the cursor leg's frontier tier, Grok 4.7 at Extra High. Cursor encodes
// effort in the model id (no separate --effort).
// CAPTAIN_CURSOR_FRONTIER_MODEL pins it.
func cursorFrontierModel() string {
	if m := tierModel(LegCursor, TierFrontier); m != "" {
		return m
	}
	return "grok-4.7-xhigh"
}

// claudeModel is the claude -p --model below /frontier: the cheap tier
// (the sonnet alias) at low effort, CAPTAIN_CLAUDE_MODEL when pinned, else
// "" - Claude Code's own default, which is Opus 5.5 on a Max login.
func claudeModel(effort Effort) string {
	if TierOf(effort) == TierCheap {
		if m := tierModel(LegClaude, TierCheap); m != "" {
			return m
		}
	}
	return strings.TrimSpace(os.Getenv(specs[LegClaude].EnvPrefix() + "_MODEL"))
}

// codexCLIModel is the codex exec -m for this effort: the cheap tier at low,
// the frontier tier at max when one is set, else CAPTAIN_CODEX_CLI_MODEL or
// the registry's model (gpt-6-astra).
func codexCLIModel(effort Effort) string {
	if m := tierModel(LegCodexCLI, TierOf(effort)); m != "" {
		return m
	}
	if m := strings.TrimSpace(os.Getenv("CAPTAIN_CODEX_CLI_MODEL")); m != "" {
		return m
	}
	if m := specs[LegCodexCLI].Model; m != "" {
		if m == "gpt-6-astra" {
			if model := cachedAstra6Model(); model != "" {
				return model
			}
		}
		return m
	}
	return "gpt-6-astra"
}

// codexLegModel is the codex exec -m for a Codex CLI leg: codex-cli follows
// codexCLIModel; codex and luna (one login, 2026-11-10) take their effort's
// tier, else CAPTAIN_<LEG>_MODEL, else the registry's model.
func codexLegModel(l Leg, effort Effort) string {
	if l == LegCodexCLI || l == "" {
		return codexCLIModel(effort)
	}
	if m := tierModel(l, TierOf(effort)); m != "" {
		return m
	}
	s := specs[l]
	if m := strings.TrimSpace(os.Getenv(s.EnvPrefix() + "_MODEL")); m != "" {
		return m
	}
	if s.Model != "" {
		return s.Model
	}
	return codexCLIModel(effort)
}

// cursorModel picks the cursor-agent --model for this request. Empty means
// leave the CLI default (today "auto"). Only /frontier pins a model unless
// CAPTAIN_CURSOR_MODEL is set.
// cursorFamilies are the model families cursor-agent exposes at more than
// one effort, with the name each rung goes by (`cursor-agent --list-models`,
// 2026-09-22). A family not listed here is used as a full name.
var cursorFamilies = map[string]map[Effort]string{
	"grok-4.7":        {EffortLow: "grok-4.7-low", EffortMedium: "grok-4.7-medium", EffortHigh: "grok-4.7-high", EffortXHigh: "grok-4.7-xhigh"},
	"cursor-grok-4.6": {EffortLow: "cursor-grok-4.6-low", EffortMedium: "cursor-grok-4.6-medium", EffortHigh: "cursor-grok-4.6-high", EffortXHigh: "cursor-grok-4.6-xhigh"},
	"gpt-5.3-codex":   {EffortLow: "gpt-5.3-codex-low", EffortMedium: "gpt-5.3-codex", EffortHigh: "gpt-5.3-codex-high", EffortXHigh: "gpt-5.3-codex-xhigh"},
}

// cursorModel pins cursor-agent's model per effort (stage 3). Cursor's own
// "auto" router picked a model captain never learned the name of, so a
// cursor run could not be attributed to a version and its effort knob did
// nothing. CAPTAIN_CURSOR_MODEL names the family (default grok-4.7, the
// family /frontier already pins); a listed family takes the rung the effort
// asks for, a full name is used as is, and "auto" restores Cursor's router.
// Max is the frontier tier, low the cheap one (Composer 2.5, Cursor's own
// model, lighter on the plan than any grok rung).
func cursorModel(effort Effort) string {
	switch TierOf(effort) {
	case TierFrontier:
		return cursorFrontierModel()
	case TierCheap:
		if m := tierModel(LegCursor, TierCheap); m != "" {
			return m
		}
	}
	base := strings.TrimSpace(os.Getenv("CAPTAIN_CURSOR_MODEL"))
	if base == "" {
		base = "grok-4.7"
	}
	if strings.EqualFold(base, "auto") {
		return ""
	}
	rungs, ok := cursorFamilies[base]
	if !ok {
		return base
	}
	if effort == "" {
		effort = EffortMedium
	}
	if m := rungs[effort]; m != "" {
		return m
	}
	return rungs[EffortMedium]
}

// OpencodeDispatcher drives a local `opencode serve` (spawning it on demand
// in the current working directory) and claude -p for the Claude leg.
// Title names the worker's session so it shows up as its own tab in
// `opencode attach` (w-<model>-<#>); Claude-leg output is mirrored into a
// titled session via noReply posts so it gets a tab too.
type OpencodeDispatcher struct {
	firstTextAt atomic.Int64
	BaseURL     string
	Dir         string // the workspace the worker session is pinned to ("" = DefaultWorkspace)
	Effort      Effort // the request's effort, sent as the message's variant when the model offers one
	Steer       *Steer // the turn's /btw handle: a note sent mid-run is POSTed to the busy session, which merges it into the running turn (steer.go)
	SessionID   string
	Title       string
	Client      *http.Client
	Spawn       bool          // spawn opencode serve if the port is closed
	Live        bool          // stream worker output to the terminal via the SSE event bus
	OnDelta     func(string)  // if set, text deltas go here (brain SSE) instead of stdout - live token streaming for the opencode legs
	OnStatus    func(string)  // if set, tool activity goes here (brain progress feed) instead of stderr
	NoTools     bool          // disable all tools: plain chat completion (director calls)
	AsDirector  bool          // use directorModels instead of legModels for this leg, if an override exists
	Timeout     time.Duration // per-message deadline; on expiry the session is aborted server-side
	Ceiling     time.Duration // when > Timeout: a PROGRESSING run extends past Timeout, dying only here (progress-aware cap)

	// StallTimeout aborts a turn whose session shows no event-bus activity for
	// this long (0 = disabled). Needs the event stream (Live/OnDelta), which is
	// what observes activity; without it only the hard Timeout applies.
	StallTimeout time.Duration
	lastActivity atomic.Int64 // unix nanos of the last event seen for this session

	// Everything the worker streamed, so a run that hits the hard cap can still
	// hand back what it produced instead of nothing (live 2026-07-30).
	amu             sync.Mutex
	acc             strings.Builder
	sawOutput       atomic.Bool  // the model actually started producing (text/reasoning/tool), not just a session bookkeeping event
	lastFingerprint string       // REST cross-check state (watchdog goroutine only)
	activeTools     atomic.Int32 // tool parts currently "running": the legitimate reason a worker goes quiet
	// maxGap is the longest silence between two events once the model had
	// started producing: how long this model thinks between steps.
	maxGap atomic.Int64
}

func NewDispatcher(port int) *OpencodeDispatcher {
	return &OpencodeDispatcher{
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		Client:  &http.Client{Timeout: 30 * time.Minute},
		// CAPTAIN_OPENCODE_SPAWN=0: never start a serve (the test suites set
		// it). A test that reached the live port while the real serve was
		// down spawned one with the test's throwaway HOME - no auth, no
		// providers - and the brain adopted it: every opencode leg then died
		// with "create opencode session" / "User not found" (2026-09-18).
		Spawn: os.Getenv("CAPTAIN_OPENCODE_SPAWN") != "0",
	}
}

// ModelID returns the model identifier a leg runs, for worker tab names.
func ModelID(l Leg) string { return ModelIDAt(l, "") }

// ModelIDAt is ModelID with the request's effort, so a /frontier cursor or
// grok run names the model it actually dispatched (grok-4.7-xhigh / grok-4.7).
func ModelIDAt(l Leg, effort Effort) string {
	if l == LegFrontier {
		return frontierModelID()
	}
	switch specs[l].Transport {
	case TransportCursorCLI:
		if m := cursorModel(effort); m != "" {
			return m
		}
	case TransportClaudeCLI:
		if effort == EffortMax {
			return frontierModelID()
		}
		if m := claudeModel(effort); m != "" {
			return "claude-" + strings.TrimPrefix(m, "claude-")
		}
	case TransportCodexCLI:
		return codexLegModel(l, effort)
	case TransportGrokCLI:
		return grokCLIModel()
	case TransportGeminiCLI:
		return geminiLegModel(l)
	case TransportErgoCLI:
		return ergoCLIModel()
	}
	if mm, ok := modelForEffort(l, false, effort); ok {
		return mm.Model
	}
	if s, ok := specs[l]; ok {
		return s.Model
	}
	return string(l)
}

func (d *OpencodeDispatcher) Run(leg Leg, task string) (res Result, err error) {
	if leg == LegLocal || specs[leg].Transport == TransportLocal {
		return Result{}, fmt.Errorf("local helper cannot run coding tasks")
	}
	if d.Dir == "" {
		d.Dir = DefaultWorkspace().Dir
	}
	// Route by TRANSPORT, not by leg id. A leg-id switch knew claude and
	// cursor and sent every other CLI leg into modelForEffort, which is
	// populated for TransportOpencode specs only - so codex-cli died here with
	// `unknown leg "codex-cli"` (2026-09-22: the CLI ladder and fan-out call
	// this path) while the streaming path, which already switched on the
	// transport, ran it fine. A CLI transport added later routes here too.
	switch specs[leg].Transport {
	case TransportClaudeCLI:
		// Mirror the claude -p exchange into a titled opencode session so the
		// Claude worker gets a tab like everyone else (best-effort).
		if err := d.EnsureServer(); err == nil && d.ensureSession() == nil {
			if err := d.Note("## brief\n\n" + task); err != nil {
				fmt.Fprintf(os.Stderr, "captain: unable to post claude brief: %v\n", err)
			}
		}
		res, err := runClaude(d.Dir, task)
		if err == nil {
			if err := d.Note("## result\n\n" + res.Text); err != nil {
				fmt.Fprintf(os.Stderr, "captain: unable to post claude result: %v\n", err)
			}
		} else {
			if err := d.Note("## error\n\n" + err.Error()); err != nil {
				fmt.Fprintf(os.Stderr, "captain: unable to post claude error: %v\n", err)
			}
		}
		return res, err
	case TransportCursorCLI:
		text, err := runCursorModel(d.Dir, task, cursorModel(d.Effort))
		return Result{Text: text}, err
	case TransportCodexCLI:
		// Same wrapper the streaming path uses: it classifies its own
		// failures (classifyCodexCLIFailure), so a dead `codex login` arrives
		// as a typed provider fault instead of an opaque dead end.
		return runCodexCLIStreamLeg(leg, d.Dir, task, d.Timeout, d.Ceiling, d.OnDelta, d.OnStatus, d.Effort, d.Steer)
	case TransportGrokCLI:
		return runGrokCLIStream(d.Dir, task, d.Timeout, d.Ceiling, d.OnDelta, d.OnStatus, d.Steer, nil)
	case TransportGeminiCLI:
		return runGeminiCLIStreamLeg(leg, d.Dir, task, d.Timeout, d.Ceiling, d.OnDelta, d.OnStatus, d.Steer, geminiLegTarget(leg, d.Effort))
	case TransportErgoCLI:
		return runErgoCLIStream(d.Dir, task, d.Timeout, d.Ceiling, d.OnDelta, d.OnStatus, d.Steer, nil)
	case TransportOpencodeShell:
		base := d.Timeout
		if base <= 0 {
			base = workerTimeout()
		}
		return runOpenShell(d.Dir, task, base, d.Ceiling, d.Steer)
	case TransportSystemOne:
		// A decision leg cannot take a task. Every dispatch path is guarded
		// before this point; this is the backstop for the one that is not.
		return Result{}, fmt.Errorf("/%s is a %w - `captain jev classify <task>` asks it a question", leg, ErrDecisionLeg)
	}
	mm, ok := modelForEffort(leg, d.AsDirector, d.Effort)
	if !ok {
		if _, known := specs[leg]; !known {
			return Result{}, fmt.Errorf("unknown leg %q - `captain legs` lists the ones this build knows", leg)
		}
		return Result{}, fmt.Errorf("leg %q has no model for effort %q - check its registry entry (`captain legs`)", leg, d.Effort)
	}
	if err := d.EnsureServer(); err != nil {
		return Result{}, err
	}
	if err := d.ensureSession(); err != nil {
		return Result{}, err
	}
	start := time.Now()
	d.firstTextAt.Store(0)
	// File which task this session served, so the action gate's screenings
	// of this run's tools can be joined to its outcome (gate_sessions.go).
	defer func(session string) {
		AppendGateSession(GateSession{Session: session, TaskID: d.Steer.Task(), Start: start, End: time.Now()})
	}(d.SessionID)
	var streamed bool
	// The event bus is not just an output channel - it is the ONLY activity
	// sensor (stall watchdog), the source of tool-activity statuses, and what
	// fills the partial-output buffer. Starting it only when someone wanted the
	// TEXT meant the workflow and team paths (which pass onDelta=nil so worker
	// text never reaches the answer) ran with NO stall detection at all: a dead
	// xAI session sat 9 minutes untouched, bounded only by the 15m hard cap
	// (live 2026-07-31).
	if d.Live || d.OnDelta != nil || d.OnStatus != nil || d.StallTimeout > 0 {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		conn := make(chan bool, 1)
		go d.streamEvents(ctx, conn)
		select {
		case streamed = <-conn:
		case <-time.After(2 * time.Second):
		}
	}
	payload := map[string]any{
		"model": map[string]string{"providerID": mm.Provider, "modelID": mm.Model},
		"parts": []map[string]string{{"type": "text", "text": task}},
	}
	// The request's effort, as the reasoning variant this model offers
	// (glm: low/high/max, grok-4.7: low…xhigh; none for grok-build, kimi).
	if d.Effort != "" {
		if v := d.Effort.Variant(opencodeVariants(d.BaseURL, mm.Provider, mm.Model)); v != "" {
			payload["variant"] = v
		}
	}
	if d.NoTools {
		payload["tools"] = map[string]bool{"*": false}
	} else {
		// Headless worker: the interactive `question` tool blocks the session
		// forever waiting for a TUI answer that never comes (nobody is attached to
		// this opencode serve). Disable it so the worker proceeds on its own
		// judgment instead of hanging. This is the #1 cause of captain "stuck".
		payload["tools"] = map[string]bool{"question": false}
	}
	body, _ := json.Marshal(payload)
	// /btw: a second message POSTed to a busy session is merged into the
	// running turn (the pending POST below returns the merged answer, this
	// one's is a duplicate and dropped). Attached for as long as the run
	// lasts; a note landing in the instant between the turn ending and the
	// detach becomes a stray extra turn nobody reads - the queued TUI copy
	// still runs it, so nothing is lost.
	if d.Steer != nil {
		inject := func(note string) error {
			np := map[string]any{
				"model": payload["model"],
				"tools": payload["tools"],
				"parts": []map[string]string{{"type": "text", "text": SteerLine(note)}},
			}
			if v, ok := payload["variant"]; ok {
				np["variant"] = v
			}
			nb, _ := json.Marshal(np)
			go func() {
				resp, err := d.Client.Post(d.BaseURL+"/session/"+d.SessionID+"/message", "application/json", bytes.NewReader(nb))
				if err == nil {
					io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
					resp.Body.Close()
				}
			}()
			if d.OnStatus != nil {
				d.OnStatus("btw from the user taken: " + truncateStr(strings.TrimSpace(note), 120))
			}
			return nil
		}
		defer d.Steer.Attach(leg, inject)()
	}
	// Without telemetry we cannot tell "working" from "dead", so a blind run gets
	// a much shorter leash than a watched one - the retry-on-fresh-session path
	// recovers most wedges, and 15 minutes of silence helps nobody.
	effTimeout := d.Timeout
	if !streamed && d.StallTimeout > 0 {
		if bt := blindTimeout(); effTimeout == 0 || bt < effTimeout {
			effTimeout = bt
		}
		fmt.Fprintf(os.Stderr, "captain: %s worker has no event stream - running blind with a %s cap (no stall detection)\n", leg, effTimeout)
	}
	ctx := context.Background()
	var capped atomic.Bool
	if effTimeout > 0 {
		var cancel context.CancelFunc
		if streamed {
			// Progress-aware cap (2026-08-24): a worker the event stream shows
			// MOVING is not killed at the base cap - a healthy long team/wf
			// worker must outlive 15m. Quiet past the base cap dies (the
			// stall watchdog usually got there first); a tool in flight is
			// not quiet (toolRunTimeout). Ceiling, when set, is an absolute
			// stop - none by default (2026-09-12: a productive 31-minute run
			// was cut mid-task).
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			d.lastActivity.Store(time.Now().UnixNano())
			go func(kctx context.Context, kcancel context.CancelFunc, start time.Time) {
				poll := effTimeout / 4
				if poll > 10*time.Second {
					poll = 10 * time.Second
				}
				if poll < 50*time.Millisecond {
					poll = 50 * time.Millisecond
				}
				t := time.NewTicker(poll)
				defer t.Stop()
				for {
					select {
					case <-kctx.Done():
						return
					case <-t.C:
						el := time.Since(start)
						quiet := time.Since(time.Unix(0, d.lastActivity.Load()))
						// The same adaptive window the stall watchdog uses: a
						// model that thinks for minutes between steps is not
						// quiet after 90s. The fixed window cut a ledger-app
						// run at 26m30s, 99s into a think, after earlier
						// three-minute gaps (2026-10-03).
						window := idleWindowFor(leg, time.Duration(d.maxGap.Load()))
						if d.activeTools.Load() > 0 {
							window = toolRunTimeout()
						}
						if (d.Ceiling > 0 && el >= d.Ceiling) || (el >= effTimeout && quiet >= window) {
							capped.Store(true)
							kcancel()
							return
						}
					}
				}
			}(ctx, cancel, time.Now())
		} else {
			ctx, cancel = context.WithTimeout(ctx, effTimeout)
			defer cancel()
		}
	}
	// Stall watchdog: the hard Timeout above caps total turn time, but the
	// incident class it misses is a turn that WEDGES - the server-side
	// generation stops (a tool part stuck "running", a dead provider stream)
	// and /message just never returns. The event stream observes the session's
	// real activity, so: no events for StallTimeout → abort the generation
	// server-side. The abort is what unblocks everything - opencode finalizes
	// the turn and the pending /message POST returns (MessageAbortedError);
	// cancelling only our request would leave the server-side turn wedged.
	// Cancel is kept as a fallback for a server too dead to answer the abort.
	// Only armed when the event stream connected (it's the activity sensor).
	var stalled atomic.Bool
	var stalledWindow atomic.Int64 // the window that actually fired, for the error text
	var stalledKind atomic.Int32   // which of the windows it was (stallKind*)
	if d.StallTimeout > 0 && streamed {
		// A worker that has produced NOTHING is diagnosed faster than one that
		// went quiet mid-work: waiting the full stall window twice cost 8 minutes
		// before a dead xAI session was rerouted, on a "condense this to 200
		// words" task (live 2026-07-30). Once any event arrives, the normal
		// window applies - a several-minute silent tool run is legitimate.
		var stallCancel context.CancelFunc
		ctx, stallCancel = context.WithCancel(ctx)
		defer stallCancel()
		watchCtx := ctx
		d.lastActivity.Store(time.Now().UnixNano())
		go func() {
			poll := d.StallTimeout / 4
			if poll > time.Second {
				poll = time.Second
			}
			// Baseline the REST fingerprint up front: on window expiry only a
			// CHANGE proves progress. (Baselining lazily at first expiry would
			// count the baseline itself as progress and double every window.)
			d.lastFingerprint, _ = d.sessionFingerprint()
			t := time.NewTicker(poll)
			defer t.Stop()
			for {
				select {
				case <-watchCtx.Done():
					return
				case <-t.C:
					// Three windows, by what the worker is actually doing:
					//   never started generating → firstEventTimeout (90s)
					//   quiet with NO tool running → idleTimeout (90s), at most StallTimeout
					//   quiet WITH a tool running → toolRunTimeout (12m): a build
					//     or a test suite is silent for minutes, and opencode
					//     itself bounds a tool at 10m - past that it is wedged.
					//     (`cargo test --release` used to be aborted at 4m, live
					//     2026-09-12.)
					silent := d.StallTimeout
					if f := legIdleFloor(leg); f > silent {
						silent = f
					}
					window, kind := silent, stallKindSilent
					switch {
					case !d.sawOutput.Load():
						window, kind = firstEventTimeout(), stallKindFirst
					case d.activeTools.Load() <= 0:
						window, kind = idleWindowFor(leg, time.Duration(d.maxGap.Load())), stallKindIdle
					}
					if window >= silent {
						window, kind = silent, stallKindSilent // the full window fired, whatever the phase
					}
					if d.sawOutput.Load() && d.activeTools.Load() > 0 && toolRunTimeout() > window {
						window, kind = toolRunTimeout(), stallKindSilent
					}
					if time.Since(time.Unix(0, d.lastActivity.Load())) <= window {
						continue
					}
					// The bus says silence - verify before killing: a dead
					// /event bus made every long run look stalled for a week
					// (2026-08-07). If REST shows the session advancing, the
					// bus is lying: reset the clock and keep waiting.
					// Before the first token, the only REST change is our own
					// user message being saved: that is not the model working.
					// Counting it stretched kimi's 90s first-event window to
					// the full 4m stall, twice (a fresh-session retry), so a
					// simple prompt waited 8 minutes for a dead NIM (2026-09-18).
					if fp, ok := d.sessionFingerprint(); ok && fp != d.lastFingerprint && (d.sawOutput.Load() || d.sessionHasAssistantOutput()) {
						fmt.Fprintf(os.Stderr, "captain: %s session advancing over REST while the event bus is silent - bus degraded, not a stall\n", d.SessionID)
						d.lastFingerprint = fp
						d.lastActivity.Store(time.Now().UnixNano())
						d.sawOutput.Store(true) // REST progress counts as output
						continue
					}
					stalled.Store(true)
					stalledWindow.Store(int64(window))
					stalledKind.Store(kind)
					d.abort() // server-side finalize → the pending POST returns
					grace := d.StallTimeout
					if grace > 10*time.Second {
						grace = 10 * time.Second
					}
					select {
					case <-watchCtx.Done(): // POST returned; Run is unwinding
					case <-time.After(grace):
						stallCancel() // server didn't even honor the abort - force our side open
					}
					return
				}
			}
		}()
	}
	// /interrupt with no channel taken (or the grace over): end the run and
	// keep what streamed (steer.go). The server-side generation is aborted too.
	ctx, stopped, detachStop := interruptible(ctx, d.Steer, leg)
	defer detachStop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.BaseURL+"/session/"+d.SessionID+"/message", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	// No client timeout on the run itself: the caps above bound it. The
	// client's 30-minute timeout killed every opencode run at exactly 30m0s,
	// mid-tool, whatever the progress-aware cap said (three step runs on
	// 2026-10-03).
	run := *d.Client
	run.Timeout = 0
	// From here the provider may be billing. The POST answers with the last
	// assistant message only, so whatever this run returns - an answer, a
	// stall, a cap, an error - carries the session's own bill: every step's
	// cost and tokens, its subagents' sessions included (opencode_bill.go).
	defer func() { d.applyBill(&res, start, err) }()
	resp, err := run.Do(req)
	if err != nil {
		if stopped.Load() {
			d.abort()
			return Result{Text: d.streamed(), Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: streamed},
				fmt.Errorf("%s/%s stopped after %s: %w", mm.Provider, mm.Model, time.Since(start).Round(time.Second), ErrInterrupted)
		}
		if stalled.Load() {
			window := time.Duration(stalledWindow.Load())
			what := stallWhat(stalledKind.Load())
			return Result{}, fmt.Errorf("%s/%s: %w - %s for %s", mm.Provider, mm.Model, ErrWorkerStalled, what, window)
		}
		if errors.Is(err, context.DeadlineExceeded) || capped.Load() {
			d.abort() // stop the server-side generation too
			if !streamed && d.StallTimeout > 0 {
				// Blind cap: treat as a stall so the caller retries on a fresh
				// session and can reroute, rather than surfacing a dead end.
				return Result{}, fmt.Errorf("%s/%s: %w - no telemetry and nothing returned within %s",
					mm.Provider, mm.Model, ErrWorkerStalled, effTimeout)
			}
			// Say what happened: how long it ran, past which budget. "did
			// not finish within 15m0s" on a 30-minute run read as a lie.
			why := fmt.Errorf("%s/%s ran %s and went quiet past its %s budget: %w", mm.Provider, mm.Model,
				time.Since(start).Round(time.Second), d.Timeout, ErrWorkerTimeout)
			if partial := d.streamed(); partial != "" {
				return Result{Text: partial, Partial: true}, why
			}
			return Result{}, why
		}
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return Result{}, ErrRateLimited
	}
	if resp.StatusCode == http.StatusNotFound {
		// A persisted ThreadRef pointing at a session the server no longer
		// has (deleted, or state lost) - distinct from an ordinary error so
		// the caller can self-heal instead of leaving the leg permanently
		// broken. Body shape differs from the normal message response
		// (`{"name":"NotFoundError",...}`), so this must be checked before
		// decoding into the expected shape below.
		return Result{}, ErrSessionNotFound
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		if stalled.Load() {
			// The watchdog's own abort finalized the turn as an error
			// status: report the stall, not the abort artifact.
			window := time.Duration(stalledWindow.Load())
			what := stallWhat(stalledKind.Load())
			return Result{}, fmt.Errorf("%s/%s: %w - %s for %s", mm.Provider, mm.Model, ErrWorkerStalled, what, window)
		}
		// A non-200 used to skip the classifier entirely: it matched no
		// sentinel, so the leg was never benched and the next turn tried it
		// again - nine unconfigured legs, every run (2026-09-22). The body
		// itself says only "UnknownError", so resolve its ref against the
		// serve's log first and classify on what that says.
		raw := json.RawMessage(body)
		detail := opencodeLogDetail(opencodeErrorRef(raw))
		if err := classifyOpencodeError(mm.Provider, mm.Model, raw, detail); err != nil {
			return Result{}, err
		}
		if detail != "" {
			return Result{}, fmt.Errorf("%s/%s: opencode HTTP %d: %s", mm.Provider, mm.Model, resp.StatusCode, detail)
		}
		// The serve kept the cause to itself and had not flushed it yet. Say
		// where it lands rather than handing back a ref that means nothing.
		if ref := opencodeErrorRef(raw); ref != "" {
			return Result{}, fmt.Errorf("%s/%s: opencode HTTP %d - the serve logged the cause under %s in %s",
				mm.Provider, mm.Model, resp.StatusCode, ref, opencodeLogPath())
		}
		return Result{}, fmt.Errorf("%s/%s: opencode HTTP %d: %s", mm.Provider, mm.Model, resp.StatusCode, string(body))
	}
	var msg struct {
		Info struct {
			Error      json.RawMessage `json:"error"`
			ModelID    string          `json:"modelID"`
			ProviderID string          `json:"providerID"`
			Tokens     struct {
				Total  int  `json:"total"`
				Input  *int `json:"input"`
				Output *int `json:"output"`
				Cache  struct {
					Read  *int `json:"read"`
					Write *int `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
		} `json:"info"`
		Parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&msg); err != nil {
		return Result{}, fmt.Errorf("decode opencode response: %w", err)
	}
	if len(msg.Info.Error) > 0 && string(msg.Info.Error) != "null" {
		hdrs := extractResponseHeaders(msg.Info.Error)
		if err := classifyOpencodeError(mm.Provider, mm.Model, msg.Info.Error, ""); err != nil {
			return Result{Headers: hdrs}, err
		}
		if stalled.Load() {
			// The error is the watchdog's own abort finalizing the wedged turn
			// (MessageAbortedError) - report the stall, not the abort artifact.
			window := time.Duration(stalledWindow.Load())
			what := stallWhat(stalledKind.Load())
			return Result{Headers: hdrs}, fmt.Errorf("%s/%s: %w - %s for %s", mm.Provider, mm.Model, ErrWorkerStalled, what, window)
		}
		return Result{Headers: hdrs}, fmt.Errorf("opencode error: %s", string(msg.Info.Error))
	}
	var out strings.Builder
	for _, p := range msg.Parts {
		if p.Type == "text" {
			out.WriteString(p.Text)
		}
	}
	var ttft *int64
	if at := d.firstTextAt.Load(); at > 0 {
		ms := time.Unix(0, at).Sub(start).Milliseconds()
		ttft = &ms
	}
	return Result{TTFTMs: ttft, Text: out.String(), Tokens: msg.Info.Tokens.Total, DurationMs: time.Since(start).Milliseconds(), Streamed: streamed,
		TokenUsage: &TokenUsage{Input: msg.Info.Tokens.Input, Output: msg.Info.Tokens.Output, CacheRead: msg.Info.Tokens.Cache.Read, CacheWrite: msg.Info.Tokens.Cache.Write, Source: "opencode", Scope: "final_message"},
		Model:      observedOpencodeModel(msg.Info.ProviderID, msg.Info.ModelID)}, nil
}

// busEvent is one line of the opencode event bus: flat on /event, wrapped in
// a payload on /global/event.
type busEvent struct {
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	Properties struct {
		SessionID string          `json:"sessionID"`
		PartID    string          `json:"partID"`
		Field     string          `json:"field"`
		Delta     string          `json:"delta"`
		Part      json.RawMessage `json:"part"`
	} `json:"properties"`
}

// openEvents connects to one SSE endpoint of the serve; the body lives for
// the whole run.
func (d *OpencodeDispatcher) openEvents(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{}).Do(req) // no timeout: lives for the whole run
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	return resp, nil
}

// streamEvents tails the opencode SSE bus and live-prints this session's
// generation: text deltas to stdout, tool activity to stderr - the same feed
// the opencode TUI renders. Reports initial connect success on conn.
func (d *OpencodeDispatcher) streamEvents(ctx context.Context, conn chan<- bool) {
	// /global/event carries every directory's events, each wrapped in
	// {directory, project, payload}. /event is scoped to the serve's OWN
	// instance - the folder it was started in - so a worker session pinned to
	// any other folder was invisible on it: no deltas, no tool statuses, and
	// the stall watchdog blind ("bus degraded" on every ash run while the
	// serve sat in QMX; on every run once the serve moved to captain's own
	// dir, 2026-09-12). /event stays as the fallback for a serve without the
	// global bus.
	resp, err := d.openEvents(ctx, "/global/event")
	if err != nil {
		resp, err = d.openEvents(ctx, "/event")
	}
	if err != nil {
		conn <- false
		return
	}
	conn <- true
	defer resp.Body.Close()

	partTypes := map[string]string{}
	toolSeen := map[string]bool{}
	toolRunning := map[string]bool{}
	toolDone := map[string]bool{}
	narrated := map[string]bool{}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var e busEvent
		raw := []byte(strings.TrimPrefix(line, "data:"))
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if len(e.Payload) > 0 { // the global bus envelope: the event is inside
			if json.Unmarshal(e.Payload, &e) != nil {
				continue
			}
		}
		if e.Properties.SessionID != d.SessionID {
			continue
		}
		// Any event for this session is proof of life for the stall watchdog.
		now := time.Now().UnixNano()
		if prev := d.lastActivity.Swap(now); prev > 0 && d.sawOutput.Load() && now-prev > d.maxGap.Load() {
			d.maxGap.Store(now - prev)
		}
		switch e.Type {
		case "message.part.updated":
			var p struct {
				ID    string `json:"id"`
				Type  string `json:"type"`
				Tool  string `json:"tool"`
				Text  string `json:"text"` // text / reasoning parts carry their content so far
				State struct {
					Status string          `json:"status"`
					Title  string          `json:"title"`
					Input  json.RawMessage `json:"input"`
					Output string          `json:"output"`
					Error  string          `json:"error"`
				} `json:"state"`
			}
			if json.Unmarshal(e.Properties.Part, &p) != nil {
				continue
			}
			// The worker's own words between tools, when nobody streams the
			// text itself; a command's result under its start line.
			if p.Type == "text" && d.OnDelta == nil && d.OnStatus != nil && !narrated[p.ID] && len(p.Text) >= 40 {
				if s := Narration(p.Text); s != "" {
					narrated[p.ID] = true
					d.OnStatus(s)
				}
			}
			if p.Type == "tool" && d.OnStatus != nil && toolSeen[p.ID] && !toolDone[p.ID] && (p.State.Status == "completed" || p.State.Status == "error") {
				toolDone[p.ID] = true
				out := p.State.Output
				if p.State.Error != "" {
					out = p.State.Error
				}
				d.Steer.RecordStep(Step{Tool: p.Tool, Input: stepInput(p.State.Title, p.State.Input), Output: out, Failed: p.State.Status == "error"})
				if p.Tool == "bash" || p.State.Status == "error" {
					out := p.State.Output
					if p.State.Status == "error" && p.State.Error != "" {
						out = p.State.Error
					}
					if s := Outcome(out, 0, p.State.Status == "error"); s != "" {
						d.OnStatus(s)
					}
				}
			}
			partTypes[p.ID] = p.Type
			// Generation actually started (as opposed to session bookkeeping):
			// this is what distinguishes "working quietly" from "dead on arrival".
			switch p.Type {
			case "text", "reasoning", "tool":
				d.sawOutput.Store(true)
			}
			// Track in-flight tools: silence WITH a tool running is a build or a
			// test suite; silence with none is a dead stream (live 2026-07-30: an
			// xAI session emitted a little, then nothing, and got the full 4m).
			if p.Type == "tool" {
				switch p.State.Status {
				case "running":
					if !toolRunning[p.ID] {
						toolRunning[p.ID] = true
						d.activeTools.Add(1)
					}
				case "completed", "error", "aborted":
					if toolRunning[p.ID] {
						delete(toolRunning, p.ID)
						d.activeTools.Add(-1)
					}
				}
			}
			if p.Type == "tool" && p.State.Status == "running" && !toolSeen[p.ID] {
				toolSeen[p.ID] = true
				detail := opencodeToolDetail(p.State.Title, p.State.Input)
				if d.OnStatus != nil {
					d.OnStatus(StatusInput(workerStatus(p.Tool, detail), string(p.State.Input))) // brain progress feed → the TUI
				} else {
					fmt.Fprintf(os.Stderr, "\n  ⚙ %s %s\n", p.Tool, detail)
				}
			}
		case "message.part.delta":
			d.sawOutput.Store(true)
			if e.Properties.Field != "text" {
				continue
			}
			if t, known := partTypes[e.Properties.PartID]; known && t != "text" {
				continue // reasoning/tool deltas stay off the answer stream
			}
			if e.Properties.Delta != "" {
				d.firstTextAt.CompareAndSwap(0, time.Now().UnixNano())
			}
			d.amu.Lock()
			d.acc.WriteString(e.Properties.Delta)
			d.amu.Unlock()
			if d.OnDelta != nil {
				d.OnDelta(e.Properties.Delta) // stream into the brain's SSE response
			} else {
				fmt.Print(e.Properties.Delta) // terminal live-print (CLI)
			}
		}
	}
}

// sessionFingerprint polls the session's messages over REST and returns a
// cheap digest of their current state. The /event bus is the fast activity
// sensor, but it can die silently (2026-08-07: server.connected then nothing,
// for a week) - REST is the ground truth the watchdog verifies against before
// killing a run.
func (d *OpencodeDispatcher) sessionFingerprint() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.BaseURL+"/session/"+d.SessionID+"/message", nil)
	if err != nil {
		return "", false
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return "", false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", false
	}
	// Hash CONTENT only. The raw JSON carries ticking timestamps and token
	// counters, which made the fingerprint "progress" on every poll - the
	// watchdog never fired again and a failing stage crawled 45 minutes to the
	// hard cap (2026-08-07). Part text and tool state are what progress means.
	var msgs []struct {
		Parts []struct {
			Type  string `json:"type"`
			Text  string `json:"text"`
			Tool  string `json:"tool"`
			State struct {
				Status string `json:"status"`
			} `json:"state"`
		} `json:"parts"`
	}
	h := sha256.New()
	if json.Unmarshal(body, &msgs) == nil {
		for _, m := range msgs {
			for _, p := range m.Parts {
				fmt.Fprintf(h, "%s|%s|%s|%s\n", p.Type, p.Text, p.Tool, p.State.Status)
			}
		}
	} else {
		h.Write(body) // unknown shape: raw hash is better than nothing
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:12]), true
}

// sessionHasAssistantOutput reports whether the session holds any assistant
// part at all - text, reasoning or a tool call - as opposed to only the user
// turns captain posted. The first-event REST cross-check needs this
// distinction (see the watchdog).
func (d *OpencodeDispatcher) sessionHasAssistantOutput() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.BaseURL+"/session/"+d.SessionID+"/message", nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return false
	}
	defer resp.Body.Close()
	var msgs []struct {
		Info struct {
			Role string `json:"role"`
		} `json:"info"`
		Parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&msgs) != nil {
		return false
	}
	for _, m := range msgs {
		if m.Info.Role != "assistant" {
			continue
		}
		for _, p := range m.Parts {
			switch p.Type {
			case "text", "reasoning":
				if strings.TrimSpace(p.Text) != "" {
					return true
				}
			case "tool", "tool_use", "tool-invocation":
				return true
			}
		}
	}
	return false
}

// streamed returns everything this session has emitted so far.
func (d *OpencodeDispatcher) streamed() string {
	d.amu.Lock()
	defer d.amu.Unlock()
	return strings.TrimSpace(d.acc.String())
}

// opencodeErrorText extracts the parts of an opencode error JSON that are safe
// to CLASSIFY on: the error name, its message, and the upstream status code.
// The raw blob also embeds upstream response HEADERS (x-ratelimit-*) and other
// metadata - matching "rate" against the whole blob once turned an NVIDIA 404
// (model not found) into a bogus 30-minute rate-limit cooldown (2026-07-18).
// Falls back to the raw string only when the shape doesn't parse.
func opencodeErrorText(raw json.RawMessage) string {
	var e struct {
		Name string `json:"name"`
		Data struct {
			Message    string `json:"message"`
			StatusCode int    `json:"statusCode"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &e) == nil && (e.Name != "" || e.Data.Message != "") {
		return strings.ToLower(fmt.Sprintf("%s %s %d", e.Name, e.Data.Message, e.Data.StatusCode))
	}
	return strings.ToLower(string(raw))
}

// classifyOpencodeError maps an opencode error blob to a leg error class, so
// the reroute net and the bench policy see a typed fault instead of a string.
// `detail` is the serve log's line for this error when one was resolved (the
// HTTP-500 path); it is classified alongside the blob because a 500 body says
// only "UnknownError: Unexpected server error".
//
// Returns nil when nothing matches: an unclassified error is the caller's to
// describe, and inventing a class for it is how an NVIDIA 404 once became a
// 30-minute rate-limit cooldown (2026-07-18).
func classifyOpencodeError(provider, model string, raw json.RawMessage, detail string) error {
	e := opencodeErrorText(raw)
	// When the serve's log answered, IT is the cause: the blob it returned
	// says only "UnknownError: Unexpected server error", which explains
	// nothing and would just pad the message.
	cause := detail
	if cause == "" {
		cause = opencodeErrorMessage(raw)
	}
	if detail != "" {
		e += " " + strings.ToLower(detail)
	}
	// Match the money/auth classes against the full blob (and the detail),
	// the rest against the classify-safe text.
	full := string(raw) + " " + detail
	switch {
	case opencodeStoreBusy(full):
		return fmt.Errorf("%s/%s: %w (another opencode process held it past the 5 s lock timeout)", provider, model, ErrOpencodeStoreBusy)
	// Provider-down BEFORE rate-limit: xAI's capacity errors ("currently at
	// capacity due to high demand") ship with HTTP 429, and matching "429"
	// first would bench the leg for the 30m quota window instead of the
	// short outage cooldown.
	case strings.Contains(e, "temporarily unavailable"), strings.Contains(e, "service unavailable"),
		strings.Contains(e, " 503"), strings.Contains(e, " 502"), strings.Contains(e, "bad gateway"),
		strings.Contains(e, "overloaded"), strings.Contains(e, "at capacity"), strings.Contains(e, "high demand"):
		return fmt.Errorf("%s/%s: %w: %s", provider, model, ErrProviderDown, e)
	// Money before quota: "depleted your monthly included credits" also says
	// "monthly", and a plan that needs paying is not a window that reopens in
	// 30 minutes.
	case providerBillingError(full):
		return fmt.Errorf("%s/%s: %w: %s", provider, model, ErrProviderBilling, truncateStr(e, 200))
	// Before rate: the check is on the provider's own sentence, which can
	// hold "rate" in a model or provider name.
	case modelNotServed(e):
		return fmt.Errorf("%s/%s: %w: %s", provider, model, ErrModelNotServed, cause)
	case strings.Contains(e, "rate"), strings.Contains(e, "429"), strings.Contains(e, "quota"), strings.Contains(e, "usage limit"):
		return ErrRateLimited
	case providerAuthError(full):
		return fmt.Errorf("%s/%s: %w (check the provider key): %s", provider, model, ErrProviderAuth, cause)
	// After auth: a missing key is an auth fault even when the serve reports
	// it as an unresolvable model.
	case providerNotConfigured(full):
		return fmt.Errorf("%s/%s: %w - `opencode auth login` for %q, or add it to opencode.jsonc: %s",
			provider, model, ErrProviderNotConfigured, provider, cause)
	case strings.Contains(e, "contextoverflow"), strings.Contains(e, "too large to compact"), strings.Contains(e, "context exceeds"):
		return fmt.Errorf("%s/%s: %w: %s", provider, model, ErrContextOverflow, string(raw))
	}
	return nil
}

// opencodeErrorMessage renders an opencode error blob for a HUMAN: the
// provider's own sentence, in its own casing. opencodeErrorText exists to be
// matched against and lowercases everything (and appends a statusCode), which
// is why a rejected key used to read "…the 'apikey' parameter or the
// xai_api_key environment variable. 0" (2026-09-22).
func opencodeErrorMessage(raw json.RawMessage) string {
	var e struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &e) == nil && (e.Name != "" || e.Data.Message != "") {
		switch {
		case e.Data.Message == "":
			return e.Name
		case e.Name == "":
			return truncateStr(e.Data.Message, 200)
		}
		return truncateStr(e.Name+": "+e.Data.Message, 200)
	}
	return truncateStr(strings.Join(strings.Fields(string(raw)), " "), 200)
}

// opencodeErrorRef pulls the `ref` an opencode error carries ("err_beac7f17").
// The serve logs the real cause under that ref and returns only the ref to the
// client, so it is the one thread from an opaque 500 back to a real message.
func opencodeErrorRef(raw json.RawMessage) string {
	var e struct {
		Data struct {
			Ref string `json:"ref"`
		} `json:"data"`
		Ref string `json:"ref"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	ref := e.Data.Ref
	if ref == "" {
		ref = e.Ref
	}
	if !refPattern.MatchString(ref) {
		return "" // never let a response steer the log scan
	}
	return ref
}

var refPattern = regexp.MustCompile(`^err_[0-9a-f]{4,32}$`)
var logErrorPattern = regexp.MustCompile(`error="((?:[^"\\]|\\.)*)"`)

// opencodeLogDetail resolves an error ref against the serve's own log and
// returns the message it recorded. opencode answers a failed prompt with
// `{"name":"UnknownError","message":"Unexpected server error. Check server
// logs for details.","ref":"err_…"}` and keeps the cause to itself - so a leg
// whose provider was never authenticated failed with a blob that named
// neither the leg, the model, nor the fix, and nothing benched it
// (2026-09-22). Best effort: no log, no match, no detail.
func opencodeLogDetail(ref string) string {
	if ref == "" {
		return ""
	}
	// The serve answers the request before its logger flushes the line, so
	// the first read usually misses by milliseconds (live 2026-09-22: the
	// detail was in the file seconds later). Retry briefly - this is an error
	// path, and half a second buys the one sentence that explains the failure.
	for i, wait := range logDetailBackoff {
		if d := opencodeLogDetailOnce(ref); d != "" {
			return d
		}
		if i < len(logDetailBackoff) {
			time.Sleep(wait)
		}
	}
	return opencodeLogDetailOnce(ref)
}

// logDetailBackoff totals ~1.2s: measured, the serve's line lands about a
// second after the client's 500 (2026-09-22). A var so tests do not pay the
// waits. The cost is bounded in practice because the classified fault benches
// the leg, so the next turn does not dispatch it at all.
var logDetailBackoff = []time.Duration{150 * time.Millisecond, 350 * time.Millisecond, 700 * time.Millisecond}

// opencodeLogPath is where the serve writes the causes it does not return.
func opencodeLogPath() string {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "opencode", "log", "opencode.log")
}

func opencodeLogDetailOnce(ref string) string {
	path := opencodeLogPath()
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	// The line is written moments before the client sees the ref, so only the
	// tail can hold it; a log left running for days must not be read whole.
	const tail = 256 << 10
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	if info.Size() > tail {
		if _, err := f.Seek(-tail, io.SeekEnd); err != nil {
			return ""
		}
	}
	buf, err := io.ReadAll(io.LimitReader(f, tail))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(buf), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.Contains(lines[i], "ref="+ref) {
			continue
		}
		if m := logErrorPattern.FindStringSubmatch(lines[i]); len(m) == 2 {
			// The log escapes the message; the first line of it is the cause,
			// the rest is a JS stack trace of no use to anyone here.
			msg, err := strconv.Unquote(`"` + m[1] + `"`)
			if err != nil {
				msg = m[1]
			}
			return truncateStr(strings.TrimSpace(strings.SplitN(msg, "\n", 2)[0]), 300)
		}
		return ""
	}
	return ""
}

// extractResponseHeaders pulls the upstream responseHeaders map from an
// opencode error JSON blob. The blob embeds x-ratelimit-* headers the
// provider returned alongside the error — the same headers QuotaFromHeaders
// parses for proactive quota telemetry (M2.3). Returns nil when the blob
// does not carry headers or does not parse, so a caller can treat nil as
// "no quota signal" without distinguishing "not present" from "malformed".
func extractResponseHeaders(raw json.RawMessage) http.Header {
	var e struct {
		Data struct {
			ResponseHeaders map[string]string `json:"responseHeaders"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	if len(e.Data.ResponseHeaders) == 0 {
		return nil
	}
	h := make(http.Header, len(e.Data.ResponseHeaders))
	for k, v := range e.Data.ResponseHeaders {
		h.Set(k, v)
	}
	return h
}

// abort best-effort cancels the session's in-flight generation server-side,
// so a timed-out call doesn't keep burning quota in the background.
func (d *OpencodeDispatcher) abort() {
	if d.SessionID == "" {
		return
	}
	req, err := http.NewRequest(http.MethodPost, d.BaseURL+"/session/"+d.SessionID+"/abort", nil)
	if err != nil {
		return
	}
	if resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req); err == nil {
		resp.Body.Close()
	}
}

// Note posts a message into the dispatcher's session without triggering
// inference (noReply) - the channel behind the captain tab and Claude-leg
// mirroring. Best-effort: errors are returned but callers may ignore them.
func (d *OpencodeDispatcher) Note(text string) error {
	if d.SessionID == "" {
		if err := d.ensureSession(); err != nil {
			return err
		}
	}
	body, _ := json.Marshal(map[string]any{
		"noReply": true,
		"parts":   []map[string]string{{"type": "text", "text": text}},
	})
	resp, err := d.Client.Post(d.BaseURL+"/session/"+d.SessionID+"/message", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (d *OpencodeDispatcher) EnsureServer() error {
	if d.portOpen() {
		if d.serveHasProviders() {
			return nil
		}
		// A serve with no providers is not ours: started by a test with a
		// throwaway HOME, or before the keys were in place. Every session it
		// would host fails, so recycle it - the launcher does the same on
		// restart - and spawn a real one (2026-09-18).
		if !d.Spawn {
			return fmt.Errorf("opencode serve at %s has no providers configured (started with the wrong HOME?) - stop it and start `captain brain` again", d.BaseURL)
		}
		port := d.BaseURL[strings.LastIndex(d.BaseURL, ":")+1:]
		fmt.Fprintf(os.Stderr, "captain: opencode serve on %s has no providers - recycling it\n", d.BaseURL)
		_ = exec.Command("pkill", "-f", "opencode serve --port "+port).Run()
		for i := 0; i < 25 && d.portOpen(); i++ {
			time.Sleep(200 * time.Millisecond)
		}
		if d.portOpen() {
			return fmt.Errorf("opencode serve at %s has no providers and would not stop - stop it and start `captain brain` again", d.BaseURL)
		}
	}
	if !d.Spawn {
		return fmt.Errorf("opencode serve not running at %s", d.BaseURL)
	}
	port := d.BaseURL[strings.LastIndex(d.BaseURL, ":")+1:]
	cmd := exec.Command("opencode", "serve", "--port", port, "--hostname", "127.0.0.1")
	// The serve is shared by every workspace and every session it hosts is
	// pinned with ?directory=, so it runs in captain's own dir, not a project.
	_ = os.MkdirAll(umbrellaDir(), 0o755)
	cmd.Dir = umbrellaDir()
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spawn opencode serve: %w", err)
	}
	_ = cmd.Process.Release()
	for i := 0; i < 50; i++ {
		if d.portOpen() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("opencode serve did not become ready on %s", d.BaseURL)
}

// serveHasProviders: the serve answers /config/providers with at least one
// provider. A serve started under a HOME with no opencode.jsonc and no
// auth.json has none, and cannot host a session (see EnsureServer).
// Checked once a minute per base URL; a serve that cannot answer at all is
// left to the session path to report.
func (d *OpencodeDispatcher) serveHasProviders() bool {
	serveCheckMu.Lock()
	if at, ok := serveChecked[d.BaseURL]; ok && time.Since(at) < time.Minute {
		serveCheckMu.Unlock()
		return true
	}
	serveCheckMu.Unlock()
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(d.BaseURL + "/config/providers")
	if err != nil {
		return true
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return true
	}
	var out struct {
		Providers *[]json.RawMessage `json:"providers"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out) != nil || out.Providers == nil {
		return true // not a providers answer (a fake, an older serve): no verdict
	}
	if len(*out.Providers) == 0 {
		return false
	}
	serveCheckMu.Lock()
	serveChecked[d.BaseURL] = time.Now()
	serveCheckMu.Unlock()
	return true
}

var (
	serveCheckMu sync.Mutex
	serveChecked = map[string]time.Time{}
)

func (d *OpencodeDispatcher) portOpen() bool {
	addr := strings.TrimPrefix(d.BaseURL, "http://")
	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (d *OpencodeDispatcher) ensureSession() error {
	if d.SessionID != "" {
		return nil
	}
	title := d.Title
	if title == "" {
		title = "captain-worker"
	}
	// Pin the session to the CALLER's project (?directory=), never the serve's
	// own cwd: the serve is long-lived and keeps the cwd it was born with, so
	// after a project switch new sessions would silently explore the PREVIOUS
	// repo (a question about one project was answered from the previous one).
	dir := d.Dir
	if dir == "" {
		dir = DefaultWorkspace().Dir
	}
	// Workers are CHILD sessions of one umbrella per project. Every opencode
	// instance shares the session database, and the TUI's `-c` resumes the
	// most recently updated top-level session in the directory - which, after
	// any worker ran, was the worker (live 2026-09-11: the user's TUI opened a
	// captain-free session and showed him a title-generator prompt). The TUI
	// filters children out (`parentID === undefined`), the way it hides its
	// own subagent sessions. The umbrella itself lives OUTSIDE the project
	// (see umbrellaSession), or it is the top-level session `-c` resumes.
	parent, err := d.umbrellaSession(dir)
	if err != nil {
		return err
	}
	id, err := d.createSession(dir, title, parent)
	if err != nil {
		return err
	}
	d.SessionID = id
	return nil
}

// umbrellas holds the per-directory umbrella session id for each serve.
var (
	umbrellaMu sync.Mutex
	umbrellas  = map[string]string{} // baseURL + "\x00" + dir → session id
)

// resetUmbrellas forgets every umbrella (tests, and a serve recycle).
func resetUmbrellas() {
	umbrellaMu.Lock()
	defer umbrellaMu.Unlock()
	umbrellas = map[string]string{}
}

// umbrellaDir is the directory every umbrella session is pinned to: captain's
// own state dir, never the user's project. A top-level session in the project
// directory is exactly what the TUI's `-c` resumes, so the first umbrella
// version (a "captain workers" session in the project, one per brain start)
// reproduced the bug it was meant to fix: after any worker ran, `-c` opened
// an EMPTY umbrella and the user's transcript was nowhere (live 2026-09-11,
// twice - once typing ten turns into the umbrella itself). Children keep
// their project directory; opencode never checks that a child and its parent
// share one.
func umbrellaDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "captaincode", "workers")
	}
	return filepath.Join(home, ".captaincode", "workers")
}

// umbrellaTitle names the project's umbrella so a restarted brain finds the
// one it made last time instead of leaving a new empty session per start.
func umbrellaTitle(dir string) string { return "captain workers · " + dir }

// umbrellaSession returns the project's umbrella session: the one cached for
// this brain, else the one a previous brain left in umbrellaDir, else a new one.
func (d *OpencodeDispatcher) umbrellaSession(dir string) (string, error) {
	key := d.BaseURL + "\x00" + dir
	umbrellaMu.Lock()
	id, ok := umbrellas[key]
	umbrellaMu.Unlock()
	if ok {
		return id, nil
	}
	home := umbrellaDir()
	_ = os.MkdirAll(home, 0o755)
	id = d.findSession(home, umbrellaTitle(dir))
	if id == "" {
		var err error
		id, err = d.createSession(home, umbrellaTitle(dir), "")
		if err != nil {
			return "", err
		}
	}
	umbrellaMu.Lock()
	umbrellas[key] = id
	umbrellaMu.Unlock()
	return id, nil
}

// findSession returns the id of the newest top-level session in dir with
// exactly this title, or "" (not found, or the serve did not answer).
func (d *OpencodeDispatcher) findSession(dir, title string) string {
	resp, err := d.Client.Get(d.BaseURL + "/session?roots=true&directory=" + url.QueryEscape(dir))
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var list []struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		ParentID string `json:"parentID"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return ""
	}
	for _, s := range list {
		if s.Title == title && s.ParentID == "" {
			return s.ID
		}
	}
	return ""
}

// createSession creates one opencode session pinned to dir (the ?directory=
// query param is the only form 1.17.20 honours; the body's directory field is
// ignored), optionally as a child of parent.
func (d *OpencodeDispatcher) createSession(dir, title, parent string) (string, error) {
	createURL := d.BaseURL + "/session"
	if dir != "" {
		createURL += "?directory=" + url.QueryEscape(dir)
	}
	in := map[string]string{"title": title}
	if parent != "" {
		in["parentID"] = parent
	}
	body, _ := json.Marshal(in)
	resp, err := d.Client.Post(createURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var s struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil || s.ID == "" {
		return "", fmt.Errorf("create opencode session: %v", err)
	}
	return s.ID, nil
}

// cursorPermissionArgs: cursor-agent -p is headless too. --trust clears the
// workspace-trust prompt; --force auto-allows commands unless a rule
// explicitly denies them, the same stance as claude's
// --dangerously-skip-permissions and codex's --dangerously-bypass-approvals
// (the repo is the blast radius; a headless approval prompt is a hang).
// CAPTAIN_CURSOR_PERMISSIONS: "default" keeps --trust only, any other value
// is passed through verbatim.
func cursorPermissionArgs() []string {
	switch v := os.Getenv("CAPTAIN_CURSOR_PERMISSIONS"); v {
	case "", "skip", "force":
		return []string{"--trust", "--force"}
	case "default":
		return []string{"--trust"}
	default:
		return append([]string{"--trust"}, strings.Fields(v)...)
	}
}

// claudePermissionArgs: claude -p is headless - permission prompts can't be
// answered, so tools like WebFetch get auto-denied and the worker is silently
// weaker than every other leg (live 2026-07-26). Default: full trust on the
// user's own machine, same stance as cursor-agent --trust and the opencode
// workers. CAPTAIN_CLAUDE_PERMISSIONS: "default" restores stock denials, any
// other value is passed as --permission-mode.
func claudePermissionArgs() []string {
	switch v := os.Getenv("CAPTAIN_CLAUDE_PERMISSIONS"); v {
	case "", "skip":
		return []string{"--dangerously-skip-permissions"}
	case "default":
		return nil
	default:
		return []string{"--permission-mode", v}
	}
}

func runClaude(dir, task string) (Result, error) {
	return runClaudeTimeout(dir, task, 0)
}

// RunClaudeText runs a prompt through captain's own Claude wrapper (claude -p on
// the Max subscription) and returns the reply. This is how the captain-code
// fork executes the claude leg - via captain's wrapper, NOT opencode's anthropic
// provider/registry (no API credits, no model-id matching).
func RunClaudeText(prompt string) (string, error) {
	res, err := runClaude(DefaultWorkspace().Dir, prompt)
	return res.Text, err
}

// RunWorker executes any leg through captain's own wrapper and returns the reply:
// claude via claude -p; every other leg via captain's opencode dispatch (using
// captain's known provider/model ids on port). This is the single entry the
// captain-code fork calls so ALL models are reached in their wrapped form, not
// through the fork's own opencode model registry.
func RunWorker(leg Leg, task string, port int) (string, error) {
	res, err := RunWorkerStream(leg, task, port, nil)
	return res.Text, err
}

// RunWorker is RunWorker in this workspace.
func (ws Workspace) RunWorker(leg Leg, task string, port int) (string, error) {
	res, err := ws.RunWorkerStreamHooks(leg, task, port, nil, nil)
	return res.Text, err
}

// RunWorkerStream is RunWorker with live output: onDelta (if non-nil) is called
// with each chunk of text as the worker produces it, so the brain can stream
// tokens into its SSE response instead of sitting silent until completion. The
// Every leg streams live: claude via `claude -p --output-format stream-json`,
// cursor via `cursor-agent --output-format stream-json`, and free/grok/codex via
// the opencode event bus (the dispatcher's OnDelta hook). Returns the full Result
// (authoritative text, cost, tokens) and propagates ErrRateLimited so the brain
// can cool the leg down.
func RunWorkerStream(leg Leg, task string, port int, onDelta func(string)) (Result, error) {
	return RunWorkerStreamHooks(leg, task, port, onDelta, nil)
}

// RunWorkerStream is RunWorkerStream in this workspace.
func (ws Workspace) RunWorkerStream(leg Leg, task string, port int, onDelta func(string)) (Result, error) {
	return ws.RunWorkerStreamHooks(leg, task, port, onDelta, nil)
}

// RunWorkerStreamHooks is RunWorkerStream plus the progress channel: onStatus
// (if non-nil) receives one line per tool the worker starts, so the caller can
// show what the run is doing while it produces no answer text. Statuses are
// out-of-band - they never enter the answer, the ledger, or the scorecard.
func RunWorkerStreamHooks(leg Leg, task string, port int, onDelta, onStatus func(string)) (Result, error) {
	return DefaultWorkspace().RunWorkerStreamHooks(leg, task, port, onDelta, onStatus)
}

// RunWorkerStreamHooks is RunWorkerStreamHooks with the worker running in
// this workspace - the entry every brain request goes through. The worker
// runs in its own git worktree of the workspace (worker_worktree.go); its
// changes come back to the workspace when it ends.
func (ws Workspace) RunWorkerStreamHooks(leg Leg, task string, port int, onDelta, onStatus func(string)) (Result, error) {
	iso := ws.IsolateRun(leg, task)
	if iso == nil {
		return ws.runWorkerStreamHooks(leg, task, port, onDelta, onStatus)
	}
	res, err := ws.At(iso.Dir).runWorkerStreamHooks(leg, task+iso.Contract(), port, onDelta, onStatus)
	return landed(iso, res, err, onDelta)
}

// landed lands an isolated run and adds what the landing says to its answer.
func landed(iso *RunIsolation, res Result, err error, onDelta func(string)) (Result, error) {
	if note := iso.Land(RunPatchDir()); note != "" {
		if onDelta != nil {
			onDelta("\n\n" + note)
		}
		res.Text += "\n\n" + note
	}
	return res, err
}

func (ws Workspace) runWorkerStreamHooks(leg Leg, task string, port int, onDelta, onStatus func(string)) (result Result, runErr error) {
	if leg == LegLocal || specs[leg].Transport == TransportLocal {
		return Result{}, fmt.Errorf("local helper cannot run coding tasks")
	}
	defer func() {
		if (specs[leg].Transport == TransportClaudeCLI || specs[leg].Transport == TransportCodexCLI) && len(ClaudeMCPArgs(ws.Dir)) > 0 {
			result.ToolSchema = EuclidToolSchemaUsage()
		}
	}()
	// --notimeout in the current turn ×10s the bounds; stripped so the worker
	// never sees it (parsed here - the one choke point every path crosses).
	// Frontier-class legs (codex-cli) carry 2× on top - deep reasoning is slow by
	// design, the same allowance /frontier gets.
	mul := time.Duration(NoTimeoutMul(task)) * legBudgetMultiplier(leg)
	task = StripNoTimeout(task)
	base := workerTimeout() * mul
	ceil := workerCeiling() * mul
	// Naming a session is housekeeping: bound it hard so a stalled title cannot
	// hold a worker for minutes (live 2026-09-11: a title stalled the free leg
	// for 4m and was then rerouted to a second leg).
	if IsTitlePrompt(task) {
		base, ceil = titleBudget()
	}
	var target *ModelTarget
	if s := ws.MaxTarget; s != nil && s.Leg == leg && !IsTitlePrompt(task) {
		target = &s.ModelTarget
		defer func() { result.RequestedTarget = *target }()
	}
	switch specs[leg].Transport {
	case TransportSystemOne:
		// Every dispatch path is guarded before this point (Rungs, the
		// TUI's model list, forced prefixes, workflow parsing); this is
		// the backstop for the one that is not.
		return Result{}, fmt.Errorf("/%s is a %w - `captain jev classify <task>` asks it a question", leg, ErrDecisionLeg)
	case TransportClaudeCLI:
		// Max effort on the claude leg IS the frontier configuration (the
		// strongest alias, --effort max): "/claude /frontier X" and a
		// workflow stage under /frontier run exactly what /frontier runs.
		if target != nil {
			res, err := runClaudeStreamModel(ws.Dir, task, base, ceil, onDelta, onStatus, false, Effort(target.Effort), ws.Steer, target.Model)
			return emptyIsFailure(leg, res, err)
		}
		res, err := runClaudeStreamModel(ws.Dir, task, base, ceil, onDelta, onStatus, ws.Effort == EffortMax, ws.Effort, ws.Steer, ws.ClaudeModel)
		return emptyIsFailure(leg, res, err)
	case TransportCursorCLI:
		// Effort lives in the model id on cursor-agent (grok-4.7-xhigh etc.);
		// /frontier pins grok-4.7 at Extra High via --model.
		res, err := runCursorStream(ws.Dir, task, base, ceil, onDelta, onStatus, ws.Steer, cursorModel(ws.Effort))
		return emptyIsFailure(leg, res, err)
	case TransportCodexCLI:
		target := ws.CodexSettings(leg)
		res, err := runCodexTarget(leg, ws.Dir, task, base, ceil, onDelta, onStatus, target, ws.Steer)
		return emptyIsFailure(leg, res, err)
	case TransportGrokCLI:
		res, err := runGrokCLIStream(ws.Dir, task, base, ceil, onDelta, onStatus, ws.Steer, target)
		return emptyIsFailure(leg, res, err)
	case TransportGeminiCLI:
		if target == nil {
			target = geminiLegTarget(leg, ws.Effort) // carbon and neon think at the run's effort
		}
		res, err := runGeminiCLIStreamLeg(leg, ws.Dir, task, base, ceil, onDelta, onStatus, ws.Steer, target)
		return emptyIsFailure(leg, res, err)
	case TransportErgoCLI:
		res, err := runErgoCLIStream(ws.Dir, task, base, ceil, onDelta, onStatus, ws.Steer, target)
		return emptyIsFailure(leg, res, err)
	case TransportOpencodeShell:
		res, err := runOpenShell(ws.Dir, task, base, ceil, ws.Steer)
		return emptyIsFailure(leg, res, err)
	}
	// free/grok/codex: the dispatcher tails opencode's event bus; OnDelta forwards
	// each token to the brain's SSE response as it's generated. Timeout is the hard
	// backstop against a worker that blocks (e.g. on the interactive question tool);
	// StallTimeout catches a turn that wedges mid-run (no events at all).
	d := NewDispatcher(port)
	d.Dir = ws.Dir
	d.Effort = ws.Effort
	d.Steer = ws.Steer
	d.Title = "captain-" + string(leg)
	d.OnDelta = onDelta
	d.OnStatus = onStatus
	d.Timeout = base
	d.Ceiling = ceil
	d.StallTimeout = workerStallTimeout()
	res, err := d.Run(leg, task)
	if errors.Is(err, ErrWorkerStalled) && !strings.Contains(err.Error(), "never started generating") {
		// Self-heal: the stalled attempt was aborted having made no recent
		// progress, so re-running is safe. Fresh dispatcher = fresh session -
		// the wedged session's context is poison. One retry only; a second
		// stall surfaces as a real error. A leg that never produced a first
		// token is the PROVIDER not answering: the retry only doubles the
		// wait (2026-09-18) - the reroute net takes it from here.
		fmt.Fprintf(os.Stderr, "captain: %s worker stalled (%v) - retrying once on a fresh session\n", leg, err)
		d = NewDispatcher(port)
		d.Dir = ws.Dir
		d.Effort = ws.Effort
		d.Steer = ws.Steer
		d.Title = "captain-" + string(leg)
		d.OnDelta = onDelta
		d.OnStatus = onStatus
		d.Timeout = workerTimeout()
		d.StallTimeout = workerStallTimeout()
		spent := res
		res, err = d.Run(leg, task)
		// The stalled attempt was billed too: its steps ran on the provider.
		res = carrySpend(spent, res)
	}
	if (errors.Is(err, ErrOpencodeStoreBusy) || localServeUnreachable(err)) && res.Text == "" {
		// opencode could not save its session (a lock held by another
		// opencode process), or the serve did not accept the connection in
		// time (a burst of hundreds of clients, 2026-10-10): neither is the
		// model. Nothing was answered yet, so one retry on a fresh session
		// once the burst has had time to clear.
		fmt.Fprintf(os.Stderr, "captain: %s - %v; retrying once in %s\n", leg, err, storeBusyBackoff)
		time.Sleep(storeBusyBackoff)
		d = NewDispatcher(port)
		d.Dir = ws.Dir
		d.Effort = ws.Effort
		d.Steer = ws.Steer
		d.Title = "captain-" + string(leg)
		d.OnDelta = onDelta
		d.OnStatus = onStatus
		d.Timeout = base
		d.Ceiling = ceil
		d.StallTimeout = workerStallTimeout()
		spent := res
		res, err = d.Run(leg, task)
		res = carrySpend(spent, res)
	}
	// Fallback: if the event stream never connected, no deltas were forwarded -
	// emit the whole reply once so the client still gets the answer.
	if err == nil && onDelta != nil && !res.Streamed && res.Text != "" {
		onDelta(res.Text)
	}
	if err == nil && strings.TrimSpace(res.Text) == "" {
		err = fmt.Errorf("%s: %w", leg, ErrEmptyOutput)
	}
	return res, err
}

// carrySpend adds what an abandoned attempt spent to the attempt that
// replaced it, so a self-healing retry does not drop the first try's bill.
func carrySpend(prev, next Result) Result {
	if prev.CostUSD == 0 && prev.Tokens == 0 {
		return next
	}
	next.CostUSD += prev.CostUSD
	if next.CostSource == "" {
		next.CostSource = prev.CostSource
	}
	next.Tokens += prev.Tokens
	if next.TokenUsage == nil {
		next.TokenUsage = prev.TokenUsage
	} else if prev.TokenUsage != nil {
		next.TokenUsage = MergeTokenUsage(prev.TokenUsage, next.TokenUsage)
	}
	return next
}

// FrontierModel is the claude -p --model for /frontier: CAPTAIN_FRONTIER_MODEL,
// default the `opus` ALIAS. An alias, not a pinned version: /frontier means
// "the strongest thing available on this tier", and an alias resolves to the
// newest release without a code change every time one ships (2026-09-09).
// The tier is opus, not fable (2026-09-22): Claude Opus 5.5 is Anthropic's
// own go-to for long-running agentic coding and rides the Max subscription's
// windows like every other claude run, while Fable is metered on the
// extra-usage spend cap - "You've hit your monthly spend limit" refused
// /frontier 41 times in three days while opus answered (ratelimit.go). On
// Claude Code 2.1.280 and later `opus` resolves to claude-opus-5-5; an older
// CLI resolves it to Opus 5 (and rejects the full id as unrecognized_model),
// so the alias degrades to the previous Opus instead of failing.
// CAPTAIN_FRONTIER_MODEL=fable brings Claude Fable 5.1 back; a full name
// freezes a version.
func FrontierModel() string {
	if m := strings.TrimSpace(os.Getenv("CAPTAIN_FRONTIER_MODEL")); m != "" {
		return m
	}
	if m := tierModel(LegClaude, TierFrontier); m != "" {
		return m // CAPTAIN_CLAUDE_FRONTIER_MODEL, else the registry's opus alias
	}
	return "opus"
}

// frontierModelID names the /frontier run for worker tabs and the ledger:
// claude-<model>-frontier, the alias or pin it actually dispatched.
func frontierModelID() string {
	m := FrontierModel()
	if !strings.HasPrefix(m, "claude-") {
		m = "claude-" + m
	}
	return m + "-frontier"
}

// frontierCmdConfig returns the extra claude -p args and env for /frontier:
// the frontier tier's strongest model, explicitly pinned (FrontierModel), at
// the request's effort (CAPTAIN_FRONTIER_THINKING is the legacy raw thinking
// budget, Claude Code reads MAX_THINKING_TOKENS). Best model, best version,
// highest effort.
func frontierCmdConfig(effort Effort) (args []string, env []string) {
	model := FrontierModel()
	// Effort, not a raw token budget: claude -p exposes low|medium|high|xhigh|max.
	// /frontier is the request's effort, xhigh when it names none (max from
	// 2026-09-13 to 2026-12-21; max is /max's now, frontier_band.go);
	// CAPTAIN_FRONTIER_EFFORT pins it.
	flag := os.Getenv("CAPTAIN_FRONTIER_EFFORT")
	if flag == "" {
		if effort == "" {
			effort = EffortXHigh
		}
		flag = effort.ClaudeFlag()
	}
	args = []string{"--model", model, "--effort", flag}
	// Legacy escape hatch: an explicit thinking budget still wins if set.
	if think := os.Getenv("CAPTAIN_FRONTIER_THINKING"); think != "" {
		env = []string{"MAX_THINKING_TOKENS=" + think}
	}
	return args, env
}

// transientProviderError spots terminal CLI failures that are the provider's
// CONNECTION, not the task: cursor-agent's "RetriableError: Connection stalled
// repeatedly" surfaced as a generic exit status 1 and bypassed the whole
// reroute/bench machinery - 7m10s, then nothing (live 2026-08-06).
func transientProviderError(msg string) bool {
	m := strings.ToLower(msg)
	for _, p := range []string{
		"retriableerror", "connection stalled", "connection error", "connect error",
		"econnreset", "etimedout", "socket hang up", "stream disconnected",
		"connection reset", "network error",
	} {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

// emptyIsFailure turns a "successful" run with no text into an error: a silent
// turn is indistinguishable from a broken one, and rerouting costs less than
// leaving the user with nothing.
func emptyIsFailure(leg Leg, res Result, err error) (Result, error) {
	if err == nil && strings.TrimSpace(res.Text) == "" {
		return res, fmt.Errorf("%s: %w", leg, ErrEmptyOutput)
	}
	if err == nil && IsRefusal(res.Text) {
		return res, fmt.Errorf("%s: %w", leg, ErrRefused)
	}
	return res, err
}

// refusalRe matches a worker declining the task outright. A refusal currently
// counts as a SUCCESSFUL run: the leg returns polite prose, the scorecard
// records a win, and the user gets nothing (live 2026-09-09 - a provider began
// refusing ordinary crypto-backend engineering in the user's own repo). Treated
// as a leg-level failure it reroutes to a provider whose policy fits the work,
// which is what a router is for.
//
// Deliberately narrow and anchored to the START of the reply: a long answer
// that merely discusses refusals, or says "I can't reproduce this bug", must
// not trip it.
var refusalRe = regexp.MustCompile(`(?i)^\W{0,4}(i(?:'m| am) (?:sorry|afraid|unable)|i (?:can(?:'t|not)|won't) (?:help|assist|provide|continue|comply)|sorry,? (?:but )?i (?:can(?:'t|not)|won't)|i must decline|as an ai(?:[ ,]|$))`)

// IsRefusal reports whether a worker declined the task rather than doing it.
func IsRefusal(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || len(t) > 1200 { // a real refusal is short; a long answer is work
		return false
	}
	first := t
	if i := strings.IndexByte(t, '\n'); i > 0 {
		first = t[:i]
	}
	return refusalRe.MatchString(strings.TrimSpace(first))
}

// RunClaudeFrontierStream is the /frontier runner: claude -p at frontier
// settings, with double the normal worker time budget (deep thinking is slow
// by design).
func RunClaudeFrontierStream(task string, onDelta, onStatus func(string)) (Result, error) {
	return DefaultWorkspace().RunClaudeFrontierStream(task, onDelta, onStatus)
}

// RunClaudeFrontierStream is RunClaudeFrontierStream in this workspace.
func (ws Workspace) RunClaudeFrontierStream(task string, onDelta, onStatus func(string)) (Result, error) {
	effort := ws.Effort // the turn's effort for its class (TierEffort); max when unset
	if effort == "" {
		effort = EffortMax
	}
	iso := ws.IsolateRun(LegClaude, task)
	if iso == nil {
		return runClaudeStreamModel(ws.Dir, task, 2*workerTimeout(), 2*workerCeiling(), onDelta, onStatus, true, effort, ws.Steer, ws.ClaudeModel)
	}
	res, err := runClaudeStreamModel(iso.Dir, task+iso.Contract(), 2*workerTimeout(), 2*workerCeiling(), onDelta, onStatus, true, effort, ws.Steer, ws.ClaudeModel)
	return landed(iso, res, err, onDelta)
}

// claudeStreamLine is one newline-delimited JSON event from `claude -p
// --output-format stream-json`. We only need the text deltas (partial messages)
// and the terminal "result" event (authoritative text + cost + error status).
type claudeStreamLine struct {
	Type string `json:"type"`
	// Model is set on the `system`/`init` event: the model id the alias
	// resolved to (claude-opus-5-5, not "opus").
	Model string `json:"model"`
	Event struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	// "assistant" events carry the turn's content blocks - tool_use blocks are
	// the only visible sign of life during a long tool chain.
	Message struct {
		Model   string `json:"model"`
		Content []struct {
			Type      string          `json:"type"`
			Name      string          `json:"name"`
			Text      string          `json:"text"`
			Input     json.RawMessage `json:"input"`
			ID        string          `json:"id"`          // tool_use id
			ToolUseID string          `json:"tool_use_id"` // tool_result: which call
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"` // tool_result body: a string or blocks
		} `json:"content"`
	} `json:"message"`
	// terminal "result" event fields
	IsError        bool               `json:"is_error"`
	APIErrorStatus int                `json:"api_error_status"`
	Result         string             `json:"result"`
	TotalCostUSD   float64            `json:"total_cost_usd"`
	Usage          *ClaudeUsageReport `json:"usage"`
}

// reportLeftovers names the processes a finished CLI worker left running
// (liveness.go), in the brain log and the run's status.
func reportLeftovers(p *progress, onStatus func(string)) {
	if s := p.leftoverNote(); s != "" {
		fmt.Printf("captain: %s\n", s)
		if onStatus != nil {
			onStatus(s)
		}
	}
}

// waitBounded waits for a finished/killed command, but not forever: Stderr is a
// strings.Builder, so exec.Wait blocks on its copy goroutine until EVERY holder
// of the pipe closes it - and an orphaned grandchild (a shell's `sleep`, a
// spawned helper) inherits it. Without the bound, a run that hit its time cap
// still blocked for as long as the grandchild lived, so the cap was not really
// a cap (live 2026-07-30: a capped worker's partial output arrived minutes late,
// or never).
func waitBounded(cmd *exec.Cmd, grace time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(grace):
		return fmt.Errorf("worker exited but did not release its output pipes within %s", grace)
	}
}

// claudeStdin is claude -p's stream-json input: one user message per line,
// the task first, then any /btw note. Writes after close (the turn ended)
// fail rather than block.
type claudeStdin struct {
	mu     sync.Mutex
	w      io.WriteCloser
	closed bool
}

func (c *claudeStdin) send(text string) error {
	line, err := json.Marshal(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": text},
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("the worker's turn has ended")
	}
	_, err = c.w.Write(append(line, '\n'))
	return err
}

func (c *claudeStdin) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		c.w.Close()
	}
}

// runClaudeStream runs claude -p in streaming mode, forwarding each text_delta to
// onDelta as it arrives, and returns the final Result from the terminal event.
func runClaudeStream(dir, task string, timeout time.Duration, onDelta, onStatus func(string)) (Result, error) {
	return runClaudeStreamOpts(dir, task, timeout, 0, onDelta, onStatus, false, "", nil)
}

// runClaudeStreamPA is the progress-aware variant: past base, the run dies
// only if quiet; ceil is the absolute stop.
func runClaudeStreamPA(dir, task string, base, ceil time.Duration, onDelta, onStatus func(string)) (Result, error) {
	return runClaudeStreamOpts(dir, task, base, ceil, onDelta, onStatus, false, "", nil)
}

// dir is the workspace every runner below executes in ("" = the brain's cwd).
func runClaudeStreamOpts(dir, task string, timeout, ceil time.Duration, onDelta, onStatus func(string), frontier bool, effort Effort, steer *Steer) (result Result, runErr error) {
	return runClaudeStreamModel(dir, task, timeout, ceil, onDelta, onStatus, frontier, effort, steer, "")
}

// runClaudeStreamModel is runClaudeStreamOpts with a pinned --model ("" =
// the leg's tier and /frontier choice): Fable 5.2 for /fable and for
// high-complexity work at max effort (fable.go). The effort is the request's.
func runClaudeStreamModel(dir, task string, timeout, ceil time.Duration, onDelta, onStatus func(string), frontier bool, effort Effort, steer *Steer, model string) (result Result, runErr error) {
	start := time.Now()
	ctx := context.Background()
	prog := &progress{}
	var capped *atomic.Bool
	if timeout > 0 {
		// Progress-aware always (see progressCtx): a run that still spends
		// CPU, moves network, or starts a process is not cut for taking
		// long. A frozen tree is cut after the frozen window.
		var cancel context.CancelFunc
		ctx, cancel, prog, capped = progressCtx(timeout, ceil)
		defer cancel()
	}
	// /interrupt can end the run and keep what it streamed (steer.go).
	ctx, stopped, detachStop := interruptible(ctx, steer, LegClaude)
	defer detachStop()
	// stream-json IN as well as out: the task goes down stdin as a user
	// message, and so does any /btw note sent while the run lasts - claude
	// folds it into the running turn at its next tool boundary (steer.go).
	args := append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages"}, claudePermissionArgs()...)
	args = append(args, ClaudeMCPArgs(dir)...)   // Euclid memory tools, same as the opencode workers get
	args = append(args, SerenaClaudeMCP(dir)...) // optional LSP code tools (CAPTAIN_SERENA_MCP=1)
	args = append(args, ClaudeDirArgs(dir)...)   // sibling repos and scratch dirs are working directories too
	var fenv []string
	if frontier {
		var fargs []string
		fargs, fenv = frontierCmdConfig(effort)
		if model != "" && len(fargs) > 1 && fargs[0] == "--model" {
			fargs[1] = model // the pinned model at the frontier's effort
		}
		args = append(args, fargs...)
	} else if model != "" {
		args = append(args, "--model", model)
		if effort != "" {
			args = append(args, "--effort", effort.ClaudeFlag())
		}
	} else {
		// The request's band (tiers.go): low effort runs the cheap tier's
		// model; otherwise claude's own default unless CAPTAIN_CLAUDE_MODEL
		// pins one.
		if m := claudeModel(effort); m != "" {
			args = append(args, "--model", m)
		}
		// The request's effort (effort.go): a typo fix does not think like a
		// migration. Unset → claude's own default.
		if effort != "" {
			args = append(args, "--effort", effort.ClaudeFlag())
		}
		args = append(args, claudeAdvisorArg(frontier, effort)...) // CAPTAIN_CLAUDE_ADVISOR on the cheap tier
	}
	if PresenceGrantID(task) != "" {
		args = append(args, "--settings", PresenceClaudeSettings())
	}
	if IsSentTurn(task) {
		// The sent-turn policy as this run's own PreToolUse hook, loaded with
		// --settings for this run only: it holds whether or not the global
		// redaction or gate hooks are installed (sentpolicy.go).
		args = append(args, "--settings", SentTurnClaudeSettings())
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	// Through the egress proxy while it listens (ANTHROPIC_BASE_URL): the
	// Max login is unaffected, the bearer rides through (verified live
	// 2026-09-13) and every request body is redacted before the socket.
	fenv = append(fenv, ClaudeProxyEnv()...)
	// What the action gate reads inside the worker's own tool boundary: the
	// leg, the assignment's head and the task identity, so a PreToolUse
	// screening can judge an action against the work it was given rather than
	// against the working directory alone (gate.go).
	fenv = append(fenv, GateWorkerEnv(LegClaude, task, steer.Task())...)
	fenv = append(fenv, WorkerGuardEnv(task)...) // no unrequested tags, releases or bulk staging (workerguard.go)
	if IsSentTurn(task) {
		fenv = append(fenv, SentTurnEnv+"=1", SentDirEnv+"="+dir)
		if IsReadOnlyTurn(task) {
			fenv = append(fenv, ReadOnlyTurnEnv+"=1")
		}
	}
	if len(fenv) > 0 {
		cmd.Env = append(os.Environ(), fenv...)
	}
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("claude -p pipe: %w", err)
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return Result{}, fmt.Errorf("claude -p stdin: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("claude -p start: %w", err)
	}
	prog.watch(cmd.Process.Pid, "claude", onStatus)
	prog.armFrozen()
	defer TrackWorker(cmd.Process, "claude")()
	in := &claudeStdin{w: stdinPipe}
	defer in.close()
	// The task itself, off the scan loop: a pipe takes 64K before the reader
	// must drain it, and a prompt is often longer. A write that fails (the
	// process died before reading) surfaces through the run's own exit.
	initialSent := make(chan struct{})
	go func() {
		defer close(initialSent)
		if err := in.send(task); err != nil {
			fmt.Fprintf(os.Stderr, "captain: claude -p did not take its prompt: %v\n", err)
		}
	}()
	if steer != nil {
		defer steer.Attach(LegClaude, func(note string) error {
			select {
			case <-initialSent:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err := in.send(SteerLine(note)); err != nil {
				return err
			}
			if onStatus != nil {
				onStatus("btw from the user taken: " + truncateStr(strings.TrimSpace(note), 120))
			}
			return nil
		})()
	}

	// The hard cap must be authoritative: CommandContext kills the child, but a
	// grandchild holding stdout would keep the scan loop blocked past the
	// deadline. Closing the pipe on ctx.Done() unblocks it.
	scanDone := make(chan struct{})
	defer close(scanDone)
	go func() {
		select {
		case <-ctx.Done():
			in.close()
			stdout.Close()
		case <-scanDone:
		}
	}()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024) // signature/thinking lines get large
	var final claudeStreamLine
	haveFinal := false
	var acc strings.Builder
	longest := ""                   // longest assistant text block seen (see the "assistant" case)
	observed := ""                  // the model claude reported running
	blockOpen := false              // a text block is mid-stream: deltas continue the same paragraph
	shellCalls := map[string]bool{} // tool_use ids of Bash calls: their results are worth a peek
	var firstText *int64
	defer func() {
		result.TTFTMs = firstText
		if haveFinal {
			result.Tokens = final.Usage.Total()
			result.TokenUsage = final.Usage.Detail()
			result.CostUSD = final.TotalCostUSD
		}
	}()
	calls := map[string]Step{} // tool_use id → what it ran, recorded as a step on its result
	for sc.Scan() {
		prog.touch() // progress stamp: any output line counts as activity
		var ev claudeStreamLine
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "user":
			// Tool results come back as user turns: each one closes a tool,
			// and a command's result is shown under its start line.
			for _, blk := range ev.Message.Content {
				if blk.Type != "tool_result" {
					continue
				}
				prog.toolEnd()
				if st, ok := calls[blk.ToolUseID]; ok {
					st.Output, st.Failed = toolResultText(blk.Content), blk.IsError
					steer.RecordStep(st)
					delete(calls, blk.ToolUseID)
				}
				if onStatus != nil && (shellCalls[blk.ToolUseID] || blk.IsError) {
					if s := Outcome(toolResultText(blk.Content), 0, blk.IsError); s != "" {
						onStatus(s)
					}
				}
			}
		case "stream_event":
			switch ev.Event.Type {
			case "content_block_stop", "message_stop":
				// The next text block is a new paragraph: the model's
				// narration between tool calls arrives as separate blocks,
				// and joined bare it read as one run-on line ("…paths.Shadow
				// work is already…", 2026-09-18).
				blockOpen = false
			case "content_block_delta":
				if ev.Event.Delta.Type == "text_delta" && ev.Event.Delta.Text != "" {
					if firstText == nil {
						ms := time.Since(start).Milliseconds()
						firstText = &ms
					}
					if !blockOpen && acc.Len() > 0 && !strings.HasSuffix(acc.String(), "\n") {
						acc.WriteString("\n\n")
						if onDelta != nil {
							onDelta("\n\n")
						}
					}
					blockOpen = true
					acc.WriteString(ev.Event.Delta.Text)
					if onDelta != nil {
						onDelta(ev.Event.Delta.Text)
					}
				}
			}
		case "system":
			if ev.Model != "" && observed == "" {
				observed = ev.Model
			}
		case "assistant":
			if ev.Message.Model != "" && observed == "" {
				observed = ev.Message.Model
			}
			// Remember the longest assistant message: `result` is only the LAST
			// one, and a session that spawns subagents ends on a one-line
			// reaction to their completion notifications - an 11-minute Ash
			// cohort delivered 293 chars while its 5k-char report sat one
			// message earlier (2026-09-10).
			for _, blk := range ev.Message.Content {
				if blk.Type == "text" && len(strings.TrimSpace(blk.Text)) > len(longest) {
					longest = strings.TrimSpace(blk.Text)
				}
			}
			// Tool calls are the run's only visible activity between text
			// bursts - report each one as it is issued, and count it in
			// flight until its result comes back (a running tool is never
			// "quiet"). The prose in the same message is the worker's own
			// account of what it is doing: shown when nobody streams the
			// text itself (team, workflow, /repeat rounds).
			for _, blk := range ev.Message.Content {
				if blk.Type == "text" && onStatus != nil && onDelta == nil {
					if s := Narration(blk.Text); s != "" {
						onStatus(s)
					}
				}
				if blk.Type != "tool_use" {
					continue
				}
				prog.toolStart()
				if blk.Name == "Bash" {
					shellCalls[blk.ID] = true
				}
				calls[blk.ID] = Step{Tool: blk.Name, Input: stepInput("", blk.Input)}
				if onStatus == nil {
					continue
				}
				if s := StatusInput(workerStatus(blk.Name, claudeToolDetail(blk.Input)), string(blk.Input)); s != "" {
					onStatus(s)
				}
			}
		case "result":
			final, haveFinal = ev, true
			// In stream-json input mode claude waits for the next user
			// message after a turn; the run is one turn, so closing stdin
			// here is what lets it exit. A note arriving after this point
			// fails to send and the brain says so.
			in.close()
		}
	}
	in.close()
	prog.snapshotKids()
	waitErr := waitBounded(cmd, 2*time.Second)
	reportLeftovers(prog, onStatus)
	if stopped.Load() {
		return Result{Text: strings.TrimSpace(acc.String()), Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil},
			fmt.Errorf("claude -p stopped after %s: %w", time.Since(start).Round(time.Second), ErrInterrupted)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (capped != nil && capped.Load()) {
		why := prog.frozeSuffix()
		if partial := strings.TrimSpace(acc.String()); partial != "" {
			return Result{Text: partial, Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil},
				fmt.Errorf("claude -p did not finish within %s%s: %w", time.Since(start).Round(time.Second), why, ErrWorkerTimeout)
		}
		return Result{}, fmt.Errorf("claude -p did not finish within %s%s: %w", time.Since(start).Round(time.Second), why, ErrWorkerTimeout)
	}
	if haveFinal {
		if final.APIErrorStatus == http.StatusTooManyRequests ||
			(final.IsError && (strings.Contains(strings.ToLower(final.Result), "usage limit") ||
				strings.Contains(strings.ToLower(final.Result), "session limit") ||
				strings.Contains(strings.ToLower(final.Result), "rate limit"))) {
			// Keep what was produced before the window closed (45 minutes of
			// frontier work were discarded here, 2026-09-10) and carry the
			// provider's words + reset time for the cooldown.
			if frontier {
				return partialResult(acc.String(), final.Result, start, onDelta), rateLimitedFrontier(final.Result)
			}
			return partialResult(acc.String(), final.Result, start, onDelta), rateLimited(LegClaude, final.Result)
		}
		if final.IsError {
			return Result{}, classifyClaudeFailure(final.Result)
		}
		text := final.Result
		if text == "" {
			text = acc.String()
		}
		text = preferSubstantiveReport(text, longest)
		tokens := final.Usage.Total()
		return Result{Text: text, Tokens: tokens, TokenUsage: final.Usage.Detail(), TTFTMs: firstText, CostUSD: final.TotalCostUSD,
			DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil, Model: observed}, nil
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			if transientProviderError(msg) {
				return Result{}, fmt.Errorf("claude -p: %w: %s", ErrProviderDown, truncateStr(msg, 160))
			}
			return Result{}, fmt.Errorf("claude -p: %w: %s", waitErr, truncateStr(msg, 300))
		}
		return Result{}, fmt.Errorf("claude -p: %w", waitErr)
	}
	return Result{Text: acc.String(), DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil}, nil
}

// runCursor runs a prompt through captain's Cursor wrapper (cursor-agent -p on
// the Cursor subscription). Text output; ~10-min cap for long jobs.
func runCursor(dir, task string) (string, error) {
	return runCursorModel(dir, task, "")
}

func runCursorModel(dir, task, model string) (string, error) {
	if IsReadOnlyTurn(task) {
		return "", fmt.Errorf("cursor does not enforce the remote read-only tool policy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	// --trust clears cursor-agent's workspace-trust prompt (headless -p can't
	// answer it), which otherwise fails with exit 1 in any untrusted dir. It
	// trusts the cwd without --force/--yolo's blanket command auto-run.
	args := []string{"-p", "--output-format", "text"}
	if model != "" {
		args = append(args, "--model", model)
	}
	perms := cursorPermissionArgs()
	if IsSentTurn(task) {
		// A sent turn runs without --force - commands that need approval are
		// refused, since nobody can approve them - and in cursor's own
		// sandbox (sentpolicy.go).
		perms = []string{"--trust", "--sandbox", "enabled"}
	}
	cmd := exec.CommandContext(ctx, "cursor-agent", append(args, perms...)...)
	cmd.Stdin = strings.NewReader(task)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), GateWorkerEnv(LegCursor, task, "")...), WorkerGuardEnv(task)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("cursor-agent -p timed out")
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			if cursorUsageLimit(msg) {
				return "", rateLimited(LegCursor, msg)
			}
			if cursorAuthError(msg) {
				// The streaming path has classified this since 2026-09-13;
				// this one had not, so a logged-out cursor was dispatched
				// again on every CLI turn instead of being benched.
				return "", loginNeeded(LegCursor, "cursor-agent login", msg)
			}
			if transientProviderError(msg) {
				return "", fmt.Errorf("cursor-agent -p: %w: %s", ErrProviderDown, truncateStr(msg, 160))
			}
			return "", fmt.Errorf("cursor-agent -p: %w: %s", err, truncateStr(msg, 300))
		}
		return "", fmt.Errorf("cursor-agent -p: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// CursorUsageLimit is cursorUsageLimit for callers outside the package.
func CursorUsageLimit(msg string) bool { return cursorUsageLimit(msg) }

// cursorUsageLimit recognizes an exhausted Cursor subscription on stderr.
func cursorUsageLimit(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "usage limit") || strings.Contains(m, "actionrequirederror") ||
		strings.Contains(m, "rate limit") || strings.Contains(m, "quota")
}

// runCursorStream runs cursor-agent in streaming mode, forwarding the assistant's
// answer text to onDelta as it arrives (thinking deltas are skipped - they stay
// off the answer stream). The terminal "result" event is authoritative and lets
// us map a rate-limited Cursor subscription to ErrRateLimited so the leg cools
// down instead of being retried forever.
func runCursorStream(dir, task string, base, ceil time.Duration, onDelta, onStatus func(string), steer *Steer, model string) (Result, error) {
	if IsReadOnlyTurn(task) {
		return Result{}, fmt.Errorf("cursor does not enforce the remote read-only tool policy")
	}
	start := time.Now() // DurationMs gates the grading loop - a zero duration silently exempted cursor from ALL scoring (13 unscored runs, 2026-07-25)
	ctx := context.Background()
	prog := &progress{}
	var capped *atomic.Bool
	if base > 0 {
		var cancel context.CancelFunc
		ctx, cancel, prog, capped = progressCtx(base, ceil)
		defer cancel()
	}
	ctx, stopped, detachStop := interruptible(ctx, steer, LegCursor) // /interrupt keeps what streamed
	defer detachStop()
	args := []string{"-p", "--output-format", "stream-json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	perms := cursorPermissionArgs()
	if IsSentTurn(task) {
		perms = []string{"--trust", "--sandbox", "enabled"} // as runCursorModel: no --force on a sent turn
	}
	cmd := exec.CommandContext(ctx, "cursor-agent", append(args, perms...)...)
	cmd.Stdin = strings.NewReader(task)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), GateWorkerEnv(LegCursor, task, steer.Task())...), WorkerGuardEnv(task)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("cursor-agent pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("cursor-agent start: %w", err)
	}
	prog.watch(cmd.Process.Pid, "cursor", onStatus)
	prog.armFrozen()
	defer TrackWorker(cmd.Process, "cursor")()
	scanDone := make(chan struct{})
	defer close(scanDone)
	go func() { // see runClaudeStreamOpts: keep the cap authoritative
		select {
		case <-ctx.Done():
			stdout.Close()
		case <-scanDone:
		}
	}()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var acc, result strings.Builder
	streamedAny, isError := false, false
	for sc.Scan() {
		prog.touch() // progress stamp: any output line counts as activity
		var ev struct {
			Type     string          `json:"type"`
			Subtype  string          `json:"subtype"`
			Text     string          `json:"text"`
			IsError  bool            `json:"is_error"`
			Result   string          `json:"result"`
			ToolCall json.RawMessage `json:"tool_call"`
			Message  struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "assistant":
			if ev.Subtype == "delta" && ev.Text != "" { // incremental answer (long outputs)
				acc.WriteString(ev.Text)
				streamedAny = true
				if onDelta != nil {
					onDelta(ev.Text)
				}
			} else if !streamedAny { // full assistant message (short outputs coalesce)
				for _, c := range ev.Message.Content {
					if c.Type == "text" && c.Text != "" {
						acc.WriteString(c.Text)
						if onDelta != nil {
							onDelta(c.Text)
						}
					}
				}
			}
		case "tool_call":
			// A tool in flight is the run's reason to be silent.
			switch ev.Subtype {
			case "started":
				prog.toolStart()
			case "completed", "failed", "error":
				prog.toolEnd()
			}
			// Only the "started" edge is reported: completions would double every line.
			if ev.Subtype != "started" || onStatus == nil {
				continue
			}
			if s := StatusInput(cursorToolStatus(ev.ToolCall), string(ev.ToolCall)); s != "" {
				onStatus(s)
			}
		case "result":
			isError = ev.IsError
			result.WriteString(ev.Result)
		}
	}
	prog.snapshotKids()
	waitErr := waitBounded(cmd, 2*time.Second)
	reportLeftovers(prog, onStatus)
	if stopped.Load() {
		return Result{Text: strings.TrimSpace(acc.String()), Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil},
			fmt.Errorf("cursor-agent -p stopped after %s: %w", time.Since(start).Round(time.Second), ErrInterrupted)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (capped != nil && capped.Load()) {
		why := prog.frozeSuffix()
		if partial := strings.TrimSpace(acc.String()); partial != "" {
			return Result{Text: partial, Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil},
				fmt.Errorf("cursor-agent -p timed out%s: %w", why, ErrWorkerTimeout)
		}
		return Result{}, fmt.Errorf("cursor-agent -p timed out%s: %w", why, ErrWorkerTimeout)
	}
	final := result.String()
	if final == "" {
		final = acc.String()
	}
	if isError {
		low := strings.ToLower(final)
		if strings.Contains(low, "rate") || strings.Contains(low, "quota") ||
			strings.Contains(low, "usage limit") || strings.Contains(low, "429") {
			return partialResult(acc.String(), final, start, onDelta), rateLimited(LegCursor, final)
		}
		if transientProviderError(final) {
			return Result{}, fmt.Errorf("cursor-agent: %w: %s", ErrProviderDown, truncateStr(final, 160))
		}
		return Result{}, fmt.Errorf("cursor-agent error: %s", truncateStr(final, 200))
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			if cursorUsageLimit(msg) {
				// The exhausted subscription arrives on STDERR with exit 1
				// ("ActionRequiredError: You've hit your usage limit"), not
				// as a result event - so it fell through to the generic
				// error and /cursor never rerouted (live 2026-09-13).
				return Result{}, rateLimited(LegCursor, msg)
			}
			if transientProviderError(msg) {
				return Result{}, fmt.Errorf("cursor-agent -p: %w: %s", ErrProviderDown, truncateStr(msg, 160))
			}
			if cursorAuthError(msg) {
				// A dead Cursor login: provider-down so the task reroutes and
				// the user still gets an answer; harnessFault keeps it off the
				// model's stats; the short cooldown lets `agent login` take
				// effect within minutes (live 2026-09-13).
				return Result{}, loginNeeded(LegCursor, "cursor-agent login", msg)
			}
			return Result{}, fmt.Errorf("cursor-agent -p: %w: %s", waitErr, truncateStr(msg, 300))
		}
		return Result{}, fmt.Errorf("cursor-agent -p: %w", waitErr)
	}
	return Result{Text: final, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil}, nil
}

// cursorAuthError recognizes a dead Cursor login on cursor-agent's stderr.
func cursorAuthError(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "authentication required") || strings.Contains(m, "agent login") ||
		strings.Contains(m, "cursor_api_key") || strings.Contains(m, "not logged in")
}

// claudeAuthError recognizes a dead Claude login. Like codex and cursor, the
// Claude CLI keeps its own credential store, so a working claude BINARY (and
// a passing `claude --version`) proves nothing about it.
func claudeAuthError(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not logged in") || strings.Contains(m, "please run /login") ||
		strings.Contains(m, "invalid api key") || strings.Contains(m, "oauth token has expired") ||
		strings.Contains(m, "authentication_error")
}

// classifyClaudeFailure maps a claude -p failure to the classes the reroute
// net understands. Claude was the last agent CLI without one: a logged-out
// binary produced a bare "claude error: Not logged in · Please run /login"
// that matched no sentinel, so the director silently degraded to the
// heuristic ladder, the run went unscored, and the leg was never benched -
// every turn paid the same failure again (2026-09-22).
func classifyClaudeFailure(msg string) error {
	if claudeAuthError(msg) {
		// A LoginError is provider-down, so a routed task reroutes and the
		// user still gets an answer; harnessFault() keeps it off the model's
		// reliability stats.
		return loginNeeded(LegClaude, "claude /login", msg)
	}
	if transientProviderError(msg) {
		return fmt.Errorf("claude: %w: %s", ErrProviderDown, truncateStr(msg, 160))
	}
	if strings.Contains(strings.ToLower(msg), "prompt is too long") {
		// The input, not the leg: retrying it overflows again. A bare
		// "claude error" told the user nothing they could act on (2026-10-01).
		return fmt.Errorf("claude: %w: %s", ErrContextOverflow, msg)
	}
	return fmt.Errorf("claude error: %s", msg)
}

// runClaudeTimeout bounds a claude -p call; timeout 0 means unbounded
// (workers doing long jobs). Director calls always pass a deadline so
// routing can never hang the CLI.
func runClaudeTimeout(dir, task string, timeout time.Duration) (Result, error) {
	start := time.Now()
	stop := make(chan struct{})
	go func() { // claude -p has no event bus; heartbeat so long runs aren't silent
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				fmt.Fprintf(os.Stderr, "  … claude still working (%s)\n", time.Since(start).Round(time.Second))
			}
		}
	}()
	defer close(stop)
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	claudeArgs := append([]string{"-p", "--output-format", "json"}, claudePermissionArgs()...)
	if dir != "" { // a worker run gets the memory tools; the director (dir "") plans from the task
		claudeArgs = append(claudeArgs, ClaudeMCPArgs(dir)...)
		claudeArgs = append(claudeArgs, SerenaClaudeMCP(dir)...)
		claudeArgs = append(claudeArgs, ClaudeDirArgs(dir)...)
	}
	claudeCmd := exec.CommandContext(ctx, "claude", claudeArgs...)
	claudeCmd.Stdin = strings.NewReader(task)
	claudeCmd.Dir = dir
	out, err := claudeCmd.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Result{}, fmt.Errorf("claude -p did not finish within %s", timeout)
	}
	if err != nil && len(out) == 0 {
		return Result{}, fmt.Errorf("claude -p: %w", err)
	}
	var r struct {
		IsError        bool               `json:"is_error"`
		APIErrorStatus int                `json:"api_error_status"`
		Result         string             `json:"result"`
		TotalCostUSD   float64            `json:"total_cost_usd"`
		Usage          *ClaudeUsageReport `json:"usage"`
	}
	if jerr := json.Unmarshal(out, &r); jerr != nil {
		return Result{}, fmt.Errorf("parse claude output: %w", jerr)
	}
	if r.APIErrorStatus == http.StatusTooManyRequests ||
		(r.IsError && strings.Contains(strings.ToLower(r.Result), "usage limit")) {
		return Result{}, ErrRateLimited
	}
	if r.IsError {
		return Result{}, classifyClaudeFailure(r.Result)
	}
	tokens := r.Usage.Total()
	return Result{Text: r.Result, Tokens: tokens, TokenUsage: r.Usage.Detail(), CostUSD: r.TotalCostUSD, DurationMs: time.Since(start).Milliseconds()}, nil
}

// partialResult packages the text a run produced before its provider cut it
// off (rate limit) as a partial deliverable. The provider's terminal message
// is stripped when the stream echoed it as text, so the answer does not end
// in "You've hit your session limit".
func partialResult(acc, terminal string, start time.Time, onDelta func(string)) Result {
	text := strings.TrimSpace(acc)
	if t := strings.TrimSpace(terminal); t != "" && strings.HasSuffix(text, t) {
		text = strings.TrimSpace(strings.TrimSuffix(text, t))
	}
	if text == "" {
		return Result{DurationMs: time.Since(start).Milliseconds()}
	}
	return Result{Text: text, Partial: true, DurationMs: time.Since(start).Milliseconds(), Streamed: onDelta != nil}
}

// preferSubstantiveReport returns the deliverable a claude -p session
// actually produced: when the final message is a short trailer (a reaction
// to a subagent notification, "done", …) and an earlier assistant message is
// substantially longer, that earlier message IS the report - return it with
// the trailer appended so nothing is lost.
func preferSubstantiveReport(final, longest string) string {
	f := strings.TrimSpace(final)
	if len(f) >= 800 || len(longest) < 2*len(f)+400 || longest == f {
		return final
	}
	if f == "" {
		return longest
	}
	return longest + "\n\n" + f
}

// observedOpencodeModel is the provider/model opencode reports for the
// message it ran, in the registry's provider/model form.
func observedOpencodeModel(provider, model string) string {
	if model == "" {
		return ""
	}
	if provider == "" {
		return model
	}
	return provider + "/" + model
}
