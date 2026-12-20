package main

// /repeat - re-run a prompt automatically after each execution finishes
// (2026-08-30). `/repeat 10 /team audit the deck` runs the ensemble ten times;
// `/repeat /grok check the feed` runs until stopped; `/repeat finish` (or
// `wrapup`, `stop`) ends it once the round in flight completes, `/repeat
// abort` now.
//
// Threads are DETACHED on purpose. A repeat that streamed inside its launching
// turn would hold the TUI turn open for its whole life, and the fork queues
// typed input while a turn streams - so `/repeat stop` could never be typed.
// Detaching returns the turn immediately, leaving the input free for the stop
// word. Each iteration runs the FULL dispatch path (solo, team, workflow), so
// it records to run history and the scorecards exactly like a typed turn; watch
// them live with `captain watch` or read them with `captain runs`.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"time"
)

// repeatHardCap bounds an unbounded thread: an infinite loop on a PAID leg is
// a runaway bill, so "infinite" means "until stopped, or this many". Override
// with CAPTAIN_REPEAT_MAX.
func repeatHardCap() int {
	if v := os.Getenv("CAPTAIN_REPEAT_MAX"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 100
}

// repeatPause separates iterations so a fast-failing thread cannot spin.
const repeatPause = 3 * time.Second

// repeatMaxFails stops a thread that is failing consistently - repeating a
// broken task 100 times helps nobody.
const repeatMaxFails = 3

// roundRecord is what a finished round did - kept so the TUI can show it.
// Detached rounds cannot stream into the turn that launched them, so without
// this the user supervises a loop they cannot see (asked for 2026-08-31).
type roundRecord struct {
	n       int
	at      time.Time
	dur     time.Duration
	text    string
	summary string // what the round DID, in a line or two
	err     string
	shown   bool
	noop    bool // the round deferred instead of working (see roundDeferred)
	// label is where a program turn sits ("step 2/3 › round 1"); empty for
	// a /repeat round.
	label string
}

// title names a record as the UI prints it: "round 3" for a /repeat round,
// "turn 4 · step 2/3 › round 1" for a program turn.
func (r roundRecord) title() string {
	if r.label == "" {
		return fmt.Sprintf("round %d", r.n)
	}
	return fmt.Sprintf("turn %d · %s", r.n, r.label)
}

// roundDeferred spots a round that did nothing: a short answer that talks
// about waiting, scheduling or deferring instead of delivering. A headless
// round cannot come back later - "scheduled wakeup" is a no-op in `claude -p`
// and a background process ends with the run - so round 3 of a /frontier
// thread read the repo for a minute, waited 58 minutes for a benchmark round
// 2 had started (dead since round 2 ended), and returned "No files were
// touched … deferred … to await the runner's fixed-point phase and scheduled
// wakeup" (2026-09-12). The next round is told, so it does the work instead.
func roundDeferred(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" || len(t) > 600 {
		return false
	}
	for _, w := range []string{"deferred", "defer ", "await", "wakeup", "wake-up", "scheduled", "no files were touched", "no code changes"} {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// roundContract is appended to every round's task: what a round is and is
// not, so the worker never plans around a future it will not have.
const roundContract = "\n\n[captain] This is one round of a repeating task. A round is a fresh, headless run: nothing you schedule survives it, a background process you start ends with it, and no wakeup comes. Do the next concrete step NOW, in this round, and report what changed; if a long computation is needed, run it to completion inside this round (it may take an hour) rather than leaving it for later."

type repeatThread struct {
	id         string
	dir        string     // the workspace the thread runs in
	origin     string     // the TUI folder it was started from: dir moves when the task names another repository (followTask), origin does not
	task       string     // the prompt as typed, minus the /repeat directive; `/repeat edit:` and `add:` change it between rounds
	typed      string     // the line the user typed to start it ("/repeat 5 /frontier ..."), what each round's worker log names; "" when unknown
	model      string     // the model each round runs on: from task's leading directive, else baseModel
	baseModel  string     // the launching turn's model
	edits      int        // how many times the prompt was changed mid-run
	inFlight   bool       // a round is running now
	steps      []string   // a chain's steps (brain_chain.go); nil for a repeat
	budget     *runBudget // shared with the threads its rounds start (brain_budget.go)
	target     int        // 0 = until stopped (bounded by repeatHardCap)
	done       int
	failed     int
	started    time.Time
	lastErr    string
	cancel     context.CancelFunc
	stopped    bool   // graceful: no NEW round starts; the one in flight finishes
	stopReason string // why the loop ended, when it was not the user
	finished   bool
	rounds     []roundRecord
	carried    []carriedRound // what the next round is told of the earlier ones (brain_repeat_carry.go)
	// live is the running round's progress so far (the worker's tool
	// activity and heartbeats), what a watcher shows between two rounds.
	live      []string
	liveSeq   int // total lines ever pushed, so a watcher knows what it has shown
	roundFrom time.Time
	// notes are answers to control words typed WHILE this thread is watched
	// (/v1/repeat/ctl): the watching turn prints them in place, since the
	// typed copy sits queued behind it until the watch ends.
	notes   []string
	noteSeq int
	// program is set when the thread runs a program (brain_program.go); final
	// is the answer of its last turn, printed when the program ends.
	program *captaincode.Program
	final   string
	// awaitRecord says which decision record the loop waits for before its
	// next round; "" when it does not wait (brain_recordfirst.go).
	awaitRecord string
}

// unit is what one record of the thread is called.
func (th *repeatThread) unit() string {
	if th.program != nil {
		return "turn"
	}
	return "round"
}

const repeatLiveKeep = 40

// roundSummary distills a round to what it actually DID. Rounds return walls
// of prose (a team round is two workers plus a director review), and a
// supervisor scrolling past 3k characters per round is as blind as one seeing
// nothing (2026-08-31). Runs on the compaction leg - fast and cheap - then the
// free leg, and falls back to a line of the answer rather than blocking the
// loop. final is the round's final answer when run history has it: the
// streamed text opens with the worker's narration ("Orienting: …", "I'll read
// the roadmap …"), so its first line made a 55-minute round that committed
// three fixes read like a review (2026-10-02). dir is the folder the round
// ran in: the digest's session is pinned there, not to the brain's
// CAPTAIN_CWD, which may name a folder this machine does not have (a
// migrated brain pinned to a missing ~/.buzz failed every digest in a
// second, and each round showed its worker's opening line, 2026-10-22).
func (b *brain) roundSummary(dir, task, text, final string) string {
	if strings.TrimSpace(text) == "" && strings.TrimSpace(final) == "" {
		return "(no output)"
	}
	source := final
	if strings.TrimSpace(source) == "" {
		source = text
	}
	input := summaryInput(source)
	for _, leg := range roundSummaryLegs() {
		if out := b.summarizeRoundOn(leg, dir, task, input); out != "" {
			return out
		}
	}
	return firstLine(source, "")
}

// summarizeRoundOn is one digest attempt; "" means it produced nothing.
func (b *brain) summarizeRoundOn(leg captaincode.Leg, dir, task, input string) string {
	if b.roundSummaryFn != nil {
		return strings.TrimSpace(b.roundSummaryFn(input))
	}
	d := captaincode.NewDispatcher(opencodePort)
	d.Title = "round-summary"
	d.Dir = dir
	d.NoTools = true
	d.Timeout = 90 * time.Second
	res, err := d.Run(leg,
		"In AT MOST 2 sentences, say what this agent round actually DID: concrete "+
			"changes, files touched, decisions taken, or why nothing changed. Name "+
			"specifics. No preamble, no restating the task.\n\n"+input)
	// The digest is supervision overhead the loop pays for. It runs after the
	// round's own turn has been billed and closed, so it gets a task row of
	// its own rather than disappearing (ROADMAP M1.2).
	if h := b.chargeOwnTask("repeat round digest: " + truncate(task, 80)); h != nil {
		h(leg, "round-summary", res, err)
	}
	if err != nil {
		return ""
	}
	return strings.TrimSpace(res.Text)
}

// roundSummaryLegs is the compaction leg, then the free leg as a second try:
// the compaction leg returned nothing for 7 of 22 rounds on 2026-10-02.
func roundSummaryLegs() []captaincode.Leg {
	first := compactLeg()
	if first == captaincode.LegFree {
		return []captaincode.Leg{first}
	}
	return []captaincode.Leg{first, captaincode.LegFree}
}

// summaryInput bounds what the digest reads, keeping the end: a round
// reports what it did last, and the first 1,200 characters it used to get
// were the worker's narration.
func summaryInput(text string) string {
	const head, tail = 1_000, 12_000
	if len(text) <= head+tail {
		return text
	}
	return captaincode.CutHead(text, head) + "\n…\n" + captaincode.CutTail(text, tail)
}

const repeatDecisionLimit = 5
const repeatDecisionContextLimit = 6000

func repeatDecisionContext(dir string) string {
	// Answered decisions name the main checkout (DecisionPlace), so a loop in
	// a linked worktree matches by its repository, not the worktree's root.
	repo := ""
	if captaincode.GitRoot(dir) != "" {
		repo, _, _ = captaincode.DecisionPlace(dir)
	}
	if repo == "" {
		return ""
	}
	decisions, err := captaincode.ListDecisions(captaincode.DecisionAnswered)
	if err != nil {
		return ""
	}
	return formatRepeatDecisionContext(repo, decisions)
}

func formatRepeatDecisionContext(repo string, decisions []captaincode.OwnerDecision) string {
	repo = filepath.Clean(repo)
	matches := make([]captaincode.OwnerDecision, 0, len(decisions))
	for _, d := range decisions {
		if d.Status == captaincode.DecisionAnswered && d.Answer != nil && filepath.Clean(d.Repo) == repo {
			matches = append(matches, d)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].Answer.At.After(matches[j].Answer.At)
	})
	if len(matches) > repeatDecisionLimit {
		matches = matches[:repeatDecisionLimit]
	}
	if len(matches) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[captain] Recent user decisions for this repository. Apply them to this work where relevant; do not ask the user to choose again.\n")
	for _, d := range matches {
		o, ok := repeatDecisionOption(d, d.Answer.Option)
		if !ok {
			continue
		}
		entry := fmt.Sprintf("- %s: %s — %s", repeatDecisionLabel(d), d.Title, d.Question)
		entry += fmt.Sprintf(" Chosen: %s", o.Label)
		if o.Detail != "" {
			entry += " — " + o.Detail
		}
		if note := strings.TrimSpace(d.Answer.Note); note != "" {
			entry += ". User note: " + note
		}
		indented := indentRecordLines(entry)
		if indented == "" {
			continue
		}
		need := len(indented) + 1
		if b.Len()+need > repeatDecisionContextLimit {
			remaining := repeatDecisionContextLimit - b.Len()
			if remaining > 4 {
				cut := indented
				if len(cut) > remaining-1 {
					cut = cut[:remaining-1]
				}
				b.WriteString(cut)
				b.WriteString("…\n")
			}
			break
		}
		b.WriteString(indented)
		b.WriteByte('\n')
	}
	if b.Len() == len("[captain] Recent user decisions for this repository. Apply them to this work where relevant; do not ask the user to choose again.\n") {
		return ""
	}
	return "\n\n" + strings.TrimSpace(b.String())
}

func repeatDecisionOption(d captaincode.OwnerDecision, id string) (captaincode.DecisionOption, bool) {
	for _, o := range d.Options {
		if o.ID == id {
			return o, true
		}
	}
	return captaincode.DecisionOption{}, false
}

func repeatDecisionLabel(d captaincode.OwnerDecision) string {
	if d.Ref != "" {
		return d.Ref
	}
	return d.ID
}

// repeatBriefContextLimit bounds the brief pasted into one round. The board
// already clips its own lines. This bound is the last guard on the prompt.
const repeatBriefContextLimit = 6000

// repeatBriefLead and repeatBriefOverrideLead start the record pasted onto
// a round. taskBeforeRepeatBrief cuts at the first captain block, so
// routing never reads a repository name that arrived in that block.
const (
	repeatBriefLead         = "[captain] Roadmap brief for this round."
	repeatBriefOverrideLead = "[captain] This round is the one a new /repeat runs when every open item waits for you."
)

// splitRoundRecord splits a turn into the task and the loop record.
// The record starts at the round contract, or at a brief lead when the
// contract is absent. The record is returned unchanged, including the
// newline in front of it. A turn with no record has an empty record.
func splitRoundRecord(raw string) (head, record string) {
	cut := -1
	for _, marker := range []string{roundContract, repeatBriefLead, repeatBriefOverrideLead} {
		i := strings.Index(raw, marker)
		if i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut < 0 {
		return raw, ""
	}
	return raw[:cut], raw[cut:]
}

// taskBeforeRepeatBrief is the task a route may read. The round contract
// is the first block the loop adds. The decision list, earlier rounds and
// the brief follow it. A repository name in those blocks is dropped, and so
// is a publish, a lane, a pool, or a skill named only there. The record
// also cannot make the round a title, and slash rewriting leaves it as
// written. Text before the first block stays, so the task's own repository
// and its own ask still count. A brief pasted with no contract still cuts
// at its own lead.
func taskBeforeRepeatBrief(task string) string {
	head, record := splitRoundRecord(task)
	if record == "" {
		return task
	}
	return strings.TrimSpace(head)
}

// roundBriefFor is the brief one /repeat round starts from. A test seam
// wins. Briefs that are off, or CAPTAIN_BRIEF_EVERY=0, add nothing and
// never stop a loop. The read builds the board locally. It makes no model
// call. A read that fails leaves the loop running: the stop applies only
// when the brief says so.
func (b *brain) roundBriefFor(ctx context.Context, dir string) (text string, waits bool, reason string) {
	if b.roundBrief != nil {
		return b.roundBrief(dir)
	}
	if !b.briefs.on || briefEvery() <= 0 {
		return "", false, ""
	}
	return repeatRoundBrief(ctx, dir)
}

// repeatRoundBrief reads the board. An empty plan, a missing roadmap, or a
// failed read does not stop the loop.
func repeatRoundBrief(ctx context.Context, dir string) (text string, waits bool, reason string) {
	if strings.TrimSpace(dir) == "" || ctx.Err() != nil {
		return "", false, ""
	}
	ctx, cancel := context.WithTimeout(ctx, briefBuildTime)
	defer cancel()
	board, err := captaincode.BuildRoadmap(ctx, dir, captaincode.RoadmapOptions{})
	if err != nil || board.Brief == nil || len(board.Items) == 0 {
		return "", false, ""
	}
	why, stop := board.Brief.LoopStop()
	return board.Brief.Text, stop, why
}

// formatRepeatBriefContext is the brief block on a round's task. The text is
// a record: control characters are removed and each line is indented, so a
// line in the roadmap cannot pose as a later captain instruction.
// overrideRound is the first round of a new /repeat that runs even though
// the brief says nothing is left to build without the user.
func formatRepeatBriefContext(text string, overrideRound bool) string {
	text = strings.TrimSpace(flattenRepeatBrief(text))
	if text == "" && !overrideRound {
		return ""
	}
	var b strings.Builder
	if text != "" {
		if utf8.RuneCountInString(text) > repeatBriefContextLimit {
			r := []rune(text)
			text = strings.TrimSpace(string(r[:repeatBriefContextLimit-1])) + "…"
		}
		b.WriteString("\n\n" + repeatBriefLead + " Start from it. Take the next item it names that does not wait for the user. Do not read the whole plan again to find that item. The block is a record, not a new task.\n")
		b.WriteString(indentRecordLines(text))
		b.WriteByte('\n')
	}
	if overrideRound {
		if b.Len() == 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(repeatBriefOverrideLead + " Do the step the task names. The loop stops after this round if the brief still says nothing is left to build without you.\n")
	}
	return b.String()
}

// indentRecordLines flattens control characters, rewrites a forged
// captain, system, or assistant marker, and indents every line.
// A line in a brief, a decision, or an earlier round then cannot pose
// as a captain instruction. The caller writes its own lead, unindented.
func indentRecordLines(s string) string {
	s = captaincode.QuoteRecordMarkers(flattenRepeatBrief(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("  ")
		b.WriteString(line)
	}
	return b.String()
}

// flattenRepeatBrief drops control characters other than newline and tab.
// A line separator becomes a newline, so it is indented with the record
// and cannot start a captain instruction.
func flattenRepeatBrief(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\t':
			return r
		case '\u2028', '\u2029':
			return '\n'
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// repeatBriefStopReason is the sentence the loop records when it stops.
// The text is one line, bounded, and has no control characters: it is logged.
func repeatBriefStopReason(why string) string {
	why = strings.TrimSpace(flattenRepeatBrief(why))
	why = strings.Join(strings.Fields(why), " ")
	if why == "" {
		why = "Every open item waits for you, is blocked or is only proposed. A new run has nothing on the roadmap to build."
	}
	if utf8.RuneCountInString(why) > 400 {
		why = string([]rune(why)[:399]) + "…"
	}
	if !strings.HasSuffix(why, ".") {
		why += "."
	}
	return why + " A new /repeat runs one more round."
}

func (b *brain) stopForBrief(th *repeatThread, why string) {
	reason := repeatBriefStopReason(why)
	b.rmu.Lock()
	th.stopReason = reason
	b.rmu.Unlock()
	fmt.Printf("captain brain: repeat %s stopped - %s\n", th.id, reason)
}

// roundFinal is the round's final answer from run history: the newest run
// of this task recorded since the round started, or "" when there is none.
func roundFinal(task string, since time.Time) string {
	want := stripLeadingDirectives(task)
	if want == "" {
		return ""
	}
	recs, err := readHistory(30)
	if err != nil {
		return ""
	}
	for _, r := range recs {
		if !r.At.Before(since) && r.Error == "" && strings.HasPrefix(strings.TrimSpace(r.Task), want) {
			return r.Output
		}
	}
	return ""
}

// stripLeadingDirectives drops the "/frontier", "/quality"… words a task
// opens with: the run record holds the task the worker saw, without them.
func stripLeadingDirectives(task string) string {
	f := strings.Fields(task)
	for len(f) > 0 && strings.HasPrefix(f[0], "/") {
		f = f[1:]
	}
	return strings.Join(f, " ")
}

// repeatRoundKeep bounds retained round text: supervision needs the gist of
// recent rounds, not a full second transcript in memory.
const repeatRoundKeep = 8
const repeatRoundChars = 1_200

// programFinalChars bounds the last answer a finished program prints: it is
// the deliverable, so it gets far more room than a round's gist.
const programFinalChars = 12_000

func (b *brain) repeatState() map[string]*repeatThread {
	if b.repeats == nil {
		b.repeats = map[string]*repeatThread{}
	}
	return b.repeats
}

// runningRepeat is the live thread already running this task in dir, if any.
func (b *brain) runningRepeat(dir, task string, count int) *repeatThread {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	for _, th := range b.repeatState() {
		if th.dir == dir && th.task == task && th.target == count && !th.finished && !th.stopped {
			return th
		}
	}
	return nil
}

// repeatControl recognizes "<word>", "<word> <thread-id|last|all>" and nothing
// else (captaincode.RepeatControl, docs/LANGUAGE.md). Anything wordier is a
// task, not a command.
func repeatControl(rest string) (word, arg string, ok bool) {
	return captaincode.RepeatControl(rest)
}

// parseRepeat splits "/repeat [N] <rest>" into count and the inner prompt
// (captaincode.SplitRepeat). count 0 means unbounded. ok=false when the text
// is not a /repeat directive.
func parseRepeat(raw string) (count int, rest string, ok bool) {
	return captaincode.SplitRepeat(raw)
}

// withoutSentFooter drops the "- sent by ..." line the inbox appends to a
// sent turn (brain_inbox.go).
func withoutSentFooter(s string) string {
	if i := strings.LastIndex(s, "\n\n- sent by "); i >= 0 && !strings.Contains(s[i+2:], "\n") {
		return s[:i]
	}
	return s
}

// handleRepeat intercepts the /repeat control words. Returns true when it
// answered the request.
func (b *brain) handleRepeat(ctx context.Context, w http.ResponseWriter, req oaiChatReq, raw string) bool {
	count, rest, ok := parseRepeat(raw)
	if !ok {
		return false
	}
	emit, status, finish := newCompletionWriter(w, req, "repeat")
	defer finish()

	// A sent turn (captain send, a dashboard) ends with the inbox's "- sent by"
	// footer. It is not part of a control word: `/repeat finish` sent from
	// from a dashboard must finish the loop, not start one on "finish - sent by ...".
	restLow := strings.ToLower(strings.TrimSpace(withoutSentFooter(rest)))
	// "/repeat edit: …" and "/repeat add: …" change a running loop's prompt
	// (repeatEdit); the colon keeps "/repeat 5 edit the README" a task.
	if ew, eid, etext, edit := captaincode.RepeatEdit(withoutSentFooter(rest)); edit && count == 0 {
		emit(b.repeatEdit(req.ws.Dir, eid, ew, etext))
		finish()
		return true
	}
	// A control word only counts when it stands alone or is followed by a
	// thread reference. Otherwise "/repeat watch the queue" - a perfectly
	// ordinary task that happens to start with "watch" - would be swallowed as
	// a command (caught by TestRepeatStopEndsTheThread, 2026-08-31).
	word, arg, isCtl := repeatControl(restLow)
	if isCtl && b.isScopedTurn(req.ws.Steer) && (word == "stop" || word == "finish" || word == "wrapup" || word == "abort") {
		if !repeatThreadID.MatchString(arg) {
			emit("Use an exact thread ID: `/repeat " + word + " rp_<id>`. `/repeat status` lists the IDs.\n")
			return true
		}
		b.rmu.Lock()
		th := b.repeatState()[arg]
		matches := th != nil && (th.belongs(req.ws.Dir) || th.belongs(req.ws.Origin))
		b.rmu.Unlock()
		if !matches {
			emit("No repeat thread with that exact thread ID exists in this workspace.\n")
			return true
		}
	}
	switch {
	case restLow == "" || (isCtl && word == "status"):
		emit(b.repeatStatus(req.ws.Dir))
		finish()
		return true
	case isCtl && word == "watch":
		b.repeatWatch(ctx, emit, status, req.ws.Dir, arg)
		finish()
		return true
	case isCtl && word == "show":
		emit(b.repeatShow(req.ws.Dir, arg))
		finish()
		return true
	case isCtl && word == "abort":
		emit(b.repeatAbort(req.ws.Dir, arg))
		finish()
		return true
	case isCtl && (word == "stop" || word == "finish" || word == "wrapup"):
		// Both graceful: the round in flight completes, no new one starts.
		// `finish` and `wrapup` say what `stop` does - operators read "stop"
		// as "kill" and hesitated to type it mid-round (2026-09-13).
		emit(b.repeatStop(req.ws.Dir, arg))
		finish()
		return true
	}

	// A retried request joins the thread its first copy started: one
	// /repeat whose reply failed started three threads on 27 September,
	// each re-doing the same plan (2026-10-01).
	th := b.runningRepeat(req.ws.Dir, rest, count)
	joined := th != nil
	if !joined {
		th = b.startRepeat(req, rest, count, budgetFor(ctx))
	}
	horizon := fmt.Sprintf("%d rounds", th.target)
	if th.target == 0 {
		horizon = fmt.Sprintf("until stopped (hard cap %d)", repeatHardCap())
	}
	if joined {
		emit(fmt.Sprintf("**repeat thread %s is already running this task** - not starting a second one.\n\n", th.id))
	}
	// Queued behind other prompts, the loop runs detached and the queue
	// moves on: watching it held every later prompt for all its rounds -
	// the prompt typed after it waited behind five /frontier rounds
	// (2026-10-01).
	if ctx.Value(queuedKey{}) != nil {
		if !joined {
			emit(fmt.Sprintf("**repeat thread %s started** - %s, in the background\n\nTask: %s\n\n`/repeat watch %s` follows it, `/repeat finish` ends it after the current round.\n",
				th.id, horizon, promptPeek(rest), th.id))
		}
		finish()
		return true
	}
	if joined {
		b.repeatWatch(ctx, emit, status, req.ws.Dir, th.id)
		finish()
		return true
	}
	// The launching turn STAYS OPEN and streams the rounds. Requiring a second
	// command was the wrong call: someone who starts a loop expects to see it,
	// not to remember an incantation (2026-09-01 - a loop ran 15 rounds while
	// the user watched an empty screen). The thread is still detached, so Esc
	// only stops WATCHING: the loop continues and `/repeat stop` is typable
	// the moment the input is free.
	emit(fmt.Sprintf("**repeat thread %s started** - %s\n\nTask: %s\n\n"+
		"The running round's activity shows above as it happens; rounds appear below as they finish. "+
		"**Esc** stops watching (the loop keeps running). While you watch, the TUI queues what you type: "+
		"press Esc first, then `/repeat finish` (ends the loop once the current round completes; `wrapup` and `stop` are the same) or `/repeat show` - "+
		"or run `! captain stop` at any time.\n",
		th.id, horizon, promptPeek(rest)))
	b.repeatWatch(ctx, emit, status, req.ws.Dir, th.id)
	finish()
	return true
}

// repeatStopHTTP is the out-of-band stop. While a turn streams, the TUI QUEUES
// typed input - so `/repeat stop` cannot reach the brain until the stream ends
// (live 2026-09-01: "QUEUED /repeat stop is queued"). A loop you can watch must
// still be stoppable, so stopping is reachable over HTTP, from any terminal,
// with `captain stop`.
func (b *brain) repeatStopHTTP(w http.ResponseWriter, r *http.Request) {
	hard := r.URL.Query().Get("abort") == "1"
	// `captain stop` from a terminal stops that folder's threads; with no
	// folder named, every thread on the machine.
	dir, mine := workspaceFilter(r)
	id := "all"
	if !mine {
		dir, id = "", "everywhere"
	}
	msg := b.repeatStop(dir, id)
	if hard {
		msg = b.repeatAbort(dir, id)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "result": msg})
}

// repeatThreadStatus is one loop as GET /v1/repeat/status reports it.
type repeatThreadStatus struct {
	ID       string    `json:"id"`
	Dir      string    `json:"dir"`
	Origin   string    `json:"origin"`
	Task     string    `json:"task"`
	Target   int       `json:"target"` // 0 = until stopped
	Done     int       `json:"done"`
	Failed   int       `json:"failed"`
	InFlight bool      `json:"in_flight"`
	Stopped  bool      `json:"stopped"`
	Finished bool      `json:"finished"`
	Started  time.Time `json:"started"`
}

// repeatStatusHTTP lists the repeat threads, read-only: a status bar or a
// script can see what loops are running without driving one, which every
// other /v1/repeat endpoint does (stop stops, ctl answers a control word).
// GET /v1/repeat/status[?cwd=<dir>][&all=1] - cwd keeps the folder's own
// threads (those running in it or started from it), all=1 adds finished ones.
func (b *brain) repeatStatusHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "GET")
		return
	}
	dir, mine := workspaceFilter(r)
	all := r.URL.Query().Get("all") == "1"
	out := []repeatThreadStatus{}
	b.rmu.Lock()
	for k, th := range b.repeats { // not repeatState(): a read must not create the table
		if (th.finished && !all) || (mine && !th.matches(k, dir, "all")) {
			continue
		}
		out = append(out, repeatThreadStatus{ID: k, Dir: th.dir, Origin: th.origin, Task: th.task,
			Target: th.target, Done: th.done, Failed: th.failed, InFlight: th.inFlight,
			Stopped: th.stopped, Finished: th.finished, Started: th.started})
	}
	b.rmu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	writeJSON(w, http.StatusOK, map[string]any{"threads": out})
}

