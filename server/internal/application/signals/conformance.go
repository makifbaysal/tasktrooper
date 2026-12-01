package signals

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/datasource"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const (
	conventionWindow    = time.Hour
	conventionCacheTTL  = 2 * time.Minute
	conventionCacheSize = 256
	// targetWindow outlives a scrape gap but not a replaced instance.
	targetWindow     = 5 * time.Minute
	targetStep       = time.Minute
	conventionTraces = 10
	conventionLogs   = 200
	// minIdentityScore keeps a service whose name merely contains the
	// component's from being judged, or bound, as the component.
	minIdentityScore = 2

	// Tempo's adapter keeps this many attributes: at the cap an absent one
	// may only have been cut.
	tempoResourceCap = 32
	tempoSpanCap     = 128
	resourcePrefix   = "resource."
)

// conformanceRead is the evidence of one source.
type conformanceRead struct {
	evidence domain.ConventionEvidence
	// services are the identities the evidence was found under, what a
	// binding must name to be made automatically.
	services []string
	// otherEnvironments: the same service also reports another environment
	// here, so a query with no environment in it would mix them.
	otherEnvironments bool
}

// Conformance judges what the connected sources returned for the component
// in the last hour against the OpenTelemetry convention.
func (s *Service) Conformance(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment) (domain.ConventionReport, error) {
	l, err := s.lookup(ctx)
	if err != nil {
		return domain.ConventionReport{}, err
	}
	scope := s.cacheScope(ctx)
	key := scope + "\x00" + componentID.String() + "\x00" + string(env) + "\x00" + l.version()
	if r, ok := s.conventionCache.get(key, s.now()); ok {
		return r, nil
	}
	gen := s.conventionCache.generation(scope)
	r, _, err := s.conformance(ctx, l, componentID, env, s.now().Add(-conventionWindow))
	if err != nil {
		return domain.ConventionReport{}, err
	}
	s.conventionCache.put(scope, key, r, s.now(), gen)
	return r, nil
}

// ConformanceSince is Conformance of what arrived after since, never cached.
func (s *Service) ConformanceSince(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment, since time.Time) (domain.ConventionReport, error) {
	l, err := s.lookup(ctx)
	if err != nil {
		return domain.ConventionReport{}, err
	}
	r, _, err := s.conformance(ctx, l, componentID, env, since)
	return r, err
}

func (s *Service) conformance(ctx context.Context, l lookup, componentID uuid.UUID, env domain.DeployEnvironment, since time.Time) (domain.ConventionReport, map[uuid.UUID]conformanceRead, error) {
	fail := func(err error) (domain.ConventionReport, map[uuid.UUID]conformanceRead, error) {
		return domain.ConventionReport{}, nil, err
	}
	if !env.Valid() {
		return fail(fmt.Errorf("unknown environment %q: %w", env, ErrInvalidInput))
	}
	comp, err := s.components.GetComponent(ctx, componentID)
	if err != nil {
		return fail(err)
	}
	bindings, err := s.bindings.ListSignalBindings(ctx, componentID, env)
	if err != nil {
		return fail(err)
	}
	subject := domain.ConventionSubject{Role: comp.Role.Get(), Path: comp.Path, Environment: env}
	var evidence domain.ConventionEvidence
	bound := map[string]bool{}
	for _, b := range bindings {
		if b.Status == domain.SignalBindingConfirmed {
			bound[b.Signal] = true
		}
	}
	accepted := map[uuid.UUID]conformanceRead{}
	sources := []domain.ConventionSourceResult{}
	failed := false
	if domain.JudgeOTelConvention(s.conventions, subject, evidence).Status != domain.ConventionNotApplicable {
		envs, err := s.environments.ListEnvironments(ctx, comp.RepositoryID)
		if err != nil {
			return fail(err)
		}
		names := componentNames(comp, slices.DeleteFunc(slices.Clone(envs), func(e domain.ComponentEnvironment) bool {
			return e.ComponentID != comp.ID || e.Environment != env
		}))
		var asked []domain.DataSource
		for _, ds := range l.order {
			if s.conventionReads(ds.Kind) {
				asked = append(asked, ds)
			}
		}
		c := &conformanceCollector{s: s, rd: s.reader(l), env: env, names: names, role: subject.Role, bindings: bindings, since: since, until: s.now()}
		ctx, cancel := context.WithTimeout(ctx, s.goldenBudget)
		defer cancel()
		results := fanOut(ctx, len(asked), s.concurrency, s.goldenBudget,
			func(i int) uuid.UUID { return asked[i].ID },
			func(ctx context.Context, i int) (conformanceRead, error) { return c.read(ctx, asked[i]) })
		for i, r := range results {
			ds := asked[i]
			res := domain.ConventionSourceResult{DataSourceID: ds.ID, Name: ds.Name, Kind: ds.Kind, Found: !r.value.evidence.Empty()}
			if r.err != nil {
				failed = true
				res.Error = readError(r.err, s.queryTimeout).Message
			}
			sources = append(sources, res)
			if !res.Found {
				continue
			}
			accepted[ds.ID] = r.value
			evidence.Resources = append(evidence.Resources, r.value.evidence.Resources...)
			evidence.Spans = append(evidence.Spans, r.value.evidence.Spans...)
			evidence.Metrics = append(evidence.Metrics, r.value.evidence.Metrics...)
			evidence.Events = append(evidence.Events, r.value.evidence.Events...)
		}
	}
	evidence.Bound = bound
	report := domain.JudgeOTelConvention(s.conventions, subject, evidence)
	if report.Status == domain.ConventionNoData && failed {
		report.Status = domain.ConventionStatusUnknown
	}
	report.ComponentID, report.Sources, report.CheckedAt = componentID, sources, s.now()
	if report.Conformant {
		relevant := s.relevant(subject.Role)
		for _, feed := range s.convention(report).FeedsOf(report) {
			if relevant[feed] && !bound[feed] {
				report.Bindable = append(report.Bindable, feed)
			}
		}
	}
	return report, accepted, nil
}

