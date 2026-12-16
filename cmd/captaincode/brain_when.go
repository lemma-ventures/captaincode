package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

func (b *brain) handleWhen(ctx context.Context, w http.ResponseWriter, req oaiChatReq, raw string, p captaincode.Program, parseErr error, claim func(string) error) bool {
	if parseErr != nil {
		writeErr(w, 400, parseErr.Error())
		return true
	}
	if !workflowEnabled() {
		writeErr(w, 400, "/when requires the workflow runner")
		return true
	}
	if req.outcome != nil || (req.internal && ctx.Value(queuedKey{}) == nil) || req.ws.ReadOnly || req.ws.SentBy != "" {
		writeErr(w, 403, "/when must be started by a typed user turn")
		return true
	}
	budget := repeatHardCap()
	target := min(p.MaxTurns(budget), budget)
	key := promptKey(req.ws.Dir, req.Messages, lastUserIndex(req.Messages))
	b.rmu.Lock()
	var th *repeatThread
	active, inFolder := 0, false
	for _, candidate := range b.repeatState() {
		if candidate.whenKey == key {
			th = candidate
		}
		if candidate.program == nil || candidate.program.Kind != captaincode.ProgramWhen || !candidate.whenRunning {
			continue
		}
		active++
		if candidate.belongs(req.ws.Dir) {
			inFolder = true
		}
	}
	joined := th != nil
	if !joined && (inFolder || active >= captaincode.WhenMaxActive) {
		b.rmu.Unlock()
		writeErr(w, 409, "/when allows one active instruction per workspace and 16 per brain; stop the existing thread first")
		return true
	}
	if !joined {
		if err := claim(key); err != nil {
			b.rmu.Unlock()
			writeErr(w, 409, err.Error())
			return true
		}
		runCtx, cancel := context.WithCancel(context.Background())
		th = &repeatThread{id: newRepeatID(), dir: req.ws.Dir, origin: req.ws.Origin, task: raw, target: target, started: time.Now(), cancel: cancel, program: &p, whenKey: key, whenWaiting: true, whenRunning: true}
		b.repeatState()[th.id] = th
		pr := &progRun{b: b, th: th, base: req, budget: budget, plan: programPlan(p)}
		go func() {
			defer cancel()
			defer func() { b.rmu.Lock(); th.whenRunning = false; b.rmu.Unlock() }()
			pr.run(runCtx, p)
		}()
	}
	b.rmu.Unlock()
	emit, status, finish := newCompletionWriter(w, req, "when")
	defer finish()
	if joined {
		emit(fmt.Sprintf("**request already accepted as thread %s**\n\n", th.id))
	} else {
		emit(fmt.Sprintf("**waiting thread %s started**\n\n%s\n\nThe action starts once after an exact branch match. Checks use GitHub CLI credentials and make no model calls. Esc stops watching. Use `/repeat abort %s` to cancel or `/repeat status` to inspect.\n", th.id, p.Outline(), th.id))
	}
	if ctx.Value(queuedKey{}) == nil {
		b.repeatWatch(ctx, emit, status, req.ws.Dir, th.id)
	}
	return true
}

func (pr *progRun) when(ctx context.Context, p captaincode.Program, prior []progStep, pos string, probe func(context.Context, captaincode.WhenSpec) (bool, error)) progResult {
	checks := 0
	err := captaincode.WaitWhen(ctx, *p.When, func(checkCtx context.Context) (bool, error) {
		if res, stop := pr.stopCheck(checkCtx); stop {
			return false, fmt.Errorf("%s", res.reason)
		}
		checks++
		met, err := probe(checkCtx, *p.When)
		pr.liveNote(fmt.Sprintf("condition check %d/%d: matched=%t", checks, p.When.Checks, met && err == nil))
		return met, err
	})
	if err != nil {
		return progResult{halt: true, reason: "condition stopped: " + err.Error()}
	}
	pr.b.rmu.Lock()
	pr.th.whenWaiting = false
	pr.b.rmu.Unlock()
	if res, stop := pr.stopCheck(ctx); stop {
		return res
	}
	return pr.exec(ctx, p.Steps[0], prior, at(pos, "then"))
}
