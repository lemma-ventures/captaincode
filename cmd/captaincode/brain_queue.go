package main

// Queued prompts run one after the other (2026-09-21).
//
// opencode 1.18 stores a prompt typed while a turn runs as an ordinary user
// message behind the running one and, when the turn ends, starts ONE next
// turn over the whole transcript - so five prompts queued during a four-
// minute codex run reached the brain as one request with five trailing user
// messages, the last of them "the task" and the other four mere history.
// The worker handled them all at once, or only the last, depending on how
// it read the transcript. A queue is a sequence: each prompt gets its own
// turn - its own head (/codex-cli, /cursor…), its own routing, its own
// worker - in the order typed, each seeing the answers before it, and the
// answers stream into the one assistant message opencode is waiting for,
// each under a line naming the prompt it answers.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// queueNudge is opencode's own post-compaction prompt. Behind real queued
// prompts it is noise: the work is the prompts.
const queueNudge = "Continue if you have next steps, or stop and ask for clarification if you are unsure how to proceed."

// deletedPrompt is the text the TUI plugin writes over a queued prompt the
// user deleted (plugin/captain-ui/index.tsx, keep the two in step). opencode
// refuses to delete a message while its session is busy (409 "Session is
// busy", 1.18.34) - and a prompt is only queued while the session is busy -
// so the plugin blanks it instead and removes it once the session is idle.
// A blanked prompt never runs.
const deletedPrompt = "[captain: this queued prompt was deleted]"

// isCaptainNote reports a note `captain run` posted into a session
// (captainNote in main.go: "**→ leg** ...", "**assessed leg** ..."). opencode
// stores such a note as a user message, with noReply, so it sits after the
// last answer like a prompt; it is a log line, not a request. Live
// 2026-10-21: two notes in a resumed session ran as queued prompts.
func isCaptainNote(text string) bool {
	return strings.HasPrefix(text, "**→ ") || strings.HasPrefix(text, "**assessed ")
}

// dropDeleted removes the prompts the user deleted from a transcript.
func dropDeleted(msgs []oaiMessage) []oaiMessage {
	out := msgs[:0:0]
	for _, m := range msgs {
		if (m.Role == "user" || m.Role == "") && strings.TrimSpace(messageText(m.Content)) == deletedPrompt {
			continue
		}
		out = append(out, m)
	}
	return out
}

// onlyDeleted reports whether every prompt waiting after the last answer
// was deleted: the turn then has nothing to run.
func onlyDeleted(msgs []oaiMessage) bool {
	last := -1
	for i, m := range msgs {
		if m.Role == "assistant" {
			last = i
		}
	}
	seen := false
	for _, m := range msgs[last+1:] {
		if m.Role != "user" && m.Role != "" {
			continue
		}
		switch t := strings.TrimSpace(messageText(m.Content)); t {
		case deletedPrompt:
			seen = true
		case "", queueNudge:
		default:
			return false
		}
	}
	return seen
}

