package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openShellHTTPBrain(t *testing.T) *brain {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAPTAIN_OPENSHELL_PREPARED", "")
	for _, key := range []string{"CAPTAIN_MAX_ATTEMPTS", "CAPTAIN_MAX_WALLTIME", "CAPTAIN_MAX_COST", "CAPTAIN_STRICT"} {
		t.Setenv(key, "")
	}
	b := teamBrain()
	b.processID = "http-test"
	b.cancelTree = captaincode.NewCancelTree()
	var err error
	b.ledger, err = captaincode.LoadLedger()
	require.NoError(t, err)
	b.captureTestFn = func(context.Context, string) (*captaincode.CheckEvidence, error) {
		t.Error("sandbox HTTP path ran host verification")
		return nil, errors.New("host verification forbidden")
	}
	return b
}

func openShellHTTPRequest(t *testing.T, dir, model, task string, stream bool) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"model": model, "stream": stream,
		"messages": []map[string]string{{"role": "user", "content": task}},
	})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set(workspaceHeader, dir)
	return r
}

func openShellHTTPResult(dir string) captaincode.Result {
	return captaincode.Result{OpenShellAttempts: &captaincode.OpenShellAttemptUsage{Workers: 1}, Text: "OpenShell pass: exported (not applied)", Export: &captaincode.VerifiedExport{
		Repository: dir, Runtime: "vm", RunRecord: filepath.Join(dir, "run.json"),
		Manifest: captaincode.PatchManifest{
			BaseRevision: strings.Repeat("a", 40), ChangedFiles: []string{"parser.py"},
			DiffPath: filepath.Join(dir, "integrated.patch"), DiffDigest: strings.Repeat("b", 64),
			Check: &captaincode.CheckEvidence{Command: []string{"python3", "-m", "unittest"}, Passed: true},
		},
	}}
}

func TestOpenShellHTTPPersistsBeforeResponding(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, model := range []string{"openshell", "auto"} {
			t.Run(model+"/"+map[bool]string{false: "json", true: "stream"}[stream], func(t *testing.T) {
				b := openShellHTTPBrain(t)
				dir := gitRepoWithChange(t)
				index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
				require.NoError(t, err)
				before, err := os.ReadFile(filepath.Join(dir, "a.go"))
				require.NoError(t, err)
				b.storeTeamPlan("fix parser", captaincode.Plan{Workers: []captaincode.Worker{{Leg: captaincode.LegCursor}}})
				var calls int
				b.runWorkerFn = func(leg captaincode.Leg, prompt string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
					calls++
					assert.Equal(t, captaincode.LegOpenShell, leg)
					assert.Equal(t, "[user]\nfix parser\n\n"+openShellRules(captaincode.Workspace{Dir: dir}), prompt)
					stored, err := captaincode.LoadLedger()
					require.NoError(t, err)
					require.Len(t, stored.AttemptStates, 1)
					assert.Equal(t, captaincode.StateRunning, stored.AttemptStates[0].State)
					assert.Equal(t, "http-test", stored.AttemptStates[0].ProcessID)
					assert.NoDirExists(t, filepath.Join(dir, ".agents"))
					return leg, openShellHTTPResult(dir), nil
				}
				rec := httptest.NewRecorder()
				b.chatCompletions(rec, openShellHTTPRequest(t, dir, model, "/openshell fix parser", stream))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), "exported (not applied)")
				assert.Equal(t, 1, calls)
				stored, err := captaincode.LoadLedger()
				require.NoError(t, err)
				taskID, attemptID := rec.Header().Get("X-Captain-Task-ID"), rec.Header().Get("X-Captain-Attempt-ID")
				require.NotEmpty(t, taskID)
				require.NotEmpty(t, attemptID)
				attempt := stored.AttemptStateFor(attemptID)
				require.NotNil(t, attempt)
				assert.Equal(t, captaincode.StateSucceeded, attempt.State)
				require.NotNil(t, attempt.Export)
				assert.Equal(t, taskID, attempt.Export.Manifest.TaskID)
				assert.Empty(t, attempt.ChangedFiles)
				assert.Empty(t, attempt.DiffPath)
				assert.Contains(t, captaincode.FormatHandoffBrief(*stored.HandoffFor(taskID)), "exported (not applied)")
				after, err := os.ReadFile(filepath.Join(dir, "a.go"))
				require.NoError(t, err)
				assert.Equal(t, before, after)
				afterIndex, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
				require.NoError(t, err)
				assert.Equal(t, index, afterIndex)
				assert.Empty(t, b.cancelTree.TaskIDs())
			})
		}
	}
}

