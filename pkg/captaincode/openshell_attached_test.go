package captaincode

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAttached is a stand-in attached.py. It records the environment it
// was given and writes the report the FAKE_* settings ask for.
const fakeAttached = `import json, os, sys
from pathlib import Path
args = sys.argv[1:]
state = Path(args[args.index("--state") + 1])
(state / "env.json").write_text(json.dumps(dict(os.environ)))
prompt = Path(args[args.index("--prompt-file") + 1]).read_text()
mode = os.environ.get("CAPTAIN_OPENSHELL_PROFILE", "")
SHIELDS = {
    # A capped Shield that could not price a reply kept its reservation.
    "kept-reservation": {"requests": 2, "refused": 0, "priced_responses": 1, "charged_usd": 0.01,
                         "charged_by_source": {"provider": 0.01}, "committed_usd": 0.51},
    "list-price": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 0.03,
                   "charged_by_source": {"provider": 0.01, "list_price": 0.02}, "committed_usd": 0.03},
    "priced-zero": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 0,
                    "charged_by_source": {"provider": 0}, "committed_usd": None},
    "forged-source": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 0.02,
                      "charged_by_source": {"invoice": 0.02}, "committed_usd": None},
    "forged-charge": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 5000,
                      "charged_by_source": {"provider": 5000}, "committed_usd": None},
    "forged-total": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 1500,
                     "charged_by_source": {"provider": 750, "list_price": 750}, "committed_usd": None},
    "mismatched-total": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 0.5,
                         "charged_by_source": {"provider": 0.02}, "committed_usd": None},
    "forged-commitment": {"requests": 2, "refused": 0, "priced_responses": 1, "charged_usd": 0.01,
                          "charged_by_source": {"provider": 0.01}, "committed_usd": 2000},
    "unpriced": {"requests": 2, "refused": 0, "priced_responses": 1, "charged_usd": 0.01,
                 "charged_by_source": {"provider": 0.01}, "committed_usd": None},
    # A capped gateway Shield refunded one request the provider turned away with HTTP 429.
    "rate-limited": {"requests": 3, "refused": 0, "priced_responses": 3, "charged_usd": 0.03,
                     "charged_by_source": {"provider": 0.01, "list_price": 0.02, "rate_limited": 0}, "committed_usd": 0.03},
    "all-rate-limited": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 0,
                         "charged_by_source": {"rate_limited": 0}, "committed_usd": 0},
    # Shield settles a refund at zero, so a refund with an amount is not Shield's.
    "forged-refund": {"requests": 2, "refused": 0, "priced_responses": 2, "charged_usd": 0.02,
                      "charged_by_source": {"provider": 0.01, "rate_limited": 0.01}, "committed_usd": None},
}
if mode == "no-report":
    sys.exit(2)
if mode == "no-sandbox":
    (state / "attached.json").write_text(json.dumps({"verdict": "fail", "error": "no tools named"}))
    sys.exit(1)
report = {"verdict": "fail" if mode == "fail" else "pass", "error": "policy refused" if mode == "fail" else "",
          "cleanup": "delete not confirmed" if mode == "leak" else "deleted", "sandbox": "cc-mcp-1",
          "profile": mode, "mcp_url": "https://data.example.org:443/mcp", "seconds": 42.0,
          "waiver": "attached mode is not qualified; run under the demo waiver", "token_readable_by_agent": True,
          "shield": SHIELDS.get(mode, {"requests": 7, "refused": 0, "priced_responses": 7, "charged_usd": 0.0123,
                                       "charged_by_source": {"provider": 0.0123}, "committed_usd": None}),
          "worker": {"usage": {"steps": 3, "tool_calls": {"captain-mcp_get_item": 1}}}}
(state / "attached.json").write_text(json.dumps(report))
if mode == "blank-answer":
    (state / "answer.txt").write_text(" \n\t\n")
elif mode == "answer-link":
    (state / "big.txt").write_text("x" * 8193)
    (state / "answer.txt").symlink_to(state / "big.txt")
elif mode != "no-answer":
    (state / "answer.txt").write_text("x" * int(mode[7:]) if mode.startswith("answer-") else "summary of: " + prompt)
sys.exit(0 if report["verdict"] == "pass" and mode != "exits-1" else 1)
`

