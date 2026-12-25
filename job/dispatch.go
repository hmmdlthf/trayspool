// Package job turns a queued print job into spooler calls.
package job

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/hmmdlthf/trayspool/escpos"
	"github.com/hmmdlthf/trayspool/label"
	"github.com/hmmdlthf/trayspool/labelcmd"
	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/queue"
	"github.com/hmmdlthf/trayspool/receipt"
	"github.com/hmmdlthf/trayspool/render"
	"github.com/hmmdlthf/trayspool/simulate"
	"github.com/hmmdlthf/trayspool/store"
)

// officeRollMM is the width a receipt is drawn at for a printer that is not a receipt printer.
const officeRollMM = 80

// DefaultPickTimeout is how long the user has to choose a printer for a role.
const DefaultPickTimeout = 60 * time.Second

// Spooler hands print data to the operating system.
type Spooler interface {
	Printers() ([]protocol.PrinterInfo, error)
	PrintRaw(ctx context.Context, printer, doc string, b []byte) error
	PrintImage(ctx context.Context, printer, doc string, img image.Image, o protocol.Options) error
	PrintPDF(ctx context.Context, printer, doc string, pdf []byte, o protocol.Options) error
}

// HTMLRenderer turns a page, given as HTML or a URL, into a PDF. origin is the site that sent the
// job; relative links in html resolve against it.
type HTMLRenderer interface {
	RenderPDF(ctx context.Context, origin, html, url string, o protocol.Options) ([]byte, error)
}

// PickPrinter asks the user which printer should serve a role.
type PickPrinter func(ctx context.Context, role string, printers []protocol.PrinterInfo) (string, error)

// Dispatcher decides how each job is printed. HTML may be nil.
type Dispatcher struct {
	Spooler     Spooler
	HTML        HTMLRenderer
	Store       *store.Store
	Shaper      *render.Shaper
	Pick        PickPrinter
	PickTimeout time.Duration // DefaultPickTimeout when zero
	// Drivers gives each printer's driver name, to recognise its model; may be nil.
	Drivers func() (map[string]string, error)

	pickMu sync.Mutex // one role question at a time
}

// Printers is the spooler's list with Receipt, RollMM and Roles filled in from the store.
func (d *Dispatcher) Printers() ([]protocol.PrinterInfo, error) {
	list, err := d.Spooler.Printers()
	if err != nil {
		return nil, err
	}
	roles := d.Store.RoleMap()
	var drivers map[string]string
	if d.Drivers != nil {
		if drivers, err = d.Drivers(); err != nil {
			log.Printf("job: listing printer drivers: %v", err) // only the suggestions suffer
		}
	}
	for i := range list {
		list[i].Driver = drivers[list[i].Name]
		if rp, ok := d.Store.Receipt(list[i].Name); ok {
			list[i].Receipt = true
			list[i].RollMM = rp.RollMM
			list[i].Model = rp.Model
			list[i].Dots = rp.Dots
		} else if lp, ok := d.Store.Label(list[i].Name); ok {
			list[i].Label = true
			list[i].Model = lp.Model
			list[i].LabelSettings = protocol.LabelSettings{Density: lp.Density, Speed: lp.Speed,
				OffsetXMM: lp.OffsetX, OffsetYMM: lp.OffsetY, UpsideDown: lp.Upside}
		} else if m, ok := models.Suggest(list[i].Name, list[i].Driver); ok {
			list[i].SuggestModel = m.ID
		}
		list[i].Roles = nil
		for role, printer := range roles {
			if printer == list[i].Name {
				list[i].Roles = append(list[i].Roles, role)
			}
		}
		slices.Sort(list[i].Roles)
	}
	return list, nil
}

// Run prints one job. It is a queue.Runner. A job whose site is no longer allowed (blocked or
// removed since it was queued, perhaps before a restart) fails without printing.
func (d *Dispatcher) Run(ctx context.Context, j queue.Job) error {
	if d.Store.Site(j.Origin).Decision != store.Allowed {
		return errors.New("site is not allowed")
	}
	return d.Print(ctx, j.Origin, j.Msg)
}

