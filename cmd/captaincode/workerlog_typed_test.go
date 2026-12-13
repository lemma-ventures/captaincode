package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// Owner request 2026-12-05: Galaxy's Reuse gave back "define the next
// items..." for a prompt typed as "/repeat 5 /frontier /claude-cli define
// the next items...": the log header held only the task the worker got,
// commands stripped. The header now also keeps the prompt as typed.

// logHeader opens a worker log for ws and task and returns its header.
func logHeader(t *testing.T, ws captaincode.Workspace, task string) string {
	t.Helper()
	l := openWorkerLog(ws, "claude", task)
	require.NotNil(t, l)
	l.f.Close()
	raw, err := os.ReadFile(l.path)
	require.NoError(t, err)
	head, _, _ := strings.Cut(string(raw), "\n---\n")
	return head
}

func TestWorkerLogKeepsThePromptAsTyped(t *testing.T) {
	runsHome(t)
	dir := t.TempDir()
	typed := "/repeat 5 /frontier /claude-cli define what should be the next items"
	head := logHeader(t, captaincode.Workspace{Dir: dir, Typed: typed},
		"[user]\ndefine what should be the next items\n\n[captain] This is one round of a repeating task.")
	assert.Contains(t, head, "\ntask: define what should be the next items\n", "the task line is unchanged")
	assert.Contains(t, head, "\ntyped: "+typed+"\n", "the typed line keeps every command")
}

func TestWorkerLogHasNoTypedLineForAPlainPrompt(t *testing.T) {
	runsHome(t)
	head := logHeader(t, captaincode.Workspace{Dir: t.TempDir(), Typed: "fix the  failing\ntest"}, "[user]\nfix the failing test")
	assert.Contains(t, head, "\ntask: fix the failing test\n")
	assert.NotContains(t, head, "typed:", "a prompt typed as the worker got it needs no second line")

	head = logHeader(t, captaincode.Workspace{Dir: t.TempDir()}, "[user]\nan internal turn")
	assert.NotContains(t, head, "typed:", "no typed prompt known, no line")
}

func TestWorkerLogTypedLineIsMasked(t *testing.T) {
	runsHome(t)
	key := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz"
	head := logHeader(t, captaincode.Workspace{Dir: t.TempDir(), Typed: "/codex-cli rotate " + key},
		"[user]\nrotate the key")
	assert.Contains(t, head, "\ntyped: /codex-cli rotate ")
	assert.NotContains(t, head, key)
	assert.Contains(t, head, "[secret]")
}

func TestTypedTurnCutsContextAndSentFooter(t *testing.T) {
	assert.Equal(t, "/frontier do it", typedTurn("/frontier do it\n\n[galaxy] context block"))
	assert.Equal(t, "/frontier do it", typedTurn("/frontier do it\n\n- sent by galaxy"))
	assert.Equal(t, "/repeat 3 /codex x", repeatTyped(3, "/codex x"))
	assert.Equal(t, "/repeat /codex x", repeatTyped(0, "/codex x"))
}

// readLogs returns every worker log under home's runs directory.
func readLogs(t *testing.T, home string) []string {
	t.Helper()
	var out []string
	for _, p := range matchFiles(t, runsDir(home), ".log") {
		raw, err := os.ReadFile(p)
		require.NoError(t, err)
		out = append(out, string(raw))
	}
	return out
}

func postTurn(b *brain, model, content string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"model": model, "stream": false,
		"messages": []map[string]string{{"role": "user", "content": content}}})
	rec := httptest.NewRecorder()
	b.chatCompletions(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body)))
	return rec
}

func TestASoloTurnLogsTheLegCommandItWasTypedWith(t *testing.T) {
	home := runsHome(t)
	b := teamBrain()
	b.runWorkerFn = func(leg captaincode.Leg, brief string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
		return leg, captaincode.Result{Text: "an answer with enough words to be a real deliverable", DurationMs: 100}, nil
	}
	rec := postTurn(b, "auto", "/grok list the next items")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	logs := readLogs(t, home)
	require.NotEmpty(t, logs)
	assert.Contains(t, logs[0], "\ntyped: /grok list the next items\n")
	assert.NotContains(t, logs[0], "\ntask: /grok", "the task line is the stripped task")
}

func TestARepeatRoundLogsTheRepeatLine(t *testing.T) {
	home := runsHome(t)
	b := teamBrain()
	endDetached(t, b)
	b.roundSummaryFn = func(text string) string { return text }
	b.runWorkerFn = func(leg captaincode.Leg, brief string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
		return leg, captaincode.Result{Text: "a round answer with enough words to be a deliverable", DurationMs: 100}, nil
	}
	typed := "/repeat 1 /grok define the next items"
	rec := postTurn(b, "auto", typed)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Eventually(t, func() bool {
		for _, l := range readLogs(t, home) {
			if strings.Contains(l, "\ntyped: "+typed+"\n") {
				return true
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond, "the round's worker log names the /repeat line")
	for _, l := range readLogs(t, home) {
		assert.NotContains(t, l, "\ntask: /repeat", "no task line carries the control word")
	}
}
