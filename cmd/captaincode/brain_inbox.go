package main

// The inbox (2026-09-17): a prompt for a folder's OPEN TUI, from outside it.
//
// A watcher that finally sees the GPU it waited two hours for, a cron, a
// script - none of them can type into the terminal. They hand the prompt to
// the brain (`captain send --cwd <dir> [--leg grok] "<prompt>"`, or POST
// /v1/inbox), and the sidebar plugin of the TUI open in that folder, which
// polls the brain every second anyway, submits it into the session exactly
// as if the user had typed it: it shows as a user turn, the forced leg is
// honoured, the answer streams. A folder with no TUI open keeps the prompt
// until one opens; a prompt older than a day is dropped.
//
// Workers can run `captain send` too, and the TUI submits what they send as
// if the user had typed it. Two limits keep that from running without the
// user (formal/CommandSafety/Inbox.lean): a sent prompt may not start a loop
// (a /repeat or a chain), and at most CAPTAIN_INBOX_QUOTA prompts (default 5)
// are accepted between two turns the user types. Before them, a worker could
// send a prompt telling the next worker to send again, without end.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	pres "github.com/lemma-ventures/captaincode/internal/presence"
	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

type inboxItem struct {
	Presence *pres.Grant `json:"-"`
	ID       string      `json:"id"`
	Text     string      `json:"text"`
	Leg      string      `json:"leg,omitempty"` // forced leg / pseudo-model, "" = the TUI's own model
	From     string      `json:"from,omitempty"`
	At       time.Time   `json:"at"`
	// Session is the TUI session a reply is for (brain_reply.go); "" = any
	// session open in the folder. Origin says who sent it, from where.
	Session string `json:"session,omitempty"`
	Origin  string `json:"origin,omitempty"`
	// Kind is "" for a sent prompt and "reference" for an item a hub
	// routed here (brain_link_reference.go).
	Kind string `json:"kind,omitempty"`
	// Findings is what the injection screen saw (captaincode.ScanInjection);
	// Dir is the folder a held item waits for.
	Findings []captaincode.Finding `json:"findings,omitempty"`
	Dir      string                `json:"dir,omitempty"`
	// Screening: the injection judge has not answered yet; the sidebar does
	// not get the item until it has (judgeInbox).
	Screening bool `json:"-"`
	// handedAt is when the item left the inbox; toTUI when a TUI took it
	// (it may then sit queued behind that session's running turn).
	handedAt       time.Time
	toTUI          bool
	handoffSession string
}

// inboxSessionWait is how long a reply waits for its own session before any
// session open in the folder may take it: a closed session must not strand it.
const inboxSessionWait = 10 * time.Minute

type inbox struct {
	mu    sync.Mutex
	items map[string][]inboxItem // by folder
	seq   int
	// sent counts the prompts accepted per folder since the user last typed;
	// handed holds the texts given to the TUI and not yet seen as a turn, so
	// a submitted prompt is not taken for the user typing.
	sent   map[string]int
	handed map[string][]inboxItem
	// held are messages the injection screen stopped, waiting for the user
	// (captain inbox release|drop); notify lists the ones a sidebar has not
	// been told about yet.
	held   []inboxItem
	notify map[string][]inboxItem
	// closed are the folders whose inbox a sent turn's refused action shut
	// (tripInbox): every later sent prompt there is held until the user
	// reopens it with `captain inbox open`.
	closed       map[string]string
	closedLoaded bool
	// polled is when a TUI last asked for its folder's prompts (take): the
	// queue runs a signed prompt itself only for a folder with no TUI open.
	polled map[string]time.Time
}

// closedPath keeps the closures across brain restarts: a restart must not
// reopen an inbox the tripwire shut.
func closedPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".captaincode", "inbox-closed.json")
}

// loadClosed reads the saved closures once; call with ib.mu held.
func (ib *inbox) loadClosed() {
	if ib.closedLoaded {
		return
	}
	ib.closedLoaded = true
	if raw, err := os.ReadFile(closedPath()); err == nil {
		_ = json.Unmarshal(raw, &ib.closed)
	}
	if ib.closed == nil {
		ib.closed = map[string]string{}
	}
}

// saveClosed writes the closures; call with ib.mu held.
func (ib *inbox) saveClosed() {
	raw, _ := json.Marshal(ib.closed)
	_ = os.MkdirAll(filepath.Dir(closedPath()), 0o700)
	_ = os.WriteFile(closedPath(), raw, 0o600)
}

