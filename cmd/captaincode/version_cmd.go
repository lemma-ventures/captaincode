package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// isVersionWord reports whether a first argument asks for the build's version. Without this
// check, `captain version` is an unknown word, so it becomes a task and a worker is sent.
func isVersionWord(s string) bool {
	switch s {
	case "version", "--version", "-version", "-v":
		return true
	}
	return false
}

// cmdVersion prints the revision this binary was built from, read from the Go build info.
// It opens no ledger and starts no worker.
func cmdVersion() {
	info, _ := debug.ReadBuildInfo()
	writeVersion(os.Stdout, info)
}

func writeVersion(w io.Writer, info *debug.BuildInfo) {
	if info == nil {
		fmt.Fprintln(w, "captain: no build info in this binary")
		return
	}
	rev, when, dirty := "unknown", "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			when = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	line := "captain " + rev
	if dirty {
		line += " (modified)"
	}
	if when != "" {
		line += " " + when
	}
	fmt.Fprintln(w, line+" "+info.GoVersion)
}
