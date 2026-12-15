// Package update keeps TraySpool up to date without admin rights. The Updater checks a signed
// manifest, downloads a newer version into its own app-<version> folder next to the running
// one, and on Apply points the install root's current file at it and starts the launcher.
// layout.go holds what the launcher needs: which version to start, and removing the others.
package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// PublicKeyBase64 is the ed25519 key that signs update manifests, in base64. The release build
// sets it with -ldflags "-X github.com/hmmdlthf/trayspool/update.PublicKeyBase64=…"; without it
// updates are off.
var PublicKeyBase64 string

// DefaultManifestURL is where the latest manifest is published. A build may change it with
// -ldflags -X.
var DefaultManifestURL = "https://github.com/hmmdlthf/trayspool/releases/latest/download/latest.json"

// PublicKey decodes PublicKeyBase64; it is nil when the key is missing or not valid.
func PublicKey() ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(PublicKeyBase64))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}

// Limits and timeouts. Variables so the tests can lower them.
const maxManifest = 64 << 10

var (
	maxDownload     int64 = 150 << 20
	maxExtract      int64 = 400 << 20
	manifestTimeout       = 30 * time.Second
	downloadTimeout       = 15 * time.Minute
)

// Manifest is latest.json. Signature is ed25519, in base64, over SignedMessage of the other
// fields.
type Manifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// SignedMessage is the bytes a manifest's signature covers.
func SignedMessage(version, url, sha256Hex string) []byte {
	return []byte("trayspool-update\n" + version + "\n" + url + "\n" + sha256Hex)
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checkValues reports an error unless version is X.Y.Z, u an https URL and sha a lowercase
// hex SHA-256.
func checkValues(version, u, sha string) error {
	if !versionRe.MatchString(version) {
		return fmt.Errorf("version %q is not X.Y.Z", version)
	}
	if err := checkHTTPS(u); err != nil {
		return err
	}
	if !sha256Re.MatchString(sha) {
		return fmt.Errorf("sha256 %q is not 64 lowercase hex digits", sha)
	}
	return nil
}

func checkHTTPS(raw string) error {
	p, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if p.Scheme != "https" || p.Host == "" {
		return fmt.Errorf("%q is not an https URL", raw)
	}
	return nil
}

// SignManifest builds a signed manifest. It checks the values first.
func SignManifest(priv ed25519.PrivateKey, version, url, sha256Hex string) (Manifest, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return Manifest{}, errors.New("the private key is not an ed25519 key")
	}
	if err := checkValues(version, url, sha256Hex); err != nil {
		return Manifest{}, err
	}
	sig := ed25519.Sign(priv, SignedMessage(version, url, sha256Hex))
	return Manifest{Version: version, URL: url, SHA256: sha256Hex, Signature: base64.StdEncoding.EncodeToString(sig)}, nil
}

var errBadSignature = errors.New("the signature does not match")

// VerifyManifest decodes b strictly and checks its signature with pub before any of its values
// are used, then checks the values.
func VerifyManifest(b []byte, pub ed25519.PublicKey) (Manifest, error) {
	var m Manifest
	if len(b) > maxManifest {
		return m, errors.New("the manifest is too big")
	}
	if len(pub) != ed25519.PublicKeySize {
		return m, errors.New("no public key")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("manifest: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return Manifest{}, errors.New("manifest: data after the object")
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize ||
		!ed25519.Verify(pub, SignedMessage(m.Version, m.URL, m.SHA256), sig) {
		return Manifest{}, errBadSignature
	}
	if err := checkValues(m.Version, m.URL, m.SHA256); err != nil {
		return Manifest{}, fmt.Errorf("manifest: %w", err)
	}
	return m, nil
}

// Config is what the updater needs.
type Config struct {
	// Root is the install root, which holds the launcher, current and the app-* folders.
	Root string
	// Current is the path of the running executable. Updates are on only when it is
	// <Root>\app-<version>\<exe>; its folder gives the running version.
	Current string
	// ManifestURL is latest.json's https URL.
	ManifestURL string
	PublicKey   ed25519.PublicKey
	// Client fetches the manifest and the zip; nil means a default client.
	Client *http.Client
}

// Status is the updater's state: off, idle, checking, downloading, ready or error. Version is
// the version being downloaded or ready; Error says, in plain words, why the last check failed.
type Status struct {
	State     string    `json:"state"`
	Version   string    `json:"version"`
	Error     string    `json:"error"`
	CheckedAt time.Time `json:"checkedAt"`
}

// Updater implements host.Updates.
type Updater struct {
	c       Config
	client  *http.Client
	running string // the running version folder, "app-X.Y.Z"; "" when updates are off
	version string // the running version
	// start starts the launcher, detached.
	start func(name string, args ...string) error

	checking sync.Mutex // held while a check runs

	mu    sync.Mutex
	st    Status
	ready string // a downloaded version that Apply can switch to
}

// New builds the updater. Its status is off when the key, the root or an https manifest URL is
// missing, or when the running executable is not in one of the root's app-* folders.
func New(c Config) *Updater {
	u := &Updater{c: c, start: StartDetached}
	client := http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}}
	if c.Client != nil {
		client = *c.Client
	}
	// HTTPS all the way: a redirect to http:// is refused.
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("redirected to a URL that is not https")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	u.client = &client

	u.st.State = "off"
	if len(c.PublicKey) != ed25519.PublicKeySize || c.Root == "" || checkHTTPS(c.ManifestURL) != nil {
		return u
	}
	dir := filepath.Dir(filepath.Clean(c.Current))
	m := appDirRe.FindStringSubmatch(filepath.Base(dir))
	if c.Current == "" || m == nil || !samePath(filepath.Dir(dir), c.Root) {
		return u
	}
	u.running, u.version = m[0], m[1]
	u.st.State = "idle"
	return u
}