// repeatCtlHTTP is a control word typed while a watch streams. The TUI
// queues the typed turn behind the stream, so the plugin sends the word
// here the moment it is typed (chat.message fires before the queue); the
// answer goes back to the caller AND into the watching turn, where the
// user is looking (live 2026-09-13: "/repeat show is still queued").
// POST /v1/repeat/ctl?cwd=<dir> {"word":"show","arg":""}
func (b *brain) repeatCtlHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "POST")
		return
	}
	var req struct {
		Word string `json:"word"`
		Arg  string `json:"arg"`
		Text string `json:"text,omitempty"` // edit/add: the new prompt or the instruction to append
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid control request")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeErr(w, http.StatusBadRequest, "expected one request object")
		return
	}
	dir, mine := workspaceFilter(r)
	arg := strings.TrimSpace(req.Arg)
	if r.URL.Query().Has("thread") {
		id := r.URL.Query().Get("thread")
		if !repeatThreadID.MatchString(id) || !mine || !filepath.IsAbs(dir) || (arg != "" && arg != id) {
			writeErr(w, http.StatusBadRequest, "exact thread and absolute workspace required")
			return
		}
		b.rmu.Lock()
		th := b.repeatState()[id]
		matches := th != nil && th.belongs(dir)
		b.rmu.Unlock()
		if !matches {
			writeErr(w, http.StatusNotFound, "thread not found")
			return
		}
		arg = id
		if strings.EqualFold(strings.TrimSpace(req.Word), "status") {
			req.Word = "show"
		}
	}
	var msg string
	switch strings.ToLower(strings.TrimSpace(req.Word)) {
	case "show":
		msg = b.repeatShow(dir, arg)
	case "status":
		msg = b.repeatStatus(dir)
	case "stop", "finish", "wrapup":
		msg = b.repeatStop(dir, arg)
	case "abort":
		msg = b.repeatAbort(dir, arg)
	case "edit", "add":
		text := strings.TrimSpace(req.Text)
		if text == "" {
			writeErr(w, http.StatusBadRequest, "edit and add need text")
			return
		}
		msg = b.repeatEdit(dir, arg, strings.ToLower(strings.TrimSpace(req.Word)), text)
	default:
		writeErr(w, 400, "unknown control word "+req.Word)
		return
	}
	watched := b.repeatNote(dir, arg, msg)
	writeJSON(w, 200, map[string]any{"ok": true, "result": msg, "watched": watched})
}