func (s *Service) convention(r domain.ConventionReport) domain.OTelConvention {
	for _, c := range s.conventions {
		if r.VersionFound != nil && c.Version == *r.VersionFound {
			return c
		}
	}
	return s.conventions[len(s.conventions)-1]
}

// BindConformant is Conformance, after which conformant data's unbound
// signals are bound to it: only through a recipe the convention names, on a
// source whose data was judged, for the very service judged, and never over
// what a person confirmed or dismissed.
func (s *Service) BindConformant(ctx context.Context, componentID uuid.UUID, env domain.DeployEnvironment) (domain.ConventionReport, error) {
	l, err := s.lookup(ctx)
	if err != nil {
		return domain.ConventionReport{}, err
	}
	report, accepted, err := s.conformance(ctx, l, componentID, env, s.now().Add(-conventionWindow))
	if err != nil || len(report.Bindable) == 0 {
		return report, err
	}
	list, err := s.Suggest(ctx, componentID, env)
	if err != nil {
		return domain.ConventionReport{}, err
	}
	recipes := s.convention(report).Recipes
	for _, sig := range list.Signals {
		if !slices.Contains(report.Bindable, sig.Signal) || sig.Status != domain.SignalStateSuggested {
			continue
		}
		for _, b := range sig.Suggestions {
			if !slices.Contains(recipes, b.RecipeID) || len(b.NeedsParams) > 0 ||
				!conventionTarget(accepted[b.DataSourceID], l.recipes[b.RecipeID], b.Params, env) {
				continue
			}
			if _, err := s.bindings.ConfirmSignalBinding(ctx, b.ID); err != nil {
				return domain.ConventionReport{}, err
			}
			report.BoundSignals = append(report.BoundSignals, sig.Signal)
			break
		}
	}
	report.Bindable = slices.DeleteFunc(report.Bindable, func(id string) bool { return slices.Contains(report.BoundSignals, id) })
	s.dropAnswers(ctx)
	return report, nil
}

func conventionTarget(got conformanceRead, r domain.Recipe, params map[string]string, env domain.DeployEnvironment) bool {
	if !slices.Contains(got.services, identityParam(params)) {
		return false
	}
	if slices.Contains(r.Params, "env") {
		return envNamed(params["env"], env)
	}
	return !got.otherEnvironments
}

func identityParam(params map[string]string) string {
	if v := params["service"]; v != "" {
		return v
	}
	return params["job"]
}

func envNamed(value string, env domain.DeployEnvironment) bool {
	return slices.Contains(domain.TelemetryEnvironmentNames(env), strings.ToLower(strings.TrimSpace(value)))
}