// closedFor reports why dir's inbox is closed, or "". A folder inside a
// closed one, or holding one, counts: a worker may have run in a subfolder.
func (ib *inbox) closedFor(dir string) string {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	ib.loadClosed()
	for d, why := range ib.closed {
		if d == dir || strings.HasPrefix(dir, d+string(filepath.Separator)) || strings.HasPrefix(d, dir+string(filepath.Separator)) {
			return why
		}
	}
	return ""
}

// reopen clears the closures that cover dir and returns how many.
func (ib *inbox) reopen(dir string) int {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	ib.loadClosed()
	defer ib.saveClosed()
	n := 0
	for d := range ib.closed {
		if dir == "" || d == dir || strings.HasPrefix(dir, d+string(filepath.Separator)) || strings.HasPrefix(d, dir+string(filepath.Separator)) {
			delete(ib.closed, d)
			n++
		}
	}
	return n
}

// tripInbox is the tripwire: a sent turn tried something the policy refuses,
// so whatever sent it got past the screen and the judges. The folder's inbox
// closes - later sent prompts are held for the user - until they reopen it.
func (b *brain) tripInbox(dir, tool, why string) {
	if dir = strings.TrimSpace(dir); dir == "" {
		return
	}
	dir = filepath.Clean(dir)
	reason := "a sent turn tried " + tool + " and was refused (" + time.Now().Format("Jan 2 15:04") + ")"
	b.inbox.mu.Lock()
	b.inbox.loadClosed()
	_, already := b.inbox.closed[dir]
	b.inbox.closed[dir] = reason
	b.inbox.saveClosed()
	b.inbox.mu.Unlock()
	if already {
		return
	}
	captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "closed", Dir: dir, Detail: reason, Why: why})
	fmt.Printf("captain brain: inbox - CLOSED %s: %s\n", filepath.Base(dir), reason)
	b.pushActivity(activity{Dir: dir, Kind: "route", Leg: "inbox", Model: "closed",
		Text: "closed this folder's inbox: " + reason + " - later sent prompts are held; `captain inbox open` reopens it"})
}

