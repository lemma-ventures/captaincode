package main

// The roadmap brief in the brain (ROADMAP build queue, P8).
//
// Two things happen here, and neither starts a worker:
//
//   - `/roadmap` in the TUI answers from the records: the board, the brief,
//     or one item. It is the same read as `captain roadmap`.
//   - After every few finished runs in a repository, and at the end of each
//     /repeat loop, captain writes a brief: what the roadmap targets now,
//     what the runs did to it, and what waits for the user. The brief is
//     saved, and shown once: in the loop's watch, or at the start of the
//     next turn in that folder.
//
// The facts of a brief come from the board. A small model may add up to
// five plain sentences on top; it gets the facts and may add none.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

const (
	// briefEveryDefault is the number of finished runs between two briefs.
	briefEveryDefault = 5
	// briefLoopRuns caps the runs one loop's closing brief covers.
	briefLoopRuns  = 50
	briefBuildTime = 45 * time.Second
)

// briefState is the brain's bookkeeping for automatic briefs.
type briefState struct {
	// on is set by the running brain. A brain built in a test leaves it
	// off, so a test's finished turns read no repository.
	on      bool
	mu      sync.Mutex
	busy    map[string]bool   // repositories with a brief being written
	pending map[string]string // a brief nobody has seen yet, by repository
	// narrativeFn stubs the model that words the brief (tests).
	narrativeFn func(prompt string) string
	// history reads the run history, where each run's whole answer is kept.
	// The running brain sets it; a brain built in a test reads none.
	history func(limit int) ([]runRecord, error)
}

// briefEvery reads CAPTAIN_BRIEF_EVERY: the runs between two briefs. 0 turns
// the automatic brief off.
func briefEvery() int {
	v := strings.TrimSpace(os.Getenv("CAPTAIN_BRIEF_EVERY"))
	if v == "" {
		return briefEveryDefault
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 200 {
		return briefEveryDefault
	}
	return n
}

// roadmapWord reads a turn as the /roadmap control line. arg is what
// follows the word.
func roadmapWord(raw string) (arg string, ok bool) {
	t := strings.TrimSpace(raw)
	if len(t) < len("/roadmap") || !strings.EqualFold(t[:len("/roadmap")], "/roadmap") {
		return "", false
	}
	rest := t[len("/roadmap"):]
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", false // "/roadmaps" is another word
	}
	return strings.TrimSpace(rest), true
}

// handleRoadmap answers /roadmap. It is a control line: it never becomes a
// task, whatever follows the word.
func (b *brain) handleRoadmap(w http.ResponseWriter, req oaiChatReq, raw string) bool {
	arg, ok := roadmapWord(raw)
	if !ok {
		return false
	}
	emit, _, finish := newCompletionWriter(w, req, "captain")
	defer finish()
	emit(roadmapAnswer(req.ws.Dir, arg))
	finish()
	return true
}

// roadmapAnswer is the Markdown the TUI shows for `/roadmap [arg]`.
func roadmapAnswer(dir, arg string) string {
	ctx, cancel := context.WithTimeout(context.Background(), briefBuildTime)
	defer cancel()
	board, err := captaincode.BuildRoadmap(ctx, dir, captaincode.RoadmapOptions{})
	if err != nil {
		return "captain: the roadmap was not read: " + err.Error() + "\n"
	}
	var out bytes.Buffer
	if len(board.Items) == 0 {
		writeRoadmapBoard(&out, board, false)
		return "```text\n" + out.String() + "```\n"
	}
	switch word := strings.ToLower(arg); {
	case word == "" || word == "brief":
		out.WriteString(board.Brief.Text)
	case word == "board" || word == "all":
		writeRoadmapBoard(&out, board, word == "all")
	case strings.ContainsAny(arg, " \t"):
		return "captain: `/roadmap` shows the brief, `/roadmap board` the five columns, `/roadmap <ID>` one item. Nothing was sent to a worker.\n"
	default:
		if err := writeRoadmapItem(&out, board, arg); err != nil {
			return "captain: " + err.Error() + ". `/roadmap board` lists the items.\n"
		}
	}
	text := "```text\n" + strings.ReplaceAll(out.String(), "```", "'''") + "```\n"
	if arg == "" {
		text += "\n`/roadmap board` lists every item · `/roadmap <ID>` shows one · `captain roadmap` prints the same in a shell.\n"
	}
	return text
}

// afterRun is called when a turn finishes in dir. When enough runs have
// finished since the last saved brief, it writes the next one.
func (b *brain) afterRun(dir string) {
	if !b.briefs.on || dir == "" || b.loopRunsIn(dir) {
		return // a loop writes its own briefs: every few rounds, and one at its end
	}
	if every := briefEvery(); every > 0 {
		b.writeBrief(dir, every, "runs", false) // and the summary, on the same board
		return
	}
	b.summaryAfterRuns(dir) // the brief is off; the summary keeps up on its own
}

