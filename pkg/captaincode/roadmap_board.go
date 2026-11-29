package captaincode

// The roadmap board, joined with what the repository already records
// (ROADMAP build queue, P8). roadmap.go reads the documents. This file adds
// the evidence that makes the board trustworthy without a person keeping it
// up to date by hand:
//
//   - the documents' git history: when each item changed column;
//   - the decision register: an open question for the user moves the item
//     it names to human review;
//   - the run journal: which finished runs named an item, and where the
//     last runs changed files.
//
// Every source is read, never written. A source that is absent (no git, no
// journal, no register) leaves its part of the board empty and adds a note.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Bounds on what one board reads.
const (
	roadmapMaxDocs        = 8
	roadmapHistoryCommits = 300      // revisions of one document
	roadmapTrackedBytes   = 16 << 20 // `git ls-files` output
	roadmapSubjectCommits = 400      // recent commits scanned for item IDs
	roadmapMovesPerItem   = 12
	roadmapRunsPerItem    = 5
	roadmapJournalDays    = 45
	roadmapJournalRuns    = 400
	roadmapTouchedFiles   = 60
	roadmapSurveyItems    = 4
	roadmapJournalBytes   = 16 << 20 // one day file of the run journal
	roadmapGitTimeout     = 20 * time.Second
)

// roadmapHistoryBytes bounds all revisions of one document that a board
// replays. A test lowers it.
var roadmapHistoryBytes int64 = 96 << 20

// RoadmapConfigPath is the optional file that names a repository's roadmap
// documents. Without it the board reads the usual names.
const RoadmapConfigPath = ".captaincode/roadmap.json"

// RoadmapConfig is the content of RoadmapConfigPath.
type RoadmapConfig struct {
	// Docs lists the documents to read, in order. An entry is a repository
	// path, or an object that also says which tables of the document count:
	//
	//	{"docs": ["docs/ROADMAP.md", {"path": "docs/PLAN.md", "under": ["3. Steps"]}]}
	Docs []RoadmapConfigDoc `json:"docs"`
}

// RoadmapConfigDoc names one document. Under, when set, keeps only the
// tables that sit under one of the headings named: a plan document may also
// hold a table that has a State column and is no plan (an inventory, a
// comparison).
type RoadmapConfigDoc struct {
	Path  string   `json:"path"`
	Under []string `json:"under,omitempty"`
}

// UnmarshalJSON reads an entry written as a path or as an object.
func (d *RoadmapConfigDoc) UnmarshalJSON(data []byte) error {
	var path string
	if json.Unmarshal(data, &path) == nil {
		d.Path, d.Under = path, nil
		return nil
	}
	type plain RoadmapConfigDoc
	return json.Unmarshal(data, (*plain)(d))
}

const (
	roadmapUnderMax   = 32 // headings one document may name
	roadmapUnderRunes = 200
)

// roadmapUnder keeps the items and the skipped tables whose heading is one
// of under. The match ignores case and the space around the text.
func roadmapUnder(doc RoadmapDoc, under []string) RoadmapDoc {
	if len(under) == 0 {
		return doc
	}
	want := map[string]bool{}
	for _, h := range under {
		want[strings.ToLower(roadmapPlain(h, roadmapUnderRunes))] = true
	}
	kept := RoadmapDoc{Path: doc.Path}
	for _, it := range doc.Items {
		if want[strings.ToLower(it.Group)] {
			kept.Items = append(kept.Items, it)
		}
	}
	for _, sk := range doc.Skipped {
		if want[strings.ToLower(sk.Group)] {
			kept.Skipped = append(kept.Skipped, sk)
		}
	}
	return kept
}

// RoadmapDocInfo describes one document the board read.
type RoadmapDocInfo struct {
	Path        string `json:"path"`
	Items       int    `json:"items"`
	Revisions   int    `json:"revisions,omitempty"`   // commits read for the history
	LastCommit  string `json:"last_commit,omitempty"` // RFC 3339
	Uncommitted bool   `json:"uncommitted,omitempty"` // the file differs from HEAD
}

// RoadmapRun is one finished worker run, as the repository's journal holds it.
type RoadmapRun struct {
	At      string  `json:"at"`
	Leg     string  `json:"leg,omitempty"`
	Outcome string  `json:"outcome"`           // ok | partial | failed
	Verdict string  `json:"verdict,omitempty"` // the director's grade, when a review followed
	Minutes float64 `json:"minutes,omitempty"`
	CostUSD float64 `json:"cost_usd,omitempty"`
	Task    string  `json:"task"`
	Summary string  `json:"summary,omitempty"` // the opening of the deliverable
	// Did is what the run did, in a sentence or two: the digest captain
	// wrote after a /repeat round, or for a brief. The opening of an answer
	// is often the worker's plan; the digest is the result.
	Did   string   `json:"did,omitempty"`
	Items []string `json:"items,omitempty"` // board keys the run names
	Areas []string `json:"areas,omitempty"` // folders it changed files in
	Files int      `json:"files,omitempty"`
	Log   string   `json:"log,omitempty"`
	// Survey: the run names more than four items, so it reports on the
	// roadmap (a status question, a planning round) and works on none.
	Survey bool `json:"survey,omitempty"`
}

