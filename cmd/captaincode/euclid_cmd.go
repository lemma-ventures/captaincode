package main

// `captain euclid` - brains from the shell (MM38).
//
//	captain euclid init            scaffold the MAIN brain (~/.euclid)
//	captain euclid init --repo     also scaffold <cwd repo>/.euclid (shared) + developers/<me>/
//	captain euclid status          read set, write brain, journal counts (asks the brain, falls back to local)
//	captain euclid check           the launch check: main brain + local brain, filesystem only (the launcher prints it)
//	captain euclid distill [--apply]
//	                               propose register edits from the journal via the running brain;
//	                               --apply writes them to your write brain (never the shared repo brain)
//	captain euclid learn [--max N] [--dry-run] [--root <dir>]
//	                               persona learning loop: fold the new journal and memory into the
//	                               registers until a pass has nothing left, then rebuild the data
//	captain euclid link <repo> [--related]
//	                               declare a link (depends_on by default) from the current repo
//	captain euclid links [--apply] list resolved links and proposals from manifests + journal
//	captain euclid share [--apply] make the repo brain shareable (euclid_share_cmd.go)
//	captain euclid fold [--dry-run] fold promoted notes into the shared brain (the CI step)
//	captain euclid search [--code|--doc|--all-docs|--config] [--include-journals] <query>
//	                               search repository docs and code using Euclid + CodeIntel
//	captain euclid code <query>    search code symbols, functions, and implementations
//	captain euclid stats [--days N]
//	                               show retrieval efficiency metrics (performance, security, accuracy, tokens)
//	captain euclid mcp             stdio MCP server over the brains (registered by init)

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

