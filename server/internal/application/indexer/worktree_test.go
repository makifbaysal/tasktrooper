package indexer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func (s *GitChangesSuite) changed(commit string) []string {
	paths, err := ChangedSince(s.ctx, s.root, commit)
	s.Require().NoError(err)
	return paths
}

// touched gives every file a stat the index does not know, so that content is
// what decides.
func (s *GitChangesSuite) touched() {
	then := time.Now().Add(-time.Hour)
	listed := s.git("-c", "core.quotepath=off", "ls-files")
	for _, rel := range strings.Split(listed, "\n") {
		full := filepath.Join(s.root, rel)
		if info, err := os.Lstat(full); err == nil && info.Mode().IsRegular() {
			s.Require().NoError(os.Chtimes(full, then, then))
		}
	}
}

func (s *GitChangesSuite) TestStateQueriesUseOnlyThePersonsOwnFilters() {
	if runtime.GOOS == "windows" {
		s.T().Skip("the marker program is a shell script")
	}
	marker := filepath.Join(s.T().TempDir(), "started")
	program := filepath.Join(s.T().TempDir(), "program")
	s.Require().NoError(os.WriteFile(program, []byte("#!/bin/sh\n: > '"+marker+"'\ncat\n"), 0o755))
	s.write("a.go", "package a\n")
	s.write("b.go", "package b\n")
	head := s.commitAll("x")

	for _, scope := range []string{"local", "worktree", "include"} {
		for _, key := range []string{"clean", "process", "smudge"} {
			s.Run(scope+" "+key, func() {
				dir := s.T().TempDir()
				s.write(".git/info/attributes", "* filter=own\n")
				name := "filter.own." + key
				switch scope {
				case "local":
					s.git("config", name, program)
					defer s.git("config", "--unset", name)
				case "worktree":
					s.git("config", "extensions.worktreeConfig", "true")
					s.git("config", "--worktree", name, program)
					defer s.git("config", "--worktree", "--unset", name)
				case "include":
					s.git("config", "--file", filepath.Join(dir, "extra"), name, program)
					s.git("config", "include.path", filepath.Join(dir, "extra"))
					defer s.git("config", "--unset", "include.path")
				}
				s.touched()
				s.write("b.go", "package b // edited\n")
				s.Equal([]string{"b.go"}, s.changed(head))
				s.Equal([]string{"b.go"}, s.changed(""))
				s.Equal([]string{"b.go"}, s.suspectsSince(head, []string{"a.go", "b.go"}))
				s.NoFileExists(marker)
			})
		}
	}
}

func (s *GitChangesSuite) TestSubmoduleIsComparedWithoutItsFilters() {
	if runtime.GOOS == "windows" {
		s.T().Skip("the marker program is a shell script")
	}
	marker := filepath.Join(s.T().TempDir(), "started")
	program := filepath.Join(s.T().TempDir(), "program")
	s.Require().NoError(os.WriteFile(program, []byte("#!/bin/sh\n: > '"+marker+"'\ncat\n"), 0o755))
	parent := s.root
	source := s.T().TempDir()
	s.root = source
	s.git("init", "-q")
	s.write("m.go", "package m\n")
	s.commitAll("module")
	s.root = parent
	s.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "mod")
	s.commitAll("with module")
	s.Empty(s.changed(""))

	s.git("-C", "mod", "config", "filter.own.clean", program)
	s.write(".git/modules/mod/info/attributes", "* filter=own\n")
	then := time.Now().Add(-time.Hour)
	s.Require().NoError(os.Chtimes(filepath.Join(s.root, "mod", "m.go"), then, then))
	s.Empty(s.changed(""))
	s.write("mod/m.go", "package m // edited\n")
	s.Equal([]string{"mod"}, s.changed(""))
	s.NoFileExists(marker)
}

