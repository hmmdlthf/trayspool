package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The install root's layout:
//
//	<root>\trayspool-launch.exe   the launcher, which starts the current version
//	<root>\current                "app-<version>": the version to start
//	<root>\app-<version>\         one folder per version, holding trayspool.exe
//	<root>\app-<version>.tmp\     a version being extracted
//	<root>\download\<version>.zip a download, removed once it is installed
const (
	LauncherName = "trayspool-launch.exe"
	AppExeName   = "trayspool.exe"
	currentFile  = "current"
	downloadDir  = "download"
)

var (
	appDirRe  = regexp.MustCompile(`^app-(\d+\.\d+\.\d+)$`)
	versionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

// AppExe is the app executable of the version folder current under root.
func AppExe(root, current string) string {
	return filepath.Join(root, current, AppExeName)
}

// ReadCurrent returns the version folder to start: the name in <root>\current when it is
// "app-X.Y.Z" and holds trayspool.exe, otherwise the newest folder that does.
func ReadCurrent(root string) (string, error) {
	if b, err := os.ReadFile(filepath.Join(root, currentFile)); err == nil {
		name := strings.TrimSpace(string(b))
		if appDirRe.MatchString(name) && isFile(AppExe(root, name)) {
			return name, nil
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	best, bestVersion := "", ""
	for _, e := range entries {
		m := appDirRe.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() || !isFile(AppExe(root, e.Name())) {
			continue
		}
		if best == "" || newer(m[1], bestVersion) {
			best, bestVersion = e.Name(), m[1]
		}
	}
	if best == "" {
		return "", fmt.Errorf("no TraySpool version is installed in %s", root)
	}
	return best, nil
}

// Cleanup removes from root the version folders older than keep. It never touches keep, a
// newer version, a .tmp folder or the downloads, which a running updater may be writing. What
// can't be removed, such as a file still in use, is left for the next time. A keep that is not
// a version folder name removes nothing.
func Cleanup(root, keep string) {
	km := appDirRe.FindStringSubmatch(keep)
	if km == nil {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		m := appDirRe.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() || !newer(km[1], m[1]) {
			continue
		}
		os.RemoveAll(filepath.Join(root, e.Name()))
	}
}

// Launch is the launcher: it starts the current version's trayspool.exe with args through
// start. Only after an update (--after-update) does it call wait, for the old version to quit,
// and then Cleanup; any other launch may run while TraySpool runs and is updating itself.
func Launch(root string, args []string, start func(name string, args ...string) error, wait func()) error {
	current, err := ReadCurrent(root)
	if err != nil {
		return err
	}
	if err := start(AppExe(root, current), args...); err != nil {
		return err
	}
	if slices.Contains(args, "--after-update") {
		wait()
		Cleanup(root, current)
	}
	return nil
}

// newer reports whether version a is newer than b; both are "X.Y.Z".
func newer(a, b string) bool {
	pa, errA := parseVersion(a)
	pb, errB := parseVersion(b)
	if errA != nil || errB != nil {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parseVersion(v string) ([3]uint64, error) {
	var p [3]uint64
	if !versionRe.MatchString(v) {
		return p, errors.New("not a version")
	}
	for i, s := range strings.Split(v, ".") {
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return p, err
		}
		p[i] = n
	}
	return p, nil
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
