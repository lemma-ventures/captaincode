package captaincode

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhenClaimIsExclusiveAndSurvivesReread(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("a", 64)
	var accepted atomic.Int32
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if claimWhenAt(dir, key) == nil {
				accepted.Add(1)
			}
		}()
	}
	group.Wait()
	assert.Equal(t, int32(1), accepted.Load())
	assert.Error(t, claimWhenAt(dir, key))
	info, err := os.Stat(filepath.Join(dir, key))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	assert.Zero(t, info.Size())
	assert.Error(t, claimWhenAt(dir, "../escape"))
}

func TestWhenClaimRefusesExistingSymlink(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("b", 64)
	target := filepath.Join(t.TempDir(), "unchanged")
	require.NoError(t, os.WriteFile(target, []byte("kept"), 0600))
	require.NoError(t, os.Symlink(target, filepath.Join(dir, key)))
	assert.Error(t, claimWhenAt(dir, key))
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "kept", string(data))
}
