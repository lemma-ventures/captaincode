package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// briefRepo is a repository with a roadmap and a main brain whose journal
// holds `runs` finished worker runs for it.
func briefRepo(t *testing.T, runs int) string {
	t.Helper()
	repo := roadmapCmdRepo(t)
	real, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	_, err = captaincode.Scaffold(os.Getenv("EUCLID_HOME"), "main")
	require.NoError(t, err)
	for i := 0; i < runs; i++ {
		_, err := captaincode.JournalRun(real, captaincode.JournalEntry{
			At: time.Now().Add(time.Duration(i-runs) * time.Minute), Kind: "worker", Repo: real,
			Task: "continue Q2", Leg: "codex", Outcome: "ok", DurationMs: 60000, Summary: "Q2 step " + string(rune('a'+i)) + " is built.",
		})
		require.NoError(t, err)
	}
	return real
}

func TestRoadmapWordIsAControlLine(t *testing.T) {
	for raw, want := range map[string]string{"/roadmap": "", " /Roadmap  board ": "board", "/roadmap BB5": "BB5"} {
		arg, ok := roadmapWord(raw)
		assert.True(t, ok, raw)
		assert.Equal(t, want, arg, raw)
	}
	for _, raw := range []string{"/roadmaps", "roadmap", "show me the /roadmap", "/road"} {
		_, ok := roadmapWord(raw)
		assert.False(t, ok, raw)
	}
}

func TestRoadmapWordAnswersWithoutAWorker(t *testing.T) {
	repo := briefRepo(t, 2)
	b := teamBrain()
	req := oaiChatReq{ws: captaincode.Workspace{Dir: repo}}

	rec := httptest.NewRecorder()
	require.True(t, b.handleRoadmap(rec, req, "/roadmap"))
	body := rec.Body.String()
	assert.Contains(t, body, "Roadmap brief: ")
	assert.Contains(t, body, "Q2  Second item")
	assert.Contains(t, body, "/roadmap board")

	rec = httptest.NewRecorder()
	require.True(t, b.handleRoadmap(rec, req, "/roadmap board"))
	assert.Contains(t, rec.Body.String(), "HUMAN REVIEW (1)")

	rec = httptest.NewRecorder()
	require.True(t, b.handleRoadmap(rec, req, "/roadmap q3"))
	assert.Contains(t, rec.Body.String(), "Human review (the status says it waits for a person)")

	rec = httptest.NewRecorder()
	require.True(t, b.handleRoadmap(rec, req, "/roadmap where are we now"), "the word owns its line: the rest is never a task")
	assert.Contains(t, rec.Body.String(), "Nothing was sent to a worker.")

	rec = httptest.NewRecorder()
	assert.False(t, b.handleRoadmap(rec, req, "fix the /roadmap page"))
	assert.Empty(t, rec.Body.String())
}

func TestBriefIsWrittenAfterEnoughRuns(t *testing.T) {
	repo := briefRepo(t, 4)
	b := teamBrain()
	b.briefs.on = true
	var prompts []string
	b.briefs.narrativeFn = func(prompt string) string {
		prompts = append(prompts, prompt)
		return "The work on the second item goes on. One item waits for you."
	}

	b.afterRun(repo)
	assert.Empty(t, b.briefNotice(repo), "four runs: the fifth makes the brief due")
	assert.Empty(t, captaincode.LoadRoadmapBriefNotes(repo, 5))

	_, err := captaincode.JournalRun(repo, captaincode.JournalEntry{At: time.Now(), Kind: "worker", Repo: repo, Task: "continue Q2", Outcome: "ok", Summary: "Q2 step e is built."})
	require.NoError(t, err)
	b.afterRun(filepath.Join(repo, "docs"))
	require.Len(t, prompts, 1)
	assert.Contains(t, prompts[0], "answer opens: Q2 step e is built.")
	notes := captaincode.LoadRoadmapBriefNotes(repo, 5)
	require.Len(t, notes, 1)
	assert.Equal(t, "runs", notes[0].Trigger)
	assert.Equal(t, 5, notes[0].Runs)
	assert.Equal(t, "The work on the second item goes on. One item waits for you.", notes[0].Narrative)

	notice := b.briefNotice(repo)
	assert.True(t, strings.HasPrefix(notice, "**captain brief** - "), notice)
	assert.Contains(t, notice, "after 5 runs")
	assert.Contains(t, notice, "The work on the second item goes on.")
	assert.Contains(t, notice, "Needs you (1)")
	assert.Empty(t, b.briefNotice(repo), "a brief is shown once")

	b.afterRun(repo)
	assert.Len(t, captaincode.LoadRoadmapBriefNotes(repo, 5), 1, "no new run since the brief: no second brief")
}

