package main

// ROADMAP P8 step 3 (decision dq-261129-039681): each /repeat round starts
// from the roadmap brief, and a loop stops when every open item waits for
// the user, is blocked or is only proposed. A new /repeat overrides the stop.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Q2 is on-going and Q5 is ready to start: a loop has work to do.
const repeatBuildableRows = "| Q1 | First item | done |\n| Q2 | Second item | in progress |\n" +
	"| Q3 | Third item | needs you |\n| Q4 | Fourth item | proposed |\n| Q5 | Fifth item | queued |\n"

// Every open item waits for the user or is only proposed.
const repeatWaitingRows = "| Q1 | First item | done |\n| Q3 | Third item | needs you |\n| Q4 | Fourth item | proposed |\n"

// repeatBriefRepo is a repository whose roadmap holds rows.
func repeatBriefRepo(t *testing.T, rows string) string {
	t.Helper()
	repo := roadmapCmdRepo(t)
	text := "| ID | Item | Status |\n|---|---|---|\n" + rows
	require.NoError(t, os.WriteFile(filepath.Join(repo, "docs", "ROADMAP.md"), []byte(text), 0o644))
	real, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	return real
}

// briefBrain is a test brain with the roadmap briefs on, as the running
// brain has them, and no model calls.
func briefBrain() *brain {
	b := teamBrain()
	b.briefs.on = true
	b.briefs.narrativeFn = func(string) string { return "" }
	b.roundSummaryFn = func(text string) string { return text }
	return b
}

// countRounds stubs each round: it counts the round, keeps its prompt and
// answers with distinct work, so the no-progress guard stays out of the way.
func countRounds(b *brain) (rounds func() int, prompts func() []string) {
	var mu sync.Mutex
	var seen []string
	b.chatFn = func(w *captureWriter, req oaiChatReq) {
		mu.Lock()
		seen = append(seen, lastUserRaw(req.Messages))
		n := len(seen)
		mu.Unlock()
		fmt.Fprint(w, roundWork[(n-1)%len(roundWork)])
	}
	rounds = func() int { mu.Lock(); defer mu.Unlock(); return len(seen) }
	prompts = func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
	return rounds, prompts
}

// loopReq is the request that started a loop in repo: its last user turn is
// what each round's task replaces.
func loopReq(repo string) oaiChatReq {
	return oaiChatReq{Model: "free", ws: captaincode.Workspace{Dir: repo},
		Messages: []oaiMessage{{Role: "user", Content: jsonString("/repeat 2 continue the roadmap")}}}
}

func waitLoopEnd(t *testing.T, b *brain, th *repeatThread) {
	t.Helper()
	require.Eventually(t, func() bool {
		b.rmu.Lock()
		defer b.rmu.Unlock()
		return th.finished
	}, 30*time.Second, 20*time.Millisecond)
}

func TestRepeatRoundStartsFromTheBrief(t *testing.T) {
	repo := repeatBriefRepo(t, repeatBuildableRows)
	b := briefBrain()
	rounds, prompts := countRounds(b)
	th := &repeatThread{id: "rp_brief", dir: repo, task: "continue the roadmap", target: 2}

	b.runRepeat(context.Background(), th, loopReq(repo))

	require.Equal(t, 2, rounds(), "a roadmap with work to build does not stop the loop")
	assert.Empty(t, th.stopReason)
	for _, p := range prompts() {
		assert.True(t, strings.HasPrefix(p, "continue the roadmap"), "the task comes first")
		assert.Contains(t, p, "[captain] Roadmap brief for this repository (docs/ROADMAP.md)")
		assert.Contains(t, p, "On-going:\n- Q2 Second item")
		assert.Contains(t, p, "Ready to start:\n- Q5 Fifth item")
		assert.Contains(t, p, "Waits for the user:\n- Q3 Third item")
		assert.Contains(t, p, "Only proposed, waits for the user's go:\n- Q4 Fourth item")
		assert.Contains(t, p, "Do not build an item that waits for the user or is only proposed.")
	}
}

func TestRepeatStopsWhenEveryOpenItemWaitsForTheUser(t *testing.T) {
	repo := repeatBriefRepo(t, repeatWaitingRows)
	b := briefBrain()
	rounds, _ := countRounds(b)
	budget := &runBudget{left: 5, total: 5}
	th := &repeatThread{id: "rp_wait", dir: repo, task: "continue the roadmap", target: 3, budget: budget}
	b.repeatState()[th.id] = th

	b.runRepeat(context.Background(), th, loopReq(repo))

	assert.Zero(t, rounds(), "no round starts when the roadmap has nothing to build")
	assert.True(t, th.finished)
	assert.Equal(t, 5, budget.left, "the stop spends no turn of the run budget")
	for _, want := range []string{
		"nothing on the roadmap to build",
		"every open item waits for you, is blocked or is only proposed",
		"waits for you: Q3", "only proposed: Q4",
		"Type the /repeat again to run it anyway",
	} {
		assert.Contains(t, th.stopReason, want)
	}
	assert.Contains(t, b.repeatStatus(repo), "stopped: nothing on the roadmap to build", "the status says why the loop ended")
}

func TestANewRepeatOverridesTheBriefStop(t *testing.T) {
	repo := repeatBriefRepo(t, repeatWaitingRows)
	b := briefBrain()
	rounds, prompts := countRounds(b)
	req := loopReq(repo)

	first := b.startRepeat(req, "continue the roadmap", 2, nil)
	waitLoopEnd(t, b, first)
	require.Zero(t, rounds())
	require.Contains(t, first.stopReason, "nothing on the roadmap to build")

	second := b.startRepeat(req, "continue the roadmap", 2, nil)
	waitLoopEnd(t, b, second)
	assert.Equal(t, 2, rounds(), "the /repeat typed after the stop runs its rounds")
	assert.Empty(t, second.stopReason)
	assert.Contains(t, prompts()[0], "Waits for the user:\n- Q3 Third item", "its rounds still read the brief")

	third := b.startRepeat(req, "continue the roadmap", 2, nil)
	waitLoopEnd(t, b, third)
	assert.Equal(t, 2, rounds(), "the override is used once: the next loop stops again")
	assert.Contains(t, third.stopReason, "nothing on the roadmap to build")
}

func TestRepeatBriefNeedsARoadmapAndTheBriefsOn(t *testing.T) {
	repo := repeatBriefRepo(t, repeatWaitingRows)
	b := briefBrain()
	assert.Empty(t, b.repeatBrief(t.TempDir()), "a folder with no roadmap: no brief and no stop")

	off := teamBrain() // a brain with the briefs off, as every other test brain
	assert.Empty(t, off.repeatBrief(repo))

	t.Setenv("CAPTAIN_BRIEF_EVERY", "0")
	assert.Empty(t, b.repeatBrief(repo), "CAPTAIN_BRIEF_EVERY=0 turns the round brief and the stop off")
	rounds, prompts := countRounds(b)
	th := &repeatThread{id: "rp_off", dir: repo, task: "continue the roadmap", target: 1}
	b.runRepeat(context.Background(), th, loopReq(repo))
	assert.Equal(t, 1, rounds())
	assert.True(t, strings.HasPrefix(prompts()[0], "continue the roadmap"))
	assert.NotContains(t, prompts()[0], "Roadmap brief")
}
