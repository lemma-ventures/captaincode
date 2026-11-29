package captaincode

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func roadmapGitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// A run in a linked worktree is a run of the repository. A workflow stage
// runs in a worktree that is removed afterwards, and its run is journaled in
// the main brain under that worktree's path: without the main checkout on
// the entry, the brief of the repository never saw the run.
func TestRoadmapCountsTheRunsOfLinkedWorktrees(t *testing.T) {
	home := roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable("| F6 | Hub transport | in progress |", "| Q1 | Old item | done |"))
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plan", "docs/ROADMAP.md")
	_, err := Scaffold(filepath.Join(home, ".euclid"), "main")
	require.NoError(t, err)

	parent := filepath.Dir(repo)
	linked := filepath.Join(parent, "linked")
	gone := filepath.Join(parent, "gone")
	roadmapGitRun(t, repo, "worktree", "add", "-q", "--detach", linked)
	roadmapGitRun(t, repo, "worktree", "add", "-q", "--detach", gone)

	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
	write := func(cwd string, e JournalEntry) JournalEntry {
		e.Kind, e.Outcome = "worker", "ok"
		path, err := JournalRun(cwd, e)
		require.NoError(t, err)
		require.NotEmpty(t, path)
		return e
	}
	write(repo, JournalEntry{At: at(-50), Task: "work in the main checkout", Summary: "Main checkout work."})
	write(linked, JournalEntry{At: at(-40), Task: "work in a linked checkout", Summary: "Linked work.", Files: []string{filepath.Join(linked, "pkg", "core", "a.go"), filepath.Join(repo, "docs", "ROADMAP.md")}})
	write(gone, JournalEntry{At: at(-30), Task: "a workflow stage", Summary: "Stage work.", Files: []string{filepath.Join(gone, "cmd", "tool", "main.go")}})

	// The run names its main checkout when it is recorded.
	entries := roadmapJournalEntries(EuclidBrain{Root: filepath.Join(home, ".euclid")}, now.AddDate(0, 0, -2))
	require.Len(t, entries, 3)
	assert.Empty(t, entries[0].MainRepo, "a run in the main checkout needs no second name")
	assert.Equal(t, repo, entries[1].MainRepo)
	assert.Equal(t, repo, entries[2].MainRepo)

	// The stage's worktree is removed, as a workflow removes it.
	roadmapGitRun(t, repo, "worktree", "remove", "--force", gone)
	// Runs that are not the repository's: another repository, and a folder
	// that is no repository (the main brain holds both).
	other := roadmapTestRepo(t)
	write(other, JournalEntry{At: at(-20), Task: "another repository's run", Summary: "Not ours."})
	write(t.TempDir(), JournalEntry{At: at(-10), Task: "a run in no repository", Summary: "Not ours either."})

	for _, from := range []string{repo, linked} {
		board, err := BuildRoadmap(context.Background(), from, RoadmapOptions{Now: now})
		require.NoError(t, err)
		assert.Equal(t, filepath.Base(repo), board.Repo, "the board is named after the repository, from %s", from)
		require.NotNil(t, board.Brief)
		assert.Equal(t, 3, board.Brief.Runs, "from %s", from)
		var tasks []string
		for _, r := range board.Brief.RunList {
			tasks = append(tasks, r.Task)
		}
		assert.Equal(t, []string{"a workflow stage", "work in a linked checkout", "work in the main checkout"}, tasks)
		// Files under a worktree are files of the repository; a file of the
		// main checkout named from a worktree is not "another repository".
		assert.Equal(t, []string{"cmd/tool"}, board.Brief.RunList[0].Areas)
		assert.Equal(t, []string{"docs", "pkg/core"}, board.Brief.RunList[1].Areas)
	}

	board, err := BuildRoadmap(context.Background(), linked, RoadmapOptions{Now: now})
	require.NoError(t, err)
	assert.Equal(t, repo, board.Main)
	assert.Contains(t, strings.Join(board.Notes, " "), "linked checkout of "+filepath.Base(repo))
	// Saved briefs are the repository's: one file for every checkout.
	require.NoError(t, SaveRoadmapBrief(linked, *board.Brief, "manual"))
	assert.Len(t, LoadRoadmapBriefNotes(repo, 5), 1)
}

