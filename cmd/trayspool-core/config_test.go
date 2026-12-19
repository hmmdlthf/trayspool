package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/hmmdlthf/trayspool/update"
)

func TestParseConfig(t *testing.T) {
	cases := []struct {
		name string
		json string
		code int
	}{
		{"ok", `{"dataDir":"/d","tlsDir":"/t","version":"1.0.0"}`, startOK},
		{"all fields", `{"dataDir":"/d","tlsDir":"/t","version":"1.0.0","installRoot":"/r",` +
			`"plainAddr":"127.0.0.1:0","tlsAddr":"[::1]:0"}`, startOK},
		{"missing dataDir", `{"tlsDir":"/t","version":"1.0.0"}`, startBadConfig},
		{"not json", `{`, startBadConfig},
		{"unknown field", `{"dataDir":"/d","dataDri":"/x"}`, startBadConfig},
		{"non-loopback plainAddr", `{"dataDir":"/d","plainAddr":"0.0.0.0:17890"}`, startBadConfig},
		{"name as plainAddr", `{"dataDir":"/d","plainAddr":"localhost:17890"}`, startBadConfig},
		{"non-loopback tlsAddr", `{"dataDir":"/d","tlsAddr":"192.168.1.5:17891"}`, startBadConfig},
		{"no port", `{"dataDir":"/d","plainAddr":"127.0.0.1"}`, startBadConfig},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, code, err := parseConfig([]byte(c.json))
			if code != c.code {
				t.Fatalf("code = %d (err %v), want %d", code, err, c.code)
			}
			if (err != nil) != (code != startOK) {
				t.Fatalf("err = %v with code %d", err, code)
			}
		})
	}
}

func TestParseConfigFields(t *testing.T) {
	c, _, err := parseConfig([]byte(`{"dataDir":"/d","tlsDir":"/t","version":"1.2.3","installRoot":"/r",` +
		`"plainAddr":"127.0.0.1:1","tlsAddr":"127.0.0.1:2"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := startConfig{DataDir: "/d", TLSDir: "/t", Version: "1.2.3", InstallRoot: "/r",
		PlainAddr: "127.0.0.1:1", TLSAddr: "127.0.0.1:2"}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
}

func TestAutoStartExe(t *testing.T) {
	root := t.TempDir()
	self := "/opt/trayspool/trayspool"
	if got := autoStartExe(root, self); got != self {
		t.Fatalf("no launcher: got %q, want %q", got, self)
	}
	if got := autoStartExe("", self); got != self {
		t.Fatalf("no install root: got %q, want %q", got, self)
	}
	launcher := filepath.Join(root, update.LauncherName)
	if err := os.WriteFile(launcher, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := autoStartExe(root, self); got != launcher {
		t.Fatalf("with launcher: got %q, want %q", got, launcher)
	}
}

func TestUpdaterIsOffOutsideAnInstall(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "app-1.0.0", "trayspool.exe")
	for name, c := range map[string]struct{ root, self string }{
		"no install root":      {"", exe},
		"exe outside app-*":    {root, "/opt/trayspool/trayspool"},
		"no key in this build": {root, exe},
	} {
		if st := newUpdater(c.root, c.self).Status(); st.State != "off" {
			t.Errorf("%s: status = %+v", name, st)
		}
	}
}

func TestNewHostDevMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the dev mode exists off Windows only")
	}
	h, err := newHost(startConfig{DataDir: t.TempDir(), Version: "9.9.9", PlainAddr: "127.0.0.1:0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	var status struct {
		Result struct {
			Version string   `json:"version"`
			Addrs   []string `json:"addrs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(h.Call([]byte(`{"method":"status"}`)), &status); err != nil {
		t.Fatal(err)
	}
	if status.Result.Version != "9.9.9" || len(status.Result.Addrs) != 1 {
		t.Fatalf("status = %+v", status.Result)
	}
	var upd struct {
		Result struct {
			State string `json:"state"`
		} `json:"result"`
	}
	if err := json.Unmarshal(h.Call([]byte(`{"method":"update"}`)), &upd); err != nil || upd.Result.State != "off" {
		t.Fatalf("update = %+v, %v", upd.Result, err)
	}
	var printers struct {
		Result []struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := json.Unmarshal(h.Call([]byte(`{"method":"printers"}`)), &printers); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range printers.Result {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"Office", "Receipt"}) {
		t.Fatalf("printers = %v", names)
	}
}

func TestNotRunningAnswer(t *testing.T) {
	if got := string(notRunningAnswer("")); got != `{"error":"TraySpool has not started"}` {
		t.Fatalf("no start error: %s", got)
	}
	var a struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(notRunningAnswer(`load winspool.drv: "x" not found`), &a); err != nil {
		t.Fatal(err)
	}
	if want := `TraySpool could not start: load winspool.drv: "x" not found`; a.Error != want {
		t.Fatalf("error = %q, want %q", a.Error, want)
	}
}