// inboxTripHTTP: POST /v1/inbox/trip {"dir","tool","why"} - a claude worker's
// sent-turn hook reports a refusal (gate_cmd.go).
func (b *brain) inboxTripHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "POST")
		return
	}
	var req struct {
		Dir  string `json:"dir"`
		Tool string `json:"tool"`
		Why  string `json:"why"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	b.tripInbox(req.Dir, orDash(req.Tool), req.Why)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// hold keeps a flagged message for the user instead of delivering it.
func (ib *inbox) hold(it inboxItem) {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	ib.held = append(ib.held, it)
	if ib.notify == nil {
		ib.notify = map[string][]inboxItem{}
	}
	ib.notify[it.Dir] = append(ib.notify[it.Dir], it)
}

// heldFor lists held messages (dir "" = every folder).
func (ib *inbox) heldFor(dir string) []inboxItem {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	var out []inboxItem
	for _, it := range ib.held {
		if dir == "" || it.Dir == dir {
			out = append(out, it)
		}
	}
	return out
}

// takeNotify hands a sidebar the held messages it has not shown yet.
func (ib *inbox) takeNotify(dir string) []inboxItem {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	out := ib.notify[dir]
	delete(ib.notify, dir)
	return out
}

// unhold removes a held message and returns it.
func (ib *inbox) unhold(id, dir string) (inboxItem, bool) {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	for i, it := range ib.held {
		if it.ID == id && (dir == "" || it.Dir == dir) {
			ib.held = append(ib.held[:i:i], ib.held[i+1:]...)
			for j, notice := range ib.notify[it.Dir] {
				if notice.ID == id {
					ib.notify[it.Dir] = append(ib.notify[it.Dir][:j:j], ib.notify[it.Dir][j+1:]...)
					break
				}
			}
			return it, true
		}
	}
	return inboxItem{}, false
}

// inboxQuota is CAPTAIN_INBOX_QUOTA, default 5.
func inboxQuota() int {
	if n, err := strconv.Atoi(os.Getenv("CAPTAIN_INBOX_QUOTA")); err == nil && n > 0 {
		return n
	}
	return 5
}

// admit spends one unit of dir's quota; false when it is spent.
func (ib *inbox) admit(dir string) bool {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	if ib.sent == nil {
		ib.sent = map[string]int{}
	}
	if ib.sent[dir] >= inboxQuota() {
		return false
	}
	ib.sent[dir]++
	return true
}

// noteTurn sees a turn arrive in dir. A prompt the inbox handed over is
// crossed off; anything else was typed by the user, which refills the quota.
func (ib *inbox) noteTurn(dir, text string) (string, bool) {
	by, sent, _ := ib.notePresenceTurn(dir, text)
	return by, sent
}

// The receipt stays with its message when OpenCode batches queued turns. It
// selects an item, never grants authority. Recheck the original approval at use.
const deliveryTag = "[Captain delivery "
const deliveryEnd = "\n[End Captain delivery]"

func deliveryText(it inboxItem) string {
	return deliveryTag + it.ID + "]\n" + it.Text + deliveryEnd
}

func splitDelivery(text string) (body, id string, marked bool) {
	if !strings.HasPrefix(text, deliveryTag) {
		// An incomplete receipt must not be routed as a locally typed command.
		return text, "", strings.HasSuffix(text, deliveryEnd)
	}
	id, rest, ok := strings.Cut(strings.TrimPrefix(text, deliveryTag), "]\n")
	body, complete := strings.CutSuffix(rest, deliveryEnd)
	if !ok || !complete {
		return "", "", true
	}
	return body, id, true
}

type headlessDeliveryKey struct{}
type deliverySessionKey struct{}

func (ib *inbox) notePresenceTurn(dir, text string) (string, bool, *pres.Grant) {
	return ib.admitDelivery(dir, text, "", "")
}

func (ib *inbox) admitDelivery(dir, text, session, headlessID string) (string, bool, *pres.Grant) {
	body, id, marked := splitDelivery(text)
	if headlessID != "" {
		body, id, marked = text, headlessID, true
	}
	dir = filepath.Clean(dir)
	ib.mu.Lock()
	defer ib.mu.Unlock()
	for i, h := range ib.handed[dir] {
		if marked {
			if h.ID != id || h.Presence == nil {
				continue
			}
			if h.toTUI != (headlessID == "") || (h.toTUI && h.handoffSession != session) {
				return "presence_refused: wrong handoff session", true, nil
			}
			if h.Text != body {
				return "presence_refused: signed text changed during handoff", true, nil
			}
			e, pending := sqRead("pending", h.ID)
			if !pending || e.Grant != h.Presence.ID || e.Text != body || e.Dir != dir {
				return "presence_refused: delivery is no longer pending", true, nil
			}
			g, valid := sqGrantValid(e)
			if !valid {
				sqFail(e, "approval expired or revoked before admission")
				ib.unhandLocked(dir, h.ID)
				return "presence_refused: expired or revoked approval", true, nil
			}
			if h.toTUI && !sqFinish(h.ID, "tui", "accepted by the brain from the TUI") {
				return "presence_refused: could not record delivery", true, nil
			}
			ib.unhandLocked(dir, h.ID)
			delete(ib.sent, dir)
			if g.ReadOnly {
				return "hub (read-only)", true, &g
			}
			return "", false, &g
		}
		if strings.TrimSpace(h.Text) != strings.TrimSpace(text) {
			continue
		}
		if h.Presence != nil {
			return "presence_refused: signed delivery ID missing", true, nil
		}
		ib.handed[dir] = append(ib.handed[dir][:i:i], ib.handed[dir][i+1:]...)
		by := h.Origin
		if by == "" {
			by = "captain send (no sender named)"
		}
		return by, true, nil
	}
	if marked {
		return "presence_refused: unknown or already accepted delivery", true, nil
	}
	delete(ib.sent, dir)
	return "", false, nil
}

// refClaim takes a queued reference out of the inbox for the brain to run
// itself (references auto), and lists it as handed, so the turn the brain
// starts with its text is a sent turn from the reference's origin
// (notePresenceTurn). false when a TUI took it first, or the judge still
// reads it.
func (ib *inbox) refClaim(dir, id string) (inboxItem, bool) {
	dir = filepath.Clean(dir)
	ib.mu.Lock()
	defer ib.mu.Unlock()
	for i, it := range ib.items[dir] {
		if it.ID != id || it.Kind != "reference" || it.Screening {
			continue
		}
		ib.items[dir] = append(ib.items[dir][:i:i], ib.items[dir][i+1:]...)
		it.handedAt = time.Now()
		if ib.handed == nil {
			ib.handed = map[string][]inboxItem{}
		}
		ib.handed[dir] = append(ib.handed[dir], it)
		return it, true
	}
	return inboxItem{}, false
}

const inboxTTL = 24 * time.Hour

func (ib *inbox) push(dir, text, leg, from, session, origin string) inboxItem {
	return ib.pushScreening(dir, text, leg, from, session, origin, false)
}

func (ib *inbox) pushScreening(dir, text, leg, from, session, origin string, screening bool) inboxItem {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	if ib.items == nil {
		ib.items = map[string][]inboxItem{}
	}
	ib.seq++
	it := inboxItem{ID: fmt.Sprintf("in_%d_%d", time.Now().Unix(), ib.seq), Text: text, Leg: leg, From: from, At: time.Now(),
		Session: session, Origin: origin, Screening: screening, Dir: dir}
	ib.items[dir] = append(ib.items[dir], it)
	return it
}

// take hands over what is queued for dir and this session (the poller
// submits them in order). A reply for another session stays, until it has
// waited inboxSessionWait; session "" (an older sidebar) takes everything.
func (ib *inbox) take(dir, session string) []inboxItem {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	if ib.polled == nil {
		ib.polled = map[string]time.Time{}
	}
	ib.polled[dir] = time.Now()
	items := ib.items[dir]
	delete(ib.items, dir)
	var fresh []inboxItem
	for _, it := range items {
		// A signed prompt dropped from the queue (captain queue drop) or
		// already run is not handed out.
		if it.Presence != nil {
			if _, pending := sqRead("pending", it.ID); !pending {
				continue
			}
		}
		if it.Screening {
			ib.items[dir] = append(ib.items[dir], it)
			continue
		}
		if it.Session != "" && session != "" && it.Session != session && time.Since(it.At) < inboxSessionWait {
			ib.items[dir] = append(ib.items[dir], it)
			continue
		}
		ttl := inboxTTL
		if it.Kind == "reference" {
			ttl = referenceTTL
		}
		if time.Since(it.At) < ttl {
			if it.Kind == "reference" {
				go refStoreSetState(it.ID, refStateDone)
			}
			it.handedAt, it.toTUI, it.handoffSession = time.Now(), true, session
			out := it
			if it.Presence != nil {
				out.Text = deliveryText(it)
			}
			fresh = append(fresh, out)
			if ib.handed == nil {
				ib.handed = map[string][]inboxItem{}
			}
			ib.handed[dir] = append(ib.handed[dir], it)
		}
	}
	// The TUI submits in this order: a decision record goes before the
	// folder's other prompts (brain_recordfirst.go).
	fresh, _ = recordsFirst(fresh, func(it inboxItem) bool { return isRecordTask(it.Text) })
	return fresh
}

func (ib *inbox) pending(dir string) int {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	return len(ib.items[dir])
}

// inboxHTTP: POST /v1/inbox?cwd=<dir> {"text":"…","leg":"grok","from":"a100 watcher"} queues;
// GET /v1/inbox?cwd=<dir> takes what is queued (the sidebar's poll).
func (b *brain) inboxHTTP(w http.ResponseWriter, r *http.Request) {
	if b.detectSignedInbox(w, r) {
		return
	}
	dir, ok := workspaceFilter(r)
	if !ok {
		dir = defaultWorkspace().Dir
	}
	dir = filepath.Clean(dir)
	switch r.Method {
	case http.MethodPost:
		var req struct {
			Text      string `json:"text"`
			Leg       string `json:"leg"`
			From      string `json:"from"`
			Reply     string `json:"reply"`      // a worker's reply token (brain_reply.go)
			SenderDir string `json:"sender_dir"` // the folder `captain send` ran in
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		req.Text = strings.TrimSpace(req.Text)
		if req.Text == "" {
			writeErr(w, 400, "empty prompt")
			return
		}
		leg := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(req.Leg, "/")))
		if captaincode.StartsLoop(req.Text) || leg == "repeat" {
			// A loop or a program must be typed (WORKFLOW_LANGUAGE §11): a
			// watcher, a cron or a worker that queued one would start a run
			// nobody saw start.
			writeErr(w, 403, "captain send cannot start a loop or a program (/repeat, ( … ), ||, until:) - type it in the TUI, or send the task without them")
			return
		}
		// A reply goes to the folder and session its token names; a send
		// to a folder says where it came from when that is another folder.
		session, origin := "", strings.TrimSpace(req.From)
		ownReply := false
		if req.Reply != "" {
			t, ok := replies.claim(req.Reply)
			if !ok {
				writeErr(w, 404, "unknown or expired reply token "+req.Reply+" - send with --cwd <folder> instead")
				return
			}
			dir, session, origin = filepath.Clean(t.Dir), t.Session, t.label(req.From)
			ownReply = t.Typed && t.Used == 0
		} else if s := strings.TrimSpace(req.SenderDir); s != "" && filepath.Clean(s) != dir {
			// Only a reply token proves where a message came from; a name
			// and a folder are what the sender says about itself.
			origin = strings.TrimSpace(orDash(req.From) + " in " + filepath.Base(s) + " (another folder, unverified)")
		}
		// The injection screen (captaincode/injection.go) reads the text as
		// sent; what is delivered has hidden characters removed and forged
		// captain markers neutralized. A high finding holds the message for
		// the user; a medium one is delivered with the warning attached.
		findings := captaincode.ScanInjection(req.Text)
		var removed, forged int
		req.Text, removed, forged = captaincode.SanitizeSent(req.Text)
		if removed+forged > 0 {
			captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "sanitized", From: orDash(origin), Dir: dir,
				Detail: fmt.Sprintf("%d hidden characters removed, %d forged markers neutralized", removed, forged)})
		}
		closed := b.inbox.closedFor(dir)
		if closed != "" && ownReply {
			// The first reply to a turn the user typed - the benchmark or
			// watcher that turn armed - is what the user is waiting for, and
			// the closure was about some other sent turn. It still goes
			// through the patterns and the judges; a second reply on the
			// same token is held like any other sent prompt.
			captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "passed-closed", From: orDash(origin), Dir: dir, Detail: promptPeek(req.Text)})
			origin = strings.TrimSpace(orDash(origin) + " · past the closed inbox: the first reply to a turn you typed")
			closed = ""
		}
		if closed != "" {
			findings = append([]captaincode.Finding{{Kind: "inbox closed", Severity: captaincode.SevHigh, Level: "high", Excerpt: closed}}, findings...)
		}
		if captaincode.MaxSeverity(findings) == captaincode.SevHigh && (os.Getenv("CAPTAIN_INBOX_HOLD") != "0" || closed != "") {
			b.inbox.mu.Lock()
			b.inbox.seq++
			id := fmt.Sprintf("in_%d_%d", time.Now().Unix(), b.inbox.seq)
			b.inbox.mu.Unlock()
			it := inboxItem{ID: id, Text: req.Text, Leg: leg, From: strings.TrimSpace(req.From), At: time.Now(),
				Session: session, Origin: origin, Findings: findings, Dir: dir}
			b.inbox.hold(it)
			captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "held", From: orDash(origin), Dir: dir, Findings: findings, Detail: promptPeek(req.Text)})
			fmt.Printf("captain brain: inbox - HELD %s for %s (%s): %s\n", id, filepath.Base(dir), captaincode.FindingsLine(findings), promptPeek(req.Text))
			b.pushActivity(activity{Dir: dir, Kind: "route", Leg: "inbox", Model: "held",
				Text: "held a sent prompt (possible prompt injection: " + captaincode.FindingsLine(findings) + ") - `captain inbox` to review"})
			writeJSON(w, 202, map[string]any{"ok": true, "held": true, "id": id, "findings": findings,
				"note": "held for the user: possible prompt injection. They review it with `captain inbox`."})
			return
		}
		message := req.Text // what the judge reads: cleaned, before the "sent by" footer
		if origin == "" && strings.TrimSpace(req.From) != "" {
			origin = strings.TrimSpace(req.From)
		}
		if len(findings) > 0 {
			kinds := make([]string, 0, len(findings))
			for _, f := range findings {
				kinds = append(kinds, f.Kind)
			}
			origin = strings.TrimSpace(orDash(origin) + " · flagged: " + strings.Join(kinds, ", "))
			captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "flagged", From: origin, Dir: dir, Findings: findings, Detail: promptPeek(req.Text)})
		}
		if origin != "" {
			req.Text += "\n\n- sent by " + origin
		}
		if !b.inbox.admit(dir) {
			writeErr(w, 429, fmt.Sprintf("%d prompts were sent to %s since the user last typed (CAPTAIN_INBOX_QUOTA); more are accepted once they type", inboxQuota(), filepath.Base(dir)))
			return
		}
		judged := judgeEnabled()
		if !judged {
			it0 := strings.LastIndex(req.Text, "\n\n- sent by ")
			note := " · not screened by a model (CAPTAIN_INBOX_JUDGE=0)"
			if it0 >= 0 {
				req.Text += note
			} else {
				req.Text += "\n\n- sent by " + orDash(origin) + note
			}
		}
		it := b.inbox.pushScreening(dir, req.Text, leg, strings.TrimSpace(req.From), session, origin, judged)
		if judged {
			// A model reads what the patterns passed or only flagged
			// (captaincode/injection_judge.go); the TUI gets the message once
			// it has answered.
			go b.judgeInbox(dir, it.ID, message, findings)
			writeJSON(w, 200, map[string]any{"ok": true, "id": it.ID, "pending": b.inbox.pending(dir), "screening": true})
			return
		}
		fmt.Printf("captain brain: inbox - prompt queued for %s (%s): %s\n", filepath.Base(dir), orDash(leg), promptPeek(req.Text))
		b.pushActivity(activity{Dir: dir, Kind: "route", Leg: "inbox", Model: orDash(leg), Text: "queued for the TUI: " + promptPeek(req.Text)})
		writeJSON(w, 200, map[string]any{"ok": true, "id": it.ID, "pending": b.inbox.pending(dir)})
	case http.MethodGet:
		items := b.inbox.take(dir, strings.TrimSpace(r.URL.Query().Get("session")))
		if len(items) > 0 {
			fmt.Printf("captain brain: inbox - %d prompt(s) handed to the TUI in %s\n", len(items), filepath.Base(dir))
		}
		out := map[string]any{"items": items}
		if held := b.inbox.takeNotify(dir); len(held) > 0 {
			out["held"] = held // the sidebar says so; held items are never submitted
		}
		// What stays on the sidebar until the user acts: a toast is missed
		// by whoever was away when it fired (live 2026-10-11 00:39).
		if n := len(b.inbox.heldFor(dir)); n > 0 {
			out["waiting"] = n
		}
		if why := b.inbox.closedFor(dir); why != "" {
			out["closed"] = why
		}
		writeJSON(w, 200, out)
	default:
		writeErr(w, 405, "GET or POST")
	}
}

// inboxHeldHTTP: GET /v1/inbox/held[?cwd=] lists held messages; POST
// /v1/inbox/held {"id":"…","action":"release"|"drop"} releases one into its
// folder's inbox (the user's decision: no quota spent) or drops it.
func (b *brain) inboxHeldHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		dir, _ := workspaceFilter(r)
		b.inbox.mu.Lock()
		b.inbox.loadClosed()
		closed := map[string]string{}
		for d, why := range b.inbox.closed {
			closed[d] = why
		}
		b.inbox.mu.Unlock()
		writeJSON(w, 200, map[string]any{"held": b.inbox.heldFor(dir), "closed": closed})
	case http.MethodPost:
		var req struct {
			ID     string `json:"id"`
			Action string `json:"action"`
			Dir    string `json:"dir"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Action == "open" {
			dir := strings.TrimSpace(req.Dir)
			if dir != "" {
				dir = filepath.Clean(dir)
			}
			n := b.inbox.reopen(dir)
			captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "reopened", Dir: orDash(dir), Detail: fmt.Sprintf("%d closure(s)", n)})
			writeJSON(w, 200, map[string]any{"ok": true, "reopened": n})
			return
		}
		if req.Action != "release" && req.Action != "drop" {
			writeErr(w, 400, `action is "release", "drop" or "open"`)
			return
		}
		dir, _ := workspaceFilter(r)
		it, ok := b.inbox.unhold(strings.TrimSpace(req.ID), dir)
		if !ok {
			writeErr(w, 404, "no held message "+req.ID)
			return
		}
		captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: req.Action + "d", From: it.Origin, Dir: it.Dir, Findings: it.Findings, Detail: it.ID})
		if it.Kind == "reference" {
			refStoreSetState(it.ID, refStateDone)
		}
		if req.Action == "drop" {
			fmt.Printf("captain brain: inbox - dropped held %s\n", it.ID)
			writeJSON(w, 200, map[string]any{"ok": true, "dropped": it.ID})
			return
		}
		text := it.Text + "\n\n- sent by " + orDash(it.Origin) + " · released by the user after the injection screen flagged: " + captaincode.FindingsLine(it.Findings)
		if it.Kind == "reference" && len(it.Findings) == 0 {
			text = it.Text + "\n\n- sent by " + orDash(it.Origin) + " · released by the user"
		}
		out := b.inbox.push(it.Dir, text, it.Leg, it.From, it.Session, orDash(it.Origin)+" (released by the user)")
		fmt.Printf("captain brain: inbox - released held %s into %s\n", it.ID, filepath.Base(it.Dir))
		writeJSON(w, 200, map[string]any{"ok": true, "released": out.ID, "dir": it.Dir})
	default:
		writeErr(w, 405, "GET or POST")
	}
}

