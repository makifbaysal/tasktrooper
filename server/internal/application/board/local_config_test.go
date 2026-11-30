package board

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestALocalRunIsRestrictedByTheClaimAlone(t *testing.T) {
	was := LocalConfig{Agent: domain.Agent{SystemPrompt: "then", ToolPolicy: domain.ToolPolicy{AllowTools: []string{"write_file"}}},
		Repository: domain.Repository{Name: "then", AutomationTests: true}, Settings: LocalSettings{Language: "tr"}}
	now := LocalConfig{Agent: domain.Agent{SystemPrompt: "now", ToolPolicy: domain.ToolPolicy{AllowTools: []string{"read_file"}}},
		Repository: domain.Repository{Name: "now"},
		Workflow:   domain.Workflow{Type: domain.TaskTypeDef{Key: "now"}},
		Settings:   LocalSettings{Language: "en", DefaultPolicy: domain.ToolPolicy{AllowTools: []string{"grep_code"}}}}
	want := was
	want.Agent.ToolPolicy, want.Repository.AutomationTests = now.Agent.ToolPolicy, false
	want.Workflow, want.Settings.DefaultPolicy = now.Workflow, now.Settings.DefaultPolicy
	require.Equal(t, want, was.RestrictedAs(now))

	bundle := AssembleLocal(now, LocalFresh{})
	kept := KeepLocalConfig(bundle, was)
	require.Equal(t, AssembleLocal(want, LocalFresh{}), kept)

	policy := domain.ToolPolicy{AllowTools: []string{"read_file"}}
	b := AssembleLocal(was, LocalFresh{Policy: policy})
	r := NewRunner(RunnerDeps{DefaultPolicy: was.Agent.ToolPolicy})
	r.SetLocalSession(onlyContext{c: b.Context})
	require.Equal(t, policy, r.runPolicy(b.Agent, b.Job.Task, b.Workflow, true))
}

type onlyContext struct {
	LocalSession
	c LocalContext
}

func (o onlyContext) RunContext() LocalContext { return o.c }

func TestTheDesignNoteNamesItsToolOnlyToAnAgentThatHasIt(t *testing.T) {
	c := LocalConfig{Design: &domain.DesignNote{ProjectName: "Shop", BaseVersion: "v1"}}
	note := func(tools ...string) string {
		return AssembleLocal(c, LocalFresh{Policy: domain.ToolPolicy{AllowTools: tools}}).Context.DesignNote
	}
	require.Contains(t, note("get_design_system"), "get_design_system")
	require.NotEmpty(t, note("read_file"))
	require.NotContains(t, note("read_file"), "get_design_system")
}

// A skill that is switched off is in the copy, and never among what a run may load.
func TestASkillThatIsOffIsNotServed(t *testing.T) {
	c := LocalConfig{Skills: []domain.Skill{{Name: "on", Enabled: true}, {Name: "off"}}}
	require.Equal(t, c.Skills[:1], AssembleLocal(c, LocalFresh{}).Skills)
}
