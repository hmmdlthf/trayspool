// Package store keeps the bridge's settings: which sites the user allowed or
// blocked, which printer serves each role, and which printers are thermal
// receipt printers. It is safe for concurrent use.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/protocol"
)

// Decision is the user's answer to "Allow this site?".
type Decision string

const (
	Allowed Decision = "allowed"
	Blocked Decision = "blocked"
	Unknown Decision = ""
)

// Site is a website origin and what the user decided about it.
type Site struct {
	Origin     string    `json:"origin"`
	Decision   Decision  `json:"decision"`
	DecidedAt  time.Time `json:"decidedAt"`
	LastUsedAt time.Time `json:"lastUsedAt"`
}

// ReceiptPrinter marks a printer as a thermal receipt printer with its roll width. Model is an id
// of the models package, empty for a generic printer; Dots, when set, replaces the model's line
// width.
type ReceiptPrinter struct {
	Name   string `json:"name"`
	RollMM int    `json:"rollMM"`
	Model  string `json:"model,omitempty"`
	Dots   int    `json:"dots,omitempty"`
}

// Setup is what printing on it needs.
func (p ReceiptPrinter) Setup() (models.Receipt, error) {
	return models.ReceiptSetup(p.Model, p.RollMM, p.Dots)
}

// LabelPrinter marks a printer as a label printer of a model, with how dark and fast it prints
// and how far its print is moved to line up with the labels.
type LabelPrinter struct {
	Name    string  `json:"name"`
	Model   string  `json:"model"`
	Density int     `json:"density,omitempty"`
	Speed   int     `json:"speed,omitempty"`
	OffsetX float64 `json:"offsetXMM,omitempty"`
	OffsetY float64 `json:"offsetYMM,omitempty"`
	Upside  bool    `json:"upsideDown,omitempty"`
}

// Setup is what printing on it needs.
func (p LabelPrinter) Setup() (models.Label, error) {
	l, err := models.LabelModel(p.Model)
	if err != nil {
		return models.Label{}, err
	}
	l.Density, l.Speed, l.OffsetX, l.OffsetY, l.Upside = p.Density, p.Speed, p.OffsetX, p.OffsetY, p.Upside
	return l, l.Validate()
}

type data struct {
	Sites    map[string]Site           `json:"sites"`
	Roles    map[string]string         `json:"roles"`
	Receipts map[string]ReceiptPrinter `json:"receipts"`
	Labels   map[string]LabelPrinter   `json:"labels,omitempty"`
}

func newData() data {
	return data{
		Sites:    map[string]Site{},
		Roles:    map[string]string{},
		Receipts: map[string]ReceiptPrinter{},
		Labels:   map[string]LabelPrinter{},
	}
}

func (d data) clone() data {
	c := newData()
	for k, v := range d.Sites {
		c.Sites[k] = v
	}
	for k, v := range d.Roles {
		c.Roles[k] = v
	}
	for k, v := range d.Receipts {
		c.Receipts[k] = v
	}
	for k, v := range d.Labels {
		c.Labels[k] = v
	}
	return c
}

// Store is the settings file held in memory and rewritten on every change.
type Store struct {
	mu   sync.Mutex
	path string
	d    data
}

// Open loads the settings file at path. A missing file gives an empty store.
func Open(path string) (*Store, error) {
	s := &Store{path: path, d: newData()}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.d); err != nil {
		return nil, fmt.Errorf("store: parse %s: %w", path, err)
	}
	if s.d.Sites == nil {
		s.d.Sites = map[string]Site{}
	}
	if s.d.Roles == nil {
		s.d.Roles = map[string]string{}
	}
	if s.d.Receipts == nil {
		s.d.Receipts = map[string]ReceiptPrinter{}
	}
	return s, nil
}

// normalizeOrigin is protocol.NormalizeOrigin, so the store and the html URL check agree on what
// "the same origin" means.
func normalizeOrigin(origin string) (string, error) {
	key, err := protocol.NormalizeOrigin(origin)
	if err != nil {
		return "", fmt.Errorf("store: invalid origin %q", origin)
	}
	return key, nil
}

// update applies fn to a copy of the settings, writes the copy to disk and
// only then makes it current, so a failed write changes nothing.
func (s *Store) update(fn func(d *data)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.d.clone()
	fn(&next)
	if err := writeAtomic(s.path, next); err != nil {
		return err
	}
	s.d = next
	return nil
}

