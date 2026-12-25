package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard) // the updater logs details the tests provoke on purpose
	os.Exit(m.Run())
}

const running = "1.0.0"

// fixture is an install root with version 1.0.0 running, and an update server.
type fixture struct {
	root     string
	pub      ed25519.PublicKey
	priv     ed25519.PrivateKey
	srv      *httptest.Server
	manifest []byte           // served at /latest.json
	zip      []byte           // served at /app.zip
	zipHits  atomic.Int32     // requests for /app.zip
	zipServe http.HandlerFunc // when set, serves /app.zip instead
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{root: t.TempDir()}
	var err error
	f.pub, f.priv, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.root, "app-"+running, "trayspool.exe"), "old exe")
	writeFile(t, filepath.Join(f.root, "current"), "app-"+running)
	writeFile(t, filepath.Join(f.root, LauncherName), "launcher")
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			w.Write(f.manifest)
		case "/app.zip":
			f.zipHits.Add(1)
			if f.zipServe != nil {
				f.zipServe(w, r)
				return
			}
			w.Write(f.zip)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// publish serves zipBytes as version, with a manifest signed by the fixture's key.
func (f *fixture) publish(t *testing.T, version string, zipBytes []byte) {
	t.Helper()
	f.zip = zipBytes
	f.manifest = signManifest(t, f.priv, version, f.srv.URL+"/app.zip", zipBytes)
}

func signManifest(t *testing.T, priv ed25519.PrivateKey, version, url string, zipBytes []byte) []byte {
	t.Helper()
	sum := sha256.Sum256(zipBytes)
	m := Manifest{Version: version, URL: url, SHA256: hex.EncodeToString(sum[:])}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, SignedMessage(m.Version, m.URL, m.SHA256)))
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fixture) updater(t *testing.T) *Updater {
	t.Helper()
	return New(Config{
		Root:        f.root,
		Current:     filepath.Join(f.root, "app-"+running, "trayspool.exe"),
		ManifestURL: f.srv.URL + "/latest.json",
		PublicKey:   f.pub,
		Client:      f.srv.Client(),
	})
}

type zipEntry struct {
	name, body string
	mode       fs.FileMode
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, e.body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func goodZip(t *testing.T) []byte {
	return makeZip(t,
		zipEntry{name: "trayspool.exe", body: "new exe"},
		zipEntry{name: "data/flutter_assets/a.txt", body: "asset"},
		zipEntry{name: "trayspool_core.dll", body: "core"},
	)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assertUntouched checks that a failed check left current alone and installed nothing.
func (f *fixture) assertUntouched(t *testing.T, version string) {
	t.Helper()
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
		t.Errorf("current = %q", got)
	}
	if got := readFile(t, filepath.Join(f.root, "app-"+running, "trayspool.exe")); got != "old exe" {
		t.Errorf("running version's exe = %q", got)
	}
	for _, p := range []string{"app-" + version, "app-" + version + ".tmp", filepath.Join("download", version+".zip")} {
		if _, err := os.Lstat(filepath.Join(f.root, p)); err == nil {
			t.Errorf("%s exists after a failed check", p)
		}
	}
}

func TestCheckDownloadsAndVerifies(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	u := f.updater(t)
	if st := u.Status(); st.State != "idle" {
		t.Fatalf("status before = %+v", st)
	}

	if err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := u.Status()
	if st.State != "ready" || st.Version != "1.1.0" || st.Error != "" || st.CheckedAt.IsZero() {
		t.Fatalf("status = %+v", st)
	}
	if got := readFile(t, filepath.Join(f.root, "app-1.1.0", "trayspool.exe")); got != "new exe" {
		t.Errorf("new exe = %q", got)
	}
	if got := readFile(t, filepath.Join(f.root, "app-1.1.0", "data", "flutter_assets", "a.txt")); got != "asset" {
		t.Errorf("asset = %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.root, "app-1.1.0.tmp")); err == nil {
		t.Error("the .tmp folder is left behind")
	}
	if _, err := os.Stat(filepath.Join(f.root, "download", "1.1.0.zip")); err == nil {
		t.Error("the installed zip is left behind")
	}
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
		t.Errorf("Check changed current to %q", got)
	}

	// The same version again: nothing new to fetch, still ready.
	hits := f.zipHits.Load()
	if err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.zipHits.Load() != hits || u.Status().State != "ready" {
		t.Fatalf("second check: %d zip requests, status %+v", f.zipHits.Load()-hits, u.Status())
	}
}

// The release zip holds the whole distribution; only app-<version>/ is installed.
func TestCheckInstallsAppFolderOfReleaseZip(t *testing.T) {
	for _, prefix := range []string{"app-1.1.0/", "TraySpool-1.1.0/app-1.1.0/"} {
		t.Run(prefix, func(t *testing.T) {
			f := newFixture(t)
			top := strings.TrimSuffix(prefix, "app-1.1.0/")
			f.publish(t, "1.1.0", makeZip(t,
				zipEntry{name: top + "install.ps1", body: "install"},
				zipEntry{name: top + LauncherName, body: "launcher"},
				zipEntry{name: prefix + "trayspool.exe", body: "new exe"},
				zipEntry{name: prefix + "data/a.txt", body: "asset"},
			))
			u := f.updater(t)
			if err := u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, filepath.Join(f.root, "app-1.1.0", "trayspool.exe")); got != "new exe" {
				t.Errorf("new exe = %q", got)
			}
			if _, err := os.Stat(filepath.Join(f.root, "app-1.1.0", "install.ps1")); err == nil {
				t.Error("files outside app-1.1.0/ were installed")
			}
		})
	}
}

