package main

import (
	"path/filepath"
	"testing"
	"time"
)

// A folder's last_active is its latest prompt, its subfolders' included,
// rounded down to the minute. Another folder's prompt does not count, nor a
// sibling whose name only starts the same.
func TestBrainLastActive(t *testing.T) {
	b := &brain{}
	root := filepath.Join(t.TempDir(), "repo-a")
	if got := b.lastActive(root); got != 0 {
		t.Fatalf("no prompt yet: %d", got)
	}
	at := time.Unix(1_800_000_075, 0)
	b.markActive(root, at.Add(-time.Hour))
	b.markActive(filepath.Join(root, "docs"), at)
	b.markActive(root+"-other", at.Add(time.Hour))
	b.markActive(filepath.Join(filepath.Dir(root), "repo-b"), at.Add(2*time.Hour))
	b.markActive("", at.Add(3*time.Hour))
	if got, want := b.lastActive(root), int64(1_800_000_060); got != want {
		t.Fatalf("lastActive = %d, want %d", got, want)
	}
}
