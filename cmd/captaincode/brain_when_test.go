package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func whenTestRequest(t *testing.T) (oaiChatReq, captaincode.Program, string) {
	t.Helper()
	raw := "/when /checks 1 github branch example/repo feature/x /then /codex perform the saved action"
	p, ok, err := captaincode.ParseProgram(raw)
	require.True(t, ok)
	require.NoError(t, err)
	req := oaiChatReq{Messages: []oaiMessage{{Role: "user", Content: jsonString(raw)}}, ws: captaincode.Workspace{Dir: t.TempDir()}}
	return req, p, raw
}

func TestWhenActionRunsOnlyAfterMatch(t *testing.T) {
	for _, outcome := range []string{"matched", "absent", "error", "cancelled", "stopped-at-match", "spent-budget"} {
		t.Run(outcome, func(t *testing.T) {
			req, p, _ := whenTestRequest(t)
			b := teamBrain()
			b.roundSummaryFn = func(string) string { return "completed" }
			var calls atomic.Int32
			b.runWorkerFn = func(leg captaincode.Leg, prompt string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
				calls.Add(1)
				assert.Contains(t, prompt, "perform the saved action")
				return leg, captaincode.Result{Text: "completed", DurationMs: 1}, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			th := &repeatThread{id: newRepeatID(), dir: req.ws.Dir, program: &p, started: time.Now()}
			pr := &progRun{b: b, th: th, base: req, budget: 5}
			if outcome == "spent-budget" {
				pr.used = 5
			}
			if outcome == "cancelled" {
				cancel()
			}
			res := pr.when(ctx, p, nil, "", func(context.Context, captaincode.WhenSpec) (bool, error) {
				if outcome == "error" {
					return true, errors.New("unavailable")
				}
				if outcome == "stopped-at-match" {
					b.rmu.Lock()
					th.stopped = true
					b.rmu.Unlock()
				}
				return outcome != "absent", nil
			})
			if outcome == "matched" {
				assert.True(t, res.ok, res.reason)
				assert.Equal(t, int32(1), calls.Load())
				assert.Equal(t, 1, pr.used)
			} else {
				assert.True(t, res.halt, res.reason)
				assert.Zero(t, calls.Load())
			}
		})
	}
}

func TestWhenRefusesUntrustedTurnsAndDisabledRunner(t *testing.T) {
	for _, mode := range []string{"internal", "outcome", "sent", "readonly", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			req, p, raw := whenTestRequest(t)
			switch mode {
			case "internal":
				req.internal = true
			case "outcome":
				req.outcome = &turnOutcome{}
			case "sent":
				req.ws.SentBy = "worker"
			case "readonly":
				req.ws.ReadOnly = true
			case "disabled":
				t.Setenv("CAPTAIN_WORKFLOW", "0")
			}
			b := teamBrain()
			rec := httptest.NewRecorder()
			b.handleWhen(context.Background(), rec, req, raw, p, nil, func(string) error { t.Fatal("untrusted turn claimed a request"); return nil })
			assert.GreaterOrEqual(t, rec.Code, 400)
			assert.Empty(t, b.repeats)
		})
	}
}

func TestWhenRetryJoinsEvenAfterFinish(t *testing.T) {
	for _, finished := range []bool{false, true} {
		req, p, raw := whenTestRequest(t)
		b := teamBrain()
		th := &repeatThread{id: newRepeatID(), dir: req.ws.Dir, program: &p, task: raw, finished: finished, started: time.Now(), whenKey: promptKey(req.ws.Dir, req.Messages, 0)}
		b.repeatState()[th.id] = th
		rec := httptest.NewRecorder()
		ctx := context.WithValue(context.Background(), queuedKey{}, true)
		b.handleWhen(ctx, rec, req, raw, p, nil, func(string) error { t.Fatal("duplicate request claimed twice"); return nil })
		assert.Equal(t, 200, rec.Code)
		assert.Contains(t, rec.Body.String(), "already accepted")
		assert.Len(t, b.repeats, 1)
	}
}