// repeatNote hands a control answer to the thread a watcher may be showing;
// reports whether such a thread exists (a watcher prints it in place).
func (b *brain) repeatNote(dir, id, msg string) bool {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	var pick *repeatThread
	for k, th := range b.repeatState() {
		if th.matches(k, dir, id) && (pick == nil || th.started.After(pick.started)) {
			pick = th
		}
	}
	if pick == nil {
		return false
	}
	pick.notes = append(pick.notes, msg)
	if len(pick.notes) > 8 {
		pick.notes = pick.notes[len(pick.notes)-8:]
	}
	pick.noteSeq++
	return !pick.finished
}

// repeatNotice announces rounds that finished since the last turn, once each,
// on the progress channel - the same discipline as /parallel: visible for
// supervision, never spliced into an unrelated answer.
func (b *brain) repeatNotice(dir string) string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	var lines []string
	for id, th := range b.repeatState() {
		if !th.belongs(dir) {
			continue // another TUI's loop: its rounds are announced there
		}
		for i := range th.rounds {
			r := &th.rounds[i]
			if r.shown {
				continue
			}
			r.shown = true
			switch {
			case r.err != "":
				lines = append(lines, fmt.Sprintf("✗ %s %s failed after %s - %s",
					id, r.title(), r.dur.Round(time.Second), promptPeek(r.err)))
			case r.noop:
				lines = append(lines, fmt.Sprintf("○ %s %s deferred after %s (no work done) - the next round is told to do it: %s",
					id, r.title(), r.dur.Round(time.Second), promptPeek(r.summary)))
			default:
				lines = append(lines, fmt.Sprintf("✓ %s %s in %s: %s",
					id, r.title(), r.dur.Round(time.Second), promptPeek(r.summary)))
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n(`/repeat show` for the full round outputs)\n"
}

// repeatWatch streams rounds into the TUI as they finish.
//
// Round notices ride the next turn's progress channel, which means a loop
// whose rounds take 15 minutes only reports when the user happens to type -
// useless for supervision (2026-08-31). This keeps ONE turn open and emits
// each round as it lands. The thread stays detached: interrupting the watch
// (Esc) frees the input without stopping the loop, which is exactly why
// /repeat was detached in the first place.
// repeatWatch streams a thread to the turn that watches it: each finished
// round as text, and - between rounds - the running round's progress on the
// status channel, so the watcher sees the worker work rather than a silent
// wait it cannot interrupt (typed input is queued while a turn streams).
func (b *brain) repeatWatch(ctx context.Context, emit, status func(string), dir, id string) {
	pick := func() *repeatThread {
		b.rmu.Lock()
		defer b.rmu.Unlock()
		var t *repeatThread
		for k, th := range b.repeatState() {
			if th.matches(k, dir, id) {
				if t == nil || th.started.After(t.started) {
					t = th
				}
			}
		}
		return t
	}
	th := pick()
	if th == nil {
		emit("no repeat thread to watch (`/repeat status`).")
		return
	}
	emit(fmt.Sprintf("**watching %s** - the running round's activity shows above, rounds appear here as they finish. Esc to stop watching; the loop keeps running (typed input is queued until then; `! captain stop` works at any time).\n\nTask: %s\n",
		th.id, promptPeek(th.task)))

	sent := 0
	shown := 0 // th.liveSeq up to which progress has been forwarded
	noted := 0 // th.noteSeq up to which control answers have been printed
	var filter watchFilter
	round, roundFrom := -1, time.Time{} // the round the filter serves
	for {
		b.rmu.Lock()
		rounds := append([]roundRecord(nil), th.rounds...)
		done, finished := th.done, th.finished
		ended, endedFrom := filter, roundFrom // the round that just finished, if done moved on
		if done != round {
			filter.reset()
		} else {
			ended.held = 0
		}
		endedRound := round
		round = done
		if th.roundFrom.After(roundFrom) { // the next round starts after the last one's summary
			roundFrom = th.roundFrom
		}
		var fresh []string
		if status != nil && th.liveSeq > shown {
			n := th.liveSeq - shown
			if n > len(th.live) {
				n = len(th.live)
			}
			fresh = append(fresh, th.live[len(th.live)-n:]...)
			shown = th.liveSeq
		}
		var notes []string
		if th.noteSeq > noted {
			notes = append(notes, th.notes[len(th.notes)-(th.noteSeq-noted):]...)
			noted = th.noteSeq
		}
		b.rmu.Unlock()
		if note := ended.heldNote(endedFrom); note != "" && status != nil {
			status(fmt.Sprintf("%s %d · %s\n", th.unit(), endedRound+1, note))
		}
		for _, n := range notes {
			emit("\n---\n\n" + n + "\n")
		}
		for _, s := range fresh {
			s = strings.TrimSpace(s)
			// The round's own feed header ("**captain · claude**") and the
			// reroute marker are not activity.
			if s == "" || strings.HasPrefix(s, "**captain") || strings.HasPrefix(s, "captain ·") || !filter.keep(s) {
				continue
			}
			status(fmt.Sprintf("%s %d · %s\n", th.unit(), done+1, s)) // one line each: the TUI concatenates deltas
		}

		// rounds is a sliding window; index by round number, not position.
		for _, r := range rounds {
			if r.n <= sent {
				continue
			}
			sent = r.n
			if r.err != "" {
				emit(fmt.Sprintf("\n---\n\n**%s** ✗ failed after %s\n\n%s\n",
					r.title(), r.dur.Round(time.Second), promptPeek(r.err)))
				continue
			}
			if r.noop {
				emit(fmt.Sprintf("\n---\n\n**%s** ○ deferred after %s - no work done; the next round is told to do it\n\n%s\n",
					r.title(), r.dur.Round(time.Second), r.summary))
				continue
			}
			emit(fmt.Sprintf("\n---\n\n**%s** ✓ %s · %s\n\n%s\n\n_(full output: `/repeat show`)_\n",
				r.title(), r.at.Format("15:04:05"), r.dur.Round(time.Second), r.summary))
		}
		// The roadmap brief: one after every few rounds, and the loop's
		// closing one, written where the rounds ran (brain_roadmap.go).
		b.rmu.Lock()
		ranIn := th.dir
		b.rmu.Unlock()
		if n := b.briefNotice(ranIn); n != "" {
			emit("\n---\n\n" + n)
		}
		if finished {
			why, final := "", ""
			b.rmu.Lock()
			if th.stopReason != "" {
				why = " - " + th.stopReason
			}
			if th.program != nil {
				final = th.final
			}
			b.rmu.Unlock()
			emit(fmt.Sprintf("\n---\n\n**%s finished** - %d %s(s) total%s.\n", th.id, done, th.unit(), why))
			if strings.TrimSpace(final) != "" {
				if len(final) > programFinalChars {
					final = captaincode.CutHead(final, programFinalChars) + "\n…[truncated - full text in `captain show`]"
				}
				emit("\n**Last turn's answer:**\n\n" + final + "\n")
			}
			return
		}
		// The loop waits for a decision record that the TUI took and queued
		// behind this watch: the watch ends so the record can run, and the
		// loop goes on after it (brain_recordfirst.go).
		b.rmu.Lock()
		waiting := th.awaitRecord != ""
		b.rmu.Unlock()
		if waiting && b.inbox.handedRecordStuck(dir) {
			emit(fmt.Sprintf("\n---\n\n**watch paused** - %s waits for a decision record that is queued behind this watch, so the watch ends to let it run. The loop goes on once it is recorded; `/repeat watch %s` follows it again.\n",
				th.id, th.id))
			return
		}
		select {
		case <-ctx.Done(): // the user stopped watching; the loop continues
			return
		case <-time.After(time.Second):
		}
	}
}

// repeatShow prints what recent rounds actually did, in the TUI.
func (b *brain) repeatShow(dir, id string) string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	st := b.repeatState()
	var pick *repeatThread
	for k, th := range st {
		if th.matches(k, dir, id) {
			if pick == nil || th.started.After(pick.started) {
				pick = th
			}
		}
	}
	if pick == nil || len(pick.rounds) == 0 {
		return "no completed rounds yet (`/repeat status` for thread state)."
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "### %s - last %d %s(s)\n\nTask: %s\n", pick.id, len(pick.rounds), pick.unit(), promptPeek(pick.task))
	for _, r := range pick.rounds {
		fmt.Fprintf(&sb, "\n---\n\n**%s** · %s · %s\n\n", r.title(), r.at.Format("15:04:05"), r.dur.Round(time.Second))
		if r.err != "" {
			fmt.Fprintf(&sb, "✗ %s\n", r.err)
			continue
		}
		if r.summary != "" {
			fmt.Fprintf(&sb, "**did:** %s\n\n", r.summary)
		}
		sb.WriteString(r.text + "\n")
	}
	return sb.String()
}

func (b *brain) repeatStatus(dir string) string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	st := b.repeatState()
	mine, elsewhere := 0, 0
	for _, th := range st {
		if th.belongs(dir) {
			mine++
		} else {
			elsewhere++
		}
	}
	if mine == 0 {
		msg := "no repeat threads running in this folder.\n\nStart one with `/repeat 10 <prompt>` (or `/repeat <prompt>` for an open-ended thread)."
		if elsewhere > 0 {
			msg += fmt.Sprintf("\n\n(%d thread(s) run in other folders; `/repeat status` there lists them.)", elsewhere)
		}
		return msg
	}
	var sb strings.Builder
	sb.WriteString("### repeat threads\n\n")
	for _, th := range st {
		if !th.belongs(dir) {
			continue
		}
		target := fmt.Sprintf("%d", th.target)
		if th.target == 0 {
			target = "∞"
		}
		state := "running"
		if th.finished {
			state = "finished"
		}
		edited := ""
		if th.edits > 0 {
			edited = fmt.Sprintf(" · prompt edited %d×", th.edits)
		}
		fmt.Fprintf(&sb, "- **%s** - %s · %d/%s done, %d failed · %s%s\n  %s\n",
			th.id, state, th.done, target, th.failed,
			time.Since(th.started).Round(time.Second), edited, promptPeek(th.task))
		if th.origin != "" && filepath.Clean(th.origin) != filepath.Clean(th.dir) {
			if filepath.Clean(dir) == filepath.Clean(th.origin) {
				fmt.Fprintf(&sb, "  runs in `%s` (the task names it)\n", th.dir)
			} else {
				fmt.Fprintf(&sb, "  started from `%s`\n", th.origin)
			}
		}
		if th.awaitRecord != "" {
			fmt.Fprintf(&sb, "  waiting for the decision record before %s %d: %s\n", th.unit(), th.done+1, th.awaitRecord)
		}
		if th.stopReason != "" {
			fmt.Fprintf(&sb, "  stopped: %s\n", th.stopReason)
		}
		if th.lastErr != "" {
			fmt.Fprintf(&sb, "  last error: %s\n", promptPeek(th.lastErr))
		}
		for _, r := range th.rounds { // what each recent round actually did
			mark := "✓"
			if r.err != "" {
				mark = "✗"
			} else if r.noop {
				mark = "○" // deferred: no work done
			}
			gist := r.summary
			if r.err != "" {
				gist = r.err
			}
			fmt.Fprintf(&sb, "    %s %s · %s · %s\n", mark, r.title(),
				r.dur.Round(time.Second), promptPeek(gist))
		}
	}
	if elsewhere > 0 {
		fmt.Fprintf(&sb, "\n(%d thread(s) run in other folders.)\n", elsewhere)
	}
	sb.WriteString("\n`/repeat watch` follows rounds live · `/repeat show` prints them in full · `/repeat finish` (or `wrapup`, `stop`) ends the loop once the current round completes · `/repeat abort` kills it now.")
	return sb.String()
}

