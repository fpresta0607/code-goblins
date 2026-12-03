//go:build windows

package main

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// windowSize is the size the window opens at, in Wails' device-independent
// pixels, where its screen's work area holds it.
var windowSize = application.Size{Width: 1600, Height: 1000}

// startfUseMonitor marks a program the shell started from a screen's taskbar
// or Start menu: its start-up information's standard output handle then names
// that screen, where Windows opens its first window at the default place.
const startfUseMonitor = 0x400

var (
	shcore                       = windows.NewLazySystemDLL("shcore.dll")
	getDpiForMonitor             = shcore.NewProc("GetDpiForMonitor")
	setThreadDpiAwarenessContext = user32.NewProc("SetThreadDpiAwarenessContext")
)

// fitWorkArea is the size the window asks for on a screen whose work area is
// workArea, both in device-independent pixels: want, cut down to the work
// area.
func fitWorkArea(want, workArea application.Size) application.Size {
	return application.Size{Width: min(want.Width, workArea.Width), Height: min(want.Height, workArea.Height)}
}

// workAreaSize is a work area of physical pixels on a screen of dpi dots per
// inch in device-independent pixels, rounded down, so a window of that size
// is never wider or taller than the work area once Windows scales it.
func workAreaSize(work w32.RECT, dpi int) application.Size {
	return application.Size{Width: int(work.Right-work.Left) * 96 / dpi, Height: int(work.Bottom-work.Top) * 96 / dpi}
}

// openingWorkArea reads the work area of the screen the window opens on, the
// screen less its taskbar on whichever edge it sits, in device-independent
// pixels. Wails opens a window with no place of its own at the system's
// default place and centres it on that screen's work area, while Windows cuts
// a window larger than its screen down to the screen and its frame, so the
// window must ask for no more than this (#3338). It reads before Wails makes
// the program aware of each screen's scale, so it makes its own thread aware
// for the read alone.
func openingWorkArea() (application.Size, error) {
	if err := errors.Join(setThreadDpiAwarenessContext.Find(), getDpiForMonitor.Find()); err != nil {
		return application.Size{}, fmt.Errorf("read the screen's scale: %w", err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	previous, _, err := setThreadDpiAwarenessContext.Call(w32.DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	if previous == 0 {
		return application.Size{}, fmt.Errorf("read the screen's scale: %w", err)
	}
	defer setThreadDpiAwarenessContext.Call(previous)
	monitor := openingMonitor()
	info := w32.MONITORINFO{CbSize: uint32(unsafe.Sizeof(w32.MONITORINFO{}))}
	if !w32.GetMonitorInfo(monitor, &info) {
		return application.Size{}, errors.New("read the work area of the screen the window opens on")
	}
	dpi, err := screenDPI(monitor)
	if err != nil {
		return application.Size{}, err
	}
	return workAreaSize(info.RcWork, dpi), nil
}

// openingMonitor is the screen Windows opens the program's first window on at
// the default place: the one the shell named when it started the program from
// that screen's taskbar or Start menu, and otherwise the primary screen.
func openingMonitor() w32.HMONITOR {
	var startup windows.StartupInfo
	if windows.GetStartupInfo(&startup) == nil && startup.Flags&startfUseMonitor != 0 && startup.StdOutput != 0 {
		return w32.HMONITOR(startup.StdOutput)
	}
	return w32.MonitorFromPoint(0, 0, w32.MONITOR_DEFAULTTOPRIMARY)
}

// screenDPI reads the scale of a screen as Windows draws it, in dots per inch,
// 96 at 100 percent.
func screenDPI(monitor w32.HMONITOR) (int, error) {
	var dpiX, dpiY uint32
	// MDT_EFFECTIVE_DPI.
	result, _, _ := getDpiForMonitor.Call(uintptr(monitor), 0, uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY)))
	if result != 0 || dpiX == 0 {
		return 0, fmt.Errorf("read the screen's scale: HRESULT 0x%x", result)
	}
	return int(dpiX), nil
}