// The opening of an answer is often the worker's plan. The digest a loop
// writes after each round says what the round did; it is saved, attached to
// the run it describes, and it links the run to the items it names.
func TestRoadmapRunDigestIsSavedAndAttached(t *testing.T) {
	home := roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable("| F6 | Hub transport | in progress |", "| Q1 | Old item | done |"))
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plan", "docs/ROADMAP.md")
	_, err := Scaffold(filepath.Join(home, ".euclid"), "main")
	require.NoError(t, err)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
	for _, e := range []JournalEntry{
		{At: at(-60), Task: "define the next item and address it", Summary: "I'll read the plan, then pick the next step."},
		{At: at(-42), Task: "define the next item and address it", Summary: "First worker of a team round."},
		{At: at(-40), Task: "define the next item and address it", Summary: "I'll read the plan, then pick the next step."},
		{At: at(-10), Task: "a turn outside the loop", Summary: "The page is fixed."},
	} {
		e.Kind, e.Outcome, e.Leg, e.Repo = "worker", "ok", "cursor", repo
		_, err := JournalRun(repo, e)
		require.NoError(t, err)
	}

	keyLike := "sk-" + "ant-" + strings.Repeat("a1B2", 12)
	require.NoError(t, SaveRunDigest(filepath.Join(repo, "docs"), at(-70), at(-60), "define the next item", "Added the signed frame check for F6.\nAll 12 tests pass with key "+keyLike+"."))
	require.NoError(t, SaveRunDigest(repo, at(-50), at(-40), "define the next item", "Closed the second gap."))
	require.NoError(t, SaveRunDigest(repo, at(-300), at(-290), "an older loop", "No run ended in this round."))
	require.NoError(t, SaveRunDigest(repo, at(-5), at(-5), "x", "  "), "an empty digest is not saved")

	file := roadmapDigestFile(repo)
	st, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), "a digest quotes the work: the file is private")
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Len(t, strings.Split(strings.TrimSpace(string(raw)), "\n"), 3)
	assert.NotContains(t, string(raw), keyLike, "key-shaped text is masked")

	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, NoLanding: true})
	require.NoError(t, err)
	runs := board.Brief.RunList // newest first
	require.Len(t, runs, 4)
	assert.Empty(t, runs[0].Did, "no digest: a turn outside a loop")
	assert.Equal(t, "Closed the second gap.", runs[1].Did, "the round's last run carries the digest")
	assert.Empty(t, runs[2].Did, "an earlier run of the same round carries none")
	assert.True(t, strings.HasPrefix(runs[3].Did, "Added the signed frame check for F6. All 12 tests pass"), runs[3].Did)
	assert.Equal(t, []string{"F6"}, runs[3].Items, "the digest names F6; the plan the answer opens with does not")

	f6 := roadmapItemByKey(t, board, "F6")
	require.Len(t, f6.Runs, 1)
	assert.True(t, strings.HasPrefix(f6.Runs[0].Text, "Added the signed frame check"), "an item shows what the run did")

	text := board.Brief.Text
	assert.Contains(t, text, "What the runs did (newest first)")
	assert.Regexp(t, `cursor   said   The page is fixed\.`, text)
	assert.Regexp(t, `cursor   did    Closed the second gap\.`, text)
	assert.Contains(t, text, "did: captain's digest of the run.")

	prompt := board.Brief.NarrativePromptWith([]string{"## Result\n\nThe page is fixed and `make check` passes.", "", "", "ignored: this run has a digest"})
	assert.Contains(t, prompt, "asked: a turn outside the loop; final answer, shortened: ## Result The page is fixed and make check passes.")
	assert.Contains(t, prompt, "did (captain's digest): Closed the second gap.")
	assert.Contains(t, prompt, "answer opens: First worker of a team round.")
	assert.NotContains(t, prompt, "ignored: this run has a digest")
	assert.Contains(t, prompt, "report a plan as a plan, never as a result")
}

