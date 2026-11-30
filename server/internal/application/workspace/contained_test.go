package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func linkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this host cannot create links: %v", err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestReadFileContained(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "çalışma alanı")
	outside := filepath.Join(base, "outside")
	writeFile(t, filepath.Join(root, "dir with space", "ü.go"), "inside")
	writeFile(t, filepath.Join(outside, "other.go"), "outside")
	linkOrSkip(t, filepath.Join("dir with space", "ü.go"), filepath.Join(root, "rel.go"))
	linkOrSkip(t, filepath.Join(root, "dir with space", "ü.go"), filepath.Join(root, "abs.go"))
	linkOrSkip(t, filepath.Join(root, "dir with space"), filepath.Join(root, "absdir"))
	linkOrSkip(t, filepath.Join("..", "outside", "other.go"), filepath.Join(root, "relout.go"))
	linkOrSkip(t, filepath.Join(outside, "other.go"), filepath.Join(root, "absout.go"))
	linkOrSkip(t, outside, filepath.Join(root, "outdir"))
	linkOrSkip(t, root, filepath.Join(base, "linked root"))
	linkOrSkip(t, filepath.Join(root, "nowhere.go"), filepath.Join(root, "dangling.go"))

	tests := []struct {
		name    string
		rel     string
		outside bool
	}{
		{name: "plain, spaces and non-ASCII", rel: "dir with space/ü.go"},
		{name: "relative link inside", rel: "rel.go"},
		{name: "absolute link inside", rel: "abs.go"},
		{name: "absolute directory link inside", rel: "absdir/ü.go"},
		{name: "relative link out", rel: "relout.go", outside: true},
		{name: "absolute link out", rel: "absout.go", outside: true},
		{name: "directory link out", rel: "outdir/other.go", outside: true},
		{name: "parent segments", rel: "../outside/other.go", outside: true},
		{name: "absolute name", rel: filepath.Join(outside, "other.go"), outside: true},
	}
	for _, dir := range []string{root, filepath.Join(base, "linked root")} {
		for _, tt := range tests {
			t.Run(filepath.Base(dir)+"/"+tt.name, func(t *testing.T) {
				data, err := ReadFileContained(dir, tt.rel)
				if tt.outside {
					require.ErrorIs(t, err, ErrOutsideRoot)
					_, err = StatContained(dir, tt.rel)
					require.ErrorIs(t, err, ErrOutsideRoot)
					return
				}
				require.NoError(t, err)
				require.Equal(t, "inside", string(data))
			})
		}
	}

	_, err := ReadFileContained(root, "missing.go")
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = ReadFileContained(root, "dangling.go")
	require.Error(t, err)

	info, err := LstatContained(root, "absout.go")
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink)
	info, err = LstatContained(root, "absdir/ü.go")
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular())
	_, err = LstatContained(root, "outdir/other.go")
	require.ErrorIs(t, err, ErrOutsideRoot)
}

func TestTaskDirRefusesACheckoutThatLinksOutOfTheRoot(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "işler root"), filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.MkdirAll(outside, 0o755))
	id := uuid.New()

	dir, err := TaskDir(root, id)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "task-"+id.String()), dir)

	linkOrSkip(t, root, filepath.Join(base, "linked"))
	dir, err = TaskDir(filepath.Join(base, "linked"), id)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(base, "linked", "task-"+id.String()), dir)

	linkOrSkip(t, outside, filepath.Join(root, "task-"+id.String()))
	_, err = TaskDir(root, id)
	require.Error(t, err)
}

func TestResolveEditableRecognisesGitThroughAnAbsoluteLink(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".git", "hooks", "pre-commit.sample"), "x")
	writeFile(t, filepath.Join(root, "src", "a.go"), "x")
	linkOrSkip(t, filepath.Join(root, ".git"), filepath.Join(root, "abs"))
	linkOrSkip(t, ".git", filepath.Join(root, "rel"))
	linkOrSkip(t, filepath.Join(root, "src"), filepath.Join(root, "srclink"))
	linkOrSkip(t, root, filepath.Join(root, "self"))

	for _, rel := range []string{"abs/hooks/pre-commit", "rel/hooks/pre-commit", "abs"} {
		_, err := ResolveEditableWithinRoot(root, rel)
		var protected *ProtectedPathError
		require.ErrorAs(t, err, &protected, rel)
	}
	_, err := ResolveEditableWithinRoot(root, "self")
	require.ErrorIs(t, err, ErrWorkspaceRoot)
	for _, rel := range []string{"src/a.go", "src/new.go", "srclink/a.go", "new/dir/file.go"} {
		_, err := ResolveEditableWithinRoot(root, rel)
		require.NoError(t, err, rel)
	}
}

func TestResolveEditableInAWorktreeAndWithALinkedOutGitDir(t *testing.T) {
	base := t.TempDir()
	worktree := filepath.Join(base, "work tree ü")
	writeFile(t, filepath.Join(worktree, ".git"), "gitdir: ../main/.git/worktrees/x\n")
	_, err := ResolveEditableWithinRoot(worktree, "a.go")
	require.NoError(t, err)
	var protected *ProtectedPathError
	_, err = ResolveEditableWithinRoot(worktree, ".git")
	require.ErrorAs(t, err, &protected)

	linked := filepath.Join(base, "linked")
	writeFile(t, filepath.Join(linked, "a.go"), "x")
	writeFile(t, filepath.Join(base, "gitdir", "HEAD"), "x")
	linkOrSkip(t, filepath.Join(base, "gitdir"), filepath.Join(linked, ".git"))
	_, err = ResolveEditableWithinRoot(linked, "a.go")
	require.NoError(t, err)
	_, err = ResolveEditableWithinRoot(linked, ".git/HEAD")
	require.Error(t, err)
}

func TestReadFileContainedInWorktreeAndSubmodule(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "protocol.file.allow=always"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	lib, app := filepath.Join(base, "lib"), filepath.Join(base, "app")
	writeFile(t, filepath.Join(lib, "lib.go"), "lib")
	writeFile(t, filepath.Join(app, "app.go"), "app")
	for _, dir := range []string{lib, app} {
		git(dir, "init", "-q")
		git(dir, "add", ".")
		git(dir, "commit", "-qm", "x")
	}
	git(app, "submodule", "--quiet", "add", lib, "third party/lib")
	git(app, "worktree", "add", "-q", "-b", "other", filepath.Join(base, "wt ü"))

	data, err := ReadFileContained(app, "third party/lib/lib.go")
	require.NoError(t, err)
	require.Equal(t, "lib", string(data))
	data, err = ReadFileContained(filepath.Join(base, "wt ü"), "app.go")
	require.NoError(t, err)
	require.Equal(t, "app", string(data))
}
