package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hmmdlthf/trayspool/protocol"
)

type recorder struct {
	mu sync.Mutex
	ch chan protocol.JobStatus
}

func newRecorder() *recorder { return &recorder{ch: make(chan protocol.JobStatus, 100)} }

func (r *recorder) notify(origin string, s protocol.JobStatus) { r.ch <- s }

// next waits for the next notification.
func (r *recorder) next(t *testing.T) protocol.JobStatus {
	t.Helper()
	select {
	case s := <-r.ch:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a notification")
		return protocol.JobStatus{}
	}
}

// until reads notifications until one has the wanted id and state.
func (r *recorder) until(t *testing.T, id, state string) protocol.JobStatus {
	t.Helper()
	for {
		if s := r.next(t); s.ID == id && s.State == state {
			return s
		}
	}
}

func msg(id string) protocol.Print {
	return protocol.Print{Type: protocol.TypePrint, ID: id, Kind: protocol.KindRaw}
}

func TestDuplicateIDPrintsOnce(t *testing.T) {
	rec := newRecorder()
	var mu sync.Mutex
	calls := 0
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)

	first, err := q.Submit("https://a.example", msg("1"))
	if err != nil {
		t.Fatal(err)
	}
	if first.State != protocol.StateQueued || first.Type != protocol.TypeJobStatus {
		t.Fatalf("first submit status = %+v", first)
	}
	rec.until(t, "1", protocol.StateDone)

	second, err := q.Submit("https://a.example", msg("1"))
	if err != nil {
		t.Fatal(err)
	}
	if second.State != protocol.StateDone {
		t.Fatalf("resubmit state = %q, want done", second.State)
	}
	// A third submit after the second proves nothing else was queued.
	if _, err := q.Submit("https://a.example", msg("2")); err != nil {
		t.Fatal(err)
	}
	rec.until(t, "2", protocol.StateDone)
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("runner called %d times, want 2 (ids 1 and 2)", calls)
	}
}

func TestDuplicateWhileQueuedReturnsCurrentState(t *testing.T) {
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	// Worker not started: the job stays queued.
	if _, err := q.Submit("o", msg("1")); err != nil {
		t.Fatal(err)
	}
	again, err := q.Submit("o", msg("1"))
	if err != nil {
		t.Fatal(err)
	}
	if again.State != protocol.StateQueued {
		t.Fatalf("state = %q, want queued", again.State)
	}
	if len(q.pending) != 1 {
		t.Fatalf("pending = %d, want 1", len(q.pending))
	}
}

