package captaincode

// Which runs belong to a roadmap, and what each one did (ROADMAP build
// queue, P8).
//
// Two facts decide whether a brief can say "the last n runs did this":
//
//   - A repository is more than one folder. A workflow stage and a sibling
//     TUI run in a linked worktree, and their runs are journaled under that
//     worktree's path, often in the main brain. The board of the repository
//     counts them: it reads every journal that can hold the repository's
//     runs and matches an entry by the main checkout it belongs to.
//   - The opening of a worker's answer is not its result. A streaming worker
//     opens with its plan ("I'll read the roadmap, then ..."). A /repeat loop
//     already asks a small model, after each round, what the round DID; that
//     digest was shown once in the loop's watch and then lost. It is saved
//     here, and a later board attaches it to the run it describes.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	roadmapDigestKeep      = 600 // saved digests per repository, at most
	roadmapDigestTrimTo    = 400
	roadmapDidRunes        = 420
	roadmapDigestFileSize  = 4 << 20
	roadmapDigestSlack     = 5 * time.Second
	roadmapMaxCheckouts    = 256
	roadmapWorktreeListMax = 1 << 20
)

// roadmapMainCheckout is the main checkout of the repository that holds
// root: root itself or, for a linked worktree, the checkout that owns the
// shared .git directory. A submodule and a bare repository stay themselves.
func roadmapMainCheckout(root string) string {
	real := presenceRealPath(root)
	if common := presenceGitCommon(real); filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return real
}

// roadmapCheckouts lists the folders that are checkouts of one repository
// now: the main checkout, the folder read, and every linked worktree.
func roadmapCheckouts(ctx context.Context, root, main string) map[string]bool {
	set := map[string]bool{presenceRealPath(root): true, main: true}
	out, err := roadmapGit(ctx, root, nil, "worktree", "list", "--porcelain")
	if err != nil || len(out) > roadmapWorktreeListMax {
		return set
	}
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok && len(set) < roadmapMaxCheckouts {
			set[presenceRealPath(strings.TrimSpace(p))] = true
		}
	}
	return set
}

