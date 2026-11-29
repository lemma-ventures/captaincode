package captaincode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func roadmapBoardFixture(now time.Time) RoadmapBoard {
	stamp := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	board := RoadmapBoard{Repo: "sample", Counts: map[RoadmapColumn]int{}}
	board.Items = []RoadmapItem{
		{Key: "A1", ID: "A1", Title: "Closed work", Column: RoadmapCompleted, Status: "done",
			Moves: []RoadmapMove{{At: stamp(-90 * time.Hour), To: RoadmapBacklog}, {At: stamp(-2 * time.Hour), From: RoadmapOngoing, To: RoadmapCompleted, Commit: "abc123abc123"}}},
		{Key: "A2", ID: "A2", Title: "Needs a person", Column: RoadmapReview, Status: "needs you"},
		{Key: "A3", ID: "A3", Title: "Waits for A2", Column: RoadmapBacklog, Status: "planned", Refs: RoadmapRefs{Depends: []string{"A2"}}},
		{Key: "A4", ID: "A4", Title: "Blocked work", Column: RoadmapBacklog, Status: "blocked", Blocked: "the vendor"},
		{Key: "A5", ID: "A5", Title: "An idea", Column: RoadmapBacklog, Status: "proposed", Proposed: true},
	}
	for _, it := range board.Items {
		board.Counts[it.Column]++
	}
	board.runs = []RoadmapRun{
		{At: stamp(-3 * time.Hour), Leg: "codex", Outcome: "ok", Minutes: 30, CostUSD: 1.5, Task: "finish A1", Summary: "A1 is done.", Items: []string{"A1"}, Areas: []string{"pkg/core"}},
		{At: stamp(-1 * time.Hour), Leg: "claude", Outcome: "partial", Minutes: 45, Task: "polish", Summary: "Polished the page.", Areas: []string{"web"}},
	}
	board.Docs = []RoadmapDocInfo{{Path: "docs/ROADMAP.md", Items: 5}}
	return board
}

func TestRoadmapBriefSaysWhatMovedAndWhatWaits(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	brief := BuildRoadmapBrief(roadmapBoardFixture(now), 10, now)

	assert.Equal(t, 2, brief.Runs)
	require.Len(t, brief.Moved, 1)
	assert.Equal(t, "A1", brief.Moved[0].ID)
	assert.True(t, brief.Moved[0].Committed)
	assert.Empty(t, brief.Target, "no item is on-going")
	require.Len(t, brief.NeedsYou, 1)
	assert.Empty(t, brief.Next, "A3 waits for A2, A4 is blocked and A5 is only proposed")
	require.Len(t, brief.Proposed, 1)
	assert.Equal(t, "Last 2 runs: A1 to completed; 1 item waits for you.", brief.Headline)

	codes := map[string]bool{}
	for _, f := range brief.Flags {
		codes[f.Code] = true
	}
	assert.True(t, codes["waits_for_you"], "nothing is left to build without the user")
	assert.False(t, codes["no_movement"], "fewer than five runs is too few to call a drift")

	for _, want := range []string{
		"Roadmap brief: sample, ",
		"Backlog 3 | On-going 0 | Done 0 | Human review 1 | Completed 1",
		"  No item is on-going.",
		"Last 2 runs (",
		"  1 ok, 1 partial. Worker time: 1 h 15 min. Reported cost: $1.50.",
		"  Moved: A1 Closed work, On-going to Completed (",
		"  Named: A1 in 1 run.",
		"  1 run names no roadmap item.",
		"  ! Every open item waits for you, is blocked or is only proposed.",
		"Needs you (1)",
		"  A2  Needs a person (needs you)",
		"  No backlog item is ready to start.",
		"  1 item is proposed or deferred and waits for your go: A5.",
	} {
		assert.Contains(t, brief.Text, want)
	}
	for _, line := range strings.Split(brief.Text, "\n") {
		assert.LessOrEqual(t, len([]rune(line)), 200, "a brief line fits a terminal: %q", line)
	}
}

func TestRoadmapBriefWithNoRuns(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	board := roadmapBoardFixture(now)
	board.runs = nil
	brief := BuildRoadmapBrief(board, 10, now)
	assert.Equal(t, 0, brief.Runs)
	assert.Contains(t, brief.Text, "No finished run is recorded for this repository.")
	require.Len(t, brief.Moved, 1, "with no run the brief looks at the last 7 days")
	assert.Equal(t, "No finished run is recorded; 1 item waits for you.", brief.Headline)
}

