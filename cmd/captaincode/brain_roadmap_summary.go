package main

// The roadmap summary in the brain (pkg roadmap_summary.go). Captain writes
// .captaincode/roadmap-summary.md itself, so the page above a repository's
// board says what is happening there without anyone keeping it by hand:
//
//   - After every CAPTAIN_SUMMARY_EVERY finished runs in a repository
//     (default 10; 0 turns it off), the brain refreshes the summary in the
//     background. A repository with a roadmap and no summary gets its first
//     one the same way.
//   - `captain roadmap --summary` asks the brain to write it now
//     (POST /v1/roadmap/summary).
//
// One refresh is one model call with no tools, on CAPTAIN_SUMMARY_LEG or the
// compaction leg. The file is written in the checkout and not committed: a
// worker commits it with the work it describes.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

const (
	// summaryEveryDefault is the number of finished runs between two
	// refreshes of a repository's summary. A refresh costs one call on a
	// cheap leg; a summary ten runs old still names the work in hand.
	summaryEveryDefault = 10
	// summaryWriteTime bounds one model call. A first summary writes up to
	// forty cards, which a flash-class model needs a minute or two for.
	summaryWriteTime = 4 * time.Minute
	// summaryRetryAfter spaces two automatic tries for one repository. A
	// refresh that fails stays due, so without it every later turn would
	// pay for one more call that fails the same way.
	summaryRetryAfter = 30 * time.Minute
)

// summaryState is the brain's bookkeeping for summaries.
type summaryState struct {
	mu    sync.Mutex
	busy  map[string]bool      // repositories with a summary being written
	tried map[string]time.Time // last automatic try, by repository
	wg    sync.WaitGroup
	// writeFn stubs the model (tests). It gets the prompt and returns the
	// answer.
	writeFn func(prompt string) (string, error)
	// leaksFn stubs the private-name check (tests).
	leaksFn func(root, text string) []string
	// noSpawn keeps a command that writes the summary itself from starting
	// an opencode serve that would outlive it.
	noSpawn bool
}

// summaryEvery reads CAPTAIN_SUMMARY_EVERY: the runs between two summary
// refreshes. 0 turns the automatic refresh off.
func summaryEvery() int {
	v := strings.TrimSpace(os.Getenv("CAPTAIN_SUMMARY_EVERY"))
	if v == "" {
		return summaryEveryDefault
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 200 {
		return summaryEveryDefault
	}
	return n
}

// summaryLegs are the legs a refresh tries, in order.
func summaryLegs() []captaincode.Leg {
	legs := roundSummaryLegs()
	v := captaincode.Leg(strings.TrimSpace(os.Getenv("CAPTAIN_SUMMARY_LEG")))
	if v == "" || !captaincode.KnownLeg(v) {
		return legs
	}
	out := []captaincode.Leg{v}
	for _, l := range legs {
		if l != v {
			out = append(out, l)
		}
	}
	return out
}

// maybeSummary starts a refresh in the background when the board's
// repository has had enough runs since its summary last changed. The brain
// calls it with the board it built for the brief, so a finished turn reads
// the repository once.
func (b *brain) maybeSummary(board captaincode.RoadmapBoard) {
	if !b.briefs.on || !captaincode.RoadmapSummaryDue(board, summaryEvery()) {
		return
	}
	b.summaries.mu.Lock()
	if b.summaries.tried == nil {
		b.summaries.tried = map[string]time.Time{}
	}
	if time.Since(b.summaries.tried[board.Root]) < summaryRetryAfter {
		b.summaries.mu.Unlock()
		return
	}
	b.summaries.tried[board.Root] = time.Now()
	b.summaries.mu.Unlock()
	b.summaries.wg.Add(1)
	go func() {
		defer b.summaries.wg.Done()
		res, err := b.writeSummary(board, false)
		if errors.Is(err, errSummaryBusy) {
			return // the request in flight writes it
		}
		if err != nil {
			fmt.Printf("captain brain: roadmap summary for %s not written: %v\n", board.Repo, err)
			return
		}
		fmt.Printf("captain brain: roadmap summary for %s: %d cards (%d written now) on %s\n", board.Repo, res.Cards, res.Written, res.Leg)
	}()
}

// summaryAfterRuns is the refresh when the brief is off: it builds the
// board the brief would have built.
func (b *brain) summaryAfterRuns(dir string) {
	if summaryEvery() <= 0 {
		return
	}
	root := captaincode.GitRoot(dir)
	if root == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), briefBuildTime)
	defer cancel()
	if board, err := captaincode.BuildRoadmap(ctx, root, captaincode.RoadmapOptions{Runs: 1}); err == nil {
		b.maybeSummary(board)
	}
}

