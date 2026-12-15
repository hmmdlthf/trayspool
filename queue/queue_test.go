package queue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hmmdlthf/printbridge/protocol"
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
