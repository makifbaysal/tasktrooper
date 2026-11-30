package indexer

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/application/workspace"
)

const (
	modeSymlink = "120000"
	modeGitlink = "160000"

	intentToAdd = 1 << 29

	maxPointerBytes = 1024
)

type indexEntry struct {
	tag, mode, sha, stage, path string
	ctime, mtime                stamp
	size                        uint32
	flags                       uint64
}

type stamp struct{ sec, nsec uint32 }

// worktreeChanges lists the paths that differ between HEAD, the index and the
// files, untracked ones included, like `git status` does. It asks git only for
// what the index and the trees say and compares the files itself: status and a
// worktree diff pass a file through the conversion its attributes select, and
// those are the checkout's to define.
//
// A file whose bytes cannot be matched without such a conversion is listed.
// That only costs its reader a fresh look, so the error is on the safe side;
// line endings and LFS pointers are recognised here and do not fall under it.
func worktreeChanges(ctx context.Context, root, head string) ([]string, error) {
	listed, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "ls-files", "-z", "-s", "-v", "--debug"))
	if err != nil {
		return nil, err
	}
	entries, err := parseIndexDebug(listed)
	if err != nil {
		return nil, err
	}
	gitDir, err := OutputIn(root, exec.CommandContext(ctx, "git", "rev-parse", "--absolute-git-dir"))
	if err != nil {
		return nil, err
	}
	written := indexWritten(strings.TrimRight(string(gitDir), "\r\n"))

	var changed []string
	seen := make(map[string]struct{})
	add := func(path string) {
		if _, dup := seen[path]; !dup {
			seen[path] = struct{}{}
			changed = append(changed, path)
		}
	}
	if head == "" {
		for _, e := range entries {
			add(e.path)
		}
	} else {
		staged, err := StagedSince(ctx, root, head)
		if err != nil {
			return nil, err
		}
		for _, path := range staged {
			add(path)
		}
	}

	dirs, err := newRealDirs(root)
	if err != nil {
		return nil, err
	}
	defer dirs.close()
	var unmatched []indexEntry
	for _, e := range entries {
		switch {
		case e.stage != "0" || e.flags&intentToAdd != 0:
			add(e.path)
		// Status says nothing about these either: assume-unchanged (lower case)
		// and skip-worktree.
		case e.tag != "H":
		case e.mode == modeGitlink:
			if submoduleChanged(ctx, root, e) {
				add(e.path)
			}
		default:
			switch matchFile(dirs, e, written) {
			case fileDiffers:
				add(e.path)
			case fileUnmatched:
				unmatched = append(unmatched, e)
			}
		}
	}
	for _, e := range convertedDiffers(ctx, root, unmatched) {
		add(e.path)
	}

	untracked, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "ls-files", "--others", "--exclude-standard", "-z"))
	if err != nil {
		return nil, err
	}
	for _, path := range splitNulFields(untracked) {
		add(path)
	}
	return changed, nil
}

// StagedSince compares a commit with the index; no file is read.
func StagedSince(ctx context.Context, root, commit string) ([]string, error) {
	if !IsFullSHA(commit) {
		return nil, fmt.Errorf("%q is not an object id", commit)
	}
	out, err := OutputIn(root, exec.CommandContext(ctx, "git", noOptionalLocks, "-c", noFSMonitor, "diff-index", "--cached", "--relative", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "--name-only", "-z", "--no-renames", commit, "--"))
	if err != nil {
		return nil, err
	}
	return splitNulFields(out), nil
}

// ChangedSince lists what differs between commit and the files in root,
// untracked ones included; with no commit, what is not committed yet.
func ChangedSince(ctx context.Context, root, commit string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
	defer cancel()
	if commit == "" {
		// An unborn branch has no head: everything in its index is a change.
		if out, err := OutputIn(root, exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", "HEAD")); err == nil {
			commit = strings.TrimSpace(string(out))
		}
	} else if !IsFullSHA(commit) {
		return nil, fmt.Errorf("index commit %q is not an object id", commit)
	}
	return worktreeChanges(ctx, root, commit)
}

