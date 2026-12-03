package main

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
)

// The window asks for the size it opens at, cut down to the work area of the
// screen it opens on, in Wails' device-independent pixels, wherever the
// taskbar sits and whatever the screen's scale (#3338).
func TestTheWindowsSizeFitsTheWorkAreaItOpensOn(t *testing.T) {
	for _, test := range []struct {
		name     string
		workArea application.Size
		want     application.Size
	}{
		{name: "the screen of #3338: 1920 by 1200 at 125 percent, a taskbar along the bottom", workArea: application.Size{Width: 1536, Height: 912}, want: application.Size{Width: 1536, Height: 912}},
		{name: "a 1920 by 1080 screen at 150 percent, a taskbar along the left", workArea: application.Size{Width: 1240, Height: 720}, want: application.Size{Width: 1240, Height: 720}},
		{name: "a 1366 by 768 screen at 100 percent", workArea: application.Size{Width: 1366, Height: 720}, want: application.Size{Width: 1366, Height: 720}},
		{name: "a wide screen that is short of the height alone", workArea: application.Size{Width: 3440, Height: 952}, want: application.Size{Width: 1600, Height: 952}},
		{name: "a 2560 by 1440 screen at 100 percent, where it fits", workArea: application.Size{Width: 2560, Height: 1392}, want: windowSize},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got := fitWorkArea(windowSize, test.workArea)

			// Assert
			if got != test.want {
				t.Errorf("fitWorkArea(%v, %v) = %v, want %v", windowSize, test.workArea, got, test.want)
			}
		})
	}
}

// On 3 Dec 2026 the window opened at left -11, top -41, right 1931 and bottom
// 1181 on a 1920 by 1200 screen at 125 percent whose taskbar left a work area
// of 1920 by 1140 (#3338): it asked for 1600 by 1000, 2000 by 1250 pixels,
// which Windows cut to the screen and its frame, 1942 by 1222, and Wails
// centred that on the work area, its title bar above the screen and its page
// under the taskbar. A scratch window opened as Wails opens the window, at
// the system's default place at the size it asks for and then centred on its
// screen's work area, lies inside that work area. It shows the fault only on
// a screen the window's own size does not fit, as the CI runners' is.
func TestTheWindowOpensInsideItsScreensWorkArea(t *testing.T) {
	// Arrange
	workArea, err := primaryWorkArea()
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
	dpi, err := screenDPI(w32.MonitorFromPoint(0, 0, w32.MONITOR_DEFAULTTOPRIMARY))
	if err != nil {
		t.Fatal(err)
	}

	// Act
	window := w32.CreateWindowEx(0, w32.MustStringToUTF16Ptr("Static"), w32.MustStringToUTF16Ptr("Code Goblins placement test"), w32.WS_OVERLAPPEDWINDOW,
		w32.CW_USEDEFAULT, w32.CW_USEDEFAULT, size.Width*dpi/96, size.Height*dpi/96, 0, 0, w32.GetModuleHandle(""), nil)
	if window == 0 {
		t.Fatal("create the scratch window")
	}
	defer w32.DestroyWindow(window)
	w32.CenterWindow(window)

	// Assert
	opened := w32.GetWindowRect(window)
	info := w32.MONITORINFO{CbSize: uint32(unsafe.Sizeof(w32.MONITORINFO{}))}
	if !w32.GetMonitorInfo(w32.MonitorFromWindow(window, w32.MONITOR_DEFAULTTOPRIMARY), &info) {
		t.Fatal("read the scratch window's screen")
	}
	work := info.RcWork
	if opened.Left < work.Left || opened.Top < work.Top || opened.Right > work.Right || opened.Bottom > work.Bottom {
		t.Errorf("the window opened at left %d, top %d, right %d, bottom %d, outside its screen's work area, left %d, top %d, right %d, bottom %d, as %v device-independent pixels at %d DPI",
			opened.Left, opened.Top, opened.Right, opened.Bottom, work.Left, work.Top, work.Right, work.Bottom, size, dpi)
	}
}
