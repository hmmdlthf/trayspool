// Package protocol defines the JSON messages exchanged between a website and the bridge.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Version is the protocol version string.
const Version = "1"

// Message types.
const (
	TypeHello        = "hello"
	TypePrintersList = "printers.list"
	TypePrinters     = "printers"
	TypePrint        = "print"
	TypeJobStatus    = "job.status"
	TypeError        = "error"
)

// Print kinds. pdf, image and raw carry base64 strings in Data; receipt carries the
// document object; html carries {"html": "...", "url": "..."} (one of them).
const (
	KindReceipt = "receipt"
	KindPDF     = "pdf"
	KindImage   = "image"
	KindHTML    = "html"
	KindRaw     = "raw"
)

// Job states.
const (
	StateQueued   = "queued"
	StatePrinting = "printing"
	StateDone     = "done"
	StateFailed   = "failed"
)

// Envelope carries the message type and the raw bytes of the whole message.
type Envelope struct {
	Type string          `json:"type"`
	Raw  json.RawMessage `json:"-"`
}

// Decode reads the type of a message and keeps the raw bytes for a second, typed decode.
func Decode(b []byte) (Envelope, error) {
	var e Envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return Envelope{}, err
	}
	if e.Type == "" {
		return Envelope{}, errors.New("protocol: message has no type")
	}
	e.Raw = append(json.RawMessage(nil), b...)
	return e, nil
}

// Hello is sent by the bridge when a connection is accepted.
type Hello struct {
	Type    string `json:"type"`
	Version string `json:"version"`
	Bridge  string `json:"bridge"`
}

// PrintersList asks for the printer list.
type PrintersList struct {
	Type string `json:"type"`
}

// PrinterInfo describes one printer.
type PrinterInfo struct {
	Name    string   `json:"name"`
	Default bool     `json:"default,omitempty"`
	Receipt bool     `json:"receipt,omitempty"`
	RollMM  int      `json:"rollMM,omitempty"`
	Roles   []string `json:"roles,omitempty"`
}

// Printers answers PrintersList.
type Printers struct {
	Type     string        `json:"type"`
	Printers []PrinterInfo `json:"printers"`
}

// Roles are the printer roles a site may ask for.
var Roles = []string{"receipt", "kitchen", "label", "document"}

// Target picks a printer by role or by name; exactly one must be set.
type Target struct {
	Role string `json:"role,omitempty"`
	Name string `json:"name,omitempty"`
}

// Validate reports an error unless exactly one of Role and Name is set, and a Role is one of Roles.
func (t Target) Validate() error {
	switch {
	case t.Role == "" && t.Name == "":
		return errors.New("protocol: printer needs a role or a name")
	case t.Role != "" && t.Name != "":
		return errors.New("protocol: printer takes a role or a name, not both")
	case t.Role != "" && !slices.Contains(Roles, t.Role):
		return fmt.Errorf("protocol: role %q is not one of receipt, kitchen, label, document", t.Role)
	}
	return nil
}

// MaxCopies is the most copies a print may ask for.
const MaxCopies = 100

// Options are per-job print options.
type Options struct {
	Copies      int     `json:"copies,omitempty"`
	PaperMM     [2]int  `json:"paperMM,omitempty"`
	Orientation string  `json:"orientation,omitempty"`
	MarginMM    float64 `json:"marginMM,omitempty"`
}

// Validate checks the options' ranges: Copies 0 to MaxCopies, Orientation empty, portrait or
// landscape, each PaperMM side 0 (unset) or 10 to 1000, MarginMM 0 to 50.
func (o Options) Validate() error {
	if o.Copies < 0 || o.Copies > MaxCopies {
		return fmt.Errorf("protocol: copies %d is not 0 to %d", o.Copies, MaxCopies)
	}
	switch o.Orientation {
	case "", "portrait", "landscape":
	default:
		return fmt.Errorf("protocol: orientation %q is not portrait or landscape", o.Orientation)
	}
	for _, mm := range o.PaperMM {
		if mm != 0 && (mm < 10 || mm > 1000) {
			return fmt.Errorf("protocol: paperMM %d is not 0 or 10 to 1000", mm)
		}
	}
	if o.MarginMM < 0 || o.MarginMM > 50 {
		return fmt.Errorf("protocol: marginMM %v is not 0 to 50", o.MarginMM)
	}
	return nil
}

// Print is a print job.
type Print struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Printer Target          `json:"printer"`
	Data    json.RawMessage `json:"data"`
	Options Options         `json:"options,omitempty"`
}

// JobStatus reports a job's progress.
type JobStatus struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// Error is a protocol-level error message.
type Error struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// MaxHTMLBytes is the most HTML text an html print may carry.
const MaxHTMLBytes = 5 << 20

// NormalizeOrigin reduces an origin to scheme://host[:port], lower case, without path, query,
// trailing slash or default port. It is the one definition of "the same origin" in the bridge.
func NormalizeOrigin(origin string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "", fmt.Errorf("protocol: invalid origin %q", origin)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") { // IPv6 literal
		host = "[" + host + "]"
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

// ValidateHTML checks the data of an html print sent by origin. data is {"html": ...} or
// {"url": ...} with exactly one of them non-empty. html is at most MaxHTMLBytes. url is an
// absolute http or https URL with the same origin as origin.
func ValidateHTML(origin string, data json.RawMessage) error {
	var h struct {
		HTML string `json:"html"`
		URL  string `json:"url"`
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return errors.New("html data must be an object with html or url")
	}
	switch {
	case h.HTML != "" && h.URL != "":
		return errors.New("html data takes html or url, not both")
	case h.HTML == "" && h.URL == "":
		return errors.New("html data needs html or url")
	case len(h.HTML) > MaxHTMLBytes:
		return fmt.Errorf("html is larger than %d MiB", MaxHTMLBytes>>20)
	case h.HTML != "":
		return nil
	}
	u, err := url.Parse(h.URL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("html url must be an absolute http or https URL")
	}
	got, err := NormalizeOrigin(h.URL)
	if err != nil {
		return errors.New("html url must be an absolute http or https URL")
	}
	want, err := NormalizeOrigin(origin)
	if err != nil || got != want {
		return errors.New("html url must be on the same site as the page that sent it")
	}
	return nil
}
