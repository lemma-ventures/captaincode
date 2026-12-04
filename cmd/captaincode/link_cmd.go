package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// cmdLink manages the connection to one hub: `captain link add` offers a
// folder, `captain link pair` pairs this machine with a hub and waits for the
// code the user typed on the web, `captain link off` and `captain link unpair`
// take each back, and `captain link status` shows the local state. Pairing
// needs the network and nothing else does; the brain still opens outbound
// connections only (roadmap row F6).
func cmdLink(args []string) {
	if e := runLink(args); e != nil {
		fatal(e)
	}
}

func linkTerminal() error {
	if os.Getenv(captaincode.SentTurnEnv) == "1" || os.Getenv("CAPTAIN_JAILED") == "1" || os.Getenv(captaincode.GuardEnv) == "1" {
		return fmt.Errorf("only a terminal changes which folders are linked")
	}
	return nil
}

const linkUsage = "usage: captain link add <dir> [--queue] [--references off|note|run|auto] | references <dir> off|note|run|auto | references --default off|note|run|auto | auto queue|active|off | off [<dir>] | map <dir> <project-id> | unmap <dir> | pair [--ca <file>] [--wait <duration>] <hub-url> | unpair | status [--json]"

func runLink(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", linkUsage)
	}
	switch args[0] {
	case "add":
		if e := linkTerminal(); e != nil {
			return e
		}
		var dirs []string
		queue := false
		references := ""
		rest := args[1:]
		for i := 0; i < len(rest); i++ {
			arg := rest[i]
			if arg == "--queue" {
				queue = true
				continue
			}
			if arg == "--references" || strings.HasPrefix(arg, "--references=") {
				value, ok := strings.CutPrefix(arg, "--references=")
				if !ok {
					i++
					if i >= len(rest) {
						return fmt.Errorf("usage: captain link add <dir> --references off|note|run|auto")
					}
					value = rest[i]
				}
				if !captaincode.LinkReferencesValid(value) {
					return fmt.Errorf("usage: captain link add <dir> --references off|note|run|auto")
				}
				references = value
				continue
			}
			if strings.HasPrefix(arg, "-") && arg != "-" {
				return fmt.Errorf("usage: captain link add <dir> [--queue] [--references off|note|run|auto] (unknown flag %s)", arg)
			}
			dirs = append(dirs, arg)
		}
		if len(dirs) != 1 {
			return fmt.Errorf("usage: captain link add <dir> [--queue] [--references off|note|run|auto]")
		}
		mode := captaincode.LinkModeActive
		if queue {
			mode = captaincode.LinkModeQueue
		}
		folder, err := captaincode.LinkAdd(dirs[0], mode)
		if err != nil {
			return err
		}
		if references != "" {
			if folder, err = captaincode.LinkSetReferences(dirs[0], references); err != nil {
				return err
			}
			fmt.Printf("linked %s (%s, references %s)\n", filepath.Base(folder.Root), folder.Mode, folder.References)
			return nil
		}
		fmt.Printf("linked %s (%s)\n", filepath.Base(folder.Root), folder.Mode)
		return nil
	case "references":
		if e := linkTerminal(); e != nil {
			return e
		}
		if len(args) == 3 && (args[1] == "--default" || args[1] == "-default") {
			return linkReferencesDefault(args[2])
		}
		if len(args) == 2 && strings.HasPrefix(args[1], "--default=") {
			return linkReferencesDefault(strings.TrimPrefix(args[1], "--default="))
		}
		if len(args) != 3 || !captaincode.LinkReferencesValid(args[2]) {
			return fmt.Errorf("usage: captain link references <dir> off|note|run|auto | references --default off|note|run|auto")
		}
		folder, err := captaincode.LinkSetReferences(args[1], args[2])
		if err != nil {
			return err
		}
		switch folder.References {
		case captaincode.LinkReferencesOff:
			fmt.Printf("%s refuses references from the hub\n", filepath.Base(folder.Root))
		case captaincode.LinkReferencesRun:
			fmt.Printf("%s queues each reference as a turn for its open TUI (held when the injection screen flags it)\n", filepath.Base(folder.Root))
		case captaincode.LinkReferencesAuto:
			fmt.Printf("%s queues each reference for its open TUI, and runs it here as a sent turn when no TUI takes it (held when the injection screen flags it)\n", filepath.Base(folder.Root))
		default:
			fmt.Printf("%s holds each reference for you (captain inbox release starts it)\n", filepath.Base(folder.Root))
		}
		return nil
	case "off":
		if e := linkTerminal(); e != nil {
			return e
		}
		if len(args) > 2 {
			return fmt.Errorf("usage: captain link off [<dir>]")
		}
		dir := ""
		if len(args) == 2 {
			dir = args[1]
		}
		stopped, err := captaincode.LinkOff(dir)
		if err != nil {
			return err
		}
		switch stopped {
		case 0:
			fmt.Println("nothing was linked")
		case 1:
			fmt.Println("1 folder stopped listening")
		default:
			fmt.Printf("%d folders stopped listening\n", stopped)
		}
		return nil
	case "map", "unmap":
		if e := linkTerminal(); e != nil {
			return e
		}
		if (args[0] == "map" && len(args) != 3) || (args[0] == "unmap" && len(args) != 2) {
			return fmt.Errorf("usage: captain link map <dir> <project-id> | unmap <dir>")
		}
		var folder captaincode.LinkFolder
		var err error
		if args[0] == "map" {
			folder, err = captaincode.LinkMap(args[1], args[2])
		} else {
			folder, err = captaincode.LinkUnmap(args[1])
		}
		if err != nil {
			return err
		}
		if folder.ProjectID == "" {
			fmt.Printf("cleared the project mapping for %s\n", filepath.Base(folder.Root))
		} else {
			fmt.Printf("mapped %s to project %s\n", filepath.Base(folder.Root), folder.ProjectID)
		}
		return nil
	case "pair":
		if e := linkTerminal(); e != nil {
			return e
		}
		hubURL, caFile, wait, err := linkPairArgs(args[1:])
		if err != nil {
			return err
		}
		return linkPair(hubURL, caFile, wait)
	case "unpair":
		if e := linkTerminal(); e != nil {
			return e
		}
		if len(args) != 1 {
			return fmt.Errorf("usage: captain link unpair")
		}
		cleared, err := captaincode.LinkUnpair()
		if err != nil {
			return err
		}
		if cleared {
			fmt.Println("hub pin removed; the folders this machine offers are unchanged")
		} else {
			fmt.Println("no hub is paired with this machine")
		}
		return nil
	case "auto":
		if len(args) != 2 {
			return fmt.Errorf("usage: captain link auto queue|active|off")
		}
		mode := args[1]
		if mode == "off" {
			mode = ""
		} else if e := linkTerminal(); e != nil {
			return e
		}
		if err := captaincode.LinkSetAuto(mode); err != nil {
			return err
		}
		if mode == "" {
			fmt.Println("automatic linking off: only folders linked with captain link add stay linked")
			return nil
		}
		fmt.Printf("every folder with a presence label is now linked (%s); captain presence link adds one\n", mode)
		return nil
	case "status", "list":
		fs := flag.NewFlagSet("link status", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "print a machine-readable record")
		if e := fs.Parse(args[1:]); e != nil {
			return e
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("usage: captain link status [--json]")
		}
		return linkStatus(*asJSON)
	default:
		return fmt.Errorf("%s", linkUsage)
	}
}