func TestRoadmapRunDigestFileStaysBounded(t *testing.T) {
	roadmapEnv(t)
	file := filepath.Join(t.TempDir(), "state", "x.runs.jsonl")
	for i := 0; i < 12; i++ {
		require.NoError(t, roadmapAppendLine(file, []byte(`{"n":`+string(rune('a'+i))+`}`), 10, 4, 1<<20))
	}
	lines := roadmapReadLines(file, 1<<20)
	// The tenth line fills the file; the eleventh rewrites it with the
	// newest four lines and itself; the twelfth is appended.
	assert.Equal(t, []string{`{"n":g}`, `{"n":h}`, `{"n":i}`, `{"n":j}`, `{"n":k}`, `{"n":l}`}, lines)

	link := filepath.Join(t.TempDir(), "link.jsonl")
	require.NoError(t, os.Symlink(file, link))
	assert.Error(t, roadmapAppendLine(link, []byte(`{}`), 10, 4, 1<<20), "a symlink is not written through")
	assert.Empty(t, roadmapReadLines(link, 1<<20), "and not read through")
}

func TestRoadmapLandingCountsWhatIsNotCommittedOrPushed(t *testing.T) {
	roadmapEnv(t)
	ctx := context.Background()
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "a.txt", "one\n")
	roadmapWrite(t, repo, "b.txt", "one\n")
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "first", "a.txt", "b.txt")

	l, ok := roadmapLandingOf(ctx, repo)
	require.True(t, ok)
	assert.Equal(t, RoadmapLanding{Unpushed: -1, Branch: "main"}, l)
	assert.Equal(t, "all committed; the repository has no remote.", l.Line())

	remote := filepath.Join(t.TempDir(), "remote.git")
	require.NoError(t, exec.Command("git", "init", "-q", "--bare", remote).Run())
	roadmapGitRun(t, repo, "remote", "add", "origin", remote)
	roadmapGitRun(t, repo, "push", "-q", "origin", "main")
	l, ok = roadmapLandingOf(ctx, repo)
	require.True(t, ok)
	assert.True(t, l.Clean())
	assert.Equal(t, "all committed and pushed.", l.Line())

	roadmapWrite(t, repo, "a.txt", "two\n")           // changed
	roadmapGitRun(t, repo, "mv", "b.txt", "c.txt")    // renamed: one change, two names
	roadmapWrite(t, repo, "new/deep/file.txt", "x\n") // a new folder counts once
	roadmapWrite(t, repo, "d.txt", "x\n")
	l, ok = roadmapLandingOf(ctx, repo)
	require.True(t, ok)
	assert.Equal(t, 2, l.Changed)
	assert.Equal(t, 2, l.Untracked)
	assert.Equal(t, 0, l.Unpushed)
	assert.Equal(t, "not committed: 2 changed files, 2 new files or folders.", l.Line())

	roadmapCommit(t, repo, "2026-11-02T10:00:00+00:00", "second", "a.txt", "c.txt", "d.txt")
	roadmapGitRun(t, repo, "checkout", "-q", "--detach")
	l, ok = roadmapLandingOf(ctx, repo)
	require.True(t, ok)
	assert.True(t, l.Detached, "a detached HEAD still says what no remote holds")
	assert.Equal(t, 1, l.Unpushed)
	assert.Equal(t, "not committed: 1 new file or folder; not pushed: 1 commit.", l.Line())

	_, ok = roadmapLandingOf(ctx, t.TempDir())
	assert.False(t, ok, "a folder that is no repository has no landing state")
}

