package observability

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type fakeConformance struct {
	component uuid.UUID
	env       domain.DeployEnvironment
}

func (f *fakeConformance) Conformance(_ context.Context, id uuid.UUID, env domain.DeployEnvironment) (domain.ConventionReport, error) {
	f.component, f.env = id, env
	return domain.ConventionReport{Status: domain.ConventionNonconformant, Missing: []string{"service.version"}}, nil
}

func TestCheckOTelConformanceJudgesTheNamedComponentOfTheRunsRepository(t *testing.T) {
	f := newFixture()
	conf := &fakeConformance{}
	f.kit.Conformance = conf
	tool := &checkOTelConformanceTool{kit: f.kit}
	ctx := registry.ContextWithRepositoryID(context.Background(), f.repo)

	res := tool.Execute(ctx, `{"component":"`+f.api.Path+`","environment":"staging"}`)
	require.False(t, res.IsError, res.Content)
	assert.Equal(t, f.api.ID, conf.component)
	assert.Equal(t, domain.EnvironmentStaging, conf.env)
	var out struct {
		Conformance domain.ConventionReport `json:"conformance"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.Content), &out))
	assert.Equal(t, []string{"service.version"}, out.Conformance.Missing)

	assert.True(t, tool.Execute(ctx, `{"component":"`+f.api.Path+`","repository_id":"`+uuid.NewString()+`"}`).IsError)
}
