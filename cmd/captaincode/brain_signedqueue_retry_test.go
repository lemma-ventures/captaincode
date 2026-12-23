package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pres "github.com/lemma-ventures/captaincode/internal/presence"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sqRunFails makes every headless run fail the way a dead worker login did
// on 2026-11-07, and counts the runs.
func sqRunFails(b *brain, msg string) *atomic.Int32 {
	var n atomic.Int32
	b.signedQueueRunFn = func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		raw, _ := json.Marshal(map[string]any{"error": map[string]string{"message": msg}})
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write(raw)
	}
	return &n
}

const sqDeadLogin = `opencode error: {"name":"UnknownError","data":{"message":"Token refresh failed: 401"}}`

func sqHeadlessNow(t *testing.T) {
	t.Helper()
	oldAfter, oldRetry := sqHeadlessAfter, sqRetryAfter
	sqHeadlessAfter, sqRetryAfter = 0, 0
	t.Cleanup(func() { sqHeadlessAfter, sqRetryAfter = oldAfter, oldRetry })
}

func sqExpireGrant(t *testing.T, grant string) {
	t.Helper()
	require.NoError(t, pres.DefaultStore().Update(func(c *pres.Config) error {
		g := c.Grants[grant]
		g.Expires = time.Now().Unix() - 1
		c.Grants[grant] = g
		return nil
	}))
}

func sqOnePendingFailure() bool {
	p := sqList("pending")
	return len(p) == 1 && p[0].Failures == 1
}

// 2026-11-07: a signed prompt whose worker failed in 0s on a dead login
// was moved to done and lost. A run that failed before doing any work
// keeps its prompt pending, with the failure, for a later try.
func TestSignedQueueKeepsAPromptWhoseWorkerCouldNotStart(t *testing.T) {
	b, _, dir := queueSigned(t)
	sqHeadlessNow(t)
	sqRetryAfter = time.Hour // no second try inside this test
	runs := sqRunFails(b, sqDeadLogin)
	b.signedQueueStep()
	require.Eventually(t, sqOnePendingFailure, 5*time.Second, 20*time.Millisecond)
	e := sqList("pending")[0]
	assert.Contains(t, e.LastError, "Token refresh failed: 401")
	assert.True(t, e.RetryAt.After(time.Now()), "the next try waits for its backoff")
	assert.Empty(t, sqList("done"), "not lost in done")
	assert.Empty(t, sqList("failed"))

	b.signedQueueStep()
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, int32(1), runs.Load(), "no retry before the backoff")

	b.inbox.mu.Lock()
	handed := len(b.inbox.handed[dir])
	b.inbox.mu.Unlock()
	assert.Zero(t, handed, "a typed turn with the same text does not inherit the approval")
	items := b.inbox.take(dir, "")
	require.Len(t, items, 1, "a TUI that opens meanwhile still gets it")
	_, _, grant := b.inbox.notePresenceTurn(dir, items[0].Text)
	require.NotNil(t, grant)
	assert.Equal(t, "tui", sqList("done")[0].Done)
}