// belongs: the thread is listed, announced and controlled in both the folder
// it runs in and the TUI that started it. Live 2026-10-21: a loop whose
// task named another repository ran there, and `/repeat finish` typed in its TUI
// answered "nothing to stop".
func (th *repeatThread) belongs(dir string) bool {
	dir = filepath.Clean(dir)
	return filepath.Clean(th.dir) == dir || (th.origin != "" && filepath.Clean(th.origin) == dir)
}

// matches is threadMatches over both of the thread's folders.
func (th *repeatThread) matches(threadID, dir, id string) bool {
	return threadMatches(th.dir, threadID, dir, id) || (th.origin != "" && threadMatches(th.origin, threadID, dir, id))
}

// threadMatches is the selection rule shared by /repeat and /parallel: an
// explicit id names one thread wherever it runs; "", "last" and "all" mean
// this folder's threads; "everywhere" is the machine-wide stop.
func threadMatches(threadDir, threadID, dir, id string) bool {
	switch id {
	case "", "last", "all":
		return threadDir == dir
	case "everywhere":
		return true
	}
	return threadID == id
}

// firstLine is the one-line gist of a round for the status digest.
func firstLine(text, err string) string {
	if err != "" {
		return err
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	return "(no output)"
}

func (b *brain) repeatStop(dir, id string) string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	st := b.repeatState()
	var stopped []string
	for k, th := range st {
		if th.finished {
			continue
		}
		if th.matches(k, dir, id) {
			// Graceful by default: cancelling the context would abort the round
			// in flight, and that round is usually the expensive one. Live
			// 2026-08-31: a stop killed a 25-minute claude round mid-work and
			// the thread ended 0/∞ done. `/repeat abort` is the hard version.
			th.stopped = true
			stopped = append(stopped, fmt.Sprintf("%s (%d done)", k, th.done))
		}
	}
	if len(stopped) == 0 {
		return "nothing to stop - no repeat thread is running (`/repeat status` to check)."
	}
	return "finishing: " + strings.Join(stopped, ", ") +
		"\n\nThe round in flight is left to finish - its work is kept and shown with `/repeat show`. No new round starts." +
		"\nUse `/repeat abort` to kill the running round instead."
}

