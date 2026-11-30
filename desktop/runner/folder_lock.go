package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// One checkout is worked on by one git command of this program at a time.
//
// The lock belongs to the process and not to a session: a reconnect makes a new
// runnerServer, and the local channel is served beside the tunnel. It is held
// for the git work alone, never for a session, a verification or a build, and
// whoever holds one takes no second one and no session slot, so there is no
// order to get wrong.
//
// It is not between processes. The desktop app is single-instance and has one
// runner, and where that ever fails two clones still cannot share a folder
// (clone.go) and git's own index and ref locks cover the rest.
type folderLocks struct {
	mu   sync.Mutex
	held []*folderLock
}

type folderLock struct {
	parent os.FileInfo
	base   string
	turn   chan struct{}
	users  int // under folderLocks.mu: the holder and those who wait
}

var checkouts folderLocks

// lock waits for dir's turn no longer than ctx. dir need not exist, but the
// directory it is in must.
func (l *folderLocks) lock(ctx context.Context, dir string) (unlock func(), err error) {
	parent, base, err := folderIdentity(dir)
	if err != nil {
		return nil, err
	}
	f := l.enter(parent, base)
	select {
	case f.turn <- struct{}{}:
	case <-ctx.Done():
		l.leave(f)
		return nil, ctx.Err()
	}
	// Both were ready: a caller that is gone does not start.
	if err := ctx.Err(); err != nil {
		<-f.turn
		l.leave(f)
		return nil, err
	}
	return func() {
		<-f.turn
		l.leave(f)
	}, nil
}

func (l *folderLocks) enter(parent os.FileInfo, base string) *folderLock {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, f := range l.held {
		if strings.EqualFold(f.base, base) && os.SameFile(f.parent, parent) {
			f.users++
			return f
		}
	}
	f := &folderLock{parent: parent, base: base, turn: make(chan struct{}, 1), users: 1}
	l.held = append(l.held, f)
	return f
}

func (l *folderLocks) leave(f *folderLock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if f.users--; f.users > 0 {
		return
	}
	for i, other := range l.held {
		if other == f {
			l.held = append(l.held[:i], l.held[i+1:]...)
			return
		}
	}
}

// folderIdentity names a folder the same way however it is spelled and whether
// or not it exists yet: the directory it is in, by identity, and its name
// without its case. Two names that differ in case alone share a lock on a file
// system that tells them apart too, which costs a wait and nothing else.
func folderIdentity(dir string) (os.FileInfo, string, error) {
	dir = sharedCheckout(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	parent, err := os.Stat(filepath.Dir(dir))
	if err != nil {
		return nil, "", err
	}
	// On Windows the identity is read from the path when it is first compared.
	os.SameFile(parent, parent)
	return parent, filepath.Base(dir), nil
}

// sharedCheckout is the checkout whose repository dir is a linked worktree of,
// and dir itself when it is none: a fetch or a commit in a worktree writes to
// the repository it shares.
func sharedCheckout(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, ".git"))
	if err != nil {
		return dir
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
	if !ok {
		return dir
	}
	gitDir = filepath.FromSlash(gitDir)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	// A submodule has a .git file too, but no common directory.
	common, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return dir
	}
	shared := filepath.FromSlash(strings.TrimSpace(string(common)))
	if !filepath.IsAbs(shared) {
		shared = filepath.Join(gitDir, shared)
	}
	if filepath.Base(shared) != ".git" {
		return shared
	}
	return filepath.Dir(shared)
}

// checkoutRoot is the checkout dir is in: dir, or the nearest directory above
// it, inside root, that has a .git.
func checkoutRoot(root, dir string) string {
	for at := dir; len(at) > len(root); at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			return at
		}
	}
	return dir
}

// lockCheckout is lock with the answer a caller gets.
func lockCheckout(ctx context.Context, dir string) (func(), *rpcError) {
	unlock, err := checkouts.lock(ctx, dir)
	switch {
	case err == nil:
		return unlock, nil
	case ctx.Err() != nil:
		return nil, failure(codeCancelled, "the call was cancelled")
	default:
		return nil, failure(codeInternal, "could not open the folder of %s: %v", dir, err)
	}
}