func attachedEnv(t *testing.T, profile string) string {
	t.Helper()
	home := t.TempDir()
	pilot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(pilot, "attached.py"), []byte(fakeAttached), 0o600))
	t.Setenv("HOME", home)
	t.Setenv("CAPTAIN_OPENSHELL_ATTACH", "1")
	t.Setenv("CAPTAIN_OPENSHELL_PILOT", pilot)
	t.Setenv("CAPTAIN_OPENSHELL_PROFILE", profile)
	t.Setenv("CAPTAIN_OPENSHELL_MCP_TOKEN_FILE", "/path/to/token")
	t.Setenv("CAPTAIN_OPENSHELL_PREPARED", "")
	t.Setenv("UNRELATED_SECRET", "must-not-pass")
	t.Setenv("CAPTAIN_STRICT", "")
	t.Setenv("CAPTAIN_MAX_COST", "")
	return home
}

// attachedStarted reports whether a run reached attached.py.
func attachedStarted(t *testing.T, home string) bool {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(home, ".captaincode", "openshell", "*-attached-*", "env.json"))
	require.NoError(t, err)
	return len(found) > 0
}

// Attached mode cannot give the gateway's Shield a share of a strict dollar
// cap, or check the cap that Shield enforces. A gateway capped at $5 must not
// run a task capped at $1, so a strict cap refuses the run before anything
// starts, whichever way the cap was set.
func TestAttachedOpenShellRefusesAStrictCostCap(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  func(t *testing.T) context.Context
	}{
		{"environment cap", func(t *testing.T) context.Context {
			t.Setenv("CAPTAIN_STRICT", "1")
			t.Setenv("CAPTAIN_MAX_COST", "1")
			return context.Background()
		}},
		{"task budget", func(t *testing.T) context.Context {
			ctx, cancel, err := OpenShellBudgetContext(context.Background(), &Budget{Mode: BudgetStrict, MaxCostUSD: 1, StartedAt: time.Now()})
			require.NoError(t, err)
			t.Cleanup(cancel)
			return ctx
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := attachedEnv(t, "gateway-capped-at-5")
			res, err := Workspace{Dir: t.TempDir()}.RunOpenShell(tc.ctx(t), "summarise")
			require.ErrorContains(t, err, "strict dollar cap")
			assert.False(t, attachedStarted(t, home), "attached.py ran under a strict cap")
			require.NotNil(t, res.OpenShellAttempts, "a refusal before dispatch is a known zero")
			assert.Zero(t, res.OpenShellAttempts.Total())
			assert.Zero(t, res.CostUSD)
		})
	}
}

// A dollar cap without CAPTAIN_STRICT is a report column, as for host legs:
// the attached run still starts.
func TestAttachedOpenShellRunsWithoutAStrictCap(t *testing.T) {
	home := attachedEnv(t, "kimi-pro-fireworks")
	t.Setenv("CAPTAIN_MAX_COST", "1")
	_, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
	require.NoError(t, err)
	assert.True(t, attachedStarted(t, home))
}

func TestAttachedOpenShellAnswersWithStatisticsAndNoExport(t *testing.T) {
	home := attachedEnv(t, "kimi-pro-fireworks")
	res, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise the report")
	require.NoError(t, err)
	assert.True(t, res.AnswerOnly)
	assert.Nil(t, res.Export)
	assert.InDelta(t, 0.0123, res.CostUSD, 1e-9)
	assert.True(t, strings.HasPrefix(res.Text, "summary of: summarise the report"), res.Text)
	for _, want := range []string{"Shield: 7 model requests, 0 refused, 7 priced: $0.0123 charged (provider)", "sandbox cc-mcp-1: deleted",
		"waiver: attached mode is not qualified", "https://data.example.org:443/mcp", "captain-mcp_get_item:1", "revoke it now", "sandbox saw this message only"} {
		assert.Contains(t, res.Text, want)
	}
	states, err := filepath.Glob(filepath.Join(home, ".captaincode", "openshell", "*-attached-*", "env.json"))
	require.NoError(t, err)
	require.Len(t, states, 1)
	env, err := os.ReadFile(states[0])
	require.NoError(t, err)
	assert.Contains(t, string(env), `"CAPTAIN_OPENSHELL_MCP_TOKEN_FILE": "/path/to/token"`)
	assert.NotContains(t, string(env), "UNRELATED_SECRET")
}