// otherEnvironment: the resource says it runs in an environment this product
// knows as another one. An unrecognised value stays and is judged.
func otherEnvironment(r domain.ConventionResource, env domain.DeployEnvironment) bool {
	for _, key := range []string{domain.AttrEnvironmentName, domain.AttrEnvironmentLegacy} {
		v := r.Attributes[key]
		if v == "" && r.Underscored {
			v = r.Attributes[domain.UnderscoredName(key)]
		}
		if v == "" {
			continue
		}
		if envNamed(v, env) {
			return false
		}
		for _, e := range []domain.DeployEnvironment{domain.EnvironmentProduction, domain.EnvironmentStaging, domain.EnvironmentPreview, domain.EnvironmentDevelopment} {
			if envNamed(v, e) {
				return true
			}
		}
		return false
	}
	return false
}

func (s *Service) conventionReads(kind domain.DataSourceKind) bool {
	switch kind {
	case domain.DataSourceKindPrometheus, domain.DataSourceKindGCPMonitoring, domain.DataSourceKindTempo,
		domain.DataSourceKindTaskTrooperTelemetry, domain.DataSourceKindLoki, domain.DataSourceKindElasticsearch:
		return true
	}
	return false
}

type conformanceCollector struct {
	s        *Service
	rd       *reader
	env      domain.DeployEnvironment
	names    []string
	role     domain.ComponentRole
	bindings []domain.SignalBinding
	since    time.Time
	until    time.Time
}

func (c *conformanceCollector) read(ctx context.Context, ds domain.DataSource) (conformanceRead, error) {
	if ds.Kind == domain.DataSourceKindPrometheus || ds.Kind == domain.DataSourceKindGCPMonitoring {
		return c.metrics(ctx, ds)
	}
	return c.recipes(ctx, ds)
}

func (c *conformanceCollector) confirmedParams(ds uuid.UUID, recipe string) []map[string]string {
	var out []map[string]string
	for _, b := range c.bindings {
		if b.Status == domain.SignalBindingConfirmed && b.DataSourceID == ds && (recipe == "" || b.RecipeID == recipe) && identityParam(b.Params) != "" {
			out = append(out, b.Params)
		}
	}
	return out
}

func (c *conformanceCollector) series(ctx context.Context, ds domain.DataSource, query string) ([]domain.Series, error) {
	res, err := within(ctx, c.s.queryTimeout, func(ctx context.Context) (domain.SeriesResult, error) {
		return c.rd.batch.Query(ctx, ds.ID, domain.SeriesQuery{Query: query, From: c.until.Add(-targetWindow), To: c.until, Step: targetStep})
	})
	return res.Series, err
}

// live drops what has stopped reporting: a replaced instance's last resource
// would otherwise keep failing (or passing) the new one's check.
func live(s domain.Series, now time.Time) bool {
	for i := len(s.Points) - 1; i >= 0; i-- {
		if s.Points[i].Value != nil {
			return now.Sub(s.Points[i].Time) <= 2*targetStep
		}
	}
	return false
}