// linkReferencesDefault sets the machine's references mode for every linked
// folder without its own, including folders linked later.
func linkReferencesDefault(mode string) error {
	if !captaincode.LinkReferencesValid(mode) {
		return fmt.Errorf("usage: captain link references --default off|note|run|auto")
	}
	if err := captaincode.LinkSetReferencesDefault(mode); err != nil {
		return err
	}
	switch mode {
	case captaincode.LinkReferencesOff:
		fmt.Println("linked folders without their own mode refuse references from the hub, folders linked later too")
	case captaincode.LinkReferencesRun:
		fmt.Println("linked folders without their own mode queue each reference as a turn for their open TUI, folders linked later too")
	case captaincode.LinkReferencesAuto:
		fmt.Println("linked folders without their own mode queue each reference for their open TUI, or run it here when none takes it, folders linked later too")
	default:
		fmt.Println("linked folders without their own mode hold each reference for you, folders linked later too")
	}
	return nil
}

// linkPairArgs reads the pairing flags in any order, then the one hub url.
// --ca adds a local certificate authority, which is how a test server or a
// hub on a private network is trusted without turning off verification, and
// --wait bounds how long the command polls for the approval.
func linkPairArgs(args []string) (hubURL, caFile string, wait time.Duration, err error) {
	wait = 4 * time.Minute
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value := arg, ""
		if cut := strings.Index(arg, "="); strings.HasPrefix(arg, "--") && cut > 2 {
			name, value = arg[:cut], arg[cut+1:]
		}
		switch name {
		case "--ca":
			if value == "" {
				i++
				if i >= len(args) || strings.HasPrefix(args[i], "-") {
					return "", "", 0, fmt.Errorf("usage: captain link pair --ca expects a file")
				}
				value = args[i]
			}
			caFile = value
		case "--wait":
			if value == "" {
				i++
				if i >= len(args) {
					return "", "", 0, fmt.Errorf("usage: captain link pair --wait takes a duration such as 30s or 4m")
				}
				value = args[i]
			}
			parsed, parseErr := time.ParseDuration(value)
			if parseErr != nil || parsed < 0 {
				return "", "", 0, fmt.Errorf("usage: captain link pair --wait takes a duration such as 30s or 4m")
			}
			wait = parsed
		case "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		default:
			if strings.HasPrefix(arg, "-") && arg != "-" {
				return "", "", 0, fmt.Errorf("usage: captain link pair [--ca <file>] [--wait <duration>] <hub-url> (unknown flag %s)", arg)
			}
			positional = append(positional, arg)
		}
	}
	if len(positional) != 1 || strings.TrimSpace(positional[0]) == "" {
		return "", "", 0, fmt.Errorf("usage: captain link pair [--ca <file>] [--wait <duration>] <hub-url>")
	}
	return positional[0], caFile, wait, nil
}

