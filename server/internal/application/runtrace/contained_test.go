package runtrace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStateOfFollowsNoLinkOutOfTheWorkspace(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "ws ü"), filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644))
	}
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skipf("this host cannot create links: %v", err)
	}
	require.NoError(t, os.Symlink(root, filepath.Join(root, "self")))

	for _, path := range []string{"a.txt", "x/../a.txt", filepath.Join(root, "a.txt"), "self/a.txt"} {
		st := stateOf(root, path)
		require.True(t, st.exists, path)
		require.NotEmpty(t, st.hash, path)
	}
	for _, path := range []string{"out/a.txt", filepath.Join(root, "out", "a.txt"), "../outside/a.txt", filepath.Join(outside, "a.txt"), "..", "missing"} {
		require.Equal(t, fileState{}, stateOf(root, path), path)
	}
}
