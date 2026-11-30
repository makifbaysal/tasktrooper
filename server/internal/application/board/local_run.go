package board

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// A run the hosted board offers and a member's own computer carries out
// (server/.ai/executor.md, "Board runs"). The cloud builds the bundle when the
// computer claims the run; the computer then runs this package's Runner
// against it and writes back through LocalWrite. Nothing on this server's own
// board reaches any of it: the session is set by platform/executor/boardruns
// alone.

// LocalBundle is everything a run needs to start away from the database.
type LocalBundle struct {
	Job        RunJob             `json:"job"`
	Member     string             `json:"member"`
	Agent      domain.Agent       `json:"agent"`
	Skills     []domain.Skill     `json:"skills"`
	TechStacks []domain.TechStack `json:"tech_stacks"`
	Rules      []string           `json:"rules"`
	Repository domain.Repository  `json:"repository"`
	Workflow   domain.Workflow    `json:"workflow"`
	Language   string             `json:"language"`
	AgentArea  string             `json:"agent_area"`

	Context  LocalContext  `json:"context"`
	Snapshot LocalSnapshot `json:"snapshot"`
	Commands LocalCommands `json:"commands"`

	DefaultPolicy     domain.ToolPolicy `json:"default_policy"`
	TaskTypeModels    map[string]string `json:"task_type_models"`
	VerifyEnabled     bool              `json:"verify_enabled"`
	VerifyFixAttempts int               `json:"verify_fix_attempts"`
}

// LocalContext is runContextBlocks as it travels.
type LocalContext struct {
	Score      string                `json:"score"`
	KPI        string                `json:"kpi"`
	Memory     string                `json:"memory"`
	RevisionPR string                `json:"revision_pr"`
	Pipeline   string                `json:"pipeline"`
	Analysis   string                `json:"analysis"`
	Questions  string                `json:"questions"`
	Review     string                `json:"review"`
	DesignNote string                `json:"design_note"`
	PrevRuns   []domain.TaskAgentRun `json:"prev_runs"`
	// Policy is the run's tool policy as the cloud decided it at the claim.
	Policy *domain.ToolPolicy `json:"policy,omitempty"`
}

// LocalSnapshot is the task as the cloud last saw it. Every write answers a
// fresh one, so the run reads its own moves without asking.
type LocalSnapshot struct {
	Task      domain.BoardTask             `json:"task"`
	Criteria  []domain.AcceptanceCriterion `json:"criteria"`
	TestCases []domain.TaskTestCase        `json:"test_cases"`
	Comments  []domain.TaskComment         `json:"comments"`
	Questions []domain.TaskQuestion        `json:"questions"`
	// Decided: this run's reviewer already gave its verdict in this round.
	Decided bool `json:"decided"`
}

// LocalCommands answers the project model's questions about verification.
type LocalCommands struct {
	Components  []domain.Component                  `json:"components"`
	ByComponent map[uuid.UUID][]domain.LocalCommand `json:"by_component"`
	All         []domain.LocalCommand               `json:"all"`
	Area        []uuid.UUID                         `json:"area"`
}

// LocalSession is what a run on the member's computer has instead of the
// cloud's services. Nil on every server.
type LocalSession interface {
	RunContext() LocalContext
	// ResumeSession is the CLI session this run was in before the computer or
	// the app restarted; "" starts it fresh.
	ResumeSession() string
	// WorkspaceKey names a checkout on this computer across runs, so a
	// revision finds the session its earlier round ran in.
	WorkspaceKey(rel string) string
	Ask(ctx context.Context, content string, req domain.ClarificationRequest) error
	EnsurePR(ctx context.Context, title string) (string, error)
	Decided(ctx context.Context) bool
}

// SetLocalSession makes the runner carry out runs on this computer.
func (r *Runner) SetLocalSession(s LocalSession) { r.local = s }