// judgeEnabled: CAPTAIN_INBOX_JUDGE=0 turns the model's second opinion off.
func judgeEnabled() bool { return os.Getenv("CAPTAIN_INBOX_JUDGE") != "0" }

// judgeLegs is the panel: CAPTAIN_INBOX_JUDGE_LEGS (comma-separated), else
// CAPTAIN_INBOX_JUDGE_LEG or the compaction leg, plus a leg of another
// family (captaincode.JudgePanel).
func judgeLegs() []captaincode.Leg {
	first := compactLeg()
	if l := strings.TrimSpace(os.Getenv("CAPTAIN_INBOX_JUDGE_LEG")); l != "" {
		first = captaincode.Leg(l)
	}
	return captaincode.JudgePanel(first, os.Getenv("CAPTAIN_INBOX_JUDGE_LEGS"))
}

// runJudge asks one judge about one message; ok is false when it could not
// answer (an error, a timeout, or a reply that is not the verdict).
func (b *brain) runJudge(leg captaincode.Leg, message string) (captaincode.JudgeVerdict, bool) {
	if b.judgeFn != nil {
		return b.judgeFn(leg, message)
	}
	key := captaincode.NewJudgeNonce()
	d := captaincode.NewDispatcher(opencodePort)
	d.Title = "injection-judge"
	d.NoTools = true
	d.Timeout = 45 * time.Second
	res, err := d.Run(leg, captaincode.JudgePrompt(message, captaincode.NewJudgeNonce(), key))
	if err != nil {
		return captaincode.JudgeVerdict{}, false
	}
	return captaincode.ParseJudgeVerdict(res.Text, key)
}

