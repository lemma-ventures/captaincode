package main

// What a round knows of the rounds before it. A round replays the TUI
// conversation as it was when /repeat was typed, so without this a ten-round
// loop's round 7 saw none of rounds 1 to 6: a sibling repository's round on 9 Nov opened with
// "The work order has advanced beyond the pasted rounds" and rebuilt its
// picture from the repository. Each round now carries the latest rounds'
// final answers in full and a gist of every earlier one. A loop relaunched
// after a brain restart starts with the rounds the same prompt ran in the
// same folder within repeatCarryAge, read back from run history.

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

const (
	repeatCarryFull      = 2      // latest rounds carried with their final answer
	repeatCarryFinal     = 10_000 // chars of one carried final answer
	repeatCarryGists     = 12_000 // chars of all the earlier rounds' gists
	repeatCarryGist      = 400    // chars of one gist
	repeatCarryAge       = 7 * 24 * time.Hour
	repeatCarryPriorRuns = 12
)

// carriedRound is a finished round as the next rounds see it.
type carriedRound struct {
	label string // "round 4", or "earlier run, 8 Nov 14:02"
	gist  string // what it did, in a line or two
	final string // its final answer, bounded; dropped once it is not among the latest
}

// carryRound records a finished round for the next ones. Called under rmu.
func (th *repeatThread) carryRound(n int, gist, final, errText string) {
	if errText != "" {
		gist = "failed: " + promptPeek(errText)
		final = ""
	}
	if strings.TrimSpace(gist) == "" {
		gist = firstLine(final, "")
	}
	th.carried = append(th.carried, carriedRound{label: fmt.Sprintf("round %d", n), gist: gist, final: boundFinal(final)})
	for i := 0; i < len(th.carried)-repeatCarryFull; i++ {
		th.carried[i].final = ""
	}
}

// roundsSoFar is the block appended to a round's task; "" before the first.
// Called under rmu.
func (th *repeatThread) roundsSoFar() string {
	if len(th.carried) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n[captain] Earlier rounds of this loop. They ran after the conversation above was captured, so where they differ from it they are the current state. Build on them; check the repository before relying on any claim.")
	full := len(th.carried) - repeatCarryFull
	if full < 0 {
		full = 0
	}
	var gists []string
	for _, r := range th.carried[:full] {
		gists = append(gists, indentRecordLines(fmt.Sprintf("- %s: %s", r.label, captaincode.CutHead(oneLine(r.gist), repeatCarryGist))))
	}
	if len(gists) > 0 {
		kept, size := len(gists), 0
		for kept > 0 && size+len(gists[kept-1])+1 <= repeatCarryGists {
			size += len(gists[kept-1]) + 1
			kept--
		}
		b.WriteString("\n\nWhat each earlier round did:")
		if kept > 0 {
			fmt.Fprintf(&b, "\n- (%d older rounds left out)", kept)
		}
		b.WriteString("\n" + strings.Join(gists[kept:], "\n"))
	}
	b.WriteString("\n\nThe latest rounds, as they reported:")
	for _, r := range th.carried[full:] {
		text := r.final
		if strings.TrimSpace(text) == "" {
			text = r.gist
		}
		fmt.Fprintf(&b, "\n\n--- %s ---\n%s", r.label, indentRecordLines(strings.TrimSpace(text)))
	}
	return b.String()
}

// boundFinal keeps a final answer's head and its end, where a round says
// what it left open.
func boundFinal(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= repeatCarryFinal {
		return s
	}
	return captaincode.CutHead(s, repeatCarryFinal/4) + "\n…\n" + captaincode.CutTail(s, repeatCarryFinal*3/4)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// priorRounds reads back the rounds an earlier loop of this prompt ran in
// dir before since: a brain restart ends a loop, and the one relaunched
// after it would otherwise start blind.
func priorRounds(dir, task string, since time.Time) []carriedRound {
	want := stripLeadingDirectives(task)
	if want == "" || dir == "" {
		return nil
	}
	recs, err := readHistory(400)
	if err != nil {
		return nil
	}
	dir = filepath.Clean(dir)
	var hits []runRecord
	for _, r := range recs {
		if r.Error != "" || strings.TrimSpace(r.Output) == "" || !r.At.Before(since) || since.Sub(r.At) > repeatCarryAge {
			continue
		}
		if filepath.Clean(r.Dir) != dir || !strings.HasPrefix(strings.TrimSpace(r.Task), want) {
			continue
		}
		hits = append(hits, r)
		if len(hits) >= repeatCarryPriorRuns {
			break
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].At.Before(hits[j].At) })
	out := make([]carriedRound, 0, len(hits))
	for i, r := range hits {
		c := carriedRound{label: "earlier run, " + r.At.Local().Format("2 Jan 15:04"), gist: lastParagraph(r.Output)}
		if i >= len(hits)-repeatCarryFull {
			c.final = boundFinal(r.Output)
		}
		out = append(out, c)
	}
	return out
}

// lastParagraph is the gist of a recorded answer that has no digest: a
// round closes on what it changed and what is left.
func lastParagraph(s string) string {
	parts := strings.Split(strings.TrimSpace(s), "\n\n")
	for i := len(parts) - 1; i >= 0; i-- {
		if p := strings.TrimSpace(parts[i]); p != "" {
			return p
		}
	}
	return ""
}