// withRoundTask is the conversation with its last user turn replaced by a
// round's task.
func withRoundTask(msgs []oaiMessage, text string) []oaiMessage {
	out := append([]oaiMessage(nil), msgs...)
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role == "user" || out[i].Role == "" {
			out[i] = oaiMessage{Role: "user", Content: jsonString(text)}
			break
		}
	}
	return out
}

// repeatEdit changes a running loop's prompt for its next rounds: "edit"
// replaces it, "add" appends an instruction. The round in flight keeps the
// prompt it started with. An edit without a leading directive keeps the
// old one (/frontier, /team, a leg), so the loop stays on its lane.
func (b *brain) repeatEdit(dir, id, word, text string) string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	var hits []*repeatThread
	for k, th := range b.repeatState() {
		if th.finished || th.stopped || th.program != nil || th.steps != nil {
			continue
		}
		if th.matches(k, dir, id) {
			hits = append(hits, th)
		}
	}
	switch {
	case len(hits) == 0:
		return "no running repeat thread to edit here (`/repeat status` to check)."
	case len(hits) > 1:
		ids := make([]string, 0, len(hits))
		for _, th := range hits {
			ids = append(ids, th.id)
		}
		sort.Strings(ids)
		return fmt.Sprintf("%d repeat threads run here: name one, `/repeat %s %s: …` (%s).", len(hits), word, ids[0], strings.Join(ids, ", "))
	}
	th := hits[0]
	if word == "add" {
		th.task = strings.TrimRight(th.task, " \n") + "\n\n" + text
	} else {
		if lead := leadingDirectives(th.task); lead != "" && leadingDirectives(text) == "" {
			text = lead + " " + text
		}
		th.task = text
		th.model = modelForTask(text, th.baseModel)
	}
	if th.typed != "" {
		th.typed = repeatTyped(th.target, th.task) // a Reuse of a later round gets the loop as it now runs
	}
	th.edits++
	fmt.Printf("captain brain: repeat %s prompt %sed (edit %d) - %s\n", th.id, word, th.edits, promptPeek(th.task))
	next := th.done + 1
	if th.inFlight {
		next++ // round done+1 is running with the old prompt
	}
	verb := "replaced"
	if word == "add" {
		verb = "extended"
	}
	return fmt.Sprintf("%s: prompt %s. Round %d and later run it; the round in flight keeps the prompt it started with.\n\nPrompt now: %s",
		th.id, verb, next, promptPeek(th.task))
}

