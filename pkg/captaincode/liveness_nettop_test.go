package captaincode

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestOrphanNettopPIDsPicksOnlyLaunchdChildrenOfThisUser(t *testing.T) {
	ps := strings.Join([]string{
		" 6853     1   501 nettop -P -L 1 -n -x -J bytes_in bytes_out -p",      // argv rewritten by nettop
		" 7001     1   501 nettop -P -L 1 -n -x -J bytes_in,bytes_out -p 4242", // intact
		" 7002  6335   501 nettop -P -L 1 -n -x -J bytes_in,bytes_out -p 4242", // brain still owns it
		" 7003     1   502 nettop -P -L 1 -n -x -J bytes_in,bytes_out -p 4242", // another user
		" 7004     1   501 nettop -P -L 5 -J bytes_in",                         // a person's own nettop
		" 7005     1   501 /usr/bin/ssh -N example-host",                             // unrelated orphan
		"garbage",
	}, "\n")
	got := orphanNettopPIDs(ps, 501)
	if want := []int{6853, 7001}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphanNettopPIDs = %v, want %v", got, want)
	}
}

// fakeNettop puts a "nettop" running body first on PATH for the test.
func fakeNettop(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nettop"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestNettopWatchdogReturnsAtOnceWhenNettopExits(t *testing.T) {
	fakeNettop(t, `echo "time,bytes_in,bytes_out"; echo "x.$5,10,20"`)
	start := time.Now()
	out, err := exec.Command("/bin/sh", "-c", nettopWatchdog(30), "sh", "a", "b").Output()
	if err != nil {
		t.Fatalf("watchdog: %v", err)
	}
	if !strings.Contains(string(out), "bytes_in") {
		t.Fatalf("output = %q", out)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a finished sample took %v: the watcher holds the output pipe", d)
	}
}

func TestNettopWatchdogKillsAHungNettopWithoutTheCaller(t *testing.T) {
	fakeNettop(t, `while :; do :; done`)
	start := time.Now()
	// No context deadline: only the shell watchdog can end this.
	err := exec.Command("/bin/sh", "-c", nettopWatchdog(1), "sh").Run()
	if err == nil {
		t.Fatal("a killed nettop reported success")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("hung nettop lived %v, want about 1s", d)
	}
}
