package observability

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const checkOTelConformanceToolName = "check_otel_conformance"

type Conformance interface {
	Conformance(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment) (domain.ConventionReport, error)
}

type checkOTelConformanceTool struct{ kit *ToolKit }

func (t *checkOTelConformanceTool) Name() string { return checkOTelConformanceToolName }

func (t *checkOTelConformanceTool) Definition() domain.ToolDefinition {
	return fn(checkOTelConformanceToolName, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"component"},
		"properties": map[string]any{
			"component":     stringSchema(),
			"environment":   environmentSchema(),
			"repository_id": stringSchema(),
		},
	})
}

func (t *checkOTelConformanceTool) Execute(ctx context.Context, arguments string) domain.ToolResult {
	name := t.Name()
	var args struct {
		Component    string `json:"component"`
		Environment  string `json:"environment"`
		RepositoryID string `json:"repository_id"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		return toolError(name, fmt.Sprintf("invalid arguments: %v", err))
	}
	sc, err := t.kit.resolve(ctx, name, args.RepositoryID, args.Component, args.Environment, true)
	if err != nil {
		return toolError(name, err.Error())
	}
	report, err := t.kit.Conformance.Conformance(ctx, sc.component.ID, sc.environment)
	if err != nil {
		return toolError(name, err.Error())
	}
	return toolJSON(name, map[string]any{"component": sc.component.Path, "conformance": report})
}