func TestOpenShellHTTPRejectsUnsafePrelude(t *testing.T) {
	for _, tc := range []struct{ name, task, dir, want string }{
		{"oversize", strings.Repeat("x", 16385), "", "host compaction is disabled"},
		{"directive only", "/openshell", "", "provide a user task"},
		{"directives only", " /openshell  /quality ", "", "provide a user task"},
		{"gate", "/openshell fix parser gate: touch host-marker", "", "host gates"},
		{"sequence", "/openshell fix parser > /cursor review", "", "host and sandbox"},
		{"mixed parallel", "/openshell fix parser + /cursor review", "", "host and sandbox"},
		{"relative workspace", "fix parser", "relative", "existing absolute directory"},
		{"missing workspace", "fix parser", "/nonexistent-captain-test-repository", "existing absolute directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openShellHTTPBrain(t)
			dir := tc.dir
			if dir == "" {
				dir = t.TempDir()
			}
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				t.Error("invalid request dispatched a worker")
				return leg, captaincode.Result{}, nil
			}
			rec := httptest.NewRecorder()
			b.chatCompletions(rec, openShellHTTPRequest(t, dir, "openshell", tc.task, false))
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.want)
			assert.Empty(t, b.ledger.AttemptStates)
		})
	}
}

func TestOpenShellHTTPFailureCannotSucceed(t *testing.T) {
	for _, mode := range []string{"configuration", "no export", "verification", "reroute"} {
		t.Run(mode, func(t *testing.T) {
			b := openShellHTTPBrain(t)
			dir := t.TempDir()
			if mode != "configuration" {
				b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
					res := openShellHTTPResult(dir)
					switch mode {
					case "no export":
						res.Export = nil
					case "verification":
						return leg, res, errors.New("sandbox check failed")
					case "reroute":
						return captaincode.LegCursor, res, nil
					}
					return leg, res, nil
				}
			}
			rec := httptest.NewRecorder()
			b.chatCompletions(rec, openShellHTTPRequest(t, dir, "openshell", "fix parser", false))
			assert.NotEqual(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "chat.completion")
			assert.NotContains(t, rec.Body.String(), "exported (not applied)")
			stored, err := captaincode.LoadLedger()
			require.NoError(t, err)
			require.Len(t, stored.AttemptStates, 1)
			assert.Equal(t, captaincode.StateFailed, stored.AttemptStates[0].State)
			assert.Nil(t, stored.AttemptStates[0].Export)
		})
	}
}

func TestOpenShellHTTPCancellationWithholdsEvenCompletedExport(t *testing.T) {
	for _, mode := range []string{"disconnect", "task cancel", "interrupt"} {
		t.Run(mode, func(t *testing.T) {
			b := openShellHTTPBrain(t)
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				switch mode {
				case "disconnect":
					cancel()
				case "task cancel":
					b.cancelTask(b.ledger.AttemptStates[0].TaskID)
				case "interrupt":
					b.steers.mu.Lock()
					for steer := range b.steers.live {
						steer.Interrupt("test interrupt")
					}
					b.steers.mu.Unlock()
				}
				return leg, openShellHTTPResult(dir), nil
			}
			rec := httptest.NewRecorder()
			b.chatCompletions(rec, openShellHTTPRequest(t, dir, "openshell", "fix parser", false).WithContext(ctx))
			assert.NotContains(t, rec.Body.String(), "exported (not applied)")
			stored, err := captaincode.LoadLedger()
			require.NoError(t, err)
			require.Len(t, stored.AttemptStates, 1)
			assert.Equal(t, captaincode.StateCancelled, stored.AttemptStates[0].State)
			assert.Nil(t, stored.AttemptStates[0].Export)
			assert.Empty(t, b.cancelTree.TaskIDs())
		})
	}
}

