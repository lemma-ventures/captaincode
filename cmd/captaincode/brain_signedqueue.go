package main

// The signed-prompt queue (operator decision, 23 Oct); brain_queue.go is the
// TUI's own queue of typed prompts, a different thing. A signed prompt the
// brain accepts is written to ~/.captaincode/queue/pending, so it survives a
// brain restart, and is handed to the folder's TUI as before. When no TUI for
// that folder takes it within sqHeadlessAfter, the brain runs it itself as
// a typed turn in that folder: no Galaxy, no open TUI needed; its output is a
// run log like any other. A hub's link will write to the same queue.
//
//	captain queue                list pending, failed and recent entries
//	captain queue show ID        one entry
//	captain queue drop ID        remove a pending entry; it is not run
//
// A run that fails before doing any work (a dead login, a provider down, a
// worker that fails within seconds with no answer) leaves its prompt
// pending with the failure, and the brain tries it again after a backoff;
// after sqMaxAttempts it moves to failed, not done (sqRetryLater).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	pres "github.com/lemma-ventures/captaincode/internal/presence"
	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// sqEntry is one signed prompt, by the inbox item ID it was handed as.
type sqEntry struct {
	ID       string                       `json:"id"`
	PromptID string                       `json:"prompt_id,omitempty"`
	Folder   string                       `json:"folder,omitempty"`
	Grant    string                       `json:"grant"`
	Dir      string                       `json:"dir"`
	Text     string                       `json:"text"`
	At       time.Time                    `json:"at"`
	Hold     bool                         `json:"hold,omitempty"`
	Done     string                       `json:"done,omitempty"` // tui, headless, dropped, expired, failed
	DoneAt   time.Time                    `json:"done_at,omitempty"`
	Result   string                       `json:"result,omitempty"`
	Summary  *captaincode.LinkTurnSummary `json:"summary,omitempty"`
	// Failures counts the runs that failed before doing any work;
	// LastError is the latest one's error, RetryAt when the next try may
	// start.
	Failures  int       `json:"failures,omitempty"`
	LastError string    `json:"last_error,omitempty"`
	RetryAt   time.Time `json:"retry_at,omitempty"`
}

var (
	// sqHeadlessAfter: how long a signed prompt waits for its TUI.
	sqHeadlessAfter = time.Minute
	// sqTUIWindow: a TUI that polled its inbox this recently is open.
	sqTUIWindow = 20 * time.Second
	sqTick      = 5 * time.Second
	// sqRetryAfter: the wait before the next try of a prompt whose run
	// failed before doing any work, times the failures so far.
	sqRetryAfter = 2 * time.Minute
	// sqQuickFail: a failed run shorter than this did no work.
	sqQuickFail = 10 * time.Second
)

// sqMaxAttempts: the runs a signed prompt gets before it is failed.
const sqMaxAttempts = 3

func sqRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".captaincode", "queue")
}

func sqWrite(state string, e sqEntry) error {
	dir := filepath.Join(sqRoot(), state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+e.ID+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, e.ID+".json"))
}

func sqRead(state, id string) (sqEntry, bool) {
	var e sqEntry
	raw, err := os.ReadFile(filepath.Join(sqRoot(), state, id+".json"))
	if err != nil || json.Unmarshal(raw, &e) != nil {
		return e, false
	}
	return e, true
}

