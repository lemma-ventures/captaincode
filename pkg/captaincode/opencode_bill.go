package captaincode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// OpencodeBill is what an opencode run cost, summed from the serve's own
// per-message records: every assistant message the run produced in its
// session and in every descendant session (the task tool's subagents).
//
// The /message POST answers with the LAST assistant message only. An agent
// turn is one assistant message per step - a kimi run on 2026-11-17 was 175
// messages - and a subagent's steps live in child sessions. Pricing the final
// message's tokens with the registry recorded $0.94 for a run OpenRouter
// billed $11.07; over 35 kimi runs Captain recorded $25.65 against about $90.
// opencode already holds the provider's price per message, cache tokens
// included, so the bill comes from there.
type OpencodeBill struct {
	CostUSD    float64
	Input      int
	Output     int // includes reasoning tokens, which are billed as output
	CacheRead  int
	CacheWrite int
	Messages   int // assistant messages counted
	Sessions   int // sessions walked (the run's own plus descendants)
}

// Total is every token the run's messages consumed, cache included - the
// same sense as claude's run total.
func (b OpencodeBill) Total() int { return b.Input + b.Output + b.CacheRead + b.CacheWrite }

// TokenUsage is the bill's split as the run-scoped usage record.
func (b OpencodeBill) TokenUsage() *TokenUsage {
	return &TokenUsage{Input: tokenCount(b.Input), Output: tokenCount(b.Output), CacheRead: tokenCount(b.CacheRead),
		CacheWrite: tokenCount(b.CacheWrite), Source: "opencode", Scope: "run"}
}

// opencodeBillSessionCap bounds the descendant walk: a runaway subagent tree
// must not turn accounting into hundreds of requests.
const opencodeBillSessionCap = 64

// opencodeBillTimeout bounds the whole bill lookup after a run. Short: it
// runs on every return path, a stall's included, and a run must never hang
// on its own accounting. A serve that cannot answer in time leaves the
// POST's figures, and the cost stays an estimate.
const opencodeBillTimeout = 5 * time.Second

// opencodeSickBillTimeout bounds the lookup after a stall, a cap or a stop.
const opencodeSickBillTimeout = time.Second

// opencodeMessageInfo is the part of one /session/{id}/message entry the
// bill reads.
type opencodeMessageInfo struct {
	Info struct {
		Role   string  `json:"role"`
		Cost   float64 `json:"cost"`
		Tokens struct {
			Input     int `json:"input"`
			Output    int `json:"output"`
			Reasoning int `json:"reasoning"`
			Cache     struct {
				Read  int `json:"read"`
				Write int `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
		Time struct {
			Created int64 `json:"created"`
		} `json:"time"`
	} `json:"info"`
}

// sessionBill sums the bill of session and its descendants for the
// assistant messages created at or after since. ok is false when the run's
// own session could not be read: the caller keeps what the POST reported.
// A child that cannot be read is skipped - its parent's cost still counts.
func sessionBill(ctx context.Context, client *http.Client, baseURL, session string, since time.Time) (OpencodeBill, bool) {
	var bill OpencodeBill
	if session == "" {
		return bill, false
	}
	// A second of slack: opencode stamps the message with its own clock.
	cutoff := since.Add(-time.Second).UnixMilli()
	seen := map[string]bool{}
	queue := []string{session}
	for len(queue) > 0 && len(seen) < opencodeBillSessionCap {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		var msgs []opencodeMessageInfo
		if !getJSON(ctx, client, baseURL+"/session/"+id+"/message", &msgs) {
			if id == session {
				return OpencodeBill{}, false
			}
			continue
		}
		bill.Sessions++
		for _, m := range msgs {
			if m.Info.Role != "assistant" || (m.Info.Time.Created > 0 && m.Info.Time.Created < cutoff) {
				continue
			}
			t := m.Info.Tokens
			bill.CostUSD += m.Info.Cost
			bill.Input += t.Input
			bill.Output += t.Output + t.Reasoning
			bill.CacheRead += t.Cache.Read
			bill.CacheWrite += t.Cache.Write
			bill.Messages++
		}
		var kids []struct {
			ID string `json:"id"`
		}
		if getJSON(ctx, client, baseURL+"/session/"+id+"/children", &kids) {
			for _, k := range kids {
				if k.ID != "" && !seen[k.ID] {
					queue = append(queue, k.ID)
				}
			}
		}
	}
	return bill, true
}

// getJSON GETs url into out; false on any transport, status or shape error.
func getJSON(ctx context.Context, client *http.Client, url string, out any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	// A long agent session carries every tool output in its parts.
	return json.NewDecoder(io.LimitReader(resp.Body, 256<<20)).Decode(out) == nil
}

// applyBill replaces the final-message figures on res with the run's bill
// from opencode, when the serve can say. A run that ended in an error still
// spent money: the bill is applied on every path that reached the provider.
//
// runErr is how the run ended. A session the serve no longer has holds no
// bill. A run that stalled or ran out of time ended on a serve that may be
// the thing that is sick, so its lookup gets a second, not five: the brain
// must never hang on a dead worker's accounting.
func (d *OpencodeDispatcher) applyBill(res *Result, since time.Time, runErr error) {
	if d.SessionID == "" || errors.Is(runErr, ErrSessionNotFound) {
		return
	}
	timeout := opencodeBillTimeout
	if errors.Is(runErr, ErrWorkerStalled) || errors.Is(runErr, ErrWorkerTimeout) || errors.Is(runErr, ErrInterrupted) {
		timeout = opencodeSickBillTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := d.Client
	if client != nil {
		c := *client
		c.Timeout = 0 // bounded by ctx
		client = &c
	}
	bill, ok := sessionBill(ctx, client, d.BaseURL, d.SessionID, since)
	if !ok || bill.Messages == 0 {
		return
	}
	if bill.CostUSD > 0 {
		res.CostUSD, res.CostSource = bill.CostUSD, CostSourceOpencode
	}
	if bill.Total() >= res.Tokens {
		res.Tokens = bill.Total()
		res.TokenUsage = bill.TokenUsage()
	}
}

// CostSourceOpencode marks a cost summed from opencode's per-message bill.
const CostSourceOpencode = "opencode"
