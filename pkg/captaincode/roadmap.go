package captaincode

// The roadmap board (ROADMAP build queue, P8). A repository keeps its plan
// in Markdown: tables whose rows carry an ID, a title and a status cell.
// This file reads those tables into one board with five columns - backlog,
// on-going, done, human review, completed - so that "where are we?" has one
// answer that needs no worker and no model call.
//
// The parser reads two table shapes:
//
//   - a status table: one column is named Status or State;
//   - a lifecycle matrix: columns named Formalized, Specified, Implemented,
//     Tested and Released (or the letters F, S, I, T and R).
//
// A table with an ID column and no status is not guessed at. It is listed
// in Board.Skipped, so the reader knows which plan has no status to show.
//
// Everything here is a pure function over text. Git, the decision register
// and the run journal are joined in roadmap_board.go.

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RoadmapSchema names the JSON that `captain roadmap --json` prints. A
// caller that holds an older binary can look for this string before it
// runs the command: an older binary reads an unknown word as a task.
const RoadmapSchema = "captain.roadmap.v1"

// RoadmapColumn is one of the five columns of the board.
type RoadmapColumn string

const (
	RoadmapBacklog   RoadmapColumn = "backlog"
	RoadmapOngoing   RoadmapColumn = "ongoing"
	RoadmapDone      RoadmapColumn = "done"
	RoadmapReview    RoadmapColumn = "human_review"
	RoadmapCompleted RoadmapColumn = "completed"
)

// RoadmapColumns lists the columns in board order.
var RoadmapColumns = []RoadmapColumn{RoadmapBacklog, RoadmapOngoing, RoadmapDone, RoadmapReview, RoadmapCompleted}

// Label is the column name a person reads.
func (c RoadmapColumn) Label() string {
	switch c {
	case RoadmapBacklog:
		return "Backlog"
	case RoadmapOngoing:
		return "On-going"
	case RoadmapDone:
		return "Done"
	case RoadmapReview:
		return "Human review"
	case RoadmapCompleted:
		return "Completed"
	}
	return string(c)
}

// Limits. A roadmap is a document a person wrote; a file past these sizes
// is not one, and a hostile file must not make the board unbounded.
const (
	RoadmapDocBytes     = 4 << 20 // one document
	roadmapMaxItems     = 2000    // rows kept from one document
	roadmapTitleRunes   = 200
	roadmapStatusRunes  = 120
	roadmapDetailRunes  = 1600
	roadmapRefsPerKind  = 40
	roadmapSectionLines = 400
	roadmapRowJoinLines = 24
)

// RoadmapStage is one cell of a lifecycle matrix row.
type RoadmapStage struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	State string `json:"state"` // done | progress | none | na
}

// RoadmapSection points at the heading that specifies an item.
type RoadmapSection struct {
	Heading string `json:"heading"`
	Line    int    `json:"line"`
}

// RoadmapRefs are the references an item's row and section name. They are
// what a reader follows to see which parts of the repository are involved.
type RoadmapRefs struct {
	Decisions []string `json:"decisions,omitempty"` // dq-… ids
	Commits   []string `json:"commits,omitempty"`   // revisions written in backticks
	Files     []string `json:"files,omitempty"`     // repository paths written in backticks
	Docs      []string `json:"docs,omitempty"`      // Markdown links to other documents
	Depends   []string `json:"depends,omitempty"`   // items this one waits for
	Mentions  []string `json:"mentions,omitempty"`  // other items it names
}

// RoadmapMove is one change of column, read from the document's history.
type RoadmapMove struct {
	At      string        `json:"at"` // RFC 3339
	From    RoadmapColumn `json:"from,omitempty"`
	To      RoadmapColumn `json:"to"`
	Commit  string        `json:"commit,omitempty"` // empty: the change is not committed
	Subject string        `json:"subject,omitempty"`
}