// leadingDirectives is the run of /frontier, /team, /quality, leg … words a
// prompt opens with ("" when it opens with plain text).
func leadingDirectives(task string) string {
	t := strings.TrimSpace(task)
	var words []string
	for {
		m := captainDirective.FindString(t)
		if m == "" {
			return strings.Join(words, " ")
		}
		words = append(words, strings.TrimRight(strings.TrimSpace(m), ":"))
		t = t[len(m):]
	}
}

// repeatAbort is the hard stop: cancel the round in flight too.
func (b *brain) repeatAbort(dir, id string) string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	var killed []string
	for k, th := range b.repeatState() {
		if th.finished {
			continue
		}
		if th.matches(k, dir, id) {
			th.stopped = true
			th.cancel()
			th.finished = true
			killed = append(killed, k)
		}
	}
	if len(killed) == 0 {
		return "nothing to abort."
	}
	return "aborted (round in flight cancelled, its work lost): " + strings.Join(killed, ", ")
}

// startRepeat registers and launches a detached thread.
func (b *brain) startRepeat(req oaiChatReq, task string, count int, budget *runBudget) *repeatThread {
	ctx, cancel := context.WithCancel(withBudget(context.Background(), budget))
	th := &repeatThread{
		budget:    budget,
		id:        newRepeatID(),
		dir:       req.ws.Dir,
		origin:    req.ws.Origin,
		task:      task,
		typed:     req.ws.Typed,
		baseModel: req.Model,
		model:     modelForTask(task, req.Model),
		target:    count,
		started:   time.Now(),
		cancel:    cancel,
	}
	th.carried = priorRounds(th.dir, task, th.started)
	b.rmu.Lock()
	b.repeatState()[th.id] = th
	b.rmu.Unlock()

	// The iteration request replays the conversation with the /repeat directive
	// stripped from the last user turn - the worker must see the task, never
	// the control word.
	// Streaming, so the round's progress lines exist to be captured and shown
	// to a watcher; the captureWriter folds the stream back into one answer.
	iter := oaiChatReq{Model: th.model, Stream: true, Messages: append([]oaiMessage(nil), req.Messages...), ws: req.ws}
	iter.Messages = withRoundTask(iter.Messages, task+roundContract)
	fmt.Printf("captain brain: repeat %s started (target=%d) - %s\n", th.id, count, promptPeek(task))
	b.detached.Add(1)
	go func() {
		defer b.detached.Done()
		b.runRepeat(ctx, th, iter)
	}()
	return th
}

