// Package queue is the print bridge's persistent job queue. Each unfinished job is one JSON file
// in the queue directory, so jobs survive a restart; ids of finished jobs are remembered for a
// day so a resent job id prints once.
package queue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hmmdlthf/trayspool/protocol"
)

const (
	rememberFor   = 24 * time.Hour
	maxRemembered = 1000 // per origin
	seenFile      = "remembered.json"
	// maxAttempts is how many times a job may be started. A job the bridge stopped while
	// printing that many times (a crash or hang each time) is failed instead of run again.
	maxAttempts = 2
)

// Bounds on jobs waiting or printing; Submit beyond them returns ErrFull.
const (
	MaxPendingPerOrigin = 100
	MaxPending          = 1000
)

// ErrFull is returned by Submit when the queue holds as many unfinished jobs as it may.
var ErrFull = errors.New("queue full")

// Failure messages the queue itself gives a job.
const (
	errInternal = "internal error"
	errStopped  = "bridge stopped while printing"
)

// Job is one print job as stored on disk.
type Job struct {
	Origin  string         `json:"origin"`
	Msg     protocol.Print `json:"msg"`
	State   string         `json:"state"`
	Error   string         `json:"error,omitempty"`
	Created time.Time      `json:"created"`
	// Attempts counts the times the job was started; it is saved before each run.
	Attempts int `json:"attempts,omitempty"`
}

// Runner prints one job. A returned error fails that job; the queue goes on with the next.
// It should return promptly when ctx is cancelled.
type Runner func(ctx context.Context, j Job) error

// seenID is a finished job's id, kept so a resend is not printed again.
type seenID struct {
	ID    string    `json:"id"`
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at"`
}

// Queue runs jobs one at a time, in the order they were submitted.
type Queue struct {
	dir    string
	run    Runner
	notify func(origin string, s protocol.JobStatus)
	now    func() time.Time
	wake   chan struct{}

	// lastCreated is the newest job's Created. Each new job gets a later time, even when the
	// clock has not moved (Windows' clock is coarse), so a reload keeps the submit order.
	lastCreated time.Time

	mu       sync.Mutex
	active   map[string]*Job     // queued or printing, by key
	pending  []*Job              // queued, in run order
	seen     map[string][]seenID // finished ids per origin, oldest first
	outbox   []event             // notifications not yet delivered, in order
	draining bool                // a goroutine is delivering the outbox
}

type event struct {
	origin string
	s      protocol.JobStatus
}