func TestBadSignature(t *testing.T) {
	f := newFixture(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	z := goodZip(t)

	cases := map[string][]byte{
		"other key": signManifest(t, other, "1.1.0", f.srv.URL+"/app.zip", z),
		"version changed after signing": bytes.Replace(
			signManifest(t, f.priv, "1.1.0", f.srv.URL+"/app.zip", z), []byte(`"1.1.0"`), []byte(`"1.2.0"`), 1),
		"url changed after signing": bytes.Replace(
			signManifest(t, f.priv, "1.1.0", f.srv.URL+"/app.zip", z), []byte(`/app.zip`), []byte(`/evil.zip`), 1),
		"no signature": []byte(`{"version":"1.1.0","url":"` + f.srv.URL + `/app.zip","sha256":"00","signature":""}`),
		"not json":     []byte(`hello`),
	}
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			f.zip, f.manifest = z, manifest
			u := f.updater(t)
			if err := u.Check(context.Background()); err == nil {
				t.Fatal("Check succeeded")
			}
			if st := u.Status(); st.State != "error" || st.Error == "" {
				t.Fatalf("status = %+v", st)
			}
			f.assertUntouched(t, "1.1.0")
			f.assertUntouched(t, "1.2.0")
		})
	}
	if n := f.zipHits.Load(); n != 0 {
		t.Fatalf("%d downloads after a bad manifest", n)
	}
}

func TestBadSHA(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	f.zip = makeZip(t, zipEntry{name: "trayspool.exe", body: "tampered"}) // served, not the signed one
	u := f.updater(t)
	if err := u.Check(context.Background()); err == nil {
		t.Fatal("Check succeeded")
	}
	if st := u.Status(); st.State != "error" || st.Error != "the download is damaged" {
		t.Fatalf("status = %+v", st)
	}
	f.assertUntouched(t, "1.1.0")
}

func TestZipSlip(t *testing.T) {
	bad := map[string]zipEntry{
		"dot dot":        {name: "../evil.exe", body: "x"},
		"inner dot dot":  {name: "data/../../evil.exe", body: "x"},
		"absolute":       {name: "/tmp/evil.exe", body: "x"},
		"drive letter":   {name: "C:/evil.exe", body: "x"},
		"backslash":      {name: `..\evil.exe`, body: "x"},
		"stream":         {name: "trayspool.exe:evil", body: "x"},
		"symlink":        {name: "data/link", body: "../../../etc/passwd", mode: fs.ModeSymlink | 0o777},
		"empty segment":  {name: "data//x", body: "x"},
		"device":         {name: "data/dev", body: "x", mode: fs.ModeDevice | 0o644},
		"dot dot folder": {name: "../", body: ""},
		"device name":    {name: "data/nul.txt", body: "x"},
		"trailing dot":   {name: "data/x.", body: "x"},
	}
	for name, e := range bad {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.publish(t, "1.1.0", makeZip(t, zipEntry{name: "trayspool.exe", body: "new exe"}, e))
			u := f.updater(t)
			if err := u.Check(context.Background()); err == nil {
				t.Fatal("Check succeeded")
			}
			if st := u.Status(); st.State != "error" || st.Error != "the update holds a file with an unsafe name" {
				t.Fatalf("status = %+v", st)
			}
			f.assertUntouched(t, "1.1.0")
			if _, err := os.Lstat(filepath.Join(filepath.Dir(f.root), "evil.exe")); err == nil {
				t.Fatal("a file was written outside the root")
			}
		})
	}
}

