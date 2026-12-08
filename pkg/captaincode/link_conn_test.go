package captaincode

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A link client must not hold connections forever: on 8 Dec 2026 a brain
// whose sessions each left one behind ran its Mac out of ports.
func TestLinkHTTPClientBoundsIdleConnections(t *testing.T) {
	client, err := linkHTTPClient("")
	require.NoError(t, err)
	tr, ok := client.Transport.(*http.Transport)
	require.True(t, ok)
	require.Equal(t, linkIdleConnTimeout, tr.IdleConnTimeout)
	require.NotZero(t, tr.IdleConnTimeout)
}

// CloseIdleConnections, which a session defers on the client it built,
// closes the kept-alive connection on the server side too.
func TestLinkClientCloseIdleConnectionsClosesThem(t *testing.T) {
	var open atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed, http.StateHijacked:
			open.Add(-1)
		}
	}
	srv.Start()
	defer srv.Close()
	client, err := linkStreamClient("")
	require.NoError(t, err)
	resp, err := client.Get(srv.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, int32(1), open.Load(), "the connection is kept alive")
	client.CloseIdleConnections()
	require.Eventually(t, func() bool { return open.Load() == 0 }, 2*time.Second, 10*time.Millisecond)
}
