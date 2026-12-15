package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPrintRoundTrip(t *testing.T) {
	in := []byte(`{"type":"print","id":"a1","kind":"raw","printer":{"role":"receipt"},"data":"G0A="}`)
	env, err := Decode(in)
	if err != nil {
		t.Fatal(err)
	}
	if env.Type != "print" {
		t.Fatalf("type = %q", env.Type)
	}
	var p Print
	if err := json.Unmarshal(env.Raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Type != "print" || p.ID != "a1" || p.Kind != KindRaw || p.Printer.Role != "receipt" {
		t.Fatalf("bad print: %+v", p)
	}
	var s string
	if err := json.Unmarshal(p.Data, &s); err != nil || s != "G0A=" {
		t.Fatalf("data = %q, err %v", s, err)
	}

	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var p2 Print
	if err := json.Unmarshal(out, &p2); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, p2) {
		t.Fatalf("round trip differs:\n%+v\n%+v", p, p2)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, in := range []string{`not json`, `{"id":"x"}`, `[]`} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("Decode(%q) should fail", in)
		}
	}
}

func TestTargetExactlyOne(t *testing.T) {
	if err := (Target{}).Validate(); err == nil {
		t.Error("empty target should error")
	}
	if err := (Target{Role: "x", Name: "y"}).Validate(); err == nil {
		t.Error("both set should error")
	}
	if err := (Target{Role: "receipt"}).Validate(); err != nil {
		t.Errorf("role only: %v", err)
	}
	if err := (Target{Name: "EPSON"}).Validate(); err != nil {
		t.Errorf("name only: %v", err)
	}
}

func TestTargetRoles(t *testing.T) {
	for _, r := range []string{"receipt", "kitchen", "label", "document"} {
		if err := (Target{Role: r}).Validate(); err != nil {
			t.Errorf("role %q: %v", r, err)
		}
	}
	for _, r := range []string{"report", "Receipt", "bar"} {
		if err := (Target{Role: r}).Validate(); err == nil {
			t.Errorf("role %q accepted", r)
		}
	}
}

func TestOptionsValidate(t *testing.T) {
	good := []Options{
		{},
		{Copies: 100},
		{Orientation: "portrait"},
		{Orientation: "landscape"},
		{PaperMM: [2]int{10, 1000}},
		{PaperMM: [2]int{210, 0}},
		{MarginMM: 50},
	}
	for _, o := range good {
		if err := o.Validate(); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
	bad := []Options{
		{Copies: 101},
		{Copies: -1},
		{Orientation: "sideways"},
		{PaperMM: [2]int{9, 100}},
		{PaperMM: [2]int{100, 1001}},
		{PaperMM: [2]int{-5, 100}},
		{MarginMM: 50.5},
		{MarginMM: -1},
	}
	for _, o := range bad {
		if err := o.Validate(); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
}

func TestValidateHTML(t *testing.T) {
	const origin = "https://shop.example"
	big := strings.Repeat("x", MaxHTMLBytes+1)
	bigOK := strings.Repeat("x", MaxHTMLBytes)
	tests := []struct {
		name, data string
		wantErr    bool
	}{
		{"both", `{"html":"<p>","url":"https://shop.example/r"}`, true},
		{"neither", `{}`, true},
		{"empty strings", `{"html":"","url":""}`, true},
		{"not an object", `"x"`, true},
		{"html too big", `{"html":"` + big + `"}`, true},
		{"html at limit", `{"html":"` + bigOK + `"}`, false},
		{"file url", `{"url":"file:///c:/x"}`, true},
		{"other origin", `{"url":"https://other.example/x"}`, true},
		{"other scheme", `{"url":"http://shop.example/x"}`, true},
		{"relative url", `{"url":"/r/1"}`, true},
		{"ok url", `{"url":"https://shop.example/r/1"}`, false},
		{"ok url normalised", `{"url":"HTTPS://Shop.Example:443/r"}`, false},
		{"ok html", `{"html":"<p>x</p>"}`, false},
	}
	for _, tc := range tests {
		err := ValidateHTML(origin, json.RawMessage(tc.data))
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestNormalizeOrigin(t *testing.T) {
	got, err := NormalizeOrigin(" HTTPS://Shop.Example:443/a?b ")
	if err != nil || got != "https://shop.example" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := NormalizeOrigin("shop.example"); err == nil {
		t.Fatal("want error")
	}
}
