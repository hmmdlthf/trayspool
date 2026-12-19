package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAutoStart struct {
	mu sync.Mutex
	on bool
}

func (a *fakeAutoStart) Enabled() (bool, error) { a.mu.Lock(); defer a.mu.Unlock(); return a.on, nil }
func (a *fakeAutoStart) Set(on bool) error      { a.mu.Lock(); defer a.mu.Unlock(); a.on = on; return nil }

type fakeUpdates struct {
	mu               sync.Mutex
	st               UpdateStatus
	checked, applied int
}

func (u *fakeUpdates) Status() UpdateStatus { u.mu.Lock(); defer u.mu.Unlock(); return u.st }
func (u *fakeUpdates) set(st UpdateStatus)  { u.mu.Lock(); u.st = st; u.mu.Unlock() }
func (u *fakeUpdates) Check(context.Context) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checked++
	return nil
}
func (u *fakeUpdates) Apply() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.applied++
	return errors.New("nothing to apply")
}

func TestCallMethods(t *testing.T) {
	auto := &fakeAutoStart{}
	upd := &fakeUpdates{st: UpdateStatus{State: "idle", Version: "1.0.0"}}
	h, _, sp := startHost(t, func(c *Config) {
		c.AutoStart = auto
		c.Updates = upd
		c.Drivers = func() (map[string]string, error) {
			return map[string]string{"Kitchen": "Generic POS-58", "Office": "HP LaserJet PCL"}, nil
		}
	})

	tests := []struct {
		method string
		params any
		check  func(t *testing.T, res json.RawMessage)
	}{
		{"status", nil, func(t *testing.T, res json.RawMessage) {
			var s statusResult
			json.Unmarshal(res, &s)
			if s.Version != "test" || len(s.Addrs) != 1 || s.Secure || s.StartError != "" {
				t.Fatalf("status = %s", res)
			}
		}},
		{"setReceipt", map[string]any{"name": "Kitchen", "rollMM": 58}, nil},
		{"setRole", map[string]any{"role": "receipt", "printer": "Kitchen"}, nil},
		{"printers", nil, func(t *testing.T, res json.RawMessage) {
			var ps []printerResult
			json.Unmarshal(res, &ps)
			byName := map[string]printerResult{}
			for _, p := range ps {
				byName[p.Name] = p
			}
			k := byName["Kitchen"]
			if len(ps) != 3 || !k.Receipt || k.RollMM != 58 || k.Driver != "Generic POS-58" ||
				!k.SuggestReceipt || k.SuggestRollMM != 58 || len(k.Roles) != 1 || k.Roles[0] != "receipt" {
				t.Fatalf("printers = %s", res)
			}
			o := byName["Office"]
			if o.Receipt || o.SuggestReceipt || o.SuggestRollMM != 80 || o.Roles == nil {
				t.Fatalf("office = %+v", o)
			}
			if e := byName["EPSON TM-T20II Receipt"]; !e.SuggestReceipt || e.Driver != "" {
				t.Fatalf("epson = %+v", e)
			}
		}},
		{"roles", nil, func(t *testing.T, res json.RawMessage) {
			if string(res) != `{"document":"","kitchen":"","label":"","receipt":"Kitchen"}` {
				t.Fatalf("roles = %s", res)
			}
		}},
		{"setRole", map[string]any{"role": "receipt", "printer": ""}, nil},
		{"roles", nil, func(t *testing.T, res json.RawMessage) {
			if !strings.Contains(string(res), `"receipt":""`) {
				t.Fatalf("roles after unset = %s", res)
			}
		}},
		{"unsetReceipt", map[string]any{"name": "Kitchen"}, nil},
		{"printers", nil, func(t *testing.T, res json.RawMessage) {
			if strings.Contains(string(res), `"receipt":true`) {
				t.Fatalf("printers after unsetReceipt = %s", res)
			}
		}},
		{"setSite", map[string]any{"origin": shopOrigin, "decision": "allowed"}, nil},
		{"sites", nil, func(t *testing.T, res json.RawMessage) {
			var sites []map[string]any
			json.Unmarshal(res, &sites)
			if len(sites) != 1 || sites[0]["origin"] != shopOrigin || sites[0]["decision"] != "allowed" {
				t.Fatalf("sites = %s", res)
			}
			for _, k := range []string{"decidedAt", "lastUsedAt"} {
				if _, ok := sites[0][k]; !ok {
					t.Fatalf("site has no %s: %s", k, res)
				}
			}
		}},
		{"removeSite", map[string]any{"origin": shopOrigin}, nil},
		{"sites", nil, func(t *testing.T, res json.RawMessage) {
			if string(res) != "[]" {
				t.Fatalf("sites after remove = %s", res)
			}
		}},
		{"history", map[string]any{"limit": 5}, func(t *testing.T, res json.RawMessage) {
			if string(res) != "[]" {
				t.Fatalf("history = %s", res)
			}
		}},
		{"clearHistory", nil, nil},
		{"testPrint", map[string]any{"printer": "Office"}, func(t *testing.T, res json.RawMessage) {
			if n := len(sp.Calls()); n != 1 {
				t.Fatalf("test print made %d spooler calls", n)
			}
		}},
		{"previewReceipt", map[string]any{"rollMM": 58}, func(t *testing.T, res json.RawMessage) {
			var p struct{ PNG string }
			json.Unmarshal(res, &p)
			b, err := base64.StdEncoding.DecodeString(p.PNG)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(b))
			if err != nil || img.Bounds().Dx() == 0 {
				t.Fatalf("preview is not a PNG: %v", err)
			}
		}},
		{"autostart", nil, func(t *testing.T, res json.RawMessage) {
			if string(res) != "false" {
				t.Fatalf("autostart = %s", res)
			}
		}},
		{"setAutostart", map[string]any{"on": true}, nil},
		{"autostart", nil, func(t *testing.T, res json.RawMessage) {
			if string(res) != "true" {
				t.Fatalf("autostart after set = %s", res)
			}
		}},
		{"update", nil, func(t *testing.T, res json.RawMessage) {
			var u UpdateStatus
			json.Unmarshal(res, &u)
			if u.State != "idle" || u.Version != "1.0.0" {
				t.Fatalf("update = %s", res)
			}
		}},
		{"checkUpdate", nil, func(t *testing.T, res json.RawMessage) {
			upd.mu.Lock()
			defer upd.mu.Unlock()
			if upd.checked != 1 {
				t.Fatal("Check was not called")
			}
		}},
		{"retryStart", nil, func(t *testing.T, res json.RawMessage) {
			if s := hostStatus(t, h); len(s.Addrs) != 1 || s.StartError != "" {
				t.Fatalf("status after retryStart while running = %+v", s)
			}
		}},
	}
	for _, tc := range tests {
		res := call(t, h, tc.method, tc.params)
		if tc.check != nil {
			tc.check(t, res)
		}
	}

	if _, e := callRaw(t, h, "applyUpdate", nil); e != "nothing to apply" {
		t.Fatalf("applyUpdate error = %q", e)
	}
	for _, tc := range []struct {
		req, want string
	}{
		{`{"method":"nope"}`, "unknown method"},
		{`not json`, ""},
		{`{"method":"setReceipt","params":{"name":"Kitchen","rollMM":70}}`, ""},
		{`{"method":"setRole","params":{"role":"chef","printer":"Kitchen"}}`, ""},
		{`{"method":"setSite","params":{"origin":"` + shopOrigin + `","decision":"maybe"}}`, ""},
		{`{"method":"testPrint","params":{"printer":"Nowhere"}}`, ""},
	} {
		var ans struct {
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error"`
		}
		json.Unmarshal(h.Call([]byte(tc.req)), &ans)
		if ans.Error == "" || (tc.want != "" && ans.Error != tc.want) {
			t.Errorf("%s: error = %q, want %q", tc.req, ans.Error, tc.want)
		}
	}
}

