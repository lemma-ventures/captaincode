package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type repeatStatusBody struct {
	Threads []struct {
		ID       string    `json:"id"`
		Dir      string    `json:"dir"`
		Origin   string    `json:"origin"`
		Task     string    `json:"task"`
		Target   int       `json:"target"`
		Done     int       `json:"done"`
		Failed   int       `json:"failed"`
		InFlight bool      `json:"in_flight"`
		Stopped  bool      `json:"stopped"`
		Finished bool      `json:"finished"`
		Started  time.Time `json:"started"`
	} `json:"threads"`
}

func getRepeatStatus(t *testing.T, b *brain, method, q string) (int, repeatStatusBody) {
	t.Helper()
	rec := httptest.NewRecorder()
	b.repeatStatusHTTP(rec, httptest.NewRequest(method, "/v1/repeat/status"+q, nil))
	var body repeatStatusBody
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	}
	return rec.Code, body
}

func ids(body repeatStatusBody) []string {
	out := []string{}
	for _, th := range body.Threads {
		out = append(out, th.ID)
	}
	return out
}

// A script or a status bar reads the repeat loops without driving one: a
// GET that changes nothing.
func TestRepeatStatusListsTheLoops(t *testing.T) {
	qmx, ash := t.TempDir(), t.TempDir()
	b := teamBrain()
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	b.rmu.Lock()
	b.repeatState()["rp_ash"] = &repeatThread{id: "rp_ash", dir: ash, origin: ash, task: "tidy", target: 5, done: 2, failed: 1, inFlight: true, started: t0, cancel: func() {}}
	b.repeatState()["rp_qmx"] = &repeatThread{id: "rp_qmx", dir: qmx, origin: ash, task: "port", started: t0.Add(time.Minute), stopped: true, cancel: func() {}}
	b.repeatState()["rp_old"] = &repeatThread{id: "rp_old", dir: ash, task: "old", target: 1, done: 1, finished: true, started: t0.Add(-time.Hour), cancel: func() {}}
	b.rmu.Unlock()

	code, body := getRepeatStatus(t, b, http.MethodGet, "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{"rp_ash", "rp_qmx"}, ids(body), "running threads, oldest first; finished ones left out")
	ashTh := body.Threads[0]
	assert.Equal(t, ash, ashTh.Dir)
	assert.Equal(t, ash, ashTh.Origin)
	assert.Equal(t, "tidy", ashTh.Task)
	assert.Equal(t, 5, ashTh.Target)
	assert.Equal(t, 2, ashTh.Done)
	assert.Equal(t, 1, ashTh.Failed)
	assert.True(t, ashTh.InFlight)
	assert.False(t, ashTh.Stopped)
	assert.True(t, ashTh.Started.Equal(t0))
	assert.Equal(t, 0, body.Threads[1].Target, "0 = until stopped")
	assert.True(t, body.Threads[1].Stopped)

	_, body = getRepeatStatus(t, b, http.MethodGet, "?all=1")
	assert.Equal(t, []string{"rp_old", "rp_ash", "rp_qmx"}, ids(body), "?all=1 adds the finished ones")
	assert.True(t, body.Threads[0].Finished)

	_, body = getRepeatStatus(t, b, http.MethodGet, "?cwd="+qmx)
	assert.Equal(t, []string{"rp_qmx"}, ids(body), "a folder sees its own threads")
	_, body = getRepeatStatus(t, b, http.MethodGet, "?cwd="+ash)
	assert.Equal(t, []string{"rp_ash", "rp_qmx"}, ids(body), "and the ones started from it that moved elsewhere")

	b.rmu.Lock()
	th := b.repeats["rp_ash"]
	assert.Len(t, b.repeats, 3, "reading changes nothing")
	assert.False(t, th.stopped || th.finished)
	b.rmu.Unlock()
}

func TestRepeatStatusIsGetOnly(t *testing.T) {
	b := teamBrain()
	b.rmu.Lock()
	b.repeatState()["rp_a"] = &repeatThread{id: "rp_a", dir: t.TempDir(), task: "t", started: time.Now(), cancel: func() {}}
	b.rmu.Unlock()
	code, _ := getRepeatStatus(t, b, http.MethodPost, "")
	assert.Equal(t, http.StatusMethodNotAllowed, code)
	b.rmu.Lock()
	assert.False(t, b.repeats["rp_a"].stopped, "a POST does not stop anything")
	b.rmu.Unlock()
}

func TestRepeatStatusHTTPWithNoThreads(t *testing.T) {
	b := teamBrain()
	code, body := getRepeatStatus(t, b, http.MethodGet, "")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, body.Threads)
	assert.Nil(t, b.repeats, "a read does not create the thread table")

	rec := httptest.NewRecorder()
	b.repeatStatusHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/repeat/status", nil))
	assert.JSONEq(t, `{"threads":[]}`, rec.Body.String())
}
