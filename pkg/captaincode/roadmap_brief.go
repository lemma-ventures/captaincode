package captaincode

// The roadmap brief (ROADMAP build queue, P8): what the roadmap targets
// now, what the last n runs did to it, and what waits for the user. It is
// computed from the board, with no model call, so it costs nothing and it
// cannot drift from the records it reads.
//
// The brief also says when the runs and the roadmap part ways: runs that
// move no item, runs that name no item, runs that all change one folder.
// A loop can spend a day on work the roadmap does not ask for, and each
// round's own summary will not show it.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// RoadmapBriefRuns is the number of runs a brief covers by default.
const RoadmapBriefRuns = 10

// BriefsDirEnv overrides the folder that holds saved briefs (tests).
const BriefsDirEnv = "CAPTAIN_BRIEFS_DIR"

const (
	roadmapBriefKeep     = 200 // saved briefs per repository, at most
	roadmapBriefTrimTo   = 120
	roadmapBriefLines    = 6 // target, next and needs-you lines shown
	roadmapBriefRunLines = 6 // runs listed under "What the runs did"
	roadmapRunLineRunes  = 140
	roadmapAnswerRunes   = 1800 // one run's final answer in the narrative prompt
	roadmapStaleDays     = 14
	roadmapDriftMinRuns  = 5
	roadmapNarrativeMax  = 900
	roadmapBriefFileSize = 8 << 20
)

// RoadmapLine is one item named in a brief.
type RoadmapLine struct {
	Key   string `json:"key,omitempty"`
	ID    string `json:"id,omitempty"`
	Title string `json:"title"`
	Note  string `json:"note,omitempty"`
}

// RoadmapMoved is one column change inside the brief's window.
type RoadmapMoved struct {
	Key       string        `json:"key"`
	ID        string        `json:"id,omitempty"`
	Title     string        `json:"title"`
	From      RoadmapColumn `json:"from,omitempty"`
	To        RoadmapColumn `json:"to"`
	At        string        `json:"at"`
	Committed bool          `json:"committed"`
}

// RoadmapWorked counts the runs that named one item.
type RoadmapWorked struct {
	Key   string `json:"key"`
	ID    string `json:"id,omitempty"`
	Title string `json:"title"`
	Runs  int    `json:"runs"`
}

// RoadmapAreaCount counts the runs that changed files in one folder.
type RoadmapAreaCount struct {
	Area string `json:"area"`
	Runs int    `json:"runs"`
}

// RoadmapTally sums the runs of a brief.
type RoadmapTally struct {
	OK      int     `json:"ok"`
	Partial int     `json:"partial"`
	Failed  int     `json:"failed"`
	Minutes float64 `json:"minutes"`
	CostUSD float64 `json:"cost_usd,omitempty"`
}

// RoadmapFlag is one thing the reader should look at.
type RoadmapFlag struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// RoadmapBrief is the brief of one board.
type RoadmapBrief struct {
	At        string             `json:"at"`
	Repo      string             `json:"repo"`
	Runs      int                `json:"runs"`
	From      string             `json:"from,omitempty"`
	To        string             `json:"to,omitempty"`
	Headline  string             `json:"headline"`
	Target    []RoadmapLine      `json:"target"`
	Tally     RoadmapTally       `json:"tally"`
	Moved     []RoadmapMoved     `json:"moved"`
	Worked    []RoadmapWorked    `json:"worked"`
	Unlinked  int                `json:"unlinked"` // runs that name no item
	Surveys   int                `json:"surveys"`  // runs that report on the roadmap
	Areas     []RoadmapAreaCount `json:"areas"`
	NeedsYou  []RoadmapLine      `json:"needs_you"`
	Next      []RoadmapLine      `json:"next"`
	Proposed  []RoadmapLine      `json:"proposed"` // ideas that wait for a go
	Flags     []RoadmapFlag      `json:"flags"`
	RunList   []RoadmapRun       `json:"run_list"`
	Landing   []RoadmapLanding   `json:"landing,omitempty"` // what is built and not committed or pushed
	Narrative string             `json:"narrative,omitempty"`
	Text      string             `json:"text"`

	counts map[RoadmapColumn]int
}

