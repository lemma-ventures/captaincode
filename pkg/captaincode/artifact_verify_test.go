package captaincode

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func withLookPath(t *testing.T, found ...string) {
	t.Helper()
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(name string) (string, error) {
		for _, f := range found {
			if f == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestRepoVerifyFileOverridesTheManifest(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pyproject.toml", "")
	writeFile(t, dir, ".captaincode/verify", "# own gate\n\npython3 -B -m unittest discover -s tests\n")
	cmd, ok := detectTestCommand(dir)
	if !ok || cmd != "python3 -B -m unittest discover -s tests 2>&1" {
		t.Fatalf("got %q %v", cmd, ok)
	}
}

func TestRepoVerifyOffRunsNoCheck(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pyproject.toml", "")
	writeFile(t, dir, ".captaincode/verify", "# suite needs 110 minutes\nOFF\n")
	if cmd, ok := detectTestCommand(dir); ok {
		t.Fatalf("off still ran %q", cmd)
	}
}

func TestAnEmptyRepoVerifyFileSetsNothing(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module x\n")
	writeFile(t, dir, ".captaincode/verify", "# nothing yet\n\n")
	if cmd, ok := detectTestCommand(dir); !ok || cmd != "go test ./... 2>&1" {
		t.Fatalf("got %q %v", cmd, ok)
	}
}

func TestPythonFallsBackToPython3(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pyproject.toml", "")
	withLookPath(t, "python3")
	if cmd, _ := detectTestCommand(dir); cmd != "python3 -m pytest 2>&1" {
		t.Fatalf("got %q", cmd)
	}
	if v := detectedOpenShellVerify(dir); len(v) != 3 || v[0] != "python3" {
		t.Fatalf("openshell argv %v", v)
	}
	withLookPath(t, "python", "python3")
	if cmd, _ := detectTestCommand(dir); cmd != "python -m pytest 2>&1" {
		t.Fatalf("python present: got %q", cmd)
	}
	withLookPath(t)
	if cmd, _ := detectTestCommand(dir); cmd != "python -m pytest 2>&1" {
		t.Fatalf("neither present: got %q", cmd)
	}
}
