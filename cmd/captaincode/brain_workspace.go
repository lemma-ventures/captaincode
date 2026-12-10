package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// One brain serves every captain-code TUI on the machine, each opened in its
// own folder. The folder is the WORKSPACE: where workers run, which local
// Euclid brain is read and journaled, which project's shared context and
// worker list a request is about. It used to be the brain's CAPTAIN_CWD - one
// value per process - so with two TUIs open, the second launcher restarted the
// brain (killing the first one's workers) and every worker of the first TUI
// then ran in the second one's repo (live 2026-07-19, 2026-09-12). Now the
// TUI says which folder it is in on every request and the brain never moves.

// workspaceHeader is set by the TUI's captain provider on every chat call
// (`captain init` writes it into opencode.jsonc, from the launcher's
// CAPTAIN_CWD); the sidebar plugin passes the same folder as ?cwd=.
const workspaceHeader = "X-Captain-Cwd"

var (
	tuiActivityMu       sync.Mutex
	tuiActivityLastSeen time.Time
	tuiWorkspaces       = map[string]time.Time{}
)

func noteTUIActivity(dir string) {
	tuiActivityMu.Lock()
	defer tuiActivityMu.Unlock()
	tuiActivityLastSeen = time.Now()
	if dir != "" {
		tuiWorkspaces[dir] = time.Now()
	}
}

func anyTUIConnected() bool {
	if httpConns.Load() > 0 {
		return true
	}
	tuiActivityMu.Lock()
	defer tuiActivityMu.Unlock()
	return time.Since(tuiActivityLastSeen) < 30*time.Minute
}

func activeBrainRoots() []string {
	tuiActivityMu.Lock()
	defer tuiActivityMu.Unlock()
	seen := map[string]bool{}
	var roots []string
	if mb := captaincode.MainBrainPath(); mb != "" && captaincode.IsBrainRoot(mb) {
		roots = append(roots, mb)
		seen[mb] = true
	}
	for dir, at := range tuiWorkspaces {
		if time.Since(at) < 2*time.Hour {
			if repo := captaincode.RepoRoot(dir); repo != "" {
				shared := filepath.Join(repo, ".euclid")
				if captaincode.IsBrainRoot(shared) && !seen[shared] {
					roots = append(roots, shared)
					seen[shared] = true
				}
			}
		}
	}
	return roots
}

// workspaceOf resolves the workspace a request is for: the header, else the
// query, else the brain's own default. Only an existing absolute directory
// is accepted - the brain listens on localhost, but a bad path must not make
// a worker run somewhere surprising.
func workspaceOf(r *http.Request) captaincode.Workspace {
	dir := strings.TrimSpace(r.Header.Get(workspaceHeader))
	if dir == "" {
		dir = strings.TrimSpace(r.URL.Query().Get("cwd"))
	}
	if dir != "" && filepath.IsAbs(dir) {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			clean := filepath.Clean(dir)
			noteTUIActivity(clean)
			return captaincode.Workspace{Dir: clean, Origin: clean}
		}
	}
	ws := defaultWorkspace()
	noteTUIActivity(ws.Dir)
	return ws
}

// workspaceFilter is the read side: a sidebar asking for ITS project's
// workers, activity and last route passes ?cwd=; with no folder named (the
// dashboard aggregator, curl) the answer is machine-wide.
func workspaceFilter(r *http.Request) (string, bool) {
	dir := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if dir == "" {
		dir = strings.TrimSpace(r.Header.Get(workspaceHeader))
	}
	if dir == "" {
		return "", false
	}
	return filepath.Clean(dir), true
}

// defaultWorkspace is the brain's own folder (CAPTAIN_CWD, else its cwd): the
// CLI commands, and any caller that sent no workspace.
func defaultWorkspace() captaincode.Workspace {
	ws := captaincode.DefaultWorkspace()
	if ws.Dir == "" {
		ws.Dir, _ = os.Getwd()
	}
	ws.Origin = ws.Dir
	return ws
}

// routedWorkspace is the workspace one task runs in, without the
// origin-folder announcement. kind is "move" when the worker changes
// folder, "alongside" when other brains are read beside the start
// folder, or "" when nothing moves. followTask and the /repeat brief
// both use this, so the brief is the roadmap of the folder the round
// runs in.
func routedWorkspace(ws captaincode.Workspace, task string) (captaincode.Workspace, string) {
	// A decision record runs where it was signed for: the signature binds
	// that folder, and the record prompt names the worktree and branch
	// itself. A question that mentions another project by name ("profile 8
	// of <other repo>") moved an answer's record into that project (9 Nov).
	if isRecordTask(task) {
		return ws, ""
	}
	refs := captaincode.RepoRefs(task, ws.Dir)
	switch len(refs) {
	case 0:
		return ws, ""
	case 1:
		if captaincode.RepoNamedFirmly(task, refs[0]) {
			ws.Dir = refs[0]
			return ws, "move"
		}
	}
	ws.Brains = refs
	return ws, "alongside"
}

// followTask moves the workspace to the repository the task names, when it
// names exactly one other than the TUI's own: the worker runs there and
// that repository's brain is the one read and written. Several named: the
// workspace stays and their brains are read alongside (reporefs.go). The
// move is announced in the origin folder's feed - a worker running
// elsewhere must never be a surprise. A name spelt only as prose ("Buzz
// Finance" for acme-ledger) does not move the worker (RepoNamedFirmly).
func (b *brain) followTask(ws captaincode.Workspace, task string) captaincode.Workspace {
	// Drop the round contract and every block after it before choosing a
	// folder. A name in the decision list, an earlier round, or the
	// roadmap brief must not move the worker, and must not cancel a move
	// the task itself asked for.
	next, kind := routedWorkspace(ws, taskBeforeRepeatBrief(task))
	switch kind {
	case "move":
		fmt.Printf("captain brain: task names %s - the worker runs there, its brain reads and writes\n", next.Dir)
		b.pushActivity(activity{Dir: ws.Dir, Kind: "route", Leg: "workspace", Model: filepath.Base(next.Dir),
			Text: "task names " + filepath.Base(next.Dir) + " - worker and memory move there"})
	case "alongside":
		names := make([]string, 0, len(next.Brains))
		for _, r := range next.Brains {
			names = append(names, filepath.Base(r))
		}
		fmt.Printf("captain brain: task names %s - their brains are read alongside %s\n", strings.Join(names, ", "), ws.Dir)
		b.pushActivity(activity{Dir: ws.Dir, Kind: "route", Leg: "workspace", Model: "brains",
			Text: "task names " + strings.Join(names, ", ") + " - their memory is read here"})
	}
	return next
}
