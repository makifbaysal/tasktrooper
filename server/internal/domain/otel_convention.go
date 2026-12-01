package domain

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type ConventionLevel string

const (
	ConventionRequired ConventionLevel = "required"
	ConventionOptional ConventionLevel = "optional"
)

const (
	ConventionOnResource = "resource"
	ConventionOnSpan     = "span"

	ConventionMatchSHA         = "sha"
	ConventionMatchEnvironment = "environment"
	ConventionMatchComponent   = "component"
	ConventionMatchVersion     = "version"

	// ConventionAny as a span kind or event name takes any of them.
	ConventionAny = "any"

	AttrServiceName       = "service.name"
	AttrEnvironmentName   = "deployment.environment.name"
	AttrEnvironmentLegacy = "deployment.environment"
	AttrConventionVersion = "tasktrooper.convention.version"
	AttrSDKLanguage       = "telemetry.sdk.language"
)

// OTelConvention is one version of the TaskTrooper OpenTelemetry convention
// (catalog/observability/conventions/v<N>.yaml).
type OTelConvention struct {
	Version    int
	Semconv    string
	Roles      []ComponentRole
	Attributes []ConventionAttribute
	Signals    []ConventionSignal
	Recipes    []string
}

type ConventionAttribute struct {
	Key          string
	Level        ConventionLevel
	On           string
	Match        string
	Roles        []ComponentRole
	SDKLanguages []string
}

type ConventionSignal struct {
	ID    string
	Level ConventionLevel
	Roles []ComponentRole
	AnyOf []ConventionAlternative
	Feeds []string
}

// ConventionAlternative names exactly one of Metric, Span, Event or Binding.
type ConventionAlternative struct {
	Metric string
	// Prometheus is the series Metric is exported as.
	Prometheus string
	Span       string
	Event      string
	Binding    string
	Attributes []string
}

func forRole(roles []ComponentRole, role ComponentRole) bool {
	return len(roles) == 0 || slices.Contains(roles, role)
}

// ConventionResource is one resource a source answered with. Complete: the
// source answers every attribute of it, so an absent key really is missing.
// Underscored: its keys went through the Prometheus name translation.
type ConventionResource struct {
	Attributes  map[string]string
	Complete    bool
	Underscored bool
}

type ConventionSpan struct {
	Kind        string
	SDKLanguage string
	Attributes  map[string]string
	Complete    bool
}

// ConventionMetric is a metric seen for the component and the (underscored)
// labels its series carry.
type ConventionMetric struct {
	Name   string
	Labels map[string]bool
}

// ConventionEvent is one log record; its keys may be underscored.
type ConventionEvent struct {
	Fields map[string]string
}

// ConventionEvidence is what the connected sources returned for a component,
// nothing inferred.
type ConventionEvidence struct {
	Resources []ConventionResource
	Spans     []ConventionSpan
	Metrics   []ConventionMetric
	Events    []ConventionEvent
	Bound     map[string]bool
}

func (e ConventionEvidence) Empty() bool {
	return len(e.Resources) == 0 && len(e.Spans) == 0 && len(e.Metrics) == 0 && len(e.Events) == 0
}

type ConventionState string

const (
	ConventionPresent ConventionState = "present"
	ConventionMissing ConventionState = "missing"
	ConventionInvalid ConventionState = "invalid"
	// ConventionUnknown: no source could answer, or nothing arrived that
	// would have shown it. Neither a pass nor a failure.
	ConventionUnknown ConventionState = "unknown"
)

type ConventionStatus string

const (
	ConventionConformant    ConventionStatus = "conformant"
	ConventionNonconformant ConventionStatus = "nonconformant"
	ConventionStatusUnknown ConventionStatus = "unknown"
	ConventionNoData        ConventionStatus = "no_data"
	ConventionNotApplicable ConventionStatus = "not_applicable"
)