func TestAttachedOpenShellFailuresAreErrors(t *testing.T) {
	for _, tc := range []struct{ profile, want string }{
		{"exits-1", "exit status 1"}, // its report says pass
		{"fail", "policy refused"},
		{"leak", "sandbox cc-mcp-1 was not confirmed deleted"},
		{"no-sandbox", "no tools named"}, // a refused setting, not a lost sandbox
		{"no-report", "no readable report"},
		{"no-answer", "its answer could not be read"}, // its report says pass
		// OpenCode emitted no text, for example after one MCP call and nothing else.
		{"answer-0", "the attached run passed but produced no answer; record "},
		{"blank-answer", "the attached run passed but produced no answer; record "},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			attachedEnv(t, tc.profile)
			res, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
			require.ErrorContains(t, err, tc.want)
			if tc.profile != "leak" {
				assert.NotContains(t, err.Error(), "not confirmed deleted")
			}
			assert.Nil(t, res.Export)
		})
	}
}

// A bill is measured only when every request Shield forwarded was priced. A
// capped Shield's commitment, which counts kept reservations, is charged as an
// estimate, never as a bill. Each keeps its source in the ledger row.
func TestAttachedOpenShellKeepsChargesApartFromCommitments(t *testing.T) {
	for _, tc := range []struct {
		profile, source, summary string
		cost, committed          float64
		status                   UsageStatus
	}{
		{"kimi-pro-fireworks", "shield:provider", "$0.0123 charged (provider)", 0.0123, 0, UsageMeasured},
		{"list-price", "shield:list_price+provider", "$0.0300 charged (list_price $0.0200, provider $0.0100)", 0.03, 0, UsageMeasured},
		{"kept-reservation", "shield-committed", "$0.5100 committed against its cap", 0, 0.51, UsageEstimated},
		{"unpriced", "", "1 unpriced", 0, 0, UsageUnknown},
		// A request Shield refunded after a 429 is priced at $0, under its own source.
		{"rate-limited", "shield:list_price+provider+rate_limited",
			"3 priced: $0.0300 charged (list_price $0.0200, provider $0.0100, rate_limited $0.0000)", 0.03, 0, UsageMeasured},
		// Every request refunded is a $0 turn, which reads as unknown like any other.
		{"all-rate-limited", "", "2 priced: $0.0000 charged (rate_limited)", 0, 0, UsageUnknown},
		{"forged-refund", "", "attached.json is not valid, so the cost is unknown", 0, 0, UsageUnknown},
		// attached.json is the pilot checkout's word: a source or amount Shield
		// never writes makes the cost unknown, and reaches no record.
		{"forged-source", "", "attached.json is not valid, so the cost is unknown", 0, 0, UsageUnknown},
		{"forged-charge", "", "attached.json is not valid, so the cost is unknown", 0, 0, UsageUnknown},
		{"forged-total", "", "attached.json is not valid, so the cost is unknown", 0, 0, UsageUnknown},
		{"mismatched-total", "", "attached.json is not valid, so the cost is unknown", 0, 0, UsageUnknown},
		{"forged-commitment", "", "attached.json is not valid, so the cost is unknown", 0, 0, UsageUnknown},
		// A $0 bill is not recorded as measured, as for a sandbox worker.
		{"priced-zero", "", "2 priced: $0.0000 charged (provider)", 0, 0, UsageUnknown},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			attachedEnv(t, tc.profile)
			res, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
			require.NoError(t, err)
			assert.InDelta(t, tc.cost, res.CostUSD, 1e-9)
			assert.InDelta(t, tc.committed, res.CostCommitted, 1e-9)
			assert.Contains(t, res.Text, tc.summary)
			assert.NotContains(t, res.Text, "invoice")
			usage := OpenShellUsage(res)
			assert.Equal(t, tc.status, usage.CostStatus)
			assert.Equal(t, tc.source, usage.PriceSource)
			assert.InDelta(t, tc.cost+tc.committed, usage.CostUSD, 1e-9)
		})
	}
}

