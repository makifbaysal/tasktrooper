//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// slowGit is a git whose clone makes a folder that looks like a checkout first,
// waits until the test says so, and then ends or fails as the test says.
type slowGit struct {
	t          *testing.T
	root, bin  string
	control    string
	dir, other string
}

func newSlowGit(t *testing.T) *slowGit {
	t.Helper()
	g := &slowGit{t: t, root: t.TempDir(), control: t.TempDir()}
	g.bin = filepath.Join(g.control, "git")
	g.dir, g.other = filepath.Join(g.root, "repos", "api", "default"), filepath.Join(g.root, "repos", "api", "task-1")
	script := `#!/bin/sh
ctl="` + g.control + `"
say() { echo "$1" >> "$ctl/log"; }
case "$1" in
clone)
	for dest; do :; done
	mkdir -p "$dest/.git"
	echo half > "$dest/half"
	say "clone begins"
	while [ ! -e "$ctl/go" ]; do sleep 0.02; done
	if [ -e "$ctl/fail" ]; then echo "fatal: the remote hung up" >&2; say "clone fails"; exit 128; fi
	echo whole > "$dest/whole"
	say "clone ends" ;;
fetch) say "fetch" ;;
rev-parse) [ "$2" = HEAD ] && echo abc123 || echo main ;;
*) say "$1" ;;
esac
`
	if err := os.WriteFile(g.bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if users := lockUsers(g.dir) + lockUsers(g.other); users != 0 {
			t.Errorf("%d callers still hold or wait for a folder", users)
		}
	})
	return g
}

type prepared struct {
	res prepareResult
	err *rpcError
}

func (g *slowGit) prepare(ctx context.Context, dir string) <-chan prepared {
	out := make(chan prepared, 1)
	raw, _ := json.Marshal(prepareParams{RepoURL: "https://example.com/acme/api.git", Dir: dir})
	c := &call{ctx: ctx, id: "c-slow", cfg: config{workspaceDir: g.root, gitBin: g.bin}, params: raw, w: &syncBuffer{}}
	go func() {
		res, err := prepareWorkspace(c)
		p := prepared{err: err}
		p.res, _ = res.(prepareResult)
		out <- p
	}()
	return out
}

func (g *slowGit) set(name string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(g.control, name), nil, 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func (g *slowGit) unset(name string) {
	g.t.Helper()
	if err := os.Remove(filepath.Join(g.control, name)); err != nil {
		g.t.Fatal(err)
	}
}

func (g *slowGit) log() []string {
	raw, _ := os.ReadFile(filepath.Join(g.control, "log"))
	return strings.FieldsFunc(string(raw), func(r rune) bool { return r == '\n' })
}

func (g *slowGit) names(dir string) (names []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func seen(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never saw that %s", what)
		}
	}
}

func take[T any](t *testing.T, ch <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-ch:
	case <-time.After(20 * time.Second):
		t.Fatal("the call never came back")
	}
	return v
}

// lockUsers is how many callers hold or wait for dir.
func lockUsers(dir string) int {
	parent, base, err := folderIdentity(dir)
	if err != nil {
		return 0
	}
	checkouts.mu.Lock()
	defer checkouts.mu.Unlock()
	for _, f := range checkouts.held {
		if strings.EqualFold(f.base, base) && os.SameFile(f.parent, parent) {
			return f.users
		}
	}
	return 0
}

func TestTwoPreparesOfOneFolderAreOneClone(t *testing.T) {
	g := newSlowGit(t)
	first := g.prepare(context.Background(), "api/default")
	seen(t, "the clone began", func() bool { return len(g.log()) == 1 })
	second, third := g.prepare(context.Background(), "api/Default"), g.prepare(context.Background(), "api/default")
	seen(t, "both others wait for it", func() bool { return lockUsers(g.dir) == 3 })
	if _, err := os.Lstat(g.dir); err == nil {
		t.Error("the folder has its name before the clone is done")
	}
	// Another folder of the same repository does not wait.
	other := g.prepare(context.Background(), "api/task-1")
	seen(t, "another folder is cloned meanwhile", func() bool { return len(g.log()) == 2 })
	g.set("go")

	if p := take(t, first); p.err != nil || !p.res.Cloned || p.res.Head != "abc123" {
		t.Errorf("the first answered %+v %v, want its clone", p.res, p.err)
	}
	if p := take(t, third); p.err != nil || p.res.Cloned {
		t.Errorf("the third answered %+v %v, want the first's clone", p.res, p.err)
	}
	// On a file system that tells the two names apart it is a folder of its own.
	if p := take(t, second); p.err != nil {
		t.Errorf("the second answered %v", p.err)
	}
	if p := take(t, other); p.err != nil || !p.res.Cloned {
		t.Errorf("the other folder answered %+v %v", p.res, p.err)
	}
	if got := g.names(g.dir); !reflect.DeepEqual(got, []string{".git", "half", "whole"}) {
		t.Errorf("the checkout holds %v", got)
	}
	for _, name := range g.names(filepath.Dir(g.dir)) {
		if strings.HasPrefix(name, cloneDirPrefix) {
			t.Errorf("%s is left", name)
		}
	}
}

