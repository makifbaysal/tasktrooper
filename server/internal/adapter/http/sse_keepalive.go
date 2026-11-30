package http

import (
	"bufio"
	"sync"
	"time"
)

// streamKeepAliveEvery bounds how long a chat stream says nothing. A client
// that keeps hearing from the stream knows it is alive and reads the session
// seldom; one that stops hearing from it falls back to polling.
const streamKeepAliveEvery = 15 * time.Second

// sseWriter serialises one event stream's frames with the comments that keep
// it audibly alive, which a goroutine of its own writes. After the first
// failed write the client is gone and nothing more is written.
type sseWriter struct {
	mu   sync.Mutex
	w    *bufio.Writer
	gone bool

	done chan struct{}
	wg   sync.WaitGroup
}

func newSSEWriter(w *bufio.Writer, every time.Duration) *sseWriter {
	s := &sseWriter{w: w, done: make(chan struct{})}
	s.write(": open\n\n")
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-ticker.C:
				if !s.write(": ping\n\n") {
					return
				}
			}
		}
	}()
	return s
}

func (s *sseWriter) write(frame string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone {
		return false
	}
	if _, err := s.w.WriteString(frame); err != nil {
		s.gone = true
	} else if err := s.w.Flush(); err != nil {
		s.gone = true
	}
	return !s.gone
}

// close returns once the keepalive goroutine is out: the writer belongs to
// fasthttp again after that.
func (s *sseWriter) close() {
	close(s.done)
	s.wg.Wait()
}