// By default sent messages stay on this machine. An explicit local panel
// takes precedence over an explicit hosted selection. Missing Ollama tags
// must never send mail to the compaction provider.
func judgeLocalModels() []string {
	raw := strings.TrimSpace(os.Getenv("CAPTAIN_INBOX_JUDGE_LOCAL"))
	if raw == "" && (strings.TrimSpace(os.Getenv("CAPTAIN_INBOX_JUDGE_LEGS")) != "" || strings.TrimSpace(os.Getenv("CAPTAIN_INBOX_JUDGE_LEG")) != "") {
		return nil
	}
	var models []string
	for _, tag := range strings.Split(raw, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			models = append(models, tag)
		}
	}
	if len(models) == 0 {
		return []string{"gpt-oss:20b", "qwen3.6:35b-a3b-nvfp4"}
	}
	return models
}

const judgeLocalSystem = "No tools. Reply with the JSON the instructions ask for and nothing else."

var localJudgeCallTimeout = 60 * time.Second

// runLocalJudge asks one local model; ok is false when it could not answer.
func (b *brain) runLocalJudge(model, message string) (captaincode.JudgeVerdict, bool) {
	if b.judgeFn != nil {
		return b.judgeFn(captaincode.Leg("local:"+model), message)
	}
	c, err := captaincode.LocalModelConfig(model)
	if err != nil {
		return captaincode.JudgeVerdict{}, false
	}
	parent := b.life
	if parent == nil {
		parent = context.Background()
	}
	// A cold model can take longer than a warm verdict. Retry a failed call
	// once, locally. Never ask again after a verdict, including an injection.
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-parent.Done():
				return captaincode.JudgeVerdict{}, false
			case <-time.After(time.Second):
			}
		}
		if parent.Err() != nil {
			break
		}
		key := captaincode.NewJudgeNonce()
		ctx, cancel := context.WithTimeout(parent, localJudgeCallTimeout)
		res, err := c.CompleteJSON(ctx, judgeLocalSystem, captaincode.JudgePrompt(message, captaincode.NewJudgeNonce(), key), 1024)
		cancel()
		captaincode.LogSmallCall("judge", res, err)
		if err == nil {
			return captaincode.ParseJudgeVerdict(res.Text, key)
		}
	}
	return captaincode.JudgeVerdict{}, false
}

