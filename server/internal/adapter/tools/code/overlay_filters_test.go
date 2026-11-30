package code

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChangedPathsUseOnlyThePersonsOwnFilters(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs git and a shell script")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	root, dir := t.TempDir(), t.TempDir()
	marker, program := filepath.Join(dir, "started"), filepath.Join(dir, "program")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\n: > '"+marker+"'\ncat\n"), 0o755))
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	for _, name := range []string{"a.go", "b.go"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("package x\n"), 0o644))
	}
	git("add", ".")
	git("commit", "-qm", "x")
	head := git("rev-parse", "HEAD")
	git("config", "filter.own.clean", program)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "info", "attributes"), []byte("* filter=own\n"), 0o644))
	then := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "a.go"), then, then))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.go"), []byte("package y\n"), 0o644))

	for _, base := range []string{"", head} {
		paths, err := gitChangedPaths(context.Background(), root, base)
		require.NoError(t, err)
		require.Contains(t, paths, "b.go")
		require.NoFileExists(t, marker, "base %q", base)
	}
}
