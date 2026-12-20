package captaincode

// Modifiers compose with control words in either order (2026-09-17):
// "/oss /repeat 5 <task>" means what "/repeat 5 /oss <task>" means. The
// control-word handlers (/repeat, /parallel, /team, /frontier, a leg) read
// the head of the turn, so leading modifiers are hoisted past the control
// word - and its count - before anything else looks at the text. The
// modifiers stay in the turn (the round, the team prompt, the worker prompt
// all still see them; stripCaptainDirectives removes them for the worker).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	// /frontier is both: alone it is the pseudo-leg (claude at the ceiling);
	// in front of a leg or a control word it is a modifier - "/frontier
	// /claude X > /grok > /codex-cli" asks each leg for its most performant
	// settings, it does not ask claude to answer with "/claude X" as its
	// text (live 2026-09-21).
	modifierWordRe = regexp.MustCompile(`(?i)^/(quality|q|best|speed|fast|save|cheap|oss|open|deterministic|det|adi|noslop|fable|max|highest|frontier)\b[\s:]*`)
	controlHeadRe  = regexp.MustCompile(`(?i)^/(repeat|parallel|team|frontier|wf|run)\b[\s:]*`)
	countRe        = regexp.MustCompile(`^\d+\s*`)
)

// HoistLeading moves the modifier words at the head of raw past the control
// word that follows them. Text with no leading modifier, or with no control
// word after them, is returned unchanged.
func HoistLeading(raw string) string {
	t := strings.TrimLeft(raw, " \t")
	var mods []string
	rest := t
	for {
		// A leading /skill ask is a modifier with a list attached; strip it
		// whole, as stripLeadingModifiers does, or the names it asked for
		// would read as the task text.
		if m := skillAskHeadRe.FindString(rest); m != "" {
			mods = append(mods, "/skill")
			rest = rest[len(m):]
			continue
		}
		m := modifierWordRe.FindString(rest)
		if m == "" {
			break
		}
		word := strings.ToLower(strings.TrimSpace(strings.Trim(m, "/ \t:")))
		// /frontier is a modifier only when a leg or a control word follows
		// the modifiers; otherwise it is the head itself ("/oss /frontier
		// prove it" hoists /oss past it).
		if word == "frontier" && !headFollows(rest[len(m):]) {
			break
		}
		mods = append(mods, "/"+word)
		rest = rest[len(m):]
	}
	if len(mods) == 0 {
		return raw
	}
	head := controlHeadRe.FindString(rest)
	if head == "" {
		// A leg name is a control word too: "/oss /grok fix it" → "/grok /oss fix it".
		if leg := leadingLeg(rest); leg != "" {
			head = rest[:len(leg)]
		}
	}
	if head == "" {
		return raw
	}
	after := rest[len(head):]
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(head)), "/repeat") {
		if c := countRe.FindString(after); c != "" {
			head += c
			after = after[len(c):]
		}
	}
	return strings.TrimSpace(head) + " " + strings.Join(mods, " ") + " " + strings.TrimSpace(after)
}

// leadingLeg returns the "/<leg>[\s:]*" head of s when s starts with an
// active leg's name, else "".
func leadingLeg(s string) string {
	low := strings.ToLower(s)
	if !strings.HasPrefix(low, "/") {
		return ""
	}
	best := ""
	for _, id := range LegIDs() {
		if strings.HasPrefix(low, "/"+id) {
			end := 1 + len(id)
			if end < len(low) && isWordByte(low[end]) {
				continue
			}
			for end < len(s) && (s[end] == ' ' || s[end] == '\t' || s[end] == ':') {
				end++
			}
			if end > len(best) {
				best = s[:end]
			}
		}
	}
	return best
}

// LeadingForced names the pseudo-model or leg a turn starts with after
// hoisting ("team", "frontier", "grok"), or "" - what the plugin would have
// forced had the modifiers not stood in front.
func LeadingForced(raw string) string {
	t := strings.TrimLeft(raw, " \t")
	low := strings.ToLower(t)
	for _, w := range []string{"team", "frontier"} {
		if strings.HasPrefix(low, "/"+w) && (len(low) == 1+len(w) || !isWordByte(low[1+len(w)])) {
			return w
		}
	}
	if leg := leadingLeg(t); leg != "" {
		return strings.ToLower(strings.TrimRight(strings.TrimPrefix(leg, "/"), " \t:"))
	}
	return ""
}

// headFollows reports whether a control word or a leg comes after any
// further modifiers at the start of rest.
func headFollows(rest string) bool {
	for {
		m := modifierWordRe.FindString(rest)
		if m == "" {
			break
		}
		if strings.EqualFold(strings.TrimSpace(strings.Trim(m, "/ \t:")), "frontier") {
			break
		}
		rest = rest[len(m):]
	}
	return controlHeadRe.MatchString(rest) || leadingLeg(rest) != ""
}