// RoadmapDay counts the column changes of one day, for a time bar.
type RoadmapDay struct {
	Day   string                `json:"day"` // YYYY-MM-DD, local time
	Added int                   `json:"added,omitempty"`
	Moved map[RoadmapColumn]int `json:"moved,omitempty"` // by destination column
	Runs  int                   `json:"runs,omitempty"`
}

// RoadmapBoard is one repository's roadmap as a board.
type RoadmapBoard struct {
	Schema string `json:"schema"`
	Repo   string `json:"repo"`
	Root   string `json:"root"`
	// Main is the repository's main checkout when Root is a linked worktree
	// of it. The documents are read in Root; the runs, the decisions and the
	// saved briefs are the repository's.
	Main    string                `json:"main,omitempty"`
	Branch  string                `json:"branch,omitempty"`
	At      string                `json:"at"`
	Docs    []RoadmapDocInfo      `json:"docs"`
	Columns []RoadmapColumnInfo   `json:"columns"`
	Counts  map[RoadmapColumn]int `json:"counts"`
	Items   []RoadmapItem         `json:"items"`
	Skipped []RoadmapSkipped      `json:"skipped,omitempty"`
	Days    []RoadmapDay          `json:"days,omitempty"`
	Brief   *RoadmapBrief         `json:"brief,omitempty"`
	Briefs  []RoadmapBriefNote    `json:"briefs,omitempty"`
	// Landing says what is built and not landed: uncommitted files and
	// commits no remote holds, here and in the repositories beside this one
	// that the last runs worked in (roadmap_landing.go).
	Landing []RoadmapLanding `json:"landing,omitempty"`
	Notes   []string         `json:"notes,omitempty"`

	runs      []RoadmapRun    // every journal run read, oldest first
	decisions []OwnerDecision // open decisions of this repository
}

// RoadmapColumnInfo names one column for a reader that draws the board.
type RoadmapColumnInfo struct {
	ID    RoadmapColumn `json:"id"`
	Label string        `json:"label"`
	Count int           `json:"count"`
}

// RoadmapOptions tune one build.
type RoadmapOptions struct {
	Runs      int       // runs in the brief (0 = RoadmapBriefRuns)
	NoHistory bool      // skip the documents' git history
	NoRuns    bool      // skip the run journal
	NoLanding bool      // skip the check for work that is not landed
	Now       time.Time // tests
}

