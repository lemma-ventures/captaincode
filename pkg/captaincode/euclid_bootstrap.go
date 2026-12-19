package captaincode

// Bootstrapping a new repo brain from the repository's own documentation.
//
// Distillation deliberately never writes VISION, MAP or BRAIN's framing: they
// are strategy, and strategy is a human's to state. But a freshly scaffolded
// repo brain knowing nothing about its repo helps nobody, and the repo already
// says what it is: README, docs/, CLAUDE.md, AGENTS.md. So a new brain is
// bootstrapped from those ONCE - the strategy registers may be written by a
// model only while they are still the untouched template. A register that a
// human has since curated is never overwritten.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// bootstrapFiles are the strategy registers bootstrap may fill.
var bootstrapFiles = map[string]bool{"VISION.md": true, "MAP.md": true, "BRAIN.md": true}

// bootstrapDocBudget caps what is read: enough for a README and a docs folder,
// not enough to ship a book to the model.
const bootstrapDocBudget = 60_000

// bootstrapDocs lists the repository's self-description: README*, CLAUDE.md,
// AGENTS.md, CONTRIBUTING.md at the root, and *.md directly under docs/.
// Dotfiles and dot-directories are never read (that is where secrets live).
func bootstrapDocs(repo string) []string {
	var out []string
	roots, _ := filepath.Glob(filepath.Join(repo, "*.md"))
	for _, p := range roots {
		base := strings.ToLower(filepath.Base(p))
		if strings.HasPrefix(base, "readme") || base == "claude.md" || base == "agents.md" || base == "contributing.md" || base == "architecture.md" {
			out = append(out, p)
		}
	}
	docs, _ := filepath.Glob(filepath.Join(repo, "docs", "*.md"))
	out = append(out, docs...)
	sort.Strings(out)
	return out
}

// BootstrapPrompt builds the one-time prompt and returns the docs it used.
func BootstrapPrompt(brain EuclidBrain, repo string) (string, []string) {
	files := bootstrapDocs(repo)
	var sb strings.Builder
	sb.WriteString(distillMarker + " bootstrap\n")
	sb.WriteString("You are filling the strategy registers of a fresh Euclid brain for the repository " + filepath.Base(repo) + " from the repository's OWN documentation below. ")
	sb.WriteString("Only what the documents state; no speculation; no secrets. Prefer few, dense lines.\n")
	sb.WriteString("VISION.md: what the project is, who it serves, what \"done\" looks like. MAP.md: table rows `| area | path | what lives there |` for the main folders named in the docs. BRAIN.md: replace the `## Current state` section with the active front the docs describe.\n")
	sb.WriteString("Respond with JSON only: {\"summary\": \"one paragraph\", \"edits\": [{\"file\": \"VISION.md|MAP.md|BRAIN.md\", \"mode\": \"append|replace_section\", \"anchor\": \"## heading (replace_section only)\", \"text\": \"markdown\", \"why\": \"one line\"}]}\n\n")
	used := 0
	var read []string
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(repo, p)
		text := string(b)
		if used+len(text) > bootstrapDocBudget {
			text = text[:max(0, bootstrapDocBudget-used)]
		}
		if text == "" {
			break
		}
		fmt.Fprintf(&sb, "### %s\n%s\n\n", rel, text)
		used += len(text)
		read = append(read, p)
	}
	return sb.String(), read
}

// ApplyBootstrap writes the strategy registers, and only those that are still
// the template. SOUL and WISDOM are doctrine and off limits even here.
func ApplyBootstrap(brain EuclidBrain, edits []RegisterEdit) ([]string, error) {
	var kept []RegisterEdit
	for _, e := range edits {
		if !bootstrapFiles[e.File] {
			continue
		}
		cur, _ := os.ReadFile(filepath.Join(brain.Root, e.File))
		if !isTemplateRegister(e.File, string(cur)) {
			continue // curated since: not ours to overwrite
		}
		kept = append(kept, e)
	}
	if len(kept) == 0 {
		return nil, nil
	}
	b := brain
	b.Writable = true // the write-set rule is about sessions; bootstrap targets this brain by name
	paths, err := applyEditsTo(b, kept, bootstrapFiles)
	var touched []string
	for _, p := range paths {
		touched = append(touched, filepath.Base(p))
	}
	return touched, err
}

