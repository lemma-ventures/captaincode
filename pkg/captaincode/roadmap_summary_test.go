package captaincode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const summarySample = "# Roadmap summary\n\n" +
	"Updated: 2026-11-30\n\n" +
	"## Big picture\nThe project builds a **router**.\nIt runs on [one machine](docs/x.md).\n\n" +
	"Second paragraph with `code`.\n\n" +
	"## Done recently\nQ1 landed on 28 November (#12).\n\n" +
	"```text\n## Next\nfenced lines are not read\n```\n" +
	"<!-- a comment -->\n" +
	"## Next\nQ2, then Q3.\n\n" +
	"## Threads\n- Routing: picks a leg.\n- routing: a duplicate goes.\n- Pages: shows the board.\n\n" +
	"## Cards\n### Q2 the second item\nAbout: Builds the second\nitem in two steps.\nFit: The work in hand.\nThread: ROUTING\n" +
	"- needs Q1: Q1 lays the ground\n- unlocks Q3\n- with Q2: a card does not link to itself\n\n" +
	"### Q2\nAbout: a second card for one key goes.\n\n" +
	"### __proto__\nA line without a label is the About.\n\n" +
	"## Other heading\nignored\n"

func TestRoadmapSummaryReadsWhatThePageReads(t *testing.T) {
	s := ParseRoadmapSummary(summarySample)
	assert.Equal(t, "2026-11-30", s.Updated)
	assert.Equal(t, []string{"The project builds a router. It runs on one machine.", "Second paragraph with code."}, s.Picture)
	assert.Equal(t, []string{"Q1 landed on 28 November (#12)."}, s.Done)
	assert.Equal(t, []string{"Q2, then Q3."}, s.Next, "a fenced heading and a comment are not read")
	require.Len(t, s.Threads, 2, "a thread name is unique without regard to case")
	assert.Equal(t, RoadmapSummaryThread{Name: "Routing", Text: "picks a leg."}, s.Threads[0])
	require.Len(t, s.Cards, 2, "a key is read once")
	q2 := s.Cards[0]
	assert.Equal(t, "Q2", q2.Key)
	assert.Equal(t, "Builds the second item in two steps.", q2.About)
	assert.Equal(t, "The work in hand.", q2.Fit)
	assert.Equal(t, "ROUTING", q2.Thread, "the thread is kept as written until a merge matches it")
	assert.Equal(t, []RoadmapSummaryLink{{Kind: "needs", Key: "Q1", Why: "Q1 lays the ground"}, {Kind: "unlocks", Key: "Q3"}}, q2.Links)
	assert.Equal(t, "__proto__", s.Cards[1].Key, "the key is the heading's first word as written")
	assert.Equal(t, "A line without a label is the About.", s.Cards[1].About)

	back := ParseRoadmapSummary(s.Render())
	assert.Equal(t, s, back, "a rendered summary reads back the same")
}

func TestRoadmapSummaryRenderKeepsAParagraphAParagraph(t *testing.T) {
	s := RoadmapSummary{Updated: "2026-12-01", Picture: []string{"## Next is not a heading here"}, Next: []string{"```fence``` text"}}
	back := ParseRoadmapSummary(s.Render())
	assert.Equal(t, []string{"Next is not a heading here"}, back.Picture)
	assert.Equal(t, []string{"fence text"}, back.Next, "the fence opens no fence, and code marks go")
}

