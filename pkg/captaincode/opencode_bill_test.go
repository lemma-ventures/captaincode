package captaincode

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assistantMsg is one /session/{id}/message entry as opencode serves it.
func assistantMsg(at time.Time, cost float64, in, out, reasoning, read, write int) string {
	return fmt.Sprintf(`{"info":{"role":"assistant","cost":%g,"tokens":{"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}},"time":{"created":%d}},"parts":[{"type":"text","text":"step"}]}`,
		cost, in, out, reasoning, read, write, at.UnixMilli())
}

// billServe fakes a serve whose /message POST answers with the final
// message only, the way opencode does, while GET lists every message.
func billServe(t *testing.T, postBody string, sessions map[string][]string, children map[string][]string) *httptest.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // nothing a run writes lands in the real state dir
	mux := http.NewServeMux()
	mux.HandleFunc("/session/", func(w http.ResponseWriter, r *http.Request) {
		var id, what string
		fmt.Sscanf(r.URL.Path, "/session/%s", &id)
		for i := range id {
			if id[i] == '/' {
				id, what = id[:i], id[i+1:]
				break
			}
		}
		switch {
		case what == "message" && r.Method == http.MethodPost:
			w.Write([]byte(postBody))
		case what == "message":
			msgs, ok := sessions[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte("[" + join(msgs) + "]"))
		case what == "children":
			out := ""
			for i, k := range children[id] {
				if i > 0 {
					out += ","
				}
				out += `{"id":"` + k + `","parentID":"` + id + `"}`
			}
			w.Write([]byte("[" + out + "]"))
		default:
			w.Write([]byte(`{}`))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

// finalOnly is the POST answer: the last step's tokens, no cost field use.
const finalOnly = `{"info":{"modelID":"moonshotai/kimi-k3.1-pro","providerID":"openrouter","tokens":{"total":143411,"input":499,"output":446,"cache":{"read":142336,"write":0}}},"parts":[{"type":"text","text":"done"}]}`

// The 2026-11-17 undercount: an agent turn is one assistant message per
// step, plus a subagent's steps in a child session, and the POST returns the
// last message only. The recorded cost must be opencode's bill for all of it.
func TestOpencodeRunBillsEveryStepAndEverySubagent(t *testing.T) {
	now := time.Now()
	srv := billServe(t, finalOnly, map[string][]string{
		"ses_run": {
			`{"info":{"role":"user","time":{"created":` + fmt.Sprint(now.UnixMilli()) + `}},"parts":[]}`,
			assistantMsg(now.Add(-time.Hour), 9.99, 1, 1, 0, 0, 0), // an earlier turn in a reused session: not this run
			assistantMsg(now, 0.40, 2000, 300, 100, 100000, 5000),
			assistantMsg(now, 0.50, 1000, 400, 0, 120000, 0),
			assistantMsg(now, 0.60, 499, 446, 0, 142336, 0),
		},
		"ses_kid":   {assistantMsg(now, 0.25, 800, 200, 0, 30000, 0)},
		"ses_grand": {assistantMsg(now, 0.05, 100, 50, 0, 0, 0)},
	}, map[string][]string{"ses_run": {"ses_kid"}, "ses_kid": {"ses_grand"}})

	d := &OpencodeDispatcher{BaseURL: srv.URL, SessionID: "ses_run", Client: srv.Client()}
	res, err := d.Run(LegKimi, "do the work")
	require.NoError(t, err)
	assert.Equal(t, "done", res.Text)
	assert.InDelta(t, 1.80, res.CostUSD, 1e-9, "every step of the run and its subagents, not the earlier turn")
	assert.Equal(t, CostSourceOpencode, res.CostSource)
	require.NotNil(t, res.TokenUsage)
	assert.Equal(t, "run", res.TokenUsage.Scope)
	assert.Equal(t, 2000+1000+499+800+100, *res.TokenUsage.Input)
	assert.Equal(t, 300+100+400+446+200+50, *res.TokenUsage.Output, "reasoning is billed as output")
	assert.Equal(t, 100000+120000+142336+30000, *res.TokenUsage.CacheRead)
	assert.Equal(t, 5000, *res.TokenUsage.CacheWrite)
	assert.Equal(t, 4399+1496+392336+5000, res.Tokens)

	u := ResultUsage(LegKimi, res)
	assert.Equal(t, UsageMeasured, u.CostStatus, "opencode's bill is a measured cost")
	assert.Equal(t, CostSourceOpencode, u.PriceSource)
	assert.InDelta(t, 1.80, u.CostUSD, 1e-9)
}

// A run that fails after reaching the provider still spent: the error path
// carries the bill too.
func TestOpencodeFailedRunStillCarriesItsBill(t *testing.T) {
	now := time.Now()
	failed := `{"info":{"error":{"name":"UnknownError","data":{"message":"something broke upstream"}},"tokens":{"total":0}},"parts":[]}`
	srv := billServe(t, failed, map[string][]string{
		"ses_run": {assistantMsg(now, 0.70, 1000, 100, 0, 50000, 0)},
	}, nil)
	d := &OpencodeDispatcher{BaseURL: srv.URL, SessionID: "ses_run", Client: srv.Client()}
	res, err := d.Run(LegCarbon, "do the work")
	require.Error(t, err)
	assert.InDelta(t, 0.70, res.CostUSD, 1e-9)
	assert.Equal(t, 51100, res.Tokens)
}

// When the serve cannot list the session, the POST's figures stay and the
// cost stays an estimate, marked as one.
func TestOpencodeBillUnavailableFallsBackToTheEstimate(t *testing.T) {
	srv := billServe(t, finalOnly, map[string][]string{}, nil)
	d := &OpencodeDispatcher{BaseURL: srv.URL, SessionID: "ses_run", Client: srv.Client()}
	res, err := d.Run(LegKimi, "do the work")
	require.NoError(t, err)
	assert.Zero(t, res.CostUSD)
	assert.Empty(t, res.CostSource)
	assert.Equal(t, 143411, res.Tokens)
	assert.Equal(t, "final_message", res.TokenUsage.Scope)
	u := ResultUsage(LegKimi, res)
	assert.Equal(t, UsageEstimated, u.CostStatus)
	assert.Equal(t, "registry:"+string(LegKimi), u.PriceSource)
}

// A bill whose messages carry no price (a model opencode has no price for)
// keeps the run's tokens, and the estimate prices their split - cache reads
// at a tenth - instead of 3:1 over a total that is mostly cache.
func TestOpencodeUnpricedBillEstimatesTheRunSplit(t *testing.T) {
	now := time.Now()
	srv := billServe(t, finalOnly, map[string][]string{
		"ses_run": {assistantMsg(now, 0, 1000, 1000, 0, 1000000, 0), assistantMsg(now, 0, 0, 0, 0, 0, 0)},
	}, nil)
	d := &OpencodeDispatcher{BaseURL: srv.URL, SessionID: "ses_run", Client: srv.Client()}
	res, err := d.Run(LegKimi, "do the work")
	require.NoError(t, err)
	assert.Zero(t, res.CostUSD)
	assert.Equal(t, "run", res.TokenUsage.Scope)
	u := ResultUsage(LegKimi, res)
	assert.Equal(t, UsageEstimated, u.CostStatus)
	assert.Equal(t, "registry-split:"+string(LegKimi), u.PriceSource)
	// kimi: $2/M in, $10/M out, cache read at $0.20/M.
	assert.InDelta(t, (1000*2+1000*10+1000000*0.2)/1e6, u.CostUSD, 1e-9)
}

func TestEstimateSplitCostNeedsAWholeRun(t *testing.T) {
	n := func(v int) *int { return &v }
	_, ok := EstimateSplitCost(LegKimi, &TokenUsage{Input: n(1), Output: n(1), Scope: "final_message"})
	assert.False(t, ok, "one message's split says nothing about the steps before it")
	_, ok = EstimateSplitCost(LegKimi, &TokenUsage{Input: n(1), Scope: "run"})
	assert.False(t, ok, "incomplete split")
	_, ok = EstimateSplitCost(LegClaude, &TokenUsage{Input: n(1), Output: n(1), Scope: "run"})
	assert.False(t, ok, "subscription legs have no marginal price")
}

func TestCarrySpendKeepsTheAbandonedAttemptsBill(t *testing.T) {
	n := func(v int) *int { return &v }
	stalled := Result{CostUSD: 0.4, CostSource: CostSourceOpencode, Tokens: 100,
		TokenUsage: &TokenUsage{Input: n(60), Output: n(40), CacheRead: n(0), CacheWrite: n(0), Source: "opencode", Scope: "run"}}
	retry := Result{Text: "ok", CostUSD: 0.6, CostSource: CostSourceOpencode, Tokens: 200,
		TokenUsage: &TokenUsage{Input: n(150), Output: n(50), CacheRead: n(0), CacheWrite: n(0), Source: "opencode", Scope: "run"}}
	got := carrySpend(stalled, retry)
	assert.Equal(t, "ok", got.Text)
	assert.InDelta(t, 1.0, got.CostUSD, 1e-9)
	assert.Equal(t, 300, got.Tokens)
	assert.Equal(t, 210, *got.TokenUsage.Input)
	assert.Equal(t, retry, carrySpend(Result{}, retry), "nothing spent, nothing changed")
}
