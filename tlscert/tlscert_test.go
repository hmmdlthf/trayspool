package tlscert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hmmdlthf/trayspool"
	"github.com/hmmdlthf/trayspool/job"
)

var now = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

func parsePEM(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("no PEM block in cert.pem")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMakeCertificate(t *testing.T) {
	dir := t.TempDir()
	info, err := Make(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Created {
		t.Error("Created should be true for a new certificate")
	}
	c := parsePEM(t, filepath.Join(dir, "cert.pem"))
	if c.IsCA || !c.BasicConstraintsValid {
		t.Errorf("IsCA=%v BasicConstraintsValid=%v", c.IsCA, c.BasicConstraintsValid)
	}
	if c.Subject.CommonName != "TraySpool local (127.0.0.1)" {
		t.Errorf("CN %q", c.Subject.CommonName)
	}
	if len(c.IPAddresses) != 1 || !c.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("IP SANs %v", c.IPAddresses)
	}
	if len(c.DNSNames) != 1 || c.DNSNames[0] != "localhost" {
		t.Errorf("DNS SANs %v", c.DNSNames)
	}
	pub, ok := c.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Errorf("public key is %T, want ECDSA P-256", c.PublicKey)
	}
	if !c.NotBefore.Equal(now.Add(-time.Hour)) || !c.NotAfter.Equal(now.AddDate(5, 0, 0)) {
		t.Errorf("validity %v to %v", c.NotBefore, c.NotAfter)
	}
	if c.KeyUsage != x509.KeyUsageDigitalSignature || len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("key usage %v / %v", c.KeyUsage, c.ExtKeyUsage)
	}
	if c.SerialNumber.BitLen() > 128 || c.SerialNumber.Sign() <= 0 {
		t.Errorf("serial %v", c.SerialNumber)
	}
	sum := sha1.Sum(c.Raw)
	if want := strings.ToUpper(fmt.Sprintf("%x", sum)); info.Thumbprint != want {
		t.Errorf("thumbprint %s, want %s", info.Thumbprint, want)
	}
	if !info.NotAfter.Equal(c.NotAfter) {
		t.Errorf("Info.NotAfter %v", info.NotAfter)
	}
	der, err := os.ReadFile(filepath.Join(dir, "cert.cer"))
	if err != nil || string(der) != string(c.Raw) {
		t.Errorf("cert.cer is not the DER of cert.pem (err %v)", err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dir, "key.pem"))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("key mode %v, want 0600", st.Mode().Perm())
		}
	}
}

func TestMakeKeepsGoodCertificate(t *testing.T) {
	dir := t.TempDir()
	first, err := Make(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Make(dir, now.AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if second.Created || second.Thumbprint != first.Thumbprint {
		t.Errorf("good certificate was replaced: %+v then %+v", first, second)
	}
	loaded, err := Load(dir)
	if err != nil || loaded.Thumbprint != first.Thumbprint || loaded.Created {
		t.Errorf("Load = %+v, %v", loaded, err)
	}
}

func TestNeedsNew(t *testing.T) {
	dir := t.TempDir()
	if !NeedsNew(dir, now) {
		t.Error("missing files should need a new certificate")
	}
	if _, err := Make(dir, now); err != nil {
		t.Fatal(err)
	}
	if NeedsNew(dir, now) {
		t.Error("fresh certificate should not need a new one")
	}
	expiry := now.AddDate(5, 0, 0)
	if !NeedsNew(dir, expiry.AddDate(0, 0, -29)) {
		t.Error("29 days left should need a new certificate")
	}
	if NeedsNew(dir, expiry.AddDate(0, 0, -31)) {
		t.Error("31 days left should not need a new certificate")
	}
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !NeedsNew(dir, now) {
		t.Error("unreadable certificate should need a new one")
	}
	info, err := Make(dir, now)
	if err != nil || !info.Created {
		t.Errorf("Make over junk = %+v, %v", info, err)
	}
}

func TestCertificateServesWSS(t *testing.T) {
	dir := t.TempDir()
	if _, err := Make(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, err := trayspool.New(trayspool.Config{
		DataDir: t.TempDir(), Spooler: &job.FakeSpooler{},
		CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem"),
		PlainAddr: "127.0.0.1:0", TLSAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	var addrs []string
	for i := 0; i < 200 && len(addrs) < 2; i++ {
		time.Sleep(25 * time.Millisecond)
		addrs = b.Addrs()
	}
	if len(addrs) != 2 {
		t.Fatalf("bridge bound %v", addrs)
	}
	tlsAddr := addrs[1]
	_, port, _ := net.SplitHostPort(tlsAddr)

	pool := x509.NewCertPool()
	pool.AddCert(parsePEM(t, filepath.Join(dir, "cert.pem")))
	for _, host := range []string{"127.0.0.1", "localhost"} {
		d := websocket.Dialer{
			TLSClientConfig:  &tls.Config{RootCAs: pool, ServerName: host},
			HandshakeTimeout: 5 * time.Second,
			NetDial: func(network, _ string) (net.Conn, error) {
				return net.Dial(network, "127.0.0.1:"+port)
			},
		}
		_, resp, err := d.Dial("wss://"+host+":"+port, http.Header{"Origin": {"https://unknown.example"}})
		// The handshake completed; the unknown origin is then refused with 403.
		if resp == nil {
			t.Errorf("%s: TLS handshake failed: %v", host, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", host, resp.StatusCode)
		}
	}
}
