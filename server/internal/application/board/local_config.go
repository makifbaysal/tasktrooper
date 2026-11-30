package board

import (
	"strings"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/designsystem"
	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// LocalConfig is what a run is configured by. It changes rarely, and members'
// computers keep a copy of it; what of it a run gets is AssembleLocal's to say.
type LocalConfig struct {
	Agent      domain.Agent
	Skills     []domain.Skill
	TechStacks []domain.TechStack
	Rules      []domain.OrchestratorRule
	KPIs       []domain.AgentKPI
	Repository domain.Repository
	Workflow   domain.Workflow
	Commands   LocalCommands
	Design     *domain.DesignNote
	Settings   LocalSettings
}

type LocalSettings struct {
	Language          string            `json:"language"`
	AgentArea         string            `json:"agent_area"`
	DefaultModel      string            `json:"default_model,omitempty"`
	DefaultPolicy     domain.ToolPolicy `json:"default_policy"`
	TaskTypeModels    map[string]string `json:"task_type_models"`
	VerifyEnabled     bool              `json:"verify_enabled"`
	VerifyFixAttempts int               `json:"verify_fix_attempts"`
}

// LocalFresh is what is read for one claim and no other.
type LocalFresh struct {
	Job      RunJob        `json:"job"`
	Member   string        `json:"member"`
	Snapshot LocalSnapshot `json:"snapshot"`
	// Policy is what the run's stage allows today, decided by the cloud: the
	// configuration may be the one the run began under.
	Policy domain.ToolPolicy `json:"policy"`
	Facts  LocalFacts        `json:"facts"`
}

// LocalFacts is what the run's context blocks are written from. Analysis and
// RevisionPR are the blocks themselves: what they are cut from, whole documents
// and a pull request, is many times their size.
type LocalFacts struct {
	Score        *domain.AgentPerformanceScore `json:"score,omitempty"`
	ScoreDeltas  []float64                     `json:"score_deltas,omitempty"`
	KPIResults   []domain.AgentKPIResult       `json:"kpi_results,omitempty"`
	Memories     []domain.AgentMemory          `json:"memories,omitempty"`
	Review       *LocalReview                  `json:"review,omitempty"`
	Pipeline     *string                       `json:"pipeline,omitempty"`
	RefQuestions []LocalRefQuestions           `json:"ref_questions,omitempty"`
	RevisionPR   string                        `json:"revision_pr,omitempty"`
	Analysis     string                        `json:"analysis,omitempty"`
	PrevRuns     []domain.TaskAgentRun         `json:"prev_runs,omitempty"`
}

// LocalReview is the annotations a person sent the task back with.
type LocalReview struct {
	Annotations []domain.TaskDocumentAnnotation `json:"annotations"`
	Titles      map[uuid.UUID]string            `json:"titles"`
}

// LocalRefQuestions is the questions of a task this one was derived from.
type LocalRefQuestions struct {
	Label     string                `json:"label"`
	Key       string                `json:"key"`
	Questions []domain.TaskQuestion `json:"questions"`
}

// AssembleLocal selects and renders what the run gets. It reads nothing.
func AssembleLocal(c LocalConfig, f LocalFresh) LocalBundle {
	job := f.Job
	b := configured(LocalBundle{Job: job, Member: f.Member, Snapshot: f.Snapshot}, c)
	x := f.Facts
	b.Context = LocalContext{
		RevisionPR: x.RevisionPR, Analysis: x.Analysis, PrevRuns: x.PrevRuns,
		DesignNote: designsystem.RenderNote(c.Design, domain.ToolAllowedByPolicy("get_design_system", f.Policy)),
		Policy:     &f.Policy,
		Questions:  x.questions(job.Task, f.Snapshot.Questions),
	}
	if x.Score != nil {
		recent := make([]domain.AgentScoreEvent, len(x.ScoreDeltas))
		for i, delta := range x.ScoreDeltas {
			recent[i].Delta = delta
		}
		b.Context.Score = prompt.ScoreContextMessage(*x.Score, recent)
	}
	if len(c.KPIs) > 0 {
		b.Context.KPI = prompt.KPIContextMessage(c.KPIs, x.KPIResults)
	}
	if len(x.Memories) > 0 {
		b.Context.Memory = prompt.MemoryContextMessage(x.Memories, c.Repository.Name)
	}
	if x.Review != nil {
		b.Context.Review = renderReviewAnnotations(job.Task, x.Review.Annotations, x.Review.Titles)
	}
	if x.Pipeline != nil {
		b.Context.Pipeline = revisionPipelineFailureKey.Render(revisionPipelineFailureInput{Report: *x.Pipeline})
	}
	return b
}

// KeepLocalConfig is b as a run that was claimed under c goes on with it, under
// today's restrictions.
func KeepLocalConfig(b LocalBundle, c LocalConfig) LocalBundle {
	return configured(b, c.RestrictedAs(LocalConfig{
		Agent: b.Agent, Workflow: b.Workflow, Repository: b.Repository, Settings: LocalSettings{DefaultPolicy: b.DefaultPolicy},
	}))
}

// RestrictedAs is c with everything stagePolicy reads, and the stages whose
// behaviours the run's own gates go by, as they are now.
func (c LocalConfig) RestrictedAs(now LocalConfig) LocalConfig {
	c.Agent.ToolPolicy, c.Settings.DefaultPolicy = now.Agent.ToolPolicy, now.Settings.DefaultPolicy
	c.Workflow, c.Repository.AutomationTests = now.Workflow, now.Repository.AutomationTests
	return c
}

func configured(b LocalBundle, c LocalConfig) LocalBundle {
	b.Agent, b.Repository, b.Workflow, b.TechStacks, b.Commands = c.Agent, c.Repository, c.Workflow, c.TechStacks, c.Commands
	b.Language, b.AgentArea = c.Settings.Language, c.Settings.AgentArea
	b.DefaultPolicy, b.TaskTypeModels = c.Settings.DefaultPolicy, c.Settings.TaskTypeModels
	b.VerifyEnabled, b.VerifyFixAttempts = c.Settings.VerifyEnabled, c.Settings.VerifyFixAttempts
	b.Skills, b.Rules = nil, nil
	for _, sk := range c.Skills {
		if sk.Enabled {
			b.Skills = append(b.Skills, sk)
		}
	}
	if len(c.TechStacks) > 0 {
		b.Skills = domain.SkillsForStacks(b.Skills, c.TechStacks, domain.ComponentStacks(c.Commands.Components, componentOf(b.Job.Task)))
	}
	for _, rule := range c.Rules {
		b.Rules = append(b.Rules, rule.Content)
	}
	return b
}

func componentOf(task domain.BoardTask) []uuid.UUID {
	if task.ComponentID == nil {
		return nil
	}
	return []uuid.UUID{*task.ComponentID}
}

func (x LocalFacts) questions(task domain.BoardTask, own []domain.TaskQuestion) string {
	var sb strings.Builder
	if task.TaskType.IsDocumentWork() {
		sb.WriteString(renderQuestionsBlock(own, "", task.Key))
	}
	for _, ref := range x.RefQuestions {
		sb.WriteString(renderQuestionsBlock(ref.Questions, ref.Label, ref.Key))
	}
	return sb.String()
}