// RoadmapRunRef is a finished run that names the item.
type RoadmapRunRef struct {
	TaskID  string `json:"task_id,omitempty"`
	At      string `json:"at"`
	Leg     string `json:"leg,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Text    string `json:"text,omitempty"`
}

// RoadmapDecision is an open question for the user that names the item.
type RoadmapDecision struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// RoadmapItem is one row of the board.
type RoadmapItem struct {
	// Key is unique on one board: the ID, or a slug of the title for a row
	// that has no ID.
	Key       string            `json:"key"`
	ID        string            `json:"id,omitempty"`
	Title     string            `json:"title"`
	Group     string            `json:"group,omitempty"` // the heading above the table
	Milestone string            `json:"milestone,omitempty"`
	Status    string            `json:"status"`           // the first words of the status cell
	Detail    string            `json:"detail,omitempty"` // the status cell, bounded
	Column    RoadmapColumn     `json:"column"`
	Why       string            `json:"why"` // the rule that chose the column
	Uncertain bool              `json:"uncertain,omitempty"`
	Blocked   string            `json:"blocked,omitempty"`
	Next      bool              `json:"next,omitempty"`     // the document marks it as next
	Proposed  bool              `json:"proposed,omitempty"` // an idea: nobody has agreed to build it
	Stages    []RoadmapStage    `json:"stages,omitempty"`
	Doc       string            `json:"doc"`
	Line      int               `json:"line"`
	Section   *RoadmapSection   `json:"section,omitempty"`
	Refs      RoadmapRefs       `json:"refs"`
	Since     string            `json:"since,omitempty"` // when it entered its column
	Moves     []RoadmapMove     `json:"moves,omitempty"`
	Runs      []RoadmapRunRef   `json:"runs,omitempty"`
	Decisions []RoadmapDecision `json:"decisions,omitempty"`
}

// RoadmapSkipped is a table the parser found and did not read as items.
type RoadmapSkipped struct {
	Doc    string `json:"doc"`
	Line   int    `json:"line"`
	Group  string `json:"group,omitempty"`
	Rows   int    `json:"rows"`
	Reason string `json:"reason"`
}

// RoadmapDoc is the parse of one document.
type RoadmapDoc struct {
	Path    string
	Items   []RoadmapItem
	Skipped []RoadmapSkipped
}

var (
	roadmapHeadingRe   = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	roadmapSeparatorRe = regexp.MustCompile(`^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$`)
	roadmapIDRe        = regexp.MustCompile(`^(?:[A-Za-z]{1,8}[-.]?\d+(?:[.\-]\d+)*[a-z]?|\d+(?:\.\d+)*|[A-Z]{2,8}(?:-[A-Z0-9]+)+)$`)
	roadmapLinkRe      = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]*)\)`)
	roadmapDecisionRe  = regexp.MustCompile(`\bdq-\d{6}-[0-9a-z]+(?:-[0-9a-z]+)*\b`)
	roadmapCodeSpanRe  = regexp.MustCompile("`([^`\n]{1,240})`")
	roadmapCommitRe    = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	roadmapPathRe      = regexp.MustCompile(`^[A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)*/?$`)
	roadmapDocLinkRe   = regexp.MustCompile(`\[[^\]]*\]\(([^)#\s]+\.md)(?:#[^)\s]*)?\)`)
	roadmapSpaceRe     = regexp.MustCompile(`\s+`)
)

// ParseRoadmapDoc reads one Markdown document. path is the repository-relative
// path recorded on each item; the function opens no file.
func ParseRoadmapDoc(path string, data []byte) RoadmapDoc {
	return parseRoadmapDoc(path, data, false)
}

// parseRoadmapDoc with columnsOnly reads keys and columns and nothing else:
// the history replay parses every revision of a document and needs no more.
func parseRoadmapDoc(path string, data []byte, columnsOnly bool) RoadmapDoc {
	doc := RoadmapDoc{Path: path}
	if len(data) > RoadmapDocBytes || !utf8.Valid(data) {
		return doc
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	seen := map[string]int{} // key -> index in doc.Items
	heading := ""
	fence := ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		if m := roadmapHeadingRe.FindStringSubmatch(line); m != nil {
			heading = roadmapPlain(m[2], roadmapTitleRunes)
			continue
		}
		if !strings.HasPrefix(trimmed, "|") || i+1 >= len(lines) || !roadmapSeparatorRe.MatchString(lines[i+1]) {
			continue
		}
		header := roadmapSplitRow(line)
		headerLine := i + 1
		rows, end := roadmapTableRows(lines, i+2)
		i = end - 1
		shape := roadmapTableShape(header, rows)
		if shape.skip != "" {
			if shape.report && len(rows) > 0 {
				doc.Skipped = append(doc.Skipped, RoadmapSkipped{Doc: path, Line: headerLine, Group: heading, Rows: len(rows), Reason: shape.skip})
			}
			continue
		}
		for _, row := range rows {
			if len(doc.Items) >= roadmapMaxItems {
				break
			}
			item, ok := roadmapItemFromRow(shape, row, columnsOnly)
			if !ok {
				continue
			}
			item.Doc, item.Group = path, heading
			if at, dup := seen[item.Key]; dup {
				// The same ID in a second table: a status table decides the
				// column; a lifecycle matrix adds its stages.
				roadmapMergeRow(&doc.Items[at], item)
				continue
			}
			seen[item.Key] = len(doc.Items)
			doc.Items = append(doc.Items, item)
		}
	}
	if columnsOnly {
		return doc
	}
	roadmapAttachSections(doc.Items, lines, roadmapHeadings(lines))
	roadmapLinkItems(doc.Items)
	return doc
}

type roadmapHeading struct {
	level int
	text  string
	line  int // 1-based
}

func roadmapHeadings(lines []string) []roadmapHeading {
	var out []roadmapHeading
	fence := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		if m := roadmapHeadingRe.FindStringSubmatch(line); m != nil {
			out = append(out, roadmapHeading{level: len(m[1]), text: roadmapPlain(m[2], roadmapTitleRunes), line: i + 1})
		}
	}
	return out
}

// roadmapRow is one table row with the line it starts on.
type roadmapRow struct {
	cells []string
	line  int
}