// BuildRoadmapBrief writes the brief for the last n runs of a board.
func BuildRoadmapBrief(board RoadmapBoard, n int, now time.Time) RoadmapBrief {
	if n <= 0 {
		n = RoadmapBriefRuns
	}
	brief := RoadmapBrief{At: now.Format(time.RFC3339), Repo: board.Repo, counts: board.Counts}
	runs := board.runs
	if len(runs) > n {
		runs = runs[len(runs)-n:]
	}
	brief.Runs = len(runs)
	from := now.AddDate(0, 0, -7)
	if len(runs) > 0 {
		first, _ := time.Parse(time.RFC3339, runs[0].At)
		from = first.Add(-time.Duration(runs[0].Minutes * float64(time.Minute)))
		brief.From, brief.To = from.Format(time.RFC3339), runs[len(runs)-1].At
	}
	byKey := map[string]RoadmapItem{}
	for _, it := range board.Items {
		byKey[it.Key] = it
	}

	for _, it := range board.Items {
		if it.Column == RoadmapOngoing {
			brief.Target = append(brief.Target, RoadmapLine{Key: it.Key, ID: it.ID, Title: it.Title, Note: roadmapSinceNote("on-going", it.Since)})
		}
	}

	worked := map[string]int{}
	areas := map[string]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		brief.RunList = append(brief.RunList, run)
		switch run.Outcome {
		case "ok":
			brief.Tally.OK++
		case "partial":
			brief.Tally.Partial++
		default:
			brief.Tally.Failed++
		}
		brief.Tally.Minutes += run.Minutes
		brief.Tally.CostUSD += run.CostUSD
		switch {
		case run.Survey:
			brief.Surveys++
		case len(run.Items) == 0:
			brief.Unlinked++
		}
		for _, key := range run.Items {
			worked[key]++
		}
		for _, a := range run.Areas {
			areas[a]++
		}
	}
	for key, count := range worked {
		it := byKey[key]
		brief.Worked = append(brief.Worked, RoadmapWorked{Key: key, ID: it.ID, Title: it.Title, Runs: count})
	}
	sort.Slice(brief.Worked, func(i, j int) bool {
		if brief.Worked[i].Runs != brief.Worked[j].Runs {
			return brief.Worked[i].Runs > brief.Worked[j].Runs
		}
		return brief.Worked[i].Key < brief.Worked[j].Key
	})
	for area, count := range areas {
		brief.Areas = append(brief.Areas, RoadmapAreaCount{Area: area, Runs: count})
	}
	sort.Slice(brief.Areas, func(i, j int) bool {
		if brief.Areas[i].Runs != brief.Areas[j].Runs {
			return brief.Areas[i].Runs > brief.Areas[j].Runs
		}
		return brief.Areas[i].Area < brief.Areas[j].Area
	})

	for _, it := range board.Items {
		for _, m := range it.Moves {
			at, err := time.Parse(time.RFC3339, m.At)
			if err != nil || at.Before(from) || m.From == "" {
				continue
			}
			brief.Moved = append(brief.Moved, RoadmapMoved{Key: it.Key, ID: it.ID, Title: it.Title, From: m.From, To: m.To, At: m.At, Committed: m.Commit != ""})
		}
	}
	sort.Slice(brief.Moved, func(i, j int) bool { return brief.Moved[i].At < brief.Moved[j].At })

	named := map[string]bool{}
	for _, it := range board.Items {
		if it.Column != RoadmapReview {
			continue
		}
		note := it.Status
		if len(it.Decisions) > 0 {
			note = "open decision " + it.Decisions[0].ID
			for _, d := range it.Decisions {
				named[d.ID] = true
			}
		}
		brief.NeedsYou = append(brief.NeedsYou, RoadmapLine{Key: it.Key, ID: it.ID, Title: it.Title, Note: note})
	}
	for _, d := range board.decisions {
		if !named[d.ID] {
			brief.NeedsYou = append(brief.NeedsYou, RoadmapLine{ID: d.ID, Title: roadmapClip(oneLine(d.Title), 160), Note: "open decision"})
		}
	}

	buildable := 0
	var next, later []RoadmapLine
	for _, it := range board.Items {
		if it.Column == RoadmapOngoing {
			buildable++
		}
		if it.Column != RoadmapBacklog || it.Blocked != "" {
			continue
		}
		if it.Proposed {
			brief.Proposed = append(brief.Proposed, RoadmapLine{Key: it.Key, ID: it.ID, Title: it.Title, Note: it.Status})
			continue
		}
		waits := ""
		for _, dep := range it.Refs.Depends {
			if d, ok := byKey[dep]; ok && d.Column != RoadmapCompleted && d.Column != RoadmapDone {
				waits = dep
				break
			}
		}
		if waits != "" {
			continue
		}
		buildable++
		line := RoadmapLine{Key: it.Key, ID: it.ID, Title: it.Title, Note: it.Status}
		if it.Next {
			next = append(next, line)
		} else {
			later = append(later, line)
		}
	}
	brief.Next = append(next, later...)

	brief.Flags = roadmapFlags(board, brief, runs, buildable, now)
	brief.Headline = roadmapHeadline(brief)
	brief.Text = brief.Render()
	return brief
}