func TestLoopBriefCoversTheLoopAndTheSwitchesTurnItOff(t *testing.T) {
	repo := briefRepo(t, 3)
	b := teamBrain()
	b.briefs.on = true
	b.briefs.narrativeFn = func(string) string { return "" }

	b.loopBrief(repo, 3)
	notes := captaincode.LoadRoadmapBriefNotes(repo, 5)
	require.Len(t, notes, 1)
	assert.Equal(t, "loop", notes[0].Trigger)
	assert.Contains(t, b.briefNotice(repo), "at the end of the loop (its last 3 runs)")

	t.Setenv("CAPTAIN_BRIEF_EVERY", "0")
	b.loopBrief(repo, 3)
	b.afterRun(repo)
	assert.Len(t, captaincode.LoadRoadmapBriefNotes(repo, 5), 1, "CAPTAIN_BRIEF_EVERY=0 turns the briefs off")
	assert.Equal(t, 0, briefEvery())
	t.Setenv("CAPTAIN_BRIEF_EVERY", "nonsense")
	assert.Equal(t, briefEveryDefault, briefEvery())

	// While a loop runs in the folder, a finished turn writes no brief of
	// its own: the loop writes one every few rounds and one at its end.
	t.Setenv("CAPTAIN_BRIEF_EVERY", "1")
	looping := teamBrain()
	looping.briefs.on = true
	looping.briefs.narrativeFn = func(string) string { return "" }
	looping.repeatState()["rp_test"] = &repeatThread{id: "rp_test", dir: repo}
	looping.afterRun(repo)
	assert.Len(t, captaincode.LoadRoadmapBriefNotes(repo, 5), 1)
	looping.repeatState()["rp_test"].finished = true
	time.Sleep(1100 * time.Millisecond) // a brief's time has one-second precision
	_, err := captaincode.JournalRun(repo, captaincode.JournalEntry{At: time.Now(), Kind: "worker", Repo: repo, Task: "one more", Outcome: "ok"})
	require.NoError(t, err)
	looping.afterRun(repo)
	assert.Len(t, captaincode.LoadRoadmapBriefNotes(repo, 5), 2, "once the loop has finished, a turn counts again")
	t.Setenv("CAPTAIN_BRIEF_EVERY", "")

	off := teamBrain()
	off.afterRun(repo)
	off.pushActivity(activity{Dir: repo, Kind: "done", Leg: "codex"})
	assert.Empty(t, off.briefNotice(repo), "a brain that did not turn briefs on writes none")
}

func TestBriefNeedsARoadmap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("EUCLID_HOME", filepath.Join(home, ".euclid"))
	t.Setenv(captaincode.DecisionsDirEnv, filepath.Join(home, "decisions"))
	t.Setenv(captaincode.BriefsDirEnv, filepath.Join(home, "briefs"))
	repo := t.TempDir()
	require.NoError(t, exec.Command("git", "-C", repo, "init", "-q").Run())
	b := teamBrain()
	b.briefs.on = true
	b.loopBrief(repo, 4)
	assert.Empty(t, b.briefNotice(repo), "a repository with no roadmap gets no brief")
	_, err := os.Stat(filepath.Join(home, "briefs"))
	assert.True(t, os.IsNotExist(err))
}

