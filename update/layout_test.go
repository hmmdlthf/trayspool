package update

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func app(t *testing.T, root, name string) {
	t.Helper()
	writeFile(t, filepath.Join(root, name, AppExeName), "exe "+name)
}

func TestReadCurrentFallback(t *testing.T) {
	t.Run("current is valid", func(t *testing.T) {
		root := t.TempDir()
		app(t, root, "app-1.0.0")
		app(t, root, "app-1.2.0")
		writeFile(t, filepath.Join(root, "current"), "app-1.0.0\r\n")
		got, err := ReadCurrent(root)
		if err != nil || got != "app-1.0.0" {
			t.Fatalf("ReadCurrent = %q, %v", got, err)
		}
	})
	for name, current := range map[string]string{
		"missing folder": "app-3.0.0",
		"not a version":  "app-latest",
		"path":           `..\app-1.0.0`,
		"empty":          "",
		"no file":        "-",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			app(t, root, "app-1.2.0")
			app(t, root, "app-1.10.0")                                       // newest, numerically
			writeFile(t, filepath.Join(root, "app-9.0.0", "readme.txt"), "") // no exe
			app(t, root, "app-9.1.0.tmp")
			if current != "-" {
				writeFile(t, filepath.Join(root, "current"), current)
			}
			got, err := ReadCurrent(root)
			if err != nil || got != "app-1.10.0" {
				t.Fatalf("ReadCurrent = %q, %v", got, err)
			}
		})
	}
	t.Run("nothing valid", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "current"), "app-1.0.0")
		if got, err := ReadCurrent(root); err == nil {
			t.Fatalf("ReadCurrent = %q", got)
		}
	})
}

func TestCleanupKeepsCurrent(t *testing.T) {
	root := t.TempDir()
	app(t, root, "app-1.0.0")
	app(t, root, "app-1.1.0")
	app(t, root, "app-1.2.0")
	app(t, root, "app-1.3.0.tmp")
	writeFile(t, filepath.Join(root, "download", "1.1.0.zip"), "zip")
	writeFile(t, filepath.Join(root, "download", "1.2.0.zip"), "zip")
	writeFile(t, filepath.Join(root, "current"), "app-1.1.0")
	writeFile(t, filepath.Join(root, LauncherName), "launcher")
	writeFile(t, filepath.Join(root, "trayspool-cert.exe"), "cert")
	writeFile(t, filepath.Join(root, "notes", "a.txt"), "")

	Cleanup(root, "app-1.1.0")

	var left []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			left = append(left, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(left)
	want := []string{"app-1.1.0/trayspool.exe", "current", "notes/a.txt", "trayspool-cert.exe", LauncherName}
	sort.Strings(want)
	if len(left) != len(want) {
		t.Fatalf("left %q, want %q", left, want)
	}
	for i := range want {
		if left[i] != want[i] {
			t.Fatalf("left %q, want %q", left, want)
		}
	}
}

func TestCleanupWithoutKeepRemovesNoVersion(t *testing.T) {
	root := t.TempDir()
	app(t, root, "app-1.0.0")
	for _, keep := range []string{"", "..", "app-x"} {
		Cleanup(root, keep)
		if _, err := os.Stat(filepath.Join(root, "app-1.0.0", AppExeName)); err != nil {
			t.Fatalf("Cleanup(%q) removed a version: %v", keep, err)
		}
	}
}

func TestAppExe(t *testing.T) {
	if got, want := AppExe("root", "app-1.0.0"), filepath.Join("root", "app-1.0.0", AppExeName); got != want {
		t.Fatalf("AppExe = %q, want %q", got, want)
	}
}
