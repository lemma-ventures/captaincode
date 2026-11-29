package captaincode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// roadmapTestRepo makes a git repository whose commits carry fixed dates.
func roadmapTestRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, exec.Command("git", "-C", dir, "init", "-q", "-b", "main").Run())
	return dir
}

func roadmapWrite(t *testing.T, repo, rel, text string) {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(text), 0o644))
}

func roadmapCommit(t *testing.T, repo, when, subject string, paths ...string) {
	t.Helper()
	add := exec.Command("git", append([]string{"-C", repo, "add", "--"}, paths...)...)
	out, err := add.CombinedOutput()
	require.NoError(t, err, string(out))
	commit := exec.Command("git", "-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", subject)
	commit.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+when, "GIT_COMMITTER_DATE="+when)
	out, err = commit.CombinedOutput()
	require.NoError(t, err, string(out))
}

func roadmapTable(rows ...string) string {
	return "# Plan\n\n| ID | Item | Status |\n|---|---|---|\n" + strings.Join(rows, "\n") + "\n"
}

func roadmapItemByKey(t *testing.T, board RoadmapBoard, key string) RoadmapItem {
	t.Helper()
	for _, it := range board.Items {
		if it.Key == key {
			return it
		}
	}
	require.FailNow(t, "no item "+key)
	return RoadmapItem{}
}

// roadmapEnv isolates the register, the briefs and the journal.
func roadmapEnv(t *testing.T) string {
	t.Helper()
	home := euclidHome(t)
	t.Setenv(DecisionsDirEnv, filepath.Join(home, "decisions"))
	t.Setenv(BriefsDirEnv, filepath.Join(home, "briefs"))
	return home
}