func cmdEuclid(args []string) {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "init":
		repoToo := false
		for _, a := range args[1:] {
			if a == "--repo" {
				repoToo = true
			}
		}
		cmdEuclidInit(repoToo)
	case "check":
		fmt.Print(captaincode.RenderBrainChecks(captaincode.CheckBrains(euclidCwd())))
	case "share":
		cmdEuclidShare(args[1:])
	case "fold":
		cmdEuclidFold(args[1:])
	case "ensure":
		cmdEuclidEnsure()
	case "probes":
		// The benchmark gold sets for an existing brain (a bootstrap writes
		// them for a new one): one model call through the worker serve,
		// every probe verified before it is written.
		cwd := euclidCwd()
		repo := captaincode.RepoRoot(cwd)
		if repo == "" {
			fatal(fmt.Errorf("%s is not inside a git repository", cwd))
		}
		root := filepath.Join(repo, ".euclid")
		if !isDirPath(root) {
			fatal(fmt.Errorf("no repo brain at %s - run `captain euclid init --repo`", root))
		}
		force := false
		for _, a := range args[1:] {
			if a == "--force" {
				force = true
			}
		}
		if isDirPath(filepath.Join(root, "probes")) && !force {
			fmt.Println("probes already exist in " + filepath.Join(root, "probes") + " (--force regenerates)")
			return
		}
		b := &brain{}
		brain := captaincode.EuclidBrain{Root: root, Kind: "repo", Label: "repo:" + filepath.Base(repo)}
		prompt, docs := captaincode.ProbePrompt(brain, repo)
		if len(docs) == 0 {
			fatal(fmt.Errorf("nothing to author probes from: no README/AGENTS/docs in %s", repo))
		}
		leg := b.distillLeg()
		fmt.Printf("authoring probes for %s on %s from %d doc(s)…\n", brain.Label, leg, len(docs))
		res, err := captaincode.Workspace{Dir: repo}.RunWorkerStreamHooks(leg, prompt, opencodePort, nil, nil)
		if err != nil {
			fatal(err)
		}
		ps, err := captaincode.ParseProbes(res.Text, brain, repo)
		if err != nil {
			fatal(err)
		}
		written, err := captaincode.WriteProbes(brain, ps)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("%d orientation, %d recall, %d composition probes kept (%d dropped as unverifiable)\n", len(ps.Orientation), len(ps.Recall), len(ps.Composition), ps.Dropped)
		for _, w := range written {
			fmt.Println("  wrote " + w)
		}
		if len(written) > 0 {
			fmt.Println("`captain euclid reindex` rebuilds the dashboard with them")
		}
	case "corpus":
		repo := captaincode.RepoRoot(euclidCwd())
		if repo == "" {
			fatal(fmt.Errorf("%s is not inside a git repository", euclidCwd()))
		}
		roots, exts := captaincode.DetectCorpus(repo)
		fmt.Printf("roots: %s\ncode_exts: %s\n", strings.Join(roots, ", "), strings.Join(exts, " "))
		for _, a := range args[1:] {
			if a == "--apply" {
				if _, _, err := captaincode.ConfigureCorpus(repo); err != nil {
					fatal(err)
				}
				fmt.Println("written to .euclid/euclid.yml - `captain euclid reindex` rebuilds the index")
			}
		}
	case "reindex":
		cwd := euclidCwd()
		roots := []string{captaincode.MainBrainPath()}
		if repo := captaincode.RepoRoot(cwd); repo != "" && isDirPath(filepath.Join(repo, ".euclid")) {
			roots = append(roots, filepath.Join(repo, ".euclid"))
		}
		for _, r := range roots {
			res := captaincode.Reindex(r, 0)
			fmt.Printf("%s: ok=%v\n", r, res.OK)
			for _, st := range res.Steps {
				fmt.Printf("  python3 %s  %.1fs exit %d\n", st.Script, st.DurationS, st.ReturnCode)
				if !st.OK {
					fmt.Println("  " + strings.ReplaceAll(st.Tail, "\n", "\n  "))
				}
			}
			if res.Error != "" {
				fmt.Println("  " + res.Error)
			}
		}
	case "learn":
		cmdEuclidLearn(args[1:])
	case "status":
		if st, ok := brainEuclidStatus(); ok {
			fmt.Print(renderEuclidStatus(st))
			return
		}
		b := &brain{}
		fmt.Print(renderEuclidStatus(b.euclidStatusNow(defaultWorkspace())))
	case "distill", "bootstrap":
		apply := false
		for _, a := range args[1:] {
			if a == "--apply" || a == "apply" {
				apply = true
			}
		}
		body, _ := json.Marshal(map[string]any{"apply": apply})
		resp, err := (&http.Client{Timeout: 10 * time.Minute}).Post(brainURL()+"/v1/euclid/"+args[0], "application/json", bytes.NewReader(body))
		if err != nil {
			fatal(brainCallError(err))
		}
		defer resp.Body.Close()
		report, err := readBrainReport(resp)
		if err != nil {
			fatal(err)
		}
		fmt.Print(report)
	case "link":
		if len(args) < 2 {
			fatal(fmt.Errorf("usage: captain euclid link <repo|path|url> [--related]"))
		}
		kind := "depends_on"
		for _, a := range args[2:] {
			if a == "--related" {
				kind = "related"
			}
		}
		repo := captaincode.RepoRoot(euclidCwd())
		where, err := captaincode.AddLink(repo, args[1], kind)
		if err != nil {
			fatal(err)
		}
		resolved := captaincode.ResolveLinkTarget(args[1], repo)
		if resolved == "" {
			fmt.Printf("declared %s → %s (%s) in %s - no local checkout with a brain found yet; it will apply once one exists\n", filepath.Base(repo), args[1], kind, where)
		} else {
			fmt.Printf("declared %s → %s (%s) in %s\n", filepath.Base(repo), resolved, kind, where)
		}
	case "links":
		apply := false
		for _, a := range args[1:] {
			if a == "--apply" {
				apply = true
			}
		}
		cmdEuclidLinks(apply)
	case "search":
		cmdEuclidSearch(args[1:])
	case "code":
		cmdEuclidCode(args[1:])
	case "stats":
		cmdEuclidStats(args[1:])
	case "mcp":
		cmdEuclidMCP()
	default:
		fatal(fmt.Errorf("usage: captain euclid [search [--code|--doc|--all-docs|--config] [--include-journals] <query>|code <query>|stats [--days N]|init [--repo]|ensure|reindex|learn [--max N] [--dry-run]|corpus [--apply]|probes [--force]|status|check|distill [--apply]|bootstrap [--apply]|link <repo>|links [--apply]|mcp]"))
	}
}

