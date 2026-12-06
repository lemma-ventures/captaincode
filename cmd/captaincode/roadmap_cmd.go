package main

// `captain roadmap` - the repository's roadmap as a board, and the brief of
// the last runs (ROADMAP build queue, P8). It reads the roadmap documents,
// their git history, the decision register and the run journal. It starts
// no worker, calls no model and needs no brain, so "where are we?" has an
// answer in under a second.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// isRoadmapWord reports whether the first argument asks for the roadmap.
// It is checked before the ledger loads: the command reads no ledger, and a
// word the switch does not know becomes a task for a worker.
func isRoadmapWord(s string) bool { return s == "roadmap" }

const roadmapUsage = `usage: captain roadmap [--cwd DIR] [--runs N] [--json] [--brief] [--all] [--item ID] [--save] [--summary [--fresh]]

  (no flag)   the board in five columns, then the brief of the last runs
  --brief     the brief only
  --item ID   one item: status, why it is in its column, history, references
  --all       list every completed item (the board shows the last 5)
  --runs N    runs the brief covers (default 10)
  --json      the whole board as JSON (schema ` + captaincode.RoadmapSchema + `)
  --save      also add the brief to ~/.captaincode/briefs
  --cwd DIR   the repository to read (default: this folder)
  --summary   ask the running brain to write .captaincode/roadmap-summary.md
              now: one model call, the file updated in the checkout
  --fresh     with --summary: write the summary anew, not as an update

Without --summary the command reads files. It starts no worker and calls
no model. The brain refreshes the summary by itself after every
CAPTAIN_SUMMARY_EVERY finished runs (default 10, 0 turns it off).`

func cmdRoadmap(args []string) {
	if err := runRoadmap(args, os.Stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "captain roadmap:", err)
		os.Exit(1)
	}
}

func runRoadmap(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("roadmap", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	cwd := flags.String("cwd", "", "repository to read")
	runs := flags.Int("runs", captaincode.RoadmapBriefRuns, "runs the brief covers")
	asJSON := flags.Bool("json", false, "print JSON")
	briefOnly := flags.Bool("brief", false, "print the brief only")
	all := flags.Bool("all", false, "list every completed item")
	item := flags.String("item", "", "show one item")
	save := flags.Bool("save", false, "save the brief")
	summary := flags.Bool("summary", false, "ask the brain to write the roadmap summary")
	fresh := flags.Bool("fresh", false, "with --summary: write it anew")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(out, roadmapUsage)
		if errors.Is(err, flag.ErrHelp) {
			return flag.ErrHelp
		}
		return err
	}
	if flags.NArg() > 0 {
		// A stray word is never read as a task here.
		return fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), roadmapUsage)
	}
	if *runs < 1 || *runs > 200 {
		return errors.New("--runs wants a number from 1 to 200")
	}
	dir := *cwd
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return err
		}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if *fresh && !*summary {
		return errors.New("--fresh goes with --summary")
	}
	if *summary {
		return askBrainForSummary(dir, *fresh, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	board, err := captaincode.BuildRoadmap(ctx, dir, captaincode.RoadmapOptions{Runs: *runs})
	if err != nil {
		return err
	}
	if *save && board.Brief != nil {
		if err := captaincode.SaveRoadmapBrief(board.Root, *board.Brief, "manual"); err != nil {
			return err
		}
	}
	switch {
	case *asJSON:
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(board)
	case *item != "":
		return writeRoadmapItem(out, board, *item)
	case *briefOnly:
		_, err := io.WriteString(out, board.Brief.Text)
		return err
	}
	writeRoadmapBoard(out, board, *all)
	if len(board.Items) == 0 {
		return nil // no roadmap table: the notes above say what was looked for
	}
	fmt.Fprintln(out)
	_, err = io.WriteString(out, board.Brief.Text)
	return err
}

// roadmapCompletedShown is how many completed items the board prints
// without --all: the newest ones.
const roadmapCompletedShown = 5

func writeRoadmapBoard(out io.Writer, board captaincode.RoadmapBoard, all bool) {
	var docs []string
	for _, d := range board.Docs {
		docs = append(docs, d.Path)
	}
	fmt.Fprintf(out, "Roadmap: %s (%s)\n", board.Repo, strings.Join(docs, ", "))
	if len(board.Items) == 0 {
		fmt.Fprintln(out, "  No roadmap table with a Status column was found.")
		for _, n := range board.Notes {
			fmt.Fprintln(out, "  "+n)
		}
		for _, s := range board.Skipped {
			fmt.Fprintf(out, "  %s:%d has %s with IDs and no status column.\n", s.Doc, s.Line, roadmapPlural(s.Rows, "row"))
		}
		return
	}
	for _, col := range captaincode.RoadmapColumns {
		var items []captaincode.RoadmapItem
		for _, it := range board.Items {
			if it.Column == col {
				items = append(items, it)
			}
		}
		fmt.Fprintf(out, "\n%s (%d)\n", strings.ToUpper(col.Label()), len(items))
		hidden := 0
		if col == captaincode.RoadmapCompleted && !all && len(items) > roadmapCompletedShown {
			// Newest first by the date the item entered the column.
			recent := append([]captaincode.RoadmapItem{}, items...)
			sortRoadmapBySince(recent)
			hidden = len(items) - roadmapCompletedShown
			items = recent[:roadmapCompletedShown]
		}
		for _, it := range items {
			fmt.Fprintln(out, "  "+roadmapRow(it))
		}
		if hidden > 0 {
			fmt.Fprintf(out, "  and %d more (--all)\n", hidden)
		}
	}
	if len(board.Skipped) > 0 && len(board.Items) > 0 {
		fmt.Fprintf(out, "\nNot on the board: %s with IDs and no status column", roadmapPlural(len(board.Skipped), "table"))
		rows := 0
		for _, s := range board.Skipped {
			rows += s.Rows
		}
		fmt.Fprintf(out, " (%d rows). Add a Status column to track them.\n", rows)
	}
	for _, n := range board.Notes {
		if len(board.Items) > 0 {
			fmt.Fprintln(out, "Note: "+n)
		}
	}
}

func sortRoadmapBySince(items []captaincode.RoadmapItem) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].Since > items[j-1].Since; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func roadmapRow(it captaincode.RoadmapItem) string {
	title := it.Title
	if r := []rune(title); len(r) > 72 {
		title = string(r[:71]) + "…"
	}
	row := fmt.Sprintf("%-6s %s", it.ID, title)
	if it.ID == "" {
		row = title
	}
	var notes []string
	if it.Blocked != "" {
		blocked := it.Blocked
		if r := []rune(blocked); len(r) > 40 {
			blocked = string(r[:39]) + "…"
		}
		notes = append(notes, "blocked: "+blocked)
	}
	if len(it.Decisions) > 0 {
		notes = append(notes, "decision "+it.Decisions[0].ID)
	}
	if t, err := time.Parse(time.RFC3339, it.Since); err == nil {
		notes = append(notes, "since "+t.Local().Format("2 Jan"))
	}
	if it.Uncertain {
		notes = append(notes, "status unclear")
	}
	if len(notes) > 0 {
		row += "  [" + strings.Join(notes, "; ") + "]"
	}
	return row
}