// New opens the queue in dir, creating it (0700) if needed. Jobs whose files remain (queued, or
// printing when the bridge stopped) are queued again in their Created order, so after a crash a
// job may print a second time (at-least-once). A job the bridge stopped while printing for the
// maxAttempts-th time is failed and remembered instead, so a job that crashes or hangs the bridge
// cannot do so on every start.
func New(dir string, run Runner, notify func(origin string, s protocol.JobStatus)) (*Queue, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := &Queue{
		dir:    dir,
		run:    run,
		notify: notify,
		now:    time.Now,
		wake:   make(chan struct{}, 1),
		active: map[string]*Job{},
		seen:   map[string][]seenID{},
	}
	if b, err := os.ReadFile(filepath.Join(dir, seenFile)); err == nil {
		if err := json.Unmarshal(b, &q.seen); err != nil || q.seen == nil {
			q.seen = map[string][]seenID{} // unreadable: start with an empty list
			setAside(filepath.Join(dir, seenFile), err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		q.seen = map[string][]seenID{}
		setAside(filepath.Join(dir, seenFile), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var jobs []*Job
	var stopped []string // files of jobs failed for stopping the bridge
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == seenFile || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		j := new(Job)
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, j)
		}
		if err != nil {
			setAside(path, err)
			continue
		}
		if j.State == protocol.StatePrinting && j.Attempts >= maxAttempts {
			j.State, j.Error = protocol.StateFailed, errStopped
			q.rememberLocked(j.Origin, *j, j.State)
			stopped = append(stopped, path)
			log.Printf("queue: job %q from %q stopped the bridge %d times while printing; failed", j.Msg.ID, j.Origin, j.Attempts)
			continue
		}
		j.State = protocol.StateQueued
		j.Error = ""
		jobs = append(jobs, j)
	}
	if len(stopped) > 0 {
		// Remember the failures before deleting the files, so a crash in between fails them again.
		if err := writeFileAtomic(filepath.Join(dir, seenFile), q.seen); err != nil {
			return nil, err
		}
		for _, path := range stopped {
			if err := os.Remove(path); err != nil {
				log.Printf("queue: removing failed job file %s: %v", path, err)
			}
		}
	}
	sort.SliceStable(jobs, func(a, b int) bool { return jobs[a].Created.Before(jobs[b].Created) })
	for _, j := range jobs {
		q.active[key(j.Origin, j.Msg.ID)] = j
		q.pending = append(q.pending, j)
		q.lastCreated = j.Created
	}
	return q, nil
}

func key(origin, id string) string { return origin + "\x00" + id }

func (q *Queue) jobPath(origin, id string) string {
	sum := sha256.Sum256([]byte(key(origin, id)))
	return filepath.Join(q.dir, hex.EncodeToString(sum[:])+".json")
}

func status(j *Job) protocol.JobStatus {
	return protocol.JobStatus{Type: protocol.TypeJobStatus, ID: j.Msg.ID, State: j.State, Error: j.Error}
}

// Submit queues a job. A known (origin, id) is not queued again: its current status is returned
// and also notified, so a resend always gets a status through notify, like a new job's queued.
// A new job beyond MaxPendingPerOrigin unfinished jobs of its origin, or MaxPending in all, is
// refused with ErrFull.
func (q *Queue) Submit(origin string, m protocol.Print) (protocol.JobStatus, error) {
	q.mu.Lock()
	if s, ok := q.lookupLocked(origin, m.ID); ok {
		q.outbox = append(q.outbox, event{origin, s})
		q.mu.Unlock()
		q.drain()
		return s, nil
	}
	if len(q.active) >= MaxPending || q.activeOfLocked(origin) >= MaxPendingPerOrigin {
		q.mu.Unlock()
		return protocol.JobStatus{}, ErrFull
	}
	created := q.now().Round(0) // wall clock only, as it is saved
	if !created.After(q.lastCreated) {
		created = q.lastCreated.Add(time.Nanosecond)
	}
	j := &Job{Origin: origin, Msg: m, State: protocol.StateQueued, Created: created}
	if err := writeFileAtomic(q.jobPath(origin, m.ID), j); err != nil {
		q.mu.Unlock()
		return protocol.JobStatus{}, err
	}
	q.lastCreated = created
	q.active[key(origin, m.ID)] = j
	q.pending = append(q.pending, j)
	q.outbox = append(q.outbox, event{origin, status(j)})
	s := status(j)
	q.mu.Unlock()

	q.drain()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return s, nil
}

// activeOfLocked counts origin's queued and printing jobs. Caller holds q.mu.
func (q *Queue) activeOfLocked(origin string) int {
	n := 0
	for _, j := range q.active {
		if j.Origin == origin {
			n++
		}
	}
	return n
}

// lookupLocked finds a queued, printing or recently finished job. Caller holds q.mu.
func (q *Queue) lookupLocked(origin, id string) (protocol.JobStatus, bool) {
	if j, ok := q.active[key(origin, id)]; ok {
		return status(j), true
	}
	q.pruneLocked(origin)
	for _, s := range q.seen[origin] {
		if s.ID == id {
			return protocol.JobStatus{Type: protocol.TypeJobStatus, ID: id, State: s.State, Error: s.Error}, true
		}
	}
	return protocol.JobStatus{}, false
}

func (q *Queue) pruneLocked(origin string) {
	list := q.seen[origin]
	cutoff := q.now().Add(-rememberFor)
	i := 0
	for i < len(list) && list[i].At.Before(cutoff) {
		i++
	}
	if len(list)-i > maxRemembered {
		i = len(list) - maxRemembered
	}
	if i > 0 {
		q.seen[origin] = append([]seenID(nil), list[i:]...)
	}
}

// rememberLocked records a finished job's id. Caller holds q.mu.
func (q *Queue) rememberLocked(origin string, j Job, state string) {
	q.seen[origin] = append(q.seen[origin], seenID{ID: j.Msg.ID, State: state, Error: j.Error, At: q.now()})
	q.pruneLocked(origin)
}

// Start runs the worker until ctx is cancelled. A job interrupted by cancellation stays on disk
// and runs again after the next New; the interrupted start counts as one of its attempts.
func (q *Queue) Start(ctx context.Context) {
	for {
		q.mu.Lock()
		var j *Job
		if len(q.pending) > 0 {
			j = q.pending[0]
			q.pending = q.pending[1:]
			j.State = protocol.StatePrinting
		}
		var saved Job
		if j != nil {
			j.Attempts++
			saved = *j
			q.outbox = append(q.outbox, event{j.Origin, status(j)})
		}
		q.mu.Unlock()

		if j == nil {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
			}
			continue
		}
		if ctx.Err() != nil {
			return
		}
		q.drain()
		// Saved before running, so a job that crashes or hangs the bridge is not retried forever.
		if err := writeFileAtomic(q.jobPath(saved.Origin, saved.Msg.ID), saved); err != nil {
			log.Printf("queue: saving attempt of job %q from %q: %v", saved.Msg.ID, saved.Origin, err)
		}

		err := q.runSafely(ctx, saved)
		if err != nil && ctx.Err() != nil {
			return // interrupted, not failed: the file stays for the next start
		}
		q.finish(j, err)
	}
}

