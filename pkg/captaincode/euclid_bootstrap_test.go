package captaincode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A freshly created repo brain knew nothing about the repo: VISION, MAP and
// BRAIN stayed templates, and distillation is forbidden from writing them.
// The repo already says what it is - README, docs/, CLAUDE.md, AGENTS.md - so
// a new brain is bootstrapped from those once, the one time a model may write
// the strategy registers.

func repoWithDocs(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Widget\n\nWidget is a billing engine for co-ops. It serves treasurers.\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "docs", "ROADMAP.md"), []byte("# Roadmap\n\nQ4: multi-currency ledgers.\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "docs", "notes.txt"), []byte("not markdown"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".env"), []byte("API_KEY=sk-secret\n"), 0o600))
	_, err := Scaffold(filepath.Join(repo, ".euclid"), "repo")
	require.NoError(t, err)
	return repo
}

func TestBootstrapPromptCarriesTheReposOwnDocs(t *testing.T) {
	repo := repoWithDocs(t)
	brain := EuclidBrain{Root: filepath.Join(repo, ".euclid"), Kind: "repo", Label: "repo:widget"}

	prompt, docs := BootstrapPrompt(brain, repo)

	assert.Contains(t, prompt, "billing engine for co-ops", "README content is in the prompt")
	assert.Contains(t, prompt, "multi-currency ledgers", "docs/*.md too")
	assert.NotContains(t, prompt, "not markdown", "only markdown is read")
	assert.NotContains(t, prompt, "sk-secret", "never a dotfile, never a secret")
	assert.Contains(t, prompt, "VISION.md", "…and it asks for the strategy registers")
	assert.True(t, IsDistillRequest(prompt), "bootstrap is bookkeeping: never journaled, never scored")
	assert.Len(t, docs, 2)
}

func TestBootstrapEditsMayWriteStrategyRegistersOnlyWhileTheyAreTemplates(t *testing.T) {
	repo := repoWithDocs(t)
	brain := EuclidBrain{Root: filepath.Join(repo, ".euclid"), Kind: "repo", Label: "repo:widget"}
	edits := []RegisterEdit{
		{File: "VISION.md", Mode: "append", Text: "- What the project is: a billing engine for co-ops"},
		{File: "MAP.md", Mode: "append", Text: "| docs | docs/ | roadmap and notes |"},
		{File: "SOUL.md", Mode: "append", Text: "- rewrite doctrine"},
	}

	touched, err := ApplyBootstrap(brain, edits)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"VISION.md", "MAP.md"}, touched, "SOUL is doctrine and off limits even to bootstrap")
	vision, _ := os.ReadFile(filepath.Join(brain.Root, "VISION.md"))
	assert.Contains(t, string(vision), "billing engine for co-ops")

	// A second bootstrap must not overwrite a VISION someone has since curated.
	require.NoError(t, os.WriteFile(filepath.Join(brain.Root, "VISION.md"), []byte("# VISION\n\n- What the project is: curated by a human\n"), 0o644))
	touched, err = ApplyBootstrap(brain, edits[:1])
	require.NoError(t, err)
	assert.Empty(t, touched, "VISION has moved past the template: bootstrap leaves it alone")
}