// samePath compares two cleaned paths; on Windows, ignoring case.
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (u *Updater) off() bool { return u.running == "" }

var errOff = errors.New("updates are off")

// Status is the updater's state.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

func (u *Updater) setState(state, version string) {
	u.mu.Lock()
	u.st.State, u.st.Version, u.st.Error = state, version, ""
	u.mu.Unlock()
}

// Check fetches the manifest and, when it names a newer version, downloads, verifies and
// extracts it into <Root>\app-<version>; the state is then ready. It never changes current.
// One check runs at a time; ctx stops it.
func (u *Updater) Check(ctx context.Context) error {
	if u.off() {
		return errOff
	}
	if !u.checking.TryLock() {
		return errors.New("TraySpool is already checking for updates")
	}
	defer u.checking.Unlock()

	u.setState("checking", "")
	ready, err := u.check(ctx)

	u.mu.Lock()
	defer u.mu.Unlock()
	u.st.CheckedAt = time.Now()
	if err != nil {
		log.Printf("update: %v (%v)", err, errors.Unwrap(err))
	} else if ready != "" {
		u.ready = ready
	}
	switch {
	case u.ready != "":
		// A version downloaded earlier is still ready, even if this check failed.
		u.st.State, u.st.Version, u.st.Error = "ready", u.ready, ""
	case err != nil:
		u.st.State, u.st.Version, u.st.Error = "error", "", err.Error()
	default:
		u.st.State, u.st.Version, u.st.Error = "idle", "", ""
	}
	return err
}

// userError is an error whose text is plain enough for Settings; err is the detail for the log.
type userError struct {
	text string
	err  error
}

func (e *userError) Error() string { return e.text }
func (e *userError) Unwrap() error { return e.err }

func fail(text string, err error) error {
	if errors.Is(err, context.Canceled) {
		text = "the update check was stopped"
	} else if errors.Is(err, context.DeadlineExceeded) {
		text = "the update server took too long to answer"
	}
	return &userError{text: text, err: err}
}

// check does one check. It returns the version now ready, or "" when there is nothing newer.
func (u *Updater) check(ctx context.Context) (string, error) {
	m, err := u.fetchManifest(ctx)
	if err != nil {
		return "", err
	}
	u.mu.Lock()
	ready := u.ready
	u.mu.Unlock()
	if !newer(m.Version, u.version) {
		return "", nil // never a downgrade
	}
	if ready != "" && !newer(m.Version, ready) {
		return ready, nil
	}
	if "app-"+m.Version == u.running {
		return "", fail("the update would replace the running version", errors.New(m.Version))
	}

	u.setState("downloading", m.Version)
	zipPath, err := u.download(ctx, m)
	if err != nil {
		return "", err
	}
	err = u.install(ctx, zipPath, m.Version)
	// The zip is not needed once installed, nor after a failed install.
	os.Remove(zipPath)
	if err != nil {
		return "", err
	}
	return m.Version, nil
}

