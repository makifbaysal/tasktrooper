package agent

import (
	"context"
	"strings"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// remoteRun is how a board run reached a member's computer.
// A follow-up turn the Router builds on the same context (criteria sweep,
// review verdict) must go to that same computer: without the member a remote
// executor refuses the turn with UnassignedRunError. The run's session
// environment rides upstream's registry.ContextWithSessionEnv, which the
// Router already reads for every follow-up turn.
type remoteRun struct {
	member string
}

type remoteRunKey struct{}

// ContextWithRemoteRun records whose computer the run on ctx executes on. An
// empty member leaves ctx unchanged, so the local edition never carries one.
func ContextWithRemoteRun(ctx context.Context, memberUID string) context.Context {
	memberUID = strings.TrimSpace(memberUID)
	if memberUID == "" {
		return ctx
	}
	return context.WithValue(ctx, remoteRunKey{}, remoteRun{member: memberUID})
}

// RemoteRunMember is whose computer the run on ctx executes on, empty
// outside a remote run. A one-shot model call made for that
// run (a summary, a query rewrite) goes to the same computer.
func RemoteRunMember(ctx context.Context) string {
	run, _ := ctx.Value(remoteRunKey{}).(remoteRun)
	return run.member
}

func addressRemoteRun(ctx context.Context, req *domain.TaskExecution) {
	run, ok := ctx.Value(remoteRunKey{}).(remoteRun)
	if !ok {
		return
	}
	req.MemberUID = run.member
	req.Branch = registry.BranchFromContext(ctx)
	req.PlatformBranch, _ = ctx.Value(platformBranchKey{}).(string)
}

type platformBranchKey struct{}

// ContextWithPlatformBranch records the branch the board commits and pushes
// once the remote run on ctx ends (TaskExecution.PlatformBranch), so a
// follow-up turn is told the same. Empty leaves ctx unchanged.
func ContextWithPlatformBranch(ctx context.Context, branch string) context.Context {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return ctx
	}
	return context.WithValue(ctx, platformBranchKey{}, branch)
}
