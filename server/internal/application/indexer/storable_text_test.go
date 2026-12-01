package indexer

import (
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestStorableTextIsAlwaysTextPostgresCanKeep(t *testing.T) {
	require.Equal(t, "değer", string(storableText([]byte("değer"))))
	got := storableText([]byte("a\xe9b\x00c"))
	require.True(t, utf8.Valid(got))
	require.Equal(t, "a\uFFFDb c", string(got))
}
