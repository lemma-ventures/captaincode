package main

// Each /repeat round starts from the roadmap brief (ROADMAP P8 step 3,
// decision dq-261129-039681, 29 November 2026).
//
// Before, each round read the whole plan to choose its next step, and nothing
// checked that a loop still worked on the roadmap: about 120 rounds of one
// loop went to a hardening sweep while every roadmap item waited for the
// user. Now the brain reads the board before each round:
//
//   - the round's prompt carries a short brief: the on-going items, the items
//     ready to start, what waits for the user, and the signs of drift;
//   - when every open item waits for the user, is blocked or is only
//     proposed, the loop stops before the round and says why. The next
//     /repeat in that repository runs anyway: the user has read the reason.
//
// The brief is the board's: this file only words it for a worker. It starts
// no worker and makes no model call. A board that cannot be read gives no
// brief and no stop, so the loop runs as it did before.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

const (
	// repeatBriefLines caps each list of the round's brief.
	repeatBriefLines = 6
	// repeatBriefRunes caps one item line: a status cell can run to pages.
	repeatBriefRunes = 140
	// repeatBriefStopIDs caps the IDs that a stop reason names per list.
	repeatBriefStopIDs = 6
)

// roundBrief is what the roadmap says to the next round of a loop.
type roundBrief struct {
	root string // the repository: the key of the override (brain.briefStops)
	text string // appended to the round's task; "" when there is no roadmap
	stop string // why the loop must not start the round; "" to go on
}

// repeatBrief reads the roadmap of the repository that holds dir for the
// next round. The briefs must be on (the running brain, CAPTAIN_BRIEF_EVERY
// not 0).
func (b *brain) repeatBrief(dir string) roundBrief {
	if !b.briefs.on || briefEvery() <= 0 || dir == "" {
		return roundBrief{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), briefBuildTime)
	defer cancel()
	// No landing check: it reads the repositories beside this one, and the
	// round needs the items, not what is pushed.
	board, err := captaincode.BuildRoadmap(ctx, dir, captaincode.RoadmapOptions{NoLanding: true})
	if err != nil {
		fmt.Printf("captain brain: no roadmap brief for the next round in %s: %v\n", dir, err)
		return roundBrief{}
	}
	if len(board.Items) == 0 || board.Brief == nil {
		return roundBrief{}
	}
	rb := roundBrief{root: repeatBriefKey(dir), text: formatRoundBrief(board)}
	if board.Brief.WaitsForYou() {
		rb.stop = briefStopReason(*board.Brief)
	}
	return rb
}

// repeatBriefKey names the repository that holds dir, so a /repeat typed in
// another folder of the same repository finds the stop.
func repeatBriefKey(dir string) string {
	if root := captaincode.GitRoot(dir); root != "" {
		return filepath.Clean(root)
	}
	return filepath.Clean(dir)
}

// briefOverride reports whether a /repeat that starts in dir overrides the
// brief stop: an earlier loop in its repository stopped on the brief. The
// override is used once. Called without rmu.
func (b *brain) briefOverride(dir string) bool {
	if !b.briefs.on || dir == "" {
		return false
	}
	key := repeatBriefKey(dir)
	b.rmu.Lock()
	defer b.rmu.Unlock()
	if !b.briefStops[key] {
		return false
	}
	delete(b.briefStops, key)
	return true
}

// noteBriefStop records that a loop in root stopped on the brief. Called
// under rmu.
func (b *brain) noteBriefStop(root string) {
	if root == "" {
		return
	}
	if b.briefStops == nil {
		b.briefStops = map[string]bool{}
	}
	b.briefStops[root] = true
}

// formatRoundBrief words the board's brief for a worker.
func formatRoundBrief(board captaincode.RoadmapBoard) string {
	brief := *board.Brief
	var docs []string
	for _, d := range board.Docs {
		if d.Items > 0 {
			docs = append(docs, d.Path)
		}
	}
	var s strings.Builder
	fmt.Fprintf(&s, "\n\n[captain] Roadmap brief for this repository (%s). When this task is roadmap work, start from it, not from the whole plan: take an on-going item, else the first item ready to start, and read only that item's part of the plan. Do not build an item that waits for the user or is only proposed. Name the item's ID in your answer.\n",
		strings.Join(docs, ", "))
	roundBriefList(&s, "On-going", brief.Target)
	roundBriefList(&s, "Ready to start", brief.Next)
	roundBriefList(&s, "Waits for the user", brief.NeedsYou)
	roundBriefList(&s, "Only proposed, waits for the user's go", brief.Proposed)
	for _, f := range brief.Flags {
		s.WriteString("Look at this: " + f.Text + "\n")
	}
	return strings.TrimRight(s.String(), "\n")
}

func roundBriefList(s *strings.Builder, label string, lines []captaincode.RoadmapLine) {
	if len(lines) == 0 {
		return
	}
	s.WriteString(label + ":\n")
	for i, l := range lines {
		if i == repeatBriefLines {
			fmt.Fprintf(s, "- and %d more (`captain roadmap` lists them)\n", len(lines)-i)
			break
		}
		line := strings.TrimSpace(l.ID + " " + l.Title)
		if l.Note != "" {
			line += " (" + l.Note + ")"
		}
		s.WriteString("- " + clipRunes(strings.Join(strings.Fields(line), " "), repeatBriefRunes) + "\n")
	}
}

// briefStopReason says why a loop stopped on the brief, and how to go on.
func briefStopReason(brief captaincode.RoadmapBrief) string {
	var parts []string
	if ids := briefIDs(brief.NeedsYou); ids != "" {
		parts = append(parts, "waits for you: "+ids)
	}
	if ids := briefIDs(brief.Proposed); ids != "" {
		parts = append(parts, "only proposed: "+ids)
	}
	return "nothing on the roadmap to build: every open item waits for you, is blocked or is only proposed (" +
		strings.Join(parts, "; ") + "). `/roadmap` shows the brief. Type the /repeat again to run it anyway"
}

func briefIDs(lines []captaincode.RoadmapLine) string {
	var ids []string
	for i, l := range lines {
		if i == repeatBriefStopIDs {
			ids = append(ids, fmt.Sprintf("%d more", len(lines)-i))
			break
		}
		id := l.ID
		if id == "" {
			id = clipRunes(l.Title, 40)
		}
		ids = append(ids, id)
	}
	return strings.Join(ids, ", ")
}

// clipRunes cuts s to n runes, with an ellipsis when it cut.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
