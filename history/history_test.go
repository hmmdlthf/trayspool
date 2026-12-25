package history

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/hmmdlthf/trayspool/protocol"
)

const origin = "https://kitchen.example"

func status(id, state, errText string) protocol.JobStatus {
	return protocol.JobStatus{Type: protocol.TypeJobStatus, ID: id, State: state, Error: errText}
}

func openLog(t *testing.T, path string, max int) *Log {
	t.Helper()
	l, err := Open(path, max)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return l
}

func record(t *testing.T, l *Log, s protocol.JobStatus) {
	t.Helper()
	if err := l.Record(origin, s); err != nil {
		t.Fatalf("Record(%+v): %v", s, err)
	}
}

func TestRecordKeepsLatestState(t *testing.T) {
	l := openLog(t, filepath.Join(t.TempDir(), "history.json"), 500)
	record(t, l, status("j1", "queued", ""))
	record(t, l, status("j1", "printing", ""))
	record(t, l, status("j1", "failed", "offline"))

	got := l.List(10)
	if len(got) != 1 {
		t.Fatalf("want one entry for the job, got %d: %+v", len(got), got)
	}
	if got[0].State != "failed" || got[0].Error != "offline" {
		t.Fatalf("want state failed with error offline, got %+v", got[0])
	}
	if got[0].Origin != origin || got[0].ID != "j1" {
		t.Fatalf("wrong origin or id: %+v", got[0])
	}
}

func TestSameIDFromOtherOriginIsSeparate(t *testing.T) {
	l := openLog(t, filepath.Join(t.TempDir(), "history.json"), 500)
	if err := l.Record("https://a.example", status("j1", "done", "")); err != nil {
		t.Fatal(err)
	}
	if err := l.Record("https://b.example", status("j1", "done", "")); err != nil {
		t.Fatal(err)
	}
	if got := l.List(10); len(got) != 2 {
		t.Fatalf("want two entries, got %d: %+v", len(got), got)
	}
}

func TestCapDropsOldest(t *testing.T) {
	l := openLog(t, filepath.Join(t.TempDir(), "history.json"), 500)
	for i := 0; i <= 500; i++ { // 501 jobs
		record(t, l, status(fmt.Sprintf("j%d", i), "done", ""))
	}
	got := l.List(1000)
	if len(got) != 500 {
		t.Fatalf("want 500 entries, got %d", len(got))
	}
	if got[0].ID != "j500" {
		t.Fatalf("newest should be j500, got %s", got[0].ID)
	}
	if got[len(got)-1].ID != "j1" {
		t.Fatalf("oldest kept should be j1, got %s", got[len(got)-1].ID)
	}
	for _, e := range got {
		if e.ID == "j0" {
			t.Fatal("the oldest job j0 should have been dropped")
		}
	}
}

func TestPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	l := openLog(t, path, 500)
	record(t, l, status("j1", "done", ""))
	record(t, l, status("j2", "failed", "paper out"))
	want := l.List(10)

	reopened := openLog(t, path, 500)
	got := reopened.List(10)
	if len(got) != len(want) {
		t.Fatalf("want %d entries after reopen, got %d", len(want), len(got))
	}
	for i := range want {
		if got[i].Origin != want[i].Origin || got[i].ID != want[i].ID ||
			got[i].State != want[i].State || got[i].Error != want[i].Error ||
			!got[i].At.Equal(want[i].At) {
			t.Fatalf("entry %d changed on reopen: got %+v want %+v", i, got[i], want[i])
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix modes; the file sits in the user's own %LOCALAPPDATA%.
	if perm := info.Mode().Perm(); perm != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("file mode %v, want 0600", perm)
	}
}

func TestCorruptFileSetAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Open(path, 500)
	if err != nil {
		t.Fatalf("Open on a corrupt file should not fail: %v", err)
	}
	if got := l.List(10); len(got) != 0 {
		t.Fatalf("log should start empty, got %+v", got)
	}
	bad, err := os.ReadFile(path + ".bad")
	if err != nil {
		t.Fatalf("corrupt file was not set aside: %v", err)
	}
	if string(bad) != "{not json" {
		t.Fatalf("set-aside file has wrong content: %q", bad)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("corrupt file should be gone from its own path, stat err = %v", err)
	}
	record(t, l, status("j1", "done", ""))
	if got := l.List(10); len(got) != 1 {
		t.Fatalf("log should work after set-aside, got %+v", got)
	}
}

func TestListNewestFirst(t *testing.T) {
	l := openLog(t, filepath.Join(t.TempDir(), "history.json"), 500)
	record(t, l, status("j1", "queued", ""))
	record(t, l, status("j2", "queued", ""))
	record(t, l, status("j3", "queued", ""))
	record(t, l, status("j1", "done", "")) // an update moves j1 to newest

	got := l.List(10)
	wantIDs := []string{"j1", "j3", "j2"}
	if len(got) != len(wantIDs) {
		t.Fatalf("want %d entries, got %d", len(wantIDs), len(got))
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Fatalf("position %d: want %s, got %s", i, id, got[i].ID)
		}
	}
	if limited := l.List(2); len(limited) != 2 || limited[0].ID != "j1" || limited[1].ID != "j3" {
		t.Fatalf("List(2) = %+v", limited)
	}
}

func TestClearEmptiesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	l := openLog(t, path, 500)
	record(t, l, status("j1", "done", ""))
	if err := l.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if got := l.List(10); len(got) != 0 {
		t.Fatalf("log not empty after Clear: %+v", got)
	}
	if got := openLog(t, path, 500).List(10); len(got) != 0 {
		t.Fatalf("cleared log reopened with entries: %+v", got)
	}
}