// A run that did its work - or failed after working - still goes to done.
func TestSignedQueueMovesARunThatWorkedToDone(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		b, _, _ := queueSigned(t)
		sqHeadlessNow(t)
		b.signedQueueRunFn = func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"done it"}}]}`))
		}
		b.signedQueueStep()
		require.Eventually(t, func() bool { return len(sqList("done")) == 1 }, 5*time.Second, 20*time.Millisecond)
		assert.Empty(t, sqList("pending"))
		assert.Zero(t, sqList("done")[0].Failures)
	})
	t.Run("a model failure after it worked", func(t *testing.T) {
		b, _, _ := queueSigned(t)
		sqHeadlessNow(t)
		old := sqQuickFail
		sqQuickFail = 0 // every run here counts as having run a while
		t.Cleanup(func() { sqQuickFail = old })
		sqRunFails(b, "claude -p error: the model gave up")
		b.signedQueueStep()
		require.Eventually(t, func() bool { return len(sqList("done")) == 1 }, 5*time.Second, 20*time.Millisecond)
		assert.Contains(t, sqList("done")[0].Result, "failed: ")
		assert.Empty(t, sqList("pending"))
	})
}

// Three tries that never started move the prompt to failed, not done, and
// `captain queue` says so with the error.
func TestSignedQueueFailsAPromptAfterThreeTries(t *testing.T) {
	b, _, dir := queueSigned(t)
	sqHeadlessNow(t)
	runs := sqRunFails(b, sqDeadLogin)
	require.Eventually(t, func() bool {
		b.signedQueueStep()
		return len(sqList("failed")) == 1
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, int32(sqMaxAttempts), runs.Load())
	assert.Empty(t, sqList("pending"))
	assert.Empty(t, sqList("done"))
	f := sqList("failed")[0]
	assert.Equal(t, 3, f.Failures)
	assert.Equal(t, "failed", f.Done)
	assert.Contains(t, f.LastError, "Token refresh failed: 401")
	assert.Empty(t, b.inbox.take(dir, ""), "a failed prompt is not handed out")

	var out strings.Builder
	sqListing(&out)
	assert.Contains(t, out.String(), "1 failed")
	assert.Contains(t, out.String(), f.ID)
	assert.Contains(t, out.String(), "3 tries")
	assert.Contains(t, out.String(), "Token refresh failed: 401")
	out.Reset()
	require.True(t, sqShow(&out, f.ID))
	assert.Contains(t, out.String(), `"failures": 3`)
	assert.Contains(t, out.String(), `"last_error"`)
}

// A retry never extends the approval: once the grant has expired, the
// prompt fails with that reason instead of running - in a running brain
// and after a restart.
func TestSignedQueueFailsARetryWhoseApprovalExpired(t *testing.T) {
	t.Run("running brain", func(t *testing.T) {
		b, _, _ := queueSigned(t)
		sqHeadlessNow(t)
		runs := sqRunFails(b, sqDeadLogin)
		sqRetryAfter = time.Hour
		b.signedQueueStep()
		require.Eventually(t, sqOnePendingFailure, 5*time.Second, 20*time.Millisecond)
		sqExpireGrant(t, sqList("pending")[0].Grant)
		sqRetryAfter = 0
		e := sqList("pending")[0]
		e.RetryAt = time.Time{}
		require.NoError(t, sqWrite("pending", e))
		b.signedQueueStep()
		require.Eventually(t, func() bool { return len(sqList("failed")) == 1 }, 5*time.Second, 20*time.Millisecond)
		assert.Equal(t, int32(1), runs.Load(), "an expired approval is not run again")
		assert.Contains(t, sqList("failed")[0].LastError, "approval")
		assert.Empty(t, sqList("pending"))
	})
	t.Run("after a restart", func(t *testing.T) {
		b, _, _ := queueSigned(t)
		sqHeadlessNow(t)
		sqRunFails(b, sqDeadLogin)
		sqRetryAfter = time.Hour
		b.signedQueueStep()
		require.Eventually(t, sqOnePendingFailure, 5*time.Second, 20*time.Millisecond)
		sqExpireGrant(t, sqList("pending")[0].Grant)
		teamBrain().loadSignedQueue()
		require.Len(t, sqList("failed"), 1, "a prompt that already failed is failed, not expired into done")
		assert.Contains(t, sqList("failed")[0].LastError, "approval")
		assert.Empty(t, sqList("done"))
	})
}

func TestSqNoWork(t *testing.T) {
	assert.True(t, sqNoWork(sqDeadLogin, 20*time.Minute), "a dead login")
	assert.True(t, sqNoWork("grok-cli is not logged in on mac: run `grok login`", time.Minute))
	assert.True(t, sqNoWork("grok -p: provider temporarily unavailable (upstream outage)", time.Minute))
	assert.True(t, sqNoWork("some error", 2*time.Second), "a failure within seconds")
	assert.False(t, sqNoWork("some error", time.Minute), "a failure after working")
	assert.False(t, sqNoWork("claude -p did not finish within 2h0m0s: worker timed out", 2*time.Hour), "a timeout worked")
}
