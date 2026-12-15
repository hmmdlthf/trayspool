// Command trayspool-release makes the update signing key and signs latest.json.
//
//	trayspool-release keygen <dir>
//	    writes <dir>/update-key.private (mode 0600, never overwritten) and prints the public key
//	    in base64, for the build's -X github.com/hmmdlthf/trayspool/update.PublicKeyBase64.
//	trayspool-release manifest -key <file> -version X.Y.Z -url https://… -zip <file> [-out latest.json]
//	    signs the zip's SHA-256, version and URL with the key and writes the manifest.
//
// The private key stays with the owner: keep it off the build machine and out of git.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hmmdlthf/trayspool/update"
)

const keyFileName = "update-key.private"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `usage:
  trayspool-release keygen <dir>
  trayspool-release manifest -key <file> -version X.Y.Z -url https://… -zip <file> [-out latest.json]`

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "keygen":
		if len(args) != 2 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		err = keygen(args[1], stdout)
	case "manifest":
		err = manifest(args[1:], stderr)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "trayspool-release:", err)
		return 1
	}
	return 0
}

// keygen writes a new private key to dir/update-key.private and prints the public key. It never
// replaces an existing key file.
func keygen(dir string, stdout io.Writer) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, keyFileName)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("writing the key: %w", err)
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	_, err = fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(pub))
	return err
}

// readKey reads a key file that keygen wrote.
func readKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the key file is not a key that keygen wrote")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func manifest(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyPath := fs.String("key", "", "the private key file from keygen")
	version := fs.String("version", "", "the version, X.Y.Z")
	url := fs.String("url", "", "the zip's https URL")
	zipPath := fs.String("zip", "", "the zip file")
	out := fs.String("out", "latest.json", "where to write the manifest")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *keyPath == "" || *version == "" || *url == "" || *zipPath == "" || fs.NArg() != 0 {
		return errors.New("manifest needs -key, -version, -url and -zip")
	}
	priv, err := readKey(*keyPath)
	if err != nil {
		return err
	}
	sum, err := fileSHA256(*zipPath)
	if err != nil {
		return err
	}
	m, err := update.SignManifest(priv, *version, *url, sum)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(*out, append(b, '\n'), 0o644)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