// slashControlWords are the words a turn may start with besides a leg: the
// modifiers above, the control words, and the brain's own commands. The
// plugin refuses a turn that starts with any other /word and suggests the
// nearest (2026-10-03: /fontier ×3 and /codex-ai ran on auto routing with the
// word left in the text, and the lane the user meant never applied).
var slashControlWords = []string{
	// modifiers (modifierWordRe)
	"quality", "q", "best", "speed", "fast", "save", "cheap", "oss", "open",
	"deterministic", "det", "adi", "noslop", "fable", "frontier", "max", "highest",
	// control words (controlHeadRe and the workflow compiler)
	"repeat", "parallel", "team", "wf", "workflow", "run", "wfrun", "openshell",
	// the brain's and the plugin's own commands
	"btw", "interrupt", "rename", "captain", "help", "init", "euclid", "context", "private",
	// outcome words (Q13): a verdict on the session's last task, never a task
	"accept", "reject", "correction", "regressed",
	// the roadmap board and brief (P8): read from the records, never a task
	"roadmap",
}

// SlashCommands is every /word a turn may start with: the control words,
// every active leg and every route word (legwords.go).
func SlashCommands() []string {
	seen := map[string]bool{}
	var out []string
	words := make([]string, 0, len(RouteWords()))
	for w := range RouteWords() {
		words = append(words, w)
	}
	sort.Strings(words)
	for _, w := range append(append(append([]string{"auto"}, slashControlWords...), LegIDs()...), words...) {
		if w = strings.ToLower(w); w != "" && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// OpenCode 1.18.34 palette names and aliases, plus the current documented aliases.
var opencodeWords = []string{
	"agents", "clear", "compact", "connect", "continue", "debug", "details",
	"diff", "editor", "exit", "export", "help", "init", "mcp", "mcps", "models",
	"move", "new", "q", "quit", "redo", "resume", "review", "sessions", "share",
	"skills", "status", "summarize", "themes", "thinking", "unshare", "update",
	"undo", "warp",
}

func OpencodeCommands() []string {
	return append([]string(nil), opencodeWords...)
}

var slashWordRe = regexp.MustCompile(`(?i)^\s*/([A-Za-z][\w-]*)(?:\s|:|$)`)
var customSlashNameRe = regexp.MustCompile(`(?i)^[A-Za-z][\w-]*\.md$`)

func CustomSlashWords(dir string) []string {
	var roots []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, ".config", "opencode"))
	}
	if dir != "" {
		roots = append(roots, filepath.Join(dir, ".opencode"))
	}
	seen := map[string]bool{}
	var out []string
	for _, root := range roots {
		for _, sub := range []string{"command", "commands"} {
			entries, err := os.ReadDir(filepath.Join(root, sub))
			if err != nil {
				continue
			}
			for _, entry := range entries {
				name := entry.Name()
				if entry.IsDir() || !customSlashNameRe.MatchString(name) {
					continue
				}
				word := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
				if !seen[word] {
					seen[word] = true
					out = append(out, word)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func UnknownSlash(text string, custom []string) string {
	match := slashWordRe.FindStringSubmatch(text)
	if match == nil {
		return ""
	}
	word := strings.ToLower(match[1])
	if slashKnown(word, custom) {
		return ""
	}
	near := nearestSlash(word, 3)
	ask := "Lanes: /quality /frontier /save /speed /team; or name a leg."
	if len(near) == 1 {
		ask = "Did you mean " + near[0] + "?"
	} else if len(near) > 1 {
		ask = "Did you mean " + strings.Join(near[:len(near)-1], ", ") + " or " + near[len(near)-1] + "?"
	}
	return fmt.Sprintf("captain: /%s is not a command - nothing was sent. %s To send it as plain text, remove the slash.", word, ask)
}

func slashKnown(word string, custom []string) bool {
	for _, words := range [][]string{SlashCommands(), opencodeWords, custom} {
		for _, candidate := range words {
			if strings.ToLower(candidate) == word {
				return true
			}
		}
	}
	return false
}

func nearestSlash(word string, limit int) []string {
	type hit struct {
		word     string
		distance int
	}
	maxDistance := 2
	if len(word) <= 4 {
		maxDistance = 1
	}
	var hits []hit
	for _, candidate := range SlashCommands() {
		distance := editDistance(word, candidate)
		if strings.HasPrefix(candidate, word) || strings.HasPrefix(word, candidate) {
			distance = 1
		}
		if distance <= maxDistance {
			hits = append(hits, hit{candidate, distance})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].distance != hits[j].distance {
			return hits[i].distance < hits[j].distance
		}
		if len(hits[i].word) != len(hits[j].word) {
			return len(hits[i].word) < len(hits[j].word)
		}
		return hits[i].word < hits[j].word
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]string, len(hits))
	for i, hit := range hits {
		out[i] = "/" + hit.word
	}
	return out
}

func editDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := previous[0]
		previous[0] = i
		for j := 1; j <= len(b); j++ {
			up := previous[j]
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			previous[j] = min(min(previous[j]+1, previous[j-1]+1), diagonal+cost)
			diagonal = up
		}
	}
	return previous[len(b)]
}
