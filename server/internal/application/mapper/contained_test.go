package mapper

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestMapperReadsNothingThatLeadsOutOfTheRoot(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "repo ü"), filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	write := func(path, content string) { require.NoError(t, os.WriteFile(path, []byte(content), 0o644)) }
	write(filepath.Join(root, "a.go"), "package a\n\nfunc Inside() {}\n")
	write(filepath.Join(outside, "o.go"), "package o\n\nfunc Outside() {}\n")
	write(filepath.Join(outside, "ignore"), "a.go\n")
	if err := os.Symlink(filepath.Join(outside, "o.go"), filepath.Join(root, "o.go")); err != nil {
		t.Skipf("this host cannot create links: %v", err)
	}
	require.NoError(t, os.Symlink(filepath.Join(outside, "ignore"), filepath.Join(root, ".gitignore")))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "outdir")))
	require.NoError(t, os.Symlink(base, filepath.Join(outside, "up")))

	svc := NewService(domain.MappingConfig{Enabled: true})
	for _, dir := range []string{root, filepath.Join(outside, "up", "repo ü")} {
		paths, err := Walk(dir, WalkOptions{UseGitignore: true})
		require.NoError(t, err)
		require.Contains(t, paths, "a.go")
		skeleton, err := svc.BuildSkeleton(dir)
		require.NoError(t, err)
		require.Contains(t, skeleton, "Inside")
		require.NotContains(t, skeleton, "Outside")
		sk, err := svc.FileSkeleton(dir, filepath.Join(dir, "a.go"))
		require.NoError(t, err)
		require.Len(t, sk.Symbols, 1)
		below, err := Walk(dir, WalkOptions{Subdir: "outdir/deeper"})
		require.NoError(t, err)
		require.Empty(t, below)
	}

	_, err := Walk(root, WalkOptions{ExtraIgnoreFiles: []string{"outdir/ignore"}})
	require.Error(t, err)
	_, err = Walk(filepath.Join(root, "a.go"), WalkOptions{})
	require.Error(t, err)
	_, err = Walk(filepath.Join(root, "missing"), WalkOptions{})
	require.ErrorIs(t, err, os.ErrNotExist)
}