// The message of a stopped run replaced the error that named a sandbox still
// running, with the MCP token in it.
func TestOpenShellHTTPStoppedRunStillNamesASandboxLeftRunning(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, left := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%v/left=%v", stream, left), func(t *testing.T) {
				b := openShellHTTPBrain(t)
				b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
					b.steers.mu.Lock()
					for steer := range b.steers.live {
						steer.Interrupt("test interrupt")
					}
					b.steers.mu.Unlock()
					if left {
						return leg, captaincode.Result{}, errors.Join(&captaincode.SandboxLeftError{Sandbox: "cc-mcp-7", Record: "/state"}, captaincode.ErrInterrupted)
					}
					return leg, captaincode.Result{}, captaincode.ErrInterrupted
				}
				rec := httptest.NewRecorder()
				b.chatCompletions(rec, openShellHTTPRequest(t, t.TempDir(), "openshell", "read the report", stream))
				assert.Equal(t, left, strings.Contains(rec.Body.String(), "sandbox cc-mcp-7 was not confirmed deleted"), rec.Body.String())
				require.Len(t, b.ledger.AttemptStates, 1)
				assert.Equal(t, captaincode.StateCancelled, b.ledger.AttemptStates[0].State)
			})
		}
	}
}

func TestOpenShellHTTPDedupeIsWorkspaceScopedAndNeverReplaysCompletedExport(t *testing.T) {
	b := openShellHTTPBrain(t)
	first, second := t.TempDir(), t.TempDir()
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return leg, openShellHTTPResult(first), nil
	}
	r := openShellHTTPRequest(t, first, "openshell", "fix parser", false)
	go func() { defer close(done); b.chatCompletions(httptest.NewRecorder(), r) }()
	defer func() { close(release); <-done }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, second, "openshell", "fix parser", false))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, int32(2), calls.Load())
	rec = httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, second, "openshell", "fix parser", false))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, int32(3), calls.Load())
}

func TestOpenShellHTTPRefusesDispatchWhenLedgerCannotBeSaved(t *testing.T) {
	b := openShellHTTPBrain(t)
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	state := filepath.Join(home, ".captaincode")
	require.NoError(t, os.MkdirAll(state, 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(state, "state.json"), 0o700))
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		t.Error("worker ran without a durable dispatch record")
		return leg, captaincode.Result{}, nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, t.TempDir(), "openshell", "fix parser", false))
	assert.Contains(t, rec.Body.String(), "save dispatch")
	assert.NotEqual(t, http.StatusOK, rec.Code)
	for _, ts := range b.ledger.TaskStates {
		assert.True(t, ts.State.IsTerminal(), "an undispatched task stays %s in memory", ts.State)
	}
	for _, as := range b.ledger.AttemptStates {
		assert.True(t, as.State.IsTerminal(), "an undispatched attempt stays %s in memory", as.State)
	}
}

func TestOpenShellHTTPConcurrentRetryWaitsForOneExport(t *testing.T) {
	b := openShellHTTPBrain(t)
	dir := t.TempDir()
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return leg, openShellHTTPResult(dir), nil
	}
	r := openShellHTTPRequest(t, dir, "openshell", "fix parser", false)
	go func() { defer close(done); b.chatCompletions(httptest.NewRecorder(), r) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	b.chatCompletions(httptest.NewRecorder(), openShellHTTPRequest(t, dir, "openshell", "fix parser", false).WithContext(ctx))
	assert.Equal(t, int32(1), calls.Load())
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("original request did not finish")
	}
	stored, err := captaincode.LoadLedger()
	require.NoError(t, err)
	require.Len(t, stored.AttemptStates, 1)
	assert.Equal(t, captaincode.StateSucceeded, stored.AttemptStates[0].State)
}

