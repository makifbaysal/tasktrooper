package http

import (
	"bufio"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type streamSink struct {
	mu  sync.Mutex
	b   strings.Builder
	err error
	n   int
}

func (s *streamSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	if s.err != nil {
		return 0, s.err
	}
	return s.b.Write(p)
}

func (s *streamSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestASilentStreamKeepsSayingItIsAlive(t *testing.T) {
	sink := &streamSink{}
	out := newSSEWriter(bufio.NewWriter(sink), time.Millisecond)
	require.True(t, strings.HasPrefix(sink.text(), ": open\n\n"), "the client hears the stream before the first token")
	require.Eventually(t, func() bool { return strings.Count(sink.text(), ": ping\n\n") >= 2 }, 5*time.Second, time.Millisecond)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.True(t, out.write("data: {\"a\":1}\n\n"))
		}()
	}
	wg.Wait()
	out.close()

	for _, frame := range strings.Split(strings.TrimSuffix(sink.text(), "\n\n"), "\n\n") {
		assert.Contains(t, []string{": open", ": ping", `data: {"a":1}`}, frame, "frames and comments never interleave")
	}
	assert.Equal(t, 50, strings.Count(sink.text(), "data:"))
	closed := sink.text()
	time.Sleep(10 * time.Millisecond)
	assert.Equal(t, closed, sink.text(), "nothing is written once the stream is handed back")
}

func TestAStreamWhoseClientLeftIsNotWrittenToAgain(t *testing.T) {
	sink := &streamSink{err: errors.New("broken pipe")}
	out := newSSEWriter(bufio.NewWriter(sink), time.Millisecond)
	assert.False(t, out.write("data: x\n\n"))
	time.Sleep(10 * time.Millisecond)
	out.close()
	assert.Equal(t, 1, sink.n)
}