// linkPair pairs this machine, prints the code to approve on the web, and
// waits. A deadline or a Ctrl-C stops the waiting, not the pairing: the code
// stays valid until its own window closes.
func linkPair(hubURL, caFile string, wait time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	hub, reused, err := captaincode.LinkPair(ctx, hubURL, caFile)
	if err != nil {
		return err
	}
	if reused {
		fmt.Printf("keeping the live pairing for %s\n", hub.URL)
	}
	fmt.Printf("hub: %s\n", hub.URL)
	fmt.Printf("pairing code: %s\n", hub.Code)
	if page, err := captaincode.LinkApprovalURL(hub.URL); err == nil {
		fmt.Printf("approve it at: %s\n", page)
	}
	fmt.Printf("window closes: %s\n", time.Unix(hub.ExpiresAt, 0).UTC().Format(time.RFC3339))
	if wait > 0 {
		fmt.Println("waiting for approval; press Ctrl-C to stop")
	}
	status, err := captaincode.LinkPairWait(ctx, caFile, wait, nil)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Println("stopped; the pairing is still live until its window closes")
			return nil
		}
		return err
	}
	switch status {
	case captaincode.LinkPairApproved:
		fmt.Println("paired")
	case captaincode.LinkPairExpired:
		return fmt.Errorf("the pairing window closed; run captain link pair again")
	default:
		fmt.Println("still pending; run captain link pair again to keep waiting, or captain link status to look it up")
	}
	return nil
}

type linkStatusFolder struct {
	Label     string `json:"label"`
	Mode      string `json:"mode"`
	AddedAt   string `json:"added_at,omitempty"`
	Root      string `json:"root"`
	ProjectID string `json:"project_id,omitempty"`
	Presence  bool   `json:"presence,omitempty"` // linked through its presence label
	// References is the folder's references mode: off, note or run.
	References string `json:"references"`
}

type linkStatusHub struct {
	URL          string `json:"url"`
	Key          string `json:"key"`
	State        string `json:"state"`
	Code         string `json:"code,omitempty"`
	WindowCloses string `json:"window_closes,omitempty"`
	ApprovedAt   string `json:"approved_at,omitempty"`
	ApproveAt    string `json:"approve_at,omitempty"`
}

type linkStatusRecord struct {
	Key       string         `json:"key"`
	MachineID string         `json:"machine_id"`
	Hub       *linkStatusHub `json:"hub,omitempty"`
	Linked    int            `json:"linked"`
	Auto      string         `json:"auto,omitempty"`
	// ReferencesDefault is the references mode of a linked folder without
	// its own.
	ReferencesDefault string             `json:"references_default"`
	Folders           []linkStatusFolder `json:"folders"`
}

