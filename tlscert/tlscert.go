// Package tlscert makes the local certificate for wss://127.0.0.1: a self-signed leaf, never a CA.
// The private key stays in the directory it was made in.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // Windows shows SHA-1 thumbprints; this is an identifier, not security.
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	certFile = "cert.pem"
	keyFile  = "key.pem"
	cerFile  = "cert.cer"

	validFor    = 5 // years
	renewWithin = 30 * 24 * time.Hour
)

// Info describes the certificate in a directory.
type Info struct {
	Thumbprint string // SHA-1, upper-case hex, as Windows shows it
	NotAfter   time.Time
	Created    bool // Make wrote a new certificate
}

// Make writes cert.pem, key.pem (0600) and cert.cer (DER, for Import-Certificate) into dir. It
// keeps an existing certificate unless NeedsNew says it must be replaced.
func Make(dir string, now time.Time) (Info, error) {
	if !NeedsNew(dir, now) {
		info, err := Load(dir)
		if err != nil {
			return Info{}, err
		}
		return info, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Info{}, fmt.Errorf("can't create the certificate folder: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Info{}, fmt.Errorf("can't make a key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return Info{}, fmt.Errorf("can't make a serial number: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "TraySpool local (127.0.0.1)"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(validFor, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return Info{}, fmt.Errorf("can't sign the certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return Info{}, err
	}
	// Remove first so the 0600 mode applies even if an old key file exists.
	_ = os.Remove(filepath.Join(dir, keyFile))
	if err := os.WriteFile(filepath.Join(dir, keyFile), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return Info{}, fmt.Errorf("can't write the key: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, certFile), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return Info{}, fmt.Errorf("can't write the certificate: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, cerFile), der, 0o644); err != nil {
		return Info{}, fmt.Errorf("can't write the certificate: %w", err)
	}
	info, err := Load(dir)
	info.Created = true
	return info, err
}

// Load reads the certificate in dir.
func Load(dir string) (Info, error) {
	c, err := readCert(dir)
	if err != nil {
		return Info{}, err
	}
	sum := sha1.Sum(c.Raw) //nolint:gosec
	return Info{Thumbprint: strings.ToUpper(hex.EncodeToString(sum[:])), NotAfter: c.NotAfter}, nil
}

// NeedsNew is true when the files are missing, unreadable or expire within 30 days.
func NeedsNew(dir string, now time.Time) bool {
	c, err := readCert(dir)
	if err != nil {
		return true
	}
	if _, err := tls.LoadX509KeyPair(filepath.Join(dir, certFile), filepath.Join(dir, keyFile)); err != nil {
		return true
	}
	return now.Add(renewWithin).After(c.NotAfter)
}

func readCert(dir string) (*x509.Certificate, error) {
	data, err := os.ReadFile(filepath.Join(dir, certFile))
	if err != nil {
		return nil, fmt.Errorf("can't read the certificate: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("%s is not a certificate", filepath.Join(dir, certFile))
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("can't read the certificate: %w", err)
	}
	return c, nil
}