func TestCallsWithoutAutoStartOrUpdates(t *testing.T) {
	h, _, _ := newHost(t, nil)
	if got := string(call(t, h, "autostart", nil)); got != "false" {
		t.Fatalf("autostart = %s", got)
	}
	if _, e := callRaw(t, h, "setAutostart", map[string]any{"on": true}); e == "" {
		t.Fatal("setAutostart without AutoStart succeeded")
	}
	var u UpdateStatus
	json.Unmarshal(call(t, h, "update", nil), &u)
	if u.State != "off" {
		t.Fatalf("update = %+v", u)
	}
	for _, m := range []string{"checkUpdate", "applyUpdate"} {
		if _, e := callRaw(t, h, m, nil); e == "" {
			t.Fatalf("%s without Updates succeeded", m)
		}
	}
}

func TestUpdateEventOnChange(t *testing.T) {
	old := updatePollInterval
	updatePollInterval = 10 * time.Millisecond
	t.Cleanup(func() { updatePollInterval = old })
	upd := &fakeUpdates{st: UpdateStatus{State: "idle"}}
	_, rec, _ := newHost(t, func(c *Config) { c.Updates = upd })
	upd.set(UpdateStatus{State: "downloading", Version: "1.1.0"})
	e := rec.next(t, "update")
	st := e["status"].(map[string]any)
	if st["state"] != "downloading" || st["version"] != "1.1.0" {
		t.Fatalf("update event = %v", e)
	}
	time.Sleep(50 * time.Millisecond)
	if n := rec.count("update"); n != 1 {
		t.Fatalf("%d update events for one change", n)
	}
}

