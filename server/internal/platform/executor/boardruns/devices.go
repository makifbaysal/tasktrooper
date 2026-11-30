package boardruns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/tools/mobile"
	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	driveMethod   = "mobile.drive"
	devicesMethod = "mobile.devices"
	localHub      = "http://appium.local"

	listWait    = 20 * time.Second
	reapWait    = time.Minute
	releaseWait = 25 * time.Second
	lookAgain   = 15 * time.Second
	frontWait   = 10 * time.Second
	attachWait  = 2 * time.Minute
	createWait  = 4 * time.Minute
)

// How long a call waits for a device another run has, and how often it looks.
var busyWait, busyPoll = 45 * time.Second, 3 * time.Second

// devices is this computer's simulators and emulators, shared by the runs it
// carries out: one run at a time has one. Only what is running is used.
type devices struct {
	drive *drive
	pool  *mobile.Pool
	reap  sync.Once

	mu   sync.Mutex
	last []mobile.Config
	seen time.Time
}

// newDevices is nil for a computer that has no way to its runner.
func newDevices(loopback http.RoundTripper, dataDir string) *devices {
	if loopback == nil {
		return nil
	}
	d := newDrive(loopback, filepath.Join(dataDir, "mobile-sessions.json"))
	return &devices{drive: d, pool: mobile.NewPoolOn(d)}
}

// start ends the sessions an earlier process left behind.
func (d *devices) start(ctx context.Context) {
	if d == nil {
		return
	}
	d.reap.Do(func() {
		ctx, cancel := context.WithTimeout(ctx, reapWait)
		defer cancel()
		d.drive.retry(ctx)
	})
}

type inventory struct {
	IOS []struct {
		UDID            string `json:"udid"`
		PlatformVersion string `json:"platform_version"`
		State           string `json:"state"`
	} `json:"ios"`
	AndroidRunning []struct {
		Serial string `json:"serial"`
		AVD    string `json:"avd"`
	} `json:"android_running"`
	Capabilities struct {
		IOS struct {
			Available bool `json:"available"`
		} `json:"ios_simulators"`
		Android struct {
			Available bool `json:"available"`
		} `json:"android_emulators"`
		Appium struct {
			Configured bool `json:"configured"`
			Reachable  bool `json:"reachable"`
			LocalDrive bool `json:"local_drive"`
			DevicesOff bool `json:"devices_off"`
		} `json:"appium"`
	} `json:"capabilities"`
}

const (
	devicesNone = iota // no Appium, or a runner from before this
	devicesOff         // the person has not allowed them
	devicesOK
)

// look lists what is running, and says whether it can be driven.
func (d *devices) look(ctx context.Context) int {
	if d == nil {
		return devicesNone
	}
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	resp, err := d.drive.call(ctx, devicesMethod, nil)
	if err != nil {
		return devicesNone
	}
	defer func() { _ = resp.Body.Close() }()
	var inv inventory
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&inv) != nil {
		return devicesNone
	}
	a := inv.Capabilities.Appium
	switch {
	case a.Configured && a.DevicesOff:
		return devicesOff
	case !a.Configured || !a.Reachable || !a.LocalDrive:
		return devicesNone
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = time.Now()
	next := []mobile.Config{}
	there := map[string]string{}
	// A side that could not be listed keeps what it had: a run may be using it.
	keep := func(kind string) {
		for _, c := range d.last {
			if c.Kind == kind {
				next = append(next, c)
			}
		}
	}
	if inv.Capabilities.IOS.Available {
		for _, sim := range inv.IOS {
			if sim.State == "Booted" {
				there[sim.UDID] = sim.UDID
				next = append(next, mobile.Config{HubURL: localHub, Kind: domain.DeviceKindIOSSimulator, DeviceUDID: sim.UDID, PlatformVersion: sim.PlatformVersion})
			}
		}
	} else {
		keep(domain.DeviceKindIOSSimulator)
	}
	if inv.Capabilities.Android.Available {
		for _, emu := range inv.AndroidRunning {
			there[emu.Serial] = emu.Serial
			if emu.AVD != "" {
				there[emu.Serial] = "avd:" + emu.AVD
			}
			next = append(next, mobile.Config{HubURL: localHub, Kind: domain.DeviceKindAndroidEmulator, DeviceUDID: emu.Serial})
		}
	} else {
		keep(domain.DeviceKindAndroidEmulator)
	}
	d.drive.gone(func(udid string) bool {
		if strings.HasPrefix(udid, "emulator-") {
			return inv.Capabilities.Android.Available
		}
		return inv.Capabilities.IOS.Available
	}, there)
	if !slices.Equal(next, d.last) {
		d.pool.Reconfigure(next)
		d.last = next
	}
	return devicesOK
}