func writeAtomic(path string, d data) error {
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*") // created 0600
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

// Site returns what is recorded for origin; Decision is Unknown if nothing is,
// or if origin does not parse.
func (s *Store) Site(origin string) Site {
	key, err := normalizeOrigin(origin)
	if err != nil {
		return Site{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if site, ok := s.d.Sites[key]; ok {
		return site
	}
	return Site{Origin: key}
}

// SetSite records the user's decision about origin: Allowed or Blocked. To forget a site, use
// RemoveSite.
func (s *Store) SetSite(origin string, d Decision) error {
	if d != Allowed && d != Blocked {
		return fmt.Errorf("store: decision %q is not allowed or blocked", d)
	}
	key, err := normalizeOrigin(origin)
	if err != nil {
		return err
	}
	return s.update(func(n *data) {
		site := n.Sites[key]
		site.Origin = key
		site.Decision = d
		site.DecidedAt = time.Now().UTC()
		n.Sites[key] = site
	})
}

// TouchSite stamps the last use of a known site. An origin with no recorded
// decision is left alone.
func (s *Store) TouchSite(origin string) error {
	key, err := normalizeOrigin(origin)
	if err != nil {
		return err
	}
	return s.update(func(n *data) {
		if site, ok := n.Sites[key]; ok {
			site.LastUsedAt = time.Now().UTC()
			n.Sites[key] = site
		}
	})
}

// Sites lists every recorded site, ordered by origin.
func (s *Store) Sites() []Site {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Site, 0, len(s.d.Sites))
	for _, site := range s.d.Sites {
		out = append(out, site)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Origin < out[j].Origin })
	return out
}

// RemoveSite forgets origin, so the site is asked about again.
func (s *Store) RemoveSite(origin string) error {
	key, err := normalizeOrigin(origin)
	if err != nil {
		return err
	}
	return s.update(func(n *data) { delete(n.Sites, key) })
}

// RolePrinter returns the printer that serves role.
func (s *Store) RolePrinter(role string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.d.Roles[role]
	return p, ok
}

// RoleMap returns a copy of every role and the printer that serves it.
func (s *Store) RoleMap() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := make(map[string]string, len(s.d.Roles))
	for k, v := range s.d.Roles {
		m[k] = v
	}
	return m
}

// SetRolePrinter makes printer serve role.
func (s *Store) SetRolePrinter(role, printer string) error {
	return s.update(func(n *data) { n.Roles[role] = printer })
}

// UnsetRole stops any printer serving role. A role that is not set is not an error.
func (s *Store) UnsetRole(role string) error {
	return s.update(func(n *data) { delete(n.Roles, role) })
}

// Receipt returns the receipt-printer settings for the named printer.
func (s *Store) Receipt(printer string) (ReceiptPrinter, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.d.Receipts[printer]
	return p, ok
}

// SetReceipt marks a printer as a thermal receipt printer. It needs a name and a roll its model
// takes: 58 or 80 mm. It is then no longer a label printer.
func (s *Store) SetReceipt(p ReceiptPrinter) error {
	if p.Name == "" {
		return errors.New("store: receipt printer needs a name")
	}
	if _, err := p.Setup(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return s.update(func(n *data) {
		n.Receipts[p.Name] = p
		delete(n.Labels, p.Name)
	})
}

// Label returns the label-printer settings for the named printer.
func (s *Store) Label(printer string) (LabelPrinter, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.d.Labels[printer]
	return p, ok
}

// SetLabel marks a printer as a label printer. It is then no longer a receipt printer.
func (s *Store) SetLabel(p LabelPrinter) error {
	if p.Name == "" {
		return errors.New("store: label printer needs a name")
	}
	if _, err := p.Setup(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return s.update(func(n *data) {
		n.Labels[p.Name] = p
		delete(n.Receipts, p.Name)
	})
}

// UnsetLabel stops treating the named printer as a label printer.
func (s *Store) UnsetLabel(name string) error {
	return s.update(func(n *data) { delete(n.Labels, name) })
}

// UnsetReceipt stops treating the named printer as a receipt printer.
func (s *Store) UnsetReceipt(name string) error {
	return s.update(func(n *data) { delete(n.Receipts, name) })
}
