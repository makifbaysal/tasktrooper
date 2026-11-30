package boardruns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/tools/mobile"
	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
)

// drive carries Appium's calls to the runner on this computer. It keeps on disk
// the sessions it started, so a process that died without ending them has the
// next one do it, and whose apps were opened on which device.
type drive struct {
	inner http.RoundTripper
	file  string

	mu   sync.Mutex
	kept driveState
	// lost is a file that is there and cannot be read: what is whose is unknown,
	// and it is left as it is.
	lost bool
	// keys names a device that comes back under the same address: an emulator's
	// serial is whichever port was free.
	keys map[string]string
}

type driveState struct {
	Sessions []driveSession       `json:"sessions"`
	Apps     map[string][]usedApp `json:"apps,omitempty"`
}

type driveSession struct {
	ID   string `json:"id"`
	UDID string `json:"udid"`
	// Ending is one nobody uses any more whose end was not confirmed.
	Ending bool `json:"ending,omitempty"`
}

// usedApp is an app a company's run opened on a device. Whoever put it there may
// have put another one in its place since, so nothing of it is ever emptied.
type usedApp struct {
	Company string `json:"company"`
	App     string `json:"app"`
}

func newDrive(inner http.RoundTripper, file string) *drive {
	d := &drive{inner: inner, file: file, keys: map[string]string{}}
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &d.kept)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.kept, d.lost = driveState{}, true
		log.Warn().Err(err).Msg("what this computer had open on its devices could not be read; no device is used")
	}
	// None of them is this process's.
	for i := range d.kept.Sessions {
		d.kept.Sessions[i].Ending = true
	}
	return d
}

type openerKey struct{}

// opener is the run that makes the calls on a context.
type opener struct {
	company string
	app     func() string // the one a launch is about
}

func withOpener(ctx context.Context, o opener) context.Context {
	return context.WithValue(ctx, openerKey{}, o)
}

func openerOf(ctx context.Context) opener {
	o, _ := ctx.Value(openerKey{}).(opener)
	return o
}

func (d *drive) call(ctx context.Context, method string, params any) (*http.Response, error) {
	var body io.Reader
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, localHub+runner.ForwardPrefix+method, body)
	if err != nil {
		return nil, err
	}
	return d.inner.RoundTrip(req)
}

// appium is one call, with its answer read.
func (d *drive) appium(ctx context.Context, method, path string, body any) (int, []byte, error) {
	params := map[string]any{"method": method, "path": path}
	if body != nil {
		params["body"] = body
	}
	resp, err := d.call(ctx, driveMethod, params)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, raw, err
}

func (d *drive) RoundTrip(req *http.Request) (*http.Response, error) {
	var body json.RawMessage
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			body = raw
		}
	}
	params := map[string]any{"method": req.Method, "path": req.URL.EscapedPath()}
	if body != nil {
		params["body"] = body
	}
	id, whole := sessionInPath(req.URL.Path)
	switch {
	case req.Method == http.MethodPost && req.URL.Path == "/session":
		return d.create(req, body)
	case req.Method == http.MethodDelete && whole:
		status, raw, err := d.appium(req.Context(), req.Method, req.URL.Path, nil)
		d.settled(id, err == nil && ended(status, raw))
		if err != nil {
			return nil, err
		}
		return answer(req, status, raw), nil
	case strings.HasSuffix(req.URL.Path, "/appium/device/install_app"):
		by := openerOf(req.Context())
		if by.app == nil || by.app() == "" {
			return appiumRefusal(req, "unknown error", "which app that is cannot be told, so it is not installed"), nil
		}
		d.used(req.Context(), id, by.app())
	case strings.HasSuffix(req.URL.Path, "/appium/device/activate_app"):
		var app struct {
			AppID string `json:"appId"`
		}
		_ = json.Unmarshal(body, &app)
		d.used(req.Context(), id, app.AppID)
	}
	resp, err := d.call(req.Context(), driveMethod, params)
	if err != nil {
		return nil, err
	}
	resp.Request = req
	return resp, nil
}

func answer(req *http.Request, status int, raw []byte) *http.Response {
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Request: req,
		Body: io.NopCloser(bytes.NewReader(raw)), ContentLength: int64(len(raw)),
	}
}

// refusal says no in Appium's own words.
func appiumRefusal(req *http.Request, kind, message string) *http.Response {
	raw, _ := json.Marshal(map[string]any{"value": map[string]string{"error": kind, "message": message}})
	return answer(req, http.StatusInternalServerError, raw)
}

var sessionPath = regexp.MustCompile(`^/session/([A-Za-z0-9_-]+)(/.*)?$`)