func TestASecondPrepareWaitsAndFetches(t *testing.T) {
	g := newSlowGit(t)
	first := g.prepare(context.Background(), "api/default")
	seen(t, "the clone began", func() bool { return len(g.log()) == 1 })
	second := g.prepare(context.Background(), "api/default")
	seen(t, "the second waits", func() bool { return lockUsers(g.dir) == 2 })
	g.set("go")
	take(t, first)
	if p := take(t, second); p.err != nil || p.res.Cloned || p.res.Path != g.dir {
		t.Fatalf("the second answered %+v %v", p.res, p.err)
	}
	if got, want := g.log(), []string{"clone begins", "clone ends", "fetch"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("git ran %v, want %v", got, want)
	}
}

func TestACallerThatWaitsCanBeCancelled(t *testing.T) {
	g := newSlowGit(t)
	first := g.prepare(context.Background(), "api/default")
	seen(t, "the clone began", func() bool { return len(g.log()) == 1 })
	ctx, cancel := context.WithCancel(context.Background())
	second := g.prepare(ctx, "api/default")
	seen(t, "the second waits", func() bool { return lockUsers(g.dir) == 2 })
	cancel()
	if p := take(t, second); p.err == nil || p.err.Code != codeCancelled {
		t.Fatalf("the second answered %+v %v, want cancelled", p.res, p.err)
	}
	if users := lockUsers(g.dir); users != 1 {
		t.Fatalf("%d callers are left, want the one that clones", users)
	}
	g.set("go")
	if p := take(t, first); p.err != nil || !p.res.Cloned {
		t.Fatalf("the first answered %+v %v", p.res, p.err)
	}
}

func TestACancelledCloneLeavesNothingTheNextOneTrusts(t *testing.T) {
	g := newSlowGit(t)
	ctx, cancel := context.WithCancel(context.Background())
	first := g.prepare(ctx, "api/default")
	seen(t, "the clone began", func() bool { return len(g.log()) == 1 })
	second := g.prepare(context.Background(), "api/default")
	seen(t, "the second waits", func() bool { return lockUsers(g.dir) == 2 })
	cancel()
	if p := take(t, first); p.err == nil || p.err.Code != codeCancelled {
		t.Fatalf("the first answered %+v %v, want cancelled", p.res, p.err)
	}
	seen(t, "the second clones for itself", func() bool { return len(g.log()) == 2 })
	g.set("go")
	if p := take(t, second); p.err != nil || !p.res.Cloned {
		t.Fatalf("the second answered %+v %v, want a clone of its own", p.res, p.err)
	}
	if got := g.names(filepath.Dir(g.dir)); !reflect.DeepEqual(got, []string{"default"}) {
		t.Fatalf("the repository's folder holds %v", got)
	}
}

func TestAFailedCloneIsTriedAgain(t *testing.T) {
	g := newSlowGit(t)
	g.set("go")
	g.set("fail")
	p := take(t, g.prepare(context.Background(), "api/default"))
	if p.err == nil || p.err.Code != codeUpstream || !strings.Contains(p.err.Message, "hung up") {
		t.Fatalf("answered %+v %v, want git's own failure", p.res, p.err)
	}
	if got := g.names(filepath.Dir(g.dir)); got != nil {
		t.Fatalf("a failed clone left %v", got)
	}
	g.unset("fail")
	if p := take(t, g.prepare(context.Background(), "api/default")); p.err != nil || !p.res.Cloned {
		t.Fatalf("the retry answered %+v %v", p.res, p.err)
	}
	if got, want := g.log(), []string{"clone begins", "clone fails", "clone begins", "clone ends"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("git ran %v, want %v", got, want)
	}
}