// A passing run delivers its whole answer, up to openShellAnswerLimit bytes.
// A longer one is not cut and not dropped: the turn fails and names the file
// that holds it.
func TestAttachedOpenShellDeliversTheAnswerOrFails(t *testing.T) {
	attachedEnv(t, "answer-8192")
	res, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(res.Text, strings.Repeat("x", 8192)+"\n\nOpenShell (attached"), res.Text[:40])

	home := attachedEnv(t, "answer-8193")
	res, err = Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
	require.Error(t, err, "a passing run whose answer was not delivered succeeded")
	answers, globErr := filepath.Glob(filepath.Join(home, ".captaincode", "openshell", "*-attached-*", "answer.txt"))
	require.NoError(t, globErr)
	require.Len(t, answers, 1)
	assert.ErrorContains(t, err, "the answer is 8193 bytes, over the 8192-byte limit for a turn, and was not delivered; read it in ")
	assert.ErrorContains(t, err, answers[0])
	assert.NotContains(t, res.Text, "xxxx", "a partial answer was delivered")
	assert.Contains(t, res.Text, "sandbox cc-mcp-1: deleted")
}

// A symlinked answer.txt is refused unread, whatever it points at, so the
// error must not report the size of the file behind the link.
func TestAttachedOpenShellSymlinkedAnswerIsUnreadable(t *testing.T) {
	attachedEnv(t, "answer-link")
	_, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
	require.ErrorContains(t, err, "openshell: the attached run passed but its answer could not be read (")
	assert.NotContains(t, err.Error(), "8193 bytes", "the size behind the link is not the answer's")
}

// A stopped or timed-out turn whose sandbox is still there must say so: the
// worker in it can read the MCP token.
func TestAttachedOpenShellEndingsSayWhatEndedThemAndWhatIsLeft(t *testing.T) {
	const script = `import json, signal, sys, time
from pathlib import Path
args = sys.argv[1:]
state = Path(args[args.index("--state") + 1])
def stop(*_):
    (state / "attached.json").write_text(json.dumps({"verdict": "fail", "error": "stopped by SIGTERM",
        "cleanup": "CLEANUP", "sandbox": "cc-mcp-2", "timed_out": TIMED}))
    sys.exit(1)
signal.signal(signal.SIGTERM, stop)
(state / "started").write_text("")
if TIMED:
    stop()
time.sleep(60)
`
	for _, tc := range []struct {
		name, cleanup string
		cancel, timed bool
		want          error
	}{
		{"stopped, deleted", "deleted", true, false, ErrInterrupted},
		{"stopped, not deleted", "delete not confirmed", true, false, ErrInterrupted},
		{"turn limit, deleted", "deleted", false, false, context.DeadlineExceeded},
		{"turn limit, not deleted", "delete not confirmed", false, false, context.DeadlineExceeded},
		{"worker limit, deleted", "deleted", false, true, context.DeadlineExceeded},
		{"worker limit, not deleted", "delete not confirmed", false, true, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := attachedEnv(t, "kimi-pro-fireworks")
			timed := "False"
			if tc.timed {
				timed = "True"
			}
			body := strings.NewReplacer("CLEANUP", tc.cleanup, "TIMED", timed).Replace(script)
			require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("CAPTAIN_OPENSHELL_PILOT"), "attached.py"), []byte(body), 0o600))
			if !tc.cancel && !tc.timed {
				t.Setenv("CAPTAIN_WORKER_TIMEOUT", "3s")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				go func() {
					for ctx.Err() == nil {
						if found, _ := filepath.Glob(filepath.Join(home, ".captaincode", "openshell", "*-attached-*", "started")); len(found) == 1 {
							cancel()
						}
						time.Sleep(20 * time.Millisecond)
					}
				}()
			}
			_, err := Workspace{Dir: t.TempDir()}.RunOpenShell(ctx, "summarise")
			require.ErrorIs(t, err, tc.want)
			for _, other := range []error{ErrInterrupted, context.DeadlineExceeded} {
				if other != tc.want {
					assert.NotErrorIs(t, err, other)
				}
			}
			if tc.cleanup == "deleted" {
				assert.NotContains(t, err.Error(), "not confirmed deleted")
			} else {
				assert.ErrorContains(t, err, "sandbox cc-mcp-2 was not confirmed deleted")
			}
		})
	}
}

