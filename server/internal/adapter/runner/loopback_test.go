package runner

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func TestLoopbackCarriesACallAndItsStream(t *testing.T) {
	l := NewLoopback()
	defer l.Close()
	ctx := context.Background()
	var lines []string
	type answer struct {
		raw json.RawMessage
		err error
	}
	done := make(chan answer, 1)
	go func() {
		raw, err := NewLocal(l).Do(ctx, "m", port.RunnerCall{Method: "claude.run", Params: map[string]string{"workspace": "w"},
			OnOutput: func(_, data string) { lines = append(lines, data) }})
		done <- answer{raw, err}
	}()
	call, ok := l.Next(ctx, 5*time.Second)
	require.True(t, ok)
	require.Equal(t, "claude.run", call.Method)
	var params struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(call.Params, &params))
	require.NoError(t, l.Reply(call.CallID, 200, "application/x-ndjson", strings.NewReader(
		`{"id":"`+params.ID+`","event":"output","stream":"stdout","data":"hi"}`+"\n"+
			`{"id":"`+params.ID+`","event":"done","ok":true,"result":{"exit_code":0}}`+"\n")))
	got := <-done
	require.NoError(t, got.err)
	require.JSONEq(t, `{"exit_code":0}`, string(got.raw))
	require.Equal(t, []string{"hi"}, lines)
	require.ErrorIs(t, l.Reply(call.CallID, 200, "application/json", strings.NewReader("{}")), ErrNoSuchCall)
}

func TestLoopbackCutAnswerIsNotAnEnd(t *testing.T) {
	l := NewLoopback()
	defer l.Close()
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := NewLocal(l).Do(ctx, "m", port.RunnerCall{Method: "git.status", Params: map[string]string{}})
		done <- err
	}()
	call, ok := l.Next(ctx, 5*time.Second)
	require.True(t, ok)
	_ = l.Reply(call.CallID, 200, "application/json", io.MultiReader(strings.NewReader(`{"a":`), brokenReader{}))
	require.Error(t, <-done)
}

func TestLoopbackWithNoCall(t *testing.T) {
	l := NewLoopback()
	_, ok := l.Next(context.Background(), time.Millisecond)
	require.False(t, ok)
	l.Close()
	_, ok = l.Next(context.Background(), time.Minute)
	require.False(t, ok)
	_, err := NewLocal(l).Do(context.Background(), "m", port.RunnerCall{Method: "x", Params: map[string]string{}})
	require.Error(t, err)
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestAReportSaysWhetherTheComputerTakesRuns(t *testing.T) {
	c := NewLocal(NewLoopback())
	for report, want := range map[string]bool{`{"board_runs":true}`: true, `{}`: false, `{"board_runs":false}`: false} {
		require.Equal(t, want, c.noteCapabilities("m", json.RawMessage(report)).BoardRuns, report)
	}
}