type ConventionAttributeResult struct {
	Key   string          `json:"key"`
	Level ConventionLevel `json:"level"`
	State ConventionState `json:"state"`
	Value string          `json:"value,omitempty"`
}

type ConventionSignalResult struct {
	ID    string          `json:"id"`
	Level ConventionLevel `json:"level"`
	State ConventionState `json:"state"`
	// Missing are the attributes the data that did arrive lacks.
	Missing []string `json:"missing"`
}

// ConventionSourceResult is one data source the check asked.
type ConventionSourceResult struct {
	DataSourceID uuid.UUID      `json:"data_source_id"`
	Name         string         `json:"name"`
	Kind         DataSourceKind `json:"kind"`
	Found        bool           `json:"found"`
	Error        string         `json:"error,omitempty"`
}

// ConventionReport is GET /v1/components/:id/observability/conformance.
// Missing and Unknown list required names only; Conformant is true only when
// every required one was seen.
type ConventionReport struct {
	ComponentID  uuid.UUID                   `json:"component_id"`
	Environment  DeployEnvironment           `json:"environment"`
	Version      int                         `json:"version"`
	VersionFound *int                        `json:"version_found"`
	Status       ConventionStatus            `json:"status"`
	Conformant   bool                        `json:"conformant"`
	Outdated     bool                        `json:"outdated"`
	Missing      []string                    `json:"missing"`
	Invalid      []string                    `json:"invalid"`
	Unknown      []string                    `json:"unknown"`
	Attributes   []ConventionAttributeResult `json:"attributes"`
	Signals      []ConventionSignalResult    `json:"signals"`
	Sources      []ConventionSourceResult    `json:"sources"`
	BoundSignals []string                    `json:"bound_signals"`
	Bindable     []string                    `json:"bindable"`
	CheckedAt    time.Time                   `json:"checked_at"`
}

// ConventionSubject is who the evidence is about.
type ConventionSubject struct {
	Role        ComponentRole
	Path        string
	Environment DeployEnvironment
}

var gitSHAPattern = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// JudgeOTelConvention judges the evidence against the version the data itself
// declares, so data on an older version is conformant and outdated rather than
// failing rules it never promised; data declaring none is judged against the
// newest. Versions are ordered ascending and not empty.
func JudgeOTelConvention(versions []OTelConvention, subject ConventionSubject, ev ConventionEvidence) ConventionReport {
	latest := versions[len(versions)-1]
	out := ConventionReport{
		Environment: subject.Environment, Version: latest.Version,
		Missing: []string{}, Invalid: []string{}, Unknown: []string{},
		Attributes: []ConventionAttributeResult{}, Signals: []ConventionSignalResult{},
		Sources: []ConventionSourceResult{}, BoundSignals: []string{}, Bindable: []string{},
	}
	if !forRole(latest.Roles, subject.Role) {
		out.Status = ConventionNotApplicable
		return out
	}
	if ev.Empty() {
		out.Status = ConventionNoData
		return out
	}
	conv := latest
	if found, ok := declaredVersion(ev); ok {
		out.VersionFound = &found
		out.Outdated = found < latest.Version
		for _, v := range versions {
			if v.Version == found {
				conv = v
			}
		}
	}
	tally := func(name string, level ConventionLevel, state ConventionState) {
		if level != ConventionRequired {
			return
		}
		switch state {
		case ConventionMissing:
			out.Missing = appendOnce(out.Missing, name)
		case ConventionInvalid:
			out.Invalid = appendOnce(out.Invalid, name)
		case ConventionUnknown:
			out.Unknown = appendOnce(out.Unknown, name)
		}
	}
	for _, a := range conv.Attributes {
		if !forRole(a.Roles, subject.Role) {
			continue
		}
		state, value := judgeAttribute(a, conv.Version, subject, ev)
		out.Attributes = append(out.Attributes, ConventionAttributeResult{Key: a.Key, Level: a.Level, State: state, Value: value})
		tally(a.Key, a.Level, state)
	}
	for _, sig := range conv.Signals {
		if !forRole(sig.Roles, subject.Role) {
			continue
		}
		state, missing := judgeSignal(sig, ev)
		out.Signals = append(out.Signals, ConventionSignalResult{ID: sig.ID, Level: sig.Level, State: state, Missing: missing})
		if state == ConventionMissing {
			for _, m := range missing {
				tally(m, sig.Level, state)
			}
		} else {
			tally(sig.ID, sig.Level, state)
		}
	}
	switch {
	case len(out.Missing)+len(out.Invalid) > 0:
		out.Status = ConventionNonconformant
	case len(out.Unknown) > 0:
		out.Status = ConventionStatusUnknown
	default:
		out.Status, out.Conformant = ConventionConformant, true
	}
	return out
}