// Captain kills attached.py openShellWaitDelay after it stops it. Deletion
// must give up, and the report be written, before that.
func TestAttachedDeletionEndsBeforeCaptainStopsWaiting(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "examples", "openshell-pilot", "attached.py"))
	require.NoError(t, err)
	found := regexp.MustCompile(`(?m)^DELETE_SECONDS = (\d+)$`).FindSubmatch(source)
	require.NotNil(t, found)
	seconds, err := strconv.Atoi(string(found[1]))
	require.NoError(t, err)
	assert.LessOrEqual(t, time.Duration(seconds)*time.Second, openShellWaitDelay-30*time.Second)
}

func TestAttachedOpenShellNeedsATrustedPilot(t *testing.T) {
	attachedEnv(t, "kimi-pro-fireworks")
	t.Setenv("CAPTAIN_OPENSHELL_PILOT", "")
	_, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
	require.ErrorContains(t, err, "CAPTAIN_OPENSHELL_PILOT")
}

func TestOpenShellWithoutAttachStillNeedsThePreparedRuntime(t *testing.T) {
	attachedEnv(t, "kimi-pro-fireworks")
	t.Setenv("CAPTAIN_OPENSHELL_ATTACH", "")
	_, err := Workspace{Dir: t.TempDir()}.RunOpenShell(context.Background(), "summarise")
	require.ErrorContains(t, err, "CAPTAIN_OPENSHELL_PREPARED")
}

// fakeStoppable stands in for attached.py during a long worker: it starts a
// child (the openshell exec) and, on SIGTERM, writes its report and exits.
const fakeStoppable = `import json, os, signal, subprocess, sys, time
from pathlib import Path
args = sys.argv[1:]
state = Path(args[args.index("--state") + 1])
child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(60)"])
(state / "child.pid").write_text(str(child.pid))
def stop(*_):
    (state / "attached.json").write_text(json.dumps({"verdict": "fail", "error": "stopped by SIGTERM",
        "cleanup": "deleted", "sandbox": "cc-mcp-2"}))
    sys.exit(1)
signal.signal(signal.SIGTERM, stop)
(state / "started").write_text("")
time.sleep(60)
`

func TestAttachedOpenShellStopReachesTheWholeProcessGroup(t *testing.T) {
	home := attachedEnv(t, "kimi-pro-fireworks")
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("CAPTAIN_OPENSHELL_PILOT"), "attached.py"), []byte(fakeStoppable), 0o600))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if found, _ := filepath.Glob(filepath.Join(home, ".captaincode", "openshell", "*-attached-*", "started")); len(found) == 1 {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	start := time.Now()
	res, err := Workspace{Dir: t.TempDir()}.RunOpenShell(ctx, "summarise")
	require.Error(t, err)
	// The child holds the output pipe: had it not been signalled, Run would
	// wait for its 60 seconds.
	assert.Less(t, time.Since(start), 20*time.Second)
	assert.Contains(t, res.Text, "sandbox cc-mcp-2: deleted")
	pids, _ := filepath.Glob(filepath.Join(home, ".captaincode", "openshell", "*-attached-*", "child.pid"))
	require.Len(t, pids, 1)
	data, err := os.ReadFile(pids[0])
	require.NoError(t, err)
	pid, err := strconv.Atoi(string(data))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return syscall.Kill(pid, 0) != nil }, 5*time.Second, 50*time.Millisecond,
		"the exec child outlived the stop")
}