// roadmapTableRows reads the rows from lines[start:]. A cell may hold a
// hard line break: a row that does not end with a pipe continues on the
// next lines until one does.
func roadmapTableRows(lines []string, start int) ([]roadmapRow, int) {
	var rows []roadmapRow
	i := start
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "|") {
			break
		}
		text, first := trimmed, i
		for joined := 0; !strings.HasSuffix(text, "|") && i+1 < len(lines) && joined < roadmapRowJoinLines; joined++ {
			next := strings.TrimSpace(lines[i+1])
			if next == "" || strings.HasPrefix(next, "|") || strings.HasPrefix(next, "#") {
				break
			}
			text += " " + next
			i++
		}
		rows = append(rows, roadmapRow{cells: roadmapSplitRow(text), line: first + 1})
		i++
	}
	return rows, i
}

// roadmapSplitRow splits one row into cells. A pipe inside a code span or
// after a backslash does not split: a status cell often quotes a command
// such as `create|verify|install`.
func roadmapSplitRow(line string) []string {
	cells, balanced := roadmapSplit(line, true)
	if !balanced {
		cells, _ = roadmapSplit(line, false)
	}
	return cells
}

func roadmapSplit(line string, codeSpans bool) ([]string, bool) {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var b strings.Builder
	inCode := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && s[i+1] == '|':
			b.WriteByte('|')
			i++
		case c == '`' && codeSpans:
			inCode = !inCode
			b.WriteByte(c)
		case c == '|' && !inCode:
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	cells = append(cells, strings.TrimSpace(b.String()))
	return cells, !inCode
}

// roadmapShape says which column of a table holds what.
type roadmapShape struct {
	id, title, status, milestone, deps int
	stages                             []int
	stageNames                         []string
	width                              int
	skip                               string
	report                             bool // a skipped table worth naming to the reader
}

var roadmapStageNames = map[string]string{
	"formalized": "formalized", "formalised": "formalized", "f": "formalized",
	"specified": "specified", "s": "specified",
	"implemented": "implemented", "i": "implemented",
	"tested": "tested", "t": "tested",
	"released": "released", "r": "released",
}

var roadmapTitleHeads = []string{
	"item", "title", "next result", "result", "outcome", "outcome and owner", "work package", "deliverable",
	"name", "description", "goal", "key output", "release outcome", "item and next action", "scope", "task", "what",
}

// roadmapIDHeads are the headings of a column that numbers a plan's rows.
var roadmapIDHeads = map[string]bool{
	"id": true, "#": true, "key": true, "ref": true, "step": true, "item": true, "order": true,
	"milestone": true, "phase": true, "work item": true, "workstream": true, "work package": true,
}

func roadmapTableShape(header []string, rows []roadmapRow) roadmapShape {
	shape := roadmapShape{id: -1, title: -1, status: -1, milestone: -1, deps: -1, width: len(header)}
	heads := make([]string, len(header))
	for i, h := range header {
		heads[i] = strings.ToLower(roadmapPlain(h, 80))
	}
	letters := 0
	for _, h := range heads {
		if len(h) == 1 && roadmapStageNames[h] != "" {
			letters++
		}
	}
	for i, h := range heads {
		name := roadmapStageNames[h]
		if name == "" || (len(h) == 1 && letters < 4) {
			continue
		}
		shape.stages = append(shape.stages, i)
		shape.stageNames = append(shape.stageNames, name)
	}
	if len(shape.stages) < 3 {
		shape.stages, shape.stageNames = nil, nil
	}
	for i, h := range heads {
		switch {
		case shape.status < 0 && roadmapStatusHead(h):
			shape.status = i
		case shape.id < 0 && (h == "id" || h == "#" || h == "key" || h == "ref"):
			shape.id = i
		case shape.milestone < 0 && (h == "milestone" || h == "phase" || h == "release"):
			shape.milestone = i
		case shape.deps < 0 && (h == "dependencies" || h == "depends on" || h == "dependency" || h == "after"):
			shape.deps = i
		}
	}
	if shape.status < 0 && len(shape.stages) == 0 {
		shape.skip = "no status column"
		// Name the table only when its first column is headed as an ID and
		// reads as a list of IDs: that is a plan without a status, not a
		// table of measurements.
		shape.report = len(heads) > 0 && roadmapIDHeads[heads[0]] && roadmapIDColumn(rows, 0)
		return shape
	}
	taken := func(i int) bool {
		if i == shape.status || i == shape.id || i == shape.deps {
			return true
		}
		for _, s := range shape.stages {
			if s == i {
				return true
			}
		}
		return false
	}
	if shape.id < 0 && !taken(0) && roadmapIDColumn(rows, 0) {
		// "Step", "Milestone", "Order": the first column is the ID when its
		// cells read as IDs.
		shape.id = 0
		if shape.milestone == 0 {
			shape.milestone = -1
		}
	}
	for _, want := range roadmapTitleHeads {
		for i, h := range heads {
			if h == want && !taken(i) && i != shape.milestone {
				shape.title = i
				break
			}
		}
		if shape.title >= 0 {
			break
		}
	}
	if shape.title < 0 {
		for i := range heads {
			if !taken(i) && i != shape.milestone {
				shape.title = i
				break
			}
		}
	}
	if shape.title < 0 && shape.milestone >= 0 {
		// "Milestone | Status": the milestone is the only name the row has.
		shape.title, shape.milestone = shape.milestone, -1
	}
	if shape.title < 0 && shape.id < 0 {
		shape.skip = "no title column"
	}
	return shape
}

