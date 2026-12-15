package protocol

import (
	"encoding/json"
	"reflect"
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
