package captaincode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLatestAstraSelectsVersionAndItsOwnHighestLevel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("CAPTAIN_CODEX_CLI_MODEL", "")
	path := filepath.Join(dir, "models_cache.json")
	fakeBin(t, "codex", "#!/bin/sh\n[ \"$*\" = \"debug models\" ] && /bin/cat \"$CODEX_HOME/models_cache.json\"\n")
	_, err := LatestAstra(t.Context())
	require.Error(t, err)
	data := `{"models":[
		{"slug":"gpt-6.9-astra","visibility":"list","supported_reasoning_levels":[{"effort":"ultra"}]},
		{"slug":"gpt-6.10-astra","visibility":"list","supported_reasoning_levels":[{"effort":"xhigh"},{"effort":"max"}]},
		{"slug":"gpt-6.11-astra","visibility":"hide"},
		{"slug":"gpt-6.12-sol","visibility":"list"},
		{"slug":"gpt-6-astra","visibility":"list"}]}`
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	target, err := LatestAstra(t.Context())
	require.NoError(t, err)
	assert.Equal(t, CodexTarget{"gpt-6.10-astra", "max"}, target)
	assert.Equal(t, target.Model, codexCLIModel(EffortHigh))
	t.Setenv("CAPTAIN_CODEX_CLI_MODEL", "pinned")
	assert.Equal(t, "pinned", codexCLIModel(EffortHigh))
	thread, turn := codexAppServerSettings("", "task", target)
	assert.Equal(t, target.Model, thread["model"])
	assert.Equal(t, target.Effort, turn["effort"])
	assert.Equal(t, map[string]any{"model_reasoning_effort": "max"}, thread["config"])
	args := codexExecArgs("", "task", target)
	assert.Contains(t, args, target.Model)
	assert.Contains(t, args, "model_reasoning_effort=max")
	require.NoError(t, os.WriteFile(path, []byte(`{"models":[{"slug":"gpt-6.12-astra","visibility":"list"}]}`), 0600))
	_, err = LatestAstra(t.Context())
	require.ErrorContains(t, err, "no reasoning levels")
}