// failed looks again when a call failed, at most once in a while: a device that
// is gone is nobody's any more.
func (d *devices) failed(ctx context.Context) {
	d.mu.Lock()
	recent := time.Since(d.seen) < lookAgain
	d.mu.Unlock()
	if !recent {
		d.look(ctx)
	}
}

// release gives back what a run holds.
func (d *devices) release(run uuid.UUID) {
	if d == nil {
		return
	}
	ctx, cancel := context.WithTimeout(registry.ContextWithSessionID(context.Background(), run), releaseWait)
	defer cancel()
	d.pool.Release(ctx)
	d.drive.retry(ctx)
}

// deviceTools are the run's device tools: those its policy allows, on a
// computer that can drive a device. Anything else leaves the run without them.
func (s *session) deviceTools(ctx context.Context) []port.ToolExecutor {
	grant, d := s.claim.Mobile, s.svc.devices
	if grant == nil || d == nil || len(grant.Tools) == 0 {
		return nil
	}
	switch d.look(ctx) {
	case devicesNone:
		return nil
	case devicesOff:
		s.devicesOff = true
		return nil
	}
	var out []port.ToolExecutor
	for _, inner := range mobile.NewExecutorsFor(phone{d.pool, s}, apps{s}) {
		if slices.Contains(grant.Tools, inner.Name()) {
			out = append(out, deviceTool{ToolExecutor: inner, s: s})
		}
	}
	return out
}

// phone is the computer's pool with the run's own attacher.
type phone struct {
	*mobile.Pool
	s *session
}

func (p phone) TaskAttacher() port.TaskImageAttacher { return attacher{p.s} }

// apps are the ones registered for the run's repository, as the cloud named
// them at the claim: no other can be opened.
type apps struct{ s *session }

func (a apps) ResolveApp(_ context.Context, repositoryID uuid.UUID, env string) (string, string, error) {
	if repositoryID != a.s.b.Job.RepositoryID {
		return "", "", errors.New("that is not this run's repository")
	}
	for _, app := range a.s.claim.Mobile.Apps {
		if app.Env == env {
			a.s.opening = app.Package // under phone
			return app.Package, app.URL, nil
		}
	}
	return "", "", fmt.Errorf("no deploy target configured for env %s", env)
}

// attacher stores a screenshot on the run's task, which the cloud does.
type attacher struct{ s *session }

func (a attacher) AttachToTask(ctx context.Context, _, _ uuid.UUID, filename, contentType string, data []byte) (domain.AttachmentMeta, error) {
	if a.s.front(ctx, a.s.b.Job.Run.ID) != frontOwn {
		return domain.AttachmentMeta{}, errors.New("the app was no longer in front")
	}
	ctx, cancel := context.WithTimeout(ctx, attachWait)
	defer cancel()
	out, err := a.s.quickly(ctx, board.LocalWrite{Kind: board.LocalWriteAttach, Filename: filename, ContentType: contentType, Data: data})
	if err != nil {
		return domain.AttachmentMeta{}, err
	}
	if out.Attachment == nil {
		return domain.AttachmentMeta{}, errors.New("the board did not say it was stored")
	}
	return *out.Attachment, nil
}

const (
	launchTool        = "mobile_launch_app"
	releaseDeviceTool = "mobile_release_device"
)

// promptApps are what a permission or install prompt is of. Not systemui: the
// notification shade is the person's. iOS's is the home screen too, so there an
// alert must be up.
var promptApps = []string{
	springboard, "com.android.permissioncontroller", "com.google.android.permissioncontroller",
	"com.android.packageinstaller", "com.google.android.packageinstaller",
}

const springboard = "com.apple.springboard"

// lookTools show what is on the screen.
var lookTools = []string{"mobile_screenshot", "mobile_read_ui", "mobile_wait_for"}

// promptTools are the calls that answer a prompt.
var promptTools = []string{"mobile_read_ui", "mobile_tap"}

// deviceTool runs one device tool here, as the run.
type deviceTool struct {
	port.ToolExecutor
	s *session
}

func (t deviceTool) Execute(ctx context.Context, arguments string) domain.ToolResult {
	// A run's calls are one after another: they are about one device.
	t.s.phone.Lock()
	defer t.s.phone.Unlock()
	res, counts := t.run(ctx, arguments)
	t.s.mu.Lock()
	ledger := t.s.ledger
	t.s.mu.Unlock()
	switch {
	case res.IsError:
		ledger.RecordError(t.Name())
	case counts:
		ledger.Record(t.Name())
	}
	return res
}