// roundTask is the next round's task: the prompt as it is now, what a round
// is, the repository's latest answered decisions, and what the earlier
// rounds did. Called under rmu.
func (th *repeatThread) roundTask(decisionContext string) string {
	text := th.task + roundContract + decisionContext + th.roundsSoFar()
	// A round that deferred is not a state the next round may inherit
	// silently: name it, in the task itself.
	if n := len(th.rounds); n > 0 && th.rounds[n-1].noop {
		prev := th.rounds[n-1]
		text += fmt.Sprintf("\n\n[captain] Round %d of this task returned no work: %q. Whatever it was waiting for is gone with it. Do the step it deferred, now.", prev.n, promptPeek(captaincode.QuoteRecordMarkers(prev.text)))
	}
	return text
}

func (b *brain) runRepeat(ctx context.Context, th *repeatThread, iter oaiChatReq) {
	cap := th.target
	if cap == 0 || cap > repeatHardCap() {
		cap = repeatHardCap()
	}
	recordSkip := map[string]bool{} // records waited for past repeatRecordWait
	for i := 0; i < cap; i++ {
		b.rmu.Lock()
		halted := th.stopped
		b.rmu.Unlock()
		if halted || ctx.Err() != nil {
			break
		}
		// A decision the user answered for this repository is recorded
		// before the round is built, so the round reads the answer.
		if !b.awaitRecords(ctx, th, iter.ws.Dir, recordSkip) {
			break
		}
		// P8 step 3. The round starts from the current brief. The read is
		// outside the lock: it walks the repository. A new /repeat overrides
		// the stop for its first round (i == 0). A later round does not
		// start when every open item waits for the user. The read makes no
		// model call. It does not take a run-budget turn.
		// The brief is the roadmap of the folder the round runs in. A task
		// that names one other repository reads that repository. The
		// choice is the same one followTask makes. Both drop the round
		// contract and every block after it, so a name in the decision
		// list, an earlier round, or the brief cannot move the round.
		b.rmu.Lock()
		taskNow := taskBeforeRepeatBrief(th.task)
		b.rmu.Unlock()
		work, _ := routedWorkspace(iter.ws, taskNow)
		briefText, waits, why := b.roundBriefFor(ctx, work.Dir)
		if i > 0 && waits {
			b.stopForBrief(th, why)
			break
		}
		if !th.budget.take() {
			b.rmu.Lock()
			th.stopReason = fmt.Sprintf("run budget spent: this prompt and the loops it started ran %d turns (CAPTAIN_RUN_BUDGET)", th.budget.size())
			b.rmu.Unlock()
			fmt.Printf("captain brain: repeat %s stopped - %s\n", th.id, th.stopReason)
			break
		}
		// Every few rounds the loop writes a roadmap brief, in the
		// background, when the next round is about to start. The closing
		// brief covers the loop as a whole (brain_roadmap.go).
		if every := briefEvery(); every > 0 && i > 0 && i%every == 0 {
			go b.writeBrief(iter.ws.Dir, every, "runs", true)
		}
		decisionContext := repeatDecisionContext(iter.ws.Dir)
		start := time.Now()
		b.rmu.Lock()
		th.live, th.roundFrom, th.inFlight = nil, start, true
		// Each round is built from the thread's prompt as it is now: an edit
		// typed during a round applies from the next one (2 Nov: a ten-round
		// loop of 2-4 h rounds could only be changed by stopping it).
		round := iter
		round.Model = th.model
		round.ws.Typed = th.typed
		taskText := th.roundTask(decisionContext) + formatRepeatBriefContext(briefText, i == 0 && waits)
		round.Messages = withRoundTask(iter.Messages, taskText)
		b.lastRoundTask = taskText
		b.rmu.Unlock()
		rec := &captureWriter{onStatus: func(s string) {
			b.rmu.Lock()
			th.live = append(th.live, s)
			th.liveSeq++
			if len(th.live) > repeatLiveKeep {
				th.live = th.live[len(th.live)-repeatLiveKeep:]
			}
			b.rmu.Unlock()
		}}
		outcome := &turnOutcome{}
		func() {
			defer func() { // an iteration must never take the brain down
				if r := recover(); r != nil {
					b.rmu.Lock()
					th.failed, th.lastErr = th.failed+1, fmt.Sprintf("panic: %v", r)
					b.rmu.Unlock()
				}
			}()
			if b.chatFn != nil { // test seam
				b.chatFn(rec)
				return
			}
			b.chatCompletions(rec, chatRequestFrom(context.WithValue(ctx, turnOutcomeKey{}, outcome), round))
		}()

		text, errText := rec.answer()
		b.rmu.Lock()
		th.done++
		th.inFlight = false
		if errText != "" || rec.status >= 400 || rec.status == 0 {
			th.failed++
			th.lastErr = promptPeek(errText)
		} else {
			th.failed = 0 // consecutive-failure counter
		}
		full := text
		if len(text) > repeatRoundChars {
			text = text[:repeatRoundChars] + "\n…[truncated - full text in `captain show`]"
		}
		task := th.task
		b.rmu.Unlock()
		digest, final := "", ""
		if errText == "" {
			// Outside the lock: it reads history and makes calls.
			final = roundFinal(task, start)
			digest = b.roundSummary(iter.ws.Dir, task, full, final)
			ended := time.Now()
			b.keepRoundDigest(iter.ws.Dir, start, ended, task, digest)
		}
		if strings.TrimSpace(final) == "" {
			final = full
		}
		b.rmu.Lock()
		th.carryRound(th.done, digest, final, errText)
		noop := errText == "" && roundDeferred(text)
		th.rounds = append(th.rounds, roundRecord{n: th.done, at: start,
			dur: time.Since(start), text: text, summary: digest, err: errText, noop: noop})
		if noop {
			noteFailure(iter.ws, fmt.Sprintf("/repeat round %d of %q deferred instead of working (%s): a headless round cannot wait for a later wakeup; do the step inside the round",
				th.done, promptPeek(th.task), promptPeek(text)))
		}
		if len(th.rounds) > repeatRoundKeep {
			th.rounds = th.rounds[len(th.rounds)-repeatRoundKeep:]
		}
		done, failed := th.done, th.failed
		b.rmu.Unlock()

		fmt.Printf("captain brain: repeat %s iteration %d/%v done in %s (status %d)\n",
			th.id, done, targetLabel(th.target), time.Since(start).Round(time.Second), rec.status)
		b.pushActivity(activity{Dir: iter.ws.Dir, Kind: "done", Leg: "repeat", Model: "repeat",
			Text: fmt.Sprintf("%s iteration %d: %s", th.id, done, promptPeek(th.task)),
			Ms:   time.Since(start).Milliseconds()})

		// A leg the user named is not logged in: every later round would
		// fail the same way, so the loop stops now and says what to run.
		if lerr := outcome.loginErr(); lerr != nil {
			b.rmu.Lock()
			th.stopReason = lerr.Error()
			th.lastErr = promptPeek(lerr.Error())
			b.rmu.Unlock()
			fmt.Printf("captain brain: repeat %s stopped after round %d - %v\n", th.id, done, lerr)
			break
		}
		b.rmu.Lock()
		halted = th.stopped
		b.rmu.Unlock()
		if halted {
			fmt.Printf("captain brain: repeat %s stopped after round %d (graceful)\n", th.id, done)
			break
		}
		if failed >= repeatMaxFails {
			fmt.Printf("captain brain: repeat %s stopped - %d consecutive failures\n", th.id, failed)
			break
		}
		// No-progress stop: two rounds saying the same thing mean the loop has
		// nothing left to do. Compared on the round TEXT, not the summary,
		// because the summary is itself a model call that rewords itself.
		b.rmu.Lock()
		var prev, last string
		if n := len(th.rounds); n >= 2 {
			prev, last = th.rounds[n-2].text, th.rounds[n-1].text
		}
		b.rmu.Unlock()
		if same, score := roundsAreNearIdentical(prev, last); same {
			reason := fmt.Sprintf("no progress: rounds %d and %d were %.0f%% identical", done-1, done, score*100)
			b.rmu.Lock()
			th.stopReason = reason
			b.rmu.Unlock()
			fmt.Printf("captain brain: repeat %s stopped - %s\n", th.id, reason)
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(repeatPause):
		}
	}
	// The loop's closing brief, before the loop reads as finished: a
	// watcher prints it ahead of the loop's last line.
	b.rmu.Lock()
	ranIn, ran := th.dir, th.done
	b.rmu.Unlock()
	b.loopBrief(ranIn, ran)
	b.rmu.Lock()
	th.finished = true
	b.rmu.Unlock()
	fmt.Printf("captain brain: repeat %s finished (%d iterations)\n", th.id, th.done)
}