// Print prints m for origin: it resolves the printer, then draws and prints by kind. It does not
// check the site; Run does that. The app uses it directly for a test print.
func (d *Dispatcher) Print(ctx context.Context, origin string, m protocol.Print) error {
	printers, err := d.Spooler.Printers()
	if err != nil {
		return fmt.Errorf("listing printers: %w", err)
	}
	printer, err := d.resolve(ctx, m.Printer, printers)
	if err != nil {
		return err
	}
	doc := "trayspool " + origin + " " + m.ID
	copies := max(m.Options.Copies, 1)

	switch m.Kind {
	case protocol.KindReceipt:
		return d.printReceipt(ctx, printer, doc, m)
	case protocol.KindLabel:
		return d.printLabels(ctx, printer, doc, m, copies)
	case protocol.KindPDF:
		b, err := decodeBase64(m.Data)
		if err != nil {
			return err
		}
		return d.Spooler.PrintPDF(ctx, printer, doc, b, m.Options)
	case protocol.KindImage:
		b, err := decodeBase64(m.Data)
		if err != nil {
			return err
		}
		img, err := render.DecodeImage(b)
		if err != nil {
			return fmt.Errorf("image is not a PNG, JPEG or GIF that can be printed: %w", err)
		}
		return d.Spooler.PrintImage(ctx, printer, doc, img, m.Options)
	case protocol.KindRaw:
		b, err := decodeBase64(m.Data)
		if err != nil {
			return err
		}
		for range copies {
			if err := d.Spooler.PrintRaw(ctx, printer, doc, b); err != nil {
				return err
			}
		}
		return nil
	case protocol.KindHTML:
		if d.HTML == nil {
			return errors.New("html printing is not available")
		}
		if err := protocol.ValidateHTML(origin, m.Data); err != nil {
			return err
		}
		var h struct {
			HTML string `json:"html"`
			URL  string `json:"url"`
		}
		if err := json.Unmarshal(m.Data, &h); err != nil {
			return fmt.Errorf("html data is not valid: %w", err)
		}
		pdf, err := d.HTML.RenderPDF(ctx, origin, h.HTML, h.URL, m.Options)
		if err != nil {
			return fmt.Errorf("rendering html: %w", err)
		}
		return d.Spooler.PrintPDF(ctx, printer, doc, pdf, m.Options)
	}
	return fmt.Errorf("unknown print kind %q", m.Kind)
}

func (d *Dispatcher) printReceipt(ctx context.Context, printer, doc string, m protocol.Print) error {
	rd, err := receipt.Parse(m.Data)
	if err != nil {
		return fmt.Errorf("receipt is not valid: %w", err)
	}
	copies := max(rd.Copies, 1)
	if rp, ok := d.Store.Receipt(printer); ok {
		to, err := rp.Setup()
		if err != nil {
			return err
		}
		page, err := d.Shaper.RenderDPI(rd, to.Dots, to.DPI)
		if err != nil {
			return fmt.Errorf("drawing receipt: %w", err)
		}
		b := escpos.EncodeFor(page, to)
		for range copies {
			if err := d.Spooler.PrintRaw(ctx, printer, doc, b); err != nil {
				return err
			}
		}
		return nil
	}
	page, err := d.Shaper.Render(rd, render.DotsFor(officeRollMM))
	if err != nil {
		return fmt.Errorf("drawing receipt: %w", err)
	}
	o := m.Options
	o.Copies = copies
	return d.Spooler.PrintImage(ctx, printer, doc, page.Img, o)
}

func (d *Dispatcher) printLabels(ctx context.Context, printer, doc string, m protocol.Print, copies int) error {
	ld, err := label.Parse(m.Data)
	if err != nil {
		return fmt.Errorf("label is not valid: %w", err)
	}
	// Without the model the driver would decide the label's size, and labels would be wasted.
	lp, ok := d.Store.Label(printer)
	if !ok {
		return fmt.Errorf("printer %q is not set up as a label printer: choose its model first", printer)
	}
	to, err := lp.Setup()
	if err != nil {
		return err
	}
	rows, _, err := d.Shaper.RenderLabels(ld, to.DPI)
	if err != nil {
		return fmt.Errorf("drawing labels: %w", err)
	}
	b, err := labelcmd.Encode(ld, rows, to)
	if err != nil {
		return err
	}
	for range copies {
		if err := d.Spooler.PrintRaw(ctx, printer, doc, b); err != nil {
			return err
		}
	}
	return nil
}