// run answers the call, and whether it counts as having looked at the app.
func (t deviceTool) run(ctx context.Context, arguments string) (res domain.ToolResult, counts bool) {
	s, d := t.s, t.s.svc.devices
	failed := func(message string) (domain.ToolResult, bool) {
		return domain.ToolResult{Name: t.Name(), Content: message, IsError: true}, false
	}
	if s.writable() != nil {
		return failed("This run has ended.")
	}
	run := s.b.Job.Run.ID
	ctx = registry.ContextWithSessionID(ctx, run)
	ctx = registry.ContextWithRepositoryID(registry.ContextWithTaskID(ctx, s.b.Job.Task.ID), s.b.Job.RepositoryID)
	ctx = mobile.WithKinds(ctx, s.deviceKinds()...)
	ctx = withOpener(ctx, opener{company: s.run.held.Offer.TenantID, app: func() string { return s.opening }})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	// A call the run's end overtook must not leave the device taken.
	defer func() {
		if s.ctx.Err() != nil {
			d.release(run)
		}
	}()
	open := t.Name() == launchTool
	own := open || t.Name() == releaseDeviceTool
	inApp := func() bool { return s.opened.lease != "" && d.pool.Lease(run) == s.opened.lease }
	before := frontUnknown
	counts = true
	if !own {
		if !inApp() {
			return failed(prompt.MobileLocalLaunchFirstText())
		}
		before = t.front(ctx, run)
		switch before {
		case frontOwn:
		case frontPrompt:
			if counts = false; !slices.Contains(promptTools, t.Name()) {
				return failed(prompt.MobileLocalSystemPromptText())
			}
		case frontUnknown:
			return failed(prompt.MobileLocalFrontUnknownText())
		default:
			return failed(prompt.MobileLocalOtherAppText())
		}
	}
	deadline := time.Now().Add(busyWait)
	for {
		if open && !d.pool.Holds(run) {
			if d.look(ctx); !d.pool.Has(s.deviceKinds()...) {
				return failed(prompt.MobileLocalNoDeviceText())
			}
		}
		s.opening = ""
		res = t.ToolExecutor.Execute(ctx, arguments)
		if res.ResourceBlock == nil {
			break
		}
		// Nothing parks a run here: the device comes back on this computer.
		if time.Now().After(deadline) || !own {
			return failed(prompt.MobileLocalDeviceBusyText())
		}
		select {
		case <-time.After(busyPoll):
		case <-ctx.Done():
			return failed("This run has ended.")
		}
	}
	switch {
	case open && !res.IsError:
		s.opened.app, s.opened.lease = s.opening, d.pool.Lease(run)
	case open:
		s.opened.lease = ""
	case !own && !inApp():
		// It was answered by a device that is not the run's any more, or anew.
		res, counts = failed(prompt.MobileLocalLaunchFirstText())
	case slices.Contains(lookTools, t.Name()) && !res.IsError:
		// What was shown may have changed since it was checked.
		if now := t.front(ctx, run); now != frontOwn && now != before {
			res, counts = failed(prompt.MobileLocalOtherAppText())
		}
	}
	if res.IsError {
		d.failed(ctx)
	}
	return res, counts
}

const (
	frontOther = iota
	frontOwn
	frontPrompt
	frontUnknown
)

func (t deviceTool) front(ctx context.Context, run uuid.UUID) int {
	return t.s.front(ctx, run)
}

// front is what is in front on the run's device.
func (s *session) front(ctx context.Context, run uuid.UUID) int {
	ctx, cancel := context.WithTimeout(ctx, frontWait)
	defer cancel()
	pool := s.svc.devices.pool
	switch app := pool.Foreground(ctx, run); {
	case app == "":
		return frontUnknown
	case app == s.opened.app:
		return frontOwn
	case app == springboard && !pool.Alert(ctx, run):
		return frontOther
	case slices.Contains(promptApps, app):
		return frontPrompt
	}
	return frontOther
}

// deviceKinds are the devices the run's app fits.
func (s *session) deviceKinds() []string {
	switch s.b.Repository.MobilePlatform {
	case domain.MobilePlatformIOS:
		return []string{domain.DeviceKindIOSSimulator}
	case domain.MobilePlatformAndroid:
		return []string{domain.DeviceKindAndroidEmulator}
	}
	ios, android := false, false
	for _, app := range s.claim.Mobile.Apps {
		path, _, _ := strings.Cut(strings.ToLower(app.URL), "?")
		switch {
		case strings.HasSuffix(path, ".apk"), strings.HasSuffix(path, ".aab"):
			android = true
		case strings.HasSuffix(path, ".app"), strings.HasSuffix(path, ".ipa"), strings.HasSuffix(path, ".app.zip"):
			ios = true
		}
	}
	switch {
	case ios && !android:
		return []string{domain.DeviceKindIOSSimulator}
	case android && !ios:
		return []string{domain.DeviceKindAndroidEmulator}
	}
	return nil
}