// sqList lists one state's entries, oldest first.
func sqList(state string) []sqEntry {
	files, _ := filepath.Glob(filepath.Join(sqRoot(), state, "*.json"))
	var out []sqEntry
	for _, f := range files {
		if e, ok := sqRead(state, strings.TrimSuffix(filepath.Base(f), ".json")); ok {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Claim the pending file by rename before publishing a terminal result. A
// concurrent drop and TUI admission cannot both win. Even if the final
// metadata write fails, startup cannot run the item a second time.
func sqMovePending(state string, e sqEntry) bool {
	dst := filepath.Join(sqRoot(), state)
	if err := os.MkdirAll(dst, 0700); err != nil {
		return false
	}
	name := e.ID + ".json"
	if err := os.Rename(filepath.Join(sqRoot(), "pending", name), filepath.Join(dst, name)); err != nil {
		return false
	}
	return sqWrite(state, e) == nil
}

// sqFinish moves a pending entry to done with how it ended. A missing
// entry (an unsigned item, or one already finished) is no error.
func sqFinish(id, how, result string) bool {
	e, ok := sqRead("pending", id)
	if !ok {
		return false
	}
	e.Done, e.DoneAt, e.Result = how, time.Now(), result
	if summary, ok := linkSummaryForQueueEntry(e); ok {
		e.Summary = &summary
	}
	if !sqMovePending("done", e) {
		return false
	}
	// Done entries older than two weeks go.
	if olds, _ := filepath.Glob(filepath.Join(sqRoot(), "done", "*.json")); len(olds) > 200 {
		for _, f := range olds {
			if fi, err := os.Stat(f); err == nil && time.Since(fi.ModTime()) > 14*24*time.Hour {
				_ = os.Remove(f)
			}
		}
	}
	return true
}

// sqFail moves a pending entry to failed: it never ran, and done would hide
// that (2026-11-07: a prompt lost to a dead login sat in done as if run).
func sqFail(e sqEntry, reason string) {
	e.Done, e.DoneAt, e.Result, e.RetryAt = "failed", time.Now(), "failed: "+reason, time.Time{}
	if summary, ok := linkSummaryForQueueEntry(e); ok { // a hub prompt's browser stops waiting
		e.Summary = &summary
	}
	sqMovePending("failed", e)
}

// sqGrantValid: the approval a queued prompt carries still stands, for
// this folder and this exact text. A retry is only ever under the
// original approval, never a longer one.
func sqGrantValid(e sqEntry) (pres.Grant, bool) {
	g, err := pres.DefaultStore().Grant(e.Grant)
	return g, err == nil && g.Dir == e.Dir && g.TextSHA256 == pres.HashText(e.Text)
}

const sqExpiredReason = "its approval ended before it could be tried again"

// loadSignedQueue puts the pending signed prompts back into the inbox after a
// restart; one whose approval ended is finished as expired, or failed when
// it had already failed to run.
func (b *brain) loadSignedQueue() {
	b.inbox.mu.Lock()
	defer b.inbox.mu.Unlock()
	if b.inbox.items == nil {
		b.inbox.items = map[string][]inboxItem{}
	}
	for _, e := range sqList("pending") {
		g, ok := sqGrantValid(e)
		if !ok && e.Failures > 0 {
			e.LastError = sqExpiredReason + " (last error: " + e.LastError + ")"
			sqFail(e, sqExpiredReason)
			continue
		}
		if !ok {
			sqFinish(e.ID, "expired", "its approval ended before it ran")
			continue
		}
		known := false
		for _, it := range b.inbox.items[e.Dir] {
			known = known || it.ID == e.ID
		}
		if !known {
			b.inbox.items[e.Dir] = append(b.inbox.items[e.Dir], inboxItem{ID: e.ID, Text: e.Text, At: e.At, Dir: e.Dir, Presence: &g})
		}
	}
}

// sqTUIOpen: a TUI for dir polled its inbox within sqTUIWindow.
func (ib *inbox) sqTUIOpen(dir string) bool {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	return time.Since(ib.polled[dir]) < sqTUIWindow
}

// sqClaim takes a pending signed item out of the inbox for the brain
// to run, and lists it as handed so its turn finds the approval. false when
// a TUI took it first.
func (ib *inbox) sqClaim(dir, id string) (inboxItem, bool) {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	for i, it := range ib.items[dir] {
		if it.ID == id && it.Presence != nil && !it.Screening {
			ib.items[dir] = append(ib.items[dir][:i:i], ib.items[dir][i+1:]...)
			if ib.handed == nil {
				ib.handed = map[string][]inboxItem{}
			}
			it.handedAt = time.Now()
			ib.handed[dir] = append(ib.handed[dir], it)
			return it, true
		}
	}
	// A TUI can disappear after polling but before returning its receipt.
	// Retake that same pending delivery; its old callback cannot admit it.
	if time.Since(ib.polled[dir]) >= sqTUIWindow {
		for i, it := range ib.handed[dir] {
			if it.ID == id && it.Presence != nil && it.toTUI && time.Since(it.handedAt) >= sqHeadlessAfter {
				it.toTUI, it.handoffSession, it.handedAt = false, "", time.Now()
				ib.handed[dir][i] = it
				return it, true
			}
		}
	}
	return inboxItem{}, false
}

// sqRequeue puts a claimed item back for a later try: in the inbox (a TUI
// that opens meanwhile takes it), out of handed (a typed turn with the
// same text must not inherit the approval).
func (ib *inbox) sqRequeue(dir string, it inboxItem) {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	ib.unhandLocked(dir, it.ID)
	for _, x := range ib.items[dir] {
		if x.ID == it.ID {
			return
		}
	}
	if ib.items == nil {
		ib.items = map[string][]inboxItem{}
	}
	ib.items[dir] = append(ib.items[dir], it)
}

// sqForget drops a failed item from the inbox and from handed.
func (ib *inbox) sqForget(dir, id string) {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	ib.unhandLocked(dir, id)
	for i, x := range ib.items[dir] {
		if x.ID == id {
			ib.items[dir] = append(ib.items[dir][:i:i], ib.items[dir][i+1:]...)
			break
		}
	}
}

func (ib *inbox) unhandLocked(dir, id string) {
	for i, h := range ib.handed[dir] {
		if h.ID == id {
			ib.handed[dir] = append(ib.handed[dir][:i:i], ib.handed[dir][i+1:]...)
			return
		}
	}
}

// signedQueueLoop runs the signed prompts no TUI took.
func (b *brain) signedQueueLoop(done <-chan struct{}) {
	t := time.NewTicker(sqTick)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		b.signedQueueStep()
		b.referenceHeadlessStep()
	}
}

// A folder runs one queued prompt at a time: two side by side wrote one
// checkout at once (2026-10-25: a merge of every branch while another worker
// had uncommitted edits there). The next prompt waits for the folder's
// running prompt, worker or /repeat; a control line does not wait.
var (
	sqRunMu  sync.Mutex
	sqRunDir = map[string]bool{}
)

func sqControl(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "/btw" || strings.HasPrefix(t, "/btw ") || t == "/interrupt" || strings.HasPrefix(t, "/interrupt ") {
		return true
	}
	if rest, ok := strings.CutPrefix(t, "/repeat"); ok && (rest == "" || rest[0] == ' ') {
		_, _, ok := captaincode.RepeatControl(rest)
		_, _, _, edit := captaincode.RepeatEdit(rest) // changes the running loop, never waits behind it
		return ok || edit
	}
	return false
}

// sqFolderBusy: a decision record (record) does not wait for a /repeat loop
// that is itself waiting for a record between rounds (brain_recordfirst.go):
// waiting for each other, the loop would hold the record until it ended.
func (b *brain) sqFolderBusy(dir string, record bool) bool {
	sqRunMu.Lock()
	running := sqRunDir[filepath.Clean(dir)]
	sqRunMu.Unlock()
	if running {
		return true
	}
	busy, _ := b.repoBusyFor(dir, record)
	return busy
}

func sqMarkRunning(dir string, on bool) {
	sqRunMu.Lock()
	defer sqRunMu.Unlock()
	if on {
		sqRunDir[filepath.Clean(dir)] = true
	} else {
		delete(sqRunDir, filepath.Clean(dir))
	}
}

func (b *brain) signedQueueStep() {
	// A folder's decision records go first, in their own order, and its
	// other prompts wait while one is pending, even one still waiting for
	// its TUI (brain_recordfirst.go).
	pending, _ := recordsFirst(sqList("pending"), func(e sqEntry) bool { return isRecordTask(e.Text) })
	var recordDirs []string
	for _, e := range pending {
		if !e.Hold && isRecordTask(e.Text) && time.Since(e.At) < inboxTTL { // one the inbox dropped no longer runs
			recordDirs = append(recordDirs, e.Dir)
		}
	}
	behindRecord := func(dir string) bool {
		for _, d := range recordDirs {
			if sameRepo(d, dir) {
				return true
			}
		}
		return false
	}
	for _, e := range pending {
		if e.Hold || time.Since(e.At) < sqHeadlessAfter || time.Now().Before(e.RetryAt) || b.inbox.sqTUIOpen(e.Dir) {
			continue
		}
		if e.Failures > 0 {
			if _, ok := sqGrantValid(e); !ok {
				e.LastError = sqExpiredReason + " (last error: " + e.LastError + ")"
				sqFail(e, sqExpiredReason)
				b.inbox.sqForget(e.Dir, e.ID)
				fmt.Printf("captain brain: queue - %s failed: %s\n", e.ID, sqExpiredReason)
				continue
			}
		}
		control, record := sqControl(e.Text), isRecordTask(e.Text)
		if !control && !record && behindRecord(e.Dir) {
			continue
		}
		if !control && b.sqFolderBusy(e.Dir, record) {
			continue
		}
		it, ok := b.inbox.sqClaim(e.Dir, e.ID)
		if !ok {
			continue
		}
		if !control {
			sqMarkRunning(e.Dir, true)
		}
		fmt.Printf("captain brain: queue - no TUI took %s in %s; running it here\n", it.ID, filepath.Base(e.Dir))
		b.pushActivity(activity{Dir: e.Dir, Kind: "route", Leg: "queue", Text: "no TUI open: running the signed prompt here: " + promptPeek(it.Text)})
		go b.runSignedQueued(e, it)
	}
}

// runSignedQueued runs one signed prompt as a typed turn in its folder, the way
// a /repeat round runs, and records how it ended.
func (b *brain) runSignedQueued(e sqEntry, it inboxItem) {
	if !sqControl(it.Text) {
		defer sqMarkRunning(e.Dir, false)
	}
	defer func() {
		if r := recover(); r != nil {
			sqFinish(e.ID, "headless", fmt.Sprintf("failed: %v", r))
		}
	}()
	// The leading directive picks the model, as the TUI would: nobody else
	// parses "/codex-cli /frontier" for a prompt the brain runs itself.
	msgs := []map[string]string{}
	for _, t := range sqThread(e.Dir) {
		msgs = append(msgs, map[string]string{"role": "user", "content": t.User}, map[string]string{"role": "assistant", "content": t.Answer})
	}
	msgs = append(msgs, map[string]string{"role": "user", "content": it.Text})
	body, _ := json.Marshal(map[string]any{"model": modelForTask(it.Text, "auto"), "messages": msgs})
	ctx := b.life
	if ctx == nil {
		ctx = context.Background()
	}
	if it.Presence != nil {
		ctx = context.WithValue(ctx, headlessDeliveryKey{}, it.ID)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		sqFinish(e.ID, "headless", "failed: "+err.Error())
		return
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(workspaceHeader, e.Dir)
	rec := &captureWriter{}
	started := time.Now()
	if b.signedQueueRunFn != nil { // test seam
		b.signedQueueRunFn(rec, r)
	} else {
		b.chatCompletions(rec, r)
	}
	text, errText := rec.answer()
	result := promptPeek(text)
	if errText != "" || rec.status >= 400 {
		result = "failed: " + promptPeek(errText)
		if strings.TrimSpace(text) == "" && sqNoWork(errText, time.Since(started)) {
			b.sqRetryLater(e, it, errText)
			return
		}
	}
	if errText == "" && rec.status < 400 && strings.TrimSpace(text) != "" {
		if err := sqThreadAppend(e.Dir, sqTurn{At: time.Now(), User: it.Text, Answer: text}); err != nil {
			fmt.Printf("captain brain: queue - could not keep %s's thread: %v\n", filepath.Base(e.Dir), err)
		}
	}
	sqFinish(e.ID, "headless", result)
	fmt.Printf("captain brain: queue - ran %s in %s: %s\n", e.ID, filepath.Base(e.Dir), result)
}

// sqNoWork: a failed run that did no work, so its prompt is worth another
// try - a dead or expired login, a provider that is down, or a worker that
// failed within sqQuickFail. On 2026-11-07 a worker failed in 0s with
// "Token refresh failed: 401" and its prompt was lost to done.
func sqNoWork(errText string, took time.Duration) bool {
	m := strings.ToLower(errText)
	if captaincode.FailCause(errText) == captaincode.CauseCredential ||
		strings.Contains(m, "token refresh failed") ||
		strings.Contains(m, strings.ToLower(captaincode.ErrProviderDown.Error())) {
		return true
	}
	return took < sqQuickFail
}

// sqRetryLater keeps a prompt whose run did no work pending, with the
// failure, for another try after a backoff - routing may pick another leg
// by then, or the login may be back. The last allowed failure, or an
// approval that has ended, moves it to failed.
func (b *brain) sqRetryLater(e sqEntry, it inboxItem, errText string) {
	e.Failures++
	e.LastError = promptPeek(errText)
	g, valid := sqGrantValid(e)
	switch {
	case e.Failures >= sqMaxAttempts:
		sqFail(e, fmt.Sprintf("%d tries failed before doing any work: %s", e.Failures, e.LastError))
	case !valid:
		e.LastError = sqExpiredReason + " (last error: " + e.LastError + ")"
		sqFail(e, sqExpiredReason)
	default:
		e.RetryAt = time.Now().Add(sqRetryAfter * time.Duration(e.Failures))
		if err := sqWrite("pending", e); err != nil {
			fmt.Printf("captain brain: queue - could not keep %s for a retry: %v\n", e.ID, err)
		}
		it.Presence = &g
		b.inbox.sqRequeue(e.Dir, it)
		fmt.Printf("captain brain: queue - %s in %s did not start (%s); try %d of %d at %s\n",
			e.ID, filepath.Base(e.Dir), e.LastError, e.Failures+1, sqMaxAttempts, e.RetryAt.Format("15:04:05"))
		return
	}
	b.inbox.sqForget(e.Dir, e.ID)
	fmt.Printf("captain brain: queue - %s in %s failed: %s\n", e.ID, filepath.Base(e.Dir), e.LastError)
}

// A folder with no TUI still has a conversation. Each prompt the brain runs
// there and its answer join the folder's thread, and the next one starts
// with the newest of them (sqThreadTurns, sqThreadChars, sqThreadAge), as a
// TUI session would - the brain's own compaction trims a long one. A TUI
// opened later has its own session and does not see this thread; the
// folder's memory and run logs it does share.
type sqTurn struct {
	At     time.Time `json:"at"`
	User   string    `json:"user"`
	Answer string    `json:"answer"`
}

var (
	sqThreadTurns = 12
	sqThreadChars = 60_000
	sqThreadAge   = 7 * 24 * time.Hour
	sqThreadKeep  = 50
	sqAnswerMax   = 20_000
)

func sqThreadPath(dir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return filepath.Join(sqRoot(), "threads", hex.EncodeToString(sum[:8])+".jsonl")
}

func sqThreadAll(dir string) []sqTurn {
	raw, err := os.ReadFile(sqThreadPath(dir))
	if err != nil {
		return nil
	}
	var out []sqTurn
	for _, line := range strings.Split(string(raw), "\n") {
		var t sqTurn
		if json.Unmarshal([]byte(line), &t) == nil && t.User != "" {
			out = append(out, t)
		}
	}
	return out
}

// sqThread is the part of the folder's thread the next prompt carries,
// oldest first.
func sqThread(dir string) []sqTurn {
	all := sqThreadAll(dir)
	var out []sqTurn
	chars := 0
	for i := len(all) - 1; i >= 0 && len(out) < sqThreadTurns; i-- {
		t := all[i]
		if time.Since(t.At) > sqThreadAge {
			break
		}
		chars += len(t.User) + len(t.Answer)
		if chars > sqThreadChars && len(out) > 0 {
			break
		}
		out = append([]sqTurn{t}, out...)
	}
	return out
}

func sqThreadAppend(dir string, t sqTurn) error {
	if len(t.Answer) > sqAnswerMax {
		t.Answer = t.Answer[:sqAnswerMax] + "\n[…]"
	}
	all := append(sqThreadAll(dir), t)
	if len(all) > sqThreadKeep {
		all = all[len(all)-sqThreadKeep:]
	}
	var b strings.Builder
	for _, x := range all {
		line, err := json.Marshal(x)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	path := sqThreadPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// sqTries says how a prompt's earlier runs failed, or "".
func sqTries(e sqEntry) string {
	if e.Failures == 0 {
		return ""
	}
	s := fmt.Sprintf("%d tries failed", e.Failures)
	if e.Failures == 1 {
		s = "1 try failed"
	}
	return s + ": " + e.LastError
}

// sqListing is `captain queue`: pending (with any failed tries), failed,
// and the recent done entries.
func sqListing(w io.Writer) {
	pending, failed, done := sqList("pending"), sqList("failed"), sqList("done")
	fmt.Fprintf(w, "%d pending\n", len(pending))
	for _, e := range pending {
		fmt.Fprintf(w, "  %s  %s  %-14s %s\n", e.ID, e.At.Format("Jan 02 15:04"), filepath.Base(e.Dir), promptPeek(e.Text))
		if t := sqTries(e); t != "" {
			fmt.Fprintf(w, "      %s; next try %s\n", t, e.RetryAt.Format("Jan 02 15:04"))
		}
	}
	if len(failed) > 10 {
		failed = failed[len(failed)-10:]
	}
	fmt.Fprintf(w, "%d failed\n", len(failed))
	for _, e := range failed {
		fmt.Fprintf(w, "  %s  %s  %-14s %s\n", e.ID, e.DoneAt.Format("Jan 02 15:04"), filepath.Base(e.Dir), promptPeek(e.Text))
		fmt.Fprintf(w, "      %s\n", sqTries(e))
	}
	if len(done) > 10 {
		done = done[len(done)-10:]
	}
	fmt.Fprintf(w, "%d recent\n", len(done))
	for _, e := range done {
		fmt.Fprintf(w, "  %s  %s  %-14s %-9s %s\n", e.ID, e.DoneAt.Format("Jan 02 15:04"), filepath.Base(e.Dir), e.Done, promptPeek(e.Text))
	}
}

// sqShow prints one entry, whatever its state; false when there is none.
func sqShow(w io.Writer, id string) bool {
	for _, state := range []string{"pending", "failed", "done"} {
		if e, ok := sqRead(state, id); ok {
			raw, _ := json.MarshalIndent(e, "", "  ")
			fmt.Fprintln(w, string(raw))
			return true
		}
	}
	return false
}

// cmdSignedQueue is `captain queue`: the brain's signed-prompt queue on this Mac.
func cmdSignedQueue(args []string) {
	switch {
	case len(args) == 0 || args[0] == "list":
		sqListing(os.Stdout)
	case args[0] == "show" && len(args) == 2:
		if !sqShow(os.Stdout, args[1]) {
			fatal(fmt.Errorf("no queue entry %s", args[1]))
		}
	case args[0] == "drop" && len(args) == 2:
		if _, ok := sqRead("pending", args[1]); !ok {
			fatal(fmt.Errorf("no pending queue entry %s", args[1]))
		}
		sqFinish(args[1], "dropped", "dropped with captain queue drop")
		fmt.Printf("dropped %s; the running brain drops it from the inbox at its next queue check\n", args[1])
	default:
		fatal(fmt.Errorf("usage: captain queue [list] | show ID | drop ID"))
	}
}
