package indexer

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

const maxRepositoryFilters = 256

// WorktreeOutputIn is OutputIn for a query that compares files. Comparing one
// runs the filter driver its attributes name, so drivers the checkout's own
// config defines are switched off for this command; the person's own ones, from
// global or system config, stay. A file only such a driver matches is listed as
// changed, which costs a fresh read.
func WorktreeOutputIn(root string, cmd *exec.Cmd) ([]byte, error) {
	names, err := repositoryFilters(root)
	if err != nil {
		return nil, err
	}
	env := cmd.Environ()
	count := 0
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "GIT_CONFIG_COUNT="); ok && value != "" {
			if count, err = strconv.Atoi(value); err != nil || count < 0 {
				return nil, fmt.Errorf("GIT_CONFIG_COUNT %q is not a count", value)
			}
		}
	}
	for name := range names {
		for _, setting := range [][2]string{{"clean", ""}, {"smudge", ""}, {"process", ""}, {"required", "false"}} {
			env = append(env,
				fmt.Sprintf("GIT_CONFIG_KEY_%d=filter.%s.%s", count, name, setting[0]),
				fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", count, setting[1]))
			count++
		}
	}
	cmd.Env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(count))
	return OutputIn(root, cmd)
}

// repositoryFilters names the drivers local and worktree config define, their
// includes too. The context is its own: the command takes nothing from a request.
func repositoryFilters(root string) (map[string]struct{}, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitQueryTimeout)
	defer cancel()
	out, err := OutputIn(root, exec.CommandContext(ctx, "git", "config", "--includes", "--show-scope", "-z", "--name-only", "--get-regexp", `^filter\.`))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	fields := splitNulFields(out)
	names := make(map[string]struct{})
	for i := 0; i+1 < len(fields); i += 2 {
		scope, key := fields[i], strings.TrimPrefix(fields[i+1], "filter.")
		if last := strings.LastIndexByte(key, '.'); last >= 0 && (scope == "local" || scope == "worktree") {
			names[key[:last]] = struct{}{}
		}
	}
	if len(fields)%2 != 0 || len(names) > maxRepositoryFilters {
		return nil, errors.New("the repository's filter drivers cannot be listed")
	}
	return names, nil
}
