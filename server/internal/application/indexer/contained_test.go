package indexer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/chunker"
	"github.com/makifbaysal/tasktrooper/server/internal/application/workspace"
)

func TestIndexingReadsNothingThatLeadsOutOfTheRepository(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "repo"), filepath.Join(base, "outside.go")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.WriteFile(outside, []byte("package outside\n\nfunc Private() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644))
	if err := os.Symlink(outside, filepath.Join(root, "out.go")); err != nil {
		t.Skipf("this host cannot create links: %v", err)
	}
	require.NoError(t, os.Symlink(filepath.Join(root, "a.go"), filepath.Join(root, "in.go")))

	for _, generated := range []bool{false, true} {
		paths, err := WalkIndexableFiles(root, IndexWalkOptions{IncludeGenerated: generated})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"a.go", "in.go"}, paths)
	}

	_, err := HashFile(root, "out.go")
	require.ErrorIs(t, err, workspace.ErrOutsideRoot)
	svc := &Service{chunkers: chunker.DefaultRegistry()}
	_, _, _, err = svc.processFile(root, "out.go")
	require.ErrorIs(t, err, workspace.ErrOutsideRoot)
	_, err = HashFile(root, "in.go")
	require.NoError(t, err)
}

func TestGitTreeStateInWorktreeLinkAndUnusualPath(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	repo := filepath.Join(base, "-depo ü")
	require.NoError(t, os.MkdirAll(repo, 0o755))
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git("init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644))
	git("add", ".")
	git("commit", "-qm", "x")
	worktree := filepath.Join(base, "wt ü")
	git("worktree", "add", "-q", "-b", "other", worktree)
	roots := []string{repo, worktree}
	if link := filepath.Join(base, "link"); os.Symlink(repo, link) == nil {
		roots = append(roots, link)
	}
	for _, root := range roots {
		state, ok := readGitTreeState(context.Background(), root)
		require.True(t, ok, root)
		require.Len(t, state.head, 40)
		_, ok = worktreeFingerprint(context.Background(), root)
		require.True(t, ok, root)
	}
}

func TestGitQueriesStartNoProgramTheCheckoutNamesAndIgnoreTheParentsRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the marker program is a shell script")
	}
	base := t.TempDir()
	repo, other := filepath.Join(base, "repo ü"), filepath.Join(base, "other")
	marker := filepath.Join(base, "started")
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	for _, dir := range []string{repo, other} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
		git(dir, "init", "-q")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.go"), []byte("package "+filepath.Base(dir)), 0o644))
		git(dir, "add", ".")
		git(dir, "commit", "-qm", filepath.Base(dir))
	}
	want := GitHeadSHA(repo)
	program := filepath.Join(base, "program")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\n: > '"+marker+"'\n"), 0o755))
	for _, key := range []string{"core.fsmonitor", "diff.external", "diff.x.textconv"} {
		git(repo, "config", key, program)
	}
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_EXTERNAL_DIFF", program)

	require.NoError(t, os.WriteFile(filepath.Join(repo, "b.go"), []byte("package b"), 0o644))
	state, ok := readGitTreeState(context.Background(), repo)
	require.True(t, ok)
	require.Equal(t, want, state.head)
	require.Equal(t, []string{"b.go"}, state.dirty)
	suspects, ok := gitSuspects(context.Background(), repo, want, state, []string{"a.go", "b.go"})
	require.True(t, ok)
	require.Equal(t, map[string]struct{}{"b.go": {}}, suspects)
	require.NoFileExists(t, marker)

	for _, since := range []string{"--output=x", "HEAD", want[:12]} {
		_, ok = gitSuspects(context.Background(), repo, since, state, nil)
		require.False(t, ok, since)
	}
}