func (u *Updater) fetchManifest(ctx context.Context) (Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, manifestTimeout)
	defer cancel()
	const unreachable = "the update server could not be reached"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.c.ManifestURL, nil)
	if err != nil {
		return Manifest{}, fail(unreachable, err)
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return Manifest{}, fail(unreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Manifest{}, fail(unreachable, fmt.Errorf("manifest: %s", resp.Status))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	if err != nil {
		return Manifest{}, fail(unreachable, err)
	}
	if len(b) > maxManifest {
		return Manifest{}, fail("the update information is too big", errors.New("manifest over 64 KiB"))
	}
	m, err := VerifyManifest(b, u.c.PublicKey)
	if errors.Is(err, errBadSignature) {
		return Manifest{}, fail("the update is not signed by TraySpool", err)
	}
	if err != nil {
		return Manifest{}, fail("the update information is not valid", err)
	}
	return m, nil
}

// download saves m's zip as <Root>\download\<version>.zip and checks its SHA-256. On any
// failure the file is removed.
func (u *Updater) download(ctx context.Context, m Manifest) (_ string, err error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	const cutOff = "the download did not finish"
	tooBig := fail("the update is too big", fmt.Errorf("zip over %d bytes", maxDownload))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return "", fail(cutOff, err)
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return "", fail("the update server could not be reached", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fail(cutOff, fmt.Errorf("zip: %s", resp.Status))
	}
	if resp.ContentLength > maxDownload {
		return "", tooBig
	}

	dir := filepath.Join(u.c.Root, downloadDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fail("the update could not be saved", err)
	}
	path := filepath.Join(dir, m.Version+".zip")
	f, err := os.Create(path)
	if err != nil {
		return "", fail("the update could not be saved", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fail("the update could not be saved", cerr)
		}
		if err != nil {
			os.Remove(path)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return "", fail(cutOff, err)
	}
	if n > maxDownload {
		return "", tooBig
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != m.SHA256 {
		return "", fail("the download is damaged", fmt.Errorf("sha256 %s, want %s", got, m.SHA256))
	}
	return path, nil
}

// afterExtract, when set, runs on the .tmp folder once every file is written (tests).
var afterExtract func(tmp string)

// install extracts the app folder of the zip at zipPath into <Root>\app-<version>.tmp, checks
// that every file is there with its size, then renames it to app-<version>. ctx stops it
// between files.
func (u *Updater) install(ctx context.Context, zipPath, version string) error {
	const saveFailed = "the update could not be saved"
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fail("the download is damaged", err)
	}
	defer zr.Close()
	prefix, err := appPrefix(zr.File, version)
	if err != nil {
		return err
	}

	name := "app-" + version
	tmp := filepath.Join(u.c.Root, name+".tmp")
	if err := os.RemoveAll(tmp); err != nil {
		return fail(saveFailed, err)
	}
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return fail(saveFailed, err)
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(tmp)
		}
	}()

	var total int64
	var written []*zip.File
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return fail(saveFailed, err)
		}
		rel, ok := strings.CutPrefix(f.Name, prefix)
		if !ok || rel == "" {
			continue
		}
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if f.Mode().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return fail(saveFailed, err)
			}
			continue
		}
		n, err := extractFile(f, dst, maxExtract-total)
		total += n
		if total > maxExtract {
			return fail("the update is too big", fmt.Errorf("files over %d bytes", maxExtract))
		}
		if err != nil {
			return fail("the update could not be saved", err)
		}
		written = append(written, f)
	}
	if !isFile(filepath.Join(tmp, AppExeName)) {
		return fail("the update is missing "+AppExeName, errors.New("no "+AppExeName))
	}
	if afterExtract != nil {
		afterExtract(tmp)
	}
	// Only a complete folder may become a version: every file, with its size.
	for _, f := range written {
		rel := strings.TrimPrefix(f.Name, prefix)
		fi, err := os.Lstat(filepath.Join(tmp, filepath.FromSlash(rel)))
		if err != nil || !fi.Mode().IsRegular() || uint64(fi.Size()) != f.UncompressedSize64 {
			return fail("the update could not be installed", fmt.Errorf("%s is missing or the wrong size: %v", rel, err))
		}
	}

	final := filepath.Join(u.c.Root, name)
	if name == u.running {
		return fail("the update would replace the running version", errors.New(name))
	}
	if err := os.RemoveAll(final); err != nil {
		return fail(saveFailed, err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return fail(saveFailed, err)
	}
	done = true
	return nil
}