func TestRoadmapSummaryMergeKeepsOldCardsAndRefusesUnknownItems(t *testing.T) {
	old := RoadmapSummary{
		Updated: "2026-11-01", Picture: []string{"old picture"}, Done: []string{"old done"}, Next: []string{"old next"},
		Threads: []RoadmapSummaryThread{{Name: "Routing", Text: "picks a leg"}, {Name: "Legacy", Text: "old work"}},
		Cards: []RoadmapSummaryCard{
			{Key: "Q1", About: "first", Thread: "Legacy"},
			{Key: "GONE", About: "an item a stale checkout lacks"},
			{Key: "Q2", About: "second", Fit: "old fit", Thread: "Routing", Links: []RoadmapSummaryLink{{Kind: "needs", Key: "Q1"}}},
		},
	}
	upd := RoadmapSummary{
		Next:    []string{"new next"},
		Threads: []RoadmapSummaryThread{{Name: "Routing", Text: "picks the cheapest leg"}, {Name: "Pages", Text: "shows the board"}},
		Cards: []RoadmapSummaryCard{
			{Key: "Q2", About: "second, rewritten", Thread: "pages", Links: []RoadmapSummaryLink{{Kind: "unlocks", Key: "Q3"}, {Kind: "with", Key: "NOPE"}, {Kind: "with", Key: "GONE"}}},
			{Key: "Q3", About: "third", Thread: "Nowhere"},
			{Key: "INVENTED", About: "the board has no such item"},
		},
	}
	out := MergeRoadmapSummary(old, upd, map[string]bool{"Q1": true, "Q2": true, "Q3": true})

	assert.Equal(t, []string{"old picture"}, out.Picture, "a section the update lacks stays")
	assert.Equal(t, []string{"new next"}, out.Next)
	assert.Equal(t, []string{"Routing", "Pages", "Legacy"}, summaryThreadNames(out.Threads), "a thread an old card names stays")
	keys := []string{}
	for _, c := range out.Cards {
		keys = append(keys, c.Key)
	}
	assert.Equal(t, []string{"Q1", "GONE", "Q2", "Q3"}, keys, "old cards stay in place; a card for an item the board lacks is not added")
	q2 := out.Cards[2]
	assert.Equal(t, "second, rewritten", q2.About)
	assert.Equal(t, "old fit", q2.Fit, "a field the update leaves empty keeps its old text")
	assert.Equal(t, "Pages", q2.Thread, "the thread is written as the list writes it")
	assert.Equal(t, []RoadmapSummaryLink{{Kind: "unlocks", Key: "Q3"}, {Kind: "with", Key: "GONE"}}, q2.Links,
		"a link needs an item on the board or a card")
	assert.Equal(t, "", out.Cards[3].Thread, "a thread the list lacks is dropped")
	assert.Equal(t, "Legacy", out.Cards[0].Thread)
}

func summaryThreadNames(ts []RoadmapSummaryThread) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func TestRoadmapSummaryApplyWantsASummary(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	first := RoadmapSummaryJob{onBoard: map[string]bool{"Q2": true}}
	answer := "```markdown\n## Big picture\nP.\n\n## Done recently\nD.\n\n## Next\nN.\n\n## Cards\n### Q2\nAbout: two\n### Q9\nAbout: none\n```"
	out, written, err := first.Apply(answer, now)
	require.NoError(t, err, "a fenced answer is read")
	assert.Equal(t, "2026-12-04", out.Updated, "captain dates the file, not the model")
	assert.Equal(t, []string{"P."}, out.Picture)
	assert.Equal(t, 1, written, "a card for an item the board lacks is not counted")

	_, _, err = first.Apply("## Big picture\nP.\n\n## Next\nN.\n", now)
	assert.Error(t, err, "a first summary needs all three sections")
	_, _, err = first.Apply("I cannot help with that.", now)
	assert.Error(t, err)

	update := RoadmapSummaryJob{Had: true, Old: RoadmapSummary{Picture: []string{"old"}}, onBoard: map[string]bool{}}
	out, _, err = update.Apply("## Next\nN.\n", now)
	require.NoError(t, err, "an update may rewrite one section")
	assert.Equal(t, []string{"old"}, out.Picture)
	assert.Equal(t, []string{"N."}, out.Next)
}

func TestRoadmapSummaryFileRefusesLinks(t *testing.T) {
	root := t.TempDir()
	s := RoadmapSummary{Updated: "2026-12-04", Next: []string{"N."}}
	path, err := WriteRoadmapSummary(root, s)
	require.NoError(t, err, "the folder is made when it is missing")
	assert.Equal(t, filepath.Join(root, RoadmapSummaryPath), path)
	text, changed, ok := ReadRoadmapSummary(root)
	require.True(t, ok)
	assert.Equal(t, s.Render(), text)
	assert.WithinDuration(t, time.Now(), changed, time.Minute)
	leftovers, _ := filepath.Glob(filepath.Join(root, ".captaincode", ".roadmap-summary-*"))
	assert.Empty(t, leftovers, "no temporary file stays")

	// A summary that is a link: the write refuses, the target is untouched.
	elsewhere := filepath.Join(t.TempDir(), "target.md")
	require.NoError(t, os.WriteFile(elsewhere, []byte("keep"), 0o644))
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink(elsewhere, path))
	_, err = WriteRoadmapSummary(root, s)
	assert.Error(t, err)
	_, _, ok = ReadRoadmapSummary(root)
	assert.False(t, ok, "a linked summary is not read")
	got, _ := os.ReadFile(elsewhere)
	assert.Equal(t, "keep", string(got))

	// A .captaincode that is a link.
	linked := t.TempDir()
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(linked, ".captaincode")))
	_, err = WriteRoadmapSummary(linked, s)
	assert.Error(t, err)
	_, _, ok = ReadRoadmapSummary(linked)
	assert.False(t, ok)

	// A file over the limit is not read.
	big := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(big, ".captaincode"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(big, RoadmapSummaryPath), []byte(strings.Repeat("x", RoadmapSummaryLimit+1)), 0o644))
	_, _, ok = ReadRoadmapSummary(big)
	assert.False(t, ok)
}

