package captaincode

// The roadmap summary (.captaincode/roadmap-summary.md): what a person reads
// above the roadmap board - the big picture, what was done recently, what
// comes next - and one note per card on how the item fits. A board of 500
// rows did not tell its owner what was going on in the repository; a few
// paragraphs in the repository's own words do.
//
// Captain writes the summary. After every few finished runs in a repository
// the brain gives a model the facts - the board, the runs and the commits
// since the last update, and the summary as it stands - and lays the
// sections and cards it gets back over the file. A model's card for an item
// the board does not have is dropped, and so is a link to one.
//
// The format is shared with the page that draws the board: fixed headings,
// plain text, the same limits. Captain owns the file, as it owns
// .captaincode/decisions.md: a write keeps the known parts and drops the
// rest.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// RoadmapSummaryPath is the summary's place in a repository.
const RoadmapSummaryPath = ".captaincode/roadmap-summary.md"

// RoadmapSummaryLimit is the largest summary captain reads or writes. The
// page refuses a larger file, so a larger write would only hide the summary.
const RoadmapSummaryLimit = 256 << 10

// The limits the page applies. A field past its limit is cut here, so the
// file says what the page shows.
const (
	summaryParagraphs = 3
	summaryParagraph  = 1500
	summaryThreads    = 8
	summaryThreadName = 40
	summaryThreadText = 300
	summaryCards      = 600
	summaryLinks      = 8
	summaryAbout      = 600
	summaryFit        = 400
	summaryLinkWhy    = 240
)

// What one refresh asks for. A model writes long answers badly and slowly,
// so one call writes a bounded number of cards; the next refreshes fill in
// the items that still have none.
const (
	summaryFirstCards   = 40 // cards a first summary writes
	summaryChangedCards = 25 // cards a refresh rewrites for items that changed
	summaryFillCards    = 15 // cards a refresh adds for items with no card
	summaryOtherItems   = 200
	summaryRuns         = 25
	summaryCommitLines  = 40
	summaryDecisions    = 10
	// summaryWorktrees caps the unmerged worktrees one prompt lists, and
	// summaryWorktreeLines the commits and the changed files of each.
	summaryWorktrees     = 24
	summaryWorktreeLines = 8
	summaryOpening       = 1500
)

// RoadmapSummary is the parse of a summary file.
type RoadmapSummary struct {
	Updated string                 `json:"updated,omitempty"` // YYYY-MM-DD
	Picture []string               `json:"picture,omitempty"`
	Done    []string               `json:"done,omitempty"`
	Next    []string               `json:"next,omitempty"`
	Threads []RoadmapSummaryThread `json:"threads,omitempty"`
	Cards   []RoadmapSummaryCard   `json:"cards,omitempty"`
}

// RoadmapSummaryThread is one stream of work.
type RoadmapSummaryThread struct {
	Name string `json:"name"`
	Text string `json:"text,omitempty"`
}

// RoadmapSummaryCard is the note on one board item.
type RoadmapSummaryCard struct {
	Key    string               `json:"key"`
	About  string               `json:"about,omitempty"`
	Fit    string               `json:"fit,omitempty"`
	Thread string               `json:"thread,omitempty"`
	Links  []RoadmapSummaryLink `json:"links,omitempty"`
}

// RoadmapSummaryLink ties a card to another: needs, unlocks or with.
type RoadmapSummaryLink struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
	Why  string `json:"why,omitempty"`
}