func TestOpenShellHTTPDoesNotBypassConfiguredBudgets(t *testing.T) {
	for _, mode := range []string{"attempts", "cost"} {
		t.Run(mode, func(t *testing.T) {
			b := openShellHTTPBrain(t)
			switch mode {
			case "attempts":
				t.Setenv("CAPTAIN_MAX_ATTEMPTS", "-1")
			case "cost":
				t.Setenv("CAPTAIN_MAX_COST", "NaN")
				t.Setenv("CAPTAIN_STRICT", "1")
			}
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				t.Error("worker bypassed configured budget")
				return leg, captaincode.Result{}, nil
			}
			rec := httptest.NewRecorder()
			b.chatCompletions(rec, openShellHTTPRequest(t, t.TempDir(), "openshell", "fix parser", false))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			if mode == "cost" {
				assert.Contains(t, rec.Body.String(), "CAPTAIN_MAX_COST")
			} else {
				assert.Contains(t, rec.Body.String(), "CAPTAIN_MAX_ATTEMPTS")
			}
			assert.Empty(t, b.ledger.AttemptStates)
		})
	}
}

func TestOpenShellHTTPCarriesAStrictCostCapToTheSandboxRun(t *testing.T) {
	b := openShellHTTPBrain(t)
	t.Setenv("CAPTAIN_MAX_COST", "1")
	t.Setenv("CAPTAIN_STRICT", "1")
	var limit float64
	b.runOpenShellWorkflowFn = func(ctx context.Context, _ captaincode.Workspace, _ captaincode.Workflow, _ string) (captaincode.Result, error) {
		limit = captaincode.OpenShellCostLimit(ctx)
		return openShellHTTPResult("/fixture"), nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, t.TempDir(), "openshell", "/openshell fix a + /openshell fix b", false))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1.0, limit, "Shield enforces the cap; the brain must hand it to the run")
}

func TestOpenShellHTTPWorkflowPersistsAndCancels(t *testing.T) {
	for _, connector := range []string{" + ", " > "} {

		for _, mode := range []string{"success", "failure", "disconnect", "task cancel", "no export"} {
			t.Run(connector+mode, func(t *testing.T) {
				b := openShellHTTPBrain(t)
				dir := t.TempDir()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
					t.Fatal("parallel workflow entered solo dispatch")
					return leg, captaincode.Result{}, nil
				}
				b.runOpenShellWorkflowFn = func(runCtx context.Context, ws captaincode.Workspace, wf captaincode.Workflow, history string) (captaincode.Result, error) {
					assert.Equal(t, dir, ws.Dir)
					assert.Equal(t, "edit a", wf.Stages[0].Legs[0].Prompt)
					if connector == " + " {
						require.Len(t, wf.Stages, 1)
						require.Len(t, wf.Stages[0].Legs, 2)
						assert.Equal(t, "edit b", wf.Stages[0].Legs[1].Prompt)
					} else {
						require.Len(t, wf.Stages, 2)
						assert.Equal(t, "edit b", wf.Stages[1].Legs[0].Prompt)
					}
					assert.Equal(t, "[system]\nkeep public APIs stable\n\n"+openShellRules(captaincode.Workspace{}), history)
					stored, err := captaincode.LoadLedger()
					require.NoError(t, err)
					require.Len(t, stored.AttemptStates, 1)
					assert.Equal(t, captaincode.StateRunning, stored.AttemptStates[0].State)
					assert.NoDirExists(t, filepath.Join(dir, ".agents"))
					res := openShellHTTPResult(dir)
					switch mode {
					case "failure":
						return res, errors.New("one required worker failed")
					case "disconnect":
						cancel()
					case "task cancel":
						b.cancelTask(stored.AttemptStates[0].TaskID)
					case "no export":
						res.Export = nil
					}
					if mode == "disconnect" || mode == "task cancel" {
						assert.ErrorIs(t, runCtx.Err(), context.Canceled)
					}
					return res, nil
				}
				body, err := json.Marshal(map[string]any{"model": "auto", "messages": []map[string]string{
					{"role": "system", "content": "keep public APIs stable"},
					{"role": "user", "content": "/openshell edit a" + connector + "/openshell edit b"},
				}})
				require.NoError(t, err)
				r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body)).WithContext(ctx)
				r.Header.Set(workspaceHeader, dir)
				rec := httptest.NewRecorder()
				b.chatCompletions(rec, r)
				stored, err := captaincode.LoadLedger()
				require.NoError(t, err)
				require.Len(t, stored.AttemptStates, 1)
				attempt := stored.AttemptStates[0]
				if mode == "success" {
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					assert.Equal(t, captaincode.StateSucceeded, attempt.State)
					require.NotNil(t, attempt.Export)
					assert.Contains(t, captaincode.FormatHandoffBrief(*stored.HandoffFor(attempt.TaskID)), "exported (not applied)")
				} else {
					assert.NotEqual(t, captaincode.StateSucceeded, attempt.State)
					assert.Nil(t, attempt.Export)
					assert.NotContains(t, rec.Body.String(), "exported (not applied)")
				}
				assert.Empty(t, b.cancelTree.TaskIDs())
			})
		}
	}
}