// roadmapNothingLeft is why a /repeat loop stops. buildable counts
// on-going items and backlog items that can start. A board with no
// item does not stop a loop: a missing plan is not a reason. The loop
// stops when nothing can start. That is a board whose open items wait
// for the user, are blocked, wait on another item, or are only
// proposed, and a board whose items are completed or already built.
func roadmapNothingLeft(board RoadmapBoard, buildable int) (string, bool) {
	if buildable != 0 || len(board.Items) == 0 {
		return "", false
	}
	open, built := 0, 0
	for _, it := range board.Items {
		if it.Column == RoadmapCompleted {
			continue
		}
		open++
		if it.Column == RoadmapDone {
			built++
		}
	}
	switch {
	case open == 0:
		return "Every item is completed. A new run has nothing on the roadmap to build.", true
	case open == built:
		return "Every open item is already built. A new run has nothing on the roadmap to build.", true
	default:
		return "Every open item waits for you, is blocked or is only proposed. A new run has nothing on the roadmap to build.", true
	}
}

func roadmapFlags(board RoadmapBoard, brief RoadmapBrief, runs []RoadmapRun, buildable int, now time.Time) []RoadmapFlag {
	var flags []RoadmapFlag
	n := len(runs)
	if n >= roadmapDriftMinRuns && len(board.Items) > 0 {
		if len(brief.Moved) == 0 {
			flags = append(flags, RoadmapFlag{Code: "no_movement", Text: fmt.Sprintf("No roadmap item changed column in the last %d runs.", n)})
		}
		if brief.Unlinked*10 >= n*7 {
			flags = append(flags, RoadmapFlag{Code: "off_roadmap", Text: fmt.Sprintf("%d of the last %d runs name no roadmap item.", brief.Unlinked, n)})
		}
		if len(brief.Areas) > 0 && brief.Areas[0].Runs*10 >= n*7 {
			flags = append(flags, RoadmapFlag{Code: "one_area", Text: fmt.Sprintf("%d of the last %d runs read or changed files in %s.", brief.Areas[0].Runs, n, brief.Areas[0].Area)})
		}
		if brief.Tally.Failed*10 >= n*3 {
			flags = append(flags, RoadmapFlag{Code: "failures", Text: fmt.Sprintf("%d of the last %d runs failed.", brief.Tally.Failed, n)})
		}
	}
	if text, ok := roadmapNothingLeft(board, buildable); ok {
		flags = append(flags, RoadmapFlag{Code: "waits_for_you", Text: text})
	}
	worked := map[string]bool{}
	for _, w := range brief.Worked {
		worked[w.Key] = true
	}
	// On-going items that stand still: one line for all of them.
	var stale []string
	staleDays := 0
	for _, it := range board.Items {
		if it.Column != RoadmapOngoing || it.Since == "" || worked[it.Key] {
			continue
		}
		since, err := time.Parse(time.RFC3339, it.Since)
		if err != nil {
			continue
		}
		if days := int(now.Sub(since).Hours() / 24); days >= roadmapStaleDays {
			stale = append(stale, roadmapClip(roadmapName(it.ID, it.Title), 48))
			staleDays = days
		}
	}
	switch {
	case len(stale) == 1:
		flags = append(flags, RoadmapFlag{Code: "stale", Text: fmt.Sprintf("%s has been on-going for %d days and none of the last runs name it.", stale[0], staleDays)})
	case len(stale) > 1:
		shown := stale
		more := ""
		if len(shown) > 3 {
			shown, more = shown[:3], fmt.Sprintf(" and %d more", len(stale)-3)
		}
		flags = append(flags, RoadmapFlag{Code: "stale", Text: fmt.Sprintf("%d on-going items have not moved for %d days or more and none of the last runs name them: %s%s.", len(stale), roadmapStaleDays, strings.Join(shown, "; "), more)})
	}
	// A journal with no recent run: the brief is about old work.
	if n > 0 {
		if last, err := time.Parse(time.RFC3339, runs[n-1].At); err == nil && now.Sub(last) > 7*24*time.Hour {
			flags = append(flags, RoadmapFlag{Code: "old_runs", Text: fmt.Sprintf("The newest run recorded for this checkout ended on %s. Its journal holds no later run.", last.Local().Format("2 Jan"))})
		}
	}
	for _, d := range board.Docs {
		if d.Uncommitted {
			flags = append(flags, RoadmapFlag{Code: "uncommitted", Text: d.Path + " has status changes that are not committed."})
		}
	}
	return flags
}