// roadmapJournalBrains lists the brains whose journal can hold a run of the
// repository: the write brain of the main checkout, the write brain of the
// folder read, and the main brain, where a run in a worktree with no brain
// of its own is written. The flag says whether the brain sits inside the
// repository: every entry of such a journal is the repository's.
func roadmapJournalBrains(main, root string) ([]EuclidBrain, []bool) {
	var brains []EuclidBrain
	var own []bool
	seen := map[string]bool{}
	inside := func(p string) bool {
		p = presenceRealPath(p)
		for _, base := range []string{main, presenceRealPath(root)} {
			if base != "" && strings.HasPrefix(p, base+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	add := func(b EuclidBrain, ok bool) {
		if !ok || b.Root == "" || seen[b.Root] {
			return
		}
		seen[b.Root] = true
		brains = append(brains, b)
		own = append(own, inside(b.Root))
	}
	add(WriteBrain(main))
	add(WriteBrain(root))
	if mb := MainBrainPath(); euclidEnabled() && mb != "" && isDir(mb) {
		add(EuclidBrain{Root: mb, Kind: "main", Label: "main"}, true)
	}
	return brains, own
}

// roadmapRunDigest is what captain recorded about one finished round of a
// /repeat loop: when it ran and, in a sentence or two, what it did.
type roadmapRunDigest struct {
	From string `json:"from"` // RFC 3339: the round started
	At   string `json:"at"`   // the round ended
	Task string `json:"task,omitempty"`
	Did  string `json:"did"`
}

func roadmapDigestFile(main string) string {
	dir := BriefsDir()
	if dir == "" || main == "" {
		return ""
	}
	return filepath.Join(dir, BlackboxWorkspaceID(main)+".runs.jsonl")
}

// SaveRunDigest records what one finished round did in the repository that
// holds dir. The file sits beside the saved briefs and is private to the
// user: a digest quotes the work. Secret-shaped text is masked, as in the
// run journal.
func SaveRunDigest(dir string, from, at time.Time, task, did string) error {
	did = RunDigestText(did)
	if did == "" || from.IsZero() || at.Before(from) {
		return nil
	}
	root := GitRoot(dir)
	if root == "" {
		root = dir
	}
	file := roadmapDigestFile(roadmapMainCheckout(root))
	if file == "" {
		return fmt.Errorf("run digest: no state folder")
	}
	line, err := json.Marshal(roadmapRunDigest{
		From: from.Format(time.RFC3339), At: at.Format(time.RFC3339),
		Task: roadmapClip(Scrub(oneLine(task)), 200), Did: did,
	})
	if err != nil {
		return err
	}
	return roadmapAppendLine(file, line, roadmapDigestKeep, roadmapDigestTrimTo, roadmapDigestFileSize)
}

// RunDigestText is a digest as it is saved and shown: one line, bounded,
// with secret-shaped text masked.
func RunDigestText(did string) string {
	return roadmapClip(Scrub(roadmapPlain(did, 0)), roadmapDidRunes)
}

func loadRunDigests(main string) []roadmapRunDigest {
	var out []roadmapRunDigest
	for _, line := range roadmapReadLines(roadmapDigestFile(main), roadmapDigestFileSize) {
		var d roadmapRunDigest
		if json.Unmarshal([]byte(line), &d) == nil && d.Did != "" && d.At != "" {
			out = append(out, d)
		}
	}
	return out
}

// roadmapAttachDigests gives each digest to the run it describes: the last
// run that ended inside the round. A round of a team is several runs; the
// digest is about the round, and the round's last run carries it.
func roadmapAttachDigests(runs []RoadmapRun, digests []roadmapRunDigest) {
	if len(runs) == 0 || len(digests) == 0 {
		return
	}
	ends := make([]time.Time, len(runs))
	for i, r := range runs {
		ends[i], _ = time.Parse(time.RFC3339, r.At)
	}
	for _, d := range digests {
		from, err1 := time.Parse(time.RFC3339, d.From)
		at, err2 := time.Parse(time.RFC3339, d.At)
		if err1 != nil || err2 != nil {
			continue
		}
		from, at = from.Add(-roadmapDigestSlack), at.Add(roadmapDigestSlack)
		pick := -1
		for i, end := range ends {
			if !end.IsZero() && !end.Before(from) && !end.After(at) {
				pick = i
			}
		}
		if pick >= 0 {
			runs[pick].Did = roadmapClip(roadmapPlain(d.Did, 0), roadmapDidRunes)
		}
	}
}

var roadmapFileMu sync.Mutex

// roadmapReadLines reads the non-empty lines of a small private file. A file
// that is not a regular file, or is larger than limit, reads as empty.
func roadmapReadLines(file string, limit int64) []string {
	if file == "" {
		return nil
	}
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// roadmapAppendLine adds one line to a private JSON Lines file. When the file
// holds keep lines it is rewritten with its newest trimTo lines first; the
// rename keeps a reader from a half-written file.
func roadmapAppendLine(file string, line []byte, keep, trimTo int, limit int64) error {
	// One writer at a time in this process: a loop saves a round's digest
	// while a brief saves a run's, and the rewrite reads before it renames.
	roadmapFileMu.Lock()
	defer roadmapFileMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if st, err := os.Lstat(file); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Base(file))
	}
	lines := roadmapReadLines(file, limit)
	if st, err := os.Lstat(file); err == nil && (len(lines) >= keep || st.Size() > limit) {
		if len(lines) > trimTo {
			lines = lines[len(lines)-trimTo:]
		}
		var all []byte
		for _, l := range lines {
			all = append(append(all, l...), '\n')
		}
		all = append(append(all, line...), '\n')
		tmp, err := os.CreateTemp(filepath.Dir(file), ".runs-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if _, err := tmp.Write(all); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Chmod(0o600); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), file)
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