// queuedPrompts returns the indices of the user messages that follow the
// last assistant message - the prompts waiting their turn - when there is
// more than one of them. Empty messages and opencode's nudge do not count.
func queuedPrompts(msgs []oaiMessage) []int {
	last := -1
	for i, m := range msgs {
		if m.Role == "assistant" {
			last = i
		}
	}
	var out []int
	for i := last + 1; i < len(msgs); i++ {
		if msgs[i].Role != "user" && msgs[i].Role != "" {
			continue
		}
		t := strings.TrimSpace(messageText(msgs[i].Content))
		if t == "" || t == queueNudge || isCaptainNote(t) {
			continue
		}
		out = append(out, i)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// queueModel is the model the plugin would have forced for this prompt had
// it been the last one typed: its own head, else auto.
func queueModel(text string) string {
	if f := captaincode.LeadingForced(captaincode.HoistLeading(text)); f != "" {
		return f
	}
	return "auto"
}

// runQueued runs each pending prompt as its own turn, in order, and streams
// the answers into one response.
func (b *brain) runQueued(w http.ResponseWriter, r *http.Request, req oaiChatReq, pending []int) {
	n := len(pending)
	fmt.Printf("captain brain: %d queued prompts in %s - running them one after the other\n", n, req.ws.Dir)
	id := fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	flush, _ := w.(http.Flusher)
	var smu sync.Mutex
	wroteHeader := false
	var whole strings.Builder
	chunk := func(delta map[string]any, finish any) {
		if !req.Stream {
			return
		}
		smu.Lock()
		defer smu.Unlock()
		if !wroteHeader {
			wroteHeader = true
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(200)
		}
		obj := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": created, "model": "queue",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		}
		payload, _ := json.Marshal(obj)
		fmt.Fprintf(w, "data: %s\n\n", payload)
		if flush != nil {
			flush.Flush()
		}
	}
	first := true
	say := func(text string) {
		whole.WriteString(text)
		if first {
			first = false
			chunk(map[string]any{"role": "assistant", "content": text}, nil)
			return
		}
		chunk(map[string]any{"content": text}, nil)
	}
	status := func(s string) { chunk(map[string]any{"reasoning_content": s}, nil) }
	// Heartbeats between prompts and through quiet stretches: a silent SSE
	// stream is idle-killed while the worker keeps going.
	stopKA := make(chan struct{})
	defer close(stopKA)
	go func() {
		t := time.NewTicker(sseKeepaliveEvery)
		defer t.Stop()
		for {
			select {
			case <-stopKA:
				return
			case <-t.C:
				smu.Lock()
				if wroteHeader {
					fmt.Fprint(w, ": keepalive\n\n")
					if flush != nil {
						flush.Flush()
					}
				}
				smu.Unlock()
			}
		}
	}()
	status(fmt.Sprintf("%d queued prompts - one after the other", n))
	steps, plan := b.planQueue(req, pending)
	if plan != "" {
		status(plan + "\n")
		say(fmt.Sprintf("**[captain] %s**\n\n", plan))
	}
	n = len(steps)

	// The history each turn sees: the transcript up to its prompt, with the
	// earlier queued prompts each followed by the answer it got.
	history := append([]oaiMessage(nil), req.Messages[:pending[0]]...)
	for k, step := range steps {
		if r.Context().Err() != nil || !req.ws.Steer.Interrupted().IsZero() {
			fmt.Printf("captain brain: queue stopped after %d/%d - the turn went away\n", k, n)
			break
		}
		text := step.text
		prompt := oaiMessage{Role: "user", Content: jsonString(text)}
		sub := req
		sub.Model = queueModel(text)
		sub.Stream = true
		sub.Messages = append(append([]oaiMessage(nil), history...), prompt)
		label := fmt.Sprintf("%d/%d", k+1, n)
		fmt.Printf("captain brain: queue %s → %s: %s\n", label, sub.Model, promptPeek(text))
		b.pushActivity(activity{Dir: req.ws.Dir, Kind: "route", Leg: sub.Model, Model: sub.Model, Text: fmt.Sprintf("queued %s: %s", label, promptPeek(text))})
		if k > 0 {
			say("\n\n---\n\n")
		}
		say(fmt.Sprintf("**[captain] queued %s** · %s\n\n", label, promptPeek(text)))
		var pmu sync.Mutex
		cap := &captureWriter{
			onStatus:  func(s string) { status(label + " · " + s) },
			onContent: func(d string) { pmu.Lock(); say(d); pmu.Unlock() },
		}
		func() {
			defer func() { // one prompt's failure must not take the rest down
				if rec := recover(); rec != nil {
					cap.status = 500
					cap.buf.WriteString(fmt.Sprintf("panic: %v", rec))
				}
			}()
			if b.chatFn != nil { // test seam
				b.chatFn(cap)
				return
			}
			ctx := context.WithValue(r.Context(), queuedKey{}, true)
			ctx = context.WithValue(ctx, deliverySessionKey{}, r.Header.Get(turnHeader))
			ctx = context.WithValue(ctx, queuedSteerKey{}, req.ws.Steer)
			b.chatCompletions(cap, chatRequestFrom(ctx, sub))
		}()
		answer, errText := cap.answer()
		if errText != "" || cap.status >= 400 {
			if errText == "" {
				errText = fmt.Sprintf("status %d", cap.status)
			}
			say(fmt.Sprintf("[captain: queued %s failed - %s]", label, promptPeek(errText)))
			answer = "[captain] failed: " + errText
		}
		history = append(history, prompt, oaiMessage{Role: "assistant", Content: jsonString(answer)})
	}
	if !req.Stream {
		writeJSON(w, 200, map[string]any{
			"id": id, "object": "chat.completion", "created": created, "model": "queue",
			"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": whole.String()}}},
		})
		return
	}
	chunk(map[string]any{}, "stop")
	smu.Lock()
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flush != nil {
		flush.Flush()
	}
	smu.Unlock()
}