// BuildRoadmap reads the roadmap of the repository that holds dir.
func BuildRoadmap(ctx context.Context, dir string, opt RoadmapOptions) (RoadmapBoard, error) {
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return RoadmapBoard{}, fmt.Errorf("roadmap: %w", err)
	}
	root := GitRoot(abs)
	inGit := root != ""
	if !inGit {
		root = abs
	}
	board := RoadmapBoard{Schema: RoadmapSchema, Repo: filepath.Base(root), Root: root, At: now.Format(time.RFC3339), Counts: map[RoadmapColumn]int{}}
	// A linked worktree is a checkout of a repository, not a repository: the
	// board is named after the repository and counts its runs.
	main := presenceRealPath(root)
	if inGit {
		main = roadmapMainCheckout(root)
		if main != presenceRealPath(root) {
			board.Repo, board.Main = filepath.Base(main), main
			board.Notes = append(board.Notes, "This folder is a linked checkout of "+board.Repo+": the documents are read here; the runs, decisions and briefs are the repository's.")
		}
	}
	var tracked map[string]bool
	if inGit {
		tracked = roadmapTracked(ctx, root)
		if out, err := roadmapGit(ctx, root, nil, "branch", "--show-current"); err == nil {
			board.Branch = strings.TrimSpace(string(out))
		}
	} else {
		board.Notes = append(board.Notes, "This folder is not a git repository: the board has no history.")
	}
	docs := roadmapDocPaths(root, tracked)
	if len(docs) == 0 {
		board.Notes = append(board.Notes, "No roadmap document found. Looked for docs/ROADMAP.md, ROADMAP.md and the documents named in "+RoadmapConfigPath+".")
	}
	taken := map[string]bool{}
	for _, want := range docs {
		rel := want.Path
		data, mod, ok := roadmapReadDoc(root, rel)
		if !ok {
			board.Notes = append(board.Notes, "Not read: "+rel+" (not a regular file, or larger than 4 MiB).")
			continue
		}
		doc := roadmapUnder(ParseRoadmapDoc(rel, data), want.Under)
		if len(want.Under) > 0 && len(doc.Items) == 0 {
			board.Notes = append(board.Notes, "No table with a status under the headings that "+RoadmapConfigPath+" names for "+rel+".")
		}
		info := RoadmapDocInfo{Path: rel, Items: len(doc.Items)}
		// The history is keyed by the item's key in its own document.
		moves := map[string][]RoadmapMove{}
		if inGit && !opt.NoHistory && len(doc.Items) > 0 {
			var hist roadmapHist
			var err error
			moves, hist, err = roadmapHistory(ctx, root, rel, doc, mod)
			if err != nil {
				board.Notes = append(board.Notes, "History not read in full for "+rel+".")
			}
			if hist.older > 0 {
				board.Notes = append(board.Notes, fmt.Sprintf("%s has a long history: the newest %d revisions are read, %d older ones are not. An item older than that shows the first revision read as its start.", rel, hist.revisions, hist.older))
			}
			info.Revisions, info.LastCommit, info.Uncommitted = hist.revisions, hist.last, hist.uncommitted
		}
		board.Docs = append(board.Docs, info)
		for _, it := range doc.Items {
			it.Moves = roadmapLastMoves(moves[it.Key])
			if n := len(it.Moves); n > 0 {
				it.Since = it.Moves[n-1].At
			}
			// A key that an earlier document holds gets this document's name.
			if taken[it.Key] {
				it.Key = strings.TrimSuffix(path.Base(rel), path.Ext(rel)) + ":" + it.Key
			}
			if taken[it.Key] {
				continue
			}
			taken[it.Key] = true
			board.Items = append(board.Items, it)
		}
		board.Skipped = append(board.Skipped, doc.Skipped...)
	}
	roadmapCheckRefs(ctx, root, tracked, &board)
	if inGit {
		roadmapSubjectEvidence(ctx, root, &board)
	}
	roadmapDecisions(root, &board)
	if !opt.NoRuns {
		roadmapJournal(ctx, root, main, inGit, now, &board)
	}
	for _, it := range board.Items {
		board.Counts[it.Column]++
	}
	for _, c := range RoadmapColumns {
		board.Columns = append(board.Columns, RoadmapColumnInfo{ID: c, Label: c.Label(), Count: board.Counts[c]})
	}
	board.Days = roadmapDays(board)
	n := opt.Runs
	if n <= 0 {
		n = RoadmapBriefRuns
	}
	brief := BuildRoadmapBrief(board, n, now)
	if inGit && !opt.NoLanding {
		// A repository beside this one is named by the last runs. When the
		// newest run is old, that says nothing about work in flight now.
		areas := brief.Areas
		if to, err := time.Parse(time.RFC3339, brief.To); err != nil || now.Sub(to) > roadmapStaleDays*24*time.Hour {
			areas = nil
		}
		board.Landing = roadmapLanding(ctx, root, main, areas)
		brief = brief.WithLanding(board.Landing)
	}
	board.Brief = &brief
	board.Briefs = LoadRoadmapBriefNotes(root, 8)
	return board, nil
}

// roadmapGit runs one git command in root with a short timeout. It never
// runs a hook, and it never asks for a credential.
func roadmapGit(ctx context.Context, root string, stdin []byte, args ...string) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, roadmapGitTimeout)
	defer cancel()
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	return gitOutput(c, root, env, stdin, args...)
}

// roadmapTracked lists the files git tracks, as a set.
func roadmapTracked(ctx context.Context, root string) map[string]bool {
	out, err := roadmapGit(ctx, root, nil, "ls-files", "-z")
	if err != nil || len(out) > roadmapTrackedBytes {
		return nil
	}
	set := map[string]bool{}
	for _, name := range bytes.Split(out, []byte{0}) {
		if len(name) > 0 {
			set[string(name)] = true
		}
	}
	return set
}

