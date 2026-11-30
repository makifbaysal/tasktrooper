package board

import (
	"fmt"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// remoteResumeKey names a remote board run's main turn the same way each
// time the task is dispatched again in the same column to the same agent, so
// the run a lost connection left going on the member's computer is attached
// to instead of started twice (domain.TaskExecution.ResumeKey). A run in
// another column, or by another agent, is other work.
func remoteResumeKey(job RunJob, agentRec domain.Agent, member string) string {
	if member == "" {
		return ""
	}
	return fmt.Sprintf("board:%s:%s:%s", job.Task.ID, job.Task.Column, agentRec.ID)
}
