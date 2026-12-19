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
	const labels = "# VISION - where this is going\n\nThe strategy this work serves. Mirror the sources; do not invent.\n\n- What the project is:\n- Who it serves:\n"
	const mapRows = "# MAP - navigation surface\n\nWhere things live, for a cold-started agent.\n\n| area | path | what lives there |\n|---|---|---|\n| memory | `.euclid/memory/` | registers |\n\n"
	for name, c := range map[string]struct {
		file, text string
		template   bool
	}{
		"an intro over empty labels":  {"VISION.md", labels, true},
		"an intro over a placeholder": {"WISDOM.md", "# WISDOM - lessons that held\n\nHeuristics that earned their place. Merge overlapping ones;\ndrop the ones that stopped being true.\n\n- (add the first heuristic your\n  work here earns)\n", true},
		"a map of the brain alone":    {"MAP.md", mapRows + "Search with `python3 .euclid/bin/search.py`\nbefore grep.\n", true},
		// The scaffold's empty table said nothing about whose intro sat above
		// it: bootstrap appended to a MAP a person had begun.
		"an intro of its own over the empty table": {"MAP.md", "# MAP - navigation surface\n\nPayments are implemented in billing/.\n\n| area | path | what lives there |\n|------|------|------------------|\n", false},
		"an intro of its own over empty labels":    {"VISION.md", "# VISION\n\nA billing engine for co-ops.\n\n- What the project is:\n- Who it serves:\n", false},
		"project prose with the search command":    {"MAP.md", mapRows + "Code lives in src/. Search with `python3 .euclid/bin/search.py`\nbefore grep.\n", false},
		"the search command with prose after it":   {"MAP.md", mapRows + "Search with `python3 .euclid/bin/search.py`\nbefore grep. Billing is in billing/.\n", false},
		"a comment":                                {"VISION.md", "# VISION\n\n<!-- fill this in\nfrom the README -->\n", true},
		"an empty file":                            {"VISION.md", "", true},
		"a map told as a paragraph":                {"MAP.md", builtinRegisters["MAP.md"] + "\nCode is in src/. Memory is in .euclid/.\n", false},
		"paragraphs after empty labels":            {"VISION.md", labels + "\n# VISION\n\nA billing engine.\n", false},
		"one paragraph of its own":                 {"VISION.md", "# VISION\n\nA billing engine for co-ops.\n", false},
		"paragraphs after the builtin":             {"VISION.md", builtinRegisters["VISION.md"] + "\nA billing engine.\n", false},
		"a label filled underneath":                {"VISION.md", "# VISION\n\n- What the project is:\n  a billing engine\n", false},
		"a numbered list":                          {"VISION.md", labels + "\n1. Bill every co-op.\n", false},
		"prose under a kept heading":               {"BRAIN.md", "# BRAIN\n\n## Current state\n\nThe ledger rewrite is in review.\n", false},
	} {
		assert.Equal(t, c.template, isTemplateRegister(c.file, c.text), name)
	}
	for _, name := range registersOf("repo") {
		assert.True(t, isTemplateRegister(filepath.Base(name), builtinRegisters[name]), "builtin %s", name)
	}
}

// A template folder with its own wording is a template while it is in use.
func TestACustomTemplateFolderStaysATemplate(t *testing.T) {
	dir := t.TempDir()
	text := "# VISION\n\nSay where this is going.\n\nKeep it to one page.\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "VISION.md"), []byte(text), 0o644))
	t.Setenv("EUCLID_TEMPLATE_DIR", dir)
	assert.True(t, isTemplateRegister("VISION.md", text))
	assert.False(t, isTemplateRegister("VISION.md", text+"\nA billing engine.\n"))

	// Its intro over labels nobody has filled is a template only while the
	// folder that supplied it is in use: unknown prose is a person's.
	labels := "# VISION - north star\n\nWhat the host project is and aims to become. Mirror the\nauthoritative sources.\n\n- What the project is:\n- Who it serves:\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "VISION.md"), []byte(labels), 0o644))
	assert.True(t, isTemplateRegister("VISION.md", labels))
	t.Setenv("EUCLID_TEMPLATE_DIR", "")
	assert.False(t, isTemplateRegister("VISION.md", labels))
}

// A person began the MAP over the scaffold's empty table, or wrote where code
// lives in the paragraph that names the search command. A bootstrap leaves
// either as it is.
func TestABootstrapLeavesAMapAPersonBeganAlone(t *testing.T) {
	t.Setenv("EUCLID_TEMPLATE_DIR", "")
	t.Setenv("EUCLID_HOME", t.TempDir())
	const table = "| area | path | what lives there |\n|------|------|------------------|\n"
	for name, text := range map[string]string{
		"an intro of its own": "# MAP - navigation surface\n\nPayments are implemented in billing/.\n\n" + table,
		"the search paragraph": "# MAP - navigation surface\n\nWhere things live, for a cold-started agent.\n\n" + table +
			"| memory | `.euclid/memory/` | registers |\n\nCode lives in src/. Search with `python3 .euclid/bin/search.py`\nbefore grep.\n",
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
