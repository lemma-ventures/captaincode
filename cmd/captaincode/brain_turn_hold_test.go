package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A turn that prepares for minutes before its writer starts sends its
// header after the grace and keepalives until the handler writes; a later
// error is spoken into the stream and closes it (live 2026-12-01: a
// headerless /frontier turn hit the TUI's 300s header timeout).
func TestHoldOpenCommitsASlowTurnsStream(t *testing.T) {
	rec := httptest.NewRecorder()
	tw := trackWriter(rec)
	stop := tw.holdOpen(5 * time.Millisecond)
	defer stop()
	body := func() string {
		tw.mu.Lock()
		defer tw.mu.Unlock()
		return rec.Body.String()
	}
	require.Eventually(t, func() bool { return strings.Contains(body(), ": keepalive") }, time.Second, time.Millisecond)
	writeErr(tw, http.StatusBadRequest, "workflow syntax: boom")
	stop()
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	assert.Contains(t, body(), "[captain] workflow syntax: boom")
	assert.True(t, strings.HasSuffix(body(), "data: [DONE]\n\n"), "nothing else closes a stream only holdOpen opened")
}

// A turn that answers within the grace keeps its own status.
func TestHoldOpenLeavesAQuickRefusalItsStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	tw := trackWriter(rec)
	stop := tw.holdOpen(time.Hour)
	writeErr(tw, http.StatusBadRequest, "no message content")
	stop()
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), `"error":"no message content"`)
}

// A second request for a session whose turn still runs gets an answer that
// says so - not a 409 the TUI retries and shows as "Conflict" - and runs
// nothing.
func TestASecondRequestForARunningTurnIsAnswered(t *testing.T) {
	t.Setenv("CAPTAIN_TRIAGE", "0")
	b := teamBrain()
	dir := t.TempDir()
	ran := false
	b.runWorkerFn = func(leg captaincode.Leg, prompt string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
		ran = true
		return leg, captaincode.Result{Text: "ran"}, nil
	}
	running := b.steerOpen(dir)
	defer b.steerClose(running)
	require.True(t, b.bindTurn("ses_running_turn_0001", running))
	body, _ := json.Marshal(map[string]any{"model": "claude", "stream": true,
		"messages": []map[string]string{{"role": "user", "content": "add the speaker notes"}}})
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set(workspaceHeader, dir)
	r.Header.Set(turnHeader, "ses_running_turn_0001")
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, r)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	text, errText := sseAnswer(rec.Body.String(), rec.Code)
	require.Empty(t, errText)
	assert.Contains(t, text, "still running")
	assert.False(t, ran)
	b.steers.mu.Lock()
	defer b.steers.mu.Unlock()
	assert.Same(t, running, b.steers.turns["ses_running_turn_0001"], "the running turn keeps its binding")
}