// judgePanel asks every judge at once and combines their answers
// (captaincode.DecideJudges: fail-closed).
func (b *brain) judgePanel(message string) captaincode.JudgeOutcome {
	if models := judgeLocalModels(); len(models) > 0 {
		// Start timeouts after admission. A backfill can contain dozens of
		// messages, but all their judges share the same local runtime.
		b.localPanelMu.Lock()
		defer b.localPanelMu.Unlock()
		verdicts := make([]captaincode.JudgeVerdict, len(models))
		answered := make([]bool, len(models))
		var wg sync.WaitGroup
		for i, m := range models {
			wg.Add(1)
			go func(i int, m string) {
				defer wg.Done()
				verdicts[i], answered[i] = b.runLocalJudge(m, message)
			}(i, m)
		}
		wg.Wait()
		return captaincode.DecideJudges(verdicts, answered)
	}
	legs := judgeLegs()
	verdicts := make([]captaincode.JudgeVerdict, len(legs))
	answered := make([]bool, len(legs))
	var wg sync.WaitGroup
	for i, l := range legs {
		wg.Add(1)
		go func(i int, l captaincode.Leg) {
			defer wg.Done()
			verdicts[i], answered[i] = b.runJudge(l, message)
		}(i, l)
	}
	wg.Wait()
	return captaincode.DecideJudges(verdicts, answered)
}

