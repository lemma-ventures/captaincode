package captaincode

import (
	"path/filepath"
	"testing"

	"github.com/lemma-ventures/captaincode/internal/presence"
)

func TestAutoLinkFollowsPresenceLabels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	labelled, explicit, gone := t.TempDir(), t.TempDir(), filepath.Join(home, "gone")
	if err := presence.DefaultStore().Update(func(c *presence.Config) error {
		c.Folders = map[string]string{"oak": labelled, "elm": explicit, "old": gone}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := LinkAdd(explicit, LinkModeActive); err != nil {
		t.Fatal(err)
	}

	// Off: only the folder linked one by one.
	folders, err := LinkFolders()
	if err != nil || len(folders) != 1 {
		t.Fatalf("auto off: %v %+v", err, folders)
	}
	if _, ok := LinkMode(labelled); ok {
		t.Fatal("a labelled folder is linked while automatic linking is off")
	}

	if err := LinkSetAuto(LinkModeQueue); err != nil {
		t.Fatal(err)
	}
	folders, err = LinkFolders()
	if err != nil || len(folders) != 2 {
		t.Fatalf("auto on: %v %+v", err, folders)
	}
	if mode, ok := LinkMode(labelled); !ok || mode != LinkModeQueue {
		t.Fatalf("labelled folder: %q %v", mode, ok)
	}
	// A folder linked one by one keeps its own mode, and is listed once.
	if mode, ok := LinkMode(explicit); !ok || mode != LinkModeActive {
		t.Fatalf("explicit folder: %q %v", mode, ok)
	}
	for _, f := range folders {
		root, _ := LinkCanonicalRoot(labelled)
		if f.Root == root && !f.Presence {
			t.Fatal("the labelled folder is not marked as linked through presence")
		}
	}

	// Never written: the stored registry still holds only the explicit link.
	state, err := linkRead()
	if err != nil || len(state.Folders) != 1 || state.Auto != LinkModeQueue {
		t.Fatalf("stored: %v %+v", err, state)
	}

	if err := LinkSetAuto("active!"); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
	if err := LinkSetAuto(""); err != nil {
		t.Fatal(err)
	}
	if _, ok := LinkMode(labelled); ok {
		t.Fatal("turning automatic linking off left the labelled folder linked")
	}
}