func TestZipTooBig(t *testing.T) {
	t.Run("extracted", func(t *testing.T) {
		old := maxExtract
		maxExtract = 1000
		t.Cleanup(func() { maxExtract = old })
		f := newFixture(t)
		// Compresses well, so the download is small but the files are not.
		f.publish(t, "1.1.0", makeZip(t,
			zipEntry{name: "trayspool.exe", body: "new exe"},
			zipEntry{name: "big.bin", body: strings.Repeat("a", 2000)},
		))
		u := f.updater(t)
		if err := u.Check(context.Background()); err == nil {
			t.Fatal("Check succeeded")
		}
		f.assertUntouched(t, "1.1.0")
	})
	t.Run("download", func(t *testing.T) {
		old := maxDownload
		maxDownload = 100
		t.Cleanup(func() { maxDownload = old })
		f := newFixture(t)
		f.publish(t, "1.1.0", goodZip(t))
		u := f.updater(t)
		if err := u.Check(context.Background()); err == nil {
			t.Fatal("Check succeeded")
		}
		f.assertUntouched(t, "1.1.0")
	})
	t.Run("download without a length", func(t *testing.T) {
		old := maxDownload
		maxDownload = 100
		t.Cleanup(func() { maxDownload = old })
		f := newFixture(t)
		f.publish(t, "1.1.0", goodZip(t))
		f.zipServe = func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush() // chunked: no Content-Length
			w.Write(f.zip)
		}
		u := f.updater(t)
		if err := u.Check(context.Background()); err == nil {
			t.Fatal("Check succeeded")
		}
		f.assertUntouched(t, "1.1.0")
	})
	t.Run("manifest", func(t *testing.T) {
		f := newFixture(t)
		f.publish(t, "1.1.0", goodZip(t))
		f.manifest = append(f.manifest, bytes.Repeat([]byte(" "), maxManifest)...)
		u := f.updater(t)
		if err := u.Check(context.Background()); err == nil {
			t.Fatal("Check succeeded")
		}
		f.assertUntouched(t, "1.1.0")
	})
}

func TestInterruptedDownload(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	f.zipServe = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		w.Write(f.zip[:len(f.zip)/2])
		// Returning short of Content-Length closes the connection mid-body.
	}
	u := f.updater(t)
	if err := u.Check(context.Background()); err == nil {
		t.Fatal("Check succeeded")
	}
	if st := u.Status(); st.State != "error" || st.Error != "the download did not finish" {
		t.Fatalf("status = %+v", st)
	}
	f.assertUntouched(t, "1.1.0")
}

func TestNotNewer(t *testing.T) {
	for _, v := range []string{"1.0.0", "0.9.9", "0.10.0"} {
		t.Run(v, func(t *testing.T) {
			f := newFixture(t)
			f.publish(t, v, goodZip(t))
			u := f.updater(t)
			if err := u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if st := u.Status(); st.State != "idle" || st.CheckedAt.IsZero() {
				t.Fatalf("status = %+v", st)
			}
			if n := f.zipHits.Load(); n != 0 {
				t.Fatalf("%d downloads of an older version", n)
			}
			if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
				t.Fatalf("current = %q", got)
			}
		})
	}
}