func cmdEuclidSearch(args []string) {
	cwd := euclidCwd()
	lane := "both"
	limit := 8
	options := captaincode.SearchOptions{}
	var queryParts []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--include-journals":
			options.IncludeJournals = true
		case "--all-docs":
			options.Scope, options.IncludeJournals, lane = "docs", true, "doc"
		case "--config":
			options.Scope, lane = "config", "doc"
		case "--scope":
			if i+1 >= len(args) {
				fatal(fmt.Errorf("--scope needs a value"))
				return
			}
			i++
			options.Scope = args[i]
		case "--code":
			lane = "code"
		case "--doc", "--docs":
			lane = "doc"
		case "--lane":
			if i+1 < len(args) {
				i++
				lane = args[i]
			}
		case "--limit", "-n":
			if i+1 < len(args) {
				i++
				if v, err := strconv.Atoi(args[i]); err == nil && v > 0 {
					limit = v
				}
			}
		default:
			queryParts = append(queryParts, a)
		}
	}
	q := strings.Join(queryParts, " ")
	if strings.TrimSpace(q) == "" {
		fatal(fmt.Errorf("usage: captain euclid search [--code|--doc|--all-docs|--config] [--include-journals] [--limit N] <query>"))
	}
	if err := options.Validate(lane); err != nil {
		fatal(err)
		return
	}
	start := time.Now()
	out, ok := captaincode.EngineSearchOptions(cwd, q, lane, limit, options)
	durMS := float64(time.Since(start).Microseconds()) / 1000
	if !ok {
		fatal(fmt.Errorf("Euclid retrieval unavailable; check the engine or MCP configuration"))
		return
	}
	if strings.TrimSpace(out) == "" {
		fmt.Printf("no hits for: %s\n", q)
		captaincode.LogRetrievalEvent(captaincode.RetrievalEvent{
			Tool: "cli_search", Query: q, Lane: lane, Cwd: cwd,
			DurationMS: durMS, HitsCount: 0, Safe: true,
		})
		return
	}
	toks := len(out) / 4
	hitCount := strings.Count(out, "\n   ") + strings.Count(out, "\n  ")
	if hitCount == 0 {
		hitCount = 1
	}
	avoided := hitCount * 1200
	captaincode.LogRetrievalEvent(captaincode.RetrievalEvent{
		Tool: "cli_search", Query: q, Lane: lane, Cwd: cwd,
		DurationMS: durMS, HitsCount: hitCount, TokensReturned: toks, TokensAvoided: avoided,
		Safe: true, CodeIntelUsed: lane == "code" || lane == "both",
	})
	fmt.Println(out)
}

func cmdEuclidCode(args []string) {
	cmdEuclidSearch(append([]string{"--code"}, args...))
}