// sessionInPath is the session a path is about, and whether it is the session
// itself.
func sessionInPath(path string) (id string, whole bool) {
	m := sessionPath.FindStringSubmatch(path)
	if m == nil {
		return "", false
	}
	return m[1], m[2] == ""
}

// ended says whether a session is over after an attempt to end it.
func ended(status int, raw []byte) bool {
	return status < 300 || bytes.Contains(raw, []byte("invalid session id"))
}

// create starts a session. It is seen through whatever becomes of the caller:
// the hub starts it either way, and one nobody waits for any more is ended.
func (d *drive) create(req *http.Request, body json.RawMessage) (*http.Response, error) {
	type result struct {
		resp *http.Response
		err  error
		id   string
	}
	done := make(chan result)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), createWait)
		defer cancel()
		resp, id, err := d.start(ctx, req, body)
		if req.Context().Err() == nil {
			select {
			case done <- result{resp: resp, err: err}:
				return
			case <-req.Context().Done():
			}
		}
		if id != "" {
			d.end(id)
		}
	}()
	select {
	case a := <-done:
		return a.resp, a.err
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
}

// start takes a device nobody uses and no other company's app is on.
func (d *drive) start(ctx context.Context, req *http.Request, body json.RawMessage) (*http.Response, string, error) {
	var asked struct {
		Capabilities struct {
			AlwaysMatch struct {
				UDID string `json:"appium:udid"`
			} `json:"alwaysMatch"`
		} `json:"capabilities"`
	}
	_ = json.Unmarshal(body, &asked)
	udid := asked.Capabilities.AlwaysMatch.UDID
	if d.lost {
		return appiumRefusal(req, "session not created", prompt.MobileLocalDevicesLostText()), "", nil
	}
	d.retry(ctx)
	switch free, known := d.free(ctx, udid); {
	case !known:
		return appiumRefusal(req, "session not created", prompt.MobileLocalSessionsUnknownText()), "", nil
	case !free:
		return appiumRefusal(req, "session not created", "the device is already in use"), "", nil
	}
	body, err := withoutApp(body)
	if err != nil {
		return nil, "", err
	}
	status, raw, err := d.appium(ctx, http.MethodPost, "/session", body)
	if err != nil {
		return nil, "", err
	}
	var doc struct {
		Value struct {
			SessionID string `json:"sessionId"`
		} `json:"value"`
		SessionID string `json:"sessionId"`
	}
	if status >= 400 || json.Unmarshal(raw, &doc) != nil {
		return answer(req, status, raw), "", nil
	}
	id := doc.Value.SessionID
	if id == "" {
		id = doc.SessionID
	}
	if _, ok := sessionInPath("/session/" + id); !ok {
		return answer(req, status, raw), "", nil
	}
	d.change(func(k *driveState) { k.Sessions = append(k.Sessions, driveSession{ID: id, UDID: udid}) })
	if d.shared(ctx, id, udid) {
		d.end(id)
		return appiumRefusal(req, "session not created", prompt.MobileLocalDeviceSharedText()), "", nil
	}
	return answer(req, status, raw), id, nil
}

// free says whether nobody has a session on the device. One that does not say
// which device it is on may be on this one; unknown is a hub that lists none.
func (d *drive) free(ctx context.Context, udid string) (free, known bool) {
	status, raw, err := d.appium(ctx, http.MethodGet, "/sessions", nil)
	var doc struct {
		Value []struct {
			ID           string         `json:"id"`
			Capabilities map[string]any `json:"capabilities"`
		} `json:"value"`
	}
	if err != nil || status >= 300 || json.Unmarshal(raw, &doc) != nil || doc.Value == nil {
		return false, false
	}
	d.mu.Lock()
	own := slices.Clone(d.kept.Sessions)
	d.mu.Unlock()
	for _, s := range doc.Value {
		if i := slices.IndexFunc(own, func(o driveSession) bool { return o.ID == s.ID }); i >= 0 {
			// Its own on another device; one it could not end holds this one.
			if !strings.EqualFold(own[i].UDID, udid) {
				continue
			}
			return false, true
		}
		if on := mobile.SessionUDID(s.Capabilities); on == "" || strings.EqualFold(on, udid) {
			return false, true
		}
	}
	return true, true
}

func (d *drive) key(udid string) string {
	if k := d.keys[udid]; k != "" {
		return k
	}
	return udid
}