// roadmapDocPaths chooses the documents to read: the configured list, else
// the usual names. A tracked file is matched without regard to case, so a
// file system that folds case does not list one document twice.
func roadmapDocPaths(root string, tracked map[string]bool) []RoadmapConfigDoc {
	var want []RoadmapConfigDoc
	if data, _, ok := roadmapReadDoc(root, RoadmapConfigPath); ok {
		var cfg RoadmapConfig
		if json.Unmarshal(data, &cfg) == nil {
			for _, d := range cfg.Docs {
				p := path.Clean(filepath.ToSlash(strings.TrimSpace(d.Path)))
				if !roadmapPathLike(p) {
					continue
				}
				if len(d.Under) > roadmapUnderMax {
					d.Under = d.Under[:roadmapUnderMax]
				}
				want = append(want, RoadmapConfigDoc{Path: p, Under: d.Under})
			}
		}
	}
	if len(want) == 0 {
		want = []RoadmapConfigDoc{{Path: "docs/ROADMAP.md"}, {Path: "ROADMAP.md"}}
	}
	lower := map[string]string{}
	for name := range tracked {
		l := strings.ToLower(name)
		if have, ok := lower[l]; !ok || name < have {
			lower[l] = name
		}
	}
	var out []RoadmapConfigDoc
	seen := map[string]bool{}
	for _, d := range want {
		// The tracked spelling wins; a document that is not committed yet is
		// read under the name asked for.
		name := d.Path
		if exact, ok := lower[strings.ToLower(d.Path)]; ok {
			name = exact
		}
		if seen[strings.ToLower(name)] || len(out) >= roadmapMaxDocs {
			continue
		}
		if _, _, ok := roadmapReadDoc(root, name); !ok {
			continue
		}
		seen[strings.ToLower(name)] = true
		out = append(out, RoadmapConfigDoc{Path: name, Under: d.Under})
	}
	return out
}

// roadmapReadDoc reads one repository file. The path stays inside root
// (os.Root refuses a symlink that leaves it), and the file is a regular
// file within the size limit.
func roadmapReadDoc(root, rel string) ([]byte, time.Time, bool) {
	rel = filepath.ToSlash(rel)
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return nil, time.Time{}, false
		}
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer dir.Close()
	f, err := dir.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > RoadmapDocBytes {
		return nil, time.Time{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, RoadmapDocBytes+1))
	if err != nil || len(data) > RoadmapDocBytes {
		return nil, time.Time{}, false
	}
	return data, st.ModTime(), true
}

type roadmapHist struct {
	revisions   int
	last        string
	uncommitted bool
	older       int // revisions not replayed: the history is too large to read whole
}

type roadmapRevision struct {
	sha     string
	at      time.Time
	subject string
}

// roadmapHistory replays one document through its commits, oldest first,
// and returns each item's column changes by the item's key in the document.
// The working tree is the last step: a change that is not committed is a
// move with no commit.
func roadmapHistory(ctx context.Context, root, rel string, live RoadmapDoc, mod time.Time) (map[string][]RoadmapMove, roadmapHist, error) {
	moves := map[string][]RoadmapMove{}
	var hist roadmapHist
	out, err := roadmapGit(ctx, root, nil, "log", "-n", strconv.Itoa(roadmapHistoryCommits), "--format=%H%x00%ct%x00%s", "--", rel)
	if err != nil {
		return moves, hist, err
	}
	var revs []roadmapRevision
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.SplitN(line, "\x00", 3)
		if len(parts) != 3 || !pinnedRevision(parts[0]) {
			continue
		}
		secs, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			continue
		}
		revs = append(revs, roadmapRevision{sha: parts[0], at: time.Unix(secs, 0), subject: roadmapClip(oneLine(parts[2]), 120)})
	}
	// git log is newest first; the replay runs oldest first.
	for i, j := 0, len(revs)-1; i < j; i, j = i+1, j-1 {
		revs[i], revs[j] = revs[j], revs[i]
	}
	// A long history of a large document does not fit the read limit. The
	// newest revisions are the ones kept: the replay must end at the last
	// commit, or every committed status would read as a change that is not
	// committed.
	if keep := roadmapNewestThatFit(ctx, root, rel, revs); keep < len(revs) {
		hist.older = len(revs) - keep
		revs = revs[len(revs)-keep:]
	}
	hist.revisions = len(revs)
	if len(revs) > 0 {
		hist.last = revs[len(revs)-1].at.Format(time.RFC3339)
	}
	prev := map[string]RoadmapColumn{}
	step := func(doc RoadmapDoc, at time.Time, sha, subject string) {
		cur := map[string]RoadmapColumn{}
		for _, it := range doc.Items {
			cur[it.Key] = it.Column
			was, known := prev[it.Key]
			if known && was == it.Column {
				continue
			}
			short := sha
			if len(short) > 12 {
				short = short[:12]
			}
			moves[it.Key] = append(moves[it.Key], RoadmapMove{At: at.Format(time.RFC3339), From: was, To: it.Column, Commit: short, Subject: subject})
		}
		// An item that leaves the document and returns keeps its last column.
		for k, v := range cur {
			prev[k] = v
		}
	}
	err = roadmapBlobs(ctx, root, rel, revs, func(rev roadmapRevision, data []byte) {
		step(parseRoadmapDoc(rel, data, true), rev.at, rev.sha, rev.subject)
	})
	before := 0
	for _, m := range moves {
		before += len(m)
	}
	if mod.IsZero() {
		mod = time.Now()
	}
	step(live, mod, "", "")
	after := 0
	for _, m := range moves {
		after += len(m)
	}
	hist.uncommitted = len(revs) > 0 && after > before
	return moves, hist, err
}

