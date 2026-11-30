package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// fakeComputer is a member's runner behind the control plane, with durable
// runs: each claude.run is a list of frames, and a stream the test cuts
// leaves the run in place for run.attach and run.status.
type fakeComputer struct {
	mu sync.Mutex
	t  *testing.T

	durable bool
	// away answers every call with the control plane's 409 while it is above
	// zero, one call at a time.
	away int
	// alwaysAway keeps the computer away for good.
	alwaysAway bool
	// awayAfterCut and goneAfterCut take the computer away when a stream is
	// cut: for that many calls, or for good.
	awayAfterCut int
	goneAfterCut bool
	// cutAfter cuts the n-th stream (0 the start, then each attach) after
	// that many frames; absent streams to the end.
	cutAfter map[int]int
	// overlap replays this many frames before after_seq on an attach, as a
	// runner that cannot tell exactly where a reader stopped would.
	overlap int
	frames  int
	// status overrides run.status's state.
	status string
	// hangAfter makes the first stream send that many frames and then stay
	// open until its reader closes it.
	hangAfter int

	streams   int
	starts    int
	attaches  []int64
	statuses  int
	cancelled []string
	runIDs    []string
}

func (f *fakeComputer) runFrames(id string) []string {
	lines := []string{fmt.Sprintf(`{"v":1,"id":%q,"event":"started","seq":1}`, id)}
	for i := 2; i < f.frames; i++ {
		lines = append(lines, fmt.Sprintf(`{"v":1,"id":%q,"event":"output","stream":"stdout","data":"line-%d","seq":%d}`, id, i, i))
	}
	lines = append(lines, fmt.Sprintf(`{"v":1,"id":%q,"event":"done","ok":true,"result":{"exit_code":0},"seq":%d}`, id, f.frames))
	return lines
}

func (f *fakeComputer) handler(w http.ResponseWriter, r *http.Request) {
	method := strings.TrimPrefix(r.URL.Path, ForwardPrefix)
	var body struct {
		ID       string `json:"id"`
		AfterSeq int64  `json:"after_seq"`
	}
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	f.mu.Lock()
	if f.alwaysAway || f.away > 0 {
		if f.away > 0 {
			f.away--
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"no mac","code":"runner_not_attached"}`))
		return
	}
	switch method {
	case MethodPreflight:
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if f.durable {
			_, _ = w.Write([]byte(`{"generatedAt":"now","capabilities":["run.attach","run.status"],"local_tools":["browser_click"]}`))
			return
		}
		_, _ = w.Write([]byte(`{"generatedAt":"now"}`))
	case MethodCancel:
		f.cancelled = append(f.cancelled, body.ID)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"v":1,"cancelled":true}`))
	case MethodRunStatus:
		f.statuses++
		state := f.status
		if state == "" {
			state = "running"
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"v":1,"id":%q,"state":%q,"last_seq":3}`, body.ID, state)
	case MethodRunAttach:
		if !f.durable {
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"v":1,"error":{"code":"unsupported_method","message":"no such method"}}`))
			return
		}
		if f.status == "unknown" {
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"v":1,"error":{"code":"unknown_run","message":"no such run"}}`))
			return
		}
		f.attaches = append(f.attaches, body.AfterSeq)
		from := max(int(body.AfterSeq)-f.overlap, 0)
		f.stream(w, body.ID, from)
	default:
		f.starts++
		f.runIDs = append(f.runIDs, body.ID)
		if f.hangAfter > 0 && f.starts == 1 {
			lines := f.runFrames(body.ID)[:f.hangAfter]
			f.mu.Unlock()
			writeNDJSON(w, lines...)
			<-r.Context().Done()
			return
		}
		f.stream(w, body.ID, 0)
	}
}

// stream is called with f.mu held and releases it.
func (f *fakeComputer) stream(w http.ResponseWriter, id string, from int) {
	n := f.streams
	f.streams++
	cut, cuts := f.cutAfter[n]
	lines := f.runFrames(id)[from:]
	if cuts && cut < len(lines) {
		lines = lines[:cut]
		f.away += f.awayAfterCut
		f.alwaysAway = f.alwaysAway || f.goneAfterCut
	}
	f.mu.Unlock()
	writeNDJSON(w, lines...)
}

func newFakeComputer(t *testing.T, frames int) (*fakeComputer, *Client) {
	f := &fakeComputer{t: t, durable: true, frames: frames, cutAfter: map[int]int{}}
	c, _ := newTestClient(t, f.handler)
	return f, c
}

func collect(lines *[]string) func(stream, data string) {
	return func(stream, data string) { *lines = append(*lines, data) }
}

func expectedLines(frames int) []string {
	var out []string
	for i := 2; i < frames; i++ {
		out = append(out, fmt.Sprintf("line-%d", i))
	}
	return out
}

func TestDurable_ADroppedStreamIsAttachedAgainAndEveryFrameArrivesOnce(t *testing.T) {
	f, c := newFakeComputer(t, 12)
	f.cutAfter[0] = 5
	f.cutAfter[1] = 4
	f.overlap = 2

	var got []string
	raw, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method:   "claude.run",
		Params:   map[string]string{"workspace": "repo/task-1", "prompt": "go"},
		OnOutput: collect(&got),
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"exit_code":0}`, string(raw))
	require.Equal(t, expectedLines(12), got, "every frame once and in order, across two drops and an overlapping replay")
	require.Equal(t, 1, f.starts, "the run was started once")
	require.Equal(t, []int64{5, 7}, f.attaches, "each attach resumes from the last seq read")
}

