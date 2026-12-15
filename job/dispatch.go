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
	_ "image/jpeg" // registers the JPEG decoder
	_ "image/png"  // registers the PNG decoder
	"slices"
	"sync"

	"github.com/hmmdlthf/printbridge/escpos"
	"github.com/hmmdlthf/printbridge/protocol"
	"github.com/hmmdlthf/printbridge/queue"
	"github.com/hmmdlthf/printbridge/receipt"
	"github.com/hmmdlthf/printbridge/render"
	"github.com/hmmdlthf/printbridge/store"
)

// officeRollMM is the width a receipt is drawn at for a printer that is not a receipt printer.
const officeRollMM = 80

// Spooler hands print data to the operating system.
type Spooler interface {
	Printers() ([]protocol.PrinterInfo, error)
	PrintRaw(ctx context.Context, printer, doc string, b []byte) error
	PrintImage(ctx context.Context, printer, doc string, img image.Image, o protocol.Options) error
	PrintPDF(ctx context.Context, printer, doc string, pdf []byte, o protocol.Options) error
}

// HTMLRenderer turns a page, given as HTML or a URL, into a PDF.
type HTMLRenderer interface {
	RenderPDF(ctx context.Context, html, url string, o protocol.Options) ([]byte, error)
}

// PickPrinter asks the user which printer should serve a role.
type PickPrinter func(ctx context.Context, role string, printers []protocol.PrinterInfo) (string, error)

// Dispatcher decides how each job is printed. HTML may be nil.
type Dispatcher struct {
	Spooler Spooler
	HTML    HTMLRenderer
	Store   *store.Store
	Shaper  *render.Shaper
	Pick    PickPrinter

	pickMu sync.Mutex // one role question at a time
}

// Printers is the spooler's list with Receipt, RollMM and Roles filled in from the store.
func (d *Dispatcher) Printers() ([]protocol.PrinterInfo, error) {
	list, err := d.Spooler.Printers()
	if err != nil {
		return nil, err
	}
	roles := d.Store.RoleMap()
	for i := range list {
		if rp, ok := d.Store.Receipt(list[i].Name); ok {
			list[i].Receipt = true
			list[i].RollMM = rp.RollMM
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

// Run prints one job. It is a queue.Runner.
func (d *Dispatcher) Run(ctx context.Context, j queue.Job) error {
	m := j.Msg
	printers, err := d.Spooler.Printers()
	if err != nil {
		return fmt.Errorf("listing printers: %w", err)
	}
	printer, err := d.resolve(ctx, m.Printer, printers)
	if err != nil {
		return err
	}
	doc := "printbridge " + j.Origin + " " + m.ID
	copies := max(m.Options.Copies, 1)

	switch m.Kind {
	case protocol.KindReceipt:
		return d.printReceipt(ctx, printer, doc, m)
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
		img, _, err := image.Decode(bytes.NewReader(b))
		if err != nil {
			return fmt.Errorf("image is not a PNG or JPEG: %w", err)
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
		var h struct {
			HTML string `json:"html"`
			URL  string `json:"url"`
		}
		if err := json.Unmarshal(m.Data, &h); err != nil {
			return fmt.Errorf("html data is not valid: %w", err)
		}
		pdf, err := d.HTML.RenderPDF(ctx, h.HTML, h.URL, m.Options)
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
		page, err := d.Shaper.Render(rd, render.DotsFor(rp.RollMM))
		if err != nil {
			return fmt.Errorf("drawing receipt: %w", err)
		}
		b := escpos.Encode(page)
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
	name, err := d.Pick(ctx, t.Role, printers)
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