func roadmapHeadline(b RoadmapBrief) string {
	var parts []string
	switch {
	case b.Runs == 0:
		parts = append(parts, "No finished run is recorded")
	case len(b.Moved) == 0:
		parts = append(parts, fmt.Sprintf("Last %s: no roadmap item moved", roadmapCount(b.Runs, "run")))
	default:
		var names []string
		for i, m := range b.Moved {
			if i == 3 {
				names = append(names, fmt.Sprintf("and %d more", len(b.Moved)-3))
				break
			}
			names = append(names, roadmapShort(m.ID, m.Title)+" to "+strings.ToLower(m.To.Label()))
		}
		// "Last n runs", not "n runs moved": the brief knows what changed
		// while the runs ran, not which run changed it.
		parts = append(parts, fmt.Sprintf("Last %s: %s", roadmapCount(b.Runs, "run"), strings.Join(names, ", ")))
	}
	if n := len(b.NeedsYou); n > 0 {
		parts = append(parts, roadmapCount(n, "item")+" "+roadmapVerb(n, "waits", "wait")+" for you")
	}
	return strings.Join(parts, "; ") + "."
}

// Render writes the brief as plain text for a terminal or a chat.
func (b RoadmapBrief) Render() string {
	var s strings.Builder
	at, _ := time.Parse(time.RFC3339, b.At)
	fmt.Fprintf(&s, "Roadmap brief: %s, %s\n", b.Repo, at.Local().Format("2 Jan 2006 15:04"))
	if b.counts != nil {
		var cols []string
		for _, c := range RoadmapColumns {
			cols = append(cols, fmt.Sprintf("%s %d", c.Label(), b.counts[c]))
		}
		s.WriteString(strings.Join(cols, " | ") + "\n")
	}
	if b.Narrative != "" {
		// A model wrote these sentences from the facts below. The label
		// says so: the facts are the record, the sentences are a reading.
		s.WriteString("\nIn short (a model's reading of the facts below)\n")
		for _, line := range roadmapWrap(b.Narrative, 96) {
			s.WriteString("  " + line + "\n")
		}
	}

	s.WriteString("\nTarget now\n")
	if len(b.Target) == 0 {
		s.WriteString("  No item is on-going.\n")
	}
	roadmapWriteLines(&s, b.Target)

	if b.Runs == 0 {
		s.WriteString("\nLast runs\n  No finished run is recorded for this repository.\n")
	} else {
		from, _ := time.Parse(time.RFC3339, b.From)
		to, _ := time.Parse(time.RFC3339, b.To)
		fmt.Fprintf(&s, "\nLast %s (%s to %s)\n", roadmapCount(b.Runs, "run"), from.Local().Format("2 Jan 15:04"), to.Local().Format("2 Jan 15:04"))
		tally := fmt.Sprintf("  %d ok", b.Tally.OK)
		if b.Tally.Partial > 0 {
			tally += fmt.Sprintf(", %d partial", b.Tally.Partial)
		}
		if b.Tally.Failed > 0 {
			tally += fmt.Sprintf(", %d failed", b.Tally.Failed)
		}
		tally += ". Worker time: " + roadmapDuration(b.Tally.Minutes) + "."
		if b.Tally.CostUSD > 0 {
			tally += fmt.Sprintf(" Reported cost: $%.2f.", b.Tally.CostUSD)
		}
		s.WriteString(tally + "\n")
		if len(b.Moved) == 0 {
			s.WriteString("  Moved: no item.\n")
		}
		for i, m := range b.Moved {
			if i == roadmapBriefLines {
				fmt.Fprintf(&s, "  Moved: %d more.\n", len(b.Moved)-i)
				break
			}
			when, _ := time.Parse(time.RFC3339, m.At)
			note := when.Local().Format("2 Jan")
			if !m.Committed {
				note += ", not committed"
			}
			fmt.Fprintf(&s, "  Moved: %s, %s to %s (%s).\n", roadmapName(m.ID, m.Title), m.From.Label(), m.To.Label(), note)
		}
		if len(b.Worked) > 0 {
			var names []string
			for i, w := range b.Worked {
				if i == roadmapBriefLines {
					names = append(names, fmt.Sprintf("%d more", len(b.Worked)-i))
					break
				}
				names = append(names, fmt.Sprintf("%s in %s", roadmapShort(w.ID, w.Title), roadmapCount(w.Runs, "run")))
			}
			s.WriteString("  Named: " + strings.Join(names, ", ") + ".\n")
		}
		if b.Surveys > 0 {
			fmt.Fprintf(&s, "  %s on the roadmap as a whole (status or planning).\n", roadmapCount(b.Surveys, "run")+" "+roadmapVerb(b.Surveys, "reports", "report"))
		}
		if b.Unlinked > 0 {
			fmt.Fprintf(&s, "  %s no roadmap item.\n", roadmapCount(b.Unlinked, "run")+" "+roadmapVerb(b.Unlinked, "names", "name"))
		}
		if len(b.Areas) > 0 {
			var names []string
			for i, a := range b.Areas {
				if i == 4 {
					break
				}
				names = append(names, fmt.Sprintf("%s in %s", a.Area, roadmapCount(a.Runs, "run")))
			}
			s.WriteString("  Files read or changed: " + strings.Join(names, ", ") + ".\n")
		}
	}

	if len(b.RunList) > 0 {
		// What each run did, in captain's words when a digest exists. The
		// opening of an answer is marked as such: it may be the worker's plan.
		s.WriteString("\nWhat the runs did (newest first)\n")
		for i, r := range b.RunList {
			if i == roadmapBriefRunLines {
				fmt.Fprintf(&s, "  and %d more (--runs %d --json lists them)\n", len(b.RunList)-i, b.Runs)
				break
			}
			when, _ := time.Parse(time.RFC3339, r.At)
			kind, text := "said", r.Summary
			switch {
			case r.Did != "":
				kind, text = "did", r.Did
			case text == "" && r.Outcome == "failed":
				kind, text = "failed", "no answer. Asked: "+r.Task
			case text == "":
				kind, text = "-", "no text recorded. Asked: "+r.Task
			case r.Outcome != "ok":
				text = "(" + r.Outcome + ") " + text
			}
			fmt.Fprintf(&s, "  %s  %-8s %-6s %s\n", when.Local().Format("2 Jan 15:04"), roadmapClip(r.Leg, 8), kind, roadmapClip(text, roadmapRunLineRunes))
		}
		s.WriteString("  did: captain's digest of the run. said: how the answer opens; that can be the worker's plan.\n")
	}

	if len(b.Flags) > 0 {
		s.WriteString("\nLook at this\n")
		for _, f := range b.Flags {
			s.WriteString("  ! " + f.Text + "\n")
		}
	}

	fmt.Fprintf(&s, "\nNeeds you (%d)\n", len(b.NeedsYou))
	if len(b.NeedsYou) == 0 {
		s.WriteString("  Nothing waits for you.\n")
	}
	roadmapWriteLines(&s, b.NeedsYou)

	s.WriteString("\nNext\n")
	if len(b.Next) == 0 {
		s.WriteString("  No backlog item is ready to start.\n")
	}
	roadmapWriteLines(&s, b.Next)
	if n := len(b.Proposed); n > 0 {
		var ids []string
		for i, p := range b.Proposed {
			if i == 8 {
				ids = append(ids, fmt.Sprintf("%d more", n-i))
				break
			}
			ids = append(ids, roadmapShort(p.ID, p.Title))
		}
		fmt.Fprintf(&s, "  %s proposed or deferred and %s your go: %s.\n", roadmapCount(n, "item")+" "+roadmapVerb(n, "is", "are"), roadmapVerb(n, "waits for", "wait for"), strings.Join(ids, ", "))
	}
	if len(b.Landing) > 0 {
		s.WriteString("\nNot landed\n")
		width := 0
		for _, l := range b.Landing {
			if len(l.Repo) > width {
				width = len(l.Repo)
			}
		}
		for _, l := range b.Landing {
			fmt.Fprintf(&s, "  %-*s  %s\n", width, l.Repo, l.Line())
		}
	}
	return s.String()
}

