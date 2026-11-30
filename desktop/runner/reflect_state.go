package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	reflectReportFile  = "reflection-report.json"
	reflectRunsFile    = "reflection-runs.json"
	reflectRunsKept    = 20
	reflectReportTries = 8
	// reflectReportWindow is how long the cloud waits for a run's report.
	reflectReportWindow = 90 * time.Minute
	reflectInterrupted  = "TaskTrooper was closed on this computer while it ran"
)

type reflectReport struct {
	RunID  string `json:"run_id"`
	Token  string `json:"token"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// reflectPending is a report that has not reached the cloud, kept on disk so a
// lost connection or a restart does not waste what the model was paid for.
type reflectPending struct {
	TenantID  string        `json:"tenant_id"`
	MemberUID string        `json:"member_uid"`
	StartedAt time.Time     `json:"started_at"`
	Report    reflectReport `json:"report"`
}

// reflection is this computer's one reflection: whether its person accepted to
// run it here, the run under way and the report still to hand over. It
// outlives a tunnel session.
type reflection struct {
	mu       sync.Mutex
	accepted bool
	running  string
	// runs are the last ones taken, across restarts: the cloud may ask for one
	// again after its report was delivered and forgotten.
	runs    []string
	cancel  context.CancelFunc
	done    chan struct{}
	closed  bool
	pending *reflectPending
	loaded  bool
	sending bool
	now     func() time.Time
}

func newReflection() *reflection { return &reflection{now: time.Now} }

// setAccepted is the app's word for the person's own yes, or its withdrawal,
// which also stops a run under way.
func (f *reflection) setAccepted(accepted bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accepted = accepted
	if !accepted && f.cancel != nil {
		f.cancel()
	}
}

func (f *reflection) isAccepted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted
}

func (f *reflection) start(cfg config, req reflectStart) *rpcError {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load(cfg)
	if slices.Contains(f.runs, req.RunID) {
		return nil
	}
	switch {
	case f.closed:
		return failure(codeNotReady, "this machine is shutting down")
	case !f.accepted:
		return failure(codeConsentRequired, "the person at this computer has not accepted running reflections here")
	case f.running != "":
		return failure(codeNotReady, "this machine is already running a reflection")
	}
	runs := append(slices.Clone(f.runs), req.RunID)
	runs = runs[max(0, len(runs)-reflectRunsKept):]
	// Not remembered, it could be paid for twice.
	if err := saveRuns(cfg, runs); err != nil {
		log.Warn().Err(err).Msg("the reflection could not be recorded on disk")
		return failure(codeNotReady, "this machine cannot record the run")
	}
	f.runs = runs
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(req.TimeoutMS)*time.Millisecond)
	f.running, f.cancel, f.done = req.RunID, cancel, make(chan struct{})
	started := f.now()
	// Before it runs: what a crash leaves behind is a report too.
	f.keep(cfg, &reflectPending{
		TenantID: cfg.tenantID, MemberUID: cfg.memberUID, StartedAt: started,
		Report: reflectReport{RunID: req.RunID, Token: req.Token, Error: reflectInterrupted},
	})
	done := f.done
	go func() {
		defer close(done)
		defer cancel()
		report := reflectOnce(cfg, req, func() (string, error) { return runReflection(ctx, cfg, req) })
		f.mu.Lock()
		if f.closed && ctx.Err() != nil {
			report = reflectReport{RunID: req.RunID, Token: req.Token, Error: reflectInterrupted}
		} else if !f.accepted {
			report = reflectReport{RunID: req.RunID, Token: req.Token, Error: "the person at this computer withdrew"}
		}
		f.running, f.cancel = "", nil
		f.keep(cfg, &reflectPending{TenantID: cfg.tenantID, MemberUID: cfg.memberUID, StartedAt: started, Report: report})
		closed := f.closed
		f.mu.Unlock()
		if !closed {
			f.deliver(cfg, reflectReportTries)
		}
	}()
	return nil
}

// deliver hands a waiting report over. Anything short of an answer from the
// control plane leaves it for the next hello, until the cloud has stopped
// waiting for it.
func (f *reflection) deliver(cfg config, tries int) {
	f.mu.Lock()
	f.load(cfg)
	p := f.pending
	if p == nil || f.running != "" || f.sending || f.closed {
		f.mu.Unlock()
		return
	}
	if f.now().Sub(p.StartedAt) > reflectReportWindow {
		f.keep(cfg, nil)
		f.mu.Unlock()
		log.Warn().Str("run", p.Report.RunID).Msg("the reflection's result could not be handed over in time")
		return
	}
	f.sending = true
	f.mu.Unlock()

	answered, err := newMailboxClient(cfg).report(p.Report, tries)

	f.mu.Lock()
	defer f.mu.Unlock()
	f.sending = false
	if answered && f.pending == p {
		f.keep(cfg, nil)
	}
	if err != nil {
		log.Warn().Err(err).Str("run", p.Report.RunID).Bool("again", !answered).Msg("the reflection's result was not taken")
	}
}

// report answers whether the control plane decided on it, either way.
func (m *mailboxClient) report(report reflectReport, tries int) (bool, error) {
	body, err := json.Marshal(report)
	if err != nil {
		return true, err
	}
	for attempt := 0; ; attempt++ {
		resp, postErr := m.post(context.Background(), mailboxReflectionPath, body)
		if postErr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			switch code := resp.StatusCode; {
			case code < 300:
				return true, nil
			case code < 500 && code != http.StatusTooManyRequests && code != http.StatusRequestTimeout && code != http.StatusUnauthorized:
				return true, fmt.Errorf("HTTP %d", code)
			default:
				postErr = fmt.Errorf("HTTP %d", code)
			}
		}
		if attempt+1 >= tries {
			return false, postErr
		}
		time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
	}
}

func (f *reflection) stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	if f.cancel != nil {
		f.cancel()
	}
}

// close stops the run and waits for its processes to be gone.
func (f *reflection) close() {
	f.stop()
	f.mu.Lock()
	done := f.done
	f.mu.Unlock()
	if done != nil {
		<-done
	}
}

func reflectReportPath(cfg config) string {
	dir := runsDir(cfg)
	if dir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(dir), reflectReportFile)
}

// keep holds f.mu. nil forgets the report.
func (f *reflection) keep(cfg config, p *reflectPending) {
	f.load(cfg)
	f.pending = p
	path := reflectReportPath(cfg)
	if path == "" {
		return
	}
	var err error
	if p == nil {
		if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		err = writePrivate(path, p)
	}
	if err != nil {
		log.Warn().Err(err).Msg("the reflection's result could not be kept on disk")
	}
}

func reflectRunsPath(cfg config) string {
	path := reflectReportPath(cfg)
	if path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(path), reflectRunsFile)
}

func saveRuns(cfg config, runs []string) error {
	path := reflectRunsPath(cfg)
	if path == "" {
		return nil
	}
	return writePrivate(path, runs)
}

func loadRuns(cfg config) []string {
	raw, err := os.ReadFile(reflectRunsPath(cfg))
	if err != nil {
		return nil
	}
	var runs []string
	_ = json.Unmarshal(raw, &runs)
	return runs
}

func writePrivate(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+reflectReportFile+"-*") // 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(raw)
	if cErr := tmp.Close(); err == nil {
		err = cErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// load holds f.mu. What another pairing left is not this one's to report.
func (f *reflection) load(cfg config) {
	if f.loaded {
		return
	}
	f.loaded = true
	f.runs = loadRuns(cfg)
	path := reflectReportPath(cfg)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var p reflectPending
	dec := json.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&p) != nil || p.TenantID != cfg.tenantID || p.MemberUID != cfg.memberUID {
		_ = os.Remove(path)
		return
	}
	f.pending = &p
	if !slices.Contains(f.runs, p.Report.RunID) {
		f.runs = append(f.runs, p.Report.RunID)
	}
}