func roadmapStatusHead(h string) bool {
	switch h {
	case "status", "state", "current state", "current status", "progress":
		return true
	}
	return strings.HasPrefix(h, "status ") || strings.HasPrefix(h, "state ")
}

// roadmapIDColumn reports whether most cells of one column read as IDs.
func roadmapIDColumn(rows []roadmapRow, col int) bool {
	total, ids := 0, 0
	for _, row := range rows {
		if col >= len(row.cells) {
			continue
		}
		cell := roadmapPlain(row.cells[col], 40)
		if cell == "" {
			continue
		}
		total++
		if roadmapIDRe.MatchString(cell) {
			ids++
		}
	}
	return total > 0 && ids*5 >= total*3
}

func roadmapItemFromRow(shape roadmapShape, row roadmapRow, columnsOnly bool) (RoadmapItem, bool) {
	cells := row.cells
	if len(cells) > shape.width && shape.width > 0 {
		// More cells than headings: an unescaped pipe in the last cell.
		last := strings.Join(cells[shape.width-1:], " | ")
		cells = append(append([]string{}, cells[:shape.width-1]...), last)
	}
	cell := func(i int) string {
		if i < 0 || i >= len(cells) {
			return ""
		}
		return cells[i]
	}
	item := RoadmapItem{Line: row.line}
	item.ID = roadmapPlain(cell(shape.id), 40)
	item.Title = roadmapPlain(cell(shape.title), roadmapTitleRunes)
	if item.ID != "" && !roadmapIDRe.MatchString(item.ID) {
		// The ID column holds a name in this row: keep it as the title.
		if item.Title == "" {
			item.Title = item.ID
		} else {
			item.Title = item.ID + ": " + item.Title
		}
		item.ID = ""
	}
	if item.Title == "" {
		item.Title = item.ID
	}
	if item.Title == "" {
		return item, false
	}
	item.Key = item.ID
	if item.Key == "" {
		item.Key = roadmapSlug(item.Title)
	}
	if item.Key == "" {
		return item, false
	}
	item.Milestone = roadmapPlain(cell(shape.milestone), 80)
	raw := cell(shape.status)
	for i, col := range shape.stages {
		value := roadmapPlain(cell(col), 160)
		item.Stages = append(item.Stages, RoadmapStage{Name: shape.stageNames[i], Value: value, State: roadmapStageState(value)})
	}
	if !columnsOnly {
		refText := raw + " " + cell(shape.deps) + " " + cell(shape.title)
		for _, s := range shape.stages {
			refText += " " + cell(s)
		}
		item.Refs = roadmapRefsFrom(refText)
	}
	if shape.status >= 0 {
		plain := roadmapPlain(raw, roadmapDetailRunes)
		item.Detail = plain
		item.Status = roadmapLead(plain)
		verdict := ClassifyRoadmapStatus(plain)
		item.Column, item.Why, item.Uncertain, item.Blocked, item.Next, item.Proposed = verdict.Column, verdict.Why, verdict.Uncertain, verdict.Blocked, verdict.Next, verdict.Proposed
	} else {
		item.Column, item.Why = roadmapStagesColumn(item.Stages)
		item.Status = roadmapStagesStatus(item.Stages)
	}
	if deps := roadmapPlain(cell(shape.deps), 200); deps != "" && !strings.EqualFold(deps, "none") {
		item.Refs.Depends = roadmapUnique(append(item.Refs.Depends, roadmapIDsIn(deps)...))
	}
	return item, true
}

// roadmapMergeRow joins a second row with the same key into the first.
func roadmapMergeRow(have *RoadmapItem, more RoadmapItem) {
	if len(have.Stages) == 0 && len(more.Stages) > 0 {
		have.Stages = more.Stages
	}
	if have.Detail == "" && more.Detail != "" {
		// The first row was a lifecycle matrix: the status table decides.
		have.Detail, have.Status = more.Detail, more.Status
		have.Column, have.Why, have.Uncertain, have.Blocked, have.Next, have.Proposed = more.Column, more.Why, more.Uncertain, more.Blocked, more.Next, more.Proposed
		have.Line, have.Group = more.Line, more.Group
		if more.Title != "" && more.Title != more.ID {
			have.Title = more.Title
		}
		if more.Milestone != "" {
			have.Milestone = more.Milestone
		}
	}
	have.Refs = roadmapMergeRefs(have.Refs, more.Refs)
}

// RoadmapVerdict is where one status text puts an item, and why.
type RoadmapVerdict struct {
	Column    RoadmapColumn
	Why       string
	Uncertain bool
	Blocked   string
	Next      bool
	Proposed  bool
}