func TestWhenRefusesBusyWorkspaceAndFailedClaim(t *testing.T) {
	for _, mode := range []string{"busy", "full", "claim-failed"} {
		t.Run(mode, func(t *testing.T) {
			req, p, raw := whenTestRequest(t)
			b := teamBrain()
			if mode == "busy" {
				b.repeatState()["existing"] = &repeatThread{dir: req.ws.Dir, program: &p, whenRunning: true}
			}
			if mode == "full" {
				for i := 0; i < captaincode.WhenMaxActive; i++ {
					b.repeatState()[newRepeatID()] = &repeatThread{dir: "/elsewhere", program: &p, whenRunning: true}
				}
			}
			rec := httptest.NewRecorder()
			b.handleWhen(context.Background(), rec, req, raw, p, nil, func(string) error { return errors.New("claim refused") })
			assert.Equal(t, 409, rec.Code)
		})
	}
}

func TestWhenFinishCancelsWaitButPreservesRunningAction(t *testing.T) {
	for _, waiting := range []bool{true, false} {
		b := teamBrain()
		ctx, cancel := context.WithCancel(context.Background())
		th := &repeatThread{id: newRepeatID(), dir: t.TempDir(), whenWaiting: waiting, cancel: cancel}
		b.repeatState()[th.id] = th
		b.repeatStop(th.dir, th.id)
		assert.True(t, th.stopped)
		assert.Equal(t, waiting, ctx.Err() != nil)
		cancel()
	}
}

func TestWhenActionSharesProgramBudget(t *testing.T) {
	fastProgram(t)
	req, p, _ := whenTestRequest(t)
	action, ok, err := captaincode.ParseProgram("/repeat 5 (/codex do the next step)")
	require.True(t, ok)
	require.NoError(t, err)
	p.Steps[0] = action
	b := teamBrain()
	b.roundSummaryFn = func(string) string { return "completed" }
	var calls atomic.Int32
	b.runWorkerFn = func(leg captaincode.Leg, prompt string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
		calls.Add(1)
		return leg, captaincode.Result{Text: "completed", DurationMs: 1}, nil
	}
	pr := &progRun{b: b, th: &repeatThread{id: newRepeatID(), dir: req.ws.Dir, program: &p}, base: req, budget: 2}
	res := pr.when(context.Background(), p, nil, "", func(context.Context, captaincode.WhenSpec) (bool, error) { return true, nil })
	assert.True(t, res.halt, res.reason)
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, 2, pr.used)
}

func TestWhenChatLaunchesSavedRepeatAndRetryDoesNotRerun(t *testing.T) {
	fastProgram(t)
	dir := t.TempDir()
	gh := "#!/bin/sh\nprintf 'HTTP/2.0 200 OK\\r\\n\\r\\n%s' '{\"ref\":\"refs/heads/x\",\"object\":{\"type\":\"commit\",\"sha\":\"" + strings.Repeat("a", 40) + "\"}}'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	b := teamBrain()
	b.roundSummaryFn = func(string) string { return "completed" }
	var calls atomic.Int32
	b.runWorkerFn = func(leg captaincode.Leg, prompt string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
		calls.Add(1)
		return leg, captaincode.Result{Text: "completed", DurationMs: 1}, nil
	}
	raw := "/when /checks 1 github branch example/repo x /then /repeat 2 /codex complete the integration fixture"
	body, th := typeProgram(t, b, raw)
	require.NotNil(t, th)
	assert.Contains(t, body, "waiting thread")
	assert.Equal(t, "done", th.stopReason)
	assert.Equal(t, int32(2), calls.Load())
	body, retry := typeProgram(t, b, raw)
	assert.Same(t, th, retry)
	assert.Contains(t, body, "already accepted")
	assert.Equal(t, int32(2), calls.Load())
}
