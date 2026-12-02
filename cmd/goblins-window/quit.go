//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// quitReport reads the quit the board's Quit or goblins quit began, which
// goblins serve keeps in quit.json in the fleet's state folder at stateDir,
// and returns what it did once it ended after this window started. A quit
// that ended before, as the last one before a relaunch did, is none of this
// window's.
func quitReport(stateDir string) (string, bool) {
	started, _ := proc.StartTime(os.Getpid())
	data, err := fsx.ReadFile(filepath.Join(stateDir, "quit.json"))
	if err != nil {
		return "", false
	}
	var quit struct {
		State  string    `json:"state"`
		At     time.Time `json:"at"`
		Report string    `json:"report"`
	}
	if json.Unmarshal(data, &quit) != nil || quit.State != "ended" || !quit.At.After(started) {
		return "", false
	}
	return quit.Report, true
}

// showQuit tells the Overlord what his quit did, in a box of its own.
func showQuit(report string) {
	text, err := windows.UTF16PtrFromString(report)
	if err != nil {
		return
	}
	caption, _ := windows.UTF16PtrFromString("Code Goblins quit")
	_, _ = windows.MessageBox(0, text, caption, windows.MB_OK|windows.MB_ICONINFORMATION)
}