// summaryBoardRepo is a repository with a roadmap and `runs` journal runs
// that name Q4.
func summaryBoardRepo(t *testing.T, runs int, now time.Time) string {
	t.Helper()
	home := roadmapEnv(t)
	repo := roadmapTestRepo(t)
	roadmapWrite(t, repo, "docs/ROADMAP.md", "# Plan\n\nThe project routes work to models.\n\n| ID | Item | Status |\n|---|---|---|\n"+
		"| Q1 | First item | done |\n| Q2 | Second item | in progress |\n| Q3 | Third item | needs you |\n"+
		"| Q4 | Fourth item | planned |\n| Q5 | Fifth item | proposed |\n")
	roadmapCommit(t, repo, "2026-11-01T10:00:00+00:00", "docs: plan", "docs/ROADMAP.md")
	_, err := Scaffold(filepath.Join(home, ".euclid"), "main")
	require.NoError(t, err)
	for i := 0; i < runs; i++ {
		_, err := JournalRun(repo, JournalEntry{At: now.Add(time.Duration(i-runs) * time.Hour), Kind: "worker", Repo: repo,
			Task: "continue Q4", Leg: "codex", Outcome: "ok", DurationMs: 60000, Summary: "Q4 step is built."})
		require.NoError(t, err)
	}
	return repo
}

func TestRoadmapSummaryFirstScopeAndPrompt(t *testing.T) {
	now := time.Now()
	repo := summaryBoardRepo(t, 3, now)
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)

	job := PrepareRoadmapSummary(context.Background(), board, false, now)
	assert.False(t, job.Had)
	require.NotEmpty(t, job.Scope)
	assert.Equal(t, "Q2", job.Scope[0], "work in progress comes first")
	assert.NotContains(t, job.Scope, "Q1", "a completed item needs no card")
	for _, want := range []string{"Q2 | ongoing | Second item", "continue Q4", "docs: plan", "The project routes work to models.", "Today is "} {
		assert.Contains(t, job.Prompt, want)
	}
}

func TestRoadmapSummaryRefreshScopeAndDue(t *testing.T) {
	now := time.Now()
	repo := summaryBoardRepo(t, 4, now)
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)
	assert.False(t, RoadmapSummaryDue(board, 5), "four runs and no summary: not due at five")
	assert.True(t, RoadmapSummaryDue(board, 4), "four runs and no summary: due at four")
	assert.False(t, RoadmapSummaryDue(board, 0), "0 turns it off")

	_, err = WriteRoadmapSummary(repo, RoadmapSummary{Updated: "2026-12-01", Next: []string{"N."},
		Cards: []RoadmapSummaryCard{{Key: "Q2", About: "two"}, {Key: "Q3", About: "three"}, {Key: "Q4", About: "four"}}})
	require.NoError(t, err)
	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)
	assert.False(t, RoadmapSummaryDue(board, 1), "no run since the summary changed")

	_, err = JournalRun(repo, JournalEntry{At: time.Now().Add(time.Second), Kind: "worker", Repo: repo, Task: "continue Q4", Leg: "codex", Outcome: "ok", Summary: "Q4 done."})
	require.NoError(t, err)
	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: time.Now().Add(time.Minute), Runs: 1})
	require.NoError(t, err)
	assert.True(t, RoadmapSummaryDue(board, 1), "one run since the summary changed")

	job := PrepareRoadmapSummary(context.Background(), board, false, time.Now())
	assert.True(t, job.Had)
	assert.Contains(t, job.Scope, "Q4", "a run named it since the last update")
	assert.Contains(t, job.Scope, "Q5", "an open item with no card")
	assert.NotContains(t, job.Scope, "Q3", "a card with no change is left alone")
	assert.Contains(t, job.Prompt, "CURRENT SUMMARY (updated 2026-12-01)")

	fresh := PrepareRoadmapSummary(context.Background(), board, true, time.Now())
	assert.False(t, fresh.Had, "fresh writes anew")
}