var (
	roadmapReviewRe = regexp.MustCompile(`^(?:needs (?:you|the user|the owner|owner|a decision|decision|review|approval|sign-?off)|owner (?:decision|approval|review)|awaiting (?:your|the owner|owner|user|review|approval|decision|sign-?off|acceptance)|waiting (?:on|for) (?:you|the owner|the user|owner|review|approval|a decision|decision|acceptance)|for (?:your )?review|in review|under review|human review|review requested|decision needed|decision open|open decision|pending (?:approval|review|decision|acceptance|sign-?off))\b`)
	roadmapOwnerRe  = regexp.MustCompile(`\b(?:you|owner|user|approval|sign-?off|decision|review)\b`)
	roadmapDoneRe   = regexp.MustCompile(`^(?:done|complete|completed|closed|merged|released|shipped|landed|accepted|delivered|finished|fixed|resolved|yes)(?:$|[^a-z0-9_])`)
	roadmapOwedRe   = regexp.MustCompile(`\b(?:not (?:yet )?released|release pending|awaiting release|evidence (?:is )?owed|acceptance (?:is )?owed|pending acceptance|not (?:yet )?accepted|not (?:yet )?landed|not (?:yet )?merged)\b`)
	roadmapBuiltRe  = regexp.MustCompile(`^(?:implemented|built|code done|code complete|code-complete|coded|ready|prototyped|drafted|written)(?:$|[^a-z0-9_])`)
	roadmapActiveRe = regexp.MustCompile(`^(?:in progress|in-progress|in_progress|ongoing|on-going|started|wip|underway|active|partial|partly|partially|running|in flight|being built|steps? \d|phase \d|stage \d|\d+\s*/\s*\d+|\d+\s*%)`)
	roadmapLaterRe  = regexp.MustCompile(`^(?:proposed|planned|plan|not started|not_started|not-started|todo|to do|to-do|open|pending|deferred|later|last|next|backlog|queued|idea|future|tbd|none|no|after)(?:$|[^a-z0-9_])`)
	roadmapSpecRe   = regexp.MustCompile(`^(?:specified|designed|scoped|draft|defined|recorded|spec)(?:$|[^a-z0-9_])`)
	roadmapIdeaRe   = regexp.MustCompile(`^(?:proposed|idea|deferred|later|future|tbd)(?:$|[^a-z0-9_])`)
	roadmapBlockRe  = regexp.MustCompile(`^blocked(?:\s+(?:on|by))?\s*[:\-–—,]?\s*`)
	// roadmapBlockOpenRe is roadmapBlockRe for text in any case.
	roadmapBlockOpenRe = regexp.MustCompile(`(?i)^blocked(?:\s+(?:on|by))?\s*[:\-–—,]?\s*`)
	roadmapNeedsRe     = regexp.MustCompile(`\bneeds you\b`)
)

// ClassifyRoadmapStatus maps the text of a status cell to a column. The
// rules read the first words: a status cell opens with its state and then
// gives the evidence. Order matters: a human gate wins over the rest.
func ClassifyRoadmapStatus(status string) RoadmapVerdict {
	// plain keeps the case of the text; lead is its lower-case copy for the
	// rules. An offset found in one is never used on the other: lower case
	// can change the length of a string.
	plain, mark := roadmapStripMark(strings.TrimSpace(status))
	lead := strings.ToLower(plain)
	if r := []rune(lead); len(r) > 240 {
		lead = string(r[:240])
	}
	switch {
	case lead == "" && mark != "":
		return roadmapMarkVerdict(mark)
	case lead == "":
		return RoadmapVerdict{Column: RoadmapBacklog, Why: "the status cell is empty"}
	case roadmapReviewRe.MatchString(lead):
		return RoadmapVerdict{Column: RoadmapReview, Why: "the status says it waits for a person"}
	case roadmapBlockRe.MatchString(lead):
		reason := roadmapSentence(roadmapBlockOpenRe.ReplaceAllString(plain, ""))
		if reason == "" {
			reason = "no reason given"
		}
		if roadmapOwnerRe.MatchString(strings.ToLower(reason)) {
			return RoadmapVerdict{Column: RoadmapReview, Why: "blocked on a person", Blocked: reason}
		}
		return RoadmapVerdict{Column: RoadmapBacklog, Why: "the status says blocked", Blocked: reason}
	case roadmapDoneRe.MatchString(lead):
		if roadmapNeedsRe.MatchString(lead) {
			return RoadmapVerdict{Column: RoadmapReview, Why: "done, and the status says it needs you"}
		}
		if roadmapOwedRe.MatchString(lead) {
			return RoadmapVerdict{Column: RoadmapDone, Why: "done, with a release or acceptance still owed"}
		}
		return RoadmapVerdict{Column: RoadmapCompleted, Why: "the status opens with a closed state"}
	case roadmapBuiltRe.MatchString(lead):
		return RoadmapVerdict{Column: RoadmapDone, Why: "built, not yet released or accepted"}
	case roadmapActiveRe.MatchString(lead):
		return RoadmapVerdict{Column: RoadmapOngoing, Why: "the status says work is in progress"}
	case roadmapLaterRe.MatchString(lead):
		if roadmapIdeaRe.MatchString(lead) {
			return RoadmapVerdict{Column: RoadmapBacklog, Why: "the status says proposed or deferred: nobody has agreed to build it", Proposed: true}
		}
		return RoadmapVerdict{Column: RoadmapBacklog, Why: "the status says planned or not started", Next: strings.HasPrefix(lead, "next")}
	case roadmapSpecRe.MatchString(lead):
		return RoadmapVerdict{Column: RoadmapBacklog, Why: "specified or designed: building has not started"}
	case mark != "":
		// No state word, and the cell opens with a status mark.
		return roadmapMarkVerdict(mark)
	}
	// No opening state word. Look inside the first sentence.
	first := strings.ToLower(roadmapSentence(status))
	switch {
	case roadmapNeedsRe.MatchString(first) || strings.Contains(first, "awaiting approval") || strings.Contains(first, "waiting for approval"):
		return RoadmapVerdict{Column: RoadmapReview, Why: "the first sentence says it waits for a person", Uncertain: true}
	case strings.Contains(first, "in progress"):
		return RoadmapVerdict{Column: RoadmapOngoing, Why: "the first sentence says in progress", Uncertain: true}
	case strings.Contains(first, "implemented") || strings.Contains(first, "built"):
		return RoadmapVerdict{Column: RoadmapDone, Why: "the first sentence says implemented", Uncertain: true}
	}
	return RoadmapVerdict{Column: RoadmapBacklog, Why: "no state word in the status", Uncertain: true}
}