func TestRoadmapLandingNamesTheRepositoriesTheRunsWorkedIn(t *testing.T) {
	roadmapEnv(t)
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	mk := func(name string) string {
		dir := filepath.Join(parent, name)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, exec.Command("git", "-C", dir, "init", "-q", "-b", "main").Run())
		roadmapWrite(t, dir, "a.txt", "one\n")
		roadmapCommit(t, dir, "2026-11-01T10:00:00+00:00", "first", "a.txt")
		return dir
	}
	repo, beside := mk("main-repo"), mk("beside")
	mk("-flag")
	require.NoError(t, os.MkdirAll(filepath.Join(parent, "plain-folder"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(beside, "inner"), 0o755))
	roadmapWrite(t, beside, "a.txt", "two\n")

	areas := []RoadmapAreaCount{
		{Area: "pkg/core", Runs: 9},
		{Area: roadmapSiblingPrefix + "beside", Runs: 8},
		{Area: roadmapSiblingPrefix + "../" + filepath.Base(parent), Runs: 7}, // a path, not a name
		{Area: roadmapSiblingPrefix + "-flag", Runs: 6},                       // reads as an option
		{Area: roadmapSiblingPrefix + "plain-folder", Runs: 5},                // no repository
		{Area: roadmapSiblingPrefix + "beside/inner", Runs: 4},
		{Area: roadmapSiblingPrefix + "main-repo", Runs: 3}, // the repository itself
		{Area: roadmapSiblingPrefix + "missing", Runs: 2},
	}
	landing := roadmapLanding(ctx, repo, repo, areas)
	require.Len(t, landing, 2)
	assert.Equal(t, RoadmapLanding{Repo: "main-repo", Unpushed: -1, Branch: "main"}, landing[0])
	assert.Equal(t, RoadmapLanding{Repo: "beside", Sibling: true, Changed: 1, Unpushed: -1, Branch: "main"}, landing[1])
	assert.Equal(t, "not committed: 1 changed file (the last runs worked in it).", landing[1].Line())

	_, flagged := roadmapLandingFlag(landing)
	assert.False(t, flagged, "one changed file is not a pile")
	flag, flagged := roadmapLandingFlag([]RoadmapLanding{
		{Repo: "main-repo", Changed: 3, Unpushed: 12},
		{Repo: "beside", Sibling: true, Changed: 20, Untracked: 9},
		{Repo: "third", Sibling: true, Changed: 30, Unpushed: 10},
	})
	require.True(t, flagged)
	assert.Equal(t, "unlanded", flag.Code)
	assert.Equal(t, "Built and not landed: main-repo has 12 commits that are not pushed; beside has 29 files that are not committed; third has 30 files that are not committed and 10 commits that are not pushed.", flag.Text)

	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	brief := BuildRoadmapBrief(roadmapBoardFixture(now), 10, now).WithLanding(landing)
	assert.Contains(t, brief.Text, "\nNot landed\n  main-repo  all committed; the repository has no remote.\n  beside     not committed: 1 changed file (the last runs worked in it).\n")
	assert.Len(t, brief.Landing, 2)
}

// A repository beside this one is named because recent runs worked in it.
// Runs that ended weeks ago say nothing about work in flight now.
func TestBuildRoadmapLandingIgnoresTheSiblingsOfOldRuns(t *testing.T) {
	home := roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable("| F6 | Hub transport | in progress |"))
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plan", "docs/ROADMAP.md")
	beside := filepath.Join(filepath.Dir(repo), "beside")
	require.NoError(t, os.MkdirAll(beside, 0o755))
	require.NoError(t, exec.Command("git", "-C", beside, "init", "-q", "-b", "main").Run())
	roadmapWrite(t, beside, "a.txt", "one\n")
	_, err := Scaffold(filepath.Join(home, ".euclid"), "main")
	require.NoError(t, err)
	ran := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	_, err = JournalRun(repo, JournalEntry{At: ran, Kind: "worker", Outcome: "ok", Repo: repo, Task: "harden the page", Summary: "Done.", Files: []string{filepath.Join(beside, "a.txt")}})
	require.NoError(t, err)

	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: ran.Add(time.Hour)})
	require.NoError(t, err)
	require.Len(t, board.Landing, 2, "a run an hour ago worked in the repository beside this one")
	assert.Equal(t, "beside", board.Landing[1].Repo)
	assert.Contains(t, board.Brief.Text, "\nNot landed\n")

	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: ran.AddDate(0, 0, 20)})
	require.NoError(t, err)
	require.Len(t, board.Landing, 1, "twenty days later only this checkout is read")

	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: ran.Add(time.Hour), NoLanding: true})
	require.NoError(t, err)
	assert.Empty(t, board.Landing)
	assert.NotContains(t, board.Brief.Text, "Not landed")
}

