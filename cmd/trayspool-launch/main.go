//go:build windows

// Command trayspool-launch starts the current TraySpool version: the install root's current
// file names the app-<version> folder (update.ReadCurrent falls back to the newest one that
// holds trayspool.exe). It passes on its own arguments, removes the other versions and old
// downloads (after an update, once the old version has had time to quit), and exits. Start at sign-in and the Start-menu shortcut point here, so they keep
// working across updates.
//
// Build it as a GUI program, so no console window opens:
//
//	GOOS=windows go build -ldflags "-H windowsgui" -o trayspool-launch.exe ./cmd/trayspool-launch
package main

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/windows"

	"github.com/hmmdlthf/trayspool/update"
)

func main() {
	self, err := os.Executable()
	if err != nil {
		fatal("TraySpool can't find where it is installed: " + err.Error())
	}
	root := filepath.Dir(self)
	current, err := update.ReadCurrent(root)
	if err != nil {
		fatal("TraySpool can't start because no version of it is installed. Install TraySpool again.")
	}
	args := os.Args[1:]
	if err := update.StartDetached(update.AppExe(root, current), args...); err != nil {
		fatal("TraySpool can't start: " + err.Error())
	}
	if slices.Contains(args, "--after-update") {
		// The old version is still quitting; give it time to let go of its files.
		time.Sleep(afterUpdateWait)
	}
	update.Cleanup(root, current)
}

// afterUpdateWait is how long the launcher waits after an update before removing the old
// version: longer than the app's 15 s wait for the old one to quit.
const afterUpdateWait = 30 * time.Second

// fatal shows msg in a message box and exits; a GUI program has no console to print to.
func fatal(msg string) {
	title, _ := windows.UTF16PtrFromString("TraySpool")
	text, _ := windows.UTF16PtrFromString(msg)
	windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	os.Exit(1)
}