func appendOnce(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// UnderscoredName is an OpenTelemetry name after the Prometheus translation.
func UnderscoredName(name string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, name)
}

// resourceValue reads the key as written, else underscored on an underscored
// source: a Prometheus 3 that keeps UTF-8 names answers the dotted one.
func resourceValue(r ConventionResource, key string) (string, bool) {
	v := r.Attributes[key]
	if v == "" && r.Underscored {
		v = r.Attributes[UnderscoredName(key)]
	}
	return v, v != ""
}

// declaredVersion is the lowest version any resource declares: one instance
// still on an older version makes the component outdated.
func declaredVersion(ev ConventionEvidence) (int, bool) {
	found, ok := 0, false
	for _, r := range ev.Resources {
		v, _ := resourceValue(r, AttrConventionVersion)
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 && (!ok || n < found) {
			found, ok = n, true
		}
	}
	return found, ok
}

func validValue(match, v string, version int, subject ConventionSubject) bool {
	switch match {
	case ConventionMatchSHA:
		return gitSHAPattern.MatchString(v)
	case ConventionMatchEnvironment:
		return slices.Contains(TelemetryEnvironmentNames(subject.Environment), strings.ToLower(v))
	case ConventionMatchComponent:
		return v == subject.Path
	case ConventionMatchVersion:
		n, err := strconv.Atoi(v)
		return err == nil && n >= version
	}
	return true
}

func judgeAttribute(a ConventionAttribute, version int, subject ConventionSubject, ev ConventionEvidence) (ConventionState, string) {
	if a.On == ConventionOnSpan {
		return judgeSpanAttribute(a, ev)
	}
	state, value := ConventionUnknown, ""
	for _, r := range ev.Resources {
		v, ok := resourceValue(r, a.Key)
		switch {
		case ok && !validValue(a.Match, v, version, subject):
			return ConventionInvalid, v
		case ok:
			if state == ConventionUnknown {
				state, value = ConventionPresent, v
			}
		case r.Complete:
			state, value = ConventionMissing, ""
		}
	}
	return state, value
}

func judgeSpanAttribute(a ConventionAttribute, ev ConventionEvidence) (ConventionState, string) {
	judgeable := false
	for _, s := range ev.Spans {
		if len(a.SDKLanguages) > 0 && !slices.Contains(a.SDKLanguages, s.SDKLanguage) {
			continue
		}
		if v := s.Attributes[a.Key]; v != "" {
			return ConventionPresent, v
		}
		judgeable = judgeable || s.Complete
	}
	for _, e := range ev.Events {
		if v, ok := eventValue(e, a.Key); ok {
			return ConventionPresent, v
		}
	}
	if judgeable {
		return ConventionMissing, ""
	}
	return ConventionUnknown, ""
}

func eventValue(e ConventionEvent, key string) (string, bool) {
	v := e.Fields[key]
	if v == "" {
		v = e.Fields[UnderscoredName(key)]
	}
	return v, v != ""
}

