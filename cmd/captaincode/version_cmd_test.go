package main

import (
	"bytes"
	"runtime/debug"
	"testing"
)

func TestIsVersionWord(t *testing.T) {
	for _, w := range []string{"version", "--version", "-version", "-v"} {
		if !isVersionWord(w) {
			t.Errorf("isVersionWord(%q) = false, want true", w)
		}
	}
	for _, w := range []string{"versions", "fix the version check", "", "-verbose"} {
		if isVersionWord(w) {
			t.Errorf("isVersionWord(%q) = true, want false", w)
		}
	}
}

func TestWriteVersion(t *testing.T) {
	info := &debug.BuildInfo{GoVersion: "go1.26.0", Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "8ea13aa0123456789abcdef"},
		{Key: "vcs.time", Value: "2026-11-28T09:00:00Z"},
		{Key: "vcs.modified", Value: "true"},
	}}
	var b bytes.Buffer
	writeVersion(&b, info)
	want := "captain 8ea13aa01234 (modified) 2026-11-28T09:00:00Z go1.26.0\n"
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}

	b.Reset()
	writeVersion(&b, &debug.BuildInfo{GoVersion: "go1.26.0"})
	if b.String() != "captain unknown go1.26.0\n" {
		t.Errorf("no vcs settings: got %q", b.String())
	}

	b.Reset()
	writeVersion(&b, nil)
	if b.String() != "captain: no build info in this binary\n" {
		t.Errorf("nil info: got %q", b.String())
	}
}
