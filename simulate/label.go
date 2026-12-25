package simulate

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hmmdlthf/trayspool/models"
)

// Label prints b on a label printer that speaks TSPL or ZPL. Only the commands TraySpool sends
// are understood, not the printers' own text and barcode commands.
func Label(b []byte, to models.Label) (Result, error) {
	switch to.Language {
	case models.TSPL:
		return tspl(b, to)
	case models.ZPL:
		return zpl(b, to)
	}
	return Result{}, fmt.Errorf("simulate: %q is not a label printer language", to.Language)
}

// page is a label being drawn. Printing is refused past the head's width.
func page(r *Result, w, h int, to models.Label) (*strip, func(x, y int)) {
	s := &strip{w: w}
	return s, func(x, y int) {
		if x >= to.Dots {
			r.warn(tooWide)
			return
		}
		if y < h {
			s.set(x, y)
		}
	}
}

func tspl(b []byte, to models.Label) (r Result, err error) {
	w, h := 0, 0
	var s *strip
	var black func(x, y int)
	for len(b) > 0 {
		if bytes.HasPrefix(b, []byte("BITMAP ")) {
			parts := bytes.SplitN(b[7:], []byte(","), 6)
			if len(parts) != 6 || s == nil {
				return r, fmt.Errorf("simulate: BITMAP is not valid")
			}
			var n [4]int
			for i := range n {
				if n[i], err = strconv.Atoi(string(parts[i])); err != nil || n[i] < 0 {
					return r, fmt.Errorf("simulate: BITMAP is not valid")
				}
			}
			size := n[2] * n[3]
			if n[2] == 0 || size > len(parts[5]) {
				return r, fmt.Errorf("simulate: BITMAP has too little data")
			}
			data := make([]byte, size)
			for i, v := range parts[5][:size] {
				data[i] = ^v // a 0 bit is a black dot
			}
			bits(data, n[2], func(x, y int) { black(n[0]+x, n[1]+y) })
			b = parts[5][size:]
			continue
		}
		line, rest, _ := bytes.Cut(b, []byte("\n"))
		b = rest
		cmd, args, _ := strings.Cut(strings.TrimSpace(string(line)), " ")
		switch cmd {
		case "SIZE":
			var wm, hm float64
			if _, err := fmt.Sscanf(args, "%g mm,%g mm", &wm, &hm); err != nil || wm <= 0 || hm <= 0 || wm > 500 || hm > 500 {
				return r, fmt.Errorf("simulate: SIZE %q is not valid", args)
			}
			w, h = toDots(wm, to.DPI), toDots(hm, to.DPI)
		case "CLS":
			if w == 0 {
				return r, fmt.Errorf("simulate: CLS before SIZE")
			}
			s, black = page(&r, w, h, to)
		case "PRINT":
			var sets, copies int
			if _, err := fmt.Sscanf(args, "%d,%d", &sets, &copies); err != nil || s == nil {
				return r, fmt.Errorf("simulate: PRINT %q is not valid", args)
			}
			one := s.sheet(0, h, to.DPI)
			one.Copies = sets * copies
			r.Sheets = append(r.Sheets, one)
		case "", "GAP", "DIRECTION", "REFERENCE", "DENSITY", "SPEED":
		default:
			return r, fmt.Errorf("simulate: command %q is not known", cmd)
		}
	}
	return r, nil
}

var zplCommand = regexp.MustCompile(`([\^~][A-Z@][A-Z0-9@])([^\^~]*)`)

func zpl(b []byte, to models.Label) (r Result, err error) {
	w, h, copies, x0, y0 := to.Dots, 0, 1, 0, 0
	var s *strip
	var black func(x, y int)
	for _, m := range zplCommand.FindAllSubmatch(b, -1) {
		args := strings.TrimSpace(string(m[2]))
		num := 0
		switch string(m[1]) {
		case "^PW", "^LL", "^PQ":
			if num, err = strconv.Atoi(args); err != nil || num < 1 || num > maxRows {
				return r, fmt.Errorf("simulate: %s%s is not valid", m[1], args)
			}
		}
		switch string(m[1]) {
		case "^XA":
			w, h, copies, s = to.Dots, 0, 1, nil
		case "^PW":
			w = num
		case "^LL":
			h = num
		case "^PQ":
			copies = num
		case "^FO":
			if _, err := fmt.Sscanf(args, "%d,%d", &x0, &y0); err != nil {
				return r, fmt.Errorf("simulate: ^FO%s is not valid", args)
			}
		case "^GF":
			p := strings.SplitN(args, ",", 5)
			row := 0
			if len(p) == 5 && p[0] == "A" {
				row, _ = strconv.Atoi(p[3])
			}
			data, err := []byte(nil), fmt.Errorf("simulate: ^GF is not valid")
			if row > 0 {
				data, err = hex.DecodeString(p[4])
			}
			if err != nil {
				return r, err
			}
			if s == nil {
				s, black = page(&r, w, h, to)
			}
			bits(data, row, func(x, y int) { black(x0+x, y0+y) })
		case "^XZ":
			if s != nil {
				one := s.sheet(0, h, to.DPI)
				one.Copies = copies
				r.Sheets = append(r.Sheets, one)
			}
		case "^LH", "^LS", "^MN", "^PO", "^PR", "^FS", "~SD":
		default:
			return r, fmt.Errorf("simulate: command %q is not known", m[1])
		}
	}
	return r, nil
}
