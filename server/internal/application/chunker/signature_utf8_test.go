package chunker_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/chunker"
)

// Every offset of the limit inside a run of two-byte letters is tried, so one
// of them always falls in the middle of a character.
func TestALongSignatureIsNeverCutInsideACharacter(t *testing.T) {
	for pad := range 4 {
		src := "export const " + strings.Repeat("x", pad+1) + " = (a = \"" + strings.Repeat("ğ", 300) + "\") => { return a; };\n" +
			"export function f" + strings.Repeat("y", pad) + "(a = \"" + strings.Repeat("ğ", 300) + "\") { return a; }\n"
		chunks, err := chunker.DefaultRegistry().Chunk("a.ts", []byte(src))
		require.NoError(t, err)
		cut := false
		for _, ch := range chunks {
			require.True(t, utf8.ValidString(ch.Signature), "%q", ch.Signature)
			cut = cut || strings.HasSuffix(ch.Signature, "…")
		}
		require.True(t, cut, "the test needs a signature over the limit")
	}
}