func cmdEuclidStats(args []string) {
	days := 30
	for i := 0; i < len(args); i++ {
		if (args[i] == "--days" || args[i] == "-d") && i+1 < len(args) {
			i++
			if v, err := strconv.Atoi(args[i]); err == nil && v > 0 {
				days = v
			}
		}
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	events, err := captaincode.ReadRetrievalEvents(captaincode.RetrievalLogPath(), since)
	if err != nil {
		fatal(err)
	}
	stats := captaincode.ComputeRetrievalStats(events, days)
	fmt.Print(captaincode.RenderRetrievalStats(stats))
}

func isDirPath(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// cmdEuclidEnsure is the launch-time step, run after the brain is up: every
// brain the folder reads exists and is freshly indexed. A repo brain scaffolded here is bootstrapped from the
// repo's docs through the brain, then indexed again so the dashboard shows
// the filled registers. Nothing here blocks the TUI.
func cmdEuclidEnsure() {
	cwd := euclidCwd()
	rep := captaincode.EnsureBrains(cwd, os.Stdout)
	if rep.Local == "" {
		return
	}
	freshlyCreated := false
	for _, l := range rep.Lines {
		if strings.Contains(l, "created "+rep.Local) {
			freshlyCreated = true
		}
	}
	if !freshlyCreated {
		return
	}
	repo := filepath.Dir(rep.Local)
	bootstrapNow(repo)
	res := captaincode.Reindex(rep.Local, 0)
	fmt.Printf("euclid local brain: reindexed after bootstrap (ok=%v)\n", res.OK)
	if changed, err := captaincode.EnsureEuclidMCP(captaincode.OpencodeConfigPath(), captainExecutable()); err == nil && changed {
		fmt.Println("euclid: registered the euclid MCP server in opencode.jsonc")
	}
}

func cmdEuclidLinks(apply bool) {
	cwd := euclidCwd()
	repo := captaincode.RepoRoot(cwd)
	if repo == "" {
		fatal(fmt.Errorf("%s is not inside a git repository", cwd))
	}
	fmt.Printf("links for %s:\n", repo)
	linked := captaincode.LinkedBrains(repo)
	if len(linked) == 0 {
		fmt.Println("  (none declared, or none resolve to a local checkout with a brain)")
	}
	for _, b := range linked {
		fmt.Printf("  %-6s %.1f  %s\n", b.Kind, b.Weight, b.Root)
	}
	var journal []captaincode.JournalEntry
	if wb, ok := captaincode.WriteBrain(cwd); ok {
		journal, _ = captaincode.ReadJournal(wb, time.Time{})
	}
	props := captaincode.ProposeLinks(repo, journal)
	if len(props) == 0 {
		fmt.Println("proposals: none (manifests and the journal point at no other checkout with a brain)")
		return
	}
	fmt.Println("proposals:")
	for _, p := range props {
		fmt.Printf("  %-10s %s - %s\n", p.Kind, p.Target, p.Why)
	}
	if !apply {
		fmt.Println("re-run with --apply to declare them (or `captain euclid link <repo>` one by one)")
		return
	}
	for _, p := range props {
		if where, err := captaincode.AddLink(repo, p.Target, p.Kind); err != nil {
			fmt.Fprintf(os.Stderr, "  ✗ %s: %v\n", p.Target, err)
		} else {
			fmt.Printf("  ✓ %s → %s\n", p.Target, where)
		}
	}
}

func brainURL() string {
	if v := os.Getenv("CAPTAIN_BRAIN_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:14097"
}

// brainErrorText reads the reason out of a non-200 brain response. TWO error
// shapes coexist on the brain: the flat {"error":"…"} that writeErr emits and
// the nested {"error":{"message":"…"}} of the OpenAI-compatible endpoints.
// Decoding the flat one into the nested struct fails silently and leaves the
// message empty, which is how `• bootstrap failed:` came to print nothing at
// all while the real reason ("no repo brain at … - run `captain euclid init
// --repo`") was right there in the body (2026-09-22). Accept both, and fall
// back to the raw body so an unparseable response still says something.
func brainErrorText(status int, body []byte) string {
	var flat struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &flat) == nil && flat.Error != "" {
		return flat.Error
	}
	var nested struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &nested) == nil && nested.Error.Message != "" {
		return nested.Error.Message
	}
	if s := strings.TrimSpace(string(body)); s != "" {
		return s
	}
	return fmt.Sprintf("HTTP %d with an empty body", status)
}

func brainEuclidStatus() (euclidStatus, bool) {
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(brainURL() + "/v1/euclid/status")
	if err != nil || resp.StatusCode != 200 {
		return euclidStatus{}, false
	}
	defer resp.Body.Close()
	var st euclidStatus
	if json.NewDecoder(resp.Body).Decode(&st) != nil {
		return euclidStatus{}, false
	}
	return st, true
}

func cmdEuclidInit(repoToo bool) {
	main := captaincode.MainBrainPath()
	created, err := captaincode.Scaffold(main, "main")
	if err != nil {
		fatal(err)
	}
	report := func(root string, files []string) {
		if len(files) == 0 {
			fmt.Printf("  ✓ %s already initialized\n", root)
			return
		}
		fmt.Printf("  • %s: created %d files\n", root, len(files))
	}
	fmt.Println("Euclid main brain (never committed):")
	report(main, created)
	handle := captaincode.DeveloperHandle()
	if _, err := os.Stat(filepath.Join(main, "handle")); err != nil {
		_ = os.WriteFile(filepath.Join(main, "handle"), []byte(handle+"\n"), 0o644)
	}
	fmt.Printf("  handle: %s (edit %s to change)\n", handle, filepath.Join(main, "handle"))
	if repoToo {
		cwd := euclidCwd()
		repo := captaincode.RepoRoot(cwd)
		if repo == "" {
			fatal(fmt.Errorf("%s is not inside a git repository", cwd))
		}
		shared := filepath.Join(repo, ".euclid")
		fmt.Printf("Repo brain (local, gitignored) in %s:\n", repo)
		files, err := captaincode.Scaffold(shared, "repo")
		if err != nil {
			fatal(err)
		}
		report(shared, files)
		dev := filepath.Join(shared, "developers", handle)
		files, err = captaincode.Scaffold(dev, "developer")
		if err != nil {
			fatal(err)
		}
		report(dev, files)
		fmt.Println("  local only — gitignored; recreate with `captain euclid init --repo` on a fresh clone.")
		// A brain that knows nothing about its repo helps nobody: fill VISION,
		// MAP and BRAIN from the repo's own docs. Needs the brain for the model
		// call; when it is down, say how to do it later rather than fail init.
		if len(files) > 0 || len(created) > 0 {
			bootstrapNow(repo)
		}
	}
	if changed, err := captaincode.EnsureEuclidMCP(captaincode.OpencodeConfigPath(), captainExecutable()); err != nil {
		fmt.Fprintf(os.Stderr, "opencode.jsonc: %v\n", err)
	} else if changed {
		fmt.Println("  • registered the euclid MCP server in opencode.jsonc (euclid_search/read_register/recent_runs/status) - recycle `opencode serve` and relaunch the TUI to load it")
	}
	fmt.Println("\nCaptain now injects Euclid orientation into worker prompts for this project and journals every run into your write brain (the brain reads brains live - no restart needed).")
}

// captainExecutable is the absolute path opencode should spawn for the MCP
// server (the serve process may not share this shell's PATH).
func captainExecutable() string {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			return real
		}
		return exe
	}
	return "captain"
}

