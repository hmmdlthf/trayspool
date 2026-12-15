package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/hmmdlthf/trayspool/autostart"
	"github.com/hmmdlthf/trayspool/host"
	"github.com/hmmdlthf/trayspool/update"
)

// TS_Start's return codes.
const (
	startOK        = 0
	startAlready   = 1
	startBadConfig = 2
)

// startConfig is TS_Start's config JSON. InstallRoot, PlainAddr and TLSAddr are optional.
type startConfig struct {
	DataDir     string `json:"dataDir"`
	TLSDir      string `json:"tlsDir"`
	Version     string `json:"version"`
	InstallRoot string `json:"installRoot"`
	PlainAddr   string `json:"plainAddr"`
	TLSAddr     string `json:"tlsAddr"`
}

// parseConfig decodes TS_Start's config JSON. It returns startOK, or startBadConfig and why.
func parseConfig(b []byte) (startConfig, int, error) {
	var c startConfig
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, startBadConfig, fmt.Errorf("config: %w", err)
	}
	if c.DataDir == "" {
		return c, startBadConfig, errors.New("config: dataDir is required")
	}
	for _, a := range []string{c.PlainAddr, c.TLSAddr} {
		if a == "" {
			continue
		}
		if err := checkLoopback(a); err != nil {
			return c, startBadConfig, err
		}
	}
	return c, startOK, nil
}

// checkLoopback reports an error unless addr is host:port with host a loopback IP address.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("config: address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("config: address %q is not a loopback IP address", addr)
	}
	return nil
}

// autoStartExe is the program started at sign-in: the launcher in installRoot when it is there,
// otherwise self, the running executable.
func autoStartExe(installRoot, self string) string {
	if installRoot != "" {
		launcher := filepath.Join(installRoot, update.LauncherName)
		if _, err := os.Stat(launcher); err == nil {
			return launcher
		}
	}
	return self
}

// newUpdater is the updater for the install root, with the key and manifest URL built in. It is
// off unless self, the running executable, is in one of installRoot's app-* folders.
func newUpdater(installRoot, self string) *update.Updater {
	return update.New(update.Config{
		Root:        installRoot,
		Current:     self,
		ManifestURL: update.DefaultManifestURL,
		PublicKey:   update.PublicKey(),
	})
}

// newHost builds the host for c: the platform's spooler, start at sign-in through the launcher,
// updates, and emit for the events. It does not start the bridge.
func newHost(c startConfig, emit func([]byte)) (*host.Host, error) {
	spooler, drivers, err := newSpooler(c.DataDir)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		self = ""
	}
	return host.New(host.Config{
		DataDir:   c.DataDir,
		TLSDir:    c.TLSDir,
		Version:   c.Version,
		PlainAddr: c.PlainAddr,
		TLSAddr:   c.TLSAddr,
		Spooler:   spooler,
		Drivers:   drivers,
		Emit:      emit,
		AutoStart: autostart.Adapter{Exe: autoStartExe(c.InstallRoot, self)},
		Updates:   newUpdater(c.InstallRoot, self),
	})
}

// notRunningAnswer is TS_Call's answer while no host runs: why the last TS_Start failed, when
// it did (startErr), otherwise that the core has not started.
func notRunningAnswer(startErr string) []byte {
	msg := "TraySpool has not started"
	if startErr != "" {
		msg = "TraySpool could not start: " + startErr
	}
	b, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{msg})
	return b
}