func TestDurable_TheComputerComingBackWithinTheWindowIsAttachedTo(t *testing.T) {
	f, c := newFakeComputer(t, 6)
	f.cutAfter[0] = 2
	f.awayAfterCut = 3

	var got []string
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method:   "claude.run",
		Params:   map[string]string{"a": "b"},
		OnOutput: collect(&got),
	})
	require.NoError(t, err, "a 409 while the tunnel comes back is waited out, not a park")
	require.Equal(t, expectedLines(6), got)
	require.Equal(t, []int64{2}, f.attaches)
}

func TestDurable_AnOlderRunnerKeepsTodaysBehaviour(t *testing.T) {
	f, c := newFakeComputer(t, 6)
	f.durable = false
	f.cutAfter[0] = 3

	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method: "claude.run",
		Params: map[string]string{"a": "b"},
	})
	require.ErrorIs(t, err, ErrIncomplete)
	require.ErrorIs(t, err, domain.ErrRunnerConnectionLost)
	require.NotErrorIs(t, err, domain.ErrRunDetached, "an older runner stopped the run with its stream")
	_, parks := domain.RunnerParkOf(err)
	require.True(t, parks, "the board parks as it did")
	require.Empty(t, f.attaches, "no run.attach is sent to a runner that did not report it")
}

func TestDurable_AComputerThatStaysAwayLeavesTheRunDetached(t *testing.T) {
	f, c := newFakeComputer(t, 6)
	f.cutAfter[0] = 3
	f.goneAfterCut = true
	c.reattachWindow = 150 * time.Millisecond

	start := time.Now()
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method: "claude.run",
		Params: map[string]string{"a": "b"},
	})
	require.ErrorIs(t, err, domain.ErrRunDetached)
	require.ErrorIs(t, err, domain.ErrRunnerConnectionLost)
	_, parks := domain.RunnerParkOf(err)
	require.True(t, parks, "the board parks once the computer has stayed away")
	require.GreaterOrEqual(t, time.Since(start), c.reattachWindow, "not at once: only after the window")
	require.Empty(t, f.attaches)
}

func TestDurable_ARunTheComputerNoLongerHoldsIsNotDetached(t *testing.T) {
	f, c := newFakeComputer(t, 6)
	f.cutAfter[0] = 3
	f.status = "unknown"

	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method: "claude.run",
		Params: map[string]string{"a": "b"},
	})
	require.ErrorIs(t, err, ErrIncomplete)
	require.NotErrorIs(t, err, domain.ErrRunDetached)
}

