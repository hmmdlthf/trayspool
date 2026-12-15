package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hmmdlthf/trayspool/update"
)

func TestReleaseSignVerifyRoundTrip(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := run([]string{"keygen", dir}, &out, &errb); code != 0 {
		t.Fatalf("keygen exit %d: %s", code, errb.String())
	}
	keyPath := filepath.Join(dir, "update-key.private")
	fi, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode = %v", fi.Mode().Perm())
	}
	pubB64 := strings.TrimSpace(out.String())
	pub, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("keygen printed %q", out.String())
	}
	if strings.Contains(out.String()+errb.String(), strings.TrimSpace(readKeyFile(t, keyPath))) {
		t.Fatal("keygen printed the private key")
	}

	// A second keygen never overwrites the key.
	if code := run([]string{"keygen", dir}, &out, &errb); code == 0 {
		t.Fatal("keygen overwrote an existing key")
	}

	zipPath := filepath.Join(dir, "trayspool-1.1.0-windows-x64.zip")
	os.WriteFile(zipPath, []byte("zip bytes"), 0o644)
	outPath := filepath.Join(dir, "latest.json")
	url := "https://example.com/trayspool-1.1.0-windows-x64.zip"
	out.Reset()
	errb.Reset()
	if code := run([]string{"manifest", "-key", keyPath, "-version", "1.1.0", "-url", url, "-zip", zipPath, "-out", outPath}, &out, &errb); code != 0 {
		t.Fatalf("manifest exit %d: %s", code, errb.String())
	}
	b, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	m, err := update.VerifyManifest(b, ed25519.PublicKey(pub))
	if err != nil {
		t.Fatalf("verify: %v\n%s", err, b)
	}
	sum := sha256.Sum256([]byte("zip bytes"))
	if m.Version != "1.1.0" || m.URL != url || m.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("manifest = %+v", m)
	}
	if strings.Contains(string(b), strings.TrimSpace(readKeyFile(t, keyPath))) {
		t.Fatal("the manifest holds the private key")
	}

	// Another key does not verify it.
	other, _, _ := ed25519.GenerateKey(nil)
	if _, err := update.VerifyManifest(b, other); err == nil {
		t.Fatal("verified with another key")
	}
}

func TestReleaseRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := run([]string{"keygen", dir}, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	key := filepath.Join(dir, "update-key.private")
	zipPath := filepath.Join(dir, "a.zip")
	os.WriteFile(zipPath, []byte("zip"), 0o644)
	for name, args := range map[string][]string{
		"no command":   {},
		"unknown":      {"sign"},
		"http url":     {"manifest", "-key", key, "-version", "1.1.0", "-url", "http://example.com/a.zip", "-zip", zipPath, "-out", filepath.Join(dir, "x.json")},
		"bad version":  {"manifest", "-key", key, "-version", "1.1", "-url", "https://example.com/a.zip", "-zip", zipPath, "-out", filepath.Join(dir, "x.json")},
		"missing zip":  {"manifest", "-key", key, "-version", "1.1.0", "-url", "https://example.com/a.zip", "-zip", filepath.Join(dir, "none.zip"), "-out", filepath.Join(dir, "x.json")},
		"missing key":  {"manifest", "-key", filepath.Join(dir, "none"), "-version", "1.1.0", "-url", "https://example.com/a.zip", "-zip", zipPath, "-out", filepath.Join(dir, "x.json")},
		"keygen noarg": {"keygen"},
	} {
		t.Run(name, func(t *testing.T) {
			if code := run(args, &out, &errb); code == 0 {
				t.Fatal("succeeded")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "x.json")); err == nil {
		t.Fatal("a manifest was written for bad input")
	}
}

func readKeyFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
