package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func testConvention(version int) OTelConvention {
	return OTelConvention{
		Version: version, Roles: []ComponentRole{ComponentRoleBackend, ComponentRoleFrontend},
		Attributes: []ConventionAttribute{
			{Key: "service.name", Level: ConventionRequired, On: ConventionOnResource},
			{Key: "service.version", Level: ConventionRequired, On: ConventionOnResource, Match: ConventionMatchSHA},
			{Key: "deployment.environment.name", Level: ConventionRequired, On: ConventionOnResource, Match: ConventionMatchEnvironment},
			{Key: "tasktrooper.component", Level: ConventionRequired, On: ConventionOnResource, Match: ConventionMatchComponent},
			{Key: AttrConventionVersion, Level: ConventionRequired, On: ConventionOnResource, Match: ConventionMatchVersion},
			{Key: "vcs.ref.head.revision", Level: ConventionOptional, On: ConventionOnResource},
			{Key: "session.id", Level: ConventionRequired, On: ConventionOnSpan, Roles: []ComponentRole{ComponentRoleFrontend}, SDKLanguages: []string{"webjs"}},
		},
		Signals: []ConventionSignal{{
			ID: "http_server", Level: ConventionRequired, Roles: []ComponentRole{ComponentRoleBackend}, Feeds: []string{"http.requests"},
			AnyOf: []ConventionAlternative{
				{Metric: "http.server.request.duration", Attributes: []string{"http.route"}},
				{Span: "server", Attributes: []string{"http.route"}},
			},
		}},
	}
}

func goodResource() map[string]string {
	return map[string]string{
		"service.name": "api", "service.version": "0123abc", "deployment.environment.name": "production",
		"tasktrooper.component": "services/api", AttrConventionVersion: "1",
	}
}

func without(m map[string]string, key string) map[string]string {
	delete(m, key)
	return m
}

func with(m map[string]string, key, v string) map[string]string {
	m[key] = v
	return m
}

func TestJudgeOTelConvention(t *testing.T) {
	subject := ConventionSubject{Role: ComponentRoleBackend, Path: "services/api", Environment: EnvironmentProduction}
	routed := []ConventionSpan{{Kind: "server", Complete: true, Attributes: map[string]string{"http.route": "/x"}}}
	tests := []struct {
		name    string
		ev      ConventionEvidence
		status  ConventionStatus
		missing []string
		invalid []string
		unknown []string
	}{
		{name: "nothing arrived", status: ConventionNoData},
		{name: "a binding alone is not data", ev: ConventionEvidence{Bound: map[string]bool{"x": true}}, status: ConventionNoData},
		{
			name:   "conformant by spans",
			ev:     ConventionEvidence{Resources: []ConventionResource{{Attributes: goodResource(), Complete: true}}, Spans: routed},
			status: ConventionConformant,
		},
		{
			name: "conformant by the metric, underscored names",
			ev: ConventionEvidence{
				Resources: []ConventionResource{{Complete: true, Underscored: true, Attributes: map[string]string{
					"service.name": "api", "service_version": "0123abc", "deployment_environment_name": "prod",
					"tasktrooper_component": "services/api", "tasktrooper_convention_version": "1",
				}}},
				Metrics: []ConventionMetric{{Name: "http.server.request.duration", Labels: map[string]bool{"http_route": true}}},
			},
			status: ConventionConformant,
		},
		{
			name:    "an attribute a complete source lacks is missing",
			ev:      ConventionEvidence{Resources: []ConventionResource{{Attributes: without(goodResource(), "service.version"), Complete: true}}, Spans: routed},
			status:  ConventionNonconformant,
			missing: []string{"service.version"},
		},
		{
			name: "missing from one complete source even when another has it",
			ev: ConventionEvidence{Resources: []ConventionResource{
				{Attributes: goodResource(), Complete: true}, {Attributes: without(goodResource(), "tasktrooper.component"), Complete: true},
			}, Spans: routed},
			status:  ConventionNonconformant,
			missing: []string{"tasktrooper.component"},
		},
		{
			name:    "an attribute an incomplete source lacks is unknown, never missing",
			ev:      ConventionEvidence{Resources: []ConventionResource{{Attributes: without(goodResource(), "service.version")}}, Spans: routed},
			status:  ConventionStatusUnknown,
			unknown: []string{"service.version"},
		},
		{
			name:    "a version that is not a commit",
			ev:      ConventionEvidence{Resources: []ConventionResource{{Attributes: with(goodResource(), "service.version", "1.4.2"), Complete: true}}, Spans: routed},
			status:  ConventionNonconformant,
			invalid: []string{"service.version"},
		},
		{
			name:    "another component's data",
			ev:      ConventionEvidence{Resources: []ConventionResource{{Attributes: with(goodResource(), "tasktrooper.component", "services/web"), Complete: true}}, Spans: routed},
			status:  ConventionNonconformant,
			invalid: []string{"tasktrooper.component"},
		},
		{
			name:    "no traffic seen",
			ev:      ConventionEvidence{Resources: []ConventionResource{{Attributes: goodResource(), Complete: true}}},
			status:  ConventionStatusUnknown,
			unknown: []string{"http_server"},
		},
		{
			name: "server spans without a route",
			ev: ConventionEvidence{Resources: []ConventionResource{{Attributes: goodResource(), Complete: true}},
				Spans: []ConventionSpan{{Kind: "server", Complete: true}}},
			status:  ConventionNonconformant,
			missing: []string{"http.route"},
		},
		{
			name: "server spans cut short prove nothing",
			ev: ConventionEvidence{Resources: []ConventionResource{{Attributes: goodResource(), Complete: true}},
				Spans: []ConventionSpan{{Kind: "server"}}},
			status:  ConventionStatusUnknown,
			unknown: []string{"http_server"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := JudgeOTelConvention([]OTelConvention{testConvention(1)}, subject, tt.ev)
			assert.Equal(t, tt.status, r.Status)
			assert.Equal(t, tt.status == ConventionConformant, r.Conformant)
			assert.ElementsMatch(t, tt.missing, r.Missing)
			assert.ElementsMatch(t, tt.invalid, r.Invalid)
			assert.ElementsMatch(t, tt.unknown, r.Unknown)
		})
	}
}

