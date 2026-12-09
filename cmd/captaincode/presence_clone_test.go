package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	pres "github.com/lemma-ventures/captaincode/internal/presence"
)

func TestPresenceRemoteTellsRemotesFromFolders(t *testing.T) {
	for target, want := range map[string]bool{
		"https://github.com/example/tools.git": true,
		"ssh://git@github.com/example/tools":   true,
		"git@github.com:example/tools.git":     true,
		"/Users/me/Gits/tools":                 false,
		"tools":                                false,
		"./tools":                              false,
	} {
		got, err := presenceRemote(target)
		if err != nil || got != want {
			t.Errorf("%s: remote %v, %v; want %v", target, got, err, want)
		}
	}
	for _, bad := range []string{"file:///tmp/x", "ext::sh -c touch% /tmp/pwned", "http://example.com/x.git", "--upload-pack=touch /tmp/x", "https:///nohost"} {
		if _, err := presenceRemote(bad); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestPresenceRepoName(t *testing.T) {
	for remote, want := range map[string]string{
		"https://github.com/example/tools.git": "tools",
		"https://github.com/example/tools/":    "tools",
		"git@github.com:example/tools.git":     "tools",
		"ssh://git@host:22/group/sub/tools":    "tools",
	} {
		if got, err := presenceRepoName(remote); err != nil || got != want {
			t.Errorf("%s: %q, %v", remote, got, err)
		}
	}
	for _, bad := range []string{"https://github.com/", "git@host:..", "https://github.com/example/.git"} {
		if _, err := presenceRepoName(bad); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestPresenceCloneRoot(t *testing.T) {
	if _, err := presenceCloneRoot(nil, ""); err == nil || !strings.Contains(err.Error(), "allow-root") {
		t.Errorf("no root: %v", err)
	}
	one := map[string]string{"a": "/r/one"}
	if got, err := presenceCloneRoot(one, ""); err != nil || got != "/r/one" {
		t.Errorf("one root: %q %v", got, err)
	}
	two := map[string]string{"a": "/r/one", "b": "/r/two"}
	if _, err := presenceCloneRoot(two, ""); err == nil || !strings.Contains(err.Error(), "--into") {
		t.Errorf("two roots without --into: %v", err)
	}
	if got, err := presenceCloneRoot(two, "/r/two"); err != nil || got != "/r/two" {
		t.Errorf("--into: %q %v", got, err)
	}
	if _, err := presenceCloneRoot(two, "/elsewhere"); err == nil {
		t.Error("--into outside the allowed roots was accepted")
	}
}

// A remote is cloned into the allowed root and linked; a second call finds
// the clone and links nothing new; a folder of another remote is refused.
func TestPresenceLinkClonesARemote(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Gits")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &pres.Store{Path: filepath.Join(home, "presence.json")}
	if err := s.AllowRoot(root); err != nil {
		t.Fatal(err)
	}
	origins := map[string]string{}
	clones := 0
	resolved := func(dir string) string { r, _ := filepath.EvalSymlinks(dir); return r }
	realClone, realOrigin := gitClone, gitOrigin
	gitClone, gitOrigin = func(remote, dest string) error {
		clones++
		if err := os.Mkdir(dest, 0o700); err != nil {
			return err
		}
		origins[resolved(dest)] = remote
		return nil
	}, func(dir string) string { return origins[resolved(dir)] }
	t.Cleanup(func() { gitClone, gitOrigin = realClone, realOrigin })

	remote := "git@github.com:example/tools.git"
	if err := presenceLinkTarget(s, "tools", remote, ""); err != nil {
		t.Fatal(err)
	}
	if err := presenceLinkTarget(s, "tools", remote, ""); err != nil {
		t.Fatalf("linking the same remote again: %v", err)
	}
	c, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(root, "tools"))
	if c.Folders["tools"] != want || clones != 1 {
		t.Errorf("linked %q after %d clones, want %q after 1", c.Folders["tools"], clones, want)
	}
	if err := presenceLinkTarget(s, "other", "https://github.com/someone-else/tools", ""); err == nil {
		t.Error("a folder holding another remote's clone was linked")
	}
	if err := presenceLinkTarget(s, "missing", filepath.Join(home, "nowhere"), ""); err == nil ||
		!strings.Contains(err.Error(), "remote") {
		t.Errorf("a missing folder: %v", err)
	}
}