// withoutApp opens no app with the session: what is there already is looked at
// before anything is opened or installed.
func withoutApp(body json.RawMessage) (json.RawMessage, error) {
	var doc struct {
		Capabilities struct {
			AlwaysMatch map[string]any `json:"alwaysMatch"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	delete(doc.Capabilities.AlwaysMatch, "appium:bundleId")
	delete(doc.Capabilities.AlwaysMatch, "appium:appPackage")
	return json.Marshal(doc)
}

// installed says whether an app is on the session's device.
func (d *drive) installed(ctx context.Context, id, app string) (there, known bool) {
	status, raw, err := d.appium(ctx, http.MethodPost, "/session/"+id+"/appium/device/app_installed",
		map[string]string{"appId": app, "bundleId": app})
	var doc struct {
		Value *bool `json:"value"`
	}
	if err != nil || status >= 300 || json.Unmarshal(raw, &doc) != nil || doc.Value == nil {
		return false, false
	}
	return *doc.Value, true
}

// used notes whose app is about to be installed or opened on the session's
// device.
func (d *drive) used(ctx context.Context, id, app string) {
	company := openerOf(ctx).company
	d.change(func(k *driveState) {
		i := slices.IndexFunc(k.Sessions, func(s driveSession) bool { return s.ID == id })
		if i < 0 || app == "" {
			return
		}
		if k.Apps == nil {
			k.Apps = map[string][]usedApp{}
		}
		key := d.key(k.Sessions[i].UDID)
		if a := (usedApp{Company: company, App: app}); !slices.Contains(k.Apps[key], a) {
			k.Apps[key] = append(k.Apps[key], a)
		}
	})
}

// shared says whether an app of another company's run is on the device, or may
// be. One that is not there any more is forgotten.
func (d *drive) shared(ctx context.Context, id, udid string) bool {
	company := openerOf(ctx).company
	d.mu.Lock()
	// Under its address too: a record may be from before it had a name.
	keys := slices.Compact([]string{d.key(udid), udid})
	used := map[string][]usedApp{}
	for _, key := range keys {
		used[key] = slices.Clone(d.kept.Apps[key])
	}
	d.mu.Unlock()
	for _, key := range keys {
		for _, a := range used[key] {
			if a.Company == company {
				continue
			}
			if there, known := d.installed(ctx, id, a.App); there || !known {
				return true
			}
			d.change(func(k *driveState) {
				k.Apps[key] = slices.DeleteFunc(k.Apps[key], func(o usedApp) bool { return o == a })
			})
		}
	}
	return false
}

// end ends a session; one whose end is not confirmed is tried again later.
func (d *drive) end(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), releaseWait)
	defer cancel()
	d.endWithin(ctx, id)
}

func (d *drive) endWithin(ctx context.Context, id string) {
	status, raw, err := d.appium(ctx, http.MethodDelete, "/session/"+id, nil)
	d.settled(id, err == nil && ended(status, raw))
}

func (d *drive) settled(id string, over bool) {
	d.change(func(k *driveState) {
		for i := range k.Sessions {
			if k.Sessions[i].ID == id {
				k.Sessions[i].Ending = true
			}
		}
		if over {
			k.Sessions = slices.DeleteFunc(k.Sessions, func(s driveSession) bool { return s.ID == id })
		}
	})
}

func (d *drive) ending() []driveSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(d.kept.Sessions), func(s driveSession) bool { return !s.Ending })
}

// retry ends what could not be ended before.
func (d *drive) retry(ctx context.Context) {
	for _, s := range d.ending() {
		if _, ok := sessionInPath("/session/" + s.ID); !ok {
			d.settled(s.ID, true)
		} else if ctx.Err() == nil {
			d.endWithin(ctx, s.ID)
		}
	}
}

// gone forgets the sessions of devices that are no longer there, and takes in
// the names of those that are.
func (d *drive) gone(kinds func(udid string) bool, there map[string]string) {
	d.change(func(k *driveState) {
		for udid, key := range there {
			if key != "" {
				d.keys[udid] = key
			}
		}
		k.Sessions = slices.DeleteFunc(k.Sessions, func(s driveSession) bool {
			_, on := there[s.UDID]
			return s.Ending && !on && kinds(s.UDID)
		})
	})
}

func (d *drive) change(apply func(*driveState)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	before, _ := json.Marshal(d.kept)
	apply(&d.kept)
	after, err := json.Marshal(d.kept)
	if err == nil && bytes.Equal(before, after) {
		return
	}
	if d.lost {
		return
	}
	if err == nil {
		// Never half a file: one that cannot be read takes no device.
		if err = os.WriteFile(d.file+".tmp", after, 0o600); err == nil {
			err = os.Rename(d.file+".tmp", d.file)
		}
	}
	if err != nil {
		log.Warn().Err(err).Msg("what this computer has open on its devices could not be kept")
	}
}
