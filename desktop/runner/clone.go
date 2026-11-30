package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// A clone is made beside its place and moved there whole. A folder under its
// own name is therefore a finished clone or not this program's, and what a
// failed, cancelled or killed one leaves is in a directory only a clone makes:
// nothing anybody else had is ever removed. The leading dot keeps it out of
// what a caller can name (pathSegment).

const cloneDirPrefix = ".tt-clone-"

var cloneDirName = regexp.MustCompile(`^\.tt-clone-[0-9]+$`)

// cloneLeftoverAge is far past gitTimeout, so what is older is nobody's.
const cloneLeftoverAge = 24 * time.Hour

// errFolderTaken is a folder that was not there when the clone began.
var errFolderTaken = errors.New("the folder exists already")

// Replaced in tests.
var (
	renameReal   = os.Rename
	renameFolder = renameReal
	moveOS       = runtime.GOOS
)

// cloneInto puts the repository at dir; cloned is false when another process
// put it there meanwhile.
func cloneInto(c *call, p prepareParams, dir string) (cloned bool, callErr *rpcError) {
	parent := filepath.Dir(dir)
	removeCloneLeftovers(parent)
	staging, err := os.MkdirTemp(parent, cloneDirPrefix)
	if err != nil {
		return false, failure(codeInternal, "could not create a directory to clone into: %v", err)
	}
	defer func() {
		if err := os.RemoveAll(staging); err != nil {
			log.Warn().Err(err).Str("dir", staging).Msg("could not remove a clone's own directory; a later clone here removes it")
		}
	}()
	// Inside it, so git makes the checkout's directory with the mode it would
	// have had in place.
	made := filepath.Join(staging, "c")
	if callErr := gitClone(c, p, made); callErr != nil {
		return false, callErr
	}
	err = moveFolder(c, made, dir)
	switch {
	case err == nil:
		return true, nil
	case c.ctx.Err() != nil:
		return false, failure(codeCancelled, "the call was cancelled")
	case errors.Is(err, errFolderTaken):
		if _, statErr := os.Stat(filepath.Join(dir, ".git")); statErr == nil {
			return false, gitFetch(c, p, dir)
		}
		return false, failure(codeBadRequest, "%s appeared while the repository was being cloned and is not a git repository; move it aside first", filepath.Base(dir))
	default:
		return false, failure(codeInternal, "could not move the clone to %s: %v", dir, err)
	}
}

// moveFolder never replaces what is at to: os.Rename refuses an existing
// directory, and no system renames a directory over anything else.
//
// On Windows a directory cannot be moved while anything has a file in it open,
// and a virus scanner or the search index opens what git just wrote, so there it
// is asked for again for a while.
func moveFolder(c *call, from, to string) error {
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		if _, err := os.Lstat(to); err == nil {
			return errFolderTaken
		}
		err := renameFolder(from, to)
		if err == nil {
			return nil
		}
		if _, statErr := os.Lstat(to); statErr == nil {
			return errFolderTaken
		}
		if !folderBusy(moveOS, err) || wait > 5*time.Second {
			return err
		}
		select {
		case <-c.ctx.Done():
			return c.ctx.Err()
		case <-time.After(wait):
		}
	}
}

// folderBusy is ERROR_ACCESS_DENIED, ERROR_SHARING_VIOLATION or
// ERROR_LOCK_VIOLATION, the three Windows answers a move with when something
// in the directory is open.
func folderBusy(goos string, err error) bool {
	var code syscall.Errno
	return goos == "windows" && errors.As(err, &code) && (code == 5 || code == 32 || code == 33)
}

// removeCloneLeftovers removes what clones of a runner that was killed left in
// parent.
func removeCloneLeftovers(parent string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !e.IsDir() || !cloneDirName.MatchString(e.Name()) || time.Since(info.ModTime()) < cloneLeftoverAge {
			continue
		}
		if err := os.RemoveAll(filepath.Join(parent, e.Name())); err != nil {
			log.Warn().Err(err).Str("dir", e.Name()).Msg("could not remove what an interrupted clone left")
		}
	}
}