// RunLocal carries out one claimed run to its end. Cancel(run id) stops it;
// parent ending means the app is closing and the run is picked up again later.
func (r *Runner) RunLocal(parent context.Context, job RunJob) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer r.registerCancel(job.Run.ID, cancel)()
	return r.execute(parent, ctx, cancel, job)
}

// hostExecuted reports whether the run goes to an executor instead of the
// in-process agent loop: on a member's own computer every provider does.
func (r *Runner) hostExecuted(p domain.LLMProviderType) bool {
	return r.local != nil || domain.RequiresHostExecutor(p)
}

func (c LocalContext) blocks(comments []domain.TaskComment) runContextBlocks {
	return runContextBlocks{
		score: c.Score, kpi: c.KPI, memory: c.Memory, revisionPR: c.RevisionPR, pipeline: c.Pipeline,
		analysis: c.Analysis, questions: c.Questions, review: c.Review, prevRuns: c.PrevRuns, comments: comments,
	}
}

func (r *Runner) reviewDecided(ctx context.Context, job RunJob) bool {
	if r.local != nil {
		return r.local.Decided(ctx)
	}
	return r.reviewQuorum.HasDecided(ctx, job.Task.ID, job.Task.Column, job.Run.AgentID)
}

// runPolicy is what the run's tools are decided by, wherever it runs.
func (r *Runner) runPolicy(agentRec domain.Agent, task domain.BoardTask, wf domain.Workflow, automation bool) domain.ToolPolicy {
	if r.local != nil {
		// The cloud's word, whatever the configuration here would say.
		if decided := r.local.RunContext().Policy; decided != nil {
			return *decided
		}
	}
	return stagePolicy(r.defaultPolicy, agentRec, task, wf, automation)
}

func stagePolicy(defaults domain.ToolPolicy, agentRec domain.Agent, task domain.BoardTask, wf domain.Workflow, automation bool) domain.ToolPolicy {
	uplifted := domain.UpliftWorkspaceTools(domain.MergeToolPolicy(defaults, agentRec.ToolPolicy))
	stage, _ := wf.Stage(task.Column)
	policy := domain.RestrictToolsForStage(uplifted, stage, wf.Type)
	if automation {
		policy = domain.KeepWorkspaceWriters(policy, uplifted)
	}
	return policy
}

// LocalWrite is one board write of a run on a member's computer. Who makes
// it, for which task, is the claimed run's to say, never the computer's.
type LocalWrite struct {
	Kind          string                       `json:"kind"`
	Column        domain.TaskColumn            `json:"column,omitempty"`
	System        bool                         `json:"system,omitempty"`
	Reason        string                       `json:"reason,omitempty"`
	Content       string                       `json:"content,omitempty"`
	Informational bool                         `json:"informational,omitempty"`
	Resource      string                       `json:"resource,omitempty"`
	Clarification *domain.ClarificationRequest `json:"clarification,omitempty"`
	// An image the run's own tool took, for the task.
	Filename    string `json:"filename,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Data        []byte `json:"data,omitempty"`
}

const (
	LocalWriteMove    = "move"
	LocalWriteComment = "comment"
	LocalWriteAsk     = "ask"
	LocalWriteBlock   = "block"
	LocalWritePark    = "park"
	LocalWritePR      = "ensure_pr"
	LocalWriteSync    = "sync"
	LocalWriteAttach  = "attach"
)

// LocalWriteResult is the write's answer.
type LocalWriteResult struct {
	Column     domain.TaskColumn      `json:"column,omitempty"`
	URL        string                 `json:"url,omitempty"`
	Task       *domain.BoardTask      `json:"task,omitempty"`
	Comment    domain.TaskComment     `json:"comment"`
	Attachment *domain.AttachmentMeta `json:"attachment,omitempty"`
}

// ErrLocalWriteRefused is a write the run may not make.
var ErrLocalWriteRefused = errors.New("this run may not do that")

// LocalWorkspaceKey names one checkout on one member's computer.
func LocalWorkspaceKey(member, rel string) string {
	return "member:" + member + ":" + strings.Trim(rel, "/")
}