// roadmapMarks are the status marks a cell may open with, and what each
// one says when no state word follows it.
var roadmapMarks = map[rune]string{
	'✅': "done", '☑': "done", '✔': "done", '✓': "done", '🟢': "done",
	'🟡': "active", '🚧': "active", '🔄': "active", '🟠': "active",
	'🔴': "none", '⬜': "none", '🔲': "none", '⏳': "none", '📋': "none", '⚪': "none",
	'🔒': "blocked", '⛔': "blocked", '🚫': "blocked",
}

// roadmapStripMark removes the marks and punctuation a status opens with
// and returns the first status mark among them.
func roadmapStripMark(lead string) (string, string) {
	mark := ""
	for i, r := range lead {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return lead[i:], mark
		}
		if m := roadmapMarks[r]; m != "" && mark == "" {
			mark = m
		}
	}
	return "", mark
}

func roadmapMarkVerdict(mark string) RoadmapVerdict {
	switch mark {
	case "done":
		return RoadmapVerdict{Column: RoadmapCompleted, Why: "the status opens with a done mark"}
	case "active":
		return RoadmapVerdict{Column: RoadmapOngoing, Why: "the status opens with an in-progress mark"}
	case "blocked":
		return RoadmapVerdict{Column: RoadmapBacklog, Why: "the status opens with a blocked mark", Blocked: "marked as gated"}
	}
	return RoadmapVerdict{Column: RoadmapBacklog, Why: "the status opens with a not-started mark"}
}

func roadmapStageState(value string) string {
	v, mark := roadmapStripMark(strings.ToLower(strings.TrimSpace(value)))
	if v == "" {
		switch mark {
		case "done":
			return "done"
		case "active":
			return "progress"
		}
		return "none"
	}
	switch {
	case v == "n" || v == "no" || strings.HasPrefix(v, "not_started") || strings.HasPrefix(v, "not started") || v == "todo" || v == "pending" || v == "planned":
		return "none"
	case v == "x" || v == "n/a" || v == "na" || strings.HasPrefix(v, "not_applicable") || strings.HasPrefix(v, "not applicable"):
		return "na"
	case v == "d" || v == "y" || v == "yes" || roadmapDoneRe.MatchString(v) || strings.HasPrefix(v, "passed"):
		return "done"
	}
	return "progress"
}

// roadmapStagesColumn places a lifecycle row. Released (or every stage) done
// is completed; implemented done is done; any movement is on-going.
func roadmapStagesColumn(stages []RoadmapStage) (RoadmapColumn, string) {
	state := map[string]string{}
	applicable, done, moving := 0, 0, 0
	for _, s := range stages {
		state[s.Name] = s.State
		if s.State == "na" {
			continue
		}
		applicable++
		switch s.State {
		case "done":
			done++
		case "progress":
			moving++
		}
	}
	switch {
	case applicable > 0 && done == applicable:
		return RoadmapCompleted, "every lifecycle stage is done"
	case state["released"] == "done":
		return RoadmapCompleted, "the released stage is done"
	case state["implemented"] == "done":
		return RoadmapDone, "implemented, with later stages open"
	case done+moving > 0:
		return RoadmapOngoing, "some lifecycle stages have started"
	}
	return RoadmapBacklog, "no lifecycle stage has started"
}

func roadmapStagesStatus(stages []RoadmapStage) string {
	var parts []string
	for _, s := range stages {
		if s.State == "na" {
			continue
		}
		word := map[string]string{"done": "done", "progress": "started", "none": "not started"}[s.State]
		parts = append(parts, s.Name+" "+word)
	}
	return strings.Join(parts, ", ")
}