// The journal keeps how an answer opens; the run history keeps all of it.
// A brief reads the whole answer of a run that no loop digested.
func TestBriefOutputsComeFromTheRunHistory(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	stamp := func(minutes int) string { return now.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339) }
	brief := captaincode.RoadmapBrief{RunList: []captaincode.RoadmapRun{
		{At: stamp(-10), Leg: "cursor", Task: "define the next items and address it"},
		{At: stamp(-40), Leg: "codex", Task: "build the roadmap page"},
		{At: stamp(-90), Leg: "claude", Task: "a digested round", Did: "It did the work."},
		{At: stamp(-120), Leg: "cursor", Task: "no record holds this one"},
		{At: stamp(-10), Leg: "cursor", Task: "the same minute, another task"},
		{At: stamp(-13), Leg: "cursor", Task: "define the next items and address it"},
	}}
	recs := []runRecord{
		{ID: "r1", At: now.Add(-10 * time.Minute), Task: "/quality /cursor define the next items and address it, then summarize", Output: "I'll read the plan.The gap is closed. 12 tests pass."},
		{ID: "r2", At: now.Add(-20 * time.Minute), DurationMs: (30 * time.Minute).Milliseconds(), Kind: "workflow", Task: "build the roadmap page", Output: "The director's final answer.",
			Workers: []workerRecord{{Leg: "claude", Stage: 1, Text: "Stage 1 built the page."}, {Leg: "codex", Stage: 2, Text: "Stage 2 fixed the brief."}}},
		{ID: "r3", At: now.Add(-90 * time.Minute), Task: "a digested round", Output: "Not needed: the run has a digest."},
		{ID: "r4", At: now.Add(-13*time.Minute - 10*time.Second), Task: "define the next items and address it, then summarize", Output: "The round before."},
	}
	reads := 0
	read := func(int) ([]runRecord, error) { reads++; return recs, nil }
	assert.Equal(t, []string{
		"I'll read the plan.The gap is closed. 12 tests pass.", // by time and by how the task opens
		"Stage 2 fixed the brief.",                             // inside a workflow, by the worker's leg
		"",                                                     // digested already
		"",                                                     // no record
		"",                                                     // another task in the same minute
		"The round before.",                                    // the closest record of a repeated task
	}, briefOutputs(brief, read))
	assert.Equal(t, 1, reads)

	assert.Equal(t, make([]string, 6), briefOutputs(brief, nil), "a brain built in a test reads no history")
	digested := captaincode.RoadmapBrief{RunList: brief.RunList[2:3]}
	assert.Equal(t, []string{""}, briefOutputs(digested, read))
	assert.Equal(t, 1, reads, "every run has a digest: the history is not read")
}