// A document with a long history does not fit the read limit. The replay
// keeps the newest revisions: it must end at the last commit, or a committed
// status reads as a change that is not committed.
func TestBuildRoadmapKeepsTheNewestRevisionsOfALongHistory(t *testing.T) {
	roadmapEnv(t)
	repo := roadmapTestRepo(t)
	filler := strings.Repeat("A line of prose that makes the document large.\n", 400)
	statuses := []string{"planned", "in progress", "in progress: step 2", "implemented, not released", "done"}
	for i, status := range statuses {
		roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable("| A1 | First item | "+status+" |", "| A2 | Second item | planned |")+filler)
		roadmapCommit(t, repo, fmt.Sprintf("2026-11-%02dT10:00:00+00:00", i+1), "docs: A1 is "+status, "docs/ROADMAP.md")
	}
	size := int64(len(roadmapTable("| A1 | First item | done |", "| A2 | Second item | planned |") + filler))
	whole := roadmapHistoryBytes
	t.Cleanup(func() { roadmapHistoryBytes = whole })

	roadmapHistoryBytes = size*2 + size/2 // room for two revisions of five
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{NoLanding: true})
	require.NoError(t, err)
	require.Len(t, board.Docs, 1)
	assert.Equal(t, 2, board.Docs[0].Revisions)
	assert.False(t, board.Docs[0].Uncommitted, "the last commit holds the status the file has")
	assert.Contains(t, strings.Join(board.Notes, " "), "the newest 2 revisions are read, 3 older ones are not")
	a1 := roadmapItemByKey(t, board, "A1")
	assert.Equal(t, RoadmapCompleted, a1.Column)
	require.Len(t, a1.Moves, 2, "first seen in the fourth revision, then completed in the fifth")
	assert.Equal(t, RoadmapDone, a1.Moves[0].To)
	assert.Equal(t, RoadmapCompleted, a1.Moves[1].To)
	assert.NotEmpty(t, a1.Moves[1].Commit, "the move to completed is a commit")
	for _, flag := range board.Brief.Flags {
		assert.NotEqual(t, "uncommitted", flag.Code)
	}

	roadmapHistoryBytes = whole
	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{NoLanding: true})
	require.NoError(t, err)
	assert.Equal(t, 5, board.Docs[0].Revisions)
	assert.Len(t, roadmapItemByKey(t, board, "A1").Moves, 4, "added, then three changes of column")
}