func TestOpenShellHTTPSingleReviewUsesWorkflowBoundary(t *testing.T) {
	b := openShellHTTPBrain(t)
	dir := t.TempDir()
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		t.Fatal("review entered edit dispatch")
		return leg, captaincode.Result{}, nil
	}
	calls := 0
	b.runOpenShellWorkflowFn = func(_ context.Context, _ captaincode.Workspace, wf captaincode.Workflow, history string) (captaincode.Result, error) {
		calls++
		require.Len(t, wf.Stages, 1)
		require.Len(t, wf.Stages[0].Legs, 1)
		assert.Equal(t, "--review inspect parser", wf.Stages[0].Legs[0].Prompt)
		assert.Equal(t, openShellRules(captaincode.Workspace{}), history, "no conversation: only the plain-writing rules")
		res := openShellHTTPResult(dir)
		res.Export.Manifest.ChangedFiles = nil
		res.Text = "verified unchanged snapshot; nothing to apply"
		return res, nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, dir, "auto", "/openshell --review inspect parser", false))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, calls)
	assert.Contains(t, rec.Body.String(), "nothing to apply")
	stored, err := captaincode.LoadLedger()
	require.NoError(t, err)
	attempt := stored.AttemptStateFor(rec.Header().Get("X-Captain-Attempt-ID"))
	require.NotNil(t, attempt)
	assert.Equal(t, captaincode.StateSucceeded, attempt.State)
	require.NotNil(t, attempt.Export)
	assert.Empty(t, attempt.Export.Manifest.ChangedFiles)
}

func TestOpenShellHTTPWallTimeWithholdsLateExport(t *testing.T) {
	b := openShellHTTPBrain(t)
	t.Setenv("CAPTAIN_MAX_WALLTIME", "100ms")
	var called bool
	b.runOpenShellWorkflowFn = func(ctx context.Context, ws captaincode.Workspace, _ captaincode.Workflow, _ string) (captaincode.Result, error) {
		called = true
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.LessOrEqual(t, time.Until(deadline), 100*time.Millisecond)
		<-ctx.Done()
		return openShellHTTPResult(ws.Dir), nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, t.TempDir(), "openshell", "/openshell edit a > /openshell edit b", false))
	require.True(t, called)
	assert.NotEqual(t, http.StatusOK, rec.Code)
	stored, err := captaincode.LoadLedger()
	require.NoError(t, err)
	require.Len(t, stored.AttemptStates, 1)
	attempt := stored.AttemptStates[0]
	assert.Equal(t, captaincode.StateFailed, attempt.State)
	assert.Nil(t, attempt.Export)
	budget := stored.BudgetFor(attempt.TaskID)
	require.NotNil(t, budget)
	assert.Equal(t, int64(100), budget.MaxWallMs)
	assert.Equal(t, captaincode.StopTimeExhausted, budget.StopReason)
}

