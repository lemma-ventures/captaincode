package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func roadmapCmdRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("EUCLID_HOME", filepath.Join(home, ".euclid"))
	t.Setenv(captaincode.DecisionsDirEnv, filepath.Join(home, "decisions"))
	t.Setenv(captaincode.BriefsDirEnv, filepath.Join(home, "briefs"))
	repo := t.TempDir()
	require.NoError(t, exec.Command("git", "-C", repo, "init", "-q").Run())
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "docs"), 0o755))
	text := "| ID | Item | Status |\n|---|---|---|\n" +
		"| Q1 | First item | done |\n| Q2 | Second item | in progress |\n| Q3 | Third item | needs you |\n| Q4 | Fourth item | proposed |\n"
	require.NoError(t, os.WriteFile(filepath.Join(repo, "docs", "ROADMAP.md"), []byte(text), 0o644))
	return repo
}

func TestRoadmapCommandPrintsTheBoardAndTheBrief(t *testing.T) {
	repo := roadmapCmdRepo(t)
	var out bytes.Buffer
	require.NoError(t, runRoadmap([]string{"--cwd", repo}, &out))
	text := out.String()
	for _, want := range []string{
		"BACKLOG (1)", "ON-GOING (1)", "DONE (0)", "HUMAN REVIEW (1)", "COMPLETED (1)",
		"  Q2     Second item",
		"Roadmap brief: ",
		"Target now\n  Q2  Second item",
		"Needs you (1)\n  Q3  Third item (needs you)",
	} {
		assert.Contains(t, text, want)
	}

	out.Reset()
	require.NoError(t, runRoadmap([]string{"--cwd", repo, "--brief"}, &out))
	assert.NotContains(t, out.String(), "BACKLOG (1)")
	assert.Contains(t, out.String(), "Roadmap brief: ")

	out.Reset()
	require.NoError(t, runRoadmap([]string{"--cwd", repo, "--item", "q3"}, &out))
	assert.Contains(t, out.String(), "Column:  Human review (the status says it waits for a person)")
	assert.Error(t, runRoadmap([]string{"--cwd", repo, "--item", "Z9"}, &out))
}

func TestRoadmapCommandJSONCarriesTheSchema(t *testing.T) {
	repo := roadmapCmdRepo(t)
	var out bytes.Buffer
	require.NoError(t, runRoadmap([]string{"--cwd", repo, "--json", "--save"}, &out))
	var board captaincode.RoadmapBoard
	require.NoError(t, json.Unmarshal(out.Bytes(), &board))
	assert.Equal(t, captaincode.RoadmapSchema, board.Schema)
	require.Len(t, board.Items, 4)
	require.Len(t, board.Columns, 5)
	assert.Equal(t, "Human review", board.Columns[3].Label)
	require.NotNil(t, board.Brief)
	assert.NotEmpty(t, board.Brief.Text)
	assert.Len(t, captaincode.LoadRoadmapBriefNotes(board.Root, 5), 1, "--save keeps the brief")
}

func TestRoadmapCommandNeverReadsAWordAsATask(t *testing.T) {
	repo := roadmapCmdRepo(t)
	var out bytes.Buffer
	err := runRoadmap([]string{"--cwd", repo, "where", "are", "we"}, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unexpected argument "where"`)
	assert.Error(t, runRoadmap([]string{"--cwd", filepath.Join(repo, "missing")}, &out))
	assert.Error(t, runRoadmap([]string{"--cwd", repo, "--runs", "0"}, &out))
	assert.Error(t, runRoadmap([]string{"--no-such-flag"}, &out))
	empty := t.TempDir()
	out.Reset()
	require.NoError(t, runRoadmap([]string{"--cwd", empty}, &out))
	assert.Contains(t, out.String(), "No roadmap table with a Status column was found.")
	assert.NotContains(t, out.String(), "Roadmap brief:", "with no roadmap there is nothing to brief")
	assert.True(t, isRoadmapWord("roadmap"))
	assert.False(t, isRoadmapWord("roadmaps"))
}
