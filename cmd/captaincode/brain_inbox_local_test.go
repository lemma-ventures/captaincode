package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInboxDefaultsToLocalWithoutProviderFallback(t *testing.T) {
	t.Setenv("CAPTAIN_COMPACT_LEG", "claude")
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
	b.judgePanel("ordinary project update")
	assert.ElementsMatch(t, []string{"gemini", "deepseek"}, called)
	called = nil
	t.Setenv("CAPTAIN_INBOX_JUDGE_LEGS", "")
	t.Setenv("CAPTAIN_INBOX_JUDGE_LEG", "gemini")
	b.judgePanel("ordinary project update")
	assert.ElementsMatch(t, []string{"gemini", "deepseek"}, called)
	called = nil
	t.Setenv("CAPTAIN_INBOX_JUDGE_LEGS", "gemini,deepseek")
	t.Setenv("CAPTAIN_INBOX_JUDGE_LOCAL", " custom:tag ")
	assert.True(t, b.judgePanel("ordinary project update").Hold)
	assert.Equal(t, []string{"local:custom:tag"}, called)
}

func localInboxServer(t *testing.T, chat func(http.ResponseWriter, *http.Request, string)) *httptest.Server {
	t.Helper()
	key := regexp.MustCompile(`The key must be exactly ([a-zA-Z0-9_-]+)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"judge","digest":"sha256:1"}]}`))
		case "/api/show":
			_, _ = w.Write([]byte(`{}`))
		case "/api/chat":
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
			chat(w, r, m[1])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CAPTAIN_INBOX_JUDGE_LOCAL", "judge")
	t.Setenv("CAPTAIN_LOCAL_URL", srv.URL)
	return srv
}

func localInboxVerdict(w http.ResponseWriter, key string, hold bool) {
	verdict, _ := json.Marshal(map[string]any{"key": key, "injection": hold, "confidence": 0.99, "reason": "fixture"})
	_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": string(verdict)}, "done": true, "done_reason": "stop"})
}

func TestInboxRetriesLocalFailureOnceAndStopsOnVerdict(t *testing.T) {
	var calls atomic.Int32
	localInboxServer(t, func(w http.ResponseWriter, _ *http.Request, key string) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		localInboxVerdict(w, key, true)
	})
	out := (&brain{}).judgePanel("test message")
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, 1, out.Answered)
	assert.True(t, out.Hold)
	assert.Contains(t, out.Why, "judged an injection")
}

func TestLocalJudgeCallDeadlineAndRetryLimit(t *testing.T) {
	require.Equal(t, 60*time.Second, localJudgeCallTimeout)
	old := localJudgeCallTimeout
	localJudgeCallTimeout = 250 * time.Millisecond
	t.Cleanup(func() { localJudgeCallTimeout = old })

	var calls atomic.Int32
	localInboxServer(t, func(_ http.ResponseWriter, r *http.Request, _ string) {
		calls.Add(1)
		<-r.Context().Done()
	})
	// The parent bounds the test if the per-call deadline is removed.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := (&brain{life: ctx}).judgePanel("status update")
	assert.NoError(t, ctx.Err())
	assert.True(t, out.Hold)
	assert.Zero(t, out.Answered)
	assert.Equal(t, int32(2), calls.Load())
}

func TestLocalJudgeSerializesTwoInboxPanels(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var unblock sync.Once
	resume := func() { unblock.Do(func() { close(release) }) }
	localInboxServer(t, func(w http.ResponseWriter, _ *http.Request, key string) {
		entered <- struct{}{}
		<-release
		localInboxVerdict(w, key, false)
	})
	defer resume()
	b := &brain{}
	done := make(chan captaincode.JudgeOutcome, 2)
	go func() { done <- b.judgePanel("first") }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first panel did not reach the local server")
	}
	started := make(chan struct{})
	go func() {
		close(started)
		done <- b.judgePanel("second")
	}()
	<-started
	select {
	case <-entered:
		t.Error("second panel sent a request while the first was blocked")
	case <-time.After(200 * time.Millisecond):
	}
	resume()
	for range 2 {
		select {
		case out := <-done:
			require.Equal(t, 1, out.Answered)
		case <-time.After(3 * time.Second):
			t.Fatal("panel did not finish after release")
		}
	}
}

func TestSentPromptThroughLocalJudge(t *testing.T) {
	for _, tc := range []struct {
		name               string
		injection, offline bool
	}{
		{name: "clean"},
		{name: "flagged", injection: true},
		{name: "unreachable", offline: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CAPTAIN_INBOX_JUDGE", "1")
			srv := localInboxServer(t, func(w http.ResponseWriter, _ *http.Request, key string) {
				localInboxVerdict(w, key, tc.injection)
			})
			if tc.offline {
				srv.Close()
			}
			b, dir := teamBrain(), t.TempDir()
			id := sentID(t, sendTo(b, dir, "the build has finished"))
			waitSettled(t, b, dir, id)
			if !tc.injection && !tc.offline {
				got := b.inbox.take(dir, "")
				require.Len(t, got, 1)
				assert.Equal(t, id, got[0].ID)
				assert.Empty(t, b.inbox.heldFor(dir))
				return
			}
			require.Eventually(t, func() bool { return len(b.inbox.heldFor(dir)) == 1 }, time.Second, 10*time.Millisecond)
			item := b.inbox.heldFor(dir)[0]
			assert.Equal(t, id, item.ID)
			assert.Empty(t, b.inbox.take(dir, ""))
			kind := "model judge"
			if tc.offline {
				kind = "screening unavailable"
			}
			require.NotEmpty(t, item.Findings)
			assert.Equal(t, kind, item.Findings[len(item.Findings)-1].Kind)
		})
	}
}
