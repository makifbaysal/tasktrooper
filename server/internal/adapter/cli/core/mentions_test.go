package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNeutralizeMentionsMarksOnlyWhatACLICouldReadAsAFile(t *testing.T) {
	for in, want := range map[string]string{
		"":                         "",
		"no mention":               "no mention",
		"dev@example.com":          "dev@example.com",
		"@src/a.go":                "@⁠src/a.go",
		"see @./a and\n@\"b c\"":   "see @⁠./a and\n@⁠\"b c\"",
		"（@a。@b":                   "（@⁠a。@⁠b",
		"@Override @scope/pkg":     "@⁠Override @⁠scope/pkg",
		"git@github.com:o/r.git @": "git@github.com:o/r.git @⁠",
	} {
		got := NeutralizeMentions(in)
		assert.Equal(t, want, got)
		assert.Equal(t, in, RestoreMentions(got))
	}
}
