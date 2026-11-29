package captaincode

// What is built and not landed (ROADMAP build queue, P8).
//
// "Where are we?" has a second half that a board of statuses does not
// show: work that exists only in a working tree. A loop can write for days
// and commit nothing; a status then reads "done" while a reset would lose
// it. The board counts, for the checkout it reads and for the repositories
// beside it that the last runs worked in:
//
//   - the tracked files that differ from the last commit;
//   - the new files git does not track (a new folder counts once);
//   - the commits that no remote branch holds.
//
// Everything is read with `git status` and `git rev-list`. Nothing is
// written, fetched or pushed.

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	roadmapLandingSiblings = 3               // repositories beside this one, at most
	roadmapLandingTimeout  = 8 * time.Second // one git command
	roadmapLandingBytes    = 8 << 20         // `git status` output read
	roadmapUnpushedMax     = 1000            // commits counted, at most
	roadmapUnlandedFiles   = 25              // uncommitted paths that make a flag
	roadmapUnlandedCommits = 10              // unpushed commits that make a flag
	roadmapSiblingPrefix   = "another repository: "
)

// RoadmapLanding is the landing state of one repository.
type RoadmapLanding struct {
	Repo string `json:"repo"`
	// Sibling: a repository beside the one read, named because the last
	// runs read or changed files in it.
	Sibling   bool `json:"sibling,omitempty"`
	Changed   int  `json:"changed"`   // tracked files that differ from the last commit
	Untracked int  `json:"untracked"` // new files and folders git does not track
	// Unpushed counts the commits of HEAD that no remote branch holds. It
	// is -1 when the repository has no remote: nothing can be pushed.
	Unpushed int    `json:"unpushed"`
	More     bool   `json:"more,omitempty"` // a count stopped at its limit
	Branch   string `json:"branch,omitempty"`
	Detached bool   `json:"detached,omitempty"`
}

// Clean reports whether everything in the repository is committed and, when
// it has a remote, pushed.
func (l RoadmapLanding) Clean() bool {
	return l.Changed == 0 && l.Untracked == 0 && l.Unpushed <= 0
}

// Line says the landing state of one repository in plain words.
func (l RoadmapLanding) Line() string {
	var parts []string
	if l.Changed+l.Untracked > 0 {
		var files []string
		if l.Changed > 0 {
			files = append(files, roadmapCount(l.Changed, "changed file"))
		}
		switch {
		case l.Untracked == 1:
			files = append(files, "1 new file or folder")
		case l.Untracked > 1:
			files = append(files, fmt.Sprintf("%d new files or folders", l.Untracked))
		}
		parts = append(parts, "not committed: "+strings.Join(files, ", "))
	}
	if l.Unpushed > 0 {
		count := roadmapCount(l.Unpushed, "commit")
		if l.More && l.Unpushed >= roadmapUnpushedMax {
			count = fmt.Sprintf("%d commits or more", roadmapUnpushedMax)
		}
		parts = append(parts, "not pushed: "+count)
	}
	text := "all committed and pushed"
	switch {
	case len(parts) > 0:
		text = strings.Join(parts, "; ")
	case l.Unpushed < 0:
		text = "all committed; the repository has no remote"
	}
	if l.Sibling {
		text += " (the last runs worked in it)"
	}
	return text + "."
}

// roadmapLanding reads the landing state of root and of the repositories
// beside main that areas names. The repositories are read at the same time:
// `git status` in a large tree takes a second. A repository that cannot be
// read is left out.
func roadmapLanding(ctx context.Context, root, main string, areas []RoadmapAreaCount) []RoadmapLanding {
	type target struct {
		dir, name string
		sibling   bool
	}
	targets := []target{{dir: root, name: filepath.Base(main)}}
	parent := filepath.Dir(main)
	for _, a := range areas { // most runs first
		name, ok := strings.CutPrefix(a.Area, roadmapSiblingPrefix)
		if !ok || len(targets) > roadmapLandingSiblings {
			continue
		}
		// One folder name, beside the main checkout: never a path.
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, "-") {
			continue
		}
		dir := filepath.Join(parent, name)
		if top := GitRoot(dir); top == "" || presenceRealPath(top) != presenceRealPath(dir) {
			continue // not a repository's top folder
		}
		if presenceRealPath(dir) == main || presenceRealPath(dir) == presenceRealPath(root) {
			continue
		}
		targets = append(targets, target{dir: dir, name: name, sibling: true})
	}
	read := make([]RoadmapLanding, len(targets))
	ok := make([]bool, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t target) {
			defer wg.Done()
			read[i], ok[i] = roadmapLandingOf(ctx, t.dir)
			read[i].Repo, read[i].Sibling = t.name, t.sibling
		}(i, t)
	}
	wg.Wait()
	var out []RoadmapLanding
	for i := range read {
		if ok[i] {
			out = append(out, read[i])
		}
	}
	return out
}