// roadmapAttachSections finds, for each item with an ID, the heading that
// opens with that ID ("#### BB3. Authenticated rule snapshots") and reads
// the references its section names.
func roadmapAttachSections(items []RoadmapItem, lines []string, headings []roadmapHeading) {
	if len(headings) == 0 {
		return
	}
	byID := map[string]int{}
	for i, h := range headings {
		token := roadmapHeadingID(h.text)
		if token == "" {
			continue
		}
		if _, ok := byID[token]; !ok {
			byID[token] = i
		}
	}
	for n := range items {
		id := items[n].ID
		if id == "" {
			continue
		}
		at, ok := byID[strings.ToLower(id)]
		if !ok {
			continue
		}
		h := headings[at]
		items[n].Section = &RoadmapSection{Heading: h.text, Line: h.line}
		end := len(lines)
		for _, next := range headings[at+1:] {
			if next.level <= h.level {
				end = next.line - 1
				break
			}
		}
		if end-h.line > roadmapSectionLines {
			end = h.line + roadmapSectionLines
		}
		items[n].Refs = roadmapMergeRefs(items[n].Refs, roadmapRefsFrom(strings.Join(lines[h.line:end], "\n")))
	}
}

// roadmapHeadingLabels are the words a plan puts before a number in a
// heading: "### Step 5 - Pinned bundle" specifies the row whose ID is 5.
var roadmapHeadingLabels = map[string]bool{
	"step": true, "phase": true, "milestone": true, "stage": true, "item": true,
	"task": true, "epic": true, "workstream": true, "track": true, "part": true,
}

// roadmapHeadingID is the ID a heading opens with, lower case, or "". A
// label word before the ID ("Step 5", "Phase 2:") is skipped.
func roadmapHeadingID(text string) string {
	fields := strings.Fields(text)
	if len(fields) >= 2 && roadmapHeadingLabels[strings.ToLower(fields[0])] {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return ""
	}
	token := strings.TrimRight(fields[0], ".:)—–-")
	if !roadmapIDRe.MatchString(token) || !strings.ContainsAny(token, "0123456789") {
		return ""
	}
	return strings.ToLower(token)
}

// roadmapAfterNumRe reads "after step 7" and "after steps 8 and 10" in a
// status. A plan whose IDs are numbers names what a step waits for this
// way; the label word keeps a date ("after 14 November") out.
var (
	roadmapAfterNumRe = regexp.MustCompile(`(?i)\b(?:after|blocked on|blocked by|depends on|requires|waits for|gated on|behind)\s+(?:the\s+)?(?:steps?|phases?|items?|milestones?|stages?|tasks?)\s+(\d+(?:\.\d+)*(?:\s*(?:,\s*and|,|and|&)\s*\d+(?:\.\d+)*)*)`)
	roadmapNumberRe   = regexp.MustCompile(`\d+(?:\.\d+)*`)
)

// roadmapLinkItems fills Depends and Mentions from the IDs each status names.
func roadmapLinkItems(items []RoadmapItem) {
	known := map[string]bool{}
	for _, it := range items {
		if it.ID != "" {
			known[it.ID] = true
		}
	}
	for n := range items {
		it := &items[n]
		depends := map[string]bool{}
		for _, d := range it.Refs.Depends {
			if known[d] && d != it.ID {
				depends[d] = true
			}
		}
		for _, m := range roadmapAfterNumRe.FindAllStringSubmatch(it.Detail, 8) {
			for _, id := range roadmapNumberRe.FindAllString(m[1], 16) {
				if known[id] && id != it.ID {
					depends[id] = true
				}
			}
		}
		lower := strings.ToLower(it.Detail)
		var mentions []string
		for _, id := range roadmapIDsIn(it.Detail) {
			if !known[id] || id == it.ID || depends[id] {
				continue
			}
			at := strings.Index(lower, strings.ToLower(id))
			before := ""
			if at > 0 {
				from := at - 28
				if from < 0 {
					from = 0
				}
				before = lower[from:at]
			}
			if strings.Contains(before, "after") || strings.Contains(before, "blocked") || strings.Contains(before, "depends on") || strings.Contains(before, "requires") || strings.Contains(before, "gated on") || strings.Contains(before, "waits for") || strings.Contains(before, "behind") {
				depends[id] = true
			} else {
				mentions = append(mentions, id)
			}
		}
		it.Refs.Depends = it.Refs.Depends[:0]
		for id := range depends {
			it.Refs.Depends = append(it.Refs.Depends, id)
		}
		sort.Strings(it.Refs.Depends)
		it.Refs.Mentions = roadmapCap(roadmapUnique(mentions))
		if len(it.Refs.Depends) == 0 {
			it.Refs.Depends = nil
		}
	}
}

// roadmapIDWord matches one ID-shaped word inside running text: letters,
// then digits, with dotted or dashed parts ("BB5", "M3.2", "GAL-250").
const roadmapIDWord = "[A-Za-z]" + "{1,8}" + `[-.]?\d+(?:[.\-]\d+)*[a-z]?`

