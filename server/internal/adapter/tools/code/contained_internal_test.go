package code

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/chunker"
)

func TestSearchAndOverlayReadNothingThatLeadsOutOfTheWorkspace(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "ws ü"), filepath.Join(base, "outside.go")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.WriteFile(outside, []byte("package o\n\nfunc NeedleOutside() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "in.go"), []byte("package a\n\nfunc NeedleInside() {}\n"), 0o644))
	if err := os.Symlink(outside, filepath.Join(root, "out.go")); err != nil {
		t.Skipf("this host cannot create links: %v", err)
	}

	matches, err := searchWithoutRipgrep(context.Background(), root, root, grepCodeArgs{Pattern: "Needle"}, 10)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, "in.go", matches[0].FilePath)

	ov := &workspaceOverlay{root: root, live: []string{"in.go", "out.go"}, reg: chunker.DefaultRegistry()}
	require.NotEmpty(t, ov.symbolsNamed("NeedleInside"))
	require.Empty(t, ov.symbolsNamed("NeedleOutside"))
	for _, edge := range ov.liveEdges() {
		require.NotEqual(t, "out.go", edge.FromFile)
	}
}
