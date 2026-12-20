package main

// Worker logs: every worker run streams what it says and does into a file
// under ~/.captaincode/runs as it happens - solo, team and workflow alike.
// Live 2026-09-10: a 45-minute frontier run was discarded by its runner and a
// 15-minute cursor run vanished behind a timeout; the only trace of either
// was the provider's own session store. The log is written line by line, so
// a killed brain, a dead TUI turn or a discarded result never loses the
// agent's narrative, and the history record points at it.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

type workerLog struct {
	path    string
	f       *os.File
	mu      sync.Mutex
	wrote   bool // any delta written (else res.Text is dumped at close)
	started time.Time
}

// promptFileMax bounds one saved run prompt at 256 KiB.
const promptFileMax = 256 << 10

// workerLogsDir is where worker logs live (next to workflow transcripts).
func workerLogsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".captaincode", "runs")
}

// writePromptFile keeps the exact prompt a worker received beside its log:
// masked with MaskSecrets, mode 0600, cut at 256 KiB with a "[cut N bytes]"
// marker. It reports whether the file was written. openWorkerLog gives each
// run a log name of its own, and so a prompt path of its own. The file is
// still created exclusively: os.WriteFile replaced a stale file left at that
// path and followed a symlink planted there.
func writePromptFile(path, task string) bool {
	if strings.TrimSpace(task) == "" {
		return false
	}
	text, _ := captaincode.MaskSecrets(task, "[secret]")
	if len(text) > promptFileMax {
		cut := len(captaincode.CutHead(text, promptFileMax))
		text = text[:cut] + fmt.Sprintf("\n[cut %d bytes]", len(text)-cut)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	_, writeErr := f.WriteString(text)
	if closeErr := f.Close(); writeErr != nil || closeErr != nil {
		_ = os.Remove(path)
		return false
	}
	return true
}

// openWorkerLog creates the log for one run; nil when logging is impossible
// (no home, unwritable dir) - never a reason to fail the run.
func openWorkerLog(ws captaincode.Workspace, leg captaincode.Leg, task string) *workerLog {
	dir := workerLogsDir()
	if dir == "" || os.Getenv("CAPTAIN_WORKER_LOGS") == "0" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	now := time.Now()
	// A run ID is the minute and two hex digits, so two runs of one leg in
	// the same minute can draw the same name. With append, the second run
	// wrote into the first one's log and replaced its prompt file (CI, 8 and
	// 10 December 2026). The log is created new, and a taken name draws again.
	var (
		path string
		f    *os.File
		err  error
	)
	for try := 0; try < 16; try++ {
		path = filepath.Join(dir, fmt.Sprintf("%s-%s.log", newRunID(now), strings.ReplaceAll(string(leg), "/", "_")))
		f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil
	}
	l := &workerLog{path: path, f: f, started: now}
	from := ""
	if ws.Origin != "" && filepath.Clean(ws.Origin) != filepath.Clean(ws.Dir) {
		from = "origin: " + ws.Origin + "\n" // the TUI that started it, when the task moved the run elsewhere
	}
	// The full prompt beside the log: a reroute, a gate repair and an
	// escalation each send a prompt the header's task line cannot hold.
	promptPath := strings.TrimSuffix(path, ".log") + ".prompt.md"
	promptLine := ""
	if writePromptFile(promptPath, task) {
		promptLine = "prompt: " + promptPath + "\n"
	}
	// The model the leg dispatches at this effort: "frontier" or "quality"
	// alone does not say which model ran.
	model := captaincode.ModelIDAt(leg, ws.Effort)
	requested := ""
	var target captaincode.ModelTarget
	if sel := ws.MaxTarget; sel != nil && sel.Leg == leg {
		target = sel.ModelTarget
	} else if sp, ok := captaincode.Spec(leg); ok && sp.Transport == captaincode.TransportCodexCLI {
		target = ws.CodexSettings(leg)
	}
	if target.Model != "" {
		model = target.Model
		if target.Effort != "" {
			requested = "requested_effort: " + headerLine(target.Effort) + "\n"
		}
	}
	// Mask before headerLine cuts at 600: a cut through a key leaves a prefix
	// the masker no longer recognizes.
	masked, _ := captaincode.MaskSecrets(lastUserTurn(task), "[secret]")
	taskLine := headerLine(masked)
	fmt.Fprintf(f, "# captain worker log\nleg: %s\nmodel: %s\n%sstarted: %s\ncwd: %s\n%stask: %s\n%s%s---\n",
		leg, model, requested, now.Format(time.RFC3339), ws.Dir, from, taskLine, typedLine(ws.Typed, taskLine), promptLine)
	return l
}

// headerLine is one header value: whitespace collapsed, cut at 600.
func headerLine(s string) string {
	return truncate(strings.Join(strings.Fields(s), " "), 600)
}

// typedLine is the header's "typed:" line: the prompt as the user typed it,
// commands included ("/repeat 5 /frontier /claude-cli ..."), when it differs
// from the task the worker got. The task line has the brain's commands
// stripped, so a client reusing a past prompt (Galaxy's Reuse, its Arrow-Up
// history) lost them (2026-12-05). Masked like the task line, before the cut
// and before the comparison, so a prompt with a key in it is not written twice.
func typedLine(typed, taskLine string) string {
	masked, _ := captaincode.MaskSecrets(typed, "[secret]")
	t := headerLine(masked)
	if t == "" || t == taskLine {
		return ""
	}
	return "typed: " + t + "\n"
}

// typedTurn is the user's last turn as typed, cut where lastUserTurn cuts a
// turn (a context block after a blank line), without the inbox's "- sent by"
// footer.
func typedTurn(raw string) string {
	return lastUserTurn("[user]\n" + withoutSentFooter(raw))
}

func (l *workerLog) delta(d string) {
	if l == nil || d == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.wrote = true
	_, _ = l.f.WriteString(d)
}

// status writes one status line. A status carrying a full tool input gets a
// second `input:` line under the short line, so the log keeps what the TUI's
// one-line view leaves out. The input is one line, its newlines written as
// `\n`: a multi-line command ran on into the lines below it, and a reader
// took them for the worker's reply.
func (l *workerLog) status(s string) {
	if l == nil || strings.TrimSpace(s) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	show, input := captaincode.StatusParts(s)
	_, _ = fmt.Fprintf(l.f, "\n[%s] %s\n", time.Since(l.started).Round(time.Second), strings.TrimSpace(show))
	if input != "" {
		_, _ = fmt.Fprintf(l.f, "input: %s\n", strings.ReplaceAll(strings.TrimRight(input, "\n"), "\n", `\n`))
	}
}

// close writes the outcome (and the full text when nothing streamed) and
// returns the path for the Result/history record.
func (l *workerLog) close(res captaincode.Result, err error) string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.wrote && strings.TrimSpace(res.Text) != "" {
		_, _ = l.f.WriteString(res.Text)
	}
	outcome := "done"
	if err != nil {
		outcome = "failed"
	}
	_, _ = fmt.Fprintf(l.f, "\n---\n%s in %s (%d chars)\n", outcome, time.Since(l.started).Round(time.Second), len(res.Text))
	if err != nil {
		_, _ = fmt.Fprintf(l.f, "error: %s\n", err.Error())
	}
	if res.Model != "" {
		fmt.Fprintf(l.f, "reported_model: %s\n", headerLine(res.Model))
	}
	if res.Partial {
		_, _ = l.f.WriteString("partial: true\n")
	}
	_ = l.f.Close()
	return l.path
}
