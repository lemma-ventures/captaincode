package captaincode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const whenResponseLimit = 64 * 1024

type whenBuffer struct{ bytes.Buffer }

func (b *whenBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > whenResponseLimit {
		return 0, fmt.Errorf("condition response exceeds 64 KiB")
	}
	return b.Buffer.Write(p)
}

func CheckWhenGitHubBranch(ctx context.Context, spec WhenSpec) (bool, error) {
	if !validWhenTarget(spec.Repository, spec.Branch) {
		return false, fmt.Errorf("invalid GitHub branch target")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	endpoint := "repos/" + spec.Repository + "/git/ref/heads/" + url.PathEscape(spec.Branch)
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "--method", "GET", "--include", "--", endpoint)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		switch key {
		case "GH_DEBUG", "DEBUG", "GH_HOST", "GH_REPO", "GH_FORCE_TTY", "GH_PAGER", "PAGER", "GH_PROMPT_DISABLED":
			continue
		}
		cmd.Env = append(cmd.Env, value)
	}
	cmd.Env = append(cmd.Env, "GH_PROMPT_DISABLED=1", "GH_PAGER=cat")
	var output whenBuffer
	cmd.Stdout, cmd.Stderr = &output, io.Discard
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return readWhenGitHubResponse(output.Bytes(), err, spec.Branch)
}

var whenSHA = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func readWhenGitHubResponse(raw []byte, commandErr error, branch string) (bool, error) {
	if len(raw) > whenResponseLimit {
		return false, fmt.Errorf("condition response exceeds 64 KiB")
	}
	response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(raw)), nil)
	if err != nil {
		return false, fmt.Errorf("GitHub branch check failed; check gh authentication and connectivity")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if response.StatusCode != http.StatusOK || commandErr != nil {
		return false, fmt.Errorf("GitHub branch check failed (HTTP %d)", response.StatusCode)
	}
	var ref struct {
		Ref    string `json:"ref"`
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, whenResponseLimit+1))
	if err := decoder.Decode(&ref); err != nil {
		return false, fmt.Errorf("invalid GitHub branch response")
	}
	if decoder.Decode(new(any)) != io.EOF || ref.Ref != "refs/heads/"+branch || ref.Object.Type != "commit" || !whenSHA.MatchString(ref.Object.SHA) {
		return false, fmt.Errorf("GitHub did not confirm the exact branch")
	}
	return true, nil
}
