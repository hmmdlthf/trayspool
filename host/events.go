package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/store"
)

const (
	eventBuffer = 1024     // events waiting for Emit
	maxPDFBytes = 50 << 20 // the largest rendered PDF read back
)

// updatePollInterval is how often the updater's state is checked for a change.
var updatePollInterval = time.Second

// The update schedule: the first check a minute after New, then one a day.
var (
	updateFirstCheck = time.Minute
	updateEvery      = 24 * time.Hour
)

// What the site sees when an HTML render fails; the detail goes to the log.
var (
	errPageTooSlow   = errors.New("the page took too long to load")
	errPageNotRender = errors.New("the page could not be rendered")
)

// plainRenderErrors are the UI's render errors that reach the site as they are; any other
// error the UI sends is logged and the site gets errPageNotRender.
var plainRenderErrors = map[string]bool{
	"the page could not be loaded":                            true,
	"the page took too long to load":                          true,
	"html printing needs the Microsoft Edge WebView2 Runtime": true,
	"html printing is not available on this system":           true,
	"another page is still being rendered":                    true,
}

// Events to the UI.
type (
	askEvent struct {
		Event  string `json:"event"`
		ID     int64  `json:"id"`
		Origin string `json:"origin"`
	}
	pickEvent struct {
		Event    string                 `json:"event"`
		ID       int64                  `json:"id"`
		Role     string                 `json:"role"`
		Printers []protocol.PrinterInfo `json:"printers"`
	}
	renderEvent struct {
		Event   string           `json:"event"`
		ID      int64            `json:"id"`
		Origin  string           `json:"origin"`
		HTML    string           `json:"html"`
		URL     string           `json:"url"`
		Options protocol.Options `json:"options"`
		PDFPath string           `json:"pdfPath"`
	}
	cancelEvent struct {
		Event string `json:"event"`
		ID    int64  `json:"id"`
	}
	jobEvent struct {
		Event  string             `json:"event"`
		Origin string             `json:"origin"`
		Status protocol.JobStatus `json:"status"`
	}
	sitesEvent struct {
		Event string `json:"event"`
	}
	updateEvent struct {
		Event  string       `json:"event"`
		Status UpdateStatus `json:"status"`
	}
)

// emit queues an event for the UI. A droppable event (job, sites) is dropped when the buffer is
// full, since the UI refreshes later; any other event waits for room, or for Stop.
func (h *Host) emit(v any, droppable bool) {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("host: encoding event: %v", err)
		return
	}
	if droppable {
		select {
		case h.events <- b:
		default:
			log.Printf("host: event buffer full, dropped %s", b)
		}
		return
	}
	select {
	case h.events <- b:
	case <-h.quit:
	}
}

// emitLoop is the one goroutine that calls Emit, in the order events were queued.
func (h *Host) emitLoop() {
	defer h.loops.Done()
	for {
		select {
		case b := <-h.events:
			h.c.Emit(b)
		case <-h.quit:
			return
		}
	}
}

func (h *Host) emitSites() { h.emit(sitesEvent{Event: "sites"}, true) }

// request sends the event made by mk for a new id and waits for the UI's Reply. When ctx ends
// first, the UI is sent cancel and a later Reply is ignored.
func (h *Host) request(ctx context.Context, mk func(id int64) any) (reply []byte, id int64, err error) {
	id = h.nextID.Add(1)
	ch := make(chan []byte, 1)
	h.pmu.Lock()
	h.pending[id] = ch
	h.pmu.Unlock()

	b, err := json.Marshal(mk(id))
	if err != nil {
		h.forget(id)
		return nil, id, err
	}
	select {
	case h.events <- b:
	case <-ctx.Done(): // never shown, so nothing to cancel
		h.forget(id)
		return nil, id, ctx.Err()
	case <-h.quit:
		h.forget(id)
		return nil, id, errors.New("TraySpool is closing")
	}

	select {
	case r := <-ch:
		return r, id, nil
	case <-ctx.Done():
		if h.forget(id) {
			h.emit(cancelEvent{Event: "cancel", ID: id}, false)
		}
		return nil, id, ctx.Err()
	}
}

// forget removes a pending request and reports whether it was still pending.
func (h *Host) forget(id int64) bool {
	h.pmu.Lock()
	defer h.pmu.Unlock()
	_, ok := h.pending[id]
	delete(h.pending, id)
	return ok
}

// Reply answers the pending request id with the UI's JSON payload. An unknown, answered or
// cancelled id is ignored.
func (h *Host) Reply(id int64, payload []byte) {
	h.pmu.Lock()
	ch, ok := h.pending[id]
	delete(h.pending, id)
	h.pmu.Unlock()
	if ok {
		ch <- append([]byte(nil), payload...) // buffered; the only send for this id
	}
}

// approver asks "Allow this site?" through the UI.
type approver struct{ h *Host }