func (c *conformanceCollector) metrics(ctx context.Context, ds domain.DataSource) (conformanceRead, error) {
	var out conformanceRead
	found, err := c.series(ctx, ds, "count by (job) (target_info)")
	if err != nil {
		return out, err
	}
	confirmed := c.confirmedParams(ds.ID, "")
	for _, f := range found {
		job := f.Labels["job"]
		if job == "" || (matchScore(job, c.names) < minIdentityScore &&
			!slices.ContainsFunc(confirmed, func(p map[string]string) bool { return identityParam(p) == job })) {
			continue
		}
		series, err := c.series(ctx, ds, fmt.Sprintf("target_info{job=%s}", strconv.Quote(job)))
		if err != nil {
			return out, err
		}
		var instances []string
		kept, mixed := false, false
		for _, sr := range series {
			if !live(sr, c.until) {
				continue
			}
			attrs := make(map[string]string, len(sr.Labels)+1)
			for k, v := range sr.Labels {
				attrs[k] = v
			}
			// target_info never repeats service.name: the job carries it.
			attrs[domain.AttrServiceName] = job
			r := domain.ConventionResource{Attributes: attrs, Complete: ds.Kind == domain.DataSourceKindPrometheus, Underscored: true}
			if otherEnvironment(r, c.env) {
				mixed = true
				continue
			}
			kept = true
			if v := sr.Labels["instance"]; v != "" {
				instances = append(instances, regexp.QuoteMeta(v))
			}
			out.evidence.Resources = append(out.evidence.Resources, r)
		}
		out.otherEnvironments = out.otherEnvironments || mixed
		if !kept {
			continue
		}
		out.services = append(out.services, job)
		selector := "job=" + strconv.Quote(job)
		if mixed {
			// The request series carries no environment of its own: where two
			// report, only the instances of this one are read.
			if len(instances) == 0 {
				continue
			}
			selector += ", instance=~" + strconv.Quote(strings.Join(instances, "|"))
		}
		if err := c.metricLabels(ctx, ds, selector, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (c *conformanceCollector) metricLabels(ctx context.Context, ds domain.DataSource, selector string, out *conformanceRead) error {
	for _, alt := range c.alternatives() {
		if alt.Prometheus == "" {
			continue
		}
		labels := make([]string, 0, len(alt.Attributes))
		for _, a := range alt.Attributes {
			labels = append(labels, domain.UnderscoredName(a))
		}
		series, err := c.series(ctx, ds, fmt.Sprintf("count by (%s) (%s{%s})", strings.Join(labels, ", "), alt.Prometheus, selector))
		if err != nil {
			return err
		}
		m := domain.ConventionMetric{Name: alt.Metric, Labels: map[string]bool{}}
		for _, sr := range series {
			// An unmatched request has no route, whatever the code does.
			if unmatchedRequest(sr.Labels) {
				continue
			}
			for k, v := range sr.Labels {
				m.Labels[k] = m.Labels[k] || v != ""
			}
		}
		if slices.ContainsFunc(series, func(sr domain.Series) bool { return !unmatchedRequest(sr.Labels) }) {
			out.evidence.Metrics = append(out.evidence.Metrics, m)
		}
	}
	return nil
}

func unmatchedRequest(attrs map[string]string) bool {
	for _, route := range []string{"http.route", "http_route"} {
		if attrs[route] != "" {
			return false
		}
	}
	for _, status := range []string{"http.response.status_code", "http_response_status_code"} {
		if attrs[status] == "404" || attrs[status] == "405" {
			return true
		}
	}
	return false
}

// alternatives are every version's for the role: which one the data is
// judged by is only known once it is read.
func (c *conformanceCollector) alternatives() []domain.ConventionAlternative {
	var out []domain.ConventionAlternative
	for _, conv := range c.s.conventions {
		for _, sig := range conv.Signals {
			if len(sig.Roles) > 0 && !slices.Contains(sig.Roles, c.role) {
				continue
			}
			for _, alt := range sig.AnyOf {
				if !slices.ContainsFunc(out, func(o domain.ConventionAlternative) bool {
					return o.Prometheus == alt.Prometheus && o.Event == alt.Event && slices.Equal(o.Attributes, alt.Attributes)
				}) {
					out = append(out, alt)
				}
			}
		}
	}
	return out
}

// recipes reads a trace or log source through the convention's own recipes
// for its kind, so what is judged is what a binding would read.
func (c *conformanceCollector) recipes(ctx context.Context, ds domain.DataSource) (conformanceRead, error) {
	var out conformanceRead
	for _, id := range c.s.conventions[len(c.s.conventions)-1].Recipes {
		r, ok := c.rd.l.recipes[id]
		if !ok || r.SourceKind != ds.Kind || (r.Signals[domain.SignalTracesSpans] == "" && r.Signals[domain.SignalLogsLines] == "") {
			continue
		}
		sets, ok := c.s.paramSets(ctx, c.rd, ds, r, c.names, c.env)
		if !ok {
			return out, fmt.Errorf("listing the source's services: %w", datasource.ErrUpstream)
		}
		sets = slices.DeleteFunc(sets, func(p map[string]string) bool {
			return matchScore(identityParam(p), c.names) < minIdentityScore
		})
		for _, p := range append(sets, c.confirmedParams(ds.ID, id)...) {
			if slices.Contains(out.services, identityParam(p)) {
				continue
			}
			before := len(out.evidence.Resources)
			if err := c.service(ctx, ds, r, p, &out); err != nil {
				return out, err
			}
			if len(out.evidence.Resources) > before {
				out.services = append(out.services, identityParam(p))
			}
		}
	}
	return out, nil
}

func (c *conformanceCollector) service(ctx context.Context, ds domain.DataSource, r domain.Recipe, params map[string]string, out *conformanceRead) error {
	render := func(signal string) (string, error) {
		return renderIn(c.rd.l, domain.SignalBinding{Signal: signal, DataSourceID: ds.ID, RecipeID: r.ID, Params: params}, displayStep, headlineQuantile)
	}
	if r.Signals[domain.SignalTracesSpans] != "" {
		q, err := render(domain.SignalTracesSpans)
		if err != nil {
			return err
		}
		if err := c.traces(ctx, ds, q, identityParam(params), out); err != nil {
			return err
		}
	}
	if r.Signals[domain.SignalLogsLines] == "" {
		return nil
	}
	q, err := render(domain.SignalLogsLines)
	if err != nil {
		return err
	}
	queries := []string{q}
	if ds.Kind == domain.DataSourceKindLoki {
		for _, alt := range c.alternatives() {
			if alt.Event != "" && len(alt.Attributes) > 0 {
				queries = append(queries, q+" | "+domain.UnderscoredName(alt.Attributes[0])+`!=""`)
			}
		}
	}
	for _, q := range queries {
		if err := c.logs(ctx, ds, q, out); err != nil {
			return err
		}
	}
	return nil
}

func (c *conformanceCollector) traces(ctx context.Context, ds domain.DataSource, query, service string, out *conformanceRead) error {
	list, err := within(ctx, c.s.queryTimeout, func(ctx context.Context) ([]domain.TraceSummary, error) {
		return c.rd.batch.SearchTraces(ctx, ds.ID, domain.TraceQuery{Query: query, Since: c.since, Until: c.until, Limit: conventionTraces})
	})
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, t := range list {
		tr, err := within(ctx, c.s.queryTimeout, func(ctx context.Context) (domain.Trace, error) {
			return c.rd.batch.Trace(ctx, ds.ID, t.ID)
		})
		if err != nil {
			return err
		}
		for _, sp := range tr.Spans {
			if sp.Service != service {
				continue
			}
			res := domain.ConventionResource{Attributes: map[string]string{domain.AttrServiceName: sp.Service}}
			own := map[string]string{}
			http := false
			for k, v := range sp.Attributes {
				if key, ok := strings.CutPrefix(k, resourcePrefix); ok {
					res.Attributes[key] = v
					continue
				}
				own[k] = v
				http = http || strings.HasPrefix(k, "http.")
			}
			res.Complete = ds.Kind == domain.DataSourceKindTempo && len(res.Attributes) < tempoResourceCap
			if otherEnvironment(res, c.env) {
				out.otherEnvironments = true
				continue
			}
			if key := canonicalParams(res.Attributes); !seen[key] {
				seen[key] = true
				out.evidence.Resources = append(out.evidence.Resources, res)
			}
			kind := strings.ToLower(sp.Kind)
			if kind == "server" && (!http || unmatchedRequest(own)) {
				kind = ""
			}
			out.evidence.Spans = append(out.evidence.Spans, domain.ConventionSpan{
				Kind: kind, SDKLanguage: res.Attributes[domain.AttrSDKLanguage], Attributes: own,
				Complete: ds.Kind == domain.DataSourceKindTempo && len(own) < tempoSpanCap,
			})
		}
	}
	return nil
}

func (c *conformanceCollector) logs(ctx context.Context, ds domain.DataSource, query string, out *conformanceRead) error {
	page, err := within(ctx, c.s.queryTimeout, func(ctx context.Context) (domain.RuntimeLogPage, error) {
		return c.rd.batch.Logs(ctx, ds.ID, domain.LogQuery{Query: query, Since: c.since, Until: c.until, Limit: conventionLogs})
	})
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range page.Entries {
		res := domain.ConventionResource{Attributes: e.Fields, Underscored: true}
		if otherEnvironment(res, c.env) {
			out.otherEnvironments = true
			continue
		}
		if key := canonicalParams(e.Fields); !seen[key] {
			seen[key] = true
			out.evidence.Resources = append(out.evidence.Resources, res)
			out.evidence.Events = append(out.evidence.Events, domain.ConventionEvent{Fields: e.Fields})
		}
	}
	return nil
}