// summaryResult is what one refresh did.
type summaryResult struct {
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Leg     string `json:"leg"`
	Cards   int    `json:"cards"`   // cards in the file
	Written int    `json:"written"` // cards the answer gave that the file holds
	First   bool   `json:"first"`   // there was no summary before
}

var errSummaryBusy = errors.New("a summary for this repository is being written")

// writeSummary refreshes the board's summary: one model call, the answer
// laid over the file, the file written. Each leg gets one try; an answer
// that is not a summary counts as a failure of its leg.
func (b *brain) writeSummary(board captaincode.RoadmapBoard, fresh bool) (summaryResult, error) {
	root := board.Root
	b.summaries.mu.Lock()
	if b.summaries.busy == nil {
		b.summaries.busy = map[string]bool{}
	}
	if b.summaries.busy[root] {
		b.summaries.mu.Unlock()
		return summaryResult{}, errSummaryBusy
	}
	b.summaries.busy[root] = true
	b.summaries.mu.Unlock()
	defer func() {
		b.summaries.mu.Lock()
		delete(b.summaries.busy, root)
		b.summaries.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), briefBuildTime)
	job := captaincode.PrepareRoadmapSummary(ctx, board, fresh, time.Now())
	cancel()
	var sum captaincode.RoadmapSummary
	var used captaincode.Leg
	var last error
	written := 0
	for _, leg := range summaryLegs() {
		reply, err := b.summaryReply(leg, root, board.Repo, job.Prompt)
		if err == nil {
			sum, written, err = job.Apply(reply, time.Now())
		}
		if err == nil {
			used = leg
			break
		}
		last = fmt.Errorf("%s: %w", leg, err)
		if b.summaries.writeFn != nil {
			break // a stub answers for every leg
		}
	}
	if used == "" {
		if last == nil {
			last = errors.New("no leg to write it")
		}
		return summaryResult{}, last
	}
	if leaks := b.summaryLeaks(root, sum.Render()); len(leaks) > 0 {
		return summaryResult{}, fmt.Errorf("the repository is public and the summary names %d private name(s) - not written", len(leaks))
	}
	path, err := captaincode.WriteRoadmapSummary(root, sum)
	if err != nil {
		return summaryResult{}, err
	}
	return summaryResult{Repo: board.Repo, Path: path, Leg: string(used), Cards: len(sum.Cards), Written: written, First: !job.Had}, nil
}