type fileMatch int

const (
	fileMatches fileMatch = iota
	fileDiffers
	fileUnmatched
)

// realDirs tells which directories of a checkout are reached without a link.
// As for git, a tracked path that lies beyond one is not the tracked file.
type realDirs struct {
	root  string
	top   *os.Root
	known map[string]bool

	// The index is sorted, so the files of one directory come together.
	dir     string
	current *os.Root
}

func (d *realDirs) close() {
	if d.current != nil {
		d.current.Close()
	}
	d.top.Close()
}

func newRealDirs(root string) (*realDirs, error) {
	top, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	return &realDirs{root: root, top: top, known: map[string]bool{".": true}}, nil
}

func (d *realDirs) real(dir string) bool {
	ok, seen := d.known[dir]
	if !seen {
		if d.real(path.Dir(dir)) {
			info, err := d.top.Lstat(filepath.FromSlash(dir))
			ok = err == nil && info.IsDir()
		}
		d.known[dir] = ok
	}
	return ok
}

func (d *realDirs) lstat(rel string) (os.FileInfo, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) || !d.real(path.Dir(rel)) {
		return nil, workspace.ErrOutsideRoot
	}
	dir, name := path.Split(rel)
	if dir == "" {
		return d.top.Lstat(name)
	}
	if dir != d.dir {
		next, err := d.top.OpenRoot(filepath.FromSlash(dir))
		if err != nil {
			return nil, err
		}
		if d.current != nil {
			d.current.Close()
		}
		d.dir, d.current = dir, next
	}
	return d.current.Lstat(name)
}

func matchFile(dirs *realDirs, e indexEntry, written int64) fileMatch {
	root := dirs.root
	info, err := dirs.lstat(e.path)
	if err != nil {
		return fileDiffers
	}
	link := info.Mode()&os.ModeSymlink != 0
	// A checkout without links keeps a link's target in a regular file.
	if link != (e.mode == modeSymlink) && runtime.GOOS != "windows" {
		return fileDiffers
	}
	if !link && !info.Mode().IsRegular() {
		return fileDiffers
	}
	// A file written in the second the index was may have changed after it
	// without its stat showing it, so it is read, as git does.
	if statMatches(e, info) && info.ModTime().Unix() < written {
		return fileMatches
	}
	if link {
		target, err := dirs.top.Readlink(filepath.FromSlash(e.path))
		if err == nil && blobSHA(e.sha, int64(len(target)), strings.NewReader(target)) == e.sha {
			return fileMatches
		}
		return fileDiffers
	}
	f, err := workspace.OpenContained(root, e.path)
	if err != nil {
		return fileDiffers
	}
	defer f.Close()
	if blobSHA(e.sha, info.Size(), f) == e.sha {
		return fileMatches
	}
	return fileUnmatched
}

func statMatches(e indexEntry, info os.FileInfo) bool {
	if uint32(info.Size()) != e.size || !e.mtime.is(info.ModTime()) {
		return false
	}
	changed, known := changeTime(info)
	return !known || e.ctime.is(changed)
}

func (s stamp) is(t time.Time) bool {
	return s.sec == uint32(t.Unix()) && s.nsec == uint32(t.Nanosecond())
}