// roadmapNewestThatFit says how many of the newest revisions (revs is oldest
// first) fit the history read limit. It asks git for the sizes only.
func roadmapNewestThatFit(ctx context.Context, root, rel string, revs []roadmapRevision) int {
	if len(revs) == 0 {
		return 0
	}
	var request bytes.Buffer
	for _, rev := range revs {
		request.WriteString(rev.sha + ":" + rel + "\n")
	}
	out, err := roadmapGit(ctx, root, request.Bytes(), "cat-file", "--batch-check")
	if err != nil {
		return len(revs) // the replay has its own limit
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(revs) {
		return len(revs)
	}
	total := int64(0)
	for i := len(revs) - 1; i >= 0; i-- {
		fields := strings.Fields(lines[i])
		if len(fields) >= 3 && fields[1] == "blob" {
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil || size < 0 {
				return len(revs)
			}
			if size <= RoadmapDocBytes { // a larger revision is skipped, not read
				total += size
			}
		}
		if total > roadmapHistoryBytes {
			return len(revs) - 1 - i
		}
	}
	return len(revs)
}

// roadmapBlobs streams the document at each revision through one
// `git cat-file --batch`, so a long history holds one revision in memory.
func roadmapBlobs(ctx context.Context, root, rel string, revs []roadmapRevision, each func(roadmapRevision, []byte)) error {
	if len(revs) == 0 {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, roadmapGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(c, "git", "-C", root, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "cat-file", "--batch")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var request bytes.Buffer
	for _, rev := range revs {
		request.WriteString(rev.sha + ":" + rel + "\n")
	}
	cmd.Stdin = &request
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// On an early return the pipe is closed first: git then ends on its
	// next write and Wait does not sit until the timeout.
	defer func() {
		_ = stdout.Close()
		_ = cmd.Wait()
	}()
	reader := bufio.NewReaderSize(stdout, 1<<16)
	total := int64(0)
	for _, rev := range revs {
		header, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		fields := strings.Fields(header)
		if len(fields) < 3 || fields[1] != "blob" {
			// "<name> missing": the document did not exist at this revision.
			continue
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("roadmap history: bad object size")
		}
		total += size
		if total > roadmapHistoryBytes {
			cancel()
			return fmt.Errorf("roadmap history: more than %d MiB of revisions", roadmapHistoryBytes>>20)
		}
		if size > RoadmapDocBytes {
			if _, err := io.CopyN(io.Discard, reader, size+1); err != nil {
				return err
			}
			continue
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return err
		}
		if _, err := reader.Discard(1); err != nil { // the newline after the content
			return err
		}
		each(rev, data)
	}
	return nil
}

func roadmapLastMoves(moves []RoadmapMove) []RoadmapMove {
	if len(moves) > roadmapMovesPerItem {
		return append([]RoadmapMove{}, moves[len(moves)-roadmapMovesPerItem:]...)
	}
	return moves
}

// roadmapCheckRefs keeps the references that exist: a file git tracks (or a
// folder of tracked files), a document link that resolves inside the
// repository, and a revision that names a commit.
func roadmapCheckRefs(ctx context.Context, root string, tracked map[string]bool, board *RoadmapBoard) {
	dirs := map[string]bool{}
	for name := range tracked {
		for d := path.Dir(name); d != "." && d != "/" && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	exists := func(p string) bool {
		if tracked == nil {
			_, _, ok := roadmapReadDoc(root, p)
			return ok
		}
		return tracked[p] || dirs[p]
	}
	candidates := map[string]bool{}
	for i := range board.Items {
		it := &board.Items[i]
		var files, docs []string
		for _, f := range it.Refs.Files {
			if exists(f) {
				files = append(files, f)
			}
		}
		for _, d := range it.Refs.Docs {
			target := path.Clean(path.Join(path.Dir(it.Doc), d))
			if !strings.HasPrefix(target, "../") && target != ".." && exists(target) {
				docs = append(docs, target)
			}
		}
		it.Refs.Files, it.Refs.Docs = files, roadmapUnique(docs)
		for _, c := range it.Refs.Commits {
			candidates[c] = true
		}
	}
	if len(candidates) == 0 {
		return
	}
	if tracked == nil {
		for i := range board.Items {
			board.Items[i].Refs.Commits = nil
		}
		return
	}
	var request bytes.Buffer
	var order []string
	for c := range candidates {
		order = append(order, c)
	}
	sort.Strings(order)
	for _, c := range order {
		request.WriteString(c + "^{commit}\n")
	}
	real := map[string]bool{}
	if out, err := roadmapGit(ctx, root, request.Bytes(), "cat-file", "--batch-check"); err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		for i, line := range lines {
			if i < len(order) && strings.Contains(line, " commit ") {
				real[order[i]] = true
			}
		}
	}
	for i := range board.Items {
		var keep []string
		for _, c := range board.Items[i].Refs.Commits {
			if real[c] {
				keep = append(keep, c)
			}
		}
		board.Items[i].Refs.Commits = keep
	}
}

// roadmapSubjectEvidence reads recent commit subjects. A commit that names
// an item's ID is evidence for that item, and the files it changed show
// which parts of the repository the item involves. The files of a commit
// the document cites are added the same way.
func roadmapSubjectEvidence(ctx context.Context, root string, board *RoadmapBoard) {
	byID := map[string]int{}
	cited := map[string][]int{} // revision prefix -> items that cite it
	for i, it := range board.Items {
		if it.ID != "" && len(it.ID) >= 2 {
			byID[it.ID] = i
		}
		for _, c := range it.Refs.Commits {
			cited[c] = append(cited[c], i)
		}
	}
	if len(byID) == 0 && len(cited) == 0 {
		return
	}
	out, err := roadmapGit(ctx, root, nil, "log", "-n", strconv.Itoa(roadmapSubjectCommits), "--name-only", "--format=%x01%H%x00%ct%x00%s")
	if err != nil {
		return
	}
	docs := map[string]bool{}
	for _, d := range board.Docs {
		docs[d.Path] = true
	}
	touched := map[int]map[string]bool{}
	add := func(item int, files []string) {
		if touched[item] == nil {
			touched[item] = map[string]bool{}
		}
		for _, f := range files {
			if !docs[f] && len(touched[item]) < roadmapTouchedFiles {
				touched[item][f] = true
			}
		}
	}
	for _, block := range strings.Split(string(out), "\x01") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		head := strings.SplitN(lines[0], "\x00", 3)
		if len(head) != 3 || !pinnedRevision(head[0]) {
			continue
		}
		var files []string
		for _, f := range lines[1:] {
			if f = strings.TrimSpace(f); f != "" && len(files) < 40 {
				files = append(files, f)
			}
		}
		items := map[int]bool{}
		for _, id := range roadmapIDsIn(head[2]) {
			if i, ok := byID[id]; ok {
				items[i] = true
			}
		}
		for prefix, list := range cited {
			if strings.HasPrefix(head[0], prefix) {
				for _, i := range list {
					items[i] = true
				}
			}
		}
		short := head[0][:12]
		for i := range items {
			add(i, files)
			it := &board.Items[i]
			known := false
			for _, c := range it.Refs.Commits {
				if strings.HasPrefix(head[0], c) || strings.HasPrefix(c, short) {
					known = true
					break
				}
			}
			if !known && len(it.Refs.Commits) < roadmapRefsPerKind {
				it.Refs.Commits = append(it.Refs.Commits, short)
			}
		}
	}
	for i, set := range touched {
		it := &board.Items[i]
		have := map[string]bool{}
		for _, f := range it.Refs.Files {
			have[f] = true
		}
		var more []string
		for f := range set {
			if !have[f] {
				more = append(more, f)
			}
		}
		sort.Strings(more)
		it.Refs.Files = append(it.Refs.Files, more...)
		if len(it.Refs.Files) > roadmapTouchedFiles {
			it.Refs.Files = it.Refs.Files[:roadmapTouchedFiles]
		}
	}
}

// roadmapDecisions attaches the open questions of this repository. An item
// that an open question names waits for a person, whatever its status says,
// unless it is already completed.
func roadmapDecisions(root string, board *RoadmapBoard) {
	open, err := ListDecisions(DecisionOpen)
	if err != nil || len(open) == 0 {
		return
	}
	repo, _, _ := DecisionPlace(root)
	byKey := map[string]int{}
	for i, it := range board.Items {
		if it.ID != "" {
			byKey[it.ID] = i
		}
	}
	for _, d := range open {
		if filepath.Clean(presenceRealPath(d.Repo)) != filepath.Clean(repo) {
			continue
		}
		board.decisions = append(board.decisions, d)
		named := map[int]bool{}
		if i, ok := byKey[strings.TrimSpace(d.Ref)]; ok {
			named[i] = true
		}
		// A question that names one or two items is about them. One that
		// lists more is about the roadmap as a whole.
		mentioned := map[int]bool{}
		for _, id := range roadmapIDsIn(d.Title + " " + d.Question) {
			if i, ok := byKey[id]; ok {
				mentioned[i] = true
			}
		}
		if len(mentioned) <= 2 {
			for i := range mentioned {
				named[i] = true
			}
		}
		for i, it := range board.Items {
			for _, ref := range it.Refs.Decisions {
				if ref == d.ID {
					named[i] = true
				}
			}
		}
		for i := range named {
			it := &board.Items[i]
			it.Decisions = append(it.Decisions, RoadmapDecision{ID: d.ID, Title: roadmapClip(oneLine(d.Title), 160)})
			if it.Column != RoadmapCompleted && it.Column != RoadmapReview {
				it.Column, it.Why = RoadmapReview, "an open decision names it: "+d.ID
			}
		}
	}
}

// roadmapJournal reads the run journals that can hold the repository's runs
// and links each worker run to the items it names. A run belongs to the
// repository when it ran in the main checkout, in a linked worktree that
// exists now, or in a worktree whose entry names the main checkout.
func roadmapJournal(ctx context.Context, root, main string, inGit bool, now time.Time, board *RoadmapBoard) {
	brains, own := roadmapJournalBrains(main, root)
	if len(brains) == 0 {
		board.Notes = append(board.Notes, "No run journal for this repository: the brief has no runs.")
		return
	}
	checkouts := map[string]bool{presenceRealPath(root): true, main: true}
	if inGit {
		checkouts = roadmapCheckouts(ctx, root, main)
	}
	real := map[string]string{} // a journal names the same few folders many times
	realPath := func(p string) string {
		if r, ok := real[p]; ok {
			return r
		}
		r := presenceRealPath(p)
		real[p] = r
		return r
	}
	since := now.AddDate(0, 0, -roadmapJournalDays)
	var entries []JournalEntry
	for i, brain := range brains {
		for _, e := range roadmapJournalEntries(brain, since) {
			switch {
			case e.Repo == "" && e.MainRepo == "":
				if !own[i] {
					continue // the main brain holds runs of folders that are no repository
				}
			case e.MainRepo != "" && realPath(e.MainRepo) == main:
			case e.Repo != "" && checkouts[realPath(e.Repo)]:
			default:
				continue // another repository's run
			}
			entries = append(entries, e)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].At.Before(entries[j].At) })
	known := map[string]string{} // ID -> board key
	for _, it := range board.Items {
		if it.ID != "" && len(it.ID) >= 2 {
			known[it.ID] = it.Key
		}
	}
	var runs []RoadmapRun
	var texts []string // what each run's own words are, for the item links
	for i, e := range entries {
		if e.Kind != "worker" {
			continue
		}
		run := RoadmapRun{
			At:      e.At.Format(time.RFC3339),
			Leg:     e.Leg,
			Outcome: e.Outcome,
			Minutes: float64(e.DurationMs/6000) / 10,
			CostUSD: e.CostUSD,
			Task:    roadmapClip(oneLine(e.Task), 200),
			Summary: roadmapClip(roadmapProse(e.Summary), 320),
			Files:   len(e.Files),
			Log:     filepath.Base(e.Log),
		}
		if e.Log == "" {
			run.Log = ""
		}
		// The director's review of this run is the next entry for the same task.
		for _, next := range entries[i+1:] {
			if next.At.Sub(e.At) > 30*time.Minute {
				break
			}
			if next.Kind == "review" && next.Task == e.Task {
				run.Verdict = next.Verdict
				break
			}
		}
		// A run in a worktree names its files under that worktree.
		base := main
		if e.Repo != "" && (checkouts[realPath(e.Repo)] || e.MainRepo != "") {
			base = realPath(e.Repo)
		}
		run.Areas = roadmapAreas(base, main, e.Files)
		runs = append(runs, run)
		texts = append(texts, e.Task+" "+e.Summary)
	}
	if len(runs) > roadmapJournalRuns {
		runs, texts = runs[len(runs)-roadmapJournalRuns:], texts[len(texts)-roadmapJournalRuns:]
	}
	roadmapAttachDigests(runs, loadRunDigests(main))
	for i := range runs {
		run := &runs[i]
		seen := map[string]bool{}
		for _, id := range roadmapIDsIn(texts[i] + " " + run.Did) {
			if key, ok := known[id]; ok && !seen[key] {
				seen[key] = true
				run.Items = append(run.Items, key)
			}
		}
		// A run that names many items reports on the roadmap; it does not
		// work on one of them.
		if len(run.Items) > roadmapSurveyItems {
			run.Items, run.Survey = nil, true
		}
	}
	board.runs = runs
	byKey := map[string]int{}
	for i, it := range board.Items {
		byKey[it.Key] = i
	}
	for n := len(runs) - 1; n >= 0; n-- {
		run := runs[n]
		text := run.Did
		if text == "" {
			text = run.Summary
		}
		for _, key := range run.Items {
			it := &board.Items[byKey[key]]
			if len(it.Runs) < roadmapRunsPerItem {
				it.Runs = append(it.Runs, RoadmapRunRef{At: run.At, Leg: run.Leg, Outcome: run.Outcome, Text: roadmapClip(text, 200)})
			}
		}
	}
}

