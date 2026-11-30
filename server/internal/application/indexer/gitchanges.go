package indexer

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// gitQueryTimeout covers the few commands of one query together.
const gitQueryTimeout = 3 * time.Minute

// Without it, status refreshes the index under index.lock and can make the
// pull that runs beside an index pass fail.
const noOptionalLocks = "--no-optional-locks"

// core.fsmonitor may name a program, and status starts whatever a checkout's
// own config names. -c also reaches the submodules status walks into.
const noFSMonitor = "core.fsmonitor=false"

// gitLocationEnv point git at a repository, index or diff program other than
// the checkout's own; a parent started from a git hook carries them.
var gitLocationEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_COMMON_DIR": true, "GIT_INDEX_FILE": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_NAMESPACE": true,
	"GIT_PREFIX": true, "GIT_EXTERNAL_DIFF": true, "GIT_CONFIG_PARAMETERS": true,
}

type gitTreeState struct {
	head  string
	dirty []string
}

// readGitTreeState is unavailable unless root is the top level of a work tree:
// porcelain and diff paths are relative to the top level and would not match
// the walker's root-relative paths otherwise.
func readGitTreeState(ctx context.Context, root string) (gitTreeState, bool) {
	ctx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
	defer cancel()
	prefix, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "rev-parse", "--show-prefix")) //
	if err != nil || strings.TrimSpace(string(prefix)) != "" {
		return gitTreeState{}, false
	}
	head, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "rev-parse", "--verify", "HEAD")) //
	if err != nil {
		return gitTreeState{}, false
	}
	status, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "status", "--porcelain", "-z", "--untracked-files=all", "--no-renames")) //
	if err != nil {
		return gitTreeState{}, false
	}
	dirty, ok := parsePorcelainZ(status)
	if !ok {
		return gitTreeState{}, false
	}
	return gitTreeState{head: strings.TrimSpace(string(head)), dirty: dirty}, true
}

// gitSuspects lists the paths whose bytes may differ from what they were at
// commit since. Every other path in paths is a regular file git tracks, that
// is clean in state and has the same blob at since and at state.head.
func gitSuspects(ctx context.Context, root, since string, state gitTreeState, paths []string) (map[string]struct{}, bool) {
	if !IsFullSHA(since) || !IsFullSHA(state.head) {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
	defer cancel()
	diff, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "-z", "--no-renames", "--end-of-options", since, state.head, "--")) //
	if err != nil {
		return nil, false
	}
	listed, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "ls-files", "-z", "-s", "-v")) //
	if err != nil {
		return nil, false
	}
	vouchable, ok := parseLsFilesZ(listed)
	if !ok {
		return nil, false
	}

	suspects := make(map[string]struct{})
	for _, rel := range splitNulFields(diff) { //
		suspects[rel] = struct{}{}
	}
	for _, rel := range state.dirty { //
		suspects[rel] = struct{}{}
	}
	// A path git does not track may be ignored by rules the walker does not
	// share (.git/info/exclude, nested .gitignore, a global excludes file), so
	// git staying silent about it says nothing about its bytes.
	for _, rel := range paths { //
		if _, ok := vouchable[rel]; !ok {
			suspects[rel] = struct{}{}
		}
	}
	return suspects, true
}

// OutputIn starts git in root rather than naming root in its arguments, so a
// query is a fixed command, and lets nothing in this process's environment
// point it elsewhere.
func OutputIn(root string, cmd *exec.Cmd) ([]byte, error) {
	cmd.Dir = root
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return gitLocationEnv[strings.ToUpper(name)]
	})
	return cmd.Output()
}

// parsePorcelainZ reads `git status --porcelain -z`. --no-renames should keep
// rename and copy entries out, but if one appears its source path follows as
// its own NUL field and is dirty too.
func parsePorcelainZ(out []byte) ([]string, bool) {
	fields := splitNulFields(out)
	paths := make([]string, 0, len(fields))
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 || entry[2] != ' ' {
			return nil, false
		}
		paths = append(paths, entry[3:])
		if isRenameOrCopy(entry[0]) || isRenameOrCopy(entry[1]) {
			i++
			if i >= len(fields) {
				return nil, false
			}
			paths = append(paths, fields[i])
		}
	}
	return paths, true
}

func isRenameOrCopy(code byte) bool {
	return code == 'R' || code == 'C'
}

// parseLsFilesZ reads `git ls-files -z -s -v` and keeps the paths git can vouch
// for. A symlink's bytes are its target's, which git attributes to the target's
// path, and status hides edits to assume-unchanged (lowercase tag) and
// skip-worktree (S) entries, so only plain cached regular files qualify.
func parseLsFilesZ(out []byte) (map[string]struct{}, bool) {
	fields := splitNulFields(out)
	vouchable := make(map[string]struct{}, len(fields))
	for _, entry := range fields { //
		meta, path, found := strings.Cut(entry, "\t")
		if !found {
			return nil, false
		}
		parts := strings.Fields(meta)
		if len(parts) != 4 {
			return nil, false
		}
		tag, mode, stage := parts[0], parts[1], parts[3]
		if tag != "H" || stage != "0" || (mode != "100644" && mode != "100755") {
			continue
		}
		vouchable[path] = struct{}{}
	}
	return vouchable, true
}

func splitNulFields(out []byte) []string {
	s := strings.TrimSuffix(string(out), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

func IsFullSHA(sha string) bool {
	if len(sha) != 40 && len(sha) != 64 {
		return false
	}
	for _, c := range sha { //
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
