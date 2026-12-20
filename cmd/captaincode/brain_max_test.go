package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaxAstraChatAndWorkerLog(t *testing.T) {
	home := runsHome(t)
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n[ \"$*\" = \"debug models\" ] && /bin/cat \"$CODEX_HOME/models_cache.json\"\n"), 0700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CAPTAIN_CODEX_CLI_EFFORT", "low")
	const catalog = `{"models":[{"slug":"gpt-6.3-astra","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"ultra"}]}]}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(catalog), 0600))
	b := teamBrain()
	calls := 0
	b.runWorkerFn = func(leg captaincode.Leg, prompt string, onDelta, onStatus func(string)) (captaincode.Leg, captaincode.Result, error) {
		calls++
		assert.Equal(t, captaincode.LegCodexCLI, leg)
		assert.NotContains(t, prompt, "/highest")
		return leg, captaincode.Result{Text: "answered", Model: "server-reported-model"}, nil
	}
	for _, word := range []string{"/max", "/highest", "/codex-cli /max"} {
		w := httptest.NewRecorder()
		b.chatCompletions(w, btwReq(dir, "auto", word))
		require.Equal(t, 200, w.Code)
		assert.Contains(t, w.Body.String(), "gpt-6.3-astra · effort ultra")
	}
	require.Zero(t, calls)
	w := httptest.NewRecorder()
	b.chatCompletions(w, btwReq(dir, "auto", "/highest give a short answer"))
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "answered")
	require.Equal(t, 1, calls)
	logs := matchFiles(t, runsDir(home), ".log")
	require.Len(t, logs, 1)
	raw, err := os.ReadFile(logs[0])
	require.NoError(t, err)
	for _, s := range []string{"model: gpt-6.3-astra\n", "requested_effort: ultra\n", "reported_model: server-reported-model\n"} {
		assert.Contains(t, string(raw), s)
	}
}

func TestMaxAstraRepeatAndLiteralText(t *testing.T) {
	for _, raw := range []string{"/max draft", "/highest draft", "/max /codex-cli draft", "/codex-cli /highest draft"} {
		assert.Equal(t, "codex-cli", modelForTask(raw, "auto"))
		assert.Equal(t, "draft", stripCaptainDirectives(raw))
	}
	assert.Equal(t, "/repeat 3 /max draft", strings.TrimSpace(captaincode.HoistLeading("/max /repeat 3 draft")))
	for _, raw := range []string{"explain /max", "/maximum", "/max-foo", "/repeat 3 /max draft"} {
		_, _, ok := captaincode.MaxCLITask(raw)
		assert.False(t, ok)
	}
}

func TestMaxNamedChatStaysOnRequestedCLI(t *testing.T) {
	runsHome(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GROK_HOME", dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "grok"), []byte("#!/bin/sh\n[ \"$1\" = models ] && echo ' * grok-4.7 (default)'\n"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":{"grok-4.7":{"info":{"reasoning_efforts":[{"value":"xhigh"}]}}}}`), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kiro-cli"), []byte("#!/bin/sh\nexit 1\n"), 0700))
	b := teamBrain()
	var called []captaincode.Leg
	b.runWorkerFn = func(leg captaincode.Leg, prompt string, _, _ func(string)) (captaincode.Leg, captaincode.Result, error) {
		called = append(called, leg)
		assert.NotContains(t, prompt, "/max")
		assert.NotContains(t, prompt, "/grok-cli")
		return leg, captaincode.Result{Text: "worker answered"}, nil
	}
	for _, tc := range []struct {
		cmd, response string
		status        int
	}{
		{"/max /grok-cli", "grok-cli · grok-4.7 · effort xhigh", 200},
		{"/highest /kiro-cli draft", "kiro-cli", 422},
		{"/max /grok-cli draft", "worker answered", 200},
	} {
		w := httptest.NewRecorder()
		b.chatCompletions(w, btwReq(dir, "auto", tc.cmd))
		require.Equal(t, tc.status, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), tc.response)
	}
	require.Equal(t, []captaincode.Leg{captaincode.LegGrokCLI}, called)
}