func TestAPersonsFolderIsNeverTouched(t *testing.T) {
	make := map[string]func(t *testing.T, dir string){
		"empty": func(t *testing.T, dir string) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"with files": func(t *testing.T, dir string) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"a file": func(t *testing.T, dir string) {
			_ = os.MkdirAll(filepath.Dir(dir), 0o755)
			if err := os.WriteFile(dir, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"a link to nothing": func(t *testing.T, dir string) {
			_ = os.MkdirAll(filepath.Dir(dir), 0o755)
			if err := os.Symlink(filepath.Join(filepath.Dir(dir), "gone"), dir); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, build := range make {
		for _, when := range []string{"before", "while it clones"} {
			t.Run(name+" "+when, func(t *testing.T) {
				g := newSlowGit(t)
				if when == "before" {
					g.set("go")
					build(t, g.dir)
				}
				answer := g.prepare(context.Background(), "api/default")
				if when != "before" {
					seen(t, "the clone began", func() bool { return len(g.log()) == 1 })
					build(t, g.dir)
				}
				was, _ := os.Lstat(g.dir)
				had := g.names(g.dir)
				g.set("go")
				if p := take(t, answer); p.err == nil || p.err.Code != codeBadRequest || !strings.Contains(p.err.Message, "not a git repository") {
					t.Fatalf("answered %+v %v, want a refusal", p.res, p.err)
				}
				is, err := os.Lstat(g.dir)
				if err != nil || !os.SameFile(was, is) || !reflect.DeepEqual(g.names(g.dir), had) {
					t.Fatalf("the folder changed: %v %v", g.names(g.dir), err)
				}
				if got := g.names(filepath.Dir(g.dir)); !reflect.DeepEqual(got, []string{"default"}) {
					t.Fatalf("beside it is %v", got)
				}
			})
		}
	}
}

// What another process put there meanwhile is used, and this clone is dropped.
func TestACheckoutThatAppearedIsUsed(t *testing.T) {
	g := newSlowGit(t)
	answer := g.prepare(context.Background(), "api/default")
	seen(t, "the clone began", func() bool { return len(g.log()) == 1 })
	if err := os.MkdirAll(filepath.Join(g.dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	g.set("go")
	if p := take(t, answer); p.err != nil || p.res.Head != "abc123" || p.res.Cloned {
		t.Fatalf("answered %+v %v", p.res, p.err)
	}
	if got := g.names(g.dir); !reflect.DeepEqual(got, []string{".git"}) {
		t.Fatalf("the checkout holds %v", got)
	}
	if got, want := g.log(), []string{"clone begins", "clone ends", "fetch"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("git ran %v, want %v", got, want)
	}
}

func TestOnlyAnOldCloneOfItsOwnIsSweptAway(t *testing.T) {
	g := newSlowGit(t)
	parent := filepath.Dir(g.dir)
	old := time.Now().Add(-2 * cloneLeftoverAge)
	for _, name := range []string{".tt-clone-1", ".tt-clone-2", ".tt-clone-notes", "task-9"} {
		if err := os.MkdirAll(filepath.Join(parent, name, "c"), 0o755); err != nil {
			t.Fatal(err)
		}
		if name != ".tt-clone-2" {
			if err := os.Chtimes(filepath.Join(parent, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	g.set("go")
	take(t, g.prepare(context.Background(), "api/default"))
	if got, want := g.names(parent), []string{".tt-clone-2", ".tt-clone-notes", "default", "task-9"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

func TestAMoveWindowsRefusesIsAskedForAgain(t *testing.T) {
	denied := &os.LinkError{Op: "rename", Err: syscall.Errno(5)}
	for _, code := range []syscall.Errno{5, 32, 33} {
		if !folderBusy("windows", &os.LinkError{Err: code}) || folderBusy("linux", &os.LinkError{Err: code}) {
			t.Errorf("code %d is judged wrongly", code)
		}
	}
	if folderBusy("windows", &os.LinkError{Err: syscall.Errno(3)}) {
		t.Error("a path that is not there is not a busy one")
	}

	tries := 0
	defer func(os string) { moveOS, renameFolder = os, renameReal }(moveOS)
	moveOS = "windows"
	renameFolder = func(from, to string) error {
		if tries++; tries < 4 {
			return denied
		}
		return renameReal(from, to)
	}
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	if err := os.Mkdir(from, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := moveFolder(&call{ctx: context.Background()}, from, to); err != nil || tries != 4 {
		t.Fatalf("after %d tries: %v", tries, err)
	}

	// A cancelled call does not keep asking.
	renameFolder = func(string, string) error { return denied }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := moveFolder(&call{ctx: ctx}, to, from); err != context.Canceled {
		t.Fatalf("answered %v", err)
	}
}

func TestARealCloneIsMovedWhole(t *testing.T) {
	gitBin := gitBinForTest(t)
	origin := originWithBranch(t, "docs", "docs")
	root := t.TempDir()
	plain, dir := filepath.Join(root, "plain"), filepath.Join(root, "api")
	c := &call{ctx: context.Background(), cfg: config{gitBin: gitBin}, w: &syncBuffer{}}
	p := prepareParams{RepoURL: origin, Branch: "docs"}
	if err := gitClone(c, p, plain); err != nil {
		t.Fatal(err)
	}
	if cloned, err := cloneInto(c, p, dir); err != nil || !cloned {
		t.Fatal(cloned, err)
	}
	want, _ := os.Stat(plain)
	got, err := os.Stat(dir)
	if err != nil || got.Mode() != want.Mode() {
		t.Errorf("the folder is %v (%v), git's own is %v", got, err, want.Mode())
	}
	if branch, callErr := currentBranch(c, dir); callErr != nil || branch != "docs" {
		t.Errorf("on %q %v", branch, callErr)
	}
	if out, callErr := git(c, dir, "status", "--porcelain"); callErr != nil || out != "" {
		t.Errorf("status %q %v", out, callErr)
	}
	if callErr := gitFetch(c, p, dir); callErr != nil {
		t.Errorf("fetch: %v", callErr)
	}
	missing := filepath.Join(root, "missing")
	if _, callErr := cloneInto(c, prepareParams{RepoURL: origin, Branch: "none"}, missing); callErr == nil {
		t.Error("a branch that is not there was cloned")
	}
	for _, e := range mustReadDir(t, root) {
		if n := e.Name(); n != "plain" && n != "api" {
			t.Errorf("%s is left", n)
		}
	}
}

func mustReadDir(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestAFolderIsTheSameHoweverItIsSpelled(t *testing.T) {
	gitBin := gitBinForTest(t)
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	base, tree := filepath.Join(real, "api", "default"), filepath.Join(real, "api", "task-1")
	run(root, "init", "-q", base)
	run(base, "commit", "-q", "--allow-empty", "-m", "x")
	run(base, "worktree", "add", "-q", tree)
	if err := os.Symlink(base, filepath.Join(real, "api", "alias")); err != nil {
		t.Fatal(err)
	}

	unlock, err := checkouts.lock(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	for _, same := range []string{
		filepath.Join(root, "link", "api", "default"),
		filepath.Join(real, "api", "DEFAULT"),
		filepath.Join(real, "api", "alias"),
		tree,
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if free, err := checkouts.lock(ctx, same); err == nil {
			free()
			t.Errorf("%s is not seen to be the same folder", same)
		}
		cancel()
	}
	for _, another := range []string{filepath.Join(real, "api", "task-2"), filepath.Join(real, "default")} {
		free, err := checkouts.lock(context.Background(), another)
		if err != nil {
			t.Fatal(err)
		}
		free()
	}
	unlock()
	if len(checkouts.held) != 0 {
		t.Errorf("%d locks are kept after their last user", len(checkouts.held))
	}
	if got := checkoutRoot(root, filepath.Join(base, "pkg", "deep")); got != base {
		t.Errorf("a folder inside a checkout locks %s", got)
	}
	if none := filepath.Join(root, "nothing", "here"); checkoutRoot(root, none) != none {
		t.Error("a folder in no checkout locks another")
	}
}

// A commit waits for the folder's other git work; a verification, which is
// minutes of build, neither waits for it nor keeps it waiting.
func TestACommitWaitsForTheFolderAndAVerificationDoesNot(t *testing.T) {
	h := startFakeExecutor(t, "ok", fastExecutorTimings)
	h.awaitReady(t)
	dir := filepath.Join(h.cfg.workspaceDir, "repos", "a", "task-1")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	unlock, err := checkouts.lock(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		done <- request(t, h.cfg, h.st, http.MethodPost, "/commit_push", `{"workspace":"repos/a/task-1/pkg","message":"feat: x","branch":"feature/tt-1"}`).status
	}()
	seen(t, "the commit waits", func() bool { return lockUsers(dir) == 2 })
	if got := h.lines(t, "commit_push"); len(got) != 0 {
		t.Errorf("the executor was asked to commit: %v", got)
	}
	if res := request(t, h.cfg, h.st, http.MethodPost, "/verify", `{"id":"c-v9","workspace":"repos/a/task-1","commands":[{"argv":["true"]}]}`); res.status != http.StatusOK {
		t.Errorf("the verification answered %d %s", res.status, res.body)
	}
	if res := request(t, h.cfg, h.st, http.MethodPost, "/git.status", `{"workspace":"repos/a/task-1"}`); res.status != http.StatusOK {
		t.Errorf("git.status answered %d %s", res.status, res.body)
	}
	unlock()
	if status := take(t, done); status != http.StatusOK {
		t.Errorf("the commit answered %d", status)
	}
	if users := lockUsers(dir); users != 0 {
		t.Errorf("%d callers still hold the folder", users)
	}
}