// Setup sets a printer up as p says, for a website or the app.
func (d *Dispatcher) Setup(p protocol.PrinterSetup) error {
	printers, err := d.Spooler.Printers()
	if err != nil {
		return fmt.Errorf("listing printers: %w", err)
	}
	if !slices.ContainsFunc(printers, func(q protocol.PrinterInfo) bool { return q.Name == p.Name }) {
		return fmt.Errorf("printer %q is not installed", p.Name)
	}
	if p.Roles != nil {
		for _, r := range *p.Roles {
			if !slices.Contains(protocol.Roles, r) {
				return fmt.Errorf("%q is not a role", r)
			}
		}
	}
	m, ok := models.Find(p.Model)
	switch {
	case p.Model == "":
		if err = d.Store.UnsetReceipt(p.Name); err == nil {
			err = d.Store.UnsetLabel(p.Name)
		}
	case !ok:
		err = fmt.Errorf("%q is not a printer model", p.Model)
	case m.Kind == models.KindLabel:
		err = d.Store.SetLabel(store.LabelPrinter{Name: p.Name, Model: p.Model, Density: p.Density, Speed: p.Speed,
			OffsetX: p.OffsetXMM, OffsetY: p.OffsetYMM, Upside: p.UpsideDown})
	default:
		roll := p.RollMM
		if roll == 0 {
			rolls := m.RollMMs()
			roll = rolls[len(rolls)-1]
		}
		err = d.Store.SetReceipt(store.ReceiptPrinter{Name: p.Name, RollMM: roll, Model: p.Model, Dots: p.Dots})
	}
	if err != nil || p.Roles == nil {
		return err
	}
	return d.setRoles(p.Name, *p.Roles)
}

