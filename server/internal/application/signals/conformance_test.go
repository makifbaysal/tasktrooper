package signals_test

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const targetInfo = `target_info{job="api"}`

// promAnswers serves each PromQL query by a piece of its text.
func (s *SignalsSuite) promAnswers(byText map[string][]map[string]string) {
	s.querier.On("Series", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(
		func(_ context.Context, _ domain.DataSource, _ map[string]string, q domain.SeriesQuery) (domain.SeriesResult, error) {
			out := domain.SeriesResult{}
			for text, labels := range byText {
				if !strings.HasPrefix(q.Query, text) {
					continue
				}
				for _, l := range labels {
					one := 1.0
					out.Series = append(out.Series, domain.Series{Labels: l, Points: []domain.SeriesPoint{{Time: s.now, Value: &one}}})
				}
			}
			return out, nil
		})
}

func apiTarget(env string) map[string]string {
	return map[string]string{
		"__name__": "target_info", "job": "api", "service_version": "4f2a91c", "deployment_environment_name": env,
		"tasktrooper_component": "api", "tasktrooper_convention_version": "1",
	}
}

func routedRequests() map[string]string {
	return map[string]string{"http_request_method": "GET", "http_route": "/orders/{id}", "http_response_status_code": "200"}
}

func (s *SignalsSuite) TestConformanceJudgesTheComponentsOwnTarget() {
	api := s.component(domain.ComponentRoleBackend, "api")
	s.stored(api.ID, domain.EnvironmentProduction)
	s.noEnvironments(api)
	bad := apiTarget("production")
	delete(bad, "service_version")
	s.promAnswers(map[string][]map[string]string{
		"count by (job)":                 {{"job": "api"}, {"job": "api-gateway"}},
		targetInfo:                       {bad},
		"count by (http_request_method,": {routedRequests()},
	})

	r, err := s.svc.Conformance(s.ctx, api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal(domain.ConventionNonconformant, r.Status)
	s.Equal([]string{"service.version"}, r.Missing)
	s.Empty(r.Bindable)
	s.Require().NotNil(r.VersionFound)
	s.Equal(1, *r.VersionFound)
	s.Require().Len(r.Sources, 1)
	s.True(r.Sources[0].Found)
}

func (s *SignalsSuite) TestConformanceOfAnotherEnvironmentIsNotThisOnes() {
	api := s.component(domain.ComponentRoleBackend, "api")
	s.stored(api.ID, domain.EnvironmentProduction)
	s.noEnvironments(api)
	s.promAnswers(map[string][]map[string]string{"count by (job)": {{"job": "api"}}, targetInfo: {apiTarget("staging")}})

	r, err := s.svc.Conformance(s.ctx, api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal(domain.ConventionNoData, r.Status)
}

func (s *SignalsSuite) TestConformanceIsUnknownWhenTheSourceDoesNotAnswer() {
	api := s.component(domain.ComponentRoleBackend, "api")
	s.stored(api.ID, domain.EnvironmentProduction)
	s.noEnvironments(api)
	s.querier.On("Series", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(domain.SeriesResult{}, errors.New("boom"))

	r, err := s.svc.Conformance(s.ctx, api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal(domain.ConventionStatusUnknown, r.Status)
	s.NotEmpty(r.Sources[0].Error)
}

// The GET never queries anything a component of no telemetry has: a library
// is answered without asking a source.
func (s *SignalsSuite) TestConformanceDoesNotApplyToALibrary() {
	lib := s.component(domain.ComponentRoleLibrary, "lib")
	s.stored(lib.ID, domain.EnvironmentProduction)

	r, err := s.svc.Conformance(s.ctx, lib.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal(domain.ConventionNotApplicable, r.Status)
}

func (s *SignalsSuite) bindConformant(targets []map[string]string, existing func(domain.Component) []domain.SignalBinding, suggested ...domain.SignalBinding) (domain.ConventionReport, []uuid.UUID) {
	api := s.component(domain.ComponentRoleBackend, "api")
	s.envs.On("ListEnvironments", mock.Anything, api.RepositoryID).Return(nil, nil)
	s.discoverer.On("Discover", mock.Anything, mock.Anything, mock.Anything).Return(domain.Inventory{Metrics: []string{httpMetric}}, nil).Maybe()
	s.promAnswers(map[string][]map[string]string{
		"count by (job)":                 {{"job": "api"}},
		targetInfo:                       targets,
		"count by (http_request_method,": {routedRequests()},
	})
	stored := existing(api)
	s.bindings.On("ListSignalBindings", mock.Anything, api.ID, domain.EnvironmentProduction).Return(
		func(context.Context, uuid.UUID, domain.DeployEnvironment) ([]domain.SignalBinding, error) {
			return stored, nil
		})
	s.bindings.On("ReplaceDetectedSuggestions", mock.Anything, api.ID, domain.EnvironmentProduction, mock.Anything, mock.Anything).
		Run(func(mock.Arguments) {
			for _, b := range suggested {
				b.ComponentID, b.DataSourceID = api.ID, s.promSource.ID
				stored = append(stored, b)
			}
		}).Return(nil, nil).Maybe()
	var confirmed []uuid.UUID
	s.bindings.On("ConfirmSignalBinding", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		confirmed = append(confirmed, args.Get(1).(uuid.UUID))
	}).Return(domain.SignalBinding{}, nil).Maybe()

	r, err := s.svc.BindConformant(s.ctx, api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	return r, confirmed
}

func offered(signal, recipe, job string) domain.SignalBinding {
	return domain.SignalBinding{
		ID: uuid.New(), Environment: domain.EnvironmentProduction, Signal: signal, RecipeID: recipe,
		Params: map[string]string{"job": job}, Status: domain.SignalBindingSuggested, Source: domain.SignalBindingDetected,
	}
}

func none(domain.Component) []domain.SignalBinding { return nil }

func (s *SignalsSuite) TestBindConformantBindsOnlyTheJudgedServicesConventionRecipes() {
	right := offered("http.requests", "otel-http", "api")
	r, confirmed := s.bindConformant([]map[string]string{apiTarget("production")}, none,
		offered("http.requests", httpRecipe, "api"), offered("http.requests", "otel-http", "api-gateway"), right)
	s.True(r.Conformant)
	s.Equal([]uuid.UUID{right.ID}, confirmed)
	s.Equal([]string{"http.requests"}, r.BoundSignals)
	s.Equal([]string{"http.error_ratio", "http.latency"}, r.Bindable)
}

func (s *SignalsSuite) TestBindConformantNeverReplacesAPersonsBinding() {
	_, confirmed := s.bindConformant([]map[string]string{apiTarget("production")}, func(c domain.Component) []domain.SignalBinding {
		b := s.binding(c, "http.requests", domain.SignalBindingConfirmed, map[string]string{"job": "mine"})
		return []domain.SignalBinding{b}
	}, offered("http.requests", "otel-http", "api"))
	s.Empty(confirmed)
}

func (s *SignalsSuite) TestBindConformantDoesNotMixEnvironments() {
	r, confirmed := s.bindConformant([]map[string]string{apiTarget("production"), apiTarget("staging")}, none, offered("http.requests", "otel-http", "api"))
	s.Equal(domain.ConventionStatusUnknown, r.Status, "its request series cannot be told apart")
	s.Empty(confirmed)

	s.reset()
	prod, staging := apiTarget("production"), apiTarget("staging")
	prod["instance"], staging["instance"] = "10.0.0.1:80", "10.0.0.2:80"
	r, confirmed = s.bindConformant([]map[string]string{prod, staging}, none, offered("http.requests", "otel-http", "api"))
	s.True(r.Conformant, "this environment's instances are told apart")
	s.Empty(confirmed, "the recipe cannot tell them apart")
}

func (s *SignalsSuite) TestBindConformantBindsNothingToNonconformingData() {
	bad := apiTarget("production")
	bad["service_version"] = "v1.2.3"
	r, confirmed := s.bindConformant([]map[string]string{bad}, none, offered("http.requests", "otel-http", "api"))
	s.Equal([]string{"service.version"}, r.Invalid)
	s.Empty(confirmed)
}

func (s *LogsTracesSuite) conformanceFixture(spanAttrs map[string]string) {
	s.bindings.On("ListSignalBindings", mock.Anything, s.api.ID, domain.EnvironmentProduction).Return([]domain.SignalBinding{
		s.binding(s.api.ID, domain.SignalTracesSpans, s.tempo, "tempo-service", map[string]string{"service": "api"}),
	}, nil)
	s.envs.On("ListEnvironments", mock.Anything, s.api.RepositoryID).Return(nil, nil)
	s.lokiValues.On("LabelValues", mock.Anything, mock.Anything, mock.Anything, "service_name").Return([]string{"api"}, nil).Maybe()
	s.logs.On("Logs", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(domain.RuntimeLogPage{Entries: []domain.RuntimeLogEntry{{Fields: map[string]string{"service_name": "api"}}}}, nil).Maybe()
	attrs := map[string]string{
		"resource.service.version": "4f2a91c", "resource.deployment.environment.name": "production",
		"resource.tasktrooper.component": "services/api", "resource.tasktrooper.convention.version": "1",
	}
	for k, v := range spanAttrs {
		attrs[k] = v
	}
	s.traces.On("SearchTraces", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.TraceSummary{{ID: "4bf92f3577b34da6a3ce929d0e0e4736"}}, nil).Maybe()
	s.traces.On("Trace", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(domain.Trace{Spans: []domain.Span{
		{Service: "api", Kind: "server", Attributes: attrs},
		{Service: "other", Kind: "server", Attributes: map[string]string{"resource.tasktrooper.component": "services/other"}},
	}}, nil).Maybe()
}

func (s *LogsTracesSuite) TestConformanceReadsTracesAndAPartialLogStoreFailsNothing() {
	s.tempoValues("api")
	s.conformanceFixture(map[string]string{"http.request.method": "GET", "http.route": "/x", "http.response.status_code": "200"})
	r, err := s.svc.Conformance(s.ctx, s.api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal(domain.ConventionConformant, r.Status, "missing %v invalid %v unknown %v %+v", r.Missing, r.Invalid, r.Unknown, r.Sources)
}

func (s *LogsTracesSuite) TestConformanceNamesWhatServerSpansLack() {
	s.tempoValues("api")
	s.conformanceFixture(map[string]string{"http.request.method": "GET", "http.response.status_code": "200"})
	r, err := s.svc.Conformance(s.ctx, s.api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal([]string{"http.route"}, r.Missing)
}

func (s *LogsTracesSuite) TestConformanceOfUnmatchedRequestsOnlyIsUnknown() {
	s.tempoValues("api")
	s.conformanceFixture(map[string]string{"http.request.method": "GET", "http.response.status_code": "404"})
	r, err := s.svc.Conformance(s.ctx, s.api.ID, domain.EnvironmentProduction)
	s.Require().NoError(err)
	s.Equal([]string{"http_server"}, r.Unknown)
}

func (s *LogsTracesSuite) tempoValues(values ...string) {
	s.tempoLister.On("LabelValues", mock.Anything, mock.Anything, mock.Anything, "resource.service.name").Return(values, nil).Maybe()
}
