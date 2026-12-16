package captaincode

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var whenClaimKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ClaimWhen(key string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("cannot locate the /when request store")
	}
	return claimWhenAt(filepath.Join(home, ".captaincode", "when-claims"), key)
}

func claimWhenAt(dir, key string) error {
	if !whenClaimKey.MatchString(key) {
		return fmt.Errorf("invalid /when request key")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("cannot create the /when request store")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("cannot open the /when request store")
	}
	defer root.Close()
	f, err := root.OpenFile(key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return fmt.Errorf("this /when request was already accepted; inspect /repeat status or send a new turn to rearm it")
	}
	if err != nil {
		return fmt.Errorf("cannot claim the /when request")
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil || closeErr != nil {
		return fmt.Errorf("cannot save the /when request claim")
	}
	d, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("cannot sync the /when request store")
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("cannot sync the /when request store")
	}
	return nil
}
