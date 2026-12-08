package main

import (
	"strings"
	"testing"
	"time"
)

// Round 4 of a loop is told what rounds 1 to 3 did: the latest two in full,
// the first as its gist (a sibling repository, 9 Nov: "the work order has advanced beyond
// the pasted rounds").
func TestRoundTaskCarriesEarlierRounds(t *testing.T) {
	th := &repeatThread{task: "/frontier define the next items and address them"}
	if got := th.roundTask(""); strings.Contains(got, "Earlier rounds of this loop") {
		t.Fatalf("round 1 has no earlier rounds to carry:\n%s", got)
	}
	th.carryRound(1, "Added the CPU hash check.", "FINAL ONE: long report", "")
	th.carryRound(2, "Wrote the cancellation test.", "FINAL TWO: tests added, H100 still unavailable", "")
	th.carryRound(3, "", "", "worker exited 1")
	got := th.roundTask("")
	for _, want := range []string{
		"  - round 1: Added the CPU hash check.",
		"--- round 2 ---\n  FINAL TWO: tests added, H100 still unavailable",
		"--- round 3 ---\n  failed: worker exited 1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("round task lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "FINAL ONE") {
		t.Errorf("round 1 is no longer among the latest: its gist is carried, not its report:\n%s", got)
	}
	if !strings.HasPrefix(got, th.task+roundContract) {
		t.Errorf("the prompt and the round contract come first:\n%s", got)
	}
}

func TestRoundsSoFarBoundsTheGists(t *testing.T) {
	th := &repeatThread{}
	for i := 1; i <= 100; i++ {
		th.carryRound(i, strings.Repeat("did things ", 60), strings.Repeat("x", 50_000), "")
	}
	got := th.roundsSoFar()
	if n := len(got); n > repeatCarryGists+2*(repeatCarryFinal+200)+1_000 {
		t.Fatalf("carried block is %d chars", n)
	}
	if !strings.Contains(got, "older rounds left out") || !strings.Contains(got, "- round 98:") || !strings.Contains(got, "--- round 100 ---") {
		t.Fatalf("the newest gists and reports stay, the oldest are counted:\n%s", got[:600])
	}
}

// A loop relaunched after a brain restart starts with the rounds the same
// prompt ran in the same folder.
func TestPriorRoundsReadBackRunHistory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	task := "/codex-cli define what should be the next items to work on based on previous rounds"
	plain := stripLeadingDirectives(task)
	now := time.Now()
	recordRunHistory(runRecord{ID: "a", At: now.Add(-3 * time.Hour), Task: plain + roundContract, Dir: dir, Output: "Orienting.\n\nRound A changed the decoder."})
	recordRunHistory(runRecord{ID: "b", At: now.Add(-2 * time.Hour), Task: plain + roundContract, Dir: dir, Output: "Round B report."})
	recordRunHistory(runRecord{ID: "c", At: now.Add(-time.Hour), Task: plain + roundContract, Dir: dir, Output: "Round C report."})
	recordRunHistory(runRecord{ID: "d", At: now.Add(-time.Hour), Task: plain, Dir: t.TempDir(), Output: "another folder"})
	recordRunHistory(runRecord{ID: "e", At: now.Add(-time.Hour), Task: "something else", Dir: dir, Output: "another prompt"})
	recordRunHistory(runRecord{ID: "f", At: now.Add(-30 * time.Minute), Task: plain, Dir: dir, Error: "boom"})
	recordRunHistory(runRecord{ID: "g", At: now.Add(-10 * 24 * time.Hour), Task: plain, Dir: dir, Output: "too old"})

	got := priorRounds(dir, task, now)
	if len(got) != 3 {
		t.Fatalf("want rounds A, B, C; got %+v", got)
	}
	if got[0].gist != "Round A changed the decoder." || got[0].final != "" {
		t.Errorf("the oldest carries its closing paragraph only: %+v", got[0])
	}
	if got[2].final != "Round C report." || !strings.HasPrefix(got[2].label, "earlier run, ") {
		t.Errorf("the newest carries its report: %+v", got[2])
	}
	th := &repeatThread{task: task, carried: got}
	th.carryRound(1, "Round 1 of the new loop.", "R1", "")
	if s := th.roundsSoFar(); !strings.Contains(s, "Round A changed the decoder.") || !strings.Contains(s, "--- round 1 ---\n  R1") {
		t.Errorf("the earlier run and the new loop's rounds read as one sequence:\n%s", s)
	}
}
