package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestCertCLI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	var out, errb bytes.Buffer

	if code := run([]string{"make", dir}, &out, &errb); code != 0 {
		t.Fatalf("make exit %d: %s", code, errb.String())
	}
	var made struct {
		Thumbprint string
		NotAfter   string
		Created    bool
	}
	if err := json.Unmarshal(out.Bytes(), &made); err != nil {
		t.Fatalf("make output %q: %v", out.String(), err)
	}
	if made.Thumbprint == "" || !made.Created {
		t.Errorf("make = %+v", made)
	}

	out.Reset()
	if code := run([]string{"show", dir}, &out, &errb); code != 0 {
		t.Fatalf("show exit %d: %s", code, errb.String())
	}
	var shown struct {
		Thumbprint string
		Created    bool
	}
	if err := json.Unmarshal(out.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	if shown.Thumbprint != made.Thumbprint || shown.Created {
		t.Errorf("show = %+v, make = %+v", shown, made)
	}

	out.Reset()
	if code := run([]string{"make", dir}, &out, &errb); code != 0 {
		t.Fatal("second make failed")
	}
	if strings.Contains(out.String(), `"Created":true`) {
		t.Errorf("second make replaced the certificate: %s", out.String())
	}

	// Errors exit 1 with a plain message and print nothing on stdout.
	for _, args := range [][]string{
		{"show", filepath.Join(t.TempDir(), "missing")},
		{"make"},
		{"bogus", dir},
		nil,
	} {
		out.Reset()
		errb.Reset()
		if code := run(args, &out, &errb); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
		if out.Len() != 0 || errb.Len() == 0 {
			t.Errorf("%v: stdout %q stderr %q", args, out.String(), errb.String())
		}
	}
}