func TestOpenShellHTTPPersistsAttemptCapAndAdmissionFailure(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(map[bool]string{false: "admitted", true: "refused"}[refused], func(t *testing.T) {
			b := openShellHTTPBrain(t)
			t.Setenv("CAPTAIN_MAX_ATTEMPTS", "2")
			dir := t.TempDir()
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				stored, err := captaincode.LoadLedger()
				require.NoError(t, err)
				require.Len(t, stored.TaskStates, 1)
				budget := stored.BudgetFor(stored.TaskStates[0].TaskID)
				require.NotNil(t, budget)
				assert.Equal(t, 2, budget.MaxAttempts)
				if refused {
					return leg, captaincode.Result{OpenShellAttempts: &captaincode.OpenShellAttemptUsage{}}, captaincode.ErrOpenShellAttemptCap
				}
				return leg, openShellHTTPResult(dir), nil
			}
			rec := httptest.NewRecorder()
			b.chatCompletions(rec, openShellHTTPRequest(t, dir, "openshell", "fix parser", false))
			stored, err := captaincode.LoadLedger()
			require.NoError(t, err)
			require.Len(t, stored.TaskStates, 1)
			task := stored.TaskStates[0]
			budget := stored.BudgetFor(task.TaskID)
			require.NotNil(t, budget)
			if refused {
				assert.Equal(t, captaincode.StateFailed, task.State)
				assert.Equal(t, captaincode.StopAttemptsExhausted, budget.StopReason)
				assert.Zero(t, budget.UnmeasuredExecutions, "an admission refusal ran nothing; its count is known")
				assert.Zero(t, budget.SettledAttempts)
				assert.Nil(t, stored.AttemptStates[0].Export)
			} else {
				assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				assert.Equal(t, captaincode.StateSucceeded, task.State)
				assert.Empty(t, budget.StopReason)
			}
		})
	}
}

func TestOpenShellHTTPAttachedStreamingRetryKeepsTheStreamAlive(t *testing.T) {
	old := sseKeepaliveEvery
	sseKeepaliveEvery = 10 * time.Millisecond
	defer func() { sseKeepaliveEvery = old }()
	for _, outcome := range []string{"export", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			b := openShellHTTPBrain(t)
			dir := t.TempDir()
			started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				if calls.Add(1) == 1 {
					close(started)
				}
				<-release
				if outcome == "failure" {
					return leg, captaincode.Result{OpenShellAttempts: &captaincode.OpenShellAttemptUsage{Workers: 1}}, errors.New("verification failed")
				}
				return leg, openShellHTTPResult(dir), nil
			}
			go func() {
				defer close(done)
				b.chatCompletions(httptest.NewRecorder(), openShellHTTPRequest(t, dir, "openshell", "fix parser", false))
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("worker did not start")
			}
			rec := newHeartbeatRecorder()
			retried := make(chan struct{})
			go func() {
				defer close(retried)
				b.chatCompletions(rec, openShellHTTPRequest(t, dir, "openshell", "fix parser", true))
			}()
			// The worker is released once the retry has attached and sent a
			// heartbeat. A fixed 150ms sleep failed on a loaded CI runner
			// (CI run 49023068299): the retry reached the
			// running request after the worker finished, so it either sent no
			// keepalive or ran a second sandbox of its own.
			select {
			case <-rec.heartbeat:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("the retry sent no keepalive while it waited")
			}
			close(release)
			for _, ch := range []chan struct{}{done, retried} {
				select {
				case <-ch:
				case <-time.After(5 * time.Second):
					t.Fatal("a request did not finish")
				}
			}
			assert.Equal(t, int32(1), calls.Load(), "the retry attached instead of starting a second sandbox")
			body := rec.Body.String()
			assert.Contains(t, body, "already running")
			assert.Contains(t, body, ": keepalive")
			assert.Contains(t, body, "[DONE]")
			if outcome == "export" {
				assert.Contains(t, body, "exported (not applied)")
			} else {
				assert.Contains(t, body, "verification failed")
				assert.NotContains(t, body, "exported (not applied)")
			}
		})
	}
}

// heartbeatRecorder is an httptest recorder that closes heartbeat once the
// stream has said it attached to the running request and then sent a
// keepalive, so a test can wait for that instead of sleeping.
type heartbeatRecorder struct {
	*httptest.ResponseRecorder
	mu        sync.Mutex
	attached  bool
	once      sync.Once
	heartbeat chan struct{}
}

func newHeartbeatRecorder() *heartbeatRecorder {
	return &heartbeatRecorder{ResponseRecorder: httptest.NewRecorder(), heartbeat: make(chan struct{})}
}