var (
	summarySections = map[string]string{
		"big picture": "picture", "done recently": "done", "next": "next",
		"threads": "threads", "cards": "cards",
	}
	summaryUpdatedRe = regexp.MustCompile(`(?i)^updated:\s*(\d{4}-\d{2}-\d{2})$`)
	summaryHeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*$`)
	summaryFieldRe   = regexp.MustCompile(`(?i)^(about|fit|thread):\s*(.*)$`)
	summaryLinkRe    = regexp.MustCompile(`(?i)^[-*]\s+(needs|unlocks|with)\s+([A-Za-z0-9_.:\-]+?)(?::\s+(.*?)|:?)\s*$`)
	summaryThreadRe  = regexp.MustCompile(`^[-*]\s+([^:]{1,80}):\s*(.*)$`)
	summaryMDLinkRe  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	summaryKeyRe     = regexp.MustCompile(`^[A-Za-z0-9_.:\-]{1,120}$`)
)

// ParseRoadmapSummary reads a summary the way the page does: the fixed
// headings, each field cut to its limit, anything else ignored. A card's
// thread is kept as written; MergeRoadmapSummary matches it to a thread.
func ParseRoadmapSummary(text string) RoadmapSummary {
	var s RoadmapSummary
	blocks := map[string][][]string{}
	type draft struct {
		key    string
		fields map[string][]string
		links  []RoadmapSummaryLink
	}
	var cards []*draft
	var card *draft
	seen := map[string]bool{}
	section, field, fence := "", "", false
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 20000 {
		lines = lines[:20000]
	}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fence = !fence
			continue
		}
		if fence || strings.HasPrefix(line, "<!--") {
			continue
		}
		if m := summaryHeadingRe.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			switch {
			case level <= 2:
				section = ""
				if level == 2 {
					section = summarySections[strings.ToLower(summaryPlain(m[2], 200))]
				}
				card = nil
			case level == 3 && section == "cards":
				// The key is the heading's first word as written: cleaning
				// would turn __proto__ into proto.
				card = nil
				if words := strings.Fields(m[2]); len(words) > 0 && summaryKeyRe.MatchString(words[0]) &&
					!seen[words[0]] && len(cards) < summaryCards {
					seen[words[0]] = true
					card = &draft{key: words[0], fields: map[string][]string{}}
					cards = append(cards, card)
				}
			}
			field = ""
			continue
		}
		if s.Updated == "" {
			if m := summaryUpdatedRe.FindStringSubmatch(line); m != nil {
				s.Updated = m[1]
				continue
			}
		}
		switch section {
		case "picture", "done", "next":
			b := blocks[section]
			switch {
			case line == "":
				if len(b) > 0 && len(b[len(b)-1]) > 0 {
					b = append(b, nil)
				}
			case len(b) == 0:
				b = append(b, []string{line})
			default:
				b[len(b)-1] = append(b[len(b)-1], line)
			}
			blocks[section] = b
		case "threads":
			m := summaryThreadRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			name := summaryPlain(m[1], summaryThreadName)
			if name == "" || len(s.Threads) >= summaryThreads || summaryThreadIndex(s.Threads, name) >= 0 {
				continue
			}
			s.Threads = append(s.Threads, RoadmapSummaryThread{Name: name, Text: summaryPlain(m[2], summaryThreadText)})
		case "cards":
			if card == nil {
				continue
			}
			link := summaryLinkRe.FindStringSubmatch(line)
			label := summaryFieldRe.FindStringSubmatch(line)
			switch {
			case line == "":
				field = ""
			case link != nil:
				field = ""
				kind, key := strings.ToLower(link[1]), link[2]
				if summaryKeyRe.MatchString(key) && key != card.key && len(card.links) < summaryLinks && !summaryHasLink(card.links, kind, key) {
					card.links = append(card.links, RoadmapSummaryLink{Kind: kind, Key: key, Why: summaryPlain(link[3], summaryLinkWhy)})
				}
			case label != nil:
				field = strings.ToLower(label[1])
				card.fields[field] = []string{label[2]}
			case field != "":
				card.fields[field] = append(card.fields[field], line)
			case len(card.fields["about"]) == 0:
				field = "about"
				card.fields["about"] = []string{line}
			}
		}
	}
	para := func(name string) []string {
		var out []string
		for _, block := range blocks[name] {
			if p := summaryPlain(strings.Join(block, " "), summaryParagraph); p != "" && len(out) < summaryParagraphs {
				out = append(out, p)
			}
		}
		return out
	}
	s.Picture, s.Done, s.Next = para("picture"), para("done"), para("next")
	for _, c := range cards {
		s.Cards = append(s.Cards, RoadmapSummaryCard{
			Key:    c.key,
			About:  summaryPlain(strings.Join(c.fields["about"], " "), summaryAbout),
			Fit:    summaryPlain(strings.Join(c.fields["fit"], " "), summaryFit),
			Thread: summaryPlain(strings.Join(c.fields["thread"], " "), summaryThreadName),
			Links:  c.links,
		})
	}
	return s
}

// Render writes the summary in the file's format. A paragraph is one line:
// the page joins a paragraph's lines anyway, and a diff of the file then
// shows which paragraph changed.
func (s RoadmapSummary) Render() string {
	var b strings.Builder
	b.WriteString("# Roadmap summary\n\n")
	if s.Updated != "" {
		fmt.Fprintf(&b, "Updated: %s\n\n", s.Updated)
	}
	for _, sec := range []struct {
		title string
		paras []string
	}{{"Big picture", s.Picture}, {"Done recently", s.Done}, {"Next", s.Next}} {
		if len(sec.paras) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s\n\n", sec.title)
		for _, p := range sec.paras {
			b.WriteString(summaryLine(p) + "\n\n")
		}
	}
	if len(s.Threads) > 0 {
		b.WriteString("## Threads\n\n")
		for _, t := range s.Threads {
			fmt.Fprintf(&b, "- %s: %s\n", t.Name, t.Text)
		}
		b.WriteString("\n")
	}
	if len(s.Cards) > 0 {
		b.WriteString("## Cards\n\n")
		for _, c := range s.Cards {
			fmt.Fprintf(&b, "### %s\n", c.Key)
			if c.About != "" {
				fmt.Fprintf(&b, "About: %s\n", c.About)
			}
			if c.Fit != "" {
				fmt.Fprintf(&b, "Fit: %s\n", c.Fit)
			}
			if c.Thread != "" {
				fmt.Fprintf(&b, "Thread: %s\n", c.Thread)
			}
			for _, l := range c.Links {
				if l.Why == "" {
					fmt.Fprintf(&b, "- %s %s\n", l.Kind, l.Key)
					continue
				}
				fmt.Fprintf(&b, "- %s %s: %s\n", l.Kind, l.Key, l.Why)
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// MergeRoadmapSummary lays an update over the summary as it stands. A
// section the update has replaces the old one; a card the update has
// replaces the fields it gives. A new card needs an item on the board, and
// an updated card's link needs an item or a card. The old cards stay as
// they are: a checkout behind its main branch lacks items that the summary
// rightly names.
func MergeRoadmapSummary(old, upd RoadmapSummary, onBoard map[string]bool) RoadmapSummary {
	out := old
	out.Cards = append([]RoadmapSummaryCard(nil), old.Cards...)
	if len(upd.Picture) > 0 {
		out.Picture = upd.Picture
	}
	if len(upd.Done) > 0 {
		out.Done = upd.Done
	}
	if len(upd.Next) > 0 {
		out.Next = upd.Next
	}
	if len(upd.Threads) > 0 {
		out.Threads = append([]RoadmapSummaryThread(nil), upd.Threads...)
		if len(out.Threads) > summaryThreads {
			out.Threads = out.Threads[:summaryThreads]
		}
		// A thread an old card still names stays, or the card loses its place.
		for _, c := range old.Cards {
			if i := summaryThreadIndex(old.Threads, c.Thread); i >= 0 && summaryThreadIndex(out.Threads, c.Thread) < 0 && len(out.Threads) < summaryThreads {
				out.Threads = append(out.Threads, old.Threads[i])
			}
		}
	}
	at := map[string]int{}
	for i, c := range out.Cards {
		at[c.Key] = i
	}
	known := func(key string) bool {
		_, card := at[key]
		return onBoard[key] || card
	}
	for _, c := range upd.Cards {
		var links []RoadmapSummaryLink
		for _, l := range c.Links {
			if l.Key != c.Key && known(l.Key) {
				links = append(links, l)
			}
		}
		c.Links = links
		if i, ok := at[c.Key]; ok {
			was := out.Cards[i]
			if c.About == "" {
				c.About = was.About
			}
			if c.Fit == "" {
				c.Fit = was.Fit
			}
			if c.Thread == "" {
				c.Thread = was.Thread
			}
			if len(c.Links) == 0 {
				c.Links = was.Links
			}
			out.Cards[i] = c
			continue
		}
		if !onBoard[c.Key] || len(out.Cards) >= summaryCards {
			continue
		}
		at[c.Key] = len(out.Cards)
		out.Cards = append(out.Cards, c)
	}
	// A card names its thread as the list writes it; a name the list lacks
	// is dropped, as the page would.
	for i, c := range out.Cards {
		if c.Thread == "" {
			continue
		}
		if j := summaryThreadIndex(out.Threads, c.Thread); j >= 0 {
			out.Cards[i].Thread = out.Threads[j].Name
			continue
		}
		out.Cards[i].Thread = ""
	}
	return out
}

// ReadRoadmapSummary reads root's summary and when it last changed. ok is
// false when there is none. The folder and the file are refused when
// either is a link, and the file when it is not a regular file of at most
// RoadmapSummaryLimit bytes with one name.
func ReadRoadmapSummary(root string) (text string, changed time.Time, ok bool) {
	dir := filepath.Join(root, filepath.Dir(RoadmapSummaryPath))
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", time.Time{}, false
	}
	f, err := os.OpenFile(filepath.Join(root, RoadmapSummaryPath), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", time.Time{}, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > RoadmapSummaryLimit {
		return "", time.Time{}, false
	}
	if st, isStat := fi.Sys().(*syscall.Stat_t); isStat && st.Nlink != 1 {
		return "", time.Time{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, RoadmapSummaryLimit+1))
	if err != nil || len(data) > RoadmapSummaryLimit {
		return "", time.Time{}, false
	}
	return string(data), fi.ModTime(), true
}

// WriteRoadmapSummary writes the summary into root, atomically: a reader
// sees the old file or the new one. A .captaincode that is not a plain
// folder, or a summary that is a link or not a regular file, is refused, so
// a planted link cannot point the write elsewhere.
func WriteRoadmapSummary(root string, s RoadmapSummary) (string, error) {
	dir := filepath.Join(root, filepath.Dir(RoadmapSummaryPath))
	fi, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.Mkdir(dir, 0o755); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	case !fi.IsDir():
		return "", fmt.Errorf("%s is not a folder", dir)
	}
	path := filepath.Join(root, RoadmapSummaryPath)
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	text := s.Render()
	if len(text) > RoadmapSummaryLimit {
		return "", fmt.Errorf("the summary would be %d bytes, over the %d the page reads", len(text), RoadmapSummaryLimit)
	}
	tmp, err := os.CreateTemp(dir, ".roadmap-summary-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // gone already after the rename
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return path, os.Rename(tmp.Name(), path)
}

// RoadmapSummaryDue reports whether the summary in root waits for a
// refresh: every finished runs since it last changed, or since the
// journal began when there is none.
func RoadmapSummaryDue(board RoadmapBoard, every int) bool {
	if every <= 0 || len(board.Items) == 0 {
		return false
	}
	_, changed, _ := ReadRoadmapSummary(board.Root)
	return board.RunsSince(changed) >= every
}

// RoadmapSummaryJob is one refresh: the prompt a model answers, and what
// Apply needs to lay the answer over the file.
type RoadmapSummaryJob struct {
	Root   string
	Repo   string
	Old    RoadmapSummary
	Had    bool      // a summary was there and is updated, not replaced
	Since  time.Time // when it last changed; zero for a first summary
	Scope  []string  // the items the model writes a card for
	Prompt string

	onBoard map[string]bool
}

// PrepareRoadmapSummary gathers the facts of one refresh from the board.
// fresh writes a new summary even when one exists.
func PrepareRoadmapSummary(ctx context.Context, board RoadmapBoard, fresh bool, now time.Time) RoadmapSummaryJob {
	job := RoadmapSummaryJob{Root: board.Root, Repo: board.Repo, onBoard: map[string]bool{}}
	for _, it := range board.Items {
		job.onBoard[it.Key] = true
	}
	if text, changed, ok := ReadRoadmapSummary(board.Root); ok && !fresh {
		job.Old, job.Had, job.Since = ParseRoadmapSummary(text), true, changed
	}
	runs := summaryRunsSince(board, job.Since)
	job.Scope = summaryScope(board, job, runs)
	job.Prompt = summaryPrompt(ctx, board, job, runs, now)
	return job
}

// Apply reads the model's answer and lays it over the summary. A first
// summary needs all three paragraph sections; an update needs one. written
// counts the answer's cards that the file now holds.
func (j RoadmapSummaryJob) Apply(reply string, now time.Time) (out RoadmapSummary, written int, err error) {
	upd := ParseRoadmapSummary(summaryUnfence(reply))
	have := 0
	for _, sec := range [][]string{upd.Picture, upd.Done, upd.Next} {
		if len(sec) > 0 {
			have++
		}
	}
	if have == 0 || !j.Had && have < 3 {
		return RoadmapSummary{}, 0, errors.New("the answer is not a summary: it lacks the Big picture, Done recently or Next section")
	}
	out = MergeRoadmapSummary(j.Old, upd, j.onBoard)
	out.Updated = now.Format("2006-01-02")
	kept := map[string]bool{}
	for _, c := range out.Cards {
		kept[c.Key] = true
	}
	for _, c := range upd.Cards {
		if kept[c.Key] {
			written++
		}
	}
	return out, written, nil
}

// summaryRunsSince is the board's runs after t, newest first.
func summaryRunsSince(board RoadmapBoard, t time.Time) []RoadmapRun {
	var out []RoadmapRun
	for i := len(board.runs) - 1; i >= 0 && len(out) < summaryRuns; i-- {
		if at, err := time.Parse(time.RFC3339, board.runs[i].At); err == nil && at.After(t) {
			out = append(out, board.runs[i])
		}
	}
	return out
}

// summaryScope picks the items the model writes a card for. A first
// summary takes the open items, work in progress first. A refresh takes
// the items that moved or that a run named since the last update, then
// open items that have no card yet.
func summaryScope(board RoadmapBoard, job RoadmapSummaryJob, runs []RoadmapRun) []string {
	named := map[string]bool{}
	for _, r := range runs {
		for _, k := range r.Items {
			named[k] = true
		}
	}
	rank := func(it RoadmapItem) int {
		switch {
		case it.Column == RoadmapOngoing:
			return 0
		case it.Column == RoadmapReview:
			return 1
		case named[it.Key]:
			return 2
		case it.Next:
			return 3
		case it.Column == RoadmapDone:
			return 4
		case it.Proposed:
			return 6
		}
		return 5
	}
	items := append([]RoadmapItem(nil), board.Items...)
	sort.SliceStable(items, func(a, b int) bool { return rank(items[a]) < rank(items[b]) })
	var scope []string
	if !job.Had {
		for _, it := range items {
			if it.Column != RoadmapCompleted && len(scope) < summaryFirstCards {
				scope = append(scope, it.Key)
			}
		}
		return scope
	}
	carded := map[string]bool{}
	for _, c := range job.Old.Cards {
		carded[c.Key] = true
	}
	changed, filled := 0, 0
	for _, it := range items {
		if (named[it.Key] || summaryMovedSince(it, job.Since)) && changed < summaryChangedCards {
			scope = append(scope, it.Key)
			changed++
		}
	}
	for _, it := range items {
		if it.Column != RoadmapCompleted && !carded[it.Key] && !named[it.Key] && !summaryMovedSince(it, job.Since) && filled < summaryFillCards {
			scope = append(scope, it.Key)
			filled++
		}
	}
	return scope
}

func summaryMovedSince(it RoadmapItem, t time.Time) bool {
	for _, m := range it.Moves {
		if at, err := time.Parse(time.RFC3339, m.At); err == nil && at.After(t) {
			return true
		}
	}
	return false
}

// summaryPrompt is the whole of what the model reads. Every fact in it
// comes from the board, the journal or git; the model is told to add none.
func summaryPrompt(ctx context.Context, board RoadmapBoard, job RoadmapSummaryJob, runs []RoadmapRun, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You keep the roadmap summary of the repository %s. A person reads it above the roadmap board, "+
		"to understand what the work is trying to achieve and how far it has got. The board already lists every task: "+
		"the summary explains them, the way a paper's text explains the work it cites.\n\n", board.Repo)
	b.WriteString("Rules:\n" +
		"- Use only the facts below. Do not invent dates, pull request numbers, owners, results or plans.\n" +
		"- Work that is not merged or not marked done is not done. A run that planned or proposed something did not do it.\n" +
		"- Write about goals and outcomes, not tasks. Say what the project is trying to achieve, which series of tasks serves each goal, " +
		"what each step of a series makes possible, and what is still missing. Never walk through the board item by item, " +
		"branch by branch or merge by merge: group work by what it achieves.\n" +
		"- Cite roadmap items like references in a paper: the key in square brackets, for example [M-17], or [M-09, M-10] for several, " +
		"after the claim they support. Cite only keys listed under ITEMS. A citation replaces the task's title: do not paraphrase the title too.\n" +
		"- Cite pull requests as #123. Do not name branches or worktrees; say what the unmerged work is for.\n" +
		"- Write plain English: short sentences, active voice, the same word for the same thing. No marketing words, no filler, no hedging.\n" +
		"- Plain text only inside the sections: no bold, no backticks, no Markdown links, no bullet lists in the paragraphs.\n" +
		"- Expand an internal code name the first time it appears, when the facts say what it means; otherwise cite its card instead of naming it.\n" +
		"- Do not restate the board's column counts or the branch the board reads: the page shows both.\n" +
		"- Do not write about the facts or this task (\"the facts record\", \"no data shows\", \"the local checkout contains\"). Say what happened, or that nothing did.\n" +
		"- A thread's sentence says what it delivers; do not open it with \"This stream\".\n" +
		"- Work under UNMERGED LOCAL WORK is in progress, not done: say what it is for, in Big picture or Next, never in Done recently.\n")
	fmt.Fprintf(&b, "- Today is %s.\n\n", now.Format("2 January 2006"))
	if job.Had {
		b.WriteString("The current summary is below. Rewrite Big picture, Done recently and Next so that they are true today. " +
			"Keep what is still true. Keep the thread names unless a thread ended; add a thread only for a new stream of work.\n\n")
	}
	b.WriteString("Answer with the summary in exactly this format and nothing else:\n\n" +
		"## Big picture\nTwo or three paragraphs. First, what the project is for and the goal of the current phase: the result it must deliver and why it matters. " +
		"Then the series of work that leads to that goal: for each, what it is trying to establish and how far it has got, citing its cards. " +
		"End with what stands between the project and the goal today.\n\n" +
		"## Done recently\nOne or two paragraphs: what the last two or three weeks achieved, grouped by goal: what now works or is settled that was not before, " +
		"with dates, pull request numbers and card citations. Say what each result made possible, not only that it merged. " +
		"Commits on the remote's main branch are landed work, also when this checkout lacks them. " +
		"Call the repository quiet only when no run, no commit and no main-branch commit falls in those weeks.\n\n" +
		"## Next\nOne paragraph: the path to the goal, in order. For each step, what it achieves, why it comes at that point, and what it waits for, " +
		"including the owner's open questions. Cite the cards.\n\n" +
		"## Threads\n- Name: one sentence on what this stream of work delivers.\n(2 to 6 threads; a name has at most 40 characters and no colon.)\n\n" +
		"## Cards\n### KEY\nAbout: what the item is, in one or two sentences.\n" +
		"Fit: the goal of its thread, the step this item is in that series, and what the series cannot do without it.\nThread: one thread name from the list\n" +
		"- needs KEY: why this item waits for that one\n- unlocks KEY: what finishing this item makes possible\n- with KEY: an item with the same goal\n\n")
	if len(job.Scope) > 0 {
		fmt.Fprintf(&b, "Write a card for each of these keys: %s. Link only to keys listed under ITEMS. Give 0 to 4 links per card.\n\n", strings.Join(job.Scope, ", "))
	} else {
		b.WriteString("Write no cards this time: end the answer after the threads.\n\n")
	}

	b.WriteString("FACTS\n\n")
	where := board.Branch
	if where == "" {
		where = "a detached HEAD"
	}
	fmt.Fprintf(&b, "REPOSITORY: %s. The board reads the checkout on %s.\n", board.Repo, where)
	fmt.Fprintf(&b, "BOARD COUNTS: %s\n\n", summaryCounts(board))
	if job.Had {
		fmt.Fprintf(&b, "CURRENT SUMMARY (updated %s):\n", job.Old.Updated)
		top := job.Old
		top.Cards = nil
		for _, c := range job.Old.Cards {
			for _, k := range job.Scope {
				if c.Key == k {
					top.Cards = append(top.Cards, c)
				}
			}
		}
		b.WriteString(top.Render() + "\n")
	}
	if opening := summaryOpeningOf(board); opening != "" {
		fmt.Fprintf(&b, "ROADMAP DOCUMENT OPENING:\n%s\n\n", opening)
	}
	in := map[string]bool{}
	for _, k := range job.Scope {
		in[k] = true
	}
	b.WriteString("ITEMS TO WRITE A CARD FOR (key | column | title | status | in this column since):\n")
	for _, it := range board.Items {
		if in[it.Key] {
			fmt.Fprintf(&b, "- %s | %s | %s | %s | %s\n", it.Key, it.Column, summaryPlain(it.Title, 160),
				summaryPlain(summaryOr(it.Detail, it.Status), 400), summaryDay(it.Since))
		}
	}
	b.WriteString("\nITEMS (the other open items: key | column | title):\n")
	other := 0
	for _, it := range board.Items {
		if !in[it.Key] && it.Column != RoadmapCompleted && other < summaryOtherItems {
			fmt.Fprintf(&b, "- %s | %s | %s\n", it.Key, it.Column, summaryPlain(it.Title, 100))
			other++
		}
	}
	since := "the start of the journal"
	if job.Had {
		since = job.Since.Format("2 January 2006 15:04")
	}
	fmt.Fprintf(&b, "\nRUNS SINCE %s (newest first: date, leg, outcome, task, what it did, items it names):\n", since)
	if len(runs) == 0 {
		b.WriteString("- none\n")
	}
	for _, r := range runs {
		did := summaryOr(r.Did, r.Summary)
		fmt.Fprintf(&b, "- %s | %s | %s | %s | %s | %s\n", summaryDay(r.At), r.Leg, r.Outcome,
			summaryPlain(r.Task, 200), summaryPlain(did, 300), strings.Join(r.Items, ", "))
	}
	fmt.Fprintf(&b, "\nCOMMITS SINCE %s (newest first):\n", since)
	commits := summaryCommits(ctx, board.Root, job.Since)
	if len(commits) == 0 {
		b.WriteString("- none\n")
	}
	for _, c := range commits {
		b.WriteString("- " + c + "\n")
	}
	if ahead := summaryCommitsAhead(ctx, board.Root, job.Since); len(ahead) > 0 {
		b.WriteString("\nCOMMITS ON THE REMOTE'S MAIN BRANCH THAT THIS CHECKOUT LACKS (merged there; the board does not show them yet):\n")
		for _, c := range ahead {
			b.WriteString("- " + c + "\n")
		}
	}
	if wts := summaryWorktreesOf(ctx, board.Root); len(wts) > 0 {
		b.WriteString("\nUNMERGED LOCAL WORK (worktrees of this repository whose branch is not in the remote's main branch, or that hold uncommitted changes; in progress, not landed):\n")
		for _, w := range wts {
			b.WriteString(w)
		}
	}
	if len(board.decisions) > 0 {
		b.WriteString("\nOPEN QUESTIONS FOR THE OWNER:\n")
		for i, d := range board.decisions {
			if i >= summaryDecisions {
				break
			}
			fmt.Fprintf(&b, "- %s: %s\n", summaryPlain(summaryOr(d.Ref, d.ID), 40), summaryPlain(d.Title, 160))
		}
	}
	return b.String()
}

func summaryCounts(board RoadmapBoard) string {
	var parts []string
	for _, c := range RoadmapColumns {
		parts = append(parts, fmt.Sprintf("%s %d", c, board.Counts[c]))
	}
	return strings.Join(parts, ", ")
}

// summaryOpeningOf is the prose of the first roadmap document before its
// first table: where most roadmaps say what the project is for.
func summaryOpeningOf(board RoadmapBoard) string {
	if len(board.Docs) == 0 {
		return ""
	}
	data, _, ok := roadmapReadDoc(board.Root, board.Docs[0].Path)
	if !ok {
		return ""
	}
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "|") {
			break
		}
		kept = append(kept, line)
	}
	return summaryPlain(strings.Join(kept, " "), summaryOpening)
}

// summaryCommits lists the commits on the checkout's HEAD after since, or
// the last ones when since is zero: date, short hash and subject.
func summaryCommits(ctx context.Context, root string, since time.Time) []string {
	args := []string{"log", fmt.Sprintf("-n%d", summaryCommitLines), "--format=%cs %h %s"}
	if !since.IsZero() {
		args = append(args, "--since="+since.Format(time.RFC3339))
	}
	out, err := roadmapGit(ctx, root, nil, args...)
	if err != nil {
		return nil
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = summaryPlain(l, 200); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// summaryCommitsAhead lists what origin's default branch holds and the
// checkout does not, as of the last fetch: a checkout left on an old branch
// would otherwise make a busy repository look quiet.
func summaryCommitsAhead(ctx context.Context, root string, since time.Time) []string {
	if _, err := roadmapGit(ctx, root, nil, "rev-parse", "--verify", "-q", "refs/remotes/origin/HEAD"); err != nil {
		return nil
	}
	args := []string{"log", fmt.Sprintf("-n%d", summaryCommitLines), "--format=%cs %h %s", "refs/remotes/origin/HEAD", "--not", "HEAD"}
	if !since.IsZero() {
		args = append(args, "--since="+since.Format(time.RFC3339))
	}
	out, err := roadmapGit(ctx, root, nil, args...)
	if err != nil {
		return nil
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = summaryPlain(l, 200); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// summaryWorktreesOf describes each worktree of the repository, the main
// checkout included, that holds work the remote's main branch does not:
// commits on its HEAD that are not merged there, or uncommitted changes.
// One entry per worktree: its folder name and branch, then up to
// summaryWorktreeLines commits and changed files. A summary is then the
// main branch plus everything in progress on this machine.
func summaryWorktreesOf(ctx context.Context, root string) []string {
	out, err := roadmapGit(ctx, root, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	base := "refs/remotes/origin/HEAD"
	if _, err := roadmapGit(ctx, root, nil, "rev-parse", "--verify", "-q", base); err != nil {
		base = ""
	}
	type tree struct{ path, branch string }
	var trees []tree
	var cur tree
	for _, l := range strings.Split(string(out)+"\n", "\n") {
		switch {
		case strings.HasPrefix(l, "worktree "):
			cur = tree{path: strings.TrimPrefix(l, "worktree ")}
		case strings.HasPrefix(l, "branch "):
			cur.branch = strings.TrimPrefix(strings.TrimPrefix(l, "branch "), "refs/heads/")
		case l == "prunable" || strings.HasPrefix(l, "prunable "):
			cur.path = ""
		case l == "":
			if cur.path != "" {
				trees = append(trees, cur)
			}
			cur = tree{}
		}
	}
	var entries []string
	for _, t := range trees {
		if len(entries) >= summaryWorktrees {
			break
		}
		var commits []string
		if base != "" {
			if o, err := roadmapGit(ctx, t.path, nil, "log", fmt.Sprintf("-n%d", summaryWorktreeLines), "--format=%cs %h %s", "HEAD", "--not", base); err == nil {
				commits = summaryLines(o)
			}
		}
		var changed []string
		if o, err := roadmapGit(ctx, t.path, nil, "status", "--porcelain=v1"); err == nil {
			changed = summaryLines(o)
		}
		if len(commits) == 0 && len(changed) == 0 {
			continue
		}
		branch := t.branch
		if branch == "" {
			branch = "a detached HEAD"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "- %s on %s: %d unmerged commits, %d changed files\n", summaryPlain(filepath.Base(t.path), 80), summaryPlain(branch, 100), len(commits), len(changed))
		for _, c := range commits {
			b.WriteString("    commit " + c + "\n")
		}
		for i, c := range changed {
			if i >= summaryWorktreeLines {
				fmt.Fprintf(&b, "    and %d more changed files\n", len(changed)-i)
				break
			}
			b.WriteString("    changed " + c + "\n")
		}
		entries = append(entries, b.String())
	}
	return entries
}

// summaryLines splits git output into trimmed, bounded, non-empty lines.
func summaryLines(out []byte) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = summaryPlain(l, 200); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func summaryDay(stamp string) string {
	if t, err := time.Parse(time.RFC3339, stamp); err == nil {
		return t.Format("2006-01-02")
	}
	return "-"
}

func summaryOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// summaryUnfence takes the summary out of a code fence a model put it in:
// the reader skips fenced lines, so a fenced answer would read as empty.
func summaryUnfence(reply string) string {
	t := strings.TrimSpace(reply)
	if !strings.HasPrefix(t, "```") && !strings.HasPrefix(t, "~~~") {
		return t
	}
	lines := strings.Split(t, "\n")
	lines = lines[1:]
	if n := len(lines); n > 0 {
		if last := strings.TrimSpace(lines[n-1]); strings.HasPrefix(last, "```") || strings.HasPrefix(last, "~~~") {
			lines = lines[:n-1]
		}
	}
	return strings.Join(lines, "\n")
}

// summaryPlain is Markdown-light text on one line: a link keeps its words,
// emphasis and code marks go, a control character is a space, and the text
// is cut to limit characters.
func summaryPlain(s string, limit int) string {
	s = summaryMDLinkRe.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = strings.TrimRightFunc(string(r[:limit-1]), unicode.IsSpace) + "…"
	}
	return s
}

// summaryLine keeps a paragraph from reading as something else when the
// file is read back: a heading, a fence or a comment.
func summaryLine(p string) string {
	for {
		t := strings.TrimLeft(p, "#`~ ")
		t = strings.TrimPrefix(t, "<!--")
		if t == p {
			return p
		}
		p = t
	}
}

func summaryThreadIndex(threads []RoadmapSummaryThread, name string) int {
	for i, t := range threads {
		if name != "" && strings.EqualFold(t.Name, name) {
			return i
		}
	}
	return -1
}

func summaryHasLink(links []RoadmapSummaryLink, kind, key string) bool {
	for _, l := range links {
		if l.Kind == kind && l.Key == key {
			return true
		}
	}
	return false
}
