package captaincode

// One worktree per worker (2026-11-10). Workers used to run in the folder
// their turn came from, so two workers in one repository - a loop and a
// typed task, two queued turns, a sent prompt next to a TUI's own - edited
// one tree at once and committed into one index. Every worker run now gets
// its own git worktree:
//
//   - at the checkout's HEAD, with the checkout's uncommitted and untracked
//     files copied in as uncommitted changes (the worker sees exactly what
//     the folder holds, and never commits the user's work in progress by
//     accident of a base snapshot);
//   - the checkout's top-level ignored entries (.env, node_modules, .venv,
//     .euclid …) linked in, so the worker has the secrets and dependencies
//     the folder has;
//   - when the run ends, its changes - committed or not - are applied back to
//     the checkout as one patch (ApplyWorkflowCumulativeDiff). Commits it made
//     move the checkout's branch forward when that branch has not moved in
//     the meantime, the same as a pull; otherwise they stay on a
//     captain/run-… branch and nothing is applied.
//   - when the checkout changed a file the worker also changed, nothing is
//     applied: the patch is saved and the answer says where.
//
// Folders that are not git repositories, title requests and the OpenShell
// sandbox (isolated already) run in place. CAPTAIN_WORKER_WORKTREE=0 turns
// it off.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RunIsolation is one worker run's worktree and what landing it needs.
type RunIsolation struct {
	Repo    string // the checkout's top level
	Sub     string // the workspace relative to Repo ("" = the top)
	Dir     string // the workspace inside the worktree
	head    string // the checkout's HEAD when the run started
	start   string // snapshot commit of the worktree when the run started
	leg     Leg
	wt      *Worktree
	started time.Time
}

// landLocks serialises landings per repository: two workers finishing at
// once must not interleave their apply checks.
var landLocks sync.Map // repo -> *sync.Mutex

func workerWorktreeOff() bool { return os.Getenv("CAPTAIN_WORKER_WORKTREE") == "0" }

// isBrainWorktree: a worktree captain made for a run, a team worker or a
// workflow stage (NewWorktree puts them under the temp dir as captain-wt-*).
// Those are isolated already; a user's own linked worktree is not.
func isBrainWorktree(dir string) bool {
	for d := filepath.Clean(dir); d != "/" && d != "."; d = filepath.Dir(d) {
		if strings.HasPrefix(filepath.Base(d), "captain-wt-") {
			return true
		}
	}
	return false
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// IsolateRun gives a worker run in ws its own worktree. It returns nil (run
// in place) when isolation is off, does not apply, or fails - a failure is
// logged and the run goes on in the folder rather than not at all.
func (ws Workspace) IsolateRun(leg Leg, task string) *RunIsolation {
	// A read-only run (a hub prompt) runs in place: it may not change the
	// repository, so there is nothing to land, and landing must not become
	// the way its writes reach the folder.
	if workerWorktreeOff() || ws.Dir == "" || ws.ReadOnly || IsTitlePrompt(task) || specs[leg].Transport == TransportOpencodeShell || isBrainWorktree(ws.Dir) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	repo := GitRoot(ws.Dir)
	if repo == "" {
		return nil
	}
	if r, err := filepath.EvalSymlinks(repo); err == nil {
		repo = r
	}
	head, err := gitOut(ctx, repo, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil || head == "" {
		return nil // no commit yet: nothing to check out
	}
	fail := func(what string, err error) *RunIsolation {
		fmt.Fprintf(os.Stderr, "captain: no worktree for the %s worker in %s (%s: %v) - it runs in the folder\n", leg, repo, what, err)
		return nil
	}
	snap, err := SnapshotCheckoutBase(ctx, repo)
	if err != nil {
		return fail("snapshot", err)
	}
	wt, err := NewWorktree(ctx, repo, head)
	if err != nil {
		return fail("worktree", err)
	}
	if real, err := filepath.EvalSymlinks(wt.Dir); err == nil {
		wt.Dir = real
	}
	// The folder's uncommitted and untracked files, as uncommitted changes.
	if snap != head {
		patch, err := exec.CommandContext(ctx, "git", "-C", repo, "diff", "--binary", "--no-renames", head, snap, "--").Output()
		if err != nil {
			wt.Close()
			return fail("diff", err)
		}
		if len(bytes.TrimSpace(patch)) > 0 {
			apply := exec.CommandContext(ctx, "git", "-C", wt.Dir, "apply", "--binary", "--whitespace=nowarn", "-")
			apply.Stdin = bytes.NewReader(patch)
			if out, err := apply.CombinedOutput(); err != nil {
				wt.Close()
				return fail("copy uncommitted files", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out))))
			}
		}
	}
	linkIgnored(ctx, repo, wt.Dir)
	start, err := SnapshotCheckoutBase(ctx, wt.Dir)
	if err != nil {
		wt.Close()
		return fail("worktree snapshot", err)
	}
	sub := ""
	if rel, err := filepath.Rel(repo, realOr(ws.Dir)); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		sub = rel
	}
	return &RunIsolation{Repo: repo, Sub: sub, Dir: filepath.Join(wt.Dir, sub), head: head, start: start, leg: leg, wt: wt, started: time.Now()}
}

func realOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// linkIgnored links the checkout's top-level ignored entries into the
// worktree: secrets (.env), memory (.euclid) and dependencies (node_modules,
// .venv) a fresh checkout lacks. Each link is listed in the repository's
// info/exclude as /<name> - harmless for the checkout, where the entry is
// ignored already - so a worker's `git add -A` cannot commit a link.
func linkIgnored(ctx context.Context, repo, wt string) {
	out, err := gitOut(ctx, repo, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory")
	if err != nil || out == "" {
		return
	}
	var names []string
	for _, p := range strings.Split(out, "\n") {
		name := strings.TrimSuffix(strings.TrimSpace(p), "/")
		if name == "" || strings.Contains(name, "/") || name == ".git" || name == ".worktrees" || strings.HasPrefix(name, "captain-wt-") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(wt, name)); err == nil {
			continue
		}
		if err := os.Symlink(filepath.Join(repo, name), filepath.Join(wt, name)); err == nil {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return
	}
	common, err := gitOut(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || common == "" {
		return
	}
	excl := filepath.Join(common, "info", "exclude")
	have, _ := os.ReadFile(excl)
	lines := map[string]bool{}
	for _, l := range strings.Split(string(have), "\n") {
		lines[strings.TrimSpace(l)] = true
	}
	var add []string
	for _, n := range names {
		if !lines["/"+n] {
			add = append(add, "/"+n)
		}
	}
	if len(add) == 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(excl), 0o755)
	f, err := os.OpenFile(excl, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if len(have) > 0 && !bytes.HasSuffix(have, []byte("\n")) {
		f.WriteString("\n")
	}
	if !lines["# captain: links in worker worktrees"] {
		f.WriteString("# captain: links in worker worktrees\n")
	}
	f.WriteString(strings.Join(add, "\n") + "\n")
}

// Contract is what the worker is told about where it runs.
func (iso *RunIsolation) Contract() string {
	if iso == nil {
		return ""
	}
	return fmt.Sprintf("\n\n[captain] You run in your own git worktree, %s: a private checkout of %s at the same commit, with the same uncommitted files. "+
		"Edit, build and commit only here - never under %s itself, where other workers may be running. "+
		"When you finish, captain applies your changes to %s (and your commits, when its branch has not moved).", iso.wt.Dir, iso.Repo, iso.Repo, iso.Repo)
}

// Land applies the run's changes to the checkout and removes the worktree.
// It returns a line for the answer when there is something to say.
func (iso *RunIsolation) Land(patchDir string) string {
	if iso == nil {
		return ""
	}
	keep := false // a worktree whose changes could not be read stays on disk
	defer func() {
		if !keep {
			iso.wt.Close()
		}
	}()
	mu, _ := landLocks.LoadOrStore(iso.Repo, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	end, err := SnapshotCheckoutBase(ctx, iso.wt.Dir)
	if err != nil {
		keep = true
		return fmt.Sprintf("[captain] The worker's changes could not be read from its worktree (%v); nothing was applied to %s and the worktree stays at %s.", err, iso.Repo, iso.wt.Dir)
	}
	wtHead, _ := gitOut(ctx, iso.wt.Dir, "rev-parse", "HEAD")
	committed := wtHead != "" && wtHead != iso.head
	if end == iso.start && !committed {
		return ""
	}
	stamp := time.Now().Format("20060102-150405")
	id := fmt.Sprintf("run-%s-%s", stamp, iso.leg)

	branch, _ := gitOut(ctx, iso.Repo, "symbolic-ref", "-q", "--short", "HEAD")
	nowHead, _ := gitOut(ctx, iso.Repo, "rev-parse", "HEAD")
	canFF := committed && branch != "" && nowHead == iso.head
	if committed {
		if exec.CommandContext(ctx, "git", "-C", iso.Repo, "merge-base", "--is-ancestor", iso.head, wtHead).Run() != nil {
			canFF = false // the worker reset or rebased below where it started
		}
	}
	keepBranch := func() string {
		name := "captain/" + id
		if exec.CommandContext(ctx, "git", "-C", iso.Repo, "branch", name, wtHead).Run() != nil {
			return ""
		}
		return name
	}
	if committed && !canFF {
		name := keepBranch()
		patch := iso.savePatch(ctx, patchDir, id, end)
		if name == "" {
			keep = true
			return fmt.Sprintf("[captain] The worker committed in its worktree, but %s moved on meanwhile; nothing was applied and the worktree stays at %s%s.", iso.Repo, iso.wt.Dir, patchNote(patch))
		}
		return fmt.Sprintf("[captain] The worker committed in its worktree, but %s moved on meanwhile: its commits are on branch `%s`%s; nothing was applied to %s.",
			iso.Repo, name, patchNote(patch), iso.Repo)
	}
	res := ApplyWorkflowCumulativeDiff(ctx, iso.Repo, iso.start, end, patchDir, id)
	if !res.Applied {
		why := "they could not be applied"
		if len(res.Conflicts) > 0 {
			why = "the folder changed the same files meanwhile (" + strings.Join(firstN(res.Conflicts, 5), ", ") + ")"
		} else if res.Error != nil {
			why = res.Error.Error()
		}
		name := ""
		if committed {
			name = keepBranch()
		}
		msg := fmt.Sprintf("[captain] The worker's changes were not applied to %s: %s.", iso.Repo, why)
		if res.PatchPath != "" {
			msg += fmt.Sprintf(" They are saved in %s - `git -C %s apply --3way %s` when ready.", res.PatchPath, iso.Repo, res.PatchPath)
		}
		if name != "" {
			msg += fmt.Sprintf(" Its commits are on branch `%s`.", name)
		}
		return msg
	}
	if !committed {
		return ""
	}
	// The worker's commits: the checkout's files hold them now, so move the
	// branch (only if it still points where it did) and match the index for
	// the paths they touched.
	if err := exec.CommandContext(ctx, "git", "-C", iso.Repo, "update-ref", "-m", "captain: "+id, "refs/heads/"+branch, wtHead, iso.head).Run(); err != nil {
		name := keepBranch()
		return fmt.Sprintf("[captain] The worker's changes are in %s uncommitted; its commits are on branch `%s` (%s moved while landing).", iso.Repo, name, branch)
	}
	paths, _ := exec.CommandContext(ctx, "git", "-C", iso.Repo, "diff", "--name-only", "-z", "--no-renames", iso.head, wtHead).Output()
	if len(paths) > 0 {
		reset := exec.CommandContext(ctx, "git", "-C", iso.Repo, "reset", "-q", "--pathspec-from-file=-", "--pathspec-file-nul")
		reset.Stdin = bytes.NewReader(paths)
		_ = reset.Run()
	}
	n, _ := gitOut(ctx, iso.Repo, "rev-list", "--count", iso.head+".."+wtHead)
	return fmt.Sprintf("[captain] %s commit(s) from the worker's worktree are now on %s in %s.", n, branch, iso.Repo)
}

func (iso *RunIsolation) savePatch(ctx context.Context, patchDir, id, end string) string {
	if patchDir == "" {
		return ""
	}
	patch, err := exec.CommandContext(ctx, "git", "-C", iso.Repo, "diff", "--binary", "--no-renames", iso.start, end, "--").Output()
	if err != nil || len(bytes.TrimSpace(patch)) == 0 {
		return ""
	}
	_ = os.MkdirAll(patchDir, 0o755)
	p := filepath.Join(patchDir, id+".patch")
	if os.WriteFile(p, patch, 0o644) != nil {
		return ""
	}
	return p
}

func patchNote(p string) string {
	if p == "" {
		return ""
	}
	return ", and all its changes are in " + p
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string(nil), s[:n]...), fmt.Sprintf("+%d more", len(s)-n))
	}
	return s
}

// RunPatchDir is where a run's patch goes when it cannot be applied.
func RunPatchDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".captaincode", "runs", "diffs")
}
