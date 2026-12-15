package receipt

import (
	"strings"
	"testing"
)

func TestParseDefaults(t *testing.T) {
	d, err := Parse([]byte(`{"version":"1","blocks":[{"type":"text","text":"Hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.RollMM != 80 || d.MarginMM != 2 || d.Copies != 1 {
		t.Errorf("doc defaults: roll=%d margin=%v copies=%d", d.RollMM, d.MarginMM, d.Copies)
	}
	b := d.Blocks[0]
	if b.Size != 1 || b.Align != "left" || b.Text != "Hi" {
		t.Errorf("block defaults: %+v", b)
	}
}

func TestParseKeepsGivenValues(t *testing.T) {
	d, err := Parse([]byte(`{"version":"1","rollMM":58,"marginMM":0.5,"font":"noto","copies":2,"blocks":[
		{"type":"text","text":"T","align":"center","bold":true,"size":3},
		{"type":"row","columns":[{"text":"a","width":3},{"text":"b","width":1,"align":"right","bold":true}]},
		{"type":"space","lines":4},
		{"type":"image","image":"iVBORw0="},
		{"type":"barcode","symbology":"ean13","value":"5901234123457","height":60},
		{"type":"qr","value":"https://x"},
		{"type":"divider"},{"type":"cut"},{"type":"drawer"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.RollMM != 58 || d.MarginMM != 0.5 || d.Font != "noto" || d.Copies != 2 {
		t.Errorf("doc: %+v", d)
	}
	if b := d.Blocks[0]; b.Align != "center" || !b.Bold || b.Size != 3 {
		t.Errorf("text block: %+v", b)
	}
	cols := d.Blocks[1].Columns
	if len(cols) != 2 || cols[0].Width != 3 || cols[0].Align != "left" || cols[1].Align != "right" || !cols[1].Bold {
		t.Errorf("columns: %+v", cols)
	}
	if d.Blocks[2].Lines != 4 {
		t.Errorf("lines: %d", d.Blocks[2].Lines)
	}
	if len(d.Blocks[3].Image) == 0 {
		t.Error("image not base64-decoded")
	}
	if b := d.Blocks[4]; b.Symbology != "ean13" || b.Height != 60 {
		t.Errorf("barcode: %+v", b)
	}
}

func TestParseRejects(t *testing.T) {
	blockCases := []struct{ name, json, want string }{
		{"unknown type", `{"version":"1","blocks":[{"type":"marquee"}]}`, "block 0:"},
		{"row without columns", `{"version":"1","blocks":[{"type":"row","columns":[]}]}`, "block 0:"},
		{"size 4", `{"version":"1","blocks":[{"type":"text","text":"x","size":4}]}`, "block 0:"},
		{"bad align", `{"version":"1","blocks":[{"type":"text"},{"type":"text","align":"justify"}]}`, "block 1:"},
		{"bad column align", `{"version":"1","blocks":[{"type":"row","columns":[{"text":"a","align":"top"}]}]}`, "block 0:"},
		{"negative column width", `{"version":"1","blocks":[{"type":"row","columns":[{"text":"a","width":-1}]}]}`, "block 0:"},
		{"bad symbology", `{"version":"1","blocks":[{"type":"barcode","symbology":"upc","value":"1"}]}`, "block 0:"},
		{"barcode without value", `{"version":"1","blocks":[{"type":"barcode","symbology":"code128"}]}`, "block 0:"},
		{"qr without value", `{"version":"1","blocks":[{"type":"qr"}]}`, "block 0:"},
		{"image without data", `{"version":"1","blocks":[{"type":"image"}]}`, "block 0:"},
		{"negative lines", `{"version":"1","blocks":[{"type":"space","lines":-2}]}`, "block 0:"},
	}
	docCases := []struct{ name, json string }{
		{"version 2", `{"version":"2","blocks":[{"type":"text"}]}`},
		{"missing version", `{"blocks":[{"type":"text"}]}`},
		{"roll 70", `{"version":"1","rollMM":70,"blocks":[{"type":"text"}]}`},
		{"negative copies", `{"version":"1","copies":-1,"blocks":[{"type":"text"}]}`},
		{"negative margin", `{"version":"1","marginMM":-1,"blocks":[{"type":"text"}]}`},
		{"not json", `nope`},
		{"image not base64", `{"version":"1","blocks":[{"type":"image","image":"%%%"}]}`},
	}
	for _, c := range blockCases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.json))
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q lacks %q", err, c.want)
			}
		})
	}
	for _, c := range docCases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Parse([]byte(c.json)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
