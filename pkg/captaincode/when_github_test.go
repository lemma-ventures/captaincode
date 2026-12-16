package captaincode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhenGitHubRequiresExactSuccessfulRef(t *testing.T) {
	valid := `{"ref":"refs/heads/feature/x","object":{"type":"commit","sha":"` + strings.Repeat("a", 40) + `"}}`
	for _, tc := range []struct {
		name        string
		status      int
		body        string
		commandErr  error
		met, failed bool
	}{
		{"match", 200, valid, nil, true, false},
		{"absent", 404, `{}`, errors.New("exit 1"), false, false},
		{"unauthorized", 401, `{}`, errors.New("exit 1"), false, true},
		{"rate limit", 429, `{}`, errors.New("exit 1"), false, true},
		{"server", 503, `{}`, errors.New("exit 1"), false, true},
		{"redirect", 302, `{}`, nil, false, true},
		{"bad json", 200, `true`, nil, false, true},
		{"truncated", 200, valid[:20], nil, false, true},
		{"suffix", 200, valid + ` {}`, nil, false, true},
		{"wrong ref", 200, strings.ReplaceAll(valid, "feature/x", "feature/y"), nil, false, true},
		{"wrong type", 200, strings.ReplaceAll(valid, "commit", "tag"), nil, false, true},
		{"wrong sha", 200, strings.ReplaceAll(valid, strings.Repeat("a", 40), "x"), nil, false, true},
		{"failed process", 200, valid, errors.New("exit 1"), false, true},
		{"oversized", 200, strings.Repeat("x", whenResponseLimit+1), nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(fmt.Sprintf("HTTP/2.0 %d Status\r\nContent-Type: application/json\r\n\r\n%s", tc.status, tc.body))
			met, err := readWhenGitHubResponse(raw, tc.commandErr, "feature/x")
			assert.Equal(t, tc.met, met)
			assert.Equal(t, tc.failed, err != nil)
		})
	}
}

func TestWhenGitHubUsesFixedReadOnlyArguments(t *testing.T) {
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	t.Setenv("PATH", dir)
	t.Setenv("WHEN_TEST_ARGS", args)
	t.Setenv("GH_DEBUG", "api")
	t.Setenv("GH_HOST", "example.invalid")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$WHEN_TEST_ARGS\"\n" +
		"[ -z \"$GH_DEBUG$GH_HOST\" ] || exit 2\n" +
		"printf 'HTTP/2.0 200 OK\\r\\n\\r\\n%s' '{\"ref\":\"refs/heads/feature/x\",\"object\":{\"type\":\"commit\",\"sha\":\"" + strings.Repeat("a", 40) + "\"}}'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0700))
	met, err := CheckWhenGitHubBranch(context.Background(), WhenSpec{Repository: "example/repo", Branch: "feature/x"})
	require.NoError(t, err)
	assert.True(t, met)
	data, err := os.ReadFile(args)
	require.NoError(t, err)
	assert.Equal(t, "api\n--hostname\ngithub.com\n--method\nGET\n--include\n--\nrepos/example/repo/git/ref/heads/feature%2Fx\n", string(data))
}

func TestWhenGitHubCancelsProcess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	met, err := CheckWhenGitHubBranch(ctx, WhenSpec{Repository: "example/repo", Branch: "x"})
	assert.False(t, met)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
}