func TestAppliedEditsDoNotDuplicateHeadingsOrKeepPlaceholders(t *testing.T) {
	// Seen on the first live consolidation of the main brain (2026-09-11):
	// BRAIN.md ended up with "## Current state" twice because the model's
	// replacement text began with the heading it was replacing, and WISDOM
	// kept "- (add the first heuristic…)" above the real heuristics.
	root := t.TempDir()
	brain := EuclidBrain{Root: root, Kind: "main", Label: "main", Writable: true}
	require.NoError(t, os.WriteFile(filepath.Join(root, "BRAIN.md"), []byte("# BRAIN\n\n## Current state\n\n- Active front:\n- Last landed:\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "WISDOM.md"), []byte("# WISDOM\n\n- (add the first heuristic your work here earns)\n"), 0o644))

	_, err := ApplyEdits(brain, []RegisterEdit{
		{File: "BRAIN.md", Mode: "replace_section", Anchor: "## Current state", Text: "## Current state\n- Active front: ash cohort\n- Last landed: deck"},
		{File: "WISDOM.md", Mode: "append", Text: "- Cross-check every slide when the round changes."},
	})
	require.NoError(t, err)

	b, _ := os.ReadFile(filepath.Join(root, "BRAIN.md"))
	assert.Equal(t, 1, strings.Count(string(b), "## Current state"), "the heading appears once")
	assert.Contains(t, string(b), "- Active front: ash cohort")
	w, _ := os.ReadFile(filepath.Join(root, "WISDOM.md"))
	assert.NotContains(t, string(w), "(add the first heuristic", "placeholder retired once real content exists")
	assert.Contains(t, string(w), "Cross-check every slide")
}

// Live 2026-12-17: the model wrote VISION as paragraphs, not bullets. The
// register still read as a template, so a second bootstrap appended the same
// document again, and doctor kept asking for one.
func TestASecondBootstrapLeavesProseAlone(t *testing.T) {
	repo := repoWithDocs(t)
	brain := EuclidBrain{Root: filepath.Join(repo, ".euclid"), Kind: "repo", Label: "repo:widget"}
	edits := []RegisterEdit{{File: "VISION.md", Mode: "append", Text: "# VISION\n\nWidget is a billing engine for co-ops.\n\nIt serves their treasurers."}}

	touched, err := ApplyBootstrap(brain, edits)
	require.NoError(t, err)
	assert.Equal(t, []string{"VISION.md"}, touched, "a fresh VISION is filled")
	first, err := os.ReadFile(filepath.Join(brain.Root, "VISION.md"))
	require.NoError(t, err)
	assert.NotContains(t, templateRegisters(brain.Root, "repo"), "VISION.md", "doctor stops asking for a bootstrap")

	touched, err = ApplyBootstrap(brain, edits)
	require.NoError(t, err)
	assert.Empty(t, touched)
	second, err := os.ReadFile(filepath.Join(brain.Root, "VISION.md"))
	require.NoError(t, err)
	assert.Equal(t, string(first), string(second), "the second run changes nothing")
}

func TestTemplateRegistersAreToldFromFilledOnes(t *testing.T) {
	// Both directions: a template taken for content is never filled, and
	// content taken for a template is written over again.
	t.Setenv("EUCLID_TEMPLATE_DIR", "")
	vision, brain, mapb := builtinRegisters["VISION.md"], builtinRegisters["BRAIN.md"], builtinRegisters["MAP.md"]
	const search = "Search with `python3 .euclid/bin/search.py`\nbefore grep.\n"
	const labels = "\n- What the project is:\n- Who it serves:\n"
	for name, c := range map[string]struct {
		file, text string
		template   bool
	}{
		"empty labels the builtin ships":       {"BRAIN.md", brain, true},
		"the builtin re-indented":              {"BRAIN.md", strings.ReplaceAll(strings.ReplaceAll(brain, "- ", "  -  "), "\n", "  \n"), true},
		"the builtin map and the search guide": {"MAP.md", mapb + "\n" + search, true},
		"a comment":                            {"VISION.md", vision + "\n<!-- fill this in\nfrom the README -->\n", true},
		"a one-line comment":                   {"VISION.md", vision + "\n<!-- fill this in -->\n", true},
		"nothing but comments":                 {"VISION.md", "<!-- fill this in -->\n\n<!-- from\nthe README --> <!-- and the docs -->\n", true},
		"a comment after a builtin label":      {"BRAIN.md", strings.Replace(brain, "- Active front:", "- Active front: <!-- what you are on -->", 1), true},
		"a comment inside a builtin line":      {"VISION.md", strings.Replace(vision, "serves. Mirror", "serves. <!-- from the README --> Mirror", 1), true},
		"an empty file":                        {"VISION.md", "", true},
		// A line that began with a comment, or closed one, was skipped whole:
		// what a person wrote after the comment on that line went unseen.
		"text after a comment on its line":     {"VISION.md", vision + "\n<!-- note --> A billing engine for co-ops.\n", false},
		"text after a long comment closes":     {"VISION.md", vision + "\n<!-- fill this in\nmore --> A billing engine for co-ops.\n", false},
		"text before a comment on its line":    {"VISION.md", vision + "\nA billing engine for co-ops. <!-- note -->\n", false},
		"text before a long comment opens":     {"VISION.md", vision + "\nA billing engine for co-ops. <!-- note\nmore -->\n", false},
		"a comment in the middle of a line":    {"VISION.md", vision + "\nA billing <!-- note --> engine.\n", false},
		"text between two comments":            {"VISION.md", vision + "\n<!-- one --> A billing engine. <!-- two -->\n", false},
		"a bullet after a comment on its line": {"VISION.md", vision + "\n<!-- note --> - Bill every co-op.\n", false},
		// The scaffold's empty table said nothing about whose intro sat above
		// it: bootstrap appended to a MAP a person had begun.
		"an intro of its own over the empty table": {"MAP.md", "# MAP - navigation surface\n\nPayments are implemented in billing/.\n\n| area | path | what lives there |\n|------|------|------------------|\n", false},
		"an intro of its own over empty labels":    {"VISION.md", "# VISION - where this is going\n\nA billing engine for co-ops.\n" + labels, false},
		"project prose with the search command":    {"MAP.md", mapb + "\nCode lives in src/. " + search, false},
		"the search command with prose after it":   {"MAP.md", mapb + "\n" + strings.TrimSuffix(search, "\n") + " Billing is in billing/.\n", false},
		"the search guide outside the map":         {"VISION.md", vision + "\n" + search, false},
		// Rows, bullets and headings follow the same rule as prose: only what
		// a template ships is the template's.
		"a row about the repo's code that names .euclid": {"MAP.md", mapb + "| payments | billing/ (indexed in .euclid) | the ledger |\n", false},
		"the template folder's .euclid row, not in use":  {"MAP.md", mapb + "| memory | `.euclid/memory/` | registers |\n", false},
		"labels no template in use ships":                {"VISION.md", vision + labels, false},
		"a bullet in parentheses":                        {"VISION.md", vision + "\n- (a billing engine for co-ops)\n", false},
		"a bullet ending in a colon":                     {"VISION.md", vision + "\n- Billing engine, see:\n", false},
		"a heading with parentheses":                     {"VISION.md", vision + "\n## Payments (rewrite)\n", false},
		"a third-level heading":                          {"VISION.md", vision + "\n### Ledger\n", false},
		"a kept heading no template in use ships":        {"BRAIN.md", brain + "\n## Active guardrails\n", false},
		"a title of its own":                             {"VISION.md", "# VISION\n", false},
		"a builtin label filled in":                      {"BRAIN.md", strings.Replace(brain, "- Active front:", "- Active front: the ledger rewrite", 1), false},
		"a map told as a paragraph":                      {"MAP.md", mapb + "\nCode is in src/. Memory is in .euclid/.\n", false},
		"one paragraph of its own":                       {"VISION.md", "# VISION\n\nA billing engine for co-ops.\n", false},
		"paragraphs after the builtin":                   {"VISION.md", vision + "\nA billing engine.\n", false},
		"a label filled underneath":                      {"BRAIN.md", strings.Replace(brain, "- Active front:", "- Active front:\n  the ledger rewrite", 1), false},
		"a numbered list":                                {"VISION.md", vision + "\n1. Bill every co-op.\n", false},
		"prose under a kept heading":                     {"BRAIN.md", "# BRAIN - live world-model\n\n## Current state\n\nThe ledger rewrite is in review.\n", false},
	} {
		assert.Equal(t, c.template, isTemplateRegister(c.file, c.text), name)
	}
	for _, name := range registersOf("repo") {
		assert.True(t, isTemplateRegister(filepath.Base(name), builtinRegisters[name]), "builtin %s", name)
	}
}

// A template folder with its own wording is a template while it is in use,
// and only then: once it is not, its wording cannot be told from a person's.
func TestACustomTemplateFolderStaysATemplate(t *testing.T) {
	dir := t.TempDir()
	for file, text := range map[string]string{
		"VISION.md": "# VISION - north star\n\nWhat the host project is and aims to become. Mirror the\nauthoritative sources.\n\n- What the project is:\n- Who it serves:\n\n## Doctrine (inherited)\n\n### Open threads\n",
		"WISDOM.md": "# WISDOM\n\nLessons proven in this\nrepo.\n\n- (add the first heuristic your\n  work here earns)\n",
		"MAP.md":    "# MAP\n\nWhere things live.\n\n| area | path | what lives there |\n|---|---|---|\n| memory | `.euclid/memory/` | registers |\n\nSearch with `python3 .euclid/bin/search.py`\nbefore grep.\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644))
		t.Setenv("EUCLID_TEMPLATE_DIR", dir)
		assert.True(t, isTemplateRegister(file, text), file)
		assert.False(t, isTemplateRegister(file, text+"\nA billing engine.\n"), file)
		assert.False(t, isTemplateRegister(file, text+"\n- Billing engine, see:\n"), file)
		t.Setenv("EUCLID_TEMPLATE_DIR", "")
		assert.False(t, isTemplateRegister(file, text), "%s: unknown once the folder is not in use", file)
	}
}

// A person began the MAP over the scaffold's empty table, wrote where code
// lives in the paragraph that names the search command, or added a row about
// the repo's own code that mentions .euclid. A bootstrap leaves each as it is.
func TestABootstrapLeavesAMapAPersonBeganAlone(t *testing.T) {
	t.Setenv("EUCLID_TEMPLATE_DIR", "")
	t.Setenv("EUCLID_HOME", t.TempDir())
	const table = "| area | path | what lives there |\n|------|------|------------------|\n"
	for name, text := range map[string]string{
		"an intro of its own": "# MAP - navigation surface\n\nPayments are implemented in billing/.\n\n" + table,
		"the search paragraph": "# MAP - navigation surface\n\nWhere things live, for a cold-started agent.\n\n" + table +
			"\nCode lives in src/. Search with `python3 .euclid/bin/search.py`\nbefore grep.\n",
		"a row naming .euclid": "# MAP - navigation surface\n\nWhere things live, for a cold-started agent.\n\n" + table +
			"| payments | billing/ (indexed in .euclid) | the ledger |\n",
	} {
		repo := repoWithDocs(t)
		brain := EuclidBrain{Root: filepath.Join(repo, ".euclid"), Kind: "repo", Label: "repo:widget"}
		path := filepath.Join(brain.Root, "MAP.md")
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))

		touched, err := ApplyBootstrap(brain, []RegisterEdit{{File: "MAP.md", Mode: "append", Text: "| docs | docs/ | roadmap and notes |"}})
		require.NoError(t, err, name)
		assert.Empty(t, touched, name)
		after, err := os.ReadFile(path)
		require.NoError(t, err, name)
		assert.Equal(t, text, string(after), name)
		assert.NotContains(t, templateRegisters(brain.Root, "repo"), "MAP.md", "%s: doctor does not ask for a bootstrap", name)
	}
}

// Brains already on disk hold the scaffold the version that made them wrote.
// Reworded, the builtin would no longer know that text, and bootstrap would
// leave every such brain unfilled. This is the wording shipped from v0.1.0 to
// now (INTUITION and AFFECT came later, as additions); a rewording that drops
// any of it fails here.
func TestScaffoldsEarlierVersionsWroteStayTemplates(t *testing.T) {
	t.Setenv("EUCLID_TEMPLATE_DIR", "")
	for name, text := range map[string]string{
		"SOUL.md":                    "# SOUL - charter\n\nWhat this brain is for and how it is allowed to change. Doctrine, not narrative.\n",
		"VISION.md":                  "# VISION - where this is going\n\nThe strategy this work serves. Mirror the sources; do not invent.\n",
		"BRAIN.md":                   "# BRAIN - live world-model\n\nA \"you are here\" snapshot, not a log. Prune stale lines on every update.\n\n## Current state\n\n- Active front:\n- Last landed:\n- Next gate:\n",
		"WISDOM.md":                  "# WISDOM - lessons that held\n\nHeuristics that earned their place. Merge overlapping ones; drop the ones that stopped being true.\n",
		"INTUITION.md":               "# INTUITION - hunches not yet proven\n\nOne line each, tagged [open]. A hunch that held moves to WISDOM. A hunch that failed moves to FAILURES.\n",
		"AFFECT.md":                  "# AFFECT - stance and calibration\n\n## Stance\n\nHow sure to be, and when to stop.\n",
		"MAP.md":                     "# MAP - navigation surface\n\nWhere things live, for a cold-started agent.\n\n| area | path | what lives there |\n|------|------|------------------|\n",
		"memory/MEMORIES.md":         "# MEMORIES - append-only\n",
		"memory/FAILURES.md":         "# FAILURES - episodes folded into guardrails\n",
		"memory/decisions-ledger.md": "# Decisions ledger - append-only\n",
		"memory/open-questions.md":   "# Open questions\n",
	} {
		assert.True(t, isTemplateRegister(filepath.Base(name), text),
			"%s: a scaffold an earlier version wrote no longer reads as a template; keep its old wording known (see builtinRegisters)", name)
	}
}