// extractFile writes f to the new file dst, reading at most limit+1 bytes. It returns how many
// bytes it wrote.
func extractFile(f *zip.File, dst string, limit int64) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(rc, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return n, err
}

// appPrefix checks every entry's name and type, and returns the folder in the zip that holds
// the app: the zip's top, app-<version>/, or <one folder>/app-<version>/.
func appPrefix(files []*zip.File, version string) (string, error) {
	var declared uint64
	names := map[string]bool{}
	for _, f := range files {
		if err := safeEntry(f); err != nil {
			return "", fail("the update holds a file with an unsafe name", err)
		}
		declared += f.UncompressedSize64
		names[f.Name] = true
	}
	if declared > uint64(maxExtract) {
		return "", fail("the update is too big", fmt.Errorf("files declare %d bytes", declared))
	}
	app := "app-" + version + "/"
	candidates := []string{"", app}
	for name := range names {
		if before, ok := strings.CutSuffix(name, "/"+app+AppExeName); ok && !strings.Contains(before, "/") {
			candidates = append(candidates, before+"/"+app)
		}
	}
	for _, p := range candidates {
		if names[p+AppExeName] {
			return p, nil
		}
	}
	return "", fail("the update is missing "+AppExeName, errors.New("no "+AppExeName+" in the zip"))
}

// windowsDevices are names Windows opens as devices, whatever the folder or extension.
var windowsDevices = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// safeEntry refuses names that could land outside the folder (absolute, drive letters, "..",
// backslashes, empty parts), Windows streams and device names, parts Windows would rename
// (a trailing dot or space), control characters, and anything that is not a plain file or
// folder, such as a link.
func safeEntry(f *zip.File) error {
	name := f.Name
	bad := func(why string) error { return fmt.Errorf("zip entry %q: %s", name, why) }
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, `\:`) {
		return bad("absolute, drive or backslash path")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return bad("control character")
		}
	}
	for _, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return bad("empty, . or .. part")
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return bad("part ends in a dot or space")
		}
		base, _, _ := strings.Cut(strings.ToUpper(seg), ".")
		if windowsDevices[base] {
			return bad("Windows device name")
		}
	}
	mode := f.Mode()
	if mode&fs.ModeSymlink != 0 {
		return bad("link")
	}
	if !mode.IsRegular() && !mode.IsDir() {
		return bad("not a file or folder")
	}
	if mode.IsDir() != strings.HasSuffix(name, "/") {
		return bad("folder flag and name disagree")
	}
	return nil
}

// Apply switches current to the ready version and starts the launcher with --after-update,
// detached. The caller then quits. If the launcher can't be started, current is put back.
func (u *Updater) Apply() error {
	if u.off() {
		return errOff
	}
	// Not while a check is downloading or installing.
	if !u.checking.TryLock() {
		return errors.New("an update is already in progress")
	}
	defer u.checking.Unlock()
	u.mu.Lock()
	ready := u.ready
	u.mu.Unlock()
	if ready == "" {
		return errors.New("no update is ready")
	}
	name := "app-" + ready
	if !isFile(AppExe(u.c.Root, name)) {
		u.mu.Lock()
		u.ready = ""
		u.st.State, u.st.Version, u.st.Error = "idle", "", ""
		u.mu.Unlock()
		return errors.New("the downloaded update is gone; check for updates again")
	}
	launcher := filepath.Join(u.c.Root, LauncherName)
	if !isFile(launcher) {
		return errors.New("the TraySpool launcher is missing; install TraySpool again")
	}

	currentPath := filepath.Join(u.c.Root, currentFile)
	old, readErr := os.ReadFile(currentPath)
	if err := writeAtomic(currentPath, []byte(name)); err != nil {
		return fmt.Errorf("the update could not be switched on: %w", err)
	}
	if err := u.start(launcher, "--after-update"); err != nil {
		if readErr == nil {
			writeAtomic(currentPath, old)
		} else {
			os.Remove(currentPath)
		}
		return fmt.Errorf("TraySpool could not restart: %w", err)
	}
	return nil
}

// writeAtomic replaces path with b through a temporary file and a rename.
func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// StartDetached starts the program name with args, in its own folder, and lets it run on after
// this process exits.
func StartDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = filepath.Dir(name)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