// WithLanding returns the brief with the landing state added: what is
// built and not committed or pushed. BuildRoadmapBrief reads no repository,
// so the board adds this part after it has asked git.
func (b RoadmapBrief) WithLanding(landing []RoadmapLanding) RoadmapBrief {
	b.Landing = landing
	if flag, ok := roadmapLandingFlag(landing); ok {
		b.Flags = append(append([]RoadmapFlag{}, b.Flags...), flag)
	}
	b.Text = b.Render()
	return b
}

func roadmapWriteLines(s *strings.Builder, lines []RoadmapLine) {
	width := 0
	for i, l := range lines {
		if i < roadmapBriefLines && len(l.ID) > width {
			width = len(l.ID)
		}
	}
	for i, l := range lines {
		if i == roadmapBriefLines {
			fmt.Fprintf(s, "  and %d more\n", len(lines)-i)
			return
		}
		text := roadmapClip(l.Title, 96)
		if l.Note != "" && !strings.EqualFold(l.Note, l.Title) {
			text += " (" + roadmapClip(l.Note, 60) + ")"
		}
		if width > 0 {
			fmt.Fprintf(s, "  %-*s  %s\n", width, l.ID, text)
		} else {
			fmt.Fprintf(s, "  %s\n", text)
		}
	}
}

