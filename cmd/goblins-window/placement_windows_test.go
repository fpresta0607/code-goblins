package main

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

// centred is where Wails puts a window of width by height physical pixels on
// a work area once it opens: w32.CenterWindow's own arithmetic.
func centred(work w32.RECT, width, height int32) w32.RECT {
	left := work.Left + (work.Right-work.Left)/2 - width/2
	top := work.Top + (work.Bottom-work.Top)/2 - height/2
	return w32.RECT{Left: left, Top: top, Right: left + width, Bottom: top + height}
}

func inside(window, work w32.RECT) bool {
	return window.Left >= work.Left && window.Top >= work.Top && window.Right <= work.Right && window.Bottom <= work.Bottom
}

// The window's size, read from the work area of the screen it opens on and
// scaled to physical pixels as Wails scales it, rounded up, then centred there
// as Wails centres it, lies inside that work area wherever the taskbar sits,
// at any scale and on a screen left of the primary (#3338). On the screen of
// #3338, 1920 by 1200 at 125 percent with the taskbar along the bottom, it
// fills the work area exactly.
func TestTheWindowOpensInsideTheWorkAreaOnEveryTaskbarEdgeAndScale(t *testing.T) {
	for _, test := range []struct {
		name  string
		work  w32.RECT
		dpi   int
		exact *w32.RECT
	}{
		{name: "the screen of #3338, 1920 by 1200 at 125 percent, taskbar along the bottom", work: w32.RECT{Right: 1920, Bottom: 1140}, dpi: 120, exact: &w32.RECT{Right: 1920, Bottom: 1140}},
		{name: "1920 by 1200 at 125 percent, taskbar along the top", work: w32.RECT{Top: 60, Right: 1920, Bottom: 1200}, dpi: 120},
		{name: "1920 by 1200 at 125 percent, taskbar along the left", work: w32.RECT{Left: 76, Right: 1920, Bottom: 1200}, dpi: 120},
		{name: "1920 by 1200 at 125 percent, taskbar along the right", work: w32.RECT{Right: 1844, Bottom: 1200}, dpi: 120},
		{name: "1920 by 1080 at 150 percent, taskbar along the bottom", work: w32.RECT{Right: 1920, Bottom: 1008}, dpi: 144},
		{name: "1366 by 768 at 100 percent, taskbar along the bottom", work: w32.RECT{Right: 1366, Bottom: 720}, dpi: 96},
		{name: "2880 by 1800 at 200 percent, taskbar along the bottom", work: w32.RECT{Right: 2880, Bottom: 1704}, dpi: 192},
		{name: "3840 by 2160 at 175 percent, where the window's own size fits", work: w32.RECT{Right: 3840, Bottom: 2076}, dpi: 168},
		{name: "2560 by 1440 at 100 percent, taskbar along the left, where it fits", work: w32.RECT{Left: 48, Right: 2560, Bottom: 1440}, dpi: 96},
		{name: "a 1366 by 768 screen left of the primary, taskbar along the bottom", work: w32.RECT{Left: -1366, Right: 0, Bottom: 720}, dpi: 96},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			size := fitWorkArea(windowSize, workAreaSize(test.work, test.dpi))

			// Act
			opened := centred(test.work, int32((size.Width*test.dpi+95)/96), int32((size.Height*test.dpi+95)/96))

			// Assert
			if !inside(opened, test.work) {
				t.Errorf("a window of %v device-independent pixels opens at %+v, outside the work area %+v", size, opened, test.work)
			}
			if test.exact != nil && opened != *test.exact {
				t.Errorf("a window of %v device-independent pixels opens at %+v, want it to fill the work area, %+v", size, opened, *test.exact)
			}
		})
	}
}

// On 3 Dec 2026 the window opened at left -11, top -41, right 1931 and bottom
// 1181 on a 1920 by 1200 screen at 125 percent whose taskbar left a work area
// of 1920 by 1140 (#3338): it asked for 1600 by 1000, 2000 by 1250 pixels,
// which Windows cut to the screen and its frame, 1942 by 1222, before Wails
// centred it. A window that is never shown, opened as Wails opens the window,
// at the default place at the size the window asks for and then centred on
// its screen's work area, lies inside that work area. It shows the fault only
// on a screen the window's own size does not fit.
func TestTheWindowOpensInsideItsScreensWorkArea(t *testing.T) {
	// Arrange
	workArea, err := openingWorkArea()
	if err != nil {
		t.Fatal(err)
	}
	size := fitWorkArea(windowSize, workArea)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	previous, _, err := setThreadDpiAwarenessContext.Call(w32.DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	if previous == 0 {
		t.Fatalf("make the test's thread aware of each screen's scale, as Wails makes the window's: %v", err)
	}
	defer setThreadDpiAwarenessContext.Call(previous)
	dpi, err := screenDPI(openingMonitor())
	if err != nil {
		t.Fatal(err)
	}

	// Act: WS_OVERLAPPEDWINDOW without WS_VISIBLE, so nothing shows.
	window := w32.CreateWindowEx(0, w32.MustStringToUTF16Ptr("Static"), w32.MustStringToUTF16Ptr("Code Goblins placement test"), w32.WS_OVERLAPPEDWINDOW,
		w32.CW_USEDEFAULT, w32.CW_USEDEFAULT, size.Width*dpi/96, size.Height*dpi/96, 0, 0, w32.GetModuleHandle(""), nil)
	if window == 0 {
		t.Fatal("create the test's window")
	}
	defer w32.DestroyWindow(window)
	w32.CenterWindow(window)

	// Assert
	opened := w32.GetWindowRect(window)
	info := w32.MONITORINFO{CbSize: uint32(unsafe.Sizeof(w32.MONITORINFO{}))}
	if !w32.GetMonitorInfo(w32.MonitorFromWindow(window, w32.MONITOR_DEFAULTTOPRIMARY), &info) {
		t.Fatal("read the test window's screen")
	}
	if !inside(*opened, info.RcWork) {
		t.Errorf("the window opened at %+v, outside its screen's work area %+v, as %v device-independent pixels at %d DPI", *opened, info.RcWork, size, dpi)
	}
}
