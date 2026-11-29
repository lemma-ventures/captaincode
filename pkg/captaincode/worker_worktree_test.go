package captaincode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func wtGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func wtWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wtRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// wtRepo is a repository with one commit, an ignored .env and node_modules,
// an uncommitted edit and an untracked file.
func wtRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("CAPTAIN_WORKER_WORKTREE", "")
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	wtGit(t, repo, "init", "-q", "-b", "main")
	wtWrite(t, filepath.Join(repo, ".gitignore"), ".env\nnode_modules/\n")
	wtWrite(t, filepath.Join(repo, "a.txt"), "one\n")
	wtWrite(t, filepath.Join(repo, "b.txt"), "bee\n")
	wtGit(t, repo, "add", "-A")
	wtGit(t, repo, "commit", "-q", "-m", "init")
	wtWrite(t, filepath.Join(repo, ".env"), "KEY=x\n")
	wtWrite(t, filepath.Join(repo, "node_modules", "dep", "index.js"), "x\n")
	wtWrite(t, filepath.Join(repo, "a.txt"), "one\nuser edit\n") // the user's work in progress
	wtWrite(t, filepath.Join(repo, "notes.md"), "draft\n")       // untracked
	return repo
}

func TestIsolateRunCopiesTheFolderAndLandsUncommittedWork(t *testing.T) {
	repo := wtRepo(t)
	iso := Workspace{Dir: repo}.IsolateRun(LegClaude, "fix it")
	if iso == nil {
		t.Fatal("no isolation for a git folder")
	}
	if iso.Dir == repo || !isBrainWorktree(iso.Dir) {
		t.Fatalf("worker dir %s is not its own worktree", iso.Dir)
	}
	// The worker sees the folder as it is: the edit, the untracked file, the
	// ignored secrets and dependencies.
	if got := wtRead(t, filepath.Join(iso.Dir, "a.txt")); got != "one\nuser edit\n" {
		t.Fatalf("uncommitted edit not copied: %q", got)
	}
	if got := wtRead(t, filepath.Join(iso.Dir, "notes.md")); got != "draft\n" {
		t.Fatalf("untracked file not copied: %q", got)
	}
	if got := wtRead(t, filepath.Join(iso.Dir, ".env")); got != "KEY=x\n" {
		t.Fatalf(".env not linked: %q", got)
	}
	if _, err := os.Stat(filepath.Join(iso.Dir, "node_modules", "dep", "index.js")); err != nil {
		t.Fatalf("node_modules not linked: %v", err)
	}
	// A worker's `git add -A` must not pick up the links.
	if st := wtGit(t, iso.Dir, "status", "--porcelain"); strings.Contains(st, "node_modules") || strings.Contains(st, ".env") {
		t.Fatalf("links show in the worktree's status:\n%s", st)
	}
	if !strings.Contains(iso.Contract(), iso.Dir) {
		t.Fatalf("contract does not name the worktree: %s", iso.Contract())
	}

	// The worker edits, adds and deletes.
	wtWrite(t, filepath.Join(iso.Dir, "b.txt"), "bee\nworker\n")
	wtWrite(t, filepath.Join(iso.Dir, "new.go"), "package x\n")
	wtt := iso.Dir // the worktree root (the workspace is its top)
	if note := iso.Land(t.TempDir()); note != "" {
		t.Fatalf("a clean landing says nothing, got %q", note)
	}
	if got := wtRead(t, filepath.Join(repo, "b.txt")); got != "bee\nworker\n" {
		t.Fatalf("worker edit not landed: %q", got)
	}
	if got := wtRead(t, filepath.Join(repo, "new.go")); got != "package x\n" {
		t.Fatalf("worker file not landed: %q", got)
	}
	if got := wtRead(t, filepath.Join(repo, "a.txt")); got != "one\nuser edit\n" {
		t.Fatalf("the user's edit changed: %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(repo, "node_modules")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("node_modules in the folder was replaced: %v", err)
	}
	if _, err := os.Stat(wtt); !os.IsNotExist(err) {
		t.Fatalf("worktree %s not removed: %v", wtt, err)
	}
}

func TestIsolateRunTwoWorkersDoNotShareATree(t *testing.T) {
	repo := wtRepo(t)
	a := Workspace{Dir: repo}.IsolateRun(LegClaude, "task a")
	b := Workspace{Dir: repo}.IsolateRun(LegCodex, "task b")
	if a == nil || b == nil || a.Dir == b.Dir {
		t.Fatalf("two runs, one tree: %v %v", a, b)
	}
	wtWrite(t, filepath.Join(a.Dir, "b.txt"), "bee\nfrom a\n")
	wtWrite(t, filepath.Join(b.Dir, "c.txt"), "from b\n")
	if got := wtRead(t, filepath.Join(b.Dir, "b.txt")); got != "bee\n" {
		t.Fatalf("b sees a's edit: %q", got)
	}
	a.Land(t.TempDir())
	b.Land(t.TempDir())
	if wtRead(t, filepath.Join(repo, "b.txt")) != "bee\nfrom a\n" || wtRead(t, filepath.Join(repo, "c.txt")) != "from b\n" {
		t.Fatal("both workers' changes should land")
	}
}

func TestIsolateRunConflictSavesThePatch(t *testing.T) {
	repo := wtRepo(t)
	iso := Workspace{Dir: repo}.IsolateRun(LegClaude, "edit b")
	wtWrite(t, filepath.Join(iso.Dir, "b.txt"), "bee\nworker\n")
	wtWrite(t, filepath.Join(repo, "b.txt"), "bee\nuser meanwhile\n")
	dir := t.TempDir()
	note := iso.Land(dir)
	if !strings.Contains(note, "not applied") || !strings.Contains(note, "b.txt") || !strings.Contains(note, dir) {
		t.Fatalf("conflict note: %q", note)
	}
	if got := wtRead(t, filepath.Join(repo, "b.txt")); got != "bee\nuser meanwhile\n" {
		t.Fatalf("the folder's file was overwritten: %q", got)
	}
}

func TestIsolateRunCommitsMoveTheBranch(t *testing.T) {
	repo := wtRepo(t)
	iso := Workspace{Dir: repo}.IsolateRun(LegClaude, "commit something")
	wtWrite(t, filepath.Join(iso.Dir, "b.txt"), "bee\ncommitted\n")
	wtGit(t, iso.Dir, "add", "b.txt")
	wtGit(t, iso.Dir, "commit", "-q", "-m", "worker commit")
	want := wtGit(t, iso.Dir, "rev-parse", "HEAD")
	note := iso.Land(t.TempDir())
	if !strings.Contains(note, "1 commit") || !strings.Contains(note, "main") {
		t.Fatalf("landing note: %q", note)
	}
	if got := wtGit(t, repo, "rev-parse", "main"); got != want {
		t.Fatalf("main = %s, want the worker's commit %s", got, want)
	}
	// Only the user's own work in progress is left uncommitted.
	st := wtGit(t, repo, "status", "--porcelain")
	if strings.Contains(st, "b.txt") || !strings.Contains(st, "a.txt") || !strings.Contains(st, "notes.md") {
		t.Fatalf("status after landing commits:\n%s", st)
	}
}

func TestIsolateRunCommitsKeptWhenTheBranchMoved(t *testing.T) {
	repo := wtRepo(t)
	iso := Workspace{Dir: repo}.IsolateRun(LegClaude, "commit something")
	wtWrite(t, filepath.Join(iso.Dir, "b.txt"), "bee\ncommitted\n")
	wtGit(t, iso.Dir, "commit", "-q", "-am", "worker commit")
	wtGit(t, repo, "commit", "-q", "--allow-empty", "-m", "user moved on")
	moved := wtGit(t, repo, "rev-parse", "main")
	note := iso.Land(t.TempDir())
	if !strings.Contains(note, "captain/run-") {
		t.Fatalf("note should name the kept branch: %q", note)
	}
	if wtGit(t, repo, "rev-parse", "main") != moved || wtRead(t, filepath.Join(repo, "b.txt")) != "bee\n" {
		t.Fatal("nothing should be applied when the branch moved")
	}
	if br := wtGit(t, repo, "branch", "--list", "captain/run-*"); br == "" {
		t.Fatal("the worker's commits were not kept on a branch")
	}
}

func TestIsolateRunSkips(t *testing.T) {
	repo := wtRepo(t)
	if (Workspace{Dir: repo}).IsolateRun(LegClaude, "Generate a title for this conversation:\nhello") != nil && IsTitlePrompt("Generate a title for this conversation:\nhello") {
		t.Fatal("a title request needs no worktree")
	}
	plain, _ := filepath.EvalSymlinks(t.TempDir())
	if (Workspace{Dir: plain}).IsolateRun(LegClaude, "x") != nil {
		t.Fatal("a folder outside git runs in place")
	}
	if (Workspace{Dir: repo, ReadOnly: true}).IsolateRun(LegClaude, "x") != nil {
		t.Fatal("a read-only run has nothing to land and runs in place")
	}
	t.Setenv("CAPTAIN_WORKER_WORKTREE", "0")
	if (Workspace{Dir: repo}).IsolateRun(LegClaude, "x") != nil {
		t.Fatal("CAPTAIN_WORKER_WORKTREE=0 turns it off")
	}
	t.Setenv("CAPTAIN_WORKER_WORKTREE", "")
	iso := Workspace{Dir: repo}.IsolateRun(LegClaude, "x")
	defer iso.Land("")
	if (Workspace{Dir: iso.Dir}).IsolateRun(LegClaude, "x") != nil {
		t.Fatal("a run already in a captain worktree is not isolated twice")
	}
}

func TestIsolateRunSubdirectory(t *testing.T) {
	repo := wtRepo(t)
	wtWrite(t, filepath.Join(repo, "pkg", "x.go"), "package pkg\n")
	iso := Workspace{Dir: filepath.Join(repo, "pkg")}.IsolateRun(LegClaude, "x")
	if iso == nil || filepath.Base(iso.Dir) != "pkg" || iso.Repo != repo {
		t.Fatalf("subdirectory workspace: %+v", iso)
	}
	wtWrite(t, filepath.Join(iso.Dir, "y.go"), "package pkg\n")
	iso.Land(t.TempDir())
	if wtRead(t, filepath.Join(repo, "pkg", "y.go")) != "package pkg\n" {
		t.Fatal("subdirectory change not landed")
	}
}
