package signals_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/catalog"
	"github.com/makifbaysal/tasktrooper/server/internal/application/datasource"
	"github.com/makifbaysal/tasktrooper/server/internal/application/signals"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func shippedSignals(t *testing.T) (map[string]domain.Signal, map[string]bool) {
	t.Helper()
	c, err := datasource.LoadCatalog(catalog.ObservabilityFS(), domain.BuiltinDataSourceKinds())
	require.NoError(t, err)
	known := map[string]domain.Signal{}
	for _, s := range c.Signals() {
		known[s.ID] = s
	}
	recipes := map[string]bool{}
	for _, r := range c.Recipes() {
		recipes[r.ID] = true
	}
	return known, recipes
}

func TestShippedConventionsLoadInOrder(t *testing.T) {
	known, recipes := shippedSignals(t)
	list, err := signals.LoadConventions(catalog.ObservabilityFS(), known)
	require.NoError(t, err)
	require.NotEmpty(t, list)
	for i, c := range list {
		assert.Equal(t, i+1, c.Version)
		for _, r := range c.Recipes {
			assert.True(t, recipes[r], r)
		}
	}
}

func TestConventionsAreValidated(t *testing.T) {
	tests := map[string]string{
		"file name":     "version: 2\n",
		"unknown field": "version: 1\nnope: 1\n",
		"level":         "version: 1\nattributes: [{key: a, on: resource, level: x}]\n",
		"on":            "version: 1\nattributes: [{key: a, on: metric, level: required}]\n",
		"role":          "version: 1\nroles: [chef]\n",
		"feeds":         "version: 1\nsignals: [{id: a, level: required, any_of: [{span: any}], feeds: [no.such]}]\n",
		"alternative":   "version: 1\nsignals: [{id: a, level: required, any_of: [{span: any, metric: m}]}]\n",
		"card":          "version: 1\ncards: [{card: c, signals: [no]}]\n",
	}
	for name, doc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := signals.LoadConventions(fstest.MapFS{"conventions/v1.yaml": {Data: []byte(doc)}}, nil)
			assert.Error(t, err)
		})
	}
}
