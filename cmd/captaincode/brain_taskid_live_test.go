package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A run's task ID must be visible while the run is live, and the end record
// must carry the same ID. Before, the /v1/workers rows had no task ID at all,
// and /frontier and a one-worker team dispatched with an empty one: a panel
// could not match a running worker to its end in routing.jsonl, and a
// one-worker team even minted a second ID when it ended.

// liveTaskIDs is the task ID of every run /v1/workers lists right now.
func liveTaskIDs(t *testing.T, b *brain) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	b.workers(rec, httptest.NewRequest(http.MethodGet, "/v1/workers", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		Runs    []runRow    `json:"runs"`
		Workers []workerRow `json:"workers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	var ids []string
	for _, r := range out.Runs {
		ids = append(ids, r.TaskID)
	}
	for _, w := range out.Workers {
		if w.Status == "busy" {
			assert.NotEmpty(t, w.TaskID, "a busy leg's row names the task it is on")
		}
	}
	return ids
}

// postModelChat sends one non-streaming chat completion for model.
func postModelChat(t *testing.T, b *brain, model, content string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"model": model, "stream": false,
		"messages": []map[string]string{{"role": "user", "content": content}}})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set(workspaceHeader, t.TempDir())
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, r)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return rec
}

// endTaskID waits for the run's end record and returns its task ID.
func endTaskID(t *testing.T, b *brain) string {
	t.Helper()
	require.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.ledger.Events) > 0
	}, 10*time.Second, 20*time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ledger.Events[len(b.ledger.Events)-1].TaskID
}

func TestAForcedRunShowsItsTaskIDWhileRunningAndEndsUnderIt(t *testing.T) {
	for _, tc := range []struct{ name, model, content string }{
		{"claude", "claude", "/claude fix the parser"},
		{"frontier", "frontier", "/frontier fix the parser"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := outcomeWordBrain(t)
			var live []string
			b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
				live = liveTaskIDs(t, b)
				return leg, captaincode.Result{Text: "worker output", DurationMs: 5}, nil
			}
			b.frontierFn = func(string, func(string), func(string)) (captaincode.Result, error) {
				live = liveTaskIDs(t, b)
				return captaincode.Result{Text: "worker output", DurationMs: 5}, nil
			}
			rec := postModelChat(t, b, tc.model, tc.content)
			id := rec.Header().Get("X-Captain-Task-ID")
			require.NotEmpty(t, id)
			require.Len(t, live, 1, "the run was listed while it ran")
			assert.Equal(t, id, live[0], "the live row carries the task ID the turn opened")
			assert.Equal(t, id, endTaskID(t, b), "the end record uses the same ID")
		})
	}
}

func TestAOneWorkerTeamEndsUnderTheTaskIDItOpened(t *testing.T) {
	b := outcomeWordBrain(t)
	b.planFn = func(string, captaincode.Class, string, []captaincode.Leg, map[captaincode.Leg]captaincode.LegStats, map[string]captaincode.TeamStat, bool) (captaincode.Plan, error) {
		return captaincode.Plan{Workers: []captaincode.Worker{{Leg: captaincode.LegClaude, Brief: "fix the parser"}}}, nil
	}
	var live []string
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		live = liveTaskIDs(t, b)
		return leg, captaincode.Result{Text: "worker output", DurationMs: 5}, nil
	}
	rec := postModelChat(t, b, "team", "fix the parser")
	id := rec.Header().Get("X-Captain-Task-ID")
	require.NotEmpty(t, id)
	require.Len(t, live, 1)
	assert.Equal(t, id, live[0])
	assert.Equal(t, id, endTaskID(t, b), "no second ID is minted when the run ends")
}

func TestARunThatHadATaskIDKeepsIt(t *testing.T) {
	b := outcomeWordBrain(t)
	id := b.openTaskAt("", "fix the parser")
	var live []string
	b.runWorkerFn = func(leg captaincode.Leg, _ string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		live = liveTaskIDs(t, b)
		return leg, captaincode.Result{Text: "worker output", DurationMs: 5}, nil
	}
	_, _, err := b.runWorkerRerouted(captaincode.Workspace{Dir: t.TempDir()}, captaincode.LegGrok, "[user]\nfix the parser", nil, nil, id)
	require.NoError(t, err)
	assert.Equal(t, []string{id}, live, "the caller's ID is shown unchanged")
	assert.Empty(t, liveTaskIDs(t, b), "the row goes when the run ends")
}