func TestJudgeOTelConventionVersions(t *testing.T) {
	subject := ConventionSubject{Role: ComponentRoleBackend, Path: "services/api", Environment: EnvironmentProduction}
	v2 := testConvention(2)
	v2.Attributes = append(v2.Attributes, ConventionAttribute{Key: "new.one", Level: ConventionRequired, On: ConventionOnResource})
	spans := []ConventionSpan{{Kind: "server", Complete: true, Attributes: map[string]string{"http.route": "/x"}}}
	judge := func(resources ...map[string]string) ConventionReport {
		ev := ConventionEvidence{Spans: spans}
		for _, r := range resources {
			ev.Resources = append(ev.Resources, ConventionResource{Attributes: r, Complete: true})
		}
		return JudgeOTelConvention([]OTelConvention{testConvention(1), v2}, subject, ev)
	}

	old := judge(goodResource())
	assert.True(t, old.Conformant, "judged by the version it declares")
	assert.True(t, old.Outdated)
	assert.Equal(t, 1, *old.VersionFound)
	assert.Equal(t, 2, old.Version)

	current := judge(with(with(goodResource(), AttrConventionVersion, "2"), "new.one", "x"))
	assert.True(t, current.Conformant)
	assert.False(t, current.Outdated)

	mixed := judge(with(with(goodResource(), AttrConventionVersion, "2"), "new.one", "x"), goodResource())
	assert.True(t, mixed.Outdated, "one instance still on the old version")

	none := judge(without(goodResource(), AttrConventionVersion))
	assert.Nil(t, none.VersionFound)
	assert.False(t, none.Outdated)
	assert.ElementsMatch(t, []string{AttrConventionVersion, "new.one"}, none.Missing)
}

func TestJudgeOTelConventionSessionIDOnBrowserSpansOnly(t *testing.T) {
	subject := ConventionSubject{Role: ComponentRoleFrontend, Path: "services/api", Environment: EnvironmentProduction}
	judge := func(spans ...ConventionSpan) ConventionReport {
		return JudgeOTelConvention([]OTelConvention{testConvention(1)}, subject,
			ConventionEvidence{Resources: []ConventionResource{{Attributes: goodResource(), Complete: true}}, Spans: spans})
	}
	server := ConventionSpan{Kind: "server", SDKLanguage: "nodejs", Complete: true}
	assert.Equal(t, []string{"session.id"}, judge(server).Unknown, "server spans say nothing about the browser's")
	assert.Equal(t, []string{"session.id"}, judge(server, ConventionSpan{SDKLanguage: "webjs", Complete: true}).Missing)
	assert.True(t, judge(server, ConventionSpan{SDKLanguage: "webjs", Attributes: map[string]string{"session.id": "s"}}).Conformant)

	lib := JudgeOTelConvention([]OTelConvention{testConvention(1)}, ConventionSubject{Role: ComponentRoleLibrary}, ConventionEvidence{Spans: []ConventionSpan{server}})
	assert.Equal(t, ConventionNotApplicable, lib.Status)
}