func (r *heartbeatRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if bytes.Contains(p, []byte("already running")) {
		r.attached = true
	}
	if r.attached && bytes.Contains(p, []byte(": keepalive")) {
		r.once.Do(func() { close(r.heartbeat) })
	}
	return r.ResponseRecorder.Write(p)
}

// An attached /openshell turn answers in text and changes no file: it is
// delivered without an export, and the attempt records none.
func TestOpenShellHTTPDeliversAnAnswerOnlyResult(t *testing.T) {
	b := openShellHTTPBrain(t)
	dir := t.TempDir()
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		return leg, captaincode.Result{AnswerOnly: true, CostUSD: 0.17, Text: "Three findings.\n\nShield: 14 model requests"}, nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellHTTPRequest(t, dir, "openshell", "/openshell summarise the report", false))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "Three findings.")
	assert.Contains(t, rec.Body.String(), "Shield: 14 model requests")
	stored, err := captaincode.LoadLedger()
	require.NoError(t, err)
	require.Len(t, stored.AttemptStates, 1)
	assert.Equal(t, captaincode.StateSucceeded, stored.AttemptStates[0].State)
	assert.Nil(t, stored.AttemptStates[0].Export)
}

// A TUI turn carries OpenCode's own system prompt, longer than the 16384
// character limit and full of host paths (live 2026-12-14: /openshell typed in
// captaincode got a 400). An attached sandbox runs its own OpenCode, so it gets
// the typed task alone.
func TestAttachedOpenShellTakesTheTypedTaskFromATUITurn(t *testing.T) {
	t.Setenv("CAPTAIN_OPENSHELL_ATTACH", "1")
	b := openShellHTTPBrain(t)
	dir := t.TempDir()
	var got string
	b.runWorkerFn = func(leg captaincode.Leg, task string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		got = task
		return leg, captaincode.Result{AnswerOnly: true, Text: "Three findings."}, nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellTUIRequest(t, dir, "/openshell summarise the report"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, got, "summarise the report")
	assert.NotContains(t, got, "/home/dev/host-only")
	assert.NotContains(t, got, "earlier answer")
	assert.NotContains(t, got, "/openshell")
}

// Without attached mode the whole conversation still goes to the sandbox, so
// the limit still refuses a turn that would not fit.
func TestOpenShellStillRefusesAnOversizeTUITurnWhenNotAttached(t *testing.T) {
	b := openShellHTTPBrain(t)
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		t.Fatal("an oversize conversation reached a sandbox")
		return leg, captaincode.Result{}, nil
	}
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellTUIRequest(t, t.TempDir(), "/openshell summarise the report"))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "host compaction is disabled")
}

// An attached turn is still refused when the typed task alone is too long.
func TestAttachedOpenShellRefusesAnOversizeTask(t *testing.T) {
	t.Setenv("CAPTAIN_OPENSHELL_ATTACH", "1")
	b := openShellHTTPBrain(t)
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, openShellTUIRequest(t, t.TempDir(), "/openshell "+strings.Repeat("x", 16385)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	// The conversation is not sent in attached mode, so the refusal names
	// the typed message.
	assert.Contains(t, rec.Body.String(), "16384 characters in the typed message")
	assert.NotContains(t, rec.Body.String(), "conversation")
}

func openShellTUIRequest(t *testing.T, dir, task string) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"model": "openshell",
		"messages": []map[string]string{
			{"role": "system", "content": "You are OpenCode. Workspace /home/dev/host-only. " + strings.Repeat("Tool rules. ", 2000)},
			{"role": "user", "content": "hello"},
			{"role": "assistant", "content": "earlier answer"},
			{"role": "user", "content": task},
		},
	})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set(workspaceHeader, dir)
	return r
}

