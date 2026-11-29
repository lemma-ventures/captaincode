package captaincode

import (
	"fmt"

	"github.com/lemma-ventures/captaincode/internal/presence"
)

// Automatic linking follows the presence labels. A presence label is
// already the owner's opt-in for a folder (`captain presence link`); with
// automatic linking on, every labelled folder is also linked to the hub, in
// one mode, without `captain link add` for each. Removing a label, or
// turning automatic linking off, unlinks it again. Folders linked one by
// one keep their own mode.

// LinkAutoMode is the mode presence-labelled folders are linked in, or ""
// when automatic linking is off.
func LinkAutoMode() (string, error) {
	s, err := linkRead()
	if err != nil {
		return "", err
	}
	return s.Auto, nil
}

// LinkSetAuto turns automatic linking on in a mode, or off with "".
func LinkSetAuto(mode string) error {
	if mode != "" && mode != LinkModeActive && mode != LinkModeQueue {
		return fmt.Errorf("automatic link mode must be %q, %q or off", LinkModeQueue, LinkModeActive)
	}
	_, err := linkUpdate(true, func(s *linkState) error {
		s.Auto = mode
		return nil
	})
	return err
}

// linkPresenceRoots lists the canonical roots of the presence-labelled
// folders that still exist. A label whose folder is gone is skipped, not an
// error: it cannot receive anything.
func linkPresenceRoots() ([]string, error) {
	c, err := presence.DefaultStore().Read()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(c.Folders))
	for _, dir := range c.Folders {
		if root, err := LinkCanonicalRoot(dir); err == nil {
			out = append(out, root)
		}
	}
	return out, nil
}