func TestDurable_ARedispatchFindsTheRunStillRunningAndAttaches(t *testing.T) {
	f, c := newFakeComputer(t, 8)
	f.cutAfter[0] = 3
	f.goneAfterCut = true
	c.reattachWindow = 100 * time.Millisecond
	call := port.RunnerCall{
		Method:    "claude.run",
		Params:    map[string]string{"a": "b"},
		ResumeKey: "board:task-1:in_progress:agent-1",
	}

	_, err := c.Do(context.Background(), "member-1", call)
	require.ErrorIs(t, err, domain.ErrRunDetached, "the first dispatch parks with the run left going")

	f.mu.Lock()
	f.alwaysAway = false
	f.goneAfterCut = false
	firstID := f.runIDs[0]
	f.mu.Unlock()

	var got []string
	call.OnOutput = collect(&got)
	raw, err := c.Do(context.Background(), "member-1", call)
	require.NoError(t, err)
	require.JSONEq(t, `{"exit_code":0}`, string(raw))
	require.Equal(t, expectedLines(8), got, "the re-dispatch reads the whole run, from its first frame")
	require.Equal(t, 1, f.starts, "no second session was started")
	require.Equal(t, 1, f.statuses, "run.status was asked first")
	require.Equal(t, int64(0), f.attaches[len(f.attaches)-1])

	_, ok, err := c.ledger.Lookup(context.Background(), call.ResumeKey)
	require.NoError(t, err)
	require.False(t, ok, "a run read to its done is forgotten")

	f.mu.Lock()
	f.cutAfter = map[int]int{}
	f.mu.Unlock()
	_, err = c.Do(context.Background(), "member-1", call)
	require.NoError(t, err)
	require.Equal(t, 2, f.starts, "the next dispatch starts its own run")
	require.NotEqual(t, firstID, f.runIDs[1])
}

func TestDurable_ARedispatchStartsAfreshWhenTheRunIsGone(t *testing.T) {
	f, c := newFakeComputer(t, 5)
	call := port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}, ResumeKey: "board:task-2:todo:agent-1"}
	require.NoError(t, c.ledger.Remember(context.Background(), call.ResumeKey, port.RunnerRunRef{
		CallID: "c-old-1", MemberUID: "member-1", Method: "claude.run", StartedAt: time.Now(),
	}))
	f.status = "unknown"

	_, err := c.Do(context.Background(), "member-1", call)
	require.NoError(t, err)
	require.Equal(t, 1, f.statuses)
	require.Equal(t, 1, f.starts, "the earlier run is gone, so this one starts")
}

func TestDurable_ARedispatchToAnOlderRunnerStartsAfresh(t *testing.T) {
	f, c := newFakeComputer(t, 5)
	f.durable = false
	call := port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}, ResumeKey: "board:task-3:todo:agent-1"}
	require.NoError(t, c.ledger.Remember(context.Background(), call.ResumeKey, port.RunnerRunRef{
		CallID: "c-old-2", MemberUID: "member-1", Method: "claude.run", StartedAt: time.Now(),
	}))

	_, err := c.Do(context.Background(), "member-1", call)
	require.NoError(t, err)
	require.Zero(t, f.statuses, "run.status is not asked of a runner that did not report it")
	require.Equal(t, 1, f.starts)
}

func TestDurable_ARedispatchWhileTheComputerIsAwayParksAgain(t *testing.T) {
	f, c := newFakeComputer(t, 5)
	call := port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}, ResumeKey: "board:task-4:todo:agent-1"}
	require.NoError(t, c.ledger.Remember(context.Background(), call.ResumeKey, port.RunnerRunRef{
		CallID: "c-old-3", MemberUID: "member-1", Method: "claude.run", StartedAt: time.Now(),
	}))
	f.alwaysAway = true

	_, err := c.Do(context.Background(), "member-1", call)
	_, blocked := domain.RunnerBlockOf(err)
	require.True(t, blocked)
	require.Zero(t, f.starts)
	_, ok, _ := c.ledger.Lookup(context.Background(), call.ResumeKey)
	require.True(t, ok, "the earlier run is still worth asking about next time")
}

func TestDurable_CancelWhileReattachingNamesTheRun(t *testing.T) {
	f, c := newFakeComputer(t, 6)
	f.cutAfter[0] = 2
	f.cutAfter[1] = 0
	f.cutAfter[2] = 0
	f.cutAfter[3] = 0
	c.reattachFirst = 30 * time.Millisecond
	c.reattachMax = 30 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := c.Do(ctx, "member-1", port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}})
	require.ErrorIs(t, err, context.Canceled)
	require.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.cancelled) == 1 && f.cancelled[0] == f.runIDs[0]
	}, time.Second, 10*time.Millisecond, "the cancel names the run that is still going")
}

func TestDurable_CapabilitiesComeFromThePreflightReport(t *testing.T) {
	f, c := newFakeComputer(t, 3)
	caps, err := c.Capabilities(context.Background(), "member-1")
	require.NoError(t, err)
	require.True(t, caps.DurableRuns)
	require.Equal(t, []string{"browser_click"}, caps.LocalTools)

	f.durable = false
	caps, err = c.Capabilities(context.Background(), "member-1")
	require.NoError(t, err)
	require.True(t, caps.DurableRuns, "kept for a while")

	_, err = c.Do(context.Background(), "member-1", port.RunnerCall{Method: MethodPreflight})
	require.NoError(t, err)
	caps, err = c.Capabilities(context.Background(), "member-1")
	require.NoError(t, err)
	require.False(t, caps.DurableRuns, "any preflight.report read refreshes them")
	require.Empty(t, caps.LocalTools)
}