// A run outside a /repeat loop has no digest. The brief written after n runs
// digests the runs it shows, from their whole answers, and saves each digest:
// the board and the next brief say what the run did, not how it opened.
func TestBriefDigestsTheRunsOutsideALoop(t *testing.T) {
	repo := briefRepo(t, 5)
	board, err := captaincode.BuildRoadmap(t.Context(), repo, captaincode.RoadmapOptions{})
	require.NoError(t, err)
	runs := board.Brief.RunList // newest first
	require.Len(t, runs, 5)
	var recs []runRecord
	answer := func(stamp string) { // the run history holds this run's whole answer
		at, err := time.Parse(time.RFC3339, stamp)
		require.NoError(t, err)
		recs = append(recs, runRecord{ID: "r" + stamp, At: at, Task: "continue Q2", Output: "I'll look at Q2 first.\n\nQ2 answer of " + stamp})
	}
	answer(runs[0].At)
	answer(runs[2].At)
	history := func(int) ([]runRecord, error) { return recs, nil }

	off := teamBrain()
	off.briefs.on, off.briefs.history = true, history
	off.briefs.narrativeFn = func(string) string { return "" }
	off.roundSummaryFn = func(string) string { t.Error("no model call when the sentences are off"); return "" }
	t.Setenv("CAPTAIN_BRIEF_NARRATIVE", "0")
	off.writeBrief(repo, 5, "runs", false)
	require.Len(t, captaincode.LoadRoadmapBriefNotes(repo, 5), 1)
	assert.NotRegexp(t, `codex +did `, captaincode.LoadRoadmapBriefNotes(repo, 5)[0].Text)

	t.Setenv("CAPTAIN_BRIEF_NARRATIVE", "")
	b := teamBrain()
	b.briefs.on, b.briefs.history = true, history
	var prompts, inputs []string
	b.briefs.narrativeFn = func(prompt string) string { prompts = append(prompts, prompt); return "" }
	b.roundSummaryFn = func(input string) string {
		inputs = append(inputs, input)
		return "Built one more step of Q2.\nIts tests pass."
	}

	// A loop's own brief asks for no digest: its rounds have theirs.
	b.writeBrief(repo, 5, "loop", true)
	assert.Empty(t, inputs)
	require.Len(t, prompts, 1)
	assert.Contains(t, prompts[0], "final answer, shortened: I'll look at Q2 first. Q2 answer of "+runs[0].At)

	b.writeBrief(repo, 1, "runs", false)
	assert.Empty(t, inputs, "no run since the last brief: nothing is digested")
	// One second resolution: the run must end after the brief just saved.
	newest := time.Now().Add(2 * time.Second).Truncate(time.Second)
	_, err = captaincode.JournalRun(repo, captaincode.JournalEntry{At: newest, Kind: "worker", Repo: repo, Task: "continue Q2", Outcome: "ok", Summary: "I'll look at Q2 first."})
	require.NoError(t, err)
	answer(newest.Format(time.RFC3339))
	b.writeBrief(repo, 1, "runs", false)
	require.Len(t, inputs, 1, "the run of the brief has an answer in the history and no digest")
	assert.Contains(t, inputs[0], "Q2 answer of "+newest.Format(time.RFC3339))
	notes := captaincode.LoadRoadmapBriefNotes(repo, 5)
	require.Len(t, notes, 3)
	assert.Regexp(t, `did    Built one more step of Q2\. Its tests pass\.`, notes[0].Text)
	require.Len(t, prompts, 2)
	assert.Contains(t, prompts[1], "did (captain's digest): Built one more step of Q2. Its tests pass.")

	// The digest is saved: a later read of the board has it, at no cost.
	board, err = captaincode.BuildRoadmap(t.Context(), repo, captaincode.RoadmapOptions{})
	require.NoError(t, err)
	var did []string
	for _, r := range board.Brief.RunList {
		did = append(did, r.Did)
	}
	assert.Equal(t, []string{"Built one more step of Q2. Its tests pass.", "", "", "", "", ""}, did)
}

func TestLoopRoundDigestIsKept(t *testing.T) {
	repo := briefRepo(t, 2)
	board, err := captaincode.BuildRoadmap(t.Context(), repo, captaincode.RoadmapOptions{})
	require.NoError(t, err)
	last, err := time.Parse(time.RFC3339, board.Brief.RunList[0].At)
	require.NoError(t, err)
	from, to := last.Add(-5*time.Minute), last.Add(time.Second)

	quiet := teamBrain()
	quiet.keepRoundDigest(repo, from, to, "continue Q2", "A brain built in a test keeps nothing.")
	b := teamBrain()
	b.briefs.on = true
	b.keepRoundDigest(repo, from, to, "continue Q2", "(no output)")
	b.keepRoundDigest(repo, from, to, "continue Q2", "  ")
	board, err = captaincode.BuildRoadmap(t.Context(), repo, captaincode.RoadmapOptions{})
	require.NoError(t, err)
	assert.Empty(t, board.Brief.RunList[0].Did)

	b.keepRoundDigest(filepath.Join(repo, "docs"), from, to, "continue Q2", "Moved Q2 one step and ran its tests.")
	board, err = captaincode.BuildRoadmap(t.Context(), repo, captaincode.RoadmapOptions{})
	require.NoError(t, err)
	assert.Equal(t, "Moved Q2 one step and ran its tests.", board.Brief.RunList[0].Did)
	assert.Empty(t, board.Brief.RunList[1].Did, "the round's last run carries the digest")
	assert.Contains(t, board.Brief.Text, "did    Moved Q2 one step and ran its tests.")
}
