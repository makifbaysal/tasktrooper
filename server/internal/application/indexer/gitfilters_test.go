package indexer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func (s *GitChangesSuite) worktreeStatus() []string {
	out, err := WorktreeOutputIn(s.root, exec.Command("git", noOptionalLocks, "-c", noFSMonitor, "status", "--ignore-submodules=dirty", "--porcelain", "-z", "--no-renames"))
	s.Require().NoError(err)
	paths, ok := parsePorcelainZ(out)
	s.Require().True(ok)
	return paths
}

func (s *GitChangesSuite) program() (string, string) {
	if runtime.GOOS == "windows" {
		s.T().Skip("the marker program is a shell script")
	}
	dir := s.T().TempDir()
	marker, program := filepath.Join(dir, "started"), filepath.Join(dir, "program")
	s.Require().NoError(os.WriteFile(program, []byte("#!/bin/sh\n: > '"+marker+"'\ncat\n"), 0o755))
	return marker, program
}

func (s *GitChangesSuite) touch(rel string) {
	then := time.Now().Add(-time.Hour)
	s.Require().NoError(os.Chtimes(filepath.Join(s.root, rel), then, then))
}

func (s *GitChangesSuite) TestStateQueriesUseOnlyThePersonsOwnFilters() {
	s.write("a.go", "package a\n")
	s.write("b.go", "package b\n")
	head := s.commitAll("x")
	main, linked := s.root, filepath.Join(s.T().TempDir(), "wt")
	s.git("worktree", "add", "-q", "--detach", linked)
	for _, scope := range []string{"local", "worktree", "include"} {
		for _, key := range []string{"clean", "process"} {
			for _, name := range []string{"own", "a.b", "a=b", "Büyük"} {
				if scope != "local" && name != "a.b" {
					continue
				}
				for _, root := range []string{main, linked} {
					s.Run(fmt.Sprintf("%s %s %q %s", scope, key, name, filepath.Base(root)), func() {
						marker, program := s.program()
						s.root = root
						defer func() { s.root = main }()
						s.Require().NoError(os.WriteFile(filepath.Join(main, ".git", "info", "attributes"), []byte("* filter="+name+"\n"), 0o644))
						config := []string{"config"}
						extra := filepath.Join(s.T().TempDir(), "extra")
						switch scope {
						case "worktree":
							s.git("config", "extensions.worktreeConfig", "true")
							config = append(config, "--worktree")
						case "include":
							s.Require().NoError(os.WriteFile(extra, nil, 0o644))
							s.git("config", "include.path", extra)
							defer s.git("config", "--unset", "include.path")
							config = append(config, "--file", extra)
						}
						section := "filter." + name
						s.git(append(config, section+"."+key, program)...)
						s.git(append(config, section+".required", "true")...)
						defer s.git(append(config, "--remove-section", section)...)
						s.touch("a.go")
						s.write("b.go", "package b // edited\n")
						s.Equal([]string{"b.go"}, s.worktreeStatus())
						s.Equal([]string{"b.go"}, s.suspectsSince(head, []string{"a.go", "b.go"}))
						s.NoFileExists(marker)
					})
				}
			}
		}
	}
}

func (s *GitChangesSuite) TestPersonsOwnFilterStillDecides() {
	marker, program := s.program()
	s.T().Setenv("GIT_CONFIG_GLOBAL", filepath.Join(s.T().TempDir(), "config"))
	s.write("a.go", "package a\n")
	s.commitAll("x")
	s.git("config", "--global", "filter.own.clean", program)
	s.write(".git/info/attributes", "*.go filter=own\n")
	s.touch("a.go")
	s.Empty(s.worktreeStatus())
	s.FileExists(marker)
}

func (s *GitChangesSuite) TestPersonsOwnEnvironmentSettingsAreKept() {
	marker, program := s.program()
	s.write("a.go", "package a\r\n")
	s.git("config", "core.safecrlf", "false")
	s.git("-c", "core.autocrlf=true", "add", "-A")
	s.git("commit", "-q", "-m", "x")
	s.T().Setenv("GIT_CONFIG_COUNT", "1")
	s.T().Setenv("GIT_CONFIG_KEY_0", "core.autocrlf")
	s.T().Setenv("GIT_CONFIG_VALUE_0", "true")
	s.git("config", "filter.own.clean", program)
	s.write(".git/info/attributes", "*.go filter=own\n")
	s.touch("a.go")
	s.Empty(s.worktreeStatus())
	s.NoFileExists(marker)
	s.T().Setenv("GIT_CONFIG_COUNT", "many")
	_, err := WorktreeOutputIn(s.root, exec.Command("git", "status"))
	s.Error(err)
}

func (s *GitChangesSuite) TestSubmoduleIsNotEnteredButItsPointerCounts() {
	marker, program := s.program()
	parent, source := s.root, s.T().TempDir()
	s.root = source
	s.git("init", "-q")
	s.write("m.go", "package m\n")
	s.commitAll("module")
	s.root = parent
	s.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "mod")
	s.commitAll("with module")
	s.git("-C", "mod", "config", "filter.own.clean", program)
	s.write(".git/modules/mod/info/attributes", "* filter=own\n")
	s.touch("mod/m.go")
	s.Empty(s.worktreeStatus())
	s.NoFileExists(marker)
	s.git("-C", "mod", "-c", "filter.own.clean=", "commit", "-q", "--allow-empty", "-m", "moved")
	s.NoFileExists(marker, "the fixture itself starts nothing")
	s.Equal([]string{"mod"}, s.worktreeStatus())
	s.NoFileExists(marker)
}

func (s *GitChangesSuite) TestFilterListingFailsClosed() {
	s.write("a.go", "package a\n")
	s.commitAll("x")
	names, err := repositoryFilters(s.root)
	s.NoError(err)
	s.Empty(names)
	var config strings.Builder
	for i := range maxRepositoryFilters + 1 {
		fmt.Fprintf(&config, "[filter \"f%d\"]\n\tclean = cat\n", i)
	}
	s.write(".git/extra", config.String())
	s.git("config", "include.path", "extra")
	_, ok := readGitTreeState(s.ctx, s.root)
	s.False(ok)
	s.write(".git/extra", "[broken\n")
	_, err = repositoryFilters(s.root)
	s.Error(err)
}