// loopRunsIn reports whether a /repeat loop that has not finished runs in dir.
func (b *brain) loopRunsIn(dir string) bool {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	for _, th := range b.repeatState() {
		if !th.finished && filepath.Clean(th.dir) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

// loopBrief writes the closing brief of a /repeat loop that ran `rounds`
// rounds in dir. It runs before the loop is marked finished, so a watcher
// prints it with the loop's last line.
func (b *brain) loopBrief(dir string, rounds int) {
	if !b.briefs.on || briefEvery() <= 0 || dir == "" || rounds <= 0 {
		return
	}
	if rounds > briefLoopRuns {
		rounds = briefLoopRuns
	}
	b.writeBrief(dir, rounds, "loop", true)
}

// writeBrief builds, saves and queues one brief. One brief is written per
// repository at a time; a second call while one is in flight returns.
func (b *brain) writeBrief(dir string, runs int, trigger string, force bool) {
	if !b.briefs.on || dir == "" || runs <= 0 {
		return
	}
	root := captaincode.GitRoot(dir)
	if root == "" {
		root = dir
	}
	b.briefs.mu.Lock()
	if b.briefs.busy == nil {
		b.briefs.busy, b.briefs.pending = map[string]bool{}, map[string]string{}
	}
	if b.briefs.busy[root] {
		b.briefs.mu.Unlock()
		return
	}
	b.briefs.busy[root] = true
	b.briefs.mu.Unlock()
	defer func() {
		b.briefs.mu.Lock()
		delete(b.briefs.busy, root)
		b.briefs.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), briefBuildTime)
	defer cancel()
	board, err := captaincode.BuildRoadmap(ctx, root, captaincode.RoadmapOptions{Runs: runs})
	if err != nil || len(board.Items) == 0 || board.Brief == nil {
		return // no roadmap here: nothing to say
	}
	b.maybeSummary(board)
	brief := *board.Brief
	if !force {
		last := time.Time{}
		if len(board.Briefs) > 0 {
			last, _ = time.Parse(time.RFC3339, board.Briefs[0].At)
		}
		if board.RunsSince(last) < runs {
			return
		}
	}
	if brief.Runs == 0 {
		return
	}
	// What each run did. A loop round has its digest already. A run outside
	// a loop gets one now, from its whole answer in the run history.
	outputs := briefOutputs(brief, b.briefs.history)
	if trigger == "runs" && !force {
		brief = b.digestBriefRuns(root, brief, outputs)
	}
	if words := b.briefNarrative(root, brief, outputs); words != "" {
		brief = brief.WithNarrative(words)
	}
	if err := captaincode.SaveRoadmapBrief(root, brief, trigger); err != nil {
		fmt.Printf("captain brain: roadmap brief not saved: %v\n", err)
	}
	title := fmt.Sprintf("**captain brief** - %s after %d runs", board.Repo, brief.Runs)
	if trigger == "loop" {
		// A round of a team is several runs, so the count is of runs.
		title = fmt.Sprintf("**captain brief** - %s at the end of the loop (its last %d runs)", board.Repo, brief.Runs)
	}
	text := title + "\n\n```text\n" + strings.ReplaceAll(brief.Text, "```", "'''") + "```\n`/roadmap board` lists every item.\n"
	b.briefs.mu.Lock()
	b.briefs.pending[root] = text
	b.briefs.mu.Unlock()
	fmt.Printf("captain brain: roadmap brief for %s (%s, %d runs): %s\n", board.Repo, trigger, brief.Runs, brief.Headline)
}

// briefNotice hands over the brief nobody has seen yet for dir's
// repository, once.
func (b *brain) briefNotice(dir string) string {
	if !b.briefs.on || dir == "" {
		return ""
	}
	b.briefs.mu.Lock()
	defer b.briefs.mu.Unlock()
	if len(b.briefs.pending) == 0 {
		return ""
	}
	root := captaincode.GitRoot(dir)
	if root == "" {
		root = dir
	}
	text := b.briefs.pending[root]
	delete(b.briefs.pending, root)
	return text
}

// briefNarrative asks the compaction leg to say the brief in a few plain
// sentences. CAPTAIN_BRIEF_NARRATIVE=0 turns it off. It returns "" when the
// model is off, fails or says nothing: the brief stands without it.
func (b *brain) briefNarrative(dir string, brief captaincode.RoadmapBrief, outputs []string) string {
	if os.Getenv("CAPTAIN_BRIEF_NARRATIVE") == "0" {
		return ""
	}
	answers := make([]string, len(outputs))
	for i, out := range outputs {
		if len(out) > briefAnswerHead+briefAnswerTail {
			out = captaincode.CutHead(out, briefAnswerHead) + " … " + captaincode.CutTail(out, briefAnswerTail)
		}
		answers[i] = out
	}
	prompt := brief.NarrativePromptWith(answers)
	if b.briefs.narrativeFn != nil {
		return strings.TrimSpace(b.briefs.narrativeFn(prompt))
	}
	leg := compactLeg()
	d := captaincode.NewDispatcher(opencodePort)
	d.Title = "roadmap-brief"
	d.Dir = dir
	d.NoTools = true
	d.Timeout = 90 * time.Second
	res, err := d.Run(leg, prompt)
	// Supervision overhead, like the round digest: it gets a task row of its
	// own so the cost is counted (ROADMAP M1.2).
	if h := b.chargeOwnTask("roadmap brief: " + truncate(brief.Repo, 60)); h != nil {
		h(leg, "roadmap-brief", res, err)
	}
	if err != nil {
		return ""
	}
	return strings.TrimSpace(res.Text)
}

// keepRoundDigest saves what one /repeat round did, beside the saved briefs.
// A brain built in a test keeps nothing. "(no output)" is not a digest.
func (b *brain) keepRoundDigest(dir string, from, to time.Time, task, digest string) {
	digest = strings.TrimSpace(digest)
	if !b.briefs.on || briefEvery() <= 0 || dir == "" || digest == "" || digest == "(no output)" {
		return
	}
	if err := captaincode.SaveRunDigest(dir, from, to, task, digest); err != nil {
		fmt.Printf("captain brain: round digest not saved: %v\n", err)
	}
}

const (
	briefHistoryRecords = 400              // run history read for one brief
	briefAnswerHead     = 300              // characters kept from the start of a final answer
	briefAnswerTail     = 1400             // and from its end, where a run says what it did
	briefAnswerWindow   = 30 * time.Second // a journal entry and its history record are written together
	briefDigestRuns     = 6                // runs one brief may digest: the lines it shows
)

// digestBriefRuns writes the digest of each run the brief shows and no loop
// digested: two sentences on what the run did, from its whole answer, by
// the model that digests a loop round. The digest is saved, so it is paid
// for once; the board, a later brief and the Galaxy page read it.
// CAPTAIN_BRIEF_NARRATIVE=0 turns it off with the brief's sentences.
func (b *brain) digestBriefRuns(dir string, brief captaincode.RoadmapBrief, outputs []string) captaincode.RoadmapBrief {
	if os.Getenv("CAPTAIN_BRIEF_NARRATIVE") == "0" {
		return brief
	}
	runs := append([]captaincode.RoadmapRun{}, brief.RunList...)
	changed := false
	for i := range runs {
		if i >= briefDigestRuns || i >= len(outputs) {
			break
		}
		at, err := time.Parse(time.RFC3339, runs[i].At)
		if err != nil || runs[i].Did != "" || strings.TrimSpace(outputs[i]) == "" {
			continue
		}
		did := ""
		for _, leg := range roundSummaryLegs() {
			if did = captaincode.RunDigestText(b.summarizeRoundOn(leg, dir, runs[i].Task, summaryInput(outputs[i]))); did != "" {
				break
			}
		}
		if did == "" {
			continue
		}
		// The window is the instant the run ended: the digest is this run's.
		if err := captaincode.SaveRunDigest(dir, at, at, runs[i].Task, did); err != nil {
			fmt.Printf("captain brain: run digest not saved: %v\n", err)
		}
		runs[i].Did, changed = did, true
	}
	if changed {
		brief.RunList = runs
		brief.Text = brief.Render()
	}
	return brief
}

// briefOutputs finds the whole answer of each run of the brief in the run
// history. The journal keeps the opening of an answer, and a streaming
// worker opens with its plan; the history keeps all of it. A run with a
// digest needs none. A run is matched by when it ended and by how its task
// opens; inside a team or a workflow, by the worker's leg. A run with no
// match gets "".
func briefOutputs(brief captaincode.RoadmapBrief, read func(int) ([]runRecord, error)) []string {
	outputs := make([]string, len(brief.RunList))
	need := false
	for _, r := range brief.RunList {
		if r.Did == "" {
			need = true
		}
	}
	if !need || read == nil {
		return outputs
	}
	recs, err := read(briefHistoryRecords)
	if err != nil {
		return outputs
	}
	opening := func(task string) string {
		t := strings.ToLower(strings.Join(strings.Fields(stripLeadingDirectives(task)), " "))
		if r := []rune(t); len(r) > 48 {
			t = string(r[:48])
		}
		return t
	}
	for i, run := range brief.RunList {
		at, err := time.Parse(time.RFC3339, run.At)
		if run.Did != "" || err != nil {
			continue
		}
		want := opening(run.Task)
		if want == "" {
			continue
		}
		// A loop repeats one task every few minutes: the record closest in
		// time is the run's own.
		best := time.Duration(-1)
		for _, rec := range recs {
			got := opening(rec.Task)
			if got == "" || !strings.HasPrefix(got, want) && !strings.HasPrefix(want, got) {
				continue
			}
			gap := rec.At.Sub(at)
			if gap < 0 {
				gap = -gap
			}
			text := ""
			if len(rec.Workers) > 0 {
				// A team or a workflow: one record, one journal run per worker.
				span := time.Duration(rec.DurationMs)*time.Millisecond + briefAnswerWindow
				if gap <= span {
					for _, w := range rec.Workers {
						if w.Leg == run.Leg && strings.TrimSpace(w.Text) != "" {
							text = w.Text
						}
					}
				}
			}
			if text == "" && gap <= briefAnswerWindow {
				text = rec.Output
			}
			if text = strings.TrimSpace(text); text != "" && (best < 0 || gap < best) {
				outputs[i], best = text, gap
			}
		}
	}
	return outputs
}
