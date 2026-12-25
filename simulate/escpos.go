package simulate

import (
	"fmt"

	"github.com/hmmdlthf/trayspool/models"
)

// cutterMM is how far the cutter sits past the print head. It is why every receipt starts with a
// blank strip. Printers differ (about 10 to 15 mm); this is a typical one.
const cutterMM = 12

// tooWide is the warning for a picture wider than the print head.
const tooWide = "the right side is cut off: the content is wider than this printer prints"

// ESCPOS prints b on a receipt printer. The paper is drawn with the edges the printer cannot
// reach. Text sent as characters is not drawn, only pictures.
func ESCPOS(b []byte, to models.Receipt) (Result, error) {
	var r Result
	paper := toDots(float64(to.RollMM), to.DPI)
	left := max(0, (paper-to.Dots)/2)
	s := &strip{w: max(paper, to.Dots)}
	gap := toDots(cutterMM, to.DPI)
	head, edge := gap, 0            // the head's place on the paper, and the last cut
	spacing := toDots(4.23, to.DPI) // a line feed: 1/6 inch
	var stored []byte
	var storedRow int

	raster := func(data []byte, rowBytes int) {
		if rowBytes == 0 {
			return
		}
		bits(data, rowBytes, func(x, y int) {
			if x >= to.Dots {
				r.warn(tooWide)
				return
			}
			s.set(left+x, head+y)
		})
		head += len(data) / rowBytes
	}
	cut := func(feed int, toCutter bool) {
		if to.Cut == models.CutNone {
			r.warn("this printer has no cutter: the paper is torn off by hand")
			return
		}
		if toCutter {
			head += gap + feed
		}
		if at := head - gap; at > edge {
			r.Sheets = append(r.Sheets, s.sheet(edge, at, to.DPI))
			edge = at
		}
	}
	i := 0
	take := func(n int) ([]byte, error) {
		if n < 0 || i+n > len(b) {
			return nil, fmt.Errorf("simulate: the commands stop in the middle at byte %d", i)
		}
		p := b[i : i+n]
		i += n
		return p, nil
	}
	for i < len(b) && head < maxRows {
		c := b[i]
		i++
		switch c {
		case 0x0A:
			head += spacing
			continue
		case 0x1B, 0x1D:
		default:
			if c >= 0x20 {
				r.warn("text sent as characters is not shown here")
			}
			continue
		}
		p, err := take(1)
		if err != nil {
			return r, err
		}
		cmd := string([]byte{c, p[0]})
		switch cmd {
		case "\x1b@":
			spacing = toDots(4.23, to.DPI)
		case "\x1b2":
			spacing = toDots(4.23, to.DPI)
		case "\x1b3", "\x1bd", "\x1bJ":
			if p, err = take(1); err != nil {
				return r, err
			}
			switch cmd[1] {
			case '3':
				spacing = int(p[0])
			case 'd':
				head += int(p[0]) * spacing
			case 'J':
				head += int(p[0])
			}
		case "\x1ba", "\x1bE", "\x1b!", "\x1bt", "\x1bM", "\x1b-", "\x1bG", "\x1bR", "\x1b{", "\x1bV", "\x1b ",
			"\x1d!", "\x1dB", "\x1dH", "\x1dh", "\x1dw", "\x1df", "\x1db":
			if _, err = take(1); err != nil {
				return r, err
			}
		case "\x1dL", "\x1dW", "\x1dP", "\x1b$", "\x1b\\":
			if _, err = take(2); err != nil {
				return r, err
			}
		case "\x1bp":
			if _, err = take(3); err != nil {
				return r, err
			}
			r.Drawer = true
		case "\x1dv":
			if p, err = take(6); err != nil {
				return r, err
			}
			row, rows := int(p[2])|int(p[3])<<8, int(p[4])|int(p[5])<<8
			data, err := take(row * rows)
			if err != nil {
				return r, err
			}
			raster(data, row)
		case "\x1d(", "\x1d8":
			if p, err = take(1); err != nil {
				return r, err
			}
			letter, n := p[0], 0
			size := 2
			if cmd[1] == '8' {
				size = 4
			}
			if p, err = take(size); err != nil {
				return r, err
			}
			for k := range p {
				n |= int(p[k]) << (8 * k)
			}
			if p, err = take(n); err != nil {
				return r, err
			}
			if letter != 'L' || len(p) < 2 {
				continue
			}
			switch {
			case p[1] == 112 && len(p) >= 10:
				storedRow = ((int(p[6]) | int(p[7])<<8) + 7) / 8
				stored = p[10:]
			case p[1] == 50 || p[1] == 2:
				raster(stored, storedRow)
				stored = nil
			}
		case "\x1dV":
			if p, err = take(1); err != nil {
				return r, err
			}
			feed, toCutter := 0, p[0] >= 65
			if toCutter {
				n, err := take(1)
				if err != nil {
					return r, err
				}
				feed = int(n[0])
			}
			cut(feed, toCutter)
		default:
			return r, fmt.Errorf("simulate: command %q at byte %d is not known", cmd, i-2)
		}
	}
	// What is still in the printer: shown when anything is printed on it, torn off at the cutter.
	if len(s.rows) > edge {
		r.Sheets = append(r.Sheets, s.sheet(edge, max(head, len(s.rows)), to.DPI))
	}
	return r, nil
}