func judgeSignal(sig ConventionSignal, ev ConventionEvidence) (ConventionState, []string) {
	var lacking []string
	for _, alt := range sig.AnyOf {
		state, missing := judgeAlternative(alt, ev)
		if state == ConventionPresent {
			return ConventionPresent, []string{}
		}
		if state == ConventionMissing && lacking == nil {
			lacking = missing
		}
	}
	if lacking != nil {
		return ConventionMissing, lacking
	}
	return ConventionUnknown, []string{}
}

func judgeAlternative(alt ConventionAlternative, ev ConventionEvidence) (ConventionState, []string) {
	switch {
	case alt.Binding != "":
		if ev.Bound[alt.Binding] {
			return ConventionPresent, nil
		}
	case alt.Metric != "":
		for _, m := range ev.Metrics {
			if m.Name != alt.Metric {
				continue
			}
			var missing []string
			for _, a := range alt.Attributes {
				if !m.Labels[a] && !m.Labels[UnderscoredName(a)] {
					missing = append(missing, a)
				}
			}
			if len(missing) > 0 {
				return ConventionMissing, missing
			}
			return ConventionPresent, nil
		}
	case alt.Span != "":
		return judgeSpans(alt, ev)
	case alt.Event != "":
		for _, e := range ev.Events {
			if eventMatches(alt, e) {
				return ConventionPresent, nil
			}
		}
	}
	return ConventionUnknown, nil
}

func judgeSpans(alt ConventionAlternative, ev ConventionEvidence) (ConventionState, []string) {
	seen, complete := false, true
	has := map[string]bool{}
	for _, s := range ev.Spans {
		if alt.Span != ConventionAny && s.Kind != alt.Span {
			continue
		}
		seen = true
		complete = complete && s.Complete
		for _, a := range alt.Attributes {
			if s.Attributes[a] != "" {
				has[a] = true
			}
		}
	}
	if !seen {
		return ConventionUnknown, nil
	}
	var missing []string
	for _, a := range alt.Attributes {
		if !has[a] {
			missing = append(missing, a)
		}
	}
	switch {
	case len(missing) == 0:
		return ConventionPresent, nil
	case complete:
		return ConventionMissing, missing
	}
	return ConventionUnknown, nil
}

// eventMatches takes a record by its attributes: a log store does not always
// answer the OTLP event name.
func eventMatches(alt ConventionAlternative, e ConventionEvent) bool {
	if alt.Event == ConventionAny {
		return true
	}
	for _, a := range alt.Attributes {
		if _, ok := eventValue(e, a); !ok {
			return false
		}
	}
	return len(alt.Attributes) > 0
}

// FeedsOf are the console signals the report's data can be bound to: those
// fed by a convention signal actually seen.
func (c OTelConvention) FeedsOf(r ConventionReport) []string {
	var out []string
	for _, res := range r.Signals {
		if res.State != ConventionPresent {
			continue
		}
		for _, sig := range c.Signals {
			if sig.ID == res.ID {
				for _, f := range sig.Feeds {
					out = appendOnce(out, f)
				}
			}
		}
	}
	return out
}

// InstrumentationTask is a board task whose job is instrumenting a component
// environment: it is released only once the data conforms.
type InstrumentationTask struct {
	TaskID      uuid.UUID
	ComponentID uuid.UUID
	Environment DeployEnvironment
}

// InstrumentationGateError refuses releasing an instrumentation task whose
// data does not (or cannot be shown to) conform.
type InstrumentationGateError struct {
	Report  ConventionReport
	message string
}

func NewInstrumentationGateError(r ConventionReport, message string) *InstrumentationGateError {
	return &InstrumentationGateError{Report: r, message: message}
}

func (e *InstrumentationGateError) Error() string { return e.message }

// Fixable: the data arrived and is wrong, so the developer has something to
// change. Anything else needs a data source, traffic or a person.
func (e *InstrumentationGateError) Fixable() bool {
	return e.Report.Status == ConventionNonconformant || (e.Report.Conformant && e.Report.Outdated)
}
