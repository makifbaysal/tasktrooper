package opsai

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type fakeConformance struct {
	report domain.ConventionReport
	err    error
	since  time.Time
	bound  int
}

func (f *fakeConformance) Conformance(context.Context, uuid.UUID, domain.DeployEnvironment) (domain.ConventionReport, error) {
	return f.report, f.err
}

func (f *fakeConformance) ConformanceSince(_ context.Context, _ uuid.UUID, _ domain.DeployEnvironment, since time.Time) (domain.ConventionReport, error) {
	f.since = since
	return f.report, f.err
}

func (f *fakeConformance) BindConformant(context.Context, uuid.UUID, domain.DeployEnvironment) (domain.ConventionReport, error) {
	f.bound++
	return f.report, nil
}

type fakeInstrumentationTasks struct {
	tasks map[uuid.UUID]domain.InstrumentationTask
}

func (f *fakeInstrumentationTasks) PutInstrumentationTask(_ context.Context, t domain.InstrumentationTask) error {
	if f.tasks == nil {
		f.tasks = map[uuid.UUID]domain.InstrumentationTask{}
	}
	f.tasks[t.TaskID] = t
	return nil
}

func (f *fakeInstrumentationTasks) GetInstrumentationTask(_ context.Context, id uuid.UUID) (domain.InstrumentationTask, error) {
	t, ok := f.tasks[id]
	if !ok {
		return t, port.ErrNotFound
	}
	return t, nil
}

func (s *ServiceSuite) TestCheckInstrumentationPassesOnlyCurrentConformantData() {
	one := 1
	tests := []struct {
		name    string
		report  domain.ConventionReport
		pass    bool
		fixable bool
		says    string
	}{
		{name: "conformant", report: domain.ConventionReport{Status: domain.ConventionConformant, Conformant: true}, pass: true},
		{name: "a library has none", report: domain.ConventionReport{Status: domain.ConventionNotApplicable}, pass: true},
		{name: "missing", report: domain.ConventionReport{Status: domain.ConventionNonconformant, Missing: []string{"session.id"}}, fixable: true, says: "session.id"},
		{name: "older version", report: domain.ConventionReport{Status: domain.ConventionConformant, Conformant: true, Outdated: true, Version: 2, VersionFound: &one}, fixable: true, says: "version 2 is current"},
		{name: "unknown", report: domain.ConventionReport{Status: domain.ConventionStatusUnknown, Unknown: []string{"http_server"}}, says: "http_server"},
		{name: "no data", report: domain.ConventionReport{Status: domain.ConventionNoData}, says: "No telemetry"},
	}
	for _, tt := range tests {
		s.Run(tt.name, func() {
			s.SetupTest()
			id := uuid.New()
			s.Require().NoError(s.marked.PutInstrumentationTask(s.ctx, domain.InstrumentationTask{TaskID: id, ComponentID: s.api.ID, Environment: domain.EnvironmentProduction}))
			s.conformance.report = tt.report
			err := s.svc.CheckInstrumentation(s.ctx, id, nil)
			if tt.pass {
				s.NoError(err)
				return
			}
			var gate *domain.InstrumentationGateError
			s.Require().ErrorAs(err, &gate)
			s.Equal(tt.fixable, gate.Fixable())
			s.Contains(gate.Error(), tt.says)
			s.True(domain.IsMoveRefusal(err))
			s.Zero(s.conformance.bound)
		})
	}
}

func (s *ServiceSuite) TestCheckInstrumentationReadsOnlyWhatArrivedSinceTheDeploy() {
	id, other := uuid.New(), uuid.New()
	s.Require().NoError(s.marked.PutInstrumentationTask(s.ctx, domain.InstrumentationTask{TaskID: id, ComponentID: s.api.ID, Environment: domain.EnvironmentProduction}))
	s.conformance.report = domain.ConventionReport{Status: domain.ConventionConformant, Conformant: true}
	deployed := time.Now().Add(-20 * time.Minute)
	s.Require().NoError(s.svc.CheckInstrumentation(s.ctx, id, &deployed))
	s.Equal(deployed, s.conformance.since)
	s.Equal(1, s.conformance.bound)

	s.conformance.err = errors.New("boom")
	s.Error(s.svc.CheckInstrumentation(s.ctx, id, &deployed), "a failed check is not a pass")
	s.NoError(s.svc.CheckInstrumentation(s.ctx, other, nil), "any other task is not judged")
}

func (s *ServiceSuite) TestEnableLeavesACardTheReleaseEngineerStillHoldsUngated() {
	task, err := s.svc.Enable(s.ctx, s.api.ID, EnableRequest{Goals: []string{"metrics"}, Target: "own_cloud"})
	s.Require().NoError(err)
	s.tasks.board[0].AssigneeAgentID = &s.releaseID
	s.marked.tasks = nil
	again, err := s.svc.Enable(s.ctx, s.api.ID, EnableRequest{Goals: []string{"metrics"}, Target: "own_cloud"})
	s.Require().NoError(err)
	s.Equal(task.ID, again.ID)
	s.Empty(s.marked.tasks)
}

func (s *ServiceSuite) TestEnableOnAnOlderVersionIsAnUpgrade() {
	one := 1
	s.conformance.report = domain.ConventionReport{Version: 2, VersionFound: &one, Status: domain.ConventionConformant, Conformant: true, Outdated: true}
	_, err := s.svc.Enable(s.ctx, s.api.ID, EnableRequest{Goals: []string{"metrics"}, Target: "own_cloud"})
	s.Require().NoError(err)
	s.Contains(s.tasks.created[0].Description, "from version 1 to version 2")
}