// roadmapJournalEntries reads the journal's day files from since on. The
// day is in the file name, so older files are not opened.
func roadmapJournalEntries(brain EuclidBrain, since time.Time) []JournalEntry {
	names, err := filepath.Glob(filepath.Join(brain.Root, "journal", "activity-*.jsonl"))
	if err != nil {
		return nil
	}
	sort.Strings(names)
	first := "activity-" + since.Format("2006-01-02") + ".jsonl"
	var out []JournalEntry
	for _, name := range names {
		if filepath.Base(name) < first {
			continue
		}
		st, err := os.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() > roadmapJournalBytes {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var e JournalEntry
			if json.Unmarshal(line, &e) == nil && !e.At.IsZero() {
				out = append(out, e)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// roadmapProse flattens the opening of a deliverable to one line of text:
// Markdown headings, table rows and fences carry no sentence.
func roadmapProse(summary string) string {
	var parts []string
	for _, line := range strings.Split(summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "|") || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "---") {
			continue
		}
		line = strings.TrimLeft(line, "#>-* ")
		if line != "" {
			parts = append(parts, line)
		}
	}
	return roadmapPlain(strings.Join(parts, " "), 0)
}

// roadmapAreas names where a run changed files: the first two folders of a
// path inside the repository, or the name of another repository beside it.
// A journal path may be cut short, so only its folders are used.
func roadmapAreas(root, main string, files []string) []string {
	parent := filepath.Dir(main)
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		f = filepath.Clean(f)
		if !filepath.IsAbs(f) {
			if f == "." || strings.HasPrefix(f, "..") {
				continue
			}
			f = filepath.Join(root, f) // written relative to the repository
		}
		area := ""
		if root != main && !strings.HasPrefix(f, root+string(filepath.Separator)) && strings.HasPrefix(f, main+string(filepath.Separator)) {
			// A run in a linked worktree that names a file of the main
			// checkout: the same repository, not one beside it.
			f = filepath.Join(root, strings.TrimPrefix(f, main+string(filepath.Separator)))
		}
		switch {
		case strings.HasPrefix(f, root+string(filepath.Separator)):
			parts := strings.Split(filepath.ToSlash(strings.TrimPrefix(f, root+string(filepath.Separator))), "/")
			if strings.HasPrefix(parts[0], ".") {
				continue // tool folders (.agents, .euclid): every run reads them
			}
			switch {
			case len(parts) >= 3:
				area = parts[0] + "/" + parts[1]
			case len(parts) == 2:
				area = parts[0]
			default:
				area = "(top folder)"
			}
		case strings.HasPrefix(f, parent+string(filepath.Separator)):
			parts := strings.Split(filepath.ToSlash(strings.TrimPrefix(f, parent+string(filepath.Separator))), "/")
			if len(parts) >= 2 {
				area = "another repository: " + parts[0]
			}
		}
		if area != "" && !seen[area] {
			seen[area] = true
			out = append(out, area)
		}
	}
	sort.Strings(out)
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// roadmapDays counts column changes and runs per local day.
func roadmapDays(board RoadmapBoard) []RoadmapDay {
	days := map[string]*RoadmapDay{}
	get := func(stamp string) *RoadmapDay {
		t, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			return nil
		}
		key := t.Local().Format("2006-01-02")
		if days[key] == nil {
			days[key] = &RoadmapDay{Day: key}
		}
		return days[key]
	}
	for _, it := range board.Items {
		for _, m := range it.Moves {
			d := get(m.At)
			if d == nil {
				continue
			}
			if m.From == "" {
				d.Added++
				continue
			}
			if d.Moved == nil {
				d.Moved = map[RoadmapColumn]int{}
			}
			d.Moved[m.To]++
		}
	}
	for _, r := range board.runs {
		if d := get(r.At); d != nil {
			d.Runs++
		}
	}
	out := make([]RoadmapDay, 0, len(days))
	for _, d := range days {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}