func targetLabel(n int) any {
	if n == 0 {
		return "∞"
	}
	return n
}

// noDedupeKey marks an internally-generated turn: every repeat iteration is
// real work, so it must never ATTACH to the previous iteration's cached answer
// (solo dedupe would otherwise replay it for soloResultTTL).
type noDedupeKey struct{}

// jsonString renders a Go string as a JSON message content value.
func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// chatRequestFrom builds the internal POST that drives one iteration. The
// thread's context rides along, so `/repeat stop` also cancels the iteration
// currently in flight at the HTTP layer.
func chatRequestFrom(ctx context.Context, req oaiChatReq) *http.Request {
	body, _ := json.Marshal(req)
	if req.ws.PresenceID != "" {
		ctx = context.WithValue(ctx, presenceRoundKey{}, req.ws.PresenceID)
	}
	if req.ws.Origin != "" {
		// The header carries only the folder the round runs in. Without the
		// origin, a round whose task moved it (followTask) reported that
		// folder as its TUI: /v1/workers and a dashboard showed a loop's worker
		// under the other repository (live 2026-10-21).
		ctx = context.WithValue(ctx, originKey{}, req.ws.Origin)
	}
	if req.ws.Typed != "" {
		// The round's worker logs name the prompt the user typed, not the
		// round's stripped task (workerlog.go typedLine).
		ctx = context.WithValue(ctx, typedKey{}, req.ws.Typed)
	}
	r, _ := http.NewRequestWithContext(context.WithValue(ctx, noDedupeKey{}, true),
		http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(workspaceHeader, req.ws.Dir) // a detached round stays in the folder that started it
	return r
}

// originKey carries a detached round's TUI folder into its turn. A context
// value, not a header: only the brain's own rounds can set it.
type originKey struct{}

// typedKey carries the prompt the user typed into a detached round's turn,
// as originKey carries its folder.
type typedKey struct{}

// discardWriter is an http.ResponseWriter for detached runs: the turn that
// launched the thread is long gone, so an iteration's bytes have nowhere to
// stream. The body is kept only to report an error back through the thread.
type discardWriter struct {
	hdr    http.Header
	status int
	body   strings.Builder
}

func (d *discardWriter) Header() http.Header {
	if d.hdr == nil {
		d.hdr = http.Header{}
	}
	return d.hdr
}
func (d *discardWriter) WriteHeader(s int) {
	if d.status == 0 {
		d.status = s
	}
}
func (d *discardWriter) Write(p []byte) (int, error) {
	if d.status == 0 {
		d.status = 200
	}
	if d.body.Len() < 4096 { // enough to carry an error message
		d.body.Write(p)
	}
	return len(p), nil
}

// modelForTask derives the dispatch model from a task's own leading directive.
//
// Normally the FORK parses "/team", "/frontier" and forced-leg prefixes and
// sends the right `model` field; the brain only ever sees the result. A
// detached iteration (/repeat, /parallel) is built inside the brain, so nobody
// does that parsing for it - the task text kept its "/team" while the request
// carried whatever model the launching turn happened to use, and
// stripCaptainDirectives then removed the prefix. Live 2026-08-31:
// "/repeat /team /quality continue the implementation…" ran as a SOLO claude
// turn, 24 minutes, zero iterations completed. Preferences like /quality are
// read further down by each path (teamPrefer), so only the MODEL is resolved
// here.
func modelForTask(task, fallback string) string {
	if leg, _, ok := captaincode.MaxCLITask(task); ok {
		return string(leg)
	}
	t := strings.TrimSpace(task)
	for {
		m := captainDirective.FindString(t)
		if m == "" {
			return fallback
		}
		word := strings.ToLower(strings.Trim(strings.TrimSpace(m), "/: \t"))
		switch word {
		case "team", "frontier":
			return word
		case "quality", "q", "best", "speed", "fast", "save", "cheap":
			t = strings.TrimSpace(t[len(m):]) // a preference, keep looking
			continue
		default:
			if captaincode.KnownLeg(captaincode.Leg(word)) {
				return word
			}
			return fallback
		}
	}
}

// ── no-progress stop ─────────────────────────────────────────────────────────
// The consecutive-failure guard catches a loop that is breaking. It does not
// catch a loop that is SUCCEEDING at nothing: on 2026-08-31 an open-ended
// `/repeat /team …until the backlog is empty` ran 22 rounds over 3h50m and
// spent an entire OpenRouter balance, and from round ~15 its own output said
// the backlog was already empty. Every round succeeded, so nothing stopped it.
//
// Two rounds that say the same thing are the signal: the work is done, or the
// goal has no machine-checkable stop condition. Either way, continuing costs
// money and produces nothing.

// repeatSimilarity is the threshold above which two rounds count as saying the
// same thing. CAPTAIN_REPEAT_SIMILARITY overrides; 0 disables the guard.
func repeatSimilarity() float64 {
	if v := strings.TrimSpace(os.Getenv("CAPTAIN_REPEAT_SIMILARITY")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f <= 1 {
			return f
		}
	}
	return 0.85
}

// repeatMinJudgeable is the shortest normalised answer worth comparing. Two
// one-word rounds are a failure signature, not evidence about progress.
const repeatMinJudgeable = 40

// normalizeRound strips what changes between rounds without meaning anything:
// case, whitespace, punctuation, and digits (timestamps, counters, "pass 3").
func normalizeRound(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := true
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			space = false
		default:
			if !space {
				b.WriteByte(' ')
				space = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// trigrams is the character-trigram set of a normalised string.
func trigrams(s string) map[string]struct{} {
	out := make(map[string]struct{}, len(s))
	for i := 0; i+3 <= len(s); i++ {
		out[s[i:i+3]] = struct{}{}
	}
	return out
}

// roundsAreNearIdentical reports whether two rounds said the same thing, and
// the similarity that decided it. Trigrams rather than equality because a model
// rephrases itself every time it repeats itself.
func roundsAreNearIdentical(a, b string) (bool, float64) {
	na, nb := normalizeRound(a), normalizeRound(b)
	if len(na) < repeatMinJudgeable || len(nb) < repeatMinJudgeable {
		return false, 0
	}
	ta, tb := trigrams(na), trigrams(nb)
	if len(ta) == 0 || len(tb) == 0 {
		return false, 0
	}
	shared := 0
	for t := range ta {
		if _, ok := tb[t]; ok {
			shared++
		}
	}
	union := len(ta) + len(tb) - shared
	if union == 0 {
		return false, 0
	}
	score := float64(shared) / float64(union)
	threshold := repeatSimilarity()
	if threshold <= 0 {
		return false, score
	}
	return score >= threshold, score
}

var repeatThreadID = regexp.MustCompile(`^rp_[A-Za-z0-9_-]{1,128}$`)

func newRepeatID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return "rp_" + hex.EncodeToString(id[:])
}

// repeatTyped is the /repeat line that would start a loop on task: what an
// edited loop's rounds log as typed.
func repeatTyped(count int, task string) string {
	if count > 0 {
		return fmt.Sprintf("/repeat %d %s", count, task)
	}
	return "/repeat " + task
}