// runSafely runs the job, turning a panic in the runner into a failure of that job.
func (q *Queue) runSafely(ctx context.Context, j Job) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("queue: job %q from %q panicked: %v\n%s", j.Msg.ID, j.Origin, p, debug.Stack())
			err = errors.New(errInternal)
		}
	}()
	return q.run(ctx, j)
}

func (q *Queue) finish(j *Job, runErr error) {
	q.mu.Lock()
	if runErr != nil {
		j.State, j.Error = protocol.StateFailed, runErr.Error()
	} else {
		j.State = protocol.StateDone
	}
	// Remember the id before deleting the file, so a crash in between re-prints at worst.
	q.rememberLocked(j.Origin, *j, j.State)
	if err := writeFileAtomic(filepath.Join(q.dir, seenFile), q.seen); err != nil {
		// The id is still remembered in memory; only a restart could forget it.
		log.Printf("queue: saving remembered ids after job %q from %q: %v", j.Msg.ID, j.Origin, err)
	}
	if err := os.Remove(q.jobPath(j.Origin, j.Msg.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("queue: removing finished job %q from %q (it may print again after a restart): %v", j.Msg.ID, j.Origin, err)
	}
	delete(q.active, key(j.Origin, j.Msg.ID))
	q.outbox = append(q.outbox, event{j.Origin, status(j)})
	q.mu.Unlock()
	q.drain()
}

// drain delivers queued notifications in order, one goroutine at a time, never holding q.mu while
// calling notify. A caller that finds another goroutine draining leaves its events to it.
func (q *Queue) drain() {
	q.mu.Lock()
	if q.draining {
		q.mu.Unlock()
		return
	}
	q.draining = true
	for len(q.outbox) > 0 {
		e := q.outbox[0]
		q.outbox = q.outbox[1:]
		q.mu.Unlock()
		q.notify(e.origin, e.s)
		q.mu.Lock()
	}
	q.draining = false
	q.mu.Unlock()
}

// setAside renames an unreadable file to <name>.bad and logs it, so startup can go on.
func setAside(path string, cause error) {
	bad := path + ".bad"
	if err := os.Rename(path, bad); err != nil {
		log.Printf("queue: %s is unreadable (%v) and could not be set aside: %v", path, cause, err)
		return
	}
	log.Printf("queue: %s is unreadable (%v); moved to %s", path, cause, bad)
}

// writeFileAtomic writes v as JSON to path through a temp file and a rename.
func writeFileAtomic(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return werr
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