func TestFailureDoesNotStopQueue(t *testing.T) {
	rec := newRecorder()
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error {
		if j.Msg.ID == "A" {
			return errors.New("printer offline")
		}
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit("o", msg("A")); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit("o", msg("B")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)

	a := rec.until(t, "A", protocol.StateFailed)
	if a.Error != "printer offline" {
		t.Fatalf("A error = %q", a.Error)
	}
	rec.until(t, "B", protocol.StateDone)

	st, _ := q.Submit("o", msg("A"))
	if st.State != protocol.StateFailed || st.Error != "printer offline" {
		t.Fatalf("resubmitted A = %+v", st)
	}
}

func TestResumeAfterRestart(t *testing.T) {
	dir := t.TempDir()
	started := make(chan struct{})
	q1, err := New(dir, func(ctx context.Context, j Job) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { q1.Start(ctx1); close(stopped) }()
	if _, err := q1.Submit("o", msg("1")); err != nil {
		t.Fatal(err)
	}
	<-started
	cancel1()
	<-stopped

	rec := newRecorder()
	ran := make(chan string, 1)
	q2, err := New(dir, func(ctx context.Context, j Job) error {
		ran <- j.Msg.ID
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go q2.Start(ctx2)
	rec.until(t, "1", protocol.StateDone)
	if id := <-ran; id != "1" {
		t.Fatalf("ran %q", id)
	}
}

func TestReloadedJobsRunInCreatedOrderBeforeNew(t *testing.T) {
	dir := t.TempDir()
	q1, err := New(dir, func(ctx context.Context, j Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"c", "a", "b"} { // worker never started
		if _, err := q1.Submit("o", msg(id)); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var order []string
	rec := newRecorder()
	q2, err := New(dir, func(ctx context.Context, j Job) error {
		mu.Lock()
		order = append(order, j.Msg.ID)
		mu.Unlock()
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q2.Submit("o", msg("new")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q2.Start(ctx)
	rec.until(t, "new", protocol.StateDone)
	mu.Lock()
	defer mu.Unlock()
	want := []string{"c", "a", "b", "new"}
	if len(order) != len(want) {
		t.Fatalf("order = %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}

// Windows' clock can give jobs submitted close together the same time; they must still come back
// in the order they were submitted.
func TestReloadedJobsKeepSubmitOrderWhenTheClockStands(t *testing.T) {
	dir := t.TempDir()
	q1, err := New(dir, func(ctx context.Context, j Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	stopped := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	q1.now = func() time.Time { return stopped }
	for _, id := range []string{"c", "a", "b"} { // worker never started
		if _, err := q1.Submit("o", msg(id)); err != nil {
			t.Fatal(err)
		}
	}
	q2, err := New(dir, func(ctx context.Context, j Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	q2.now = func() time.Time { return stopped }
	if _, err := q2.Submit("o", msg("new")); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, j := range q2.pending {
		got = append(got, j.Msg.ID)
	}
	if want := []string{"c", "a", "b", "new"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestSameIDDifferentOrigins(t *testing.T) {
	rec := newRecorder()
	var mu sync.Mutex
	var origins []string
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error {
		mu.Lock()
		origins = append(origins, j.Origin)
		mu.Unlock()
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	q.Submit("https://a.example", msg("1"))
	q.Submit("https://b.example", msg("1"))
	rec.until(t, "1", protocol.StateDone)
	rec.until(t, "1", protocol.StateDone)
	mu.Lock()
	defer mu.Unlock()
	if len(origins) != 2 || origins[0] == origins[1] {
		t.Fatalf("origins = %v", origins)
	}
}

func TestNotifiesEveryStateChange(t *testing.T) {
	rec := newRecorder()
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error { return nil }, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	q.Submit("o", msg("1"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	for _, want := range []string{protocol.StateQueued, protocol.StatePrinting, protocol.StateDone} {
		if got := rec.next(t); got.State != want || got.Type != protocol.TypeJobStatus {
			t.Fatalf("got %+v, want state %s", got, want)
		}
	}
}

func TestRememberedIDsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	rec := newRecorder()
	q1, _ := New(dir, func(ctx context.Context, j Job) error { return nil }, rec.notify)
	ctx, cancel := context.WithCancel(context.Background())
	go q1.Start(ctx)
	q1.Submit("o", msg("1"))
	rec.until(t, "1", protocol.StateDone)
	cancel()

	calls := 0
	q2, err := New(dir, func(ctx context.Context, j Job) error { calls++; return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := q2.Submit("o", msg("1"))
	if st.State != protocol.StateDone || len(q2.pending) != 0 || calls != 0 {
		t.Fatalf("resend after restart: %+v pending=%d calls=%d", st, len(q2.pending), calls)
	}
}

func TestRememberedIDsExpireAndAreCapped(t *testing.T) {
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	q.now = func() time.Time { return now }
	q.mu.Lock()
	for i := 0; i < maxRemembered+5; i++ {
		q.rememberLocked("o", Job{Msg: msg(string(rune('a'+i%26)) + string(rune(i)))}, protocol.StateDone)
	}
	if n := len(q.seen["o"]); n != maxRemembered {
		t.Fatalf("remembered %d, want %d", n, maxRemembered)
	}
	q.mu.Unlock()

	// 'old' finishes now, then 25 h pass.
	q.mu.Lock()
	q.rememberLocked("o", Job{Msg: msg("old")}, protocol.StateDone)
	if _, ok := q.lookupLocked("o", "old"); !ok {
		t.Fatal("fresh id not remembered")
	}
	q.mu.Unlock()
	now = now.Add(25 * time.Hour)
	q.mu.Lock()
	_, ok := q.lookupLocked("o", "old")
	q.mu.Unlock()
	if ok {
		t.Fatal("id older than 24h is still remembered")
	}
}

func TestNotificationsOfOneJobStayInOrder(t *testing.T) {
	rec := newRecorder()
	entered, gate := make(chan struct{}), make(chan struct{})
	aRunning, releaseA := make(chan struct{}), make(chan struct{})
	notify := func(origin string, s protocol.JobStatus) {
		if s.ID == "B" && s.State == protocol.StateQueued {
			close(entered)
			<-gate // a slow consumer of B's queued notification
		}
		rec.notify(origin, s)
	}
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error {
		if j.Msg.ID == "A" {
			close(aRunning)
			<-releaseA
		}
		return nil
	}, notify)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	q.Submit("o", msg("A"))
	<-aRunning
	go q.Submit("o", msg("B"))
	<-entered
	close(releaseA) // the worker now takes B while B's queued notification is still in flight
	// Give the worker the chance to run B; the order must hold either way.
	deadline := time.After(50 * time.Millisecond)
	<-deadline
	close(gate)

	var got []string
	for len(got) < 3 {
		s := rec.next(t)
		if s.ID == "B" {
			got = append(got, s.State)
		}
	}
	want := []string{protocol.StateQueued, protocol.StatePrinting, protocol.StateDone}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("B notifications = %v, want %v", got, want)
		}
	}
}

func TestFinishLogsPersistenceError(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	rec := newRecorder()
	q, err := New(dir, func(ctx context.Context, j Job) error { return nil }, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	// A directory in the way makes the atomic write of remembered.json fail.
	if err := os.Mkdir(filepath.Join(dir, seenFile), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	q.Submit("https://a.example", msg("7"))
	s := rec.until(t, "7", protocol.StateDone) // the job is not failed by it
	if s.Error != "" {
		t.Fatalf("job error = %q", s.Error)
	}
	if out := buf.String(); !strings.Contains(out, "https://a.example") || !strings.Contains(out, "7") {
		t.Fatalf("log = %q, want origin and id", out)
	}
}

func TestCorruptFilesAreSetAsideOnStartup(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	q0, _ := New(dir, func(ctx context.Context, j Job) error { return nil }, func(string, protocol.JobStatus) {})
	q0.Submit("o", msg("good"))
	q0.Submit("o", msg("cut"))
	cut := q0.jobPath("o", "cut")
	if err := os.WriteFile(cut, []byte(`{"origin":"o","ms`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, seenFile), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := newRecorder()
	q, err := New(dir, func(ctx context.Context, j Job) error { return nil }, rec.notify)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, f := range []string{cut + ".bad", filepath.Join(dir, seenFile) + ".bad"} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
	if !strings.Contains(buf.String(), ".bad") && buf.Len() == 0 {
		t.Fatal("nothing logged")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	rec.until(t, "good", protocol.StateDone)
}

func TestResendNotifiesCurrentStatus(t *testing.T) {
	rec := newRecorder()
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error { return nil }, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	// Worker not started: a resend of a queued job notifies queued again.
	q.Submit("o", msg("1"))
	if s := rec.next(t); s.ID != "1" || s.State != protocol.StateQueued {
		t.Fatalf("first notify = %+v", s)
	}
	q.Submit("o", msg("1"))
	if s := rec.next(t); s.ID != "1" || s.State != protocol.StateQueued || s.Type != protocol.TypeJobStatus {
		t.Fatalf("resend while queued notify = %+v, want queued", s)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	rec.until(t, "1", protocol.StateDone)

	// A resend of a finished job notifies its final status.
	st, err := q.Submit("o", msg("1"))
	if err != nil || st.State != protocol.StateDone {
		t.Fatalf("resend after done = %+v, %v", st, err)
	}
	if s := rec.next(t); s.ID != "1" || s.State != protocol.StateDone {
		t.Fatalf("resend after done notify = %+v, want done", s)
	}
}

func TestPanicFailsJobAndQueueGoesOn(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	rec := newRecorder()
	q, err := New(t.TempDir(), func(ctx context.Context, j Job) error {
		if j.Msg.ID == "A" {
			panic("boom")
		}
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	q.Submit("o", msg("A"))
	q.Submit("o", msg("B"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	if s := rec.until(t, "A", protocol.StateFailed); s.Error != "internal error" {
		t.Errorf("error = %q, want internal error", s.Error)
	}
	rec.until(t, "B", protocol.StateDone)
	if !strings.Contains(buf.String(), "boom") {
		t.Errorf("log = %q, want the panic", buf.String())
	}
}

func readJob(t *testing.T, q *Queue, origin, id string) Job {
	t.Helper()
	b, err := os.ReadFile(q.jobPath(origin, id))
	if err != nil {
		t.Fatal(err)
	}
	var j Job
	if err := json.Unmarshal(b, &j); err != nil {
		t.Fatal(err)
	}
	return j
}

// crashWhilePrinting leaves the job file as a bridge that stopped while printing it would.
func crashWhilePrinting(t *testing.T, dir, id string, attempts int) {
	t.Helper()
	q0, err := New(dir, func(context.Context, Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q0.Submit("o", msg(id)); err != nil {
		t.Fatal(err)
	}
	j := readJob(t, q0, "o", id)
	j.State, j.Attempts = protocol.StatePrinting, attempts
	if err := writeFileAtomic(q0.jobPath("o", id), j); err != nil {
		t.Fatal(err)
	}
}

func TestJobFileRecordsAttemptBeforeRunning(t *testing.T) {
	dir := t.TempDir()
	inRun := make(chan Job, 1)
	var q *Queue
	q, err := New(dir, func(ctx context.Context, j Job) error {
		inRun <- readJob(t, q, j.Origin, j.Msg.ID)
		return nil
	}, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	q.Submit("o", msg("1"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	if j := <-inRun; j.State != protocol.StatePrinting || j.Attempts != 1 {
		t.Errorf("file while running: state %q attempts %d, want printing 1", j.State, j.Attempts)
	}
}

func TestStoppedOnceWhilePrintingRunsOnceMore(t *testing.T) {
	dir := t.TempDir()
	crashWhilePrinting(t, dir, "1", 1)
	rec := newRecorder()
	inRun := make(chan Job, 1)
	var q *Queue
	q, err := New(dir, func(ctx context.Context, j Job) error {
		inRun <- readJob(t, q, j.Origin, j.Msg.ID)
		return nil
	}, rec.notify)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Start(ctx)
	rec.until(t, "1", protocol.StateDone)
	if j := <-inRun; j.Attempts != 2 {
		t.Errorf("attempts while running again = %d, want 2", j.Attempts)
	}
}

func TestStoppedTwiceWhilePrintingIsFailed(t *testing.T) {
	dir := t.TempDir()
	crashWhilePrinting(t, dir, "1", 2)
	ran := make(chan string, 1)
	q, err := New(dir, func(ctx context.Context, j Job) error { ran <- j.Msg.ID; return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(q.jobPath("o", "1")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("job file still there: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go q.Start(ctx)
	s, err := q.Submit("o", msg("1"))
	if err != nil || s.State != protocol.StateFailed || s.Error != "bridge stopped while printing" {
		t.Fatalf("resend = %+v, %v; want failed, bridge stopped while printing", s, err)
	}
	cancel()
	select {
	case id := <-ran:
		t.Fatalf("job %q ran again", id)
	case <-time.After(100 * time.Millisecond):
	}
	// The failure is remembered across another restart.
	q2, err := New(dir, func(context.Context, Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := q2.Submit("o", msg("1")); s.State != protocol.StateFailed {
		t.Errorf("after another restart: %+v", s)
	}
}

func TestQueueFull(t *testing.T) {
	q, err := New(t.TempDir(), func(context.Context, Job) error { return nil }, func(string, protocol.JobStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	// Worker not started: every job stays pending.
	submit := func(origin string, n int) {
		t.Helper()
		for i := range n {
			if _, err := q.Submit(origin, msg(fmt.Sprint(i))); err != nil {
				t.Fatalf("%s job %d: %v", origin, i, err)
			}
		}
	}
	submit("a", MaxPendingPerOrigin)
	if _, err := q.Submit("a", msg("one more")); !errors.Is(err, ErrFull) {
		t.Fatalf("job %d of one origin: err = %v, want ErrFull", MaxPendingPerOrigin+1, err)
	}
	if s, err := q.Submit("a", msg("0")); err != nil || s.State != protocol.StateQueued {
		t.Fatalf("resend while full = %+v, %v", s, err)
	}
	for i := 1; i < MaxPending/MaxPendingPerOrigin; i++ {
		submit(fmt.Sprint("o", i), MaxPendingPerOrigin)
	}
	if _, err := q.Submit("another", msg("1")); !errors.Is(err, ErrFull) {
		t.Fatalf("job %d in total: err = %v, want ErrFull", MaxPending+1, err)
	}
}

func TestQueueDirectoryIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "jobs")
	if _, err := New(dir, func(context.Context, Job) error { return nil }, func(string, protocol.JobStatus) {}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return // no Unix modes; the folder sits in the user's own %LOCALAPPDATA%
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Errorf("jobs directory mode = %o, want 700", perm)
	}
}