// isTemplateRegister reports whether a register still reads as its template.
// Templates come from more than one place (the built-ins, the Euclid repo's
// template dir), so this looks at content rather than bytes: a register is a
// template while every heading, row, bullet and paragraph in it is one that a
// known template ships. "- Active front:" is the builtin BRAIN's placeholder;
// "- Active front: the ledger" is content.
func isTemplateRegister(name, content string) bool {
	// Only what a template is known to ship is a template's. A model may write
	// VISION as paragraphs: counted as a template, the next bootstrap appended
	// the same document again (2026-12-17). A person may write an intro over
	// the empty table, a row about the repo's code that mentions .euclid, a
	// bullet in parentheses or a heading of their own: none of these shapes
	// says who wrote it.
	known := templateBlocks(name)
	for _, b := range registerBlocks(content) {
		if !known[b] && !(name == "MAP.md" && b == mapSearchGuidance) {
			return false
		}
	}
	return true
}

// mapSearchGuidance is how the Euclid template's MAP tells an agent to run the
// engine's search, whether or not that template folder is in use.
const mapSearchGuidance = "Search with `python3 .euclid/bin/search.py` before grep."

// registerBlocks returns a register's headings, table rows, bullets and
// paragraphs, each with its whitespace folded to single spaces; comments are
// left out. A line that continues a bullet belongs to it. What a line shows
// beside a comment is a block of its own: a person may write after "-->".
func registerBlocks(content string) []string {
	var out []string
	var cur []string
	comment := false
	fold := func(l string) string { return strings.Join(strings.Fields(l), " ") }
	end := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
			cur = nil
		}
	}
	for _, raw := range strings.Split(content, "\n") {
		l, cut := uncommented(raw, &comment)
		l = strings.TrimSpace(l)
		if cut {
			end()
		}
		switch {
		case l == "":
			end()
		case strings.HasPrefix(l, "|"), strings.HasPrefix(l, "#"):
			end()
			out = append(out, fold(l))
		case strings.HasPrefix(l, "- "), l == "-":
			end()
			cur = []string{fold(l)}
		default:
			cur = append(cur, fold(l))
		}
		if cut {
			end()
		}
	}
	end()
	return out
}

// uncommented returns what a line shows once its HTML comments are taken out,
// and whether it held any of a comment. *comment says whether the line starts
// inside one, and is left saying whether the next line does.
func uncommented(line string, comment *bool) (string, bool) {
	var shown []string
	cut := false
	for {
		if *comment {
			cut = true
			i := strings.Index(line, "-->")
			if i < 0 {
				return strings.Join(shown, " "), cut
			}
			line, *comment = line[i+len("-->"):], false
			continue
		}
		i := strings.Index(line, "<!--")
		if i < 0 {
			return strings.Join(append(shown, line), " "), cut
		}
		shown = append(shown, line[:i])
		line, *comment, cut = line[i+len("<!--"):], true, true
	}
}

// templateBlocks is what Captain's own template for a register ships with,
// and what the template folder in use ships with.
func templateBlocks(name string) map[string]bool {
	known := map[string]bool{}
	for _, rel := range []string{name, "memory/" + name} {
		texts := []string{builtinRegisters[rel]}
		if tpl := templateDir(); tpl != "" {
			if b, err := os.ReadFile(filepath.Join(tpl, rel)); err == nil {
				texts = append(texts, string(b))
			}
		}
		for _, text := range texts {
			for _, b := range registerBlocks(text) {
				known[b] = true
			}
		}
	}
	return known
}