// queueStep is one turn of a queue: the prompt's text, with any note (a
// queued /btw) the director attached to it.
type queueStep struct{ text string }

// planQueue decides the order a queue runs in (pkg queue_order.go): with two
// or more prompts the director orders them and attaches each /btw to the
// prompt it concerns; with one prompt the notes simply join it. It returns
// the steps and one line saying what changed, empty when nothing did.
// CAPTAIN_QUEUE_ORDER=off runs the queue as typed.
func (b *brain) planQueue(req oaiChatReq, pending []int) ([]queueStep, string) {
	// A signed turn must arrive byte for byte, independently of adjacent notes.
	for _, idx := range pending {
		if _, _, marked := splitDelivery(messageText(req.Messages[idx].Content)); marked {
			order, _ := recordsFirst(pending, func(i int) bool {
				body, _, _ := splitDelivery(messageText(req.Messages[i].Content))
				return isRecordTask(body)
			})
			steps := make([]queueStep, 0, len(order))
			for _, i := range order {
				steps = append(steps, queueStep{text: messageText(req.Messages[i].Content)})
			}
			return steps, ""
		}
	}
	items := make([]captaincode.QueueItem, len(pending))
	prompts := 0
	for i, idx := range pending {
		t := strings.TrimSpace(messageText(req.Messages[idx].Content))
		items[i] = captaincode.QueueItem{Text: t, Note: captaincode.IsQueueNote(t)}
		if !items[i].Note {
			prompts++
		}
	}
	// A decision record runs before the queue's other prompts, whatever
	// order they take: they should work from the user's answer
	// (brain_recordfirst.go).
	isRecord := func(i int) bool { return !items[i].Note && isRecordTask(items[i].Text) }
	if prompts == 0 || os.Getenv("CAPTAIN_QUEUE_ORDER") == "off" {
		order := make([]int, len(items))
		for i := range items {
			order[i] = i
		}
		order, moved := recordsFirst(order, isRecord)
		steps := make([]queueStep, len(items))
		for k, i := range order {
			steps[k] = queueStep{text: items[i].Text}
		}
		if moved {
			line := "queue: decision records first"
			fmt.Printf("captain brain: %s\n", line)
			return steps, line
		}
		return steps, ""
	}
	plan := captaincode.TypedQueueOrder(items)
	if prompts >= 2 {
		var err error
		if b.orderQueueFn != nil {
			plan, err = b.orderQueueFn(items)
		} else {
			b.mu.Lock()
			mgr := captaincode.Manager{Director: b.effectiveDirector(), Port: b.mgr.Port}
			b.mu.Unlock()
			mgr.CallLabel, mgr.OnCall = "review", b.chargeOwnTask("queue: order the queued prompts")
			plan, err = mgr.OrderQueue(items)
		}
		if err != nil {
			fmt.Printf("captain brain: queue order: %v - running as typed\n", err)
		}
		plan = captaincode.CheckQueueOrder(plan, items)
	}
	var recordsMoved bool
	plan.Order, recordsMoved = recordsFirst(plan.Order, isRecord)
	notes := map[int][]string{}
	for ni := range items {
		if target, ok := plan.Notes[ni]; ok {
			note := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(items[ni].Text), "/btw"))
			notes[target] = append(notes[target], note)
		}
	}
	steps := make([]queueStep, 0, len(plan.Order))
	var order []string
	reordered := false
	for k, i := range plan.Order {
		text := items[i].Text
		for _, note := range notes[i] {
			// Plain text, not a "[…]" block: lastUserTurn ends a turn at the
			// first "\n\n[", and the note is part of this turn.
			text += "\n\nA note I added while this was queued: " + note
		}
		steps = append(steps, queueStep{text: text})
		order = append(order, fmt.Sprint(i+1))
		if k > 0 && i < plan.Order[k-1] {
			reordered = true
		}
	}
	var parts []string
	if reordered {
		parts = append(parts, "order: "+strings.Join(order, " → "))
	}
	if recordsMoved {
		parts = append(parts, "decision records first")
	}
	for ni := range items {
		if target, ok := plan.Notes[ni]; ok && target >= 0 {
			parts = append(parts, fmt.Sprintf("note %d joins %d", ni+1, target+1))
		}
	}
	if len(parts) == 0 {
		return steps, ""
	}
	line := "queue: " + strings.Join(parts, " · ")
	if plan.Why != "" && reordered {
		line += " - " + plan.Why
	}
	fmt.Printf("captain brain: %s\n", line)
	return steps, line
}

