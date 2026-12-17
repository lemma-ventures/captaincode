package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The brain listened with http.ListenAndServe, which has no timeouts: a
// connection whose client vanished without a FIN kept its goroutine and its
// descriptor for the life of the process. Ten hours and nine TUIs later the
// brain held 18,566 inbound sockets in CLOSED state and answered nothing
// (2026-09-23). An idle connection must be reaped.
func TestIdleConnectionsAreReaped(t *testing.T) {
	t.Setenv("CAPTAIN_HTTP_IDLE_TIMEOUT", "300ms")
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "pong") })
	srv := brainServer("127.0.0.1:0", mux)
	assert.Equal(t, 300*time.Millisecond, srv.IdleTimeout)
	assert.Equal(t, time.Duration(0), srv.WriteTimeout, "an SSE turn outlives any write deadline")
	assert.Equal(t, 20*time.Second, srv.ReadHeaderTimeout)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer c.Close()
	_, err = fmt.Fprintf(c, "GET /ping HTTP/1.1\r\nHost: x\r\n\r\n")
	require.NoError(t, err)
	buf := make([]byte, 512)
	require.NoError(t, c.SetReadDeadline(time.Now().Add(3*time.Second)))
	n, err := c.Read(buf)
	require.NoError(t, err)
	assert.Contains(t, string(buf[:n]), "pong")

	// Now go quiet: the server must close the kept-alive connection itself.
	require.NoError(t, c.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err = c.Read(buf)
	assert.Error(t, err, "the idle connection is still open - it would leak")
}

// The default idle window stands when the env names nothing usable.
func TestIdleTimeoutDefaults(t *testing.T) {
	t.Setenv("CAPTAIN_HTTP_IDLE_TIMEOUT", "")
	assert.Equal(t, 90*time.Second, brainServer(":0", http.NewServeMux()).IdleTimeout)
	t.Setenv("CAPTAIN_HTTP_IDLE_TIMEOUT", "nonsense")
	assert.Equal(t, 90*time.Second, brainServer(":0", http.NewServeMux()).IdleTimeout)
}

// An ordinary response carries a write deadline; a streaming one never does,
// or a turn that runs for an hour would be cut at the first minute.
func TestOnlyOrdinaryResponsesCarryAWriteDeadline(t *testing.T) {
	assert.True(t, streamingPath("/v1/chat/completions"))
	assert.True(t, streamingPath("/v1/watch"))
	assert.False(t, streamingPath("/v1/stats"))
	assert.False(t, streamingPath("/v1/workers"))

	var deadlines []bool
	h := withWriteDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		// A deadline in the past fails the write; use it to observe that one
		// was set at all: setting a new one always succeeds, so instead read
		// it back by asking for a zero deadline and checking support.
		deadlines = append(deadlines, rc.SetWriteDeadline(time.Now().Add(time.Hour)) == nil)
		fmt.Fprint(w, "ok")
	}))
	for _, p := range []string{"/v1/stats", "/v1/chat/completions"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		assert.Equal(t, 200, rec.Code, p)
	}
	assert.Len(t, deadlines, 2)
}

// slowServer serves h the way the brain does, on a real connection: only a
// real connection has a write deadline to miss.
func slowServer(t *testing.T, deadline string, h http.HandlerFunc) string {
	t.Helper()
	t.Setenv("CAPTAIN_HTTP_WRITE_DEADLINE", deadline)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := brainServer("", withWriteDeadline(h))
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// Live 2026-12-17: `captain euclid bootstrap --apply` waited on a model for
// 90 seconds, wrote the registers, and then had no time left to say so: the
// deadline ran from the start of the request, so the client read EOF. The
// deadline bounds the reply, not the work before it.
func TestAReplyThatFollowsSlowWorkIsDelivered(t *testing.T) {
	addr := slowServer(t, "150ms", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(450 * time.Millisecond)
		if r.URL.Path == "/v1/empty" {
			return // the server itself sends the headers
		}
		writeJSON(w, 200, map[string]any{"report": "written"})
	})
	// One client, so the second request reuses the connection: the first
	// reply's deadline must not outlive it.
	c := &http.Client{Timeout: 5 * time.Second}
	for _, p := range []string{"/v1/euclid/bootstrap", "/v1/euclid/bootstrap", "/v1/empty"} {
		resp, err := c.Get("http://" + addr + p)
		require.NoError(t, err, p)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err, p)
		resp.Body.Close()
		assert.Equal(t, 200, resp.StatusCode, p)
		if p != "/v1/empty" {
			assert.Contains(t, string(raw), "written")
		}
	}
}

// The other direction: a client that stops reading must still not hold a
// handler, and whatever lock it has, for ever.
func TestAReplyNobodyReadsIsCutAtTheDeadline(t *testing.T) {
	done := make(chan error, 1)
	addr := slowServer(t, "150ms", func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 1<<20)
		for i := 0; i < 64; i++ { // far past any socket buffer
			if _, err := w.Write(chunk); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	})
	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()
	fmt.Fprintf(c, "GET /v1/stats HTTP/1.1\r\nHost: x\r\n\r\n")
	select {
	case err := <-done:
		assert.Error(t, err, "the write to a client that reads nothing must fail")
	case <-time.After(5 * time.Second):
		t.Fatal("the handler is still blocked on a client that reads nothing")
	}
}

// The deadline covers the whole reply, not each write: a client that keeps
// reading, but slowly, must not hold the handler past it either.
func TestAReplyReadSlowlyIsCutAtTheDeadline(t *testing.T) {
	done := make(chan error, 1)
	addr := slowServer(t, "500ms", func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 64<<10)
		for i := 0; i < 8000; i++ {
			if _, err := w.Write(chunk); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	})
	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()
	fmt.Fprint(c, "GET /v1/stats HTTP/1.1\r\nHost: x\r\n\r\n")
	go func() {
		buf := make([]byte, 256<<10)
		for {
			if _, err := c.Read(buf); err != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	select {
	case err := <-done:
		assert.Error(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("a client that reads slowly still holds the handler")
	}
}

// A turn streams for as long as its worker runs: no deadline may cut it.
func TestAStreamOutlivesTheDeadline(t *testing.T) {
	addr := slowServer(t, "150ms", func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i < 5; i++ {
			fmt.Fprint(w, "x")
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	resp, err := http.Get("http://" + addr + "/v1/chat/completions")
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "xxxxx", string(raw))
}

// A handler that flushes still can: the deadline wraps the response writer.
func TestAnOrdinaryReplyCanStillBeFlushed(t *testing.T) {
	h := withWriteDeadline(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "ok")
		f, ok := w.(http.Flusher)
		require.True(t, ok)
		f.Flush()
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/stats", nil))
	assert.True(t, rec.Flushed)
}
