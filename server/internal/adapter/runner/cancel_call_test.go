package runner

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type cancelAnswers string

func (a cancelAnswers) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(a)))}, nil
}

func TestCancelCallIsAnsweredOnceTheCallHasEnded(t *testing.T) {
	const settle = 150 * time.Millisecond
	for body, want := range map[string]struct {
		err    error
		waited bool
	}{
		`{"cancelled":true,"ended":true}`:                   {},
		`{"cancelled":false,"ended":true}`:                  {},
		`{"cancelled":false}`:                               {},
		`{"cancelled":true,"ended":false,"stopping":true}`:  {err: ErrStillStopping},
		`{"cancelled":false,"ended":false,"stopping":true}`: {err: ErrStillStopping},
		// A runner from before it said when the call had ended.
		`{"cancelled":true}`: {waited: true},
	} {
		c := NewLocal(cancelAnswers(body))
		require.Equal(t, 6*time.Second, c.cancelSettle)
		c.cancelSettle = settle
		at := time.Now()
		require.ErrorIs(t, c.CancelCall(context.Background(), "m", "call"), want.err, body)
		require.Equal(t, want.waited, time.Since(at) >= settle, body)
	}
}

// The computer answers a cancel up to 25 s after it was asked.
func TestACancelWaitsLongerThanTheComputerTakes(t *testing.T) {
	require.Greater(t, DefaultCancelTimeout, 25*time.Second)
	require.Equal(t, DefaultCancelTimeout, NewLocal(cancelAnswers("")).cancelTimeout)
}