// queuedKey marks a request the queue runner issued: it never splits again.
type queuedKey struct{}

// handledTTL bounds how long a run prompt is remembered.
const handledTTL = 30 * 24 * time.Hour

// unhandled drops the prompts the brain already ran from a queue. A failed
// reply is dropped from the transcript the fork replays, so the prompt it
// answered looks unanswered: a /repeat whose reply ended in an APIError on
// 27 September ran again, first in the queue, ahead of the prompt typed
// four days later (2026-10-01). The newest prompt always runs; nil when
// fewer than two are left to queue.
func (b *brain) unhandled(dir string, msgs []oaiMessage, pending []int) []int {
	if pending == nil {
		return nil
	}
	last := pending[len(pending)-1]
	var out []int
	for k, idx := range pending {
		if idx != last && b.wasHandled(promptKey(dir, msgs, idx)) {
			fmt.Printf("captain brain: queue skips a prompt already run: %s\n", promptPeek(messageText(msgs[idx].Content)))
			continue
		}
		if _, _, marked := splitDelivery(messageText(msgs[idx].Content)); !marked && restatedLater(msgs, idx, pending[k+1:]) {
			fmt.Printf("captain brain: queue skips a prompt a later one repeats: %s\n", promptPeek(messageText(msgs[idx].Content)))
			continue
		}
		out = append(out, idx)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// restatedLater reports whether a prompt queued after msgs[idx] repeats it:
// the same prompt typed again, or a later one that quotes its task whole.
// Only the later one runs. Live 2026-12-01: after a turn failed, the user
// queued one slide request and then a prompt carrying both that request
// and the failed one, and the queue ran the first request twice. A short
// task ("continue", "yes") counts only when typed again exactly, and a /btw
// note is never dropped: planQueue attaches it to its prompt.
func restatedLater(msgs []oaiMessage, idx int, later []int) bool {
	text := strings.TrimSpace(messageText(msgs[idx].Content))
	if captaincode.IsQueueNote(text) {
		return false
	}
	task := queueTaskText(stripLeadingDirectives(text))
	for _, j := range later {
		other := strings.TrimSpace(messageText(msgs[j].Content))
		if captaincode.IsQueueNote(other) {
			continue
		}
		if other == text || (len(task) >= 24 && strings.Contains(queueTaskText(other), task)) {
			return true
		}
	}
	return false
}

// queueTaskText normalizes a prompt for restatedLater: lower case, one space
// between words, no closing punctuation.
func queueTaskText(s string) string {
	return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(s), " ")), " .!?;:")
}

// promptKey names a prompt by its place in the conversation: the folder,
// the prompt and the three messages before it. A "continue" typed again
// follows other messages and is a new prompt; a stale one replayed from
// the transcript follows the same ones.
func promptKey(dir string, msgs []oaiMessage, idx int) string {
	h := sha256.New()
	h.Write([]byte(dir))
	for _, m := range msgs[max(0, idx-3) : idx+1] {
		fmt.Fprintf(h, "\x00%s\x00%s", m.Role, strings.TrimSpace(messageText(m.Content)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (b *brain) markHandled(key string) {
	b.hmu.Lock()
	defer b.hmu.Unlock()
	b.loadHandledLocked()
	now := time.Now()
	for k, at := range b.handled {
		if now.Sub(at) > handledTTL {
			delete(b.handled, k)
		}
	}
	b.handled[key] = now
	path := handledPath()
	if path == "" {
		return
	}
	data, _ := json.Marshal(b.handled)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

func (b *brain) wasHandled(key string) bool {
	b.hmu.Lock()
	defer b.hmu.Unlock()
	b.loadHandledLocked()
	_, ok := b.handled[key]
	return ok
}

func (b *brain) loadHandledLocked() {
	if b.handled != nil {
		return
	}
	b.handled = map[string]time.Time{}
	if data, err := os.ReadFile(handledPath()); err == nil {
		_ = json.Unmarshal(data, &b.handled)
	}
}

func handledPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".captaincode", "handled.json")
}

type queuedSteerKey struct{}