func (a approver) Ask(ctx context.Context, origin string) (store.Decision, error) {
	h := a.h
	r, _, err := h.request(ctx, func(id int64) any { return askEvent{Event: "ask", ID: id, Origin: origin} })
	if err != nil {
		return store.Unknown, err
	}
	var p struct {
		Decision store.Decision `json:"decision"`
	}
	if err := json.Unmarshal(r, &p); err != nil {
		return store.Unknown, fmt.Errorf("host: ask reply %s: %w", r, err)
	}
	if p.Decision != store.Allowed && p.Decision != store.Blocked {
		return store.Unknown, nil
	}
	if err := ctx.Err(); err != nil {
		return store.Unknown, err
	}
	// The bridge stores the decision too, after Ask returns; storing it here first means the
	// UI reads the new list when the sites event arrives.
	st, err := h.store()
	if err != nil {
		return store.Unknown, err
	}
	if err := st.SetSite(origin, p.Decision); err != nil {
		return store.Unknown, err
	}
	h.emitSites()
	return p.Decision, nil
}

// pick asks "Which printer?" through the UI. An empty reply fails the job.
func (h *Host) pick(ctx context.Context, role string, printers []protocol.PrinterInfo) (string, error) {
	r, _, err := h.request(ctx, func(id int64) any {
		return pickEvent{Event: "pick", ID: id, Role: role, Printers: printers}
	})
	if err != nil {
		return "", err
	}
	var p struct {
		Printer string `json:"printer"`
	}
	if err := json.Unmarshal(r, &p); err != nil {
		return "", fmt.Errorf("host: pick reply %s: %w", r, err)
	}
	if p.Printer == "" {
		return "", fmt.Errorf("no printer was chosen for %s jobs", role)
	}
	return p.Printer, nil
}

// renderer turns HTML into a PDF through the UI's WebView2, which writes the PDF to pdfPath.
type renderer struct{ h *Host }

func (r renderer) RenderPDF(ctx context.Context, origin, html, url string, o protocol.Options) ([]byte, error) {
	h := r.h
	ctx, cancel := context.WithTimeout(ctx, h.c.RenderTimeout)
	defer cancel()
	dir := filepath.Join(h.c.DataDir, "render")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("host: render folder: %v", err)
		return nil, errPageNotRender
	}
	var path string
	reply, id, err := h.request(ctx, func(id int64) any {
		path = filepath.Join(dir, fmt.Sprintf("%d.pdf", id))
		return renderEvent{Event: "render", ID: id, Origin: origin, HTML: html, URL: url, Options: o, PDFPath: path}
	})
	if path != "" && os.Getenv("TRAYSPOOL_KEEP_RENDER") != "1" {
		defer os.Remove(path)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("host: render %d for %s: no PDF within %v", id, origin, h.c.RenderTimeout)
			return nil, errPageTooSlow
		}
		return nil, err
	}
	var p struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(reply, &p); err != nil || !p.OK {
		log.Printf("host: render %d for %s failed: %s %v", id, origin, p.Error, err)
		if err == nil && plainRenderErrors[p.Error] {
			return nil, errors.New(p.Error)
		}
		return nil, errPageNotRender
	}
	pdf, err := readPDF(path)
	if err != nil {
		log.Printf("host: render %d for %s: %v", id, origin, err)
		return nil, errPageNotRender
	}
	return pdf, nil
}

// readPDF reads a rendered PDF of at most maxPDFBytes.
func readPDF(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPDFBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPDFBytes {
		return nil, fmt.Errorf("the PDF is over %d bytes", maxPDFBytes)
	}
	if len(b) == 0 {
		return nil, errors.New("the PDF is empty")
	}
	return b, nil
}

// onStatus records a job status in the history, then tells the UI.
func (h *Host) onStatus(origin string, s protocol.JobStatus) {
	if err := h.hist.Record(origin, s); err != nil {
		log.Printf("host: recording job %q from %s: %v", s.ID, origin, err)
	}
	h.emit(jobEvent{Event: "job", Origin: origin, Status: s}, true)
}

// watchUpdates sends an update event whenever the updater's state changes from last.
func (h *Host) watchUpdates(last UpdateStatus) {
	defer h.loops.Done()
	tick := time.NewTicker(updatePollInterval)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			st := h.c.Updates.Status()
			if sameUpdate(st, last) {
				continue
			}
			last = st
			h.emit(updateEvent{Event: "update", Status: st}, false)
		case <-h.quit:
			return
		}
	}
}

func sameUpdate(a, b UpdateStatus) bool {
	return a.State == b.State && a.Version == b.Version && a.Error == b.Error && a.CheckedAt.Equal(b.CheckedAt)
}

// scheduleUpdates runs an update check updateFirstCheck after New, then every updateEvery,
// while updates are not off. Stop ends it and cancels a check that is running.
func (h *Host) scheduleUpdates() {
	defer h.loops.Done()
	wait := updateFirstCheck
	for {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-h.quit:
			timer.Stop()
			return
		}
		if h.c.Updates.Status().State != "off" {
			if err := h.c.Updates.Check(h.updCtx); err != nil {
				log.Printf("host: update check: %v", err)
			}
		}
		wait = updateEvery
	}
}