// brainCallError explains a memory command that got no reply. Only a refused
// connection means the brain is down. Once the brain has the request it
// finishes the work without the client, and "not running" made the operator
// restart a healthy brain and run the command again (2026-12-17).
func brainCallError(err error) error {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("the brain is not running (%v) - distillation needs a leg; start `captain brain` first", err)
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return fmt.Errorf("could not reach the brain (%v) - check CAPTAIN_BRAIN_URL", err)
	}
	return fmt.Errorf("no reply from the brain (%v) - if the brain took the request, the work may have finished or may still be running: check `captain euclid status` and the registers before running it again", err)
}

// errBrainReplyCut: the brain answered 200, then its report stopped partway.
var errBrainReplyCut = errors.New("the brain's reply was cut off")

// readBrainReport reads the report out of a distill or bootstrap reply, or the
// brain's reason when it refused. The brain sends its 200 only once the work
// is done, so a report cut off after it is no success to stay silent about:
// the registers may already be written (2026-12-19).
func readBrainReport(resp *http.Response) (string, error) {
	raw, err := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", errors.New(brainErrorText(resp.StatusCode, raw))
	}
	var out struct {
		Report string `json:"report"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		return "", fmt.Errorf("%w (%v) - the work may have finished: check `captain euclid status` and the registers before running it again", errBrainReplyCut, err)
	}
	return out.Report, nil
}

// bootstrapNow asks the running brain to fill a fresh repo brain's strategy
// registers from the repository's docs. Best effort: init must not depend on
// the brain being up.
func bootstrapNow(repo string) {
	body, _ := json.Marshal(map[string]any{"apply": true})
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Post(brainURL()+"/v1/euclid/bootstrap", "application/json", bytes.NewReader(body))
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			fmt.Printf("  • bootstrap skipped (brain not running): later, from %s: captain euclid bootstrap --apply\n", repo)
			return
		}
		fmt.Printf("  • bootstrap: %v\n", brainCallError(err))
		return
	}
	defer resp.Body.Close()
	report, err := readBrainReport(resp)
	if errors.Is(err, errBrainReplyCut) {
		fmt.Printf("  • bootstrap: %v\n", err)
		return
	}
	if err != nil {
		fmt.Printf("  • bootstrap failed: %v\n", err)
		return
	}
	fmt.Print("  • bootstrapped from the repo's docs:\n")
	for _, l := range strings.Split(strings.TrimSpace(report), "\n") {
		fmt.Println("    " + l)
	}
}
