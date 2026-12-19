package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// cutReplies are brains that answer 200 and close partway through the JSON
// report: once short of the length they declared, once with no length at all.
var cutReplies = map[string]string{
	"short of its length": "Content-Length: 200\r\n\r\n{\"report\":\"wrote MAP.md\"}",
	"inside the JSON":     "Connection: close\r\n\r\n{\"report\":\"wrote MA",
}

func cutBrain(t *testing.T, rest string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n" + rest)
		_ = buf.Flush()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A reply that stopped partway through left `captain euclid bootstrap --apply`
// silent with exit 0, though the brain had done the work and may have written
// the registers.
func TestABootstrapWithACutReplyIsNotASilentSuccess(t *testing.T) {
	if os.Getenv("CAPTAIN_EUCLID_REPLY_CHILD") == "1" {
		cmdEuclid(strings.Fields(os.Getenv("CAPTAIN_EUCLID_REPLY_ARGS")))
		return
	}
	run := func(url, args string) (int, string, string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestABootstrapWithACutReplyIsNotASilentSuccess$")
		cmd.Env = append(os.Environ(), "CAPTAIN_EUCLID_REPLY_CHILD=1", "CAPTAIN_EUCLID_REPLY_ARGS="+args, "CAPTAIN_BRAIN_URL="+url)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
	}
	for name, rest := range cutReplies {
		for _, args := range []string{"bootstrap --apply", "distill --apply"} {
			code, _, stderr := run(cutBrain(t, rest).URL, args)
			assert.NotEqual(t, 0, code, "%s, %s: a cut reply is a failure", name, args)
			assert.Contains(t, stderr, "reply was cut off", "%s, %s", name, args)
			assert.Contains(t, stderr, "before running it again", "%s, %s: look before retrying", name, args)
		}
	}

	whole := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"report":"wrote MAP.md\n"}`)
	}))
	defer whole.Close()
	code, stdout, _ := run(whole.URL, "bootstrap --apply")
	assert.Equal(t, 0, code)
	assert.True(t, strings.HasPrefix(stdout, "wrote MAP.md\n"), "a whole reply still prints its report: %q", stdout)
}

// init's own bootstrap said it had bootstrapped from the docs when the reply
// was cut, with nothing under it.
func TestInitDoesNotReportACutBootstrapAsDone(t *testing.T) {
	for name, rest := range cutReplies {
		t.Setenv("CAPTAIN_BRAIN_URL", cutBrain(t, rest).URL)
		out := captureStdout(t, func() { bootstrapNow("/repo") })
		assert.NotContains(t, out, "bootstrapped from the repo's docs", name)
		assert.NotContains(t, out, "bootstrap failed", "%s: the work may have finished, so it is not called a failure", name)
		assert.Contains(t, out, "  • bootstrap: the brain's reply was cut off", name)
		assert.Contains(t, out, "check `captain euclid status` and the registers before running it again", name)
	}
}