// roadmapLandingOf reads one checkout. `git status` takes no lock that
// another git command waits for (GIT_OPTIONAL_LOCKS=0), runs no hook and no
// file-system monitor.
func roadmapLandingOf(ctx context.Context, dir string) (RoadmapLanding, bool) {
	var l RoadmapLanding
	git := func(args ...string) ([]byte, error) {
		c, cancel := context.WithTimeout(ctx, roadmapLandingTimeout)
		defer cancel()
		return roadmapGit(c, dir, nil, args...)
	}
	out, err := git("status", "--porcelain=v1", "-z", "--branch", "--untracked-files=normal")
	if err != nil {
		return l, false
	}
	if len(out) > roadmapLandingBytes {
		out, l.More = out[:roadmapLandingBytes], true
	}
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch {
		case len(f) < 3:
		case f[0] == '#' && f[1] == '#':
			head := strings.TrimSpace(string(f[2:]))
			switch {
			case strings.HasPrefix(head, "HEAD (no branch)"):
				l.Detached = true
			case strings.HasPrefix(head, "No commits yet on "):
				l.Branch = roadmapClip(strings.TrimPrefix(head, "No commits yet on "), 80)
			default:
				if cut := strings.Index(head, "..."); cut >= 0 {
					head = head[:cut]
				}
				if words := strings.Fields(head); len(words) > 0 {
					l.Branch = roadmapClip(words[0], 80)
				}
			}
		case f[0] == '?' && f[1] == '?':
			l.Untracked++
		case f[0] == '!' && f[1] == '!':
		default:
			l.Changed++
			if f[0] == 'R' || f[0] == 'C' {
				i++ // a rename or a copy is followed by its old name
			}
		}
	}
	l.Unpushed = -1
	if remotes, err := git("remote"); err == nil && len(bytes.TrimSpace(remotes)) > 0 {
		l.Unpushed = 0
		// The commits of HEAD that no remote-tracking branch holds. This also
		// answers for a detached HEAD and for a branch with no upstream.
		if count, err := git("rev-list", "--count", "--max-count="+strconv.Itoa(roadmapUnpushedMax), "HEAD", "--not", "--remotes"); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(count))); err == nil && n >= 0 {
				l.Unpushed = n
				if n >= roadmapUnpushedMax {
					l.More = true
				}
			}
		}
	}
	return l, true
}

// roadmapLandingFlag is the one line a brief adds when work piles up
// outside git's history: the reader should land it before more is built.
func roadmapLandingFlag(landing []RoadmapLanding) (RoadmapFlag, bool) {
	var parts []string
	for _, l := range landing {
		files := l.Changed + l.Untracked
		switch {
		case files >= roadmapUnlandedFiles && l.Unpushed >= roadmapUnlandedCommits:
			parts = append(parts, fmt.Sprintf("%s has %d files that are not committed and %d commits that are not pushed", l.Repo, files, l.Unpushed))
		case files >= roadmapUnlandedFiles:
			parts = append(parts, fmt.Sprintf("%s has %d files that are not committed", l.Repo, files))
		case l.Unpushed >= roadmapUnlandedCommits:
			parts = append(parts, fmt.Sprintf("%s has %d commits that are not pushed", l.Repo, l.Unpushed))
		}
	}
	if len(parts) == 0 {
		return RoadmapFlag{}, false
	}
	return RoadmapFlag{Code: "unlanded", Text: "Built and not landed: " + strings.Join(parts, "; ") + "."}, true
}