// setRoles makes printer serve exactly roles.
func (d *Dispatcher) setRoles(printer string, roles []string) error {
	now := d.Store.RoleMap()
	for _, r := range protocol.Roles {
		var err error
		if slices.Contains(roles, r) {
			if now[r] != printer {
				err = d.Store.SetRolePrinter(r, printer)
			}
		} else if now[r] == printer {
			err = d.Store.UnsetRole(r)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Limits of one preview, so it stays quick and small.
const (
	maxPreviewSheets = 20
	maxPreviewLabels = 200 // labels drawn, in rows
)

// Preview draws what a print would look like, by encoding it for the printer and reading the
// commands back. Nothing is printed, and nobody is asked which printer to use.
func (d *Dispatcher) Preview(p protocol.Preview) (protocol.PreviewResult, error) {
	out := protocol.PreviewResult{Type: protocol.TypePreview, ID: p.ID, Sheets: []protocol.PreviewSheet{}}
	name := p.Printer.Name
	if p.Printer.Role != "" {
		name, _ = d.Store.RolePrinter(p.Printer.Role)
	}
	var res simulate.Result
	switch p.Kind {
	case protocol.KindReceipt:
		rp := store.ReceiptPrinter{Model: p.Model, RollMM: p.RollMM, Dots: p.Dots}
		if p.Model == "" {
			if saved, ok := d.Store.Receipt(name); ok {
				rp = saved
			}
		}
		if rp.RollMM == 0 {
			rp.RollMM = 80
			if m, ok := models.Find(rp.Model); ok && len(m.RollMMs()) > 0 {
				rp.RollMM = slices.Max(m.RollMMs())
			}
		}
		to, err := rp.Setup()
		if err != nil {
			return out, err
		}
		rd, err := receipt.Parse(p.Data)
		if err != nil {
			return out, err
		}
		page, err := d.Shaper.RenderDPI(rd, to.Dots, to.DPI)
		if err != nil {
			return out, err
		}
		if res, err = simulate.ESCPOS(escpos.EncodeFor(page, to), to); err != nil {
			return out, err
		}
	case protocol.KindLabel:
		lp := store.LabelPrinter{Model: p.Model}
		if p.Model == "" {
			lp.Model = "generic-label-tspl"
			if saved, ok := d.Store.Label(name); ok {
				lp.Model = saved.Model
			}
		}
		to, err := lp.Setup() // without the saved offset: that corrects the printer, not the picture
		if err != nil {
			return out, err
		}
		ld, err := label.Parse(p.Data)
		if err != nil {
			return out, err
		}
		if len(ld.Labels) > maxPreviewLabels {
			ld.Labels = ld.Labels[:maxPreviewLabels]
		}
		rows, warnings, err := d.Shaper.RenderLabels(ld, to.DPI)
		if err != nil {
			return out, err
		}
		if len(rows) > maxPreviewSheets {
			out.More = len(rows) - maxPreviewSheets
			rows = rows[:maxPreviewSheets]
		}
		b, err := labelcmd.Encode(ld, rows, to)
		if err != nil {
			return out, err
		}
		if res, err = simulate.Label(b, to); err != nil {
			return out, err
		}
		res.Warnings = append(res.Warnings, warnings...)
	default:
		return out, fmt.Errorf("a preview is of a receipt or a label, not %q", p.Kind)
	}
	out.Drawer, out.Warnings = res.Drawer, res.Warnings
	for _, s := range res.Sheets {
		var b bytes.Buffer
		if err := png.Encode(&b, s.Img); err != nil {
			return out, err
		}
		out.Sheets = append(out.Sheets, protocol.PreviewSheet{PNG: b.Bytes(), WidthMM: s.WidthMM, HeightMM: s.HeightMM, Copies: s.Copies})
	}
	return out, nil
}

// resolve turns a target into the name of an installed printer.
func (d *Dispatcher) resolve(ctx context.Context, t protocol.Target, printers []protocol.PrinterInfo) (string, error) {
	has := func(name string) bool {
		return slices.ContainsFunc(printers, func(p protocol.PrinterInfo) bool { return p.Name == name })
	}
	if t.Name != "" {
		if !has(t.Name) {
			return "", fmt.Errorf("printer %q is not installed", t.Name)
		}
		return t.Name, nil
	}
	if t.Role == "" {
		return "", errors.New("job names neither a printer nor a role")
	}

	d.pickMu.Lock()
	defer d.pickMu.Unlock()
	if name, ok := d.Store.RolePrinter(t.Role); ok {
		if !has(name) {
			return "", fmt.Errorf("printer %q for role %q is not installed", name, t.Role)
		}
		return name, nil
	}
	if d.Pick == nil {
		return "", fmt.Errorf("no printer is set for role %q", t.Role)
	}
	name, err := d.pick(ctx, t.Role, printers)
	if err != nil {
		return "", fmt.Errorf("choosing a printer for role %q: %w", t.Role, err)
	}
	if name == "" {
		return "", fmt.Errorf("no printer was chosen for role %q", t.Role)
	}
	if !has(name) {
		return "", fmt.Errorf("printer %q is not installed", name)
	}
	if err := d.Store.SetRolePrinter(t.Role, name); err != nil {
		return "", fmt.Errorf("remembering printer for role %q: %w", t.Role, err)
	}
	return name, nil
}

// pick asks Pick, giving up after PickTimeout even if Pick ignores its context.
func (d *Dispatcher) pick(ctx context.Context, role string, printers []protocol.PrinterInfo) (string, error) {
	timeout := d.PickTimeout
	if timeout <= 0 {
		timeout = DefaultPickTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type answer struct {
		name string
		err  error
	}
	res := make(chan answer, 1) // a late answer is dropped
	go func() {
		name, err := d.Pick(ctx, role, printers)
		res <- answer{name, err}
	}()
	select {
	case a := <-res:
		return a.name, a.err
	case <-ctx.Done():
		return "", fmt.Errorf("no answer within %v", timeout)
	}
}

func decodeBase64(data json.RawMessage) ([]byte, error) {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, errors.New("data is not a base64 string")
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("data is not valid base64: %w", err)
	}
	return b, nil
}