var roadmapIDWordRe = regexp.MustCompile(roadmapIDWord)

// roadmapIDsIn lists the ID-shaped words in text, in order, once each.
func roadmapIDsIn(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, loc := range roadmapIDWordRe.FindAllStringIndex(text, 200) {
		if loc[0] > 0 && roadmapWordByte(text[loc[0]-1]) {
			continue
		}
		if loc[1] < len(text) && roadmapWordByte(text[loc[1]]) {
			continue
		}
		id := text[loc[0]:loc[1]]
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func roadmapWordByte(b byte) bool {
	return b == '_' || b == '-' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// roadmapRefsFrom reads the references one stretch of Markdown names.
// Commits and files are candidates: the board checks them against git.
func roadmapRefsFrom(text string) RoadmapRefs {
	var refs RoadmapRefs
	refs.Decisions = roadmapCap(roadmapUnique(roadmapDecisionRe.FindAllString(text, 200)))
	for _, m := range roadmapCodeSpanRe.FindAllStringSubmatch(text, 400) {
		span := strings.TrimSpace(m[1])
		switch {
		case roadmapCommitRe.MatchString(span) && strings.ContainsAny(span, "abcdef") && strings.ContainsAny(span, "0123456789"):
			refs.Commits = append(refs.Commits, span)
		case roadmapPathLike(span):
			refs.Files = append(refs.Files, strings.TrimSuffix(span, "/"))
		}
	}
	for _, m := range roadmapDocLinkRe.FindAllStringSubmatch(text, 200) {
		if !strings.Contains(m[1], "://") {
			refs.Docs = append(refs.Docs, m[1])
		}
	}
	refs.Commits = roadmapCap(roadmapUnique(refs.Commits))
	refs.Files = roadmapCap(roadmapUnique(refs.Files))
	refs.Docs = roadmapCap(roadmapUnique(refs.Docs))
	return refs
}

// roadmapPathLike reports whether a code span reads as a repository path:
// it has a directory or a file extension, and no part that leaves the tree.
func roadmapPathLike(span string) bool {
	if len(span) > 200 || !roadmapPathRe.MatchString(span) || strings.HasPrefix(span, "-") {
		return false
	}
	for _, part := range strings.Split(strings.TrimSuffix(span, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	if strings.Contains(span, "/") {
		return true
	}
	dot := strings.LastIndex(span, ".")
	if dot <= 0 || dot == len(span)-1 {
		return false
	}
	ext := span[dot+1:]
	if len(ext) > 5 {
		return false
	}
	for _, r := range ext {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func roadmapMergeRefs(a, b RoadmapRefs) RoadmapRefs {
	return RoadmapRefs{
		Decisions: roadmapCap(roadmapUnique(append(a.Decisions, b.Decisions...))),
		Commits:   roadmapCap(roadmapUnique(append(a.Commits, b.Commits...))),
		Files:     roadmapCap(roadmapUnique(append(a.Files, b.Files...))),
		Docs:      roadmapCap(roadmapUnique(append(a.Docs, b.Docs...))),
		Depends:   roadmapCap(roadmapUnique(append(a.Depends, b.Depends...))),
		Mentions:  roadmapCap(roadmapUnique(append(a.Mentions, b.Mentions...))),
	}
}

func roadmapUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func roadmapCap(in []string) []string {
	if len(in) > roadmapRefsPerKind {
		return in[:roadmapRefsPerKind]
	}
	return in
}

// roadmapPlain strips the Markdown marks a table cell carries and bounds
// the result. A link keeps its text; a code span keeps its content.
func roadmapPlain(cell string, limit int) string {
	s := roadmapLinkRe.ReplaceAllString(cell, "$1")
	s = strings.NewReplacer("**", "", "__", "", "`", "", "<br>", " ", "<br/>", " ").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(roadmapSpaceRe.ReplaceAllString(s, " "))
	return roadmapClip(s, limit)
}

func roadmapClip(s string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(s) <= limit {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:limit-1])) + "…"
}

// roadmapLead is the state a status cell opens with: the words before the
// first bracket, colon, full stop or semicolon.
func roadmapLead(status string) string {
	cut := len(status)
	for _, sep := range []string{" (", ": ", ". ", "; ", " - ", " – ", " — "} {
		if i := strings.Index(status, sep); i > 0 && i < cut {
			cut = i
		}
	}
	lead := strings.TrimRight(strings.TrimSpace(status[:cut]), ".:;,")
	return roadmapClip(lead, roadmapStatusRunes)
}

// roadmapSentence is the first sentence of a text, bounded.
func roadmapSentence(text string) string {
	text = strings.TrimSpace(text)
	cut := len(text)
	for _, sep := range []string{". ", "; ", " ("} {
		if i := strings.Index(text, sep); i > 0 && i < cut {
			cut = i
		}
	}
	return roadmapClip(strings.TrimRight(strings.TrimSpace(text[:cut]), ".:;,"), 160)
}

// roadmapSlug makes a key from a title for a row that has no ID.
func roadmapSlug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.TrimRight(b.String(), "-")
}