// A plan often numbers its steps and specifies each one under a heading
// that says "Step 5". The row whose ID is 5 gets that section: its line,
// and the files and decisions it names.
func TestParseRoadmapAttachesStepHeadings(t *testing.T) {
	text := "# Plan\n\n| Step | Result | Size | Status |\n| --- | --- | --- | --- |\n" +
		"| 1 | Setup split | S | done (14 November 2026) |\n" +
		"| 2 | Pinned bundle | M | in progress: the installer is built |\n" +
		"| 3 | First cloud host | M | not started; after steps 1 and 2 |\n" +
		"| 4 | Broker | L | not started; after step 3, planned after 14 November |\n\n" +
		"### Step 1 — Setup split\n\nDelivered in `pkg/core/setup.go`.\n\n" +
		"### Step 2 - Pinned bundle (part 1)\n\nSee `cmd/tool/bundle.go` and dq-261114-33b879.\n\n" +
		"## Step 2 continuation — a later note\n\nNames `docs/OTHER.md`.\n\n" +
		"### Phase 3: First cloud host\n\nNot specified yet.\n\n" +
		"### Stepping stones\n\n### Step\n"
	doc := ParseRoadmapDoc("docs/PLAN.md", []byte(text))
	require.Len(t, doc.Items, 4)
	one, two, three := doc.Items[0], doc.Items[1], doc.Items[2]
	// A plan with numbered steps says what a step waits for in its status.
	assert.Equal(t, []string{"1", "2"}, three.Refs.Depends)
	assert.Equal(t, []string{"3"}, doc.Items[3].Refs.Depends, "a date is not a step")
	assert.Empty(t, two.Refs.Depends)
	assert.Equal(t, "1", one.ID)
	assert.Equal(t, "Setup split", one.Title)
	assert.Equal(t, RoadmapCompleted, one.Column)
	require.NotNil(t, one.Section)
	assert.Equal(t, "Step 1 — Setup split", one.Section.Heading)
	assert.Equal(t, []string{"pkg/core/setup.go"}, one.Refs.Files)

	assert.Equal(t, RoadmapOngoing, two.Column)
	require.NotNil(t, two.Section)
	assert.Equal(t, "Step 2 - Pinned bundle (part 1)", two.Section.Heading, "the first heading for the step is its specification")
	assert.Equal(t, []string{"cmd/tool/bundle.go"}, two.Refs.Files)
	assert.Equal(t, []string{"dq-261114-33b879"}, two.Refs.Decisions)

	assert.Equal(t, RoadmapBacklog, three.Column)
	require.NotNil(t, three.Section)
	assert.Equal(t, "Phase 3: First cloud host", three.Section.Heading)

	assert.Equal(t, "", roadmapHeadingID("Stepping stones"))
	assert.Equal(t, "", roadmapHeadingID("Step"))
	assert.Equal(t, "", roadmapHeadingID("Step by step"))
	assert.Equal(t, "bb5", roadmapHeadingID("BB5. Selective enforcement"))
}

// A plan document may hold a second table with a State column that is no
// plan. The repository's config names the heading whose tables count.
func TestRoadmapConfigKeepsTheTablesUnderAHeading(t *testing.T) {
	roadmapEnv(t)
	repo := roadmapTestRepo(t)
	plan := "# Plan\n\n## 2. What we reuse\n\n| Part | Where | State |\n|---|---|---|\n| Signed prompts | core | done |\n| Broker | hub | none |\n\n" +
		"## 3. Steps\n\n| Step | Result | Status |\n|---|---|---|\n| 1 | Setup split | done |\n| 2 | Pinned bundle | in progress |\n\n" +
		"## 4. Names\n\n| ID | Name |\n|---|---|\n| X1 | One |\n| X2 | Two |\n"
	roadmapWrite(t, repo, "docs/PLAN.md", plan)
	roadmapWrite(t, repo, "docs/ROADMAP.md", roadmapTable("| A1 | First item | planned |"))
	config := func(text string) RoadmapBoard {
		roadmapWrite(t, repo, RoadmapConfigPath, text)
		board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{NoHistory: true, NoRuns: true, NoLanding: true})
		require.NoError(t, err)
		return board
	}
	keys := func(board RoadmapBoard) []string {
		var out []string
		for _, it := range board.Items {
			out = append(out, it.Key)
		}
		return out
	}

	board := config(`{"docs": ["docs/PLAN.md", "docs/ROADMAP.md"]}`)
	assert.Equal(t, []string{"signed-prompts", "broker", "1", "2", "A1"}, keys(board), "a path alone reads every table with a status")
	assert.Len(t, board.Skipped, 1)

	board = config(`{"docs": [{"path": "docs/PLAN.md", "under": [" 3. steps "]}, "docs/ROADMAP.md"]}`)
	assert.Equal(t, []string{"1", "2", "A1"}, keys(board))
	assert.Empty(t, board.Skipped, "a table under another heading is not named either")
	assert.Equal(t, "docs/PLAN.md", board.Docs[0].Path)
	assert.Equal(t, 2, board.Docs[0].Items)

	board = config(`{"docs": [{"path": "docs/PLAN.md", "under": ["No such heading"]}]}`)
	assert.Empty(t, board.Items)
	assert.Contains(t, strings.Join(board.Notes, " "), "No table with a status under the headings")

	board = config(`{"docs": [{"path": "../outside.md", "under": ["3. Steps"]}, {"path": 7}, 12]}`)
	assert.Equal(t, []string{"A1"}, keys(board), "a config with no usable entry falls back to the usual names")
}