func TestRoadmapSummaryNamesWhatMainHasAndTheCheckoutLacks(t *testing.T) {
	now := time.Now()
	repo := summaryBoardRepo(t, 1, now)
	roadmapWrite(t, repo, "a.txt", "later\n")
	roadmapCommit(t, repo, "2026-12-02T10:00:00+00:00", "feat: merged on main later (#15)", "a.txt")
	roadmapGitRun(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	roadmapGitRun(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	roadmapGitRun(t, repo, "checkout", "-q", "-b", "old-work", "HEAD~1")
	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)

	job := PrepareRoadmapSummary(context.Background(), board, false, now)
	require.Contains(t, job.Prompt, "THIS CHECKOUT LACKS")
	head, _, _ := strings.Cut(job.Prompt[strings.Index(job.Prompt, "THIS CHECKOUT LACKS"):], "\n\n")
	assert.Contains(t, head, "feat: merged on main later (#15)")
	// A model once called such a repository quiet: the format must say
	// that these commits are landed work.
	assert.Contains(t, job.Prompt, "Commits on the remote's main branch are landed work, also when this checkout lacks them")

	roadmapGitRun(t, repo, "checkout", "-q", "main")
	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)
	job = PrepareRoadmapSummary(context.Background(), board, false, now)
	assert.NotContains(t, job.Prompt, "THIS CHECKOUT LACKS", "a checkout on main lacks nothing")
}

// A summary is main plus the work in progress on this machine: a linked
// worktree whose branch is not merged, or that holds uncommitted changes,
// is named with its commits and files; a merged, clean one is not.
func TestRoadmapSummaryNamesUnmergedLocalWorktrees(t *testing.T) {
	now := time.Now()
	repo := summaryBoardRepo(t, 1, now)
	roadmapGitRun(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	roadmapGitRun(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	parent := filepath.Dir(repo)

	busy := filepath.Join(parent, "wt-busy")
	roadmapGitRun(t, repo, "worktree", "add", "-q", "-b", "feat/loans", busy)
	roadmapWrite(t, busy, "loan.txt", "draft\n")
	roadmapCommit(t, busy, "2026-12-05T10:00:00+00:00", "feat: per-loan keys", "loan.txt")
	roadmapWrite(t, busy, "notes.txt", "not committed\n")

	merged := filepath.Join(parent, "wt-merged")
	roadmapGitRun(t, repo, "worktree", "add", "-q", "-b", "done-work", merged)

	board, err := BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)
	job := PrepareRoadmapSummary(context.Background(), board, false, now)
	require.Contains(t, job.Prompt, "UNMERGED LOCAL WORK (worktrees")
	section := job.Prompt[strings.Index(job.Prompt, "UNMERGED LOCAL WORK (worktrees"):]
	assert.Contains(t, section, "wt-busy on feat/loans: 1 unmerged commits, 1 changed files")
	assert.Contains(t, section, "feat: per-loan keys")
	assert.Contains(t, section, "notes.txt")
	assert.NotContains(t, section, "wt-merged", "a merged, clean worktree holds nothing in progress")
	assert.Contains(t, job.Prompt, "in progress, not done")

	roadmapGitRun(t, repo, "worktree", "remove", "--force", busy)
	board, err = BuildRoadmap(context.Background(), repo, RoadmapOptions{Now: now, Runs: 1})
	require.NoError(t, err)
	job = PrepareRoadmapSummary(context.Background(), board, false, now)
	assert.NotContains(t, job.Prompt, "UNMERGED LOCAL WORK (worktrees", "nothing in progress, no section")
}

func TestSummaryPromptAsksForGoalsAndCitations(t *testing.T) {
	prompt := summaryPrompt(context.Background(), RoadmapBoard{Repo: "r"}, RoadmapSummaryJob{}, nil, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC))
	for _, want := range []string{
		"Write about goals and outcomes, not tasks.",
		"the key in square brackets, for example [M-17]",
		"Cite only keys listed under ITEMS.",
		"Do not name branches or worktrees",
	} {
		require.Contains(t, prompt, want)
	}
	require.NotContains(t, prompt, "Name roadmap items by their key.")
}