func writeRoadmapItem(out io.Writer, board captaincode.RoadmapBoard, want string) error {
	for _, it := range board.Items {
		if !strings.EqualFold(it.Key, want) && !strings.EqualFold(it.ID, want) {
			continue
		}
		fmt.Fprintf(out, "%s  %s\n", it.Key, it.Title)
		fmt.Fprintf(out, "Column:  %s (%s)\n", it.Column.Label(), it.Why)
		fmt.Fprintf(out, "Status:  %s\n", it.Status)
		if it.Blocked != "" {
			fmt.Fprintf(out, "Blocked: %s\n", it.Blocked)
		}
		if it.Milestone != "" {
			fmt.Fprintf(out, "Group:   %s, %s\n", it.Milestone, it.Group)
		} else if it.Group != "" {
			fmt.Fprintf(out, "Group:   %s\n", it.Group)
		}
		where := fmt.Sprintf("%s:%d", it.Doc, it.Line)
		if it.Section != nil {
			where += fmt.Sprintf(", spec at line %d", it.Section.Line)
		}
		fmt.Fprintf(out, "Source:  %s\n", where)
		if it.Detail != "" && it.Detail != it.Status {
			fmt.Fprintf(out, "\n%s\n", it.Detail)
		}
		if len(it.Stages) > 0 {
			fmt.Fprintln(out, "\nLifecycle")
			for _, s := range it.Stages {
				fmt.Fprintf(out, "  %-12s %s\n", s.Name, s.State)
			}
		}
		if len(it.Moves) > 0 {
			fmt.Fprintln(out, "\nHistory")
			for _, m := range it.Moves {
				t, _ := time.Parse(time.RFC3339, m.At)
				from := "added"
				if m.From != "" {
					from = m.From.Label() + " to"
				}
				commit := m.Commit
				if commit == "" {
					commit = "not committed"
				}
				fmt.Fprintf(out, "  %s  %s %s  (%s)\n", t.Local().Format("2 Jan 2006"), from, m.To.Label(), commit)
			}
		}
		writeRoadmapRefs(out, "Waits for", it.Refs.Depends)
		writeRoadmapRefs(out, "Names", it.Refs.Mentions)
		writeRoadmapRefs(out, "Decisions", it.Refs.Decisions)
		writeRoadmapRefs(out, "Commits", it.Refs.Commits)
		writeRoadmapRefs(out, "Documents", it.Refs.Docs)
		writeRoadmapRefs(out, "Files", it.Refs.Files)
		if len(it.Runs) > 0 {
			fmt.Fprintln(out, "\nRuns that name it")
			for _, r := range it.Runs {
				t, _ := time.Parse(time.RFC3339, r.At)
				fmt.Fprintf(out, "  %s  %-8s %-7s %s\n", t.Local().Format("2 Jan 15:04"), r.Leg, r.Outcome, r.Text)
			}
		}
		return nil
	}
	return fmt.Errorf("no item %q on the board of %s", want, board.Repo)
}

func writeRoadmapRefs(out io.Writer, label string, refs []string) {
	if len(refs) == 0 {
		return
	}
	shown := refs
	more := ""
	if len(shown) > 12 {
		more = fmt.Sprintf(" and %d more", len(shown)-12)
		shown = shown[:12]
	}
	fmt.Fprintf(out, "\n%s: %s%s\n", label, strings.Join(shown, ", "), more)
}

func roadmapPlural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