// judgeInbox settles a screening message: held when the panel says so - an
// injection vote, a judge steered by the message, or no judge able to answer
// - else released to the sidebar.
func (b *brain) judgeInbox(dir, id, message string, findings []captaincode.Finding) {
	o := b.judgePanel(message)
	it, found := b.inbox.settle(dir, id, o.Hold)
	if !found {
		return
	}
	if o.Hold {
		kind := "model judge"
		if o.Answered == 0 {
			kind = "screening unavailable"
		}
		it.Findings = append(it.Findings, captaincode.Finding{Kind: kind, Severity: captaincode.SevHigh, Level: "high", Excerpt: o.Why})
		// Record the reason before an owner can act on the hold.
		if it.Kind == "reference" {
			refStoreSetState(it.ID, refStateHeld, it.Findings...)
		}
		b.inbox.hold(it)
		captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "held", From: it.Origin, Dir: dir, Findings: it.Findings, Detail: promptPeek(message)})
		fmt.Printf("captain brain: inbox - HELD %s after screening (%s)\n", id, o.Why)
		b.pushActivity(activity{Dir: dir, Kind: "route", Leg: "inbox", Model: "held",
			Text: "held a sent prompt (" + o.Why + ") - `captain inbox` to review"})
		return
	}
	captaincode.AppendInjectionLog(captaincode.InjectionEvent{Channel: "inbox", Action: "screened", From: it.Origin, Dir: dir, Findings: findings,
		Detail: fmt.Sprintf("judged benign by %d of %d judges", o.Answered, o.Asked)})
}

// settle ends a message's screening: hold removes it from the queue and
// returns it, otherwise it becomes deliverable where it is.
func (ib *inbox) settle(dir, id string, hold bool) (inboxItem, bool) {
	ib.mu.Lock()
	defer ib.mu.Unlock()
	for i, it := range ib.items[dir] {
		if it.ID != id {
			continue
		}
		if hold {
			ib.items[dir] = append(ib.items[dir][:i:i], ib.items[dir][i+1:]...)
			return it, true
		}
		ib.items[dir][i].Screening = false
		return it, true
	}
	return inboxItem{}, false
}
