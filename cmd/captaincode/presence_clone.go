package main

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	pres "github.com/lemma-ventures/captaincode/internal/presence"
)

// `captain presence link <label> <folder|git-remote> [--into <root>]`.
//
// A folder is linked as it is. A git remote is cloned first, into one of the
// roots the owner allowed with `captain presence allow-root`, under the
// repository's own name, and that folder is linked. So a repository that is
// not checked out on this machine yet can be offered in one command. The
// clone runs in the owner's terminal, with its credentials and keychain, and
// only over https or ssh. A folder that already holds a clone of the same
// remote is linked without cloning again.

const presenceLinkUsage = "usage: captain presence link <label> <folder|git-remote> [--into <root>]"

func presenceLinkArgs(args []string) (label, target, into string, err error) {
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--into":
			if i+1 >= len(args) {
				return "", "", "", fmt.Errorf(presenceLinkUsage)
			}
			into = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--into="):
			into = strings.TrimPrefix(args[i], "--into=")
		default:
			rest = append(rest, args[i])
		}
	}
	if len(rest) != 2 || !pres.ValidLabel(rest[0]) {
		return "", "", "", fmt.Errorf(presenceLinkUsage)
	}
	return rest[0], rest[1], into, nil
}

// scpRemote is git's short ssh form, user@host:owner/repository.
var scpRemote = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[A-Za-z0-9._~][^\s]*$`)

// presenceRemote says whether target names a git remote rather than a folder,
// and refuses a remote that git would reach by anything but https or ssh
// (file://, ext:: and the like run or read local things).
func presenceRemote(target string) (bool, error) {
	if strings.HasPrefix(target, "-") {
		return false, fmt.Errorf("folder or remote may not start with -")
	}
	if strings.Contains(target, "::") {
		return true, fmt.Errorf("only https and ssh remotes can be cloned")
	}
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "https" && u.Scheme != "ssh") || u.Host == "" {
			return true, fmt.Errorf("only https and ssh remotes can be cloned")
		}
		return true, nil
	}
	if scpRemote.MatchString(target) {
		if _, err := os.Stat(target); err != nil {
			return true, nil
		}
	}
	return false, nil
}

var repoNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// presenceRepoName is the folder a clone goes to: the remote's last path
// element without ".git".
func presenceRepoName(remote string) (string, error) {
	path := remote
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" {
		path = u.Path
	} else if i := strings.Index(remote, ":"); i >= 0 {
		path = remote[i+1:]
	}
	path = strings.TrimSuffix(strings.TrimRight(path, "/"), ".git")
	name := path[strings.LastIndex(path, "/")+1:]
	if !repoNameRe.MatchString(name) || name == "." || name == ".." {
		return "", fmt.Errorf("cannot tell the repository's name from %s", remote)
	}
	return name, nil
}

// presenceCloneRoot picks the allowed root a clone goes into: the one named
// with --into, or the only one there is.
func presenceCloneRoot(roots map[string]string, into string) (string, error) {
	all := make([]string, 0, len(roots))
	for _, r := range roots {
		all = append(all, filepath.Clean(r))
	}
	sort.Strings(all)
	if into != "" {
		abs, err := filepath.Abs(into)
		if err != nil {
			return "", err
		}
		for _, r := range all {
			if r == filepath.Clean(abs) {
				return r, nil
			}
		}
		return "", fmt.Errorf("%s is not an allowed root (captain presence allow-root %s)", into, into)
	}
	switch len(all) {
	case 0:
		return "", fmt.Errorf("no root to clone into: run captain presence allow-root <dir> first")
	case 1:
		return all[0], nil
	}
	return "", fmt.Errorf("several allowed roots: choose one with --into (%s)", strings.Join(all, ", "))
}

// gitClone and gitOrigin are variables so the tests run without a network.
var gitClone = func(remote, dest string) error {
	cmd := exec.Command("git", "clone", "--", remote, dest)
	cmd.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=https:ssh")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

var gitOrigin = func(dir string) string {
	out, err := exec.Command("git", "-C", dir, "config", "--get", "remote.origin.url").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func sameRemote(a, b string) bool {
	norm := func(s string) string { return strings.TrimSuffix(strings.TrimRight(s, "/"), ".git") }
	return norm(a) == norm(b)
}

// presenceLinkTarget links a folder, cloning it first when target is a remote.
func presenceLinkTarget(s *pres.Store, label, target, into string) error {
	remote, err := presenceRemote(target)
	if err != nil {
		return err
	}
	if !remote {
		if into != "" {
			return fmt.Errorf("--into is for a git remote, not a folder")
		}
		return presenceLinkFolder(s, label, target)
	}
	c, err := s.Read()
	if err != nil {
		return err
	}
	if old := c.Folders[label]; old != "" {
		if sameRemote(gitOrigin(old), target) {
			fmt.Printf("%s is already linked to %s\n", label, old)
			return nil
		}
		return fmt.Errorf("folder label already linked")
	}
	root, err := presenceCloneRoot(c.Roots, into)
	if err != nil {
		return err
	}
	name, err := presenceRepoName(target)
	if err != nil {
		return err
	}
	dest := filepath.Join(root, name)
	if _, err := os.Lstat(dest); err == nil {
		if !sameRemote(gitOrigin(dest), target) {
			return fmt.Errorf("%s exists and is not a clone of %s", dest, target)
		}
		fmt.Printf("%s is already a clone of %s\n", dest, target)
	} else {
		fmt.Printf("cloning %s into %s\n", target, dest)
		if err := gitClone(target, dest); err != nil {
			return fmt.Errorf("clone failed: %v", err)
		}
	}
	if err := presenceLinkFolder(s, label, dest); err != nil {
		return err
	}
	fmt.Printf("linked %s to %s\n", label, dest)
	return nil
}

func presenceLinkFolder(s *pres.Store, label, folder string) error {
	dir, e := filepath.Abs(folder)
	if e != nil {
		return e
	}
	dir, e = filepath.EvalSymlinks(dir)
	if e != nil {
		return fmt.Errorf("folder not found (to clone a repository, give its https or ssh remote)")
	}
	st, e := os.Stat(dir)
	if e != nil || !st.IsDir() {
		return fmt.Errorf("folder not found")
	}
	return s.Update(func(c *pres.Config) error {
		if c.Folders == nil {
			c.Folders = map[string]string{}
		}
		if old := c.Folders[label]; old != "" && old != dir {
			return fmt.Errorf("folder label already linked")
		}
		c.Folders[label] = dir
		return nil
	})
}
