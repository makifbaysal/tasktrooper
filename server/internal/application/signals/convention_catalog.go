package signals

import (
	"bytes"
	"fmt"
	"io/fs"
	"slices"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const conventionsGlob = "conventions/v*.yaml"

type conventionDoc struct {
	Version    int                    `yaml:"version"`
	Semconv    string                 `yaml:"semconv"`
	Roles      []domain.ComponentRole `yaml:"roles"`
	Attributes []struct {
		Key          string                 `yaml:"key"`
		Level        domain.ConventionLevel `yaml:"level"`
		On           string                 `yaml:"on"`
		Match        string                 `yaml:"match"`
		Roles        []domain.ComponentRole `yaml:"roles"`
		SDKLanguages []string               `yaml:"sdk_languages"`
	} `yaml:"attributes"`
	Signals []struct {
		ID    string                 `yaml:"id"`
		Level domain.ConventionLevel `yaml:"level"`
		Roles []domain.ComponentRole `yaml:"roles"`
		AnyOf []struct {
			Metric     string   `yaml:"metric"`
			Prometheus string   `yaml:"prometheus"`
			Span       string   `yaml:"span"`
			Event      string   `yaml:"event"`
			Binding    string   `yaml:"binding"`
			Attributes []string `yaml:"attributes"`
		} `yaml:"any_of"`
		Feeds []string `yaml:"feeds"`
	} `yaml:"signals"`
	Cards []struct {
		Card    string   `yaml:"card"`
		Signals []string `yaml:"signals"`
		Reads   []string `yaml:"reads"`
	} `yaml:"cards"`
	Recipes []string `yaml:"recipes"`
}

// LoadConventions reads every convention version, ascending.
func LoadConventions(fsys fs.FS, known map[string]domain.Signal) ([]domain.OTelConvention, error) {
	files, err := fs.Glob(fsys, conventionsGlob)
	if err != nil {
		return nil, err
	}
	var out []domain.OTelConvention
	for _, name := range files {
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		c, err := decodeConvention(raw, known)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if want := fmt.Sprintf("conventions/v%d.yaml", c.Version); name != want {
			return nil, fmt.Errorf("%s: version %d belongs in %s", name, c.Version, want)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

func decodeConvention(raw []byte, known map[string]domain.Signal) (domain.OTelConvention, error) {
	var doc conventionDoc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return domain.OTelConvention{}, err
	}
	fail := func(format string, args ...any) (domain.OTelConvention, error) {
		return domain.OTelConvention{}, fmt.Errorf(format, args...)
	}
	checkRoles := func(roles []domain.ComponentRole) error {
		for _, r := range roles {
			if !domain.ValidComponentRole(r) || (len(doc.Roles) > 0 && !slices.Contains(doc.Roles, r)) {
				return fmt.Errorf("unknown role %q", r)
			}
		}
		return nil
	}
	validLevel := func(l domain.ConventionLevel) bool {
		return l == domain.ConventionRequired || l == domain.ConventionOptional
	}
	if doc.Version <= 0 {
		return fail("version must be positive")
	}
	if err := checkRoles(doc.Roles); err != nil {
		return fail("roles: %w", err)
	}
	c := domain.OTelConvention{Version: doc.Version, Semconv: doc.Semconv, Roles: doc.Roles, Recipes: doc.Recipes}
	for _, a := range doc.Attributes {
		if a.Key == "" || !validLevel(a.Level) {
			return fail("attribute %q: level %q", a.Key, a.Level)
		}
		if a.On != domain.ConventionOnResource && a.On != domain.ConventionOnSpan {
			return fail("attribute %q: on %q", a.Key, a.On)
		}
		if !slices.Contains([]string{"", domain.ConventionMatchSHA, domain.ConventionMatchEnvironment, domain.ConventionMatchComponent, domain.ConventionMatchVersion}, a.Match) {
			return fail("attribute %q: match %q", a.Key, a.Match)
		}
		if err := checkRoles(a.Roles); err != nil {
			return fail("attribute %q: %w", a.Key, err)
		}
		c.Attributes = append(c.Attributes, domain.ConventionAttribute{
			Key: a.Key, Level: a.Level, On: a.On, Match: a.Match, Roles: a.Roles, SDKLanguages: a.SDKLanguages,
		})
	}
	ids := map[string]bool{}
	for _, s := range doc.Signals {
		if s.ID == "" || ids[s.ID] || !validLevel(s.Level) || len(s.AnyOf) == 0 {
			return fail("signal %q is empty, repeated or has no level or alternative", s.ID)
		}
		ids[s.ID] = true
		if err := checkRoles(s.Roles); err != nil {
			return fail("signal %q: %w", s.ID, err)
		}
		sig := domain.ConventionSignal{ID: s.ID, Level: s.Level, Roles: s.Roles, Feeds: s.Feeds}
		for _, a := range s.AnyOf {
			set := 0
			for _, v := range []string{a.Metric, a.Span, a.Event, a.Binding} {
				if v != "" {
					set++
				}
			}
			if set != 1 {
				return fail("signal %q: an alternative names one of metric, span, event, binding", s.ID)
			}
			if _, ok := known[a.Binding]; a.Binding != "" && !ok {
				return fail("signal %q: %q is not in the signal catalog", s.ID, a.Binding)
			}
			sig.AnyOf = append(sig.AnyOf, domain.ConventionAlternative{
				Metric: a.Metric, Prometheus: a.Prometheus, Span: a.Span, Event: a.Event, Binding: a.Binding, Attributes: a.Attributes,
			})
		}
		for _, f := range s.Feeds {
			if _, ok := known[f]; !ok {
				return fail("signal %q feeds %q, which is not in the signal catalog", s.ID, f)
			}
		}
		c.Signals = append(c.Signals, sig)
	}
	for _, card := range doc.Cards {
		for _, id := range card.Signals {
			if !ids[id] {
				return fail("card %q reads unknown signal %q", card.Card, id)
			}
		}
	}
	return c, nil
}