func TestDurable_ARedispatchThatKeptWhatItReadResumesAfterIt(t *testing.T) {
	f, c := newFakeComputer(t, 8)
	f.cutAfter[0] = 4
	f.goneAfterCut = true
	c.reattachWindow = 100 * time.Millisecond
	var first []string
	call := port.RunnerCall{
		Method:          "agent.run",
		Params:          map[string]string{"run_id": "r-1"},
		ResumeKey:       "board:task-5:in_progress:agent-1",
		ResumeAfterRead: true,
		OnOutput:        collect(&first),
	}
	_, err := c.Do(context.Background(), "member-1", call)
	require.ErrorIs(t, err, domain.ErrRunDetached)
	ref, ok, err := c.ledger.Lookup(context.Background(), call.ResumeKey)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, int64(4), ref.LastSeq, "the ledger keeps how far the run was read")

	f.mu.Lock()
	f.alwaysAway, f.goneAfterCut = false, false
	f.mu.Unlock()
	var second []string
	call.OnOutput = collect(&second)
	_, err = c.Do(context.Background(), "member-1", call)
	require.NoError(t, err)
	require.Equal(t, int64(4), f.attaches[len(f.attaches)-1])
	require.Equal(t, expectedLines(8), append(first, second...), "together the two dispatches read every frame once")
	require.Equal(t, 1, f.starts)
}

func TestDurable_AShutdownLeavesTheRunGoingAndTheNextEngineAttachesToIt(t *testing.T) {
	f, c := newFakeComputer(t, 8)
	f.hangAfter = 3
	call := port.RunnerCall{
		Method:    "claude.run",
		Params:    map[string]string{"a": "b"},
		ResumeKey: "board:task-1:in_progress:agent-1",
	}

	var signal domain.ShutdownSignal
	ctx, cancel := context.WithCancel(domain.WithShutdownSignal(context.Background(), &signal))
	var seen atomic.Int32
	call.OnOutput = func(string, string) { seen.Add(1) }
	go func() {
		require.Eventually(t, func() bool { return seen.Load() >= 1 }, time.Second, 5*time.Millisecond)
		signal.Set()
		cancel()
	}()

	_, err := c.Do(ctx, "member-1", call)
	require.ErrorIs(t, err, domain.ErrRunDetached, "the run is left going, not stopped")
	f.mu.Lock()
	require.Empty(t, f.cancelled, "no cancel was sent for a durable run")
	runID := f.runIDs[0]
	f.mu.Unlock()

	ref, ok, err := c.ledger.Lookup(context.Background(), call.ResumeKey)
	require.NoError(t, err)
	require.True(t, ok, "the ledger row stays for the next engine")
	require.Equal(t, runID, ref.CallID)

	next, _ := newTestClient(t, f.handler)
	next.SetRunLedger(c.ledger)
	var got []string
	call.OnOutput = collect(&got)
	raw, err := next.Do(context.Background(), "member-1", call)
	require.NoError(t, err)
	require.JSONEq(t, `{"exit_code":0}`, string(raw))
	require.Equal(t, expectedLines(8), got)
	f.mu.Lock()
	require.Equal(t, 1, f.starts, "the new engine attached; it started nothing")
	require.Equal(t, 1, f.statuses)
	f.mu.Unlock()
	_, ok, _ = c.ledger.Lookup(context.Background(), call.ResumeKey)
	require.False(t, ok, "a run read to its done is forgotten")
}

func TestDurable_AShutdownStillCancelsWhereTheRunnerKeepsNothing(t *testing.T) {
	f, c := newFakeComputer(t, 8)
	f.durable = false
	f.hangAfter = 3
	call := port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}, ResumeKey: "board:t:c:a"}

	var signal domain.ShutdownSignal
	ctx, cancel := context.WithCancel(domain.WithShutdownSignal(context.Background(), &signal))
	go func() {
		time.Sleep(100 * time.Millisecond)
		signal.Set()
		cancel()
	}()
	_, err := c.Do(ctx, "member-1", call)
	require.Error(t, err)
	require.NotErrorIs(t, err, domain.ErrRunDetached)
	require.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.cancelled) == 1
	}, time.Second, 10*time.Millisecond)
}
