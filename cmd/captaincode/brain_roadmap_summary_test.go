package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const summaryAnswer = "## Big picture\nThe project routes work to models.\n\n" +
	"## Done recently\nQ2 step e is built.\n\n" +
	"## Next\nQ3 waits for the owner.\n\n" +
	"## Threads\n- Routing: picks a leg.\n\n" +
	"## Cards\n### Q2\nAbout: The second item.\nThread: Routing\n- needs Q3: the owner answers first\n"

// summaryBrain is a brain whose summaries come from a stub model. calls
// counts the model calls.
func summaryBrain(answer string) (*brain, *int) {
	b := teamBrain()
	b.briefs.on = true
	b.briefs.narrativeFn = func(string) string { return "" }
	calls := 0
	var mu sync.Mutex
	b.summaries.writeFn = func(string) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return answer, nil
	}
	b.summaries.leaksFn = func(string, string) []string { return nil }
	return b, &calls
}

func TestSummaryIsWrittenAfterEnoughRuns(t *testing.T) {
	t.Setenv("CAPTAIN_SUMMARY_EVERY", "6")
	repo := briefRepo(t, 5)
	b, calls := summaryBrain(summaryAnswer)

	b.afterRun(repo)
	b.summaries.wg.Wait()
	assert.Equal(t, 0, *calls, "five runs: the sixth makes the summary due")
	_, _, ok := captaincode.ReadRoadmapSummary(repo)
	assert.False(t, ok)

	_, err := captaincode.JournalRun(repo, captaincode.JournalEntry{At: time.Now(), Kind: "worker", Repo: repo, Task: "continue Q2", Outcome: "ok", Summary: "Q2 step f is built."})
	require.NoError(t, err)
	b.afterRun(filepath.Join(repo, "docs"))
	b.summaries.wg.Wait()
	require.Equal(t, 1, *calls)
	text, _, ok := captaincode.ReadRoadmapSummary(repo)
	require.True(t, ok, "a repository with a roadmap and no summary gets its first one")
	s := captaincode.ParseRoadmapSummary(text)
	assert.Equal(t, time.Now().Format("2006-01-02"), s.Updated)
	assert.Equal(t, []string{"Q3 waits for the owner."}, s.Next)
	require.Len(t, s.Cards, 1)
	assert.Equal(t, "Routing", s.Cards[0].Thread)

	b.afterRun(repo)
	b.summaries.wg.Wait()
	assert.Equal(t, 1, *calls, "no run since the summary changed: no second call")
}

func TestSummaryThatFailsIsNotRetriedOnEveryTurn(t *testing.T) {
	t.Setenv("CAPTAIN_SUMMARY_EVERY", "1")
	repo := briefRepo(t, 1)
	b, calls := summaryBrain("I cannot help with that.")

	b.afterRun(repo)
	b.summaries.wg.Wait()
	require.Equal(t, 1, *calls)
	_, _, ok := captaincode.ReadRoadmapSummary(repo)
	require.False(t, ok, "the answer was no summary")

	_, err := captaincode.JournalRun(repo, captaincode.JournalEntry{At: time.Now(), Kind: "worker", Repo: repo, Task: "continue Q2", Outcome: "ok"})
	require.NoError(t, err)
	b.afterRun(repo)
	b.summaries.wg.Wait()
	assert.Equal(t, 1, *calls, "still due, but tried less than 30 minutes ago")

	b.summaries.mu.Lock()
	b.summaries.tried[repo] = time.Now().Add(-summaryRetryAfter - time.Minute)
	b.summaries.mu.Unlock()
	b.afterRun(repo)
	b.summaries.wg.Wait()
	assert.Equal(t, 2, *calls, "tried again after the wait")
}

func TestSummarySwitches(t *testing.T) {
	repo := briefRepo(t, 2)
	b, calls := summaryBrain(summaryAnswer)

	t.Setenv("CAPTAIN_SUMMARY_EVERY", "0")
	assert.Equal(t, 0, summaryEvery())
	b.afterRun(repo)
	b.summaries.wg.Wait()
	assert.Equal(t, 0, *calls, "0 turns the refresh off")

	t.Setenv("CAPTAIN_SUMMARY_EVERY", "nonsense")
	assert.Equal(t, summaryEveryDefault, summaryEvery())

	// The brief is off: the summary still keeps up.
	t.Setenv("CAPTAIN_SUMMARY_EVERY", "1")
	t.Setenv("CAPTAIN_BRIEF_EVERY", "0")
	b.afterRun(repo)
	b.summaries.wg.Wait()
	assert.Equal(t, 1, *calls)
	_, _, ok := captaincode.ReadRoadmapSummary(repo)
	assert.True(t, ok)

	// A brain built in a test reads no repository.
	idle, idleCalls := summaryBrain(summaryAnswer)
	idle.briefs.on = false
	_, err := captaincode.JournalRun(repo, captaincode.JournalEntry{At: time.Now().Add(time.Second), Kind: "worker", Repo: repo, Task: "continue Q2", Outcome: "ok"})
	require.NoError(t, err)
	idle.afterRun(repo)
	idle.summaries.wg.Wait()
	assert.Equal(t, 0, *idleCalls)
}