// roadmapWrap breaks text into lines of at most width runes, at spaces.
func roadmapWrap(text string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && len([]rune(line))+1+len([]rune(word)) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func roadmapSinceNote(state, since string) string {
	t, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return state
	}
	return state + " since " + t.Local().Format("2 Jan")
}

func roadmapName(id, title string) string {
	if id == "" {
		return roadmapClip(title, 80)
	}
	return id + " " + roadmapClip(title, 80)
}

func roadmapShort(id, title string) string {
	if id != "" {
		return id
	}
	return roadmapClip(title, 40)
}

func roadmapCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func roadmapVerb(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func roadmapDuration(minutes float64) string {
	m := int(minutes + 0.5)
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// RunsSince counts the journal runs that ended after t.
func (b RoadmapBoard) RunsSince(t time.Time) int {
	n := 0
	for _, r := range b.runs {
		if at, err := time.Parse(time.RFC3339, r.At); err == nil && at.After(t) {
			n++
		}
	}
	return n
}

// NarrativePrompt is the text a small model gets to say the brief in a few
// plain sentences. The facts come from the brief; the model adds none.
func (b RoadmapBrief) NarrativePrompt() string { return b.NarrativePromptWith(nil) }

// NarrativePromptWith is NarrativePrompt with the final answers of the runs:
// answers[i] is the answer of RunList[i], or "" when the caller has none.
// A run says what it did at the end of its answer; its opening is often the
// worker's plan. Each run line names its source, so the model does not
// report a plan as a result.
func (b RoadmapBrief) NarrativePromptWith(answers []string) string {
	var s strings.Builder
	s.WriteString("You write a short status note for the owner of a software project. Use only the facts below. ")
	s.WriteString("Write at most 5 short sentences in plain English, active voice, no list, no heading, no preamble. ")
	s.WriteString("Say what the roadmap targets now, what the last runs achieved, and what waits for the owner. ")
	s.WriteString("Name an item by its title; you may add its ID in brackets. If a warning is listed, say it in one sentence. Do not invent progress. ")
	s.WriteString("A run line marked \"answer opens\" may hold only the worker's plan: report a plan as a plan, never as a result.\n\nFACTS\n")
	s.WriteString(b.Render())
	if len(b.RunList) > 0 {
		s.WriteString("\nRUNS, newest first\n")
		for i, r := range b.RunList {
			if i == 12 {
				break
			}
			answer := ""
			if i < len(answers) {
				answer = roadmapPlain(answers[i], roadmapAnswerRunes)
			}
			asked := roadmapClip(r.Task, 120)
			switch {
			case r.Did != "":
				fmt.Fprintf(&s, "- %s; asked: %s; did (captain's digest): %s\n", r.Outcome, asked, r.Did)
			case answer != "":
				fmt.Fprintf(&s, "- %s; asked: %s; final answer, shortened: %s\n", r.Outcome, asked, answer)
			case r.Summary != "":
				fmt.Fprintf(&s, "- %s; asked: %s; answer opens: %s\n", r.Outcome, asked, roadmapClip(r.Summary, 240))
			default:
				fmt.Fprintf(&s, "- %s; asked: %s; no answer recorded\n", r.Outcome, asked)
			}
		}
	}
	return s.String()
}

// WithNarrative returns the brief with a model's sentences added. The text
// is bounded and flattened: it is shown to a person, never run.
func (b RoadmapBrief) WithNarrative(text string) RoadmapBrief {
	b.Narrative = roadmapClip(roadmapPlain(text, 0), roadmapNarrativeMax)
	b.Text = b.Render()
	return b
}

// RoadmapBriefNote is a saved brief. A later reader sees how the board
// stood, and what was said, each time captain wrote one.
type RoadmapBriefNote struct {
	At        string                `json:"at"`
	Trigger   string                `json:"trigger,omitempty"` // runs | loop | manual
	Runs      int                   `json:"runs"`
	Counts    map[RoadmapColumn]int `json:"counts,omitempty"`
	Headline  string                `json:"headline"`
	Flags     []string              `json:"flags,omitempty"`
	Narrative string                `json:"narrative,omitempty"`
	Text      string                `json:"text"`
}

// BriefsDir is the folder of saved briefs: ~/.captaincode/briefs.
func BriefsDir() string {
	if d := os.Getenv(BriefsDirEnv); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".captaincode", "briefs")
}

func roadmapBriefFile(root string) string {
	dir := BriefsDir()
	if dir == "" || root == "" {
		return ""
	}
	// One file per repository: a linked worktree shares its main checkout's.
	return filepath.Join(dir, BlackboxWorkspaceID(roadmapMainCheckout(root))+".jsonl")
}

// SaveRoadmapBrief appends the brief to the repository's saved briefs. The
// file is private to the user: a brief quotes prompts.
func SaveRoadmapBrief(root string, brief RoadmapBrief, trigger string) error {
	file := roadmapBriefFile(root)
	if file == "" {
		return fmt.Errorf("roadmap brief: no state folder")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	note := RoadmapBriefNote{At: brief.At, Trigger: trigger, Runs: brief.Runs, Counts: brief.counts, Headline: brief.Headline, Narrative: brief.Narrative, Text: brief.Text}
	for _, f := range brief.Flags {
		note.Flags = append(note.Flags, f.Code)
	}
	line, err := json.Marshal(note)
	if err != nil {
		return err
	}
	notes := loadRoadmapBriefNotes(file)
	if len(notes) >= roadmapBriefKeep {
		// Rewrite with the newest notes; a rename keeps a reader from a
		// half-written file.
		notes = notes[len(notes)-roadmapBriefTrimTo:]
		var all []byte
		for _, n := range notes {
			if b, err := json.Marshal(n); err == nil {
				all = append(append(all, b...), '\n')
			}
		}
		all = append(append(all, line...), '\n')
		tmp, err := os.CreateTemp(filepath.Dir(file), ".brief-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if _, err := tmp.Write(all); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Chmod(0o600); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), file)
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// LoadRoadmapBriefNotes returns the last n saved briefs, newest first.
func LoadRoadmapBriefNotes(root string, n int) []RoadmapBriefNote {
	notes := loadRoadmapBriefNotes(roadmapBriefFile(root))
	for i, j := 0, len(notes)-1; i < j; i, j = i+1, j-1 {
		notes[i], notes[j] = notes[j], notes[i]
	}
	if n > 0 && len(notes) > n {
		notes = notes[:n]
	}
	return notes
}

func loadRoadmapBriefNotes(file string) []RoadmapBriefNote {
	if file == "" {
		return nil
	}
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > roadmapBriefFileSize {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var notes []RoadmapBriefNote
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var n RoadmapBriefNote
		if json.Unmarshal([]byte(line), &n) == nil && n.At != "" {
			notes = append(notes, n)
		}
	}
	return notes
}