func (s *GitChangesSuite) TestLFSFilesAreCleanUntilTheirContentChanges() {
	content := "binary content\n"
	sum := sha256.Sum256([]byte(content))
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", hex.EncodeToString(sum[:]), len(content))
	for _, scope := range []string{"--local", "--global"} {
		s.Run(scope, func() {
			if scope == "--global" {
				s.T().Setenv("GIT_CONFIG_GLOBAL", filepath.Join(s.T().TempDir(), "config"))
			}
			s.write("a.bin", pointer)
			s.write(".gitattributes", "")
			s.git("add", "-A")
			s.write(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
			s.git("add", ".gitattributes")
			s.git("commit", "-q", "--allow-empty", "-m", "lfs")
			s.git("config", scope, "filter.lfs.clean", "git-lfs clean -- %f")
			s.git("config", scope, "filter.lfs.process", "git-lfs filter-process")
			s.git("config", scope, "filter.lfs.required", "true")
			defer s.git("config", scope, "--remove-section", "filter.lfs")
			s.Empty(s.changed(""), "a pointer that was not fetched")
			s.write("a.bin", content)
			s.Empty(s.changed(""))
			s.write("a.bin", "Binary content\n")
			s.Equal([]string{"a.bin"}, s.changed(""))
			s.write("a.bin", pointer)
		})
	}
}

func (s *GitChangesSuite) TestLineEndingsAreCleanOnlyWhereGitConvertsThem() {
	tests := []struct{ name, autocrlf, attributes string }{
		{"autocrlf", "true", ""},
		{"input", "input", ""},
		{"text attribute", "false", "*.go text\n"},
		{"eol attribute", "false", "*.go eol=crlf\n"},
		{"auto", "false", "* text=auto\n"},
		{"none", "false", ""},
		{"unset", "true", "*.go -text\n"},
	}
	for _, tt := range tests {
		s.Run(tt.name, func() {
			s.git("config", "core.autocrlf", "false")
			s.write(".git/info/attributes", "")
			s.write("a.go", "package a\n\nfunc A() {}\n")
			s.git("add", "-A")
			s.git("commit", "-q", "--allow-empty", "-m", tt.name)
			s.git("config", "core.autocrlf", tt.autocrlf)
			s.write(".git/info/attributes", tt.attributes)
			s.write("a.go", "package a\r\n\r\nfunc A() {}\r\n")
			if tt.name == "none" || tt.name == "unset" {
				s.Equal([]string{"a.go"}, s.changed(""))
				return
			}
			s.Empty(s.changed(""))
			s.write("a.go", "package a\r\n\r\nfunc B() {}\r\n")
			s.Equal([]string{"a.go"}, s.changed(""))
		})
	}
}

func (s *GitChangesSuite) TestEqualSizedEditWithTheIndexedTimesIsStillSeen() {
	s.write("a.go", "package a\n")
	full := filepath.Join(s.root, "a.go")
	now := time.Now()
	s.Require().NoError(os.Chtimes(full, now, now))
	head := s.commitAll("x")
	s.write("a.go", "package b\n")
	s.Require().NoError(os.Chtimes(full, now, now))
	s.Equal([]string{"a.go"}, s.changed(head))
}

func (s *GitChangesSuite) TestChangesAgreeWithGitStatus() {
	for _, rel := range []string{"keep.go", "edit.go", "gone.go", "staged.go", "dir/spa ced ü.go"} {
		s.write(rel, "package x\n")
	}
	first := s.commitAll("first")
	s.write("later.go", "package later\n")
	s.commitAll("second")
	s.write("edit.go", "package edited\n")
	s.write("staged.go", "package staged\n")
	s.git("add", "staged.go")
	s.Require().NoError(os.Remove(filepath.Join(s.root, "gone.go")))
	s.write("intent.go", "package intent\n")
	s.git("add", "-N", "intent.go")
	s.write("new ü.go", "package new\n")

	var want []string
	for _, entry := range strings.Split(s.git("status", "--porcelain", "-z", "--no-renames", "--untracked-files=all"), "\x00") {
		if entry = strings.TrimLeft(entry, " "); entry != "" {
			_, path, _ := strings.Cut(entry, " ")
			want = append(want, strings.TrimLeft(path, " "))
		}
	}
	s.ElementsMatch(want, s.changed(""))
	s.ElementsMatch(append(want, "later.go"), s.changed(first))
	_, err := ChangedSince(s.ctx, s.root, "--output=x")
	s.Error(err)
}

func (s *GitChangesSuite) TestUnbornBranchListsItsFiles() {
	s.write("a.go", "package a\n")
	s.git("add", "a.go")
	s.write("b.go", "package b\n")
	s.ElementsMatch([]string{"a.go", "b.go"}, s.changed(""))
}

func (s *GitChangesSuite) TestParseIndexDebugRefusesWhatItDoesNotKnow() {
	for _, out := range []string{
		"H 100644 e69de29bb2d1d6434b8b29ae775ad8c2e48c5391 0\ta.go\x00",
		"H 100644 e69de29bb2d1d6434b8b29ae775ad8c2e48c5391 0\ta.go\x00  ctime: 1\n  mtime: 1:1\n  dev: 1\tino: 1\n  uid: 1\tgid: 1\n  size: 1\tflags: 0\n",
		"nonsense",
	} {
		_, err := parseIndexDebug([]byte(out))
		s.Error(err)
	}
}

func (s *GitChangesSuite) TestTrackedPathBeyondALinkIsChanged() {
	outside := s.T().TempDir()
	s.write("dir/a.go", "package a\n")
	s.commitAll("x")
	s.Require().NoError(os.Rename(filepath.Join(s.root, "dir"), filepath.Join(outside, "dir")))
	if err := os.Symlink(filepath.Join(outside, "dir"), filepath.Join(s.root, "dir")); err != nil {
		s.T().Skipf("symlinks unavailable: %v", err)
	}
	s.ElementsMatch([]string{"dir/a.go", "dir"}, s.changed(""))
}

func (s *GitChangesSuite) TestSparseSplitIndexAndLinkedWorktreeCheckouts() {
	s.write("kept/a.go", "package a\n")
	s.write("left/b.go", "package b\n")
	head := s.commitAll("x")
	main := s.root
	linked := filepath.Join(s.T().TempDir(), "wt ü")
	s.git("worktree", "add", "-q", "--detach", linked)
	for _, root := range []string{main, linked} {
		s.root = root
		s.Empty(s.changed(head))
		s.git("sparse-checkout", "set", "kept")
		s.NoFileExists(filepath.Join(root, "left", "b.go"))
		s.Empty(s.changed(head), "a file left out of a sparse checkout is no change")
		s.git("update-index", "--split-index")
		s.Empty(s.changed(head))
		s.touched()
		s.Empty(s.changed(head))
		s.write("kept/a.go", "package a // edited\n")
		s.Equal([]string{"kept/a.go"}, s.changed(head))
	}
	s.root = main
}