func TestSummaryIsNotWrittenWhenItLeaksOrIsNoSummary(t *testing.T) {
	repo := briefRepo(t, 1)
	board, err := captaincode.BuildRoadmap(t.Context(), repo, captaincode.RoadmapOptions{Runs: 1})
	require.NoError(t, err)

	b, _ := summaryBrain(summaryAnswer)
	b.summaries.leaksFn = func(string, string) []string { return []string{"a private project"} }
	_, err = b.writeSummary(board, false)
	assert.ErrorContains(t, err, "private name")
	_, _, ok := captaincode.ReadRoadmapSummary(repo)
	assert.False(t, ok, "a summary that would leak is not written")

	b, _ = summaryBrain("I cannot help with that.")
	_, err = b.writeSummary(board, false)
	assert.ErrorContains(t, err, "not a summary")
	_, _, ok = captaincode.ReadRoadmapSummary(repo)
	assert.False(t, ok)

	b.summaries.writeFn = func(string) (string, error) { return "", errors.New("leg down") }
	_, err = b.writeSummary(board, false)
	assert.ErrorContains(t, err, "leg down")
}

func TestRoadmapSummaryCommandAsksTheBrain(t *testing.T) {
	repo := briefRepo(t, 1)
	b, calls := summaryBrain(summaryAnswer)
	srv := httptest.NewServer(http.HandlerFunc(b.roadmapSummaryHTTP))
	defer srv.Close()
	t.Setenv("CAPTAIN_BRAIN_URL", srv.URL)
	path := filepath.Join(repo, ".captaincode", "roadmap-summary.md")

	var out bytes.Buffer
	require.NoError(t, runRoadmap([]string{"--cwd", filepath.Join(repo, "docs"), "--summary"}, &out))
	assert.Contains(t, out.String(), "captain: wrote "+path+" on ")
	assert.Contains(t, out.String(), "1 cards, 1 of them written now")
	assert.Contains(t, out.String(), "not committed")

	out.Reset()
	require.NoError(t, runRoadmap([]string{"--cwd", repo, "--summary"}, &out))
	assert.Contains(t, out.String(), "captain: updated "+path, "an explicit request runs whatever the count")
	assert.Equal(t, 2, *calls)

	assert.ErrorContains(t, runRoadmap([]string{"--cwd", repo, "--fresh"}, &out), "--fresh goes with --summary")

	bare := t.TempDir()
	require.NoError(t, exec.Command("git", "-C", bare, "init", "-q").Run())
	assert.ErrorContains(t, runRoadmap([]string{"--cwd", bare, "--summary"}, &out), "no roadmap here")
	assert.ErrorContains(t, runRoadmap([]string{"--cwd", t.TempDir(), "--summary"}, &out), "not in a git repository")

	rec := httptest.NewRecorder()
	b.roadmapSummaryHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/roadmap/summary", nil))
	assert.Equal(t, 405, rec.Code)
	rec = httptest.NewRecorder()
	b.roadmapSummaryHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/roadmap/summary", bytes.NewBufferString(`{"cwd":"relative/dir"}`)))
	assert.Equal(t, 400, rec.Code)

	// No brain, or one older than the route: the command writes it itself.
	here := 0
	summaryHereFn = func(string) (string, error) { here++; return summaryAnswer, nil }
	t.Cleanup(func() { summaryHereFn = nil })
	t.Setenv("CAPTAIN_BRAIN_URL", "http://127.0.0.1:1")
	out.Reset()
	require.NoError(t, runRoadmap([]string{"--cwd", repo, "--summary"}, &out))
	assert.Contains(t, out.String(), "writing it here; the model call is not on the ledger")
	assert.Contains(t, out.String(), "captain: updated "+path)
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	t.Setenv("CAPTAIN_BRAIN_URL", old.URL)
	require.NoError(t, runRoadmap([]string{"--cwd", repo, "--summary"}, &out))
	assert.Equal(t, 2, here)
	assert.Equal(t, 2, *calls, "the brain was not asked")
	assert.ErrorContains(t, runRoadmap([]string{"--cwd", bare, "--summary"}, &out), "no roadmap here")
}