func TestBuildRoadmapReadsHistoryFromGit(t *testing.T) {
	roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "pkg/a.go", "package a\n")
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable(
		"| Q1 | First item | proposed |",
		"| Q2 | Second item | planned |",
	))
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: add the plan", "docs/ROADMAP.md", "pkg/a.go")
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable(
		"| Q1 | First item | in progress: `pkg/a.go` and `pkg/missing.go` |",
		"| Q2 | Second item | planned |",
	))
	roadmapCommit(t, repo, "2026-11-05T10:00:00+00:00", "docs: start Q1", "docs/ROADMAP.md")
	roadmapWrite(t, repo, "pkg/b.go", "package a\n")
	roadmapCommit(t, repo, "2026-11-06T10:00:00+00:00", "feat: Q1 adds the second file", "pkg/b.go")
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable(
		"| Q1 | First item | done (9 November): `pkg/a.go` and `pkg/missing.go` |",
		"| Q2 | Second item | planned |",
		"| Q3 | Third item | needs you |",
	))
	roadmapCommit(t, repo, "2026-11-09T10:00:00+00:00", "docs: close Q1", "docs/ROADMAP.md")
	// A change that is not committed is the last move.
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable(
		"| Q1 | First item | done (9 November): `pkg/a.go` and `pkg/missing.go` |",
		"| Q2 | Second item | in progress |",
		"| Q3 | Third item | needs you |",
	))

	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now})
	require.NoError(t, err)
	assert.Equal(t, RoadmapSchema, board.Schema)
	assert.Equal(t, filepath.Base(repo), board.Repo)
	assert.Equal(t, "main", board.Branch)
	require.Len(t, board.Docs, 1)
	assert.Equal(t, "docs/ROADMAP.md", board.Docs[0].Path)
	assert.Equal(t, 3, board.Docs[0].Revisions)
	assert.True(t, board.Docs[0].Uncommitted)
	assert.Equal(t, map[RoadmapColumn]int{RoadmapCompleted: 1, RoadmapOngoing: 1, RoadmapReview: 1}, board.Counts)

	q1 := roadmapItemByKey(t, board, "Q1")
	require.Len(t, q1.Moves, 3)
	assert.Equal(t, RoadmapColumn(""), q1.Moves[0].From, "the first move is the day the item was added")
	assert.Equal(t, RoadmapBacklog, q1.Moves[0].To)
	assert.Equal(t, RoadmapOngoing, q1.Moves[1].To)
	assert.Equal(t, "docs: start Q1", q1.Moves[1].Subject)
	assert.Equal(t, RoadmapCompleted, q1.Moves[2].To)
	assert.Len(t, q1.Moves[2].Commit, 12)
	since, err := time.Parse(time.RFC3339, q1.Since)
	require.NoError(t, err)
	assert.True(t, since.Equal(time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)))
	assert.Equal(t, []string{"pkg/a.go", "pkg/b.go"}, q1.Refs.Files, "a file that is not tracked is dropped; a commit that names Q1 adds its files")
	require.Len(t, q1.Refs.Commits, 3, "each commit whose subject names Q1 is evidence")

	q2 := roadmapItemByKey(t, board, "Q2")
	require.Len(t, q2.Moves, 2)
	assert.Equal(t, "", q2.Moves[1].Commit, "a move with no commit is not committed")
	assert.Equal(t, RoadmapOngoing, q2.Moves[1].To)

	require.NotEmpty(t, board.Days)
	assert.Equal(t, "2026-11-01", board.Days[0].Day)
	assert.Equal(t, 2, board.Days[0].Added)

	body, err := json.Marshal(board)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"schema":"`+RoadmapSchema+`"`)
}

func TestBuildRoadmapOpenDecisionMovesItemToReview(t *testing.T) {
	roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "ROADMAP.md", roadmapTable(
		"| BB5 | Selective refusal | in progress |",
		"| Q9 | Closed item | done |",
		"| Q7 | Other item | planned |",
	))
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plan", "ROADMAP.md")
	for _, d := range []OwnerDecision{
		{Ref: "BB5", Repo: repo, Title: "Enforcement hosts", Question: "Which hosts enforce?", Options: []DecisionOption{{ID: "a", Label: "This host"}, {ID: "b", Label: "Both"}}},
		{Repo: repo, Title: "Close Q9 again?", Question: "Q9 is done. Reopen it?", Options: []DecisionOption{{ID: "a", Label: "Yes"}, {ID: "b", Label: "No"}}},
		{Repo: repo, Title: "Which item is next?", Question: "BB5, Q9 and Q7 are listed. Which one should the next round take?", Options: []DecisionOption{{ID: "a", Label: "Q7"}, {ID: "b", Label: "None"}}},
		{Repo: repo, Title: "Cloud spend", Question: "Approve the spend?", Options: []DecisionOption{{ID: "a", Label: "Yes"}, {ID: "b", Label: "No"}}},
		{Repo: filepath.Join(repo, "elsewhere"), Ref: "Q7", Title: "Another repository", Question: "Unrelated?", Options: []DecisionOption{{ID: "a", Label: "Yes"}, {ID: "b", Label: "No"}}},
	} {
		_, err := PostDecision(d)
		require.NoError(t, err)
	}
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)})
	require.NoError(t, err)

	bb5 := roadmapItemByKey(t, board, "BB5")
	assert.Equal(t, RoadmapReview, bb5.Column)
	assert.Contains(t, bb5.Why, "open decision")
	require.Len(t, bb5.Decisions, 1)
	assert.Equal(t, RoadmapCompleted, roadmapItemByKey(t, board, "Q9").Column, "a completed item stays completed")
	assert.Equal(t, RoadmapBacklog, roadmapItemByKey(t, board, "Q7").Column, "another repository's question does not count, and a question that lists three items is about none of them")

	require.NotNil(t, board.Brief)
	var titles []string
	for _, l := range board.Brief.NeedsYou {
		titles = append(titles, l.Title)
	}
	assert.Contains(t, titles, "Selective refusal")
	assert.Contains(t, titles, "Cloud spend", "an open question that names no item still waits for the user")
	assert.Contains(t, titles, "Which item is next?")
	assert.NotContains(t, titles, "Another repository")
}

func TestBuildRoadmapReadsRunsFromTheJournal(t *testing.T) {
	home := roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable(
		"| F6 | Hub transport | in progress |",
		"| G2 | Quiet item | in progress |",
		"| Q1 | Old item | done |",
		"| P1 | An idea | proposed |",
		"| P2 | Another idea | proposed |",
		"| P3 | Third idea | proposed |",
		"| P4 | Fourth idea | proposed |",
	))
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plan", "docs/ROADMAP.md")
	_, err := Scaffold(filepath.Join(home, ".euclid"), "main")
	require.NoError(t, err)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	other := filepath.Join(filepath.Dir(repo), "sibling")
	write := func(e JournalEntry) {
		e.Repo = repo
		if e.Kind == "" {
			e.Kind = "worker"
		}
		_, err := JournalRun(repo, e)
		require.NoError(t, err)
	}
	write(JournalEntry{At: now.Add(-50 * time.Hour), Task: "old run", Outcome: "ok", Summary: "Before the window."})
	for i := 0; i < 5; i++ {
		write(JournalEntry{At: now.Add(time.Duration(-10+i) * time.Hour), Task: "harden the page", Leg: "cursor", Outcome: "ok", DurationMs: 600000,
			Summary: "## Result\n\nClosed one more input check.", Files: []string{filepath.Join(other, "page", "a.py"), filepath.Join(repo, ".agents", "skills", "x.md")}})
	}
	write(JournalEntry{At: now.Add(-4 * time.Hour), Task: "continue F6", Leg: "codex", Outcome: "failed", DurationMs: 120000, Summary: "F6 step 9 failed its gate.", Files: []string{filepath.Join(repo, "pkg", "link", "a.go")}})
	write(JournalEntry{At: now.Add(-4*time.Hour + time.Minute), Kind: "review", Task: "continue F6", Verdict: "poor"})
	write(JournalEntry{At: now.Add(-3 * time.Hour), Task: "where are we?", Leg: "claude", Outcome: "ok", DurationMs: 60000, Summary: "F6 is on-going. Q1 is done. P1, P2 and P3 are proposed."})
	// The main brain also holds another repository's runs.
	_, err = JournalRun(repo, JournalEntry{At: now.Add(-2 * time.Hour), Kind: "worker", Repo: other, Task: "F6 elsewhere", Outcome: "ok"})
	require.NoError(t, err)

	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 7})
	require.NoError(t, err)
	brief := board.Brief
	require.NotNil(t, brief)
	assert.Equal(t, 7, brief.Runs)
	assert.Equal(t, 6, brief.Tally.OK)
	assert.Equal(t, 1, brief.Tally.Failed)
	assert.Equal(t, 1, brief.Surveys, "a run that names five items reports on the roadmap")
	assert.Equal(t, 5, brief.Unlinked)
	require.Len(t, brief.Worked, 1)
	assert.Equal(t, "F6", brief.Worked[0].ID)
	require.NotEmpty(t, brief.Areas)
	assert.Equal(t, "another repository: sibling", brief.Areas[0].Area, "tool folders are not an area")
	assert.Equal(t, 5, brief.Areas[0].Runs)
	assert.Equal(t, "where are we?", brief.RunList[0].Task, "newest first")
	assert.Equal(t, "poor", brief.RunList[1].Verdict, "the review that follows a run grades it")
	assert.Equal(t, "Result Closed one more input check.", brief.RunList[2].Summary)

	codes := map[string]string{}
	for _, f := range brief.Flags {
		codes[f.Code] = f.Text
	}
	assert.Contains(t, codes, "no_movement")
	assert.Contains(t, codes, "off_roadmap")
	assert.Contains(t, codes, "one_area")
	require.Contains(t, codes, "stale")
	assert.Contains(t, codes["stale"], "G2 Quiet item", "an on-going item that no run names is stale; F6 is named, so it is not")
	assert.NotContains(t, codes["stale"], "F6")
	assert.NotContains(t, codes, "waits_for_you", "an on-going item is something to build")
	assert.Contains(t, brief.Text, "5 of the last 7 runs name no roadmap item.")
	assert.Contains(t, brief.Text, "4 items are proposed or deferred and wait for your go: P1, P2, P3, P4.")
	assert.Equal(t, "Last 7 runs: no roadmap item moved.", brief.Headline)

	f6 := roadmapItemByKey(t, board, "F6")
	require.Len(t, f6.Runs, 1)
	assert.Equal(t, "failed", f6.Runs[0].Outcome)
	assert.Equal(t, 8, board.RunsSince(now.Add(-60*time.Hour)))
	assert.Equal(t, 2, board.RunsSince(now.Add(-5*time.Hour)))
}

func TestBuildRoadmapStaysInsideTheRepository(t *testing.T) {
	roadmapEnv(t)
	repo := roadmapTestRepo(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	require.NoError(t, os.WriteFile(outside, []byte(roadmapTable("| S1 | A secret plan | done |")), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "docs"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(repo, "docs", "ROADMAP.md")))
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{})
	require.NoError(t, err)
	assert.Empty(t, board.Items, "a roadmap that is a link out of the repository is not read")
	require.NotEmpty(t, board.Notes)

	// A configured list names the documents, and a path that leaves is dropped.
	require.NoError(t, os.Remove(filepath.Join(repo, "docs", "ROADMAP.md")))
	roadmapWrite(t, repo, "docs/PLAN.md", roadmapTable("| S2 | A step | Next |"))
	roadmapWrite(t, repo, "docs/OTHER.md", roadmapTable("| S2 | Same key | done |", "| S3 | Other | done |"))
	roadmapWrite(t, repo, RoadmapConfigPath, `{"docs": ["docs/PLAN.md", "../outside.md", "docs/OTHER.md"]}`)
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plans", "docs/PLAN.md", "docs/OTHER.md", RoadmapConfigPath)
	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{})
	require.NoError(t, err)
	require.Len(t, board.Docs, 2)
	var keys []string
	for _, it := range board.Items {
		keys = append(keys, it.Key)
	}
	assert.Equal(t, []string{"S2", "OTHER:S2", "S3"}, keys, "a key that two documents hold gets the second document's name")
	require.Len(t, board.Brief.Next, 1)
	assert.Equal(t, "S2", board.Brief.Next[0].ID)
}

func TestBuildRoadmapWithoutGit(t *testing.T) {
	roadmapEnv(t)
	dir := t.TempDir()
	roadmapWrite(t, dir, "ROADMAP.md", roadmapTable("| A1 | Only item | in progress: `abc1234` |"))
	board, err := BuildRoadmap(context.Background(), dir, RoadmapOptions{})
	require.NoError(t, err)
	require.Len(t, board.Items, 1)
	assert.Empty(t, board.Items[0].Moves)
	assert.Empty(t, board.Items[0].Refs.Commits, "no git: a revision cannot be checked, so it is dropped")
	assert.Contains(t, strings.Join(board.Notes, " "), "not a git repository")
}