// Attached mode changes only the plain /openshell turn. A typed workflow and
// a planned /team /openshell keep their own paths and the conversation as
// their history, so the conversation limit still applies to them.
func TestAttachedOpenShellLeavesWorkflowsAndTeamsOnTheirOwnPaths(t *testing.T) {
	t.Setenv("CAPTAIN_OPENSHELL_ATTACH", "1")
	short := "You are OpenCode."
	long := short + " " + strings.Repeat("Tool rules. ", 2000)
	for _, tc := range []struct{ name, model, text string }{
		{"workflow", "auto", "/openshell --review inspect parser"},
		{"team", "team", "/team /openshell fix the parser"},
	} {
		t.Run(tc.name+" keeps its path and history", func(t *testing.T) {
			b := openShellTeamBrain(t)
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				t.Error("a workflow or team took the attached single-task path")
				return leg, captaincode.Result{}, errors.New("unexpected")
			}
			var history string
			b.runOpenShellWorkflowFn = func(_ context.Context, _ captaincode.Workspace, _ captaincode.Workflow, h string) (captaincode.Result, error) {
				history = h
				return captaincode.Result{}, errors.New("stop here")
			}
			b.planOpenShellTeamFn = func(_ context.Context, _, _, h string) (captaincode.OpenShellTeamPlan, error) {
				history = h
				return captaincode.OpenShellTeamPlan{}, errors.New("stop here")
			}
			b.chatCompletions(httptest.NewRecorder(), openShellConversationRequest(t, t.TempDir(), tc.model, short, tc.text))
			assert.Contains(t, history, "earlier answer")
		})
		t.Run(tc.name+" still refuses an oversize conversation", func(t *testing.T) {
			b := openShellTeamBrain(t)
			b.runOpenShellWorkflowFn = func(context.Context, captaincode.Workspace, captaincode.Workflow, string) (captaincode.Result, error) {
				t.Error("an oversize conversation reached a sandbox")
				return captaincode.Result{}, errors.New("unexpected")
			}
			b.planOpenShellTeamFn = func(context.Context, string, string, string) (captaincode.OpenShellTeamPlan, error) {
				t.Error("an oversize conversation reached the planner")
				return captaincode.OpenShellTeamPlan{}, errors.New("unexpected")
			}
			rec := httptest.NewRecorder()
			b.chatCompletions(rec, openShellConversationRequest(t, t.TempDir(), tc.model, long, tc.text))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), "of conversation")
		})
	}
}

func openShellConversationRequest(t *testing.T, dir, model, system, task string) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": "hello"},
			{"role": "assistant", "content": "earlier answer"},
			{"role": "user", "content": task},
		},
	})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set(workspaceHeader, dir)
	return r
}

// The run key joins a retry of the same request to the run in progress. An
// attached sandbox gets only the typed message, but the key still covers the
// whole conversation: two conversations typing the same line are two runs,
// and a retry of one of them is still the same run.
func TestAttachedOpenShellKeysRunsByTheWholeConversation(t *testing.T) {
	t.Setenv("CAPTAIN_OPENSHELL_ATTACH", "1")
	b := openShellHTTPBrain(t)
	dir := t.TempDir()
	release := make(chan struct{})
	var calls atomic.Int32
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		calls.Add(1)
		<-release
		return leg, captaincode.Result{AnswerOnly: true, Text: "answer"}, nil
	}
	request := func(earlier string) *http.Request {
		body, err := json.Marshal(map[string]any{"model": "openshell", "messages": []map[string]string{
			{"role": "user", "content": "hello"}, {"role": "assistant", "content": earlier},
			{"role": "user", "content": "/openshell summarise the report"}}})
		require.NoError(t, err)
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
		r.Header.Set(workspaceHeader, dir)
		return r
	}
	var wg sync.WaitGroup
	for _, earlier := range []string{"first conversation", "second conversation"} {
		wg.Add(1)
		go func() { defer wg.Done(); b.chatCompletions(httptest.NewRecorder(), request(earlier)) }()
	}
	require.Eventually(t, func() bool { return calls.Load() == 2 }, 5*time.Second, 10*time.Millisecond,
		"two conversations typing the same line share one run")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	b.chatCompletions(httptest.NewRecorder(), request("first conversation").WithContext(ctx))
	assert.Equal(t, int32(2), calls.Load(), "a retry of the same conversation started another run")
	close(release)
	wg.Wait()
}
