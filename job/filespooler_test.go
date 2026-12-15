package job

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/hmmdlthf/printbridge/protocol"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestFileSpoolerWritesNumberedFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out") // created on first write
	f := &FileSpooler{Dir: dir, Names: []string{"Receipt58", "Front Desk/2"}}
	ctx := context.Background()

	if err := f.PrintRaw(ctx, "Receipt58", "doc", []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := f.PrintImage(ctx, "Front Desk/2", "doc", image.NewGray(image.Rect(0, 0, 4, 4)), protocol.Options{Copies: 2}); err != nil {
		t.Fatal(err)
	}
	if err := f.PrintPDF(ctx, "Receipt58", "doc", []byte("%PDF"), protocol.Options{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"1-Receipt58.bin", "2-Front_Desk_2.png", "3-Front_Desk_2.png", "4-Receipt58.pdf"}
	if got := names(t, dir); len(got) != len(want) {
		t.Fatalf("files = %v, want %v", got, want)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("files = %v, want %v", got, want)
			}
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "1-Receipt58.bin")); string(b) != "\x01\x02\x03" {
		t.Errorf("bin = %v", b)
	}

	// A new spooler on the same directory goes on after the highest number.
	g := &FileSpooler{Dir: dir}
	if err := g.PrintRaw(ctx, "Receipt58", "doc", []byte{9}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "5-Receipt58.bin")); err != nil {
		t.Errorf("restart did not continue numbering: %v", err)
	}

	list, _ := f.Printers()
	if len(list) != 2 || list[0].Name != "Receipt58" {
		t.Errorf("printers = %+v", list)
	}
}