func blobSHA(like string, size int64, content io.Reader) string {
	var h hash.Hash = sha1.New()
	if len(like) == 64 {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", size)
	if _, err := io.Copy(h, content); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// convertedDiffers drops the entries whose file is what git itself would have
// written for their blob: with the line endings the attributes ask for, or the
// content an LFS pointer names.
func convertedDiffers(ctx context.Context, root string, entries []indexEntry) []indexEntry {
	if len(entries) == 0 {
		return nil
	}
	attrs, err := attributes(ctx, root, entries)
	if err != nil {
		return entries
	}
	autocrlf := false
	// One setting, read with its own time limit: the command takes nothing from
	// the request, its context included.
	configCtx, cancel := context.WithTimeout(context.Background(), gitQueryTimeout)
	defer cancel()
	if out, err := OutputIn(root, exec.CommandContext(configCtx, "git", "config", "--get", "core.autocrlf")); err == nil {
		v := strings.ToLower(strings.TrimSpace(string(out)))
		autocrlf = v == "input" || v == "true" || v == "yes" || v == "on" || v == "1"
	}
	var pointers []indexEntry
	differ := make([]indexEntry, 0, len(entries))
	for _, e := range entries {
		a := attrs[e.path]
		switch {
		case a["filter"] == "lfs":
			pointers = append(pointers, e)
		case plain(a["filter"]) && plain(a["working-tree-encoding"]) && a["ident"] != "set" && convertsLineEndings(a, autocrlf) && matchesWithLF(root, e):
		default:
			differ = append(differ, e)
		}
	}
	blobs := pointerBlobs(ctx, root, pointers)
	for _, e := range pointers {
		if !matchesPointer(root, e, blobs[e.sha]) {
			differ = append(differ, e)
		}
	}
	return differ
}

const unspecified = "unspecified"

func plain(attr string) bool { return attr == unspecified || attr == "unset" }

func attributes(ctx context.Context, root string, entries []indexEntry) (map[string]map[string]string, error) {
	var in bytes.Buffer
	for _, e := range entries {
		in.WriteString(e.path + "\x00")
	}
	cmd := exec.CommandContext(ctx, "git", "-c", noFSMonitor, "check-attr", "-z", "--stdin", "text", "eol", "crlf", "filter", "ident", "working-tree-encoding")
	cmd.Stdin = &in
	out, err := OutputIn(root, cmd)
	if err != nil {
		return nil, err
	}
	attrs := make(map[string]map[string]string, len(entries))
	fields := splitNulFields(out)
	for i := 0; i+2 < len(fields); i += 3 {
		if attrs[fields[i]] == nil {
			attrs[fields[i]] = make(map[string]string)
		}
		attrs[fields[i]][fields[i+1]] = fields[i+2]
	}
	return attrs, nil
}

func convertsLineEndings(a map[string]string, autocrlf bool) bool {
	text := a["text"]
	if text == unspecified {
		text = a["crlf"]
	}
	switch text {
	case "unset":
		return false
	case "set", "auto", "input":
		return true
	}
	return a["eol"] == "lf" || a["eol"] == "crlf" || autocrlf
}

func matchesWithLF(root string, e indexEntry) bool {
	data, err := workspace.ReadFileContained(root, e.path)
	if err != nil {
		return false
	}
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if bytes.ContainsAny(data, "\r\x00") {
		return false // git may take such a file for binary and convert nothing
	}
	return blobSHA(e.sha, int64(len(data)), bytes.NewReader(data)) == e.sha
}

func pointerBlobs(ctx context.Context, root string, entries []indexEntry) map[string]string {
	if len(entries) == 0 {
		return nil
	}
	var in strings.Builder
	for _, e := range entries {
		in.WriteString(e.sha + "\n")
	}
	// Sizes first: only a blob as small as a pointer is read.
	check := exec.CommandContext(ctx, "git", "cat-file", "--batch-check")
	check.Stdin = strings.NewReader(in.String())
	sizes, err := OutputIn(root, check)
	if err != nil {
		return nil
	}
	in.Reset()
	for _, line := range strings.Split(string(sizes), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[1] != "blob" {
			continue
		}
		if n, err := strconv.Atoi(parts[2]); err == nil && n <= maxPointerBytes {
			in.WriteString(parts[0] + "\n")
		}
	}
	read := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	read.Stdin = strings.NewReader(in.String())
	out, err := OutputIn(root, read)
	if err != nil {
		return nil
	}
	blobs := make(map[string]string)
	for len(out) > 0 {
		header, rest, ok := bytes.Cut(out, []byte("\n"))
		parts := strings.Fields(string(header))
		if !ok || len(parts) != 3 {
			break
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil || n < 0 || n >= len(rest) {
			break
		}
		blobs[parts[0]] = string(rest[:n])
		out = rest[n+1:]
	}
	return blobs
}

func matchesPointer(root string, e indexEntry, pointer string) bool {
	if !strings.HasPrefix(pointer, "version https://git-lfs.github.com/spec/v1\n") {
		return false
	}
	var oid, size string
	for _, line := range strings.Split(pointer, "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "oid":
			oid, _ = strings.CutPrefix(value, "sha256:")
		case "size":
			size = value
		}
	}
	f, err := workspace.OpenContained(root, e.path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return err == nil && strconv.FormatInt(n, 10) == size && hex.EncodeToString(h.Sum(nil)) == oid
}

// submoduleChanged looks into a submodule's own checkout, which has a config of
// its own, with the same comparison.
func submoduleChanged(ctx context.Context, root string, e indexEntry) bool {
	if info, err := workspace.LstatContained(root, e.path); err != nil || !info.IsDir() {
		return true
	}
	if _, err := workspace.LstatContained(root, filepath.ToSlash(filepath.Join(e.path, ".git"))); err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	state, ok := readGitTreeState(ctx, filepath.Join(root, filepath.FromSlash(e.path)))
	return !ok || state.head != e.sha || len(state.dirty) > 0
}

// indexWritten is the second the index was written in; 0 means unknown, and
// every file is then compared by content.
func indexWritten(gitDir string) int64 {
	dir, err := os.OpenRoot(gitDir)
	if err != nil {
		return 0
	}
	defer dir.Close()
	info, err := dir.Stat("index")
	if err != nil {
		return 0
	}
	return info.ModTime().Unix()
}

// parseIndexDebug reads `git ls-files -z -s -v --debug`: an entry ends in NUL
// and its stat data follows on five lines. git does not promise that format, so
// anything unexpected is an error and the caller does without the shortcut.
func parseIndexDebug(out []byte) ([]indexEntry, error) {
	var entries []indexEntry
	rest := string(out)
	for rest != "" {
		entry, tail, ok := strings.Cut(rest, "\x00")
		if !ok {
			return nil, errors.New("index listing: entry without an end")
		}
		meta, path, found := strings.Cut(entry, "\t")
		parts := strings.Fields(meta)
		if !found || len(parts) != 4 || !IsFullSHA(parts[2]) {
			return nil, fmt.Errorf("index listing: unexpected entry %q", entry)
		}
		e := indexEntry{tag: parts[0], mode: parts[1], sha: parts[2], stage: parts[3], path: path}
		lines := strings.SplitN(tail, "\n", 6)
		if len(lines) != 6 {
			return nil, errors.New("index listing: entry without its stat data")
		}
		var err error
		if e.ctime, err = parseStamp(lines[0], "  ctime: "); err != nil {
			return nil, err
		}
		if e.mtime, err = parseStamp(lines[1], "  mtime: "); err != nil {
			return nil, err
		}
		size, flags, ok := strings.Cut(lines[4], "\t")
		sizeText, okSize := strings.CutPrefix(size, "  size: ")
		flagText, okFlags := strings.CutPrefix(flags, "flags: ")
		n, sizeErr := strconv.ParseUint(sizeText, 10, 32)
		bits, flagErr := strconv.ParseUint(flagText, 16, 64)
		if !ok || !okSize || !okFlags || sizeErr != nil || flagErr != nil {
			return nil, fmt.Errorf("index listing: unexpected stat line %q", lines[4])
		}
		e.size, e.flags = uint32(n), bits
		entries = append(entries, e)
		rest = lines[5]
	}
	return entries, nil
}

func parseStamp(line, prefix string) (stamp, error) {
	value, ok := strings.CutPrefix(line, prefix)
	secText, nsecText, pair := strings.Cut(value, ":")
	sec, secErr := strconv.ParseUint(secText, 10, 32)
	nsec, nsecErr := strconv.ParseUint(nsecText, 10, 32)
	if !ok || !pair || secErr != nil || nsecErr != nil {
		return stamp{}, fmt.Errorf("index listing: unexpected stat line %q", line)
	}
	return stamp{uint32(sec), uint32(nsec)}, nil
}
