package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStorePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSite("https://shop.example.com", Allowed); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRolePrinter("receipt", "EPSON TM-T20"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReceipt(ReceiptPrinter{Name: "EPSON TM-T20", RollMM: 80}); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	site := s2.Site("https://shop.example.com")
	if site.Decision != Allowed || site.DecidedAt.IsZero() {
		t.Fatalf("site = %+v", site)
	}
	if p, ok := s2.RolePrinter("receipt"); !ok || p != "EPSON TM-T20" {
		t.Fatalf("role printer = %q, %v", p, ok)
	}
	if rp, ok := s2.Receipt("EPSON TM-T20"); !ok || rp.RollMM != 80 {
		t.Fatalf("receipt = %+v, %v", rp, ok)
	}
	if err := s2.UnsetReceipt("EPSON TM-T20"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Receipt("EPSON TM-T20"); ok {
		t.Fatal("receipt printer still set")
	}
}

func TestOpenMissingFileIsEmpty(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Sites()) != 0 || s.Site("https://a.example").Decision != Unknown {
		t.Fatal("expected empty store")
	}
}

func TestOriginNormalised(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSite("HTTPS://Shop.Example.com/", Allowed); err != nil {
		t.Fatal(err)
	}
	if got := s.Site("https://shop.example.com"); got.Decision != Allowed || got.Origin != "https://shop.example.com" {
		t.Fatalf("site = %+v", got)
	}
	if err := s.SetSite("https://shop.example.com:443/pos?x=1", Blocked); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Sites()); n != 1 {
		t.Fatalf("sites = %d, want 1", n)
	}
	if err := s.SetSite("http://localhost:8080", Allowed); err != nil {
		t.Fatal(err)
	}
	if s.Site("http://LOCALHOST:8080/").Decision != Allowed {
		t.Fatal("non-default port should be kept")
	}
	if s.Site("http://localhost").Decision != Unknown {
		t.Fatal("different port is a different site")
	}
	if s.Site("http://x.example:80").Origin != "http://x.example" {
		t.Fatal("default http port not dropped")
	}
}

func TestBadOrigin(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "settings.json"))
	for _, o := range []string{"", "shop.example.com", "https://", "/path"} {
		if err := s.SetSite(o, Allowed); err == nil {
			t.Errorf("SetSite(%q) = nil error", o)
		}
		if s.Site(o).Decision != Unknown {
			t.Errorf("Site(%q) not Unknown", o)
		}
		if err := s.TouchSite(o); err == nil {
			t.Errorf("TouchSite(%q) = nil error", o)
		}
		if err := s.RemoveSite(o); err == nil {
			t.Errorf("RemoveSite(%q) = nil error", o)
		}
	}
}

func TestTouchAndRemoveSite(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "settings.json"))
	s.SetSite("https://a.example", Allowed)
	if err := s.TouchSite("https://a.example"); err != nil {
		t.Fatal(err)
	}
	if s.Site("https://a.example").LastUsedAt.IsZero() {
		t.Fatal("LastUsedAt not set")
	}
	// Touching an unknown site records nothing.
	if err := s.TouchSite("https://b.example"); err != nil {
		t.Fatal(err)
	}
	if s.Site("https://b.example").Decision != Unknown {
		t.Fatal("touch created a site")
	}
	if err := s.RemoveSite("https://a.example"); err != nil {
		t.Fatal(err)
	}
	if s.Site("https://a.example").Decision != Unknown {
		t.Fatal("site not removed")
	}
}

func TestAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	s, _ := Open(path)
	for i := 0; i < 3; i++ {
		if err := s.SetSite("https://a.example", Allowed); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "settings.json" {
		t.Fatalf("dir holds %v", entries)
	}
	info, _ := os.Stat(path)
	// Windows has no Unix modes; the file sits in the user's own %LOCALAPPDATA%.
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
}

func TestConcurrent(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "settings.json"))
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 20; j++ {
				s.SetSite("https://a.example", Allowed)
				s.Site("https://a.example")
				s.Sites()
				s.SetRolePrinter("receipt", "p")
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

func TestSetSiteRejectsOtherDecisions(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Decision{Unknown, "maybe"} {
		if err := s.SetSite("https://a.example", d); err == nil {
			t.Errorf("SetSite(%q) accepted", d)
		}
	}
	if len(s.Sites()) != 0 {
		t.Error("a site was recorded")
	}
}

func TestSetReceiptValidates(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []ReceiptPrinter{{Name: "", RollMM: 58}, {Name: "T", RollMM: 0}, {Name: "T", RollMM: 70}} {
		if err := s.SetReceipt(p); err == nil {
			t.Errorf("SetReceipt(%+v) accepted", p)
		}
	}
	for _, mm := range []int{58, 80} {
		if err := s.SetReceipt(ReceiptPrinter{Name: "T", RollMM: mm}); err != nil {
			t.Errorf("rollMM %d: %v", mm, err)
		}
	}
}

func TestUnsetRole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRolePrinter("kitchen", "K1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRolePrinter("label", "L1"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnsetRole("kitchen"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnsetRole("never-set"); err != nil {
		t.Fatalf("unsetting an unset role: %v", err)
	}
	if _, ok := s.RolePrinter("kitchen"); ok {
		t.Fatal("kitchen still set")
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := again.RolePrinter("label"); !ok || p != "L1" {
		t.Fatalf("label = %q, %v", p, ok)
	}
	if _, ok := again.RolePrinter("kitchen"); ok {
		t.Fatal("kitchen came back after reopen")
	}
}
