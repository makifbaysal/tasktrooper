package localrun

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type ConfigSuite struct{ suite.Suite }

func TestConfigSuite(t *testing.T) { suite.Run(t, new(ConfigSuite)) }

func (s *ConfigSuite) config() RunConfig {
	one, two := uuid.New(), uuid.New()
	return RunConfig{
		LocalConfig: board.LocalConfig{
			Agent:      domain.Agent{ID: one, SystemPrompt: "<&> ", SkillIDs: []uuid.UUID{two}},
			Repository: domain.Repository{ID: two, Name: "shop"},
			Workflow:   domain.Workflow{Stages: []domain.WorkflowStage{{}}},
			Skills:     []domain.Skill{{Name: "b", TechStackID: &one}, {Name: "a"}},
			TechStacks: []domain.TechStack{{ID: one}},
			Rules:      []domain.OrchestratorRule{{Content: "x"}, {Content: "x"}},
			KPIs:       []domain.AgentKPI{{Name: "k"}},
			Commands:   board.LocalCommands{},
			Design:     &domain.DesignNote{ProjectName: "d"},
			Settings:   board.LocalSettings{Language: "tr", TaskTypeModels: map[string]string{"z": "1", "a": "2"}},
		},
		Tools: []domain.ToolDefinition{{Type: "t"}}, ToolNames: []string{"t", "u"},
	}
}

// A field the parts do not carry is a run configured without it.
func (s *ConfigSuite) TestEveryFieldTravels() {
	c := s.config()
	v := reflect.ValueOf(c.LocalConfig)
	for i := range v.NumField() {
		if v.Type().Field(i).Name != "Commands" {
			s.False(v.Field(i).IsZero(), "%s: give it a value here and a part in the manifest", v.Type().Field(i).Name)
		}
	}
	root, parts, err := EncodeConfig(c)
	s.Require().NoError(err)
	got, err := DecodeConfig(root, func(h string) ([]byte, bool) { p, ok := parts[h]; return []byte(p), ok })
	s.Require().NoError(err)
	want, _ := json.Marshal(c)
	have, _ := json.Marshal(got)
	s.Equal(string(want), string(have))
	for range 20 {
		again, _, _ := EncodeConfig(c)
		s.Equal(root, again)
	}
	s.Len(PartsOf(root, []byte(parts[root])), len(parts)+1, "the same rule twice is one part")
	s.Nil(PartsOf(root, []byte(`{}`)))
}

func (s *ConfigSuite) TestAnythingMissingOrChangedIsIncomplete() {
	root, parts, err := EncodeConfig(s.config())
	s.Require().NoError(err)
	for h := range parts {
		for _, bad := range []string{"", parts[h][:len(parts[h])-1], parts[h] + " "} {
			_, err := DecodeConfig(root, func(x string) ([]byte, bool) {
				if x == h {
					return []byte(bad), bad != ""
				}
				return []byte(parts[x]), true
			})
			s.ErrorIs(err, ErrConfigIncomplete)
		}
	}
}
