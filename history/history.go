// Package history keeps a capped record of print jobs: the latest state of each
// job, per origin, newest first. It is safe for concurrent use.
package history

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hmmdlthf/trayspool/protocol"
)

// Entry is the latest known state of one job from one origin.
type Entry struct {
	Origin string    `json:"origin"`
	ID     string    `json:"id"`
	State  string    `json:"state"`
	Error  string    `json:"error"`
	At     time.Time `json:"at"`
}

type file struct {
	Entries []Entry `json:"entries"`
}

// Log is the job history file held in memory and rewritten on every change.
type Log struct {
	mu      sync.Mutex
	path    string
	max     int
	entries []Entry // oldest first
}

// Open loads the history at path, keeping at most max entries. A missing file
// gives an empty log. A corrupt file is renamed to path+".bad" and the log starts
// empty.
func Open(path string, max int) (*Log, error) {
	l := &Log{path: path, max: max}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		setAside(path, err)
		return l, nil
	}
	l.entries = f.Entries
	l.entries = keepNewest(l.entries, max)
	return l, nil
}

// keepNewest returns the last n entries of e, dropping the oldest.
func keepNewest(e []Entry, n int) []Entry {
	if over := len(e) - n; over > 0 {
		return e[over:]
	}
	return e
}

// setAside renames an unreadable file to <name>.bad and logs it, so startup can go on.
func setAside(path string, cause error) {
	bad := path + ".bad"
	if err := os.Rename(path, bad); err != nil {
		log.Printf("history: %s is unreadable (%v) and could not be set aside: %v", path, cause, err)
		return
	}
	log.Printf("history: %s is unreadable (%v); moved to %s", path, cause, bad)
}

// Record stores the latest state of job s.ID from origin. Any earlier entry for
// that job is replaced and the entry becomes the newest. When the log is over its
// cap, the oldest entries are dropped. A failed write changes nothing.
func (l *Log) Record(origin string, s protocol.JobStatus) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := make([]Entry, 0, len(l.entries)+1)
	for _, e := range l.entries {
		if e.Origin != origin || e.ID != s.ID {
			next = append(next, e)
		}
	}
	next = append(next, Entry{
		Origin: origin,
		ID:     s.ID,
		State:  s.State,
		Error:  s.Error,
		At:     time.Now().UTC(),
	})
	next = keepNewest(next, l.max)
	if err := writeAtomic(l.path, next); err != nil {
		return err
	}
	l.entries = next
	return nil
}

// List returns up to limit entries, newest first.
func (l *Log) List(limit int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := min(max(limit, 0), len(l.entries))
	out := make([]Entry, 0, n)
	for i := len(l.entries) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, l.entries[i])
	}
	return out
}

// Clear forgets every entry and writes the empty log to disk.
func (l *Log) Clear() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := writeAtomic(l.path, []Entry{}); err != nil {
		return err
	}
	l.entries = nil
	return nil
}

// writeAtomic writes entries to path through a temp file and a rename. The temp
// file is created 0600, so the history is never readable by others.
func writeAtomic(path string, entries []Entry) error {
	raw, err := json.MarshalIndent(file{Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { tmp.Close(); os.Remove(tmpName) }
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	if d, err := os.Open(dir); err == nil { // best effort: persist the rename
		d.Sync()
		d.Close()
	}
	return nil
}