func TestRoadmapBriefNarrative(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	brief := BuildRoadmapBrief(roadmapBoardFixture(now), 10, now)
	prompt := brief.NarrativePrompt()
	assert.Contains(t, prompt, "Do not invent progress.")
	assert.Contains(t, prompt, "asked: finish A1; answer opens: A1 is done.")

	told := brief.WithNarrative("The work on A1 is closed.\n\n\x1b[31mOne item\x1b[0m waits for you. " + strings.Repeat("More words. ", 200))
	assert.LessOrEqual(t, len([]rune(told.Narrative)), roadmapNarrativeMax)
	assert.NotContains(t, told.Narrative, "\x1b", "a model's text is shown, so control characters are removed")
	assert.NotContains(t, told.Narrative, "\n")
	assert.Contains(t, told.Text, "In short (a model's reading of the facts below)\n  The work on A1 is closed.")
	for _, line := range strings.Split(told.Text, "\n") {
		assert.LessOrEqual(t, len([]rune(line)), 200, "the model's sentences are wrapped: %q", line)
	}
}

func TestRoadmapBriefsAreSavedPrivately(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "briefs")
	t.Setenv(BriefsDirEnv, dir)
	root := t.TempDir()
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	brief := BuildRoadmapBrief(roadmapBoardFixture(now), 10, now)
	require.NoError(t, SaveRoadmapBrief(root, brief, "runs"))
	later := BuildRoadmapBrief(roadmapBoardFixture(now.Add(time.Hour)), 10, now.Add(time.Hour))
	require.NoError(t, SaveRoadmapBrief(root, later, "loop"))

	notes := LoadRoadmapBriefNotes(root, 5)
	require.Len(t, notes, 2)
	assert.Equal(t, "loop", notes[0].Trigger, "newest first")
	assert.Equal(t, brief.Headline, notes[1].Headline)
	assert.Equal(t, []string{"waits_for_you"}, notes[1].Flags)
	assert.Equal(t, 1, notes[1].Counts[RoadmapReview])
	assert.Empty(t, LoadRoadmapBriefNotes(t.TempDir(), 5), "each repository has its own file")

	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.NotContains(t, files[0].Name(), filepath.Base(root), "the file name does not show the folder")
	info, err := os.Stat(filepath.Join(dir, files[0].Name()))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dirInfo, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

	for i := 0; i < roadmapBriefKeep; i++ {
		at := now.Add(time.Duration(i+2) * time.Hour)
		require.NoError(t, SaveRoadmapBrief(root, BuildRoadmapBrief(roadmapBoardFixture(at), 10, at), fmt.Sprintf("n%d", i)))
	}
	all := LoadRoadmapBriefNotes(root, 0)
	assert.LessOrEqual(t, len(all), roadmapBriefKeep, "the file is trimmed, not left to grow")
	assert.Equal(t, fmt.Sprintf("n%d", roadmapBriefKeep-1), all[0].Trigger)
	info, err = os.Stat(filepath.Join(dir, files[0].Name()))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the rewritten file stays private")
}

func TestRoadmapBriefGroupsStandingItemsAndOldRuns(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	board := roadmapBoardFixture(now)
	old := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	for _, key := range []string{"S1", "S2", "S3", "S4", "S5"} {
		board.Items = append(board.Items, RoadmapItem{Key: key, ID: key, Title: "Standing " + key, Column: RoadmapOngoing, Status: "in progress", Since: old})
	}
	for i := range board.runs {
		board.runs[i].At = now.Add(-9 * 24 * time.Hour).Format(time.RFC3339)
	}
	brief := BuildRoadmapBrief(board, 10, now)
	var stale, oldRuns []string
	for _, f := range brief.Flags {
		switch f.Code {
		case "stale":
			stale = append(stale, f.Text)
		case "old_runs":
			oldRuns = append(oldRuns, f.Text)
		}
	}
	require.Len(t, stale, 1, "five items that stand still are one line, not five")
	assert.Equal(t, "5 on-going items have not moved for 14 days or more and none of the last runs name them: S1 Standing S1; S2 Standing S2; S3 Standing S3 and 2 more.", stale[0])
	require.Len(t, oldRuns, 1)
	assert.Contains(t, oldRuns[0], "The newest run recorded for this checkout ended on 11 Nov.")
}