// blockingUpdates' Check waits until its context ends.
type blockingUpdates struct {
	fakeUpdates
	started chan struct{}
	ended   chan error
}

func (u *blockingUpdates) Check(ctx context.Context) error {
	u.fakeUpdates.Check(ctx)
	u.started <- struct{}{}
	<-ctx.Done()
	u.ended <- ctx.Err()
	return ctx.Err()
}

func TestStopCancelsCheckUpdate(t *testing.T) {
	upd := &blockingUpdates{
		fakeUpdates: fakeUpdates{st: UpdateStatus{State: "idle"}},
		started:     make(chan struct{}, 1),
		ended:       make(chan error, 1),
	}
	h, _, _ := newHost(t, func(c *Config) { c.Updates = upd })
	go h.Call([]byte(`{"method":"checkUpdate"}`))
	<-upd.started
	stopped := make(chan struct{})
	go func() { h.Stop(); close(stopped) }()
	select {
	case err := <-upd.ended:
		if err == nil {
			t.Fatal("Check ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not cancel the update check")
	}
	<-stopped
}

func TestUpdateSchedule(t *testing.T) {
	oldFirst, oldEvery := updateFirstCheck, updateEvery
	updateFirstCheck, updateEvery = 20*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { updateFirstCheck, updateEvery = oldFirst, oldEvery })

	upd := &fakeUpdates{st: UpdateStatus{State: "idle"}}
	h, _, _ := newHost(t, func(c *Config) { c.Updates = upd })
	checks := func() int { upd.mu.Lock(); defer upd.mu.Unlock(); return upd.checked }
	deadline := time.Now().Add(5 * time.Second)
	for checks() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := checks(); n < 2 {
		t.Fatalf("%d scheduled checks", n)
	}
	h.Stop()
	n := checks()
	time.Sleep(100 * time.Millisecond)
	if checks() != n {
		t.Fatal("checks went on after Stop")
	}
}

func TestNoScheduledCheckWhileOff(t *testing.T) {
	oldFirst, oldEvery := updateFirstCheck, updateEvery
	updateFirstCheck, updateEvery = time.Millisecond, time.Millisecond
	t.Cleanup(func() { updateFirstCheck, updateEvery = oldFirst, oldEvery })

	upd := &fakeUpdates{st: UpdateStatus{State: "off"}}
	newHost(t, func(c *Config) { c.Updates = upd })
	time.Sleep(50 * time.Millisecond)
	upd.mu.Lock()
	defer upd.mu.Unlock()
	if upd.checked != 0 {
		t.Fatalf("%d checks while updates are off", upd.checked)
	}
}
