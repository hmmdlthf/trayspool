package update

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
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

// files lists the files under root, relative and sorted.
func files(t *testing.T, root string) []string {
	t.Helper()
	var left []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			left = append(left, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(left)
	return left
}

// installRoot is a root with versions 1.0.0 to 1.2.0, current 1.1.0, an extraction and a download
// in progress.
func installRoot(t *testing.T) string {
	root := t.TempDir()
	app(t, root, "app-1.0.0")
	app(t, root, "app-1.1.0")
	app(t, root, "app-1.2.0")
	app(t, root, "app-1.3.0.tmp")
	writeFile(t, filepath.Join(root, "download", "1.3.0.zip"), "zip")
	writeFile(t, filepath.Join(root, "current"), "app-1.1.0")
	writeFile(t, filepath.Join(root, LauncherName), "launcher")
	writeFile(t, filepath.Join(root, "notes", "a.txt"), "")
	return root
}

func TestCleanupKeepsCurrent(t *testing.T) {
	root := installRoot(t)
	before := files(t, root)

	Cleanup(root, "app-1.1.0")

	var want []string
	for _, f := range before {
		if !strings.HasPrefix(f, "app-1.0.0/") {
			want = append(want, f)
		}
	}
	if got := files(t, root); !slices.Equal(got, want) {
		t.Fatalf("left %q, want %q", got, want)
	}
}

func TestLaunch(t *testing.T) {
	t.Run("plain launch never cleans", func(t *testing.T) {
		root := installRoot(t)
		before := files(t, root)
		var started []string
		waited := false
		err := Launch(root, []string{"--background"}, func(name string, args ...string) error {
			started = append([]string{name}, args...)
			return nil
		}, func() { waited = true })
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{AppExe(root, "app-1.1.0"), "--background"}; !slices.Equal(started, want) {
			t.Fatalf("started %q, want %q", started, want)
		}
		if waited {
			t.Fatal("waited without --after-update")
		}
		if got := files(t, root); !slices.Equal(got, before) {
			t.Fatalf("a plain launch changed the root: %q, was %q", got, before)
		}
	})
	t.Run("after an update it waits, then removes older versions", func(t *testing.T) {
		root := installRoot(t)
		waited := false
		err := Launch(root, []string{"--after-update"}, func(string, ...string) error { return nil }, func() {
			if _, err := os.Stat(filepath.Join(root, "app-1.0.0")); err != nil {
				t.Error("cleaned before the wait")
			}
			waited = true
		})
		if err != nil || !waited {
			t.Fatalf("err %v, waited %v", err, waited)
		}
		if _, err := os.Stat(filepath.Join(root, "app-1.0.0")); err == nil {
			t.Fatal("the older version is still there")
		}
		for _, p := range []string{"app-1.1.0", "app-1.2.0", "app-1.3.0.tmp", "download/1.3.0.zip"} {
			if _, err := os.Stat(filepath.Join(root, p)); err != nil {
				t.Errorf("%s was removed", p)
			}
		}
	})
	t.Run("a failed start cleans nothing", func(t *testing.T) {
		root := installRoot(t)
		before := files(t, root)
		if err := Launch(root, []string{"--after-update"}, func(string, ...string) error { return os.ErrPermission }, func() {}); err == nil {
			t.Fatal("Launch succeeded")
		}
		if got := files(t, root); !slices.Equal(got, before) {
			t.Fatalf("root changed: %q", got)
		}
	})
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