func TestNewerComparesNumerically(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		newer bool
	}{
		{"1.10.0", "1.9.0", true},
		{"2.0.0", "1.99.99", true},
		{"1.0.1", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.1", false},
	} {
		if got := newer(c.a, c.b); got != c.newer {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestBadManifestValues(t *testing.T) {
	f := newFixture(t)
	z := goodZip(t)
	for name, m := range map[string][]byte{
		"plain http url":  signManifest(t, f.priv, "1.1.0", "http://example.invalid/app.zip", z),
		"version in path": signManifest(t, f.priv, `1.1.0\..\..\x`, f.srv.URL+"/app.zip", z),
		"not semver":      signManifest(t, f.priv, "1.1", f.srv.URL+"/app.zip", z),
	} {
		t.Run(name, func(t *testing.T) {
			f.zip, f.manifest = z, m
			u := f.updater(t)
			if err := u.Check(context.Background()); err == nil {
				t.Fatal("Check succeeded")
			}
			f.assertUntouched(t, "1.1.0")
		})
	}
	if n := f.zipHits.Load(); n != 0 {
		t.Fatalf("%d downloads", n)
	}
}

func TestOffWithoutKey(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	exe := filepath.Join(f.root, "app-"+running, "trayspool.exe")
	for name, c := range map[string]Config{
		"no key":          {Root: f.root, Current: exe, ManifestURL: f.srv.URL + "/latest.json"},
		"no root":         {Current: exe, ManifestURL: f.srv.URL + "/latest.json", PublicKey: f.pub},
		"exe outside":     {Root: f.root, Current: filepath.Join(t.TempDir(), "app-1.0.0", "trayspool.exe"), ManifestURL: f.srv.URL + "/latest.json", PublicKey: f.pub},
		"exe not in app-": {Root: f.root, Current: filepath.Join(f.root, "build", "trayspool.exe"), ManifestURL: f.srv.URL + "/latest.json", PublicKey: f.pub},
		"no manifest url": {Root: f.root, Current: exe, PublicKey: f.pub},
		"http manifest":   {Root: f.root, Current: exe, ManifestURL: "http://example.invalid/latest.json", PublicKey: f.pub},
	} {
		t.Run(name, func(t *testing.T) {
			c.Client = f.srv.Client()
			u := New(c)
			if st := u.Status(); st.State != "off" {
				t.Fatalf("status = %+v", st)
			}
			if err := u.Check(context.Background()); err == nil {
				t.Fatal("Check succeeded while off")
			}
			if err := u.Apply(); err == nil {
				t.Fatal("Apply succeeded while off")
			}
			if st := u.Status(); st.State != "off" {
				t.Fatalf("status after Check = %+v", st)
			}
		})
	}
	if n := f.zipHits.Load(); n != 0 {
		t.Fatalf("%d downloads while off", n)
	}
}

func TestCheckStopsWhenCancelled(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.zipServe = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		w.Write([]byte("PK"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}
	u := f.updater(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- u.Check(ctx) }()
	for f.zipHits.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled Check succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Check did not stop when cancelled")
	}
	f.assertUntouched(t, "1.1.0")
}

func TestCheckTimesOut(t *testing.T) {
	old := manifestTimeout
	manifestTimeout = 50 * time.Millisecond
	t.Cleanup(func() { manifestTimeout = old })
	f := newFixture(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	u := f.updater(t)
	start := time.Now()
	if err := u.Check(context.Background()); err == nil {
		t.Fatal("Check succeeded")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Check took %v", d)
	}
}

func TestApplyWritesCurrent(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	u := f.updater(t)
	var started []string
	u.start = func(name string, args ...string) error {
		started = append([]string{name}, args...)
		return nil
	}

	if err := u.Apply(); err == nil {
		t.Fatal("Apply succeeded with nothing ready")
	}
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
		t.Fatalf("current = %q", got)
	}

	if err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-1.1.0" {
		t.Fatalf("current = %q", got)
	}
	want := []string{filepath.Join(f.root, LauncherName), "--after-update"}
	if strings.Join(started, "|") != strings.Join(want, "|") {
		t.Fatalf("started %q, want %q", started, want)
	}
	if _, err := os.Stat(filepath.Join(f.root, "current.tmp")); err == nil {
		t.Fatal("current.tmp is left behind")
	}
}

func TestApplyRestoresCurrentWhenLaunchFails(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	u := f.updater(t)
	u.start = func(string, ...string) error { return os.ErrPermission }
	if err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(); err == nil {
		t.Fatal("Apply succeeded")
	}
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
		t.Fatalf("current = %q", got)
	}

	os.Remove(filepath.Join(f.root, LauncherName))
	u.start = func(string, ...string) error { return nil }
	if err := u.Apply(); err == nil {
		t.Fatal("Apply succeeded without the launcher")
	}
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
		t.Fatalf("current = %q", got)
	}
}

func TestInstallRefusesIncompleteFolder(t *testing.T) {
	for name, damage := range map[string]func(tmp string){
		"missing file": func(tmp string) { os.Remove(filepath.Join(tmp, "trayspool_core.dll")) },
		"wrong size": func(tmp string) {
			os.WriteFile(filepath.Join(tmp, "data", "flutter_assets", "a.txt"), []byte("as"), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			afterExtract = damage
			t.Cleanup(func() { afterExtract = nil })
			f := newFixture(t)
			f.publish(t, "1.1.0", goodZip(t))
			u := f.updater(t)
			if err := u.Check(context.Background()); err == nil {
				t.Fatal("Check succeeded")
			}
			if st := u.Status(); st.State != "error" || st.Error != "the update could not be installed" {
				t.Fatalf("status = %+v", st)
			}
			f.assertUntouched(t, "1.1.0")
		})
	}
}

func TestApplyWaitsForCheck(t *testing.T) {
	f := newFixture(t)
	f.publish(t, "1.1.0", goodZip(t))
	u := f.updater(t)
	u.start = func(string, ...string) error { return nil }
	if err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	u.checking.Lock() // a check in progress
	err := u.Apply()
	u.checking.Unlock()
	if err == nil || err.Error() != "an update is already in progress" {
		t.Fatalf("Apply during a check = %v", err)
	}
	if got := readFile(t, filepath.Join(f.root, "current")); got != "app-"+running {
		t.Fatalf("current = %q", got)
	}
	if err := u.Apply(); err != nil {
		t.Fatal(err)
	}
}