// linkHubView is the local hub record as a status line: the pinned key, the
// pairing state and, while the code is live, where to type it. The state is
// decided here from the stored times; status never calls the hub.
func linkHubView() (*linkStatusHub, error) {
	hub, has, err := captaincode.LinkHubState()
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, nil
	}
	view := &linkStatusHub{URL: hub.URL, Code: hub.Code}
	if fingerprint, err := captaincode.LinkHubFingerprint(hub.PublicKey); err == nil {
		view.Key = fingerprint
	} else {
		view.Key = "unreadable"
	}
	switch {
	case hub.ApprovedAt > 0:
		view.State = captaincode.LinkPairApproved
		view.ApprovedAt = time.Unix(hub.ApprovedAt, 0).UTC().Format(time.RFC3339)
		view.Code = ""
	case time.Now().Unix() > hub.ExpiresAt:
		view.State = captaincode.LinkPairExpired
		view.Code = ""
	default:
		view.State = captaincode.LinkPairPending
		view.WindowCloses = time.Unix(hub.ExpiresAt, 0).UTC().Format(time.RFC3339)
		if page, err := captaincode.LinkApprovalURL(hub.URL); err == nil {
			view.ApproveAt = page
		}
	}
	return view, nil
}

// linkStatus is a local report. The root is displayed as itself: a path may
// leave this machine only as a label, and only in a signed message, which
// nothing sends yet.
func linkStatus(asJSON bool) error {
	identity, machineID := "not created", "unconfigured"
	priv, err := captaincode.LoadLinkKey()
	switch {
	case err == nil:
		identity = captaincode.LinkFingerprint(priv.Public().(ed25519.PublicKey))
	case os.IsNotExist(err):
	default:
		return err
	}
	if id, err := captaincode.LinkMachineID(); err == nil {
		machineID = id
	}
	folders, err := captaincode.LinkFolders()
	if err != nil {
		return err
	}
	list := make([]linkStatusFolder, 0, len(folders))
	for _, folder := range folders {
		added := time.Unix(folder.AddedAt, 0).UTC().Format(time.RFC3339)
		if folder.Presence {
			added = ""
		}
		list = append(list, linkStatusFolder{
			Label:      filepath.Base(folder.Root),
			Mode:       folder.Mode,
			AddedAt:    added,
			Root:       folder.Root,
			ProjectID:  folder.ProjectID,
			Presence:   folder.Presence,
			References: folder.References,
		})
	}
	refsDefault, err := captaincode.LinkReferencesDefault()
	if err != nil {
		return err
	}
	auto, err := captaincode.LinkAutoMode()
	if err != nil {
		return err
	}
	hub, err := linkHubView()
	if err != nil {
		return err
	}
	if asJSON {
		record := linkStatusRecord{Key: identity, MachineID: machineID, Hub: hub, Linked: len(list), Auto: auto, ReferencesDefault: refsDefault, Folders: list}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(record)
	}
	fmt.Printf("link key: %s\n", identity)
	fmt.Printf("machine id: %s\n", machineID)
	if hub != nil {
		fmt.Printf("hub: %s (%s)\n", hub.URL, hub.State)
		fmt.Printf("hub key: %s\n", hub.Key)
		switch hub.State {
		case captaincode.LinkPairPending:
			fmt.Printf("pairing code: %s, valid until %s\n", hub.Code, hub.WindowCloses)
			fmt.Printf("approve it at: %s\n", hub.ApproveAt)
		case captaincode.LinkPairExpired:
			fmt.Printf("the pairing window closed; run captain link pair %s again\n", hub.URL)
		default:
			fmt.Printf("paired since %s\n", hub.ApprovedAt)
		}
	}
	if auto != "" {
		fmt.Printf("automatic linking: %s (every folder with a presence label)\n", auto)
	}
	fmt.Printf("references default: %s (a linked folder without its own mode)\n", refsDefault)
	fmt.Printf("linked folders: %d\n", len(list))
	for _, folder := range list {
		project := folder.ProjectID
		if project == "" {
			project = "-"
		}
		how := ""
		if folder.Presence {
			how = "  (presence label)"
		}
		fmt.Printf("  %-24s %-6s refs:%-4s %-32s %s%s\n", folder.Label, folder.Mode, folder.References, project, folder.Root, how)
	}
	return nil
}