// summaryReply asks one leg for the summary. The call is supervision
// overhead, like the brief: it gets a task row of its own so the cost is
// counted.
func (b *brain) summaryReply(leg captaincode.Leg, dir, repo, prompt string) (string, error) {
	if b.summaries.writeFn != nil {
		return b.summaries.writeFn(prompt)
	}
	d := captaincode.NewDispatcher(opencodePort)
	d.Title = "roadmap-summary"
	d.Dir = dir
	d.NoTools = true
	d.Timeout = summaryWriteTime
	d.Spawn = d.Spawn && !b.summaries.noSpawn
	res, err := d.Run(leg, prompt)
	if h := b.chargeOwnTask("roadmap summary: " + truncate(repo, 60)); h != nil {
		h(leg, "roadmap-summary", res, err)
	}
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// summaryLeaks lists the private names a summary bound for a public
// repository carries. A private repository names itself and its sibling
// projects freely, as `captain leakcheck` allows.
func (b *brain) summaryLeaks(root, text string) []string {
	if b.summaries.leaksFn != nil {
		return b.summaries.leaksFn(root, text)
	}
	if vis := captaincode.DirVisibility(root); vis == "private" || vis == "local" {
		return nil
	}
	var out []string
	for _, l := range captaincode.FindLeaks(text, captaincode.PrivateNames()) {
		out = append(out, l.Name)
	}
	return out
}

// roadmapSummaryHTTP: POST /v1/roadmap/summary {"cwd": DIR, "fresh": bool}
// writes the summary of DIR's repository now. It answers when the file is
// written.
func (b *brain) roadmapSummaryHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "POST {\"cwd\": DIR} writes the roadmap summary of DIR's repository")
		return
	}
	var req struct {
		Cwd   string `json:"cwd"`
		Fresh bool   `json:"fresh"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, 400, "the body is not JSON: "+err.Error())
		return
	}
	dir := filepath.Clean(strings.TrimSpace(req.Cwd))
	if !filepath.IsAbs(dir) {
		writeErr(w, 400, "cwd must be an absolute path")
		return
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		writeErr(w, 400, "cwd is not a folder")
		return
	}
	root := captaincode.GitRoot(dir)
	if root == "" {
		writeErr(w, 400, "cwd is not in a git repository")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), briefBuildTime)
	board, err := captaincode.BuildRoadmap(ctx, root, captaincode.RoadmapOptions{Runs: 1})
	cancel()
	if err != nil {
		writeErr(w, 500, "the roadmap was not read: "+err.Error())
		return
	}
	if len(board.Items) == 0 {
		writeErr(w, 400, "no roadmap here: a summary describes docs/roadmap.md, and this repository has none")
		return
	}
	res, err := b.writeSummary(board, req.Fresh)
	switch {
	case errors.Is(err, errSummaryBusy):
		writeErr(w, 409, err.Error())
	case err != nil:
		writeErr(w, 502, err.Error())
	default:
		writeJSON(w, 200, res)
	}
}

// askBrainForSummary is `captain roadmap --summary`: the brain has the legs
// and the ledger, so the command asks it. A brain that is down or predates
// the route (404) leaves the command to write the summary itself, through
// the opencode serve the brain runs; that call is not on the ledger.
func askBrainForSummary(dir string, fresh bool, out io.Writer) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"cwd": abs, "fresh": fresh})
	resp, err := (&http.Client{Timeout: summaryWriteTime * 3}).Post(brainURL()+"/v1/roadmap/summary", "application/json", bytes.NewReader(body))
	var res summaryResult
	switch {
	case err != nil || resp.StatusCode == http.StatusNotFound:
		if resp != nil {
			resp.Body.Close()
		}
		fmt.Fprintln(out, "captain: the brain does not write summaries (not running, or older than this command) - writing it here; the model call is not on the ledger.")
		if res, err = writeSummaryHere(abs, fresh); err != nil {
			return err
		}
	default:
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode != 200 {
			return errors.New(brainErrorText(resp.StatusCode, raw))
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return fmt.Errorf("the brain's answer is not a summary result: %v", err)
		}
	}
	verb := "updated"
	if res.First {
		verb = "wrote"
	}
	fmt.Fprintf(out, "captain: %s %s on %s: %d cards, %d of them written now.\n", verb, res.Path, res.Leg, res.Cards, res.Written)
	fmt.Fprintln(out, "The file is not committed. Commit it with the work it describes.")
	return nil
}

// writeSummaryHere writes the summary in this process: the brain's steps
// without the brain. It starts no serve.
func writeSummaryHere(dir string, fresh bool) (summaryResult, error) {
	root := captaincode.GitRoot(dir)
	if root == "" {
		return summaryResult{}, errors.New("cwd is not in a git repository")
	}
	ctx, cancel := context.WithTimeout(context.Background(), briefBuildTime)
	board, err := captaincode.BuildRoadmap(ctx, root, captaincode.RoadmapOptions{Runs: 1})
	cancel()
	if err != nil {
		return summaryResult{}, fmt.Errorf("the roadmap was not read: %w", err)
	}
	if len(board.Items) == 0 {
		return summaryResult{}, errors.New("no roadmap here: a summary describes docs/roadmap.md, and this repository has none")
	}
	b := &brain{}
	b.summaries.noSpawn = true
	b.summaries.writeFn = summaryHereFn
	return b.writeSummary(board, fresh)
}

// summaryHereFn stubs the model of writeSummaryHere (tests).
var summaryHereFn func(prompt string) (string, error)
