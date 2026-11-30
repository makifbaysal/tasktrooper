package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// The session a reflection runs in. Everything in its prompt may have been
// written to steer it, so it is given nothing to be steered into: no tool, no
// MCP server, no settings, hooks or memory of any origin, no credentials but
// its own login's, and an empty directory nobody else can write to. The flags
// and the environment are session_limited.go's; the directory is checked for a
// CLAUDE.md above it, and the session leaves no transcript.

const (
	reflectDirPattern = "tasktrooper-reflection-"
	reflectLineLimit  = 4 << 20
	reflectErrorText  = 2000
)

func reflectArgs(model string) []string {
	args := append([]string{"--print", "--output-format", "stream-json", "--verbose"}, noToolArgs...)
	args = append(args, "--no-session-persistence", "--tools", "", "--max-turns", "1")
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

// newReflectDir is a fresh directory only this user can read, outside every
// workspace. A CLAUDE.md above it would be read into the session.
func newReflectDir() (string, error) {
	dir, err := os.MkdirTemp("", reflectDirPattern) // 0700
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	home, _ := os.UserHomeDir()
	for at := dir; ; at = filepath.Dir(at) {
		names := []string{"CLAUDE.md", "CLAUDE.local.md"}
		// Windows keeps the temporary directory under the home directory,
		// where this one is the person's own setting source, and is off.
		if at != home {
			names = append(names, filepath.Join(".claude", "CLAUDE.md"))
		}
		for _, name := range names {
			if _, err := os.Lstat(filepath.Join(at, name)); err == nil {
				_ = os.RemoveAll(dir)
				return "", fmt.Errorf("%s would be read into the session", filepath.Join(at, name))
			}
		}
		if filepath.Dir(at) == at {
			return dir, nil
		}
	}
}

func runReflection(ctx context.Context, cfg config, req reflectStart) (string, error) {
	dir, err := newReflectDir()
	if err != nil {
		return "", fmt.Errorf("no directory for the session: %w", err)
	}
	defer removeReflectTraces(dir)

	cmd, err := commandFor(cfg.claudeBin, reflectArgs(req.Model)...)
	if err != nil {
		return "", err
	}
	cmd.Dir = dir
	cmd.Env = append(noToolEnv(), noGitHubLoginVar+"=1", "GH_CONFIG_DIR="+hiddenGitHubConfig, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	cmd.Stdin = strings.NewReader(req.Prompt)
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, left: 64 << 10}
	// Something the CLI started that holds the pipe must not hold the run.
	cmd.WaitDelay = claudeReapTimeout
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	group, err := startProcessGroup(cmd)
	if err != nil {
		return "", fmt.Errorf("could not start Claude Code: %w", err)
	}
	defer group.release()

	exited := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killProcessGroup(group, claudeGrace, exited)
		case <-exited:
		}
	}()
	answer, failed := readReflection(stdout)
	waitErr := cmd.Wait()
	close(exited)

	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		err = errors.New("the session passed its time limit and was stopped")
	case ctx.Err() != nil:
		err = errors.New("the session was stopped")
	case failed != "":
		err = errors.New(failed)
	case answer == "" && errors.As(waitErr, &exit):
		err = errors.New(firstNonEmpty(strings.TrimSpace(stderr.String()), fmt.Sprintf("Claude Code ended with status %d", exit.ExitCode())))
	case answer == "" && waitErr != nil:
		err = waitErr
	}
	redact := heldSecretRedactor(cfg.policy, map[string]string{"runner-token": cfg.runnerToken, "reflection-token": req.Token})
	scrub := func(s string) string {
		if redact == nil {
			return s
		}
		return string(redact([]byte(s)))
	}
	if err != nil {
		text := scrub(err.Error())
		if len(text) > reflectErrorText {
			text = text[:reflectErrorText]
		}
		return "", errors.New(strings.ToValidUTF8(text, ""))
	}
	return scrub(answer), nil
}

// readReflection reads the stream to its end for the closing result document.
func readReflection(r io.Reader) (answer, failed string) {
	lines := bufio.NewReaderSize(r, outputReadBuffer)
	for {
		line, _, err := readLimitedLine(lines, reflectLineLimit)
		var doc struct {
			Type    string `json:"type"`
			Result  string `json:"result"`
			IsError bool   `json:"is_error"`
			Subtype string `json:"subtype"`
		}
		if json.Unmarshal(line, &doc) == nil && doc.Type == "result" {
			answer = doc.Result
			if doc.IsError {
				failed = firstNonEmpty(doc.Result, doc.Subtype, "the model failed")
			}
		}
		if err != nil {
			return answer, failed
		}
	}
}

type limitedWriter struct {
	w    io.Writer
	left int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	take := min(len(p), l.left)
	l.left -= take
	_, _ = l.w.Write(p[:take])
	return len(p), nil
}

var notPathLetter = regexp.MustCompile(`[^A-Za-z0-9]`)

// removeReflectTraces takes the directory away, and the project folder the
// CLI may have made for it: the directory's name is random, so nothing else
// can be in there.
func removeReflectTraces(dir string) {
	base := os.Getenv("CLAUDE_CONFIG_DIR")
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, ".claude")
		}
	}
	if base != "" && strings.Contains(dir, reflectDirPattern) {
		_ = os.RemoveAll(filepath.Join(base, "projects", notPathLetter.ReplaceAllString(dir, "-")))
	}
	for range 3 {
		err := os.RemoveAll(dir)
		if err == nil {
			return
		}
		if runtime.GOOS != "windows" {
			log.Warn().Err(err).Msg("the reflection's directory could not be removed")
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}
