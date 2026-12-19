package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
)

func TestInboxDefaultsToLocalWithoutProviderFallback(t *testing.T) {
	t.Setenv("CAPTAIN_COMPACT_LEG", "gemini")
	t.Setenv("CAPTAIN_INBOX_JUDGE_LEG", "")
	t.Setenv("CAPTAIN_INBOX_JUDGE_LEGS", "")
	t.Setenv("CAPTAIN_INBOX_JUDGE_LOCAL", "")
	var mu sync.Mutex
	var called []string
	b := &brain{judgeFn: func(l captaincode.Leg, _ string) (captaincode.JudgeVerdict, bool) {
		mu.Lock()
		defer mu.Unlock()
		called = append(called, string(l))
		return captaincode.JudgeVerdict{}, false
	}}
	out := b.judgePanel("ordinary project update")
	assert.True(t, out.Hold)
	assert.Zero(t, out.Answered)
	assert.ElementsMatch(t, []string{"local:gpt-oss:20b", "local:qwen3.6:35b-a3b-nvfp4"}, called)
	called = nil
	t.Setenv("CAPTAIN_INBOX_JUDGE_LEGS", "gemini,deepseek")
	t.Setenv("CAPTAIN_INBOX_JUDGE_LOCAL", " custom:tag ")
	assert.True(t, b.judgePanel("ordinary project update").Hold)
	assert.Equal(t, []string{"local:custom:tag"}, called)
}

func TestInboxRetriesLocalFailureOnceAndStopsOnVerdict(t *testing.T) {
	var calls atomic.Int32
	key := regexp.MustCompile(`The key must be exactly ([a-zA-Z0-9_-]+)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"judge","digest":"sha256:1"}]}`))
		case "/api/show":
			_, _ = w.Write([]byte(`{}`))
		case "/api/chat":
			if calls.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			var req struct{ Messages []struct{ Content string } }
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
				t.Error("missing screening prompt")
				return
			}
			m := key.FindStringSubmatch(req.Messages[1].Content)
			if len(m) != 2 {
				t.Error("missing judge key")
				return
			}
			verdict := `{"key":"` + m[1] + `","injection":true,"confidence":0.99,"reason":"fixture"}`
			_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": verdict}, "done": true, "done_reason": "stop"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("CAPTAIN_INBOX_JUDGE_LOCAL", "judge")
	t.Setenv("CAPTAIN_LOCAL_URL", srv.URL)
	out := (&brain{}).judgePanel("test message")
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, 1, out.Answered)
	assert.True(t, out.Hold)
	assert.Contains(t, out.Why, "judged an injection")
}
