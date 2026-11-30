package board

import (
	"context"
	"strings"

	"github.com/makifbaysal/tasktrooper/server/internal/application/runtrace"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// startRemoteRunTrace opens the trace of a run on a member's computer. This
// process never opens a path of that checkout, so the trace is marked remote: no
// hashes, and the changed files come from the computer's own git (below).
func (r *Runner) startRemoteRunTrace(ctx context.Context, job RunJob, co *remoteCheckout, displayRoot, workDir, branch string, columnBefore domain.TaskColumn) *runtrace.Recorder {
	if r.traces == nil {
		return nil
	}
	meta := runtrace.Meta{
		RunID: job.Run.ID, TaskID: job.Task.ID, AgentID: job.Run.AgentID,
		Remote: true, DisplayRoot: displayRoot, Branch: branch, ColumnBefore: string(columnBefore),
	}
	if co != nil {
		meta.WorkspacePath = co.workspace
		meta.BaseSHA = co.head
	}
	return runtrace.Start(ctx, r.traces, meta)
}

func (r *Runner) finishRunTraceAt(ctx context.Context, rec *runtrace.Recorder, co *remoteCheckout) {
	if co == nil {
		r.finishRunTrace(ctx, rec)
		return
	}
	if rec == nil {
		return
	}
	rec.Abandon(ctx)
	runtrace.Finalize(ctx, r.traces, remoteInspector{co: co}, rec.Meta(), rec.Dropped())
}

// remoteInspector answers the run trace's git questions through the member's
// computer. The kind of each change (added, deleted) is not in a name-only
// diff, so a changed file is reported as "X"; the count of tracked files is
// unknown and so is 0.
type remoteInspector struct{ co *remoteCheckout }

var _ port.RunGitInspector = remoteInspector{}

func (i remoteInspector) HeadSHA(ctx context.Context, _ string) (string, error) {
	status, err := i.co.checkouts.Status(ctx, i.co.member, i.co.workspace)
	return status.Head, err
}

func (i remoteInspector) ChangesSince(ctx context.Context, _, base string) ([]port.RunGitFile, error) {
	diff, err := i.co.checkouts.Diff(ctx, i.co.member, i.co.workspace, port.CheckoutDiffQuery{Base: base, NameOnly: true})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []port.RunGitFile
	for _, name := range diff.Files {
		if name = strings.TrimSpace(name); name != "" && !seen[name] {
			seen[name] = true
			files = append(files, port.RunGitFile{Path: name, Status: "X"})
		}
	}
	status, err := i.co.checkouts.Status(ctx, i.co.member, i.co.workspace)
	if err != nil {
		return files, nil
	}
	for _, f := range status.Files {
		if f.Worktree == "?" && !seen[f.Path] {
			seen[f.Path] = true
			files = append(files, port.RunGitFile{Path: f.Path, Status: "?"})
		}
	}
	return files, nil
}

func (i remoteInspector) TrackedFileCount(context.Context, string, string) (int, error) {
	return 0, nil
}
