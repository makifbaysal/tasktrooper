package opsai

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// maxInstrumentationWindow keeps the check on recent data: what arrived a
// week after the deploy says as much about it, and costs less to read.
const maxInstrumentationWindow = 24 * time.Hour

// Conformance is signals.Service.
type Conformance interface {
	Conformance(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment) (domain.ConventionReport, error)
	ConformanceSince(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment, since time.Time) (domain.ConventionReport, error)
	BindConformant(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment) (domain.ConventionReport, error)
}

// CheckInstrumentation refuses (domain.InstrumentationGateError) releasing an
// instrumentation task unless what its component reported since deployedAt
// conforms to the current convention; any other task passes. Passing also
// binds the signals the data feeds.
func (s *Service) CheckInstrumentation(ctx context.Context, taskID uuid.UUID, deployedAt *time.Time) error {
	if s.instrumentationTasks == nil || s.conformance == nil {
		return nil
	}
	t, err := s.instrumentationTasks.GetInstrumentationTask(ctx, taskID)
	if errors.Is(err, port.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	since := s.now().Add(-maxInstrumentationWindow)
	if deployedAt != nil && deployedAt.After(since) {
		since = *deployedAt
	}
	r, err := s.conformance.ConformanceSince(ctx, t.ComponentID, t.Environment, since)
	if err != nil {
		return err
	}
	if r.Status == domain.ConventionNotApplicable {
		return nil
	}
	if !r.Conformant || r.Outdated {
		return domain.NewInstrumentationGateError(r, instrumentationGateKey.Render(instrumentationGateInput{
			Status: string(r.Status), Environment: string(t.Environment), Outdated: r.Conformant && r.Outdated,
			Version: r.Version, VersionFound: versionText(r), Missing: r.Missing, Invalid: r.Invalid, Unknown: r.Unknown,
		}))
	}
	if _, err := s.conformance.BindConformant(ctx, t.ComponentID, t.Environment); err != nil {
		log.Warn().Err(err).Str("component_id", t.ComponentID.String()).Msg("opsai: binding a conformant component's signals failed")
	}
	return nil
}
