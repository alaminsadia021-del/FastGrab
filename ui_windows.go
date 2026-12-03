//go:build windows

package main

import (
	"encoding/binary"
	"log"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

var (
	user32                    = syscall.NewLazyDLL("user32.dll")
	procCreateIconFromResEx   = user32.NewProc("CreateIconFromResourceEx")
	procSendMessageW          = user32.NewProc("SendMessageW")
	procShowWindow            = user32.NewProc("ShowWindow")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop      = user32.NewProc("BringWindowToTop")
	procIsIconic              = user32.NewProc("IsIconic")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
)

type rect struct{ Left, Top, Right, Bottom int32 }

// fitWindowToWorkArea sizes the window to fit the screen work area (so
// Restore Down never spills off-screen) and centers it. The user can
// still resize freely; maximize/fullscreen behaves as usual.
func fitWindowToWorkArea(w interface {
	SetSize(int, int, webview2.Hint)
	Window() unsafe.Pointer
}) {
	var wa rect
	const spiGetWorkArea = 0x0030
	r, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	workW, workH := 1280, 800
	if r != 0 && wa.Right > wa.Left && wa.Bottom > wa.Top {
		workW = int(wa.Right - wa.Left)
		workH = int(wa.Bottom - wa.Top)
	}
	winW := 1150
	if max := workW * 94 / 100; winW > max {
		winW = max
	}
	winH := 800
	if max := workH * 94 / 100; winH > max {
		winH = max
	}
	if winW < 720 {
		winW = 720
	}
	if winH < 520 {
		winH = 520
	}
	w.SetSize(720, 520, webview2.HintMin)
	w.SetSize(winW, winH, webview2.HintNone)
	if hwnd := w.Window(); hwnd != nil && r != 0 {
		x := int(wa.Left) + (workW-winW)/2
		y := int(wa.Top) + (workH-winH)/2
		const swpNoZOrder = 0x0004
		procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(x), uintptr(y), uintptr(winW), uintptr(winH), swpNoZOrder)
	}
}

var mainWindowHwnd unsafe.Pointer

// showWindow restores and foregrounds the app window.
func showWindow() {
	h := mainWindowHwnd
	if h == nil {
		return
	}
	if iconic, _, _ := procIsIconic.Call(uintptr(h)); iconic != 0 {
		procShowWindow.Call(uintptr(h), 9) // SW_RESTORE
	} else {
		procShowWindow.Call(uintptr(h), 5) // SW_SHOW
	}
	procBringWindowToTop.Call(uintptr(h))
	procSetForegroundWindow.Call(uintptr(h))
}

const (
	wmSetIcon  = 0x0080
	iconSmall  = 0
	iconBig    = 1
	lrDefault  = 0x0000
	iconVer    = 0x00030000
)

// icoEntry returns the image bytes of the ICO entry closest to want px.
func icoEntry(ico []byte, want int) []byte {
	if len(ico) < 6 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	best, bestDiff := -1, 1<<30
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(ico) {
			break
		}
		w := int(ico[off])
		if w == 0 {
			w = 256
		}
		diff := w - want
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			best, bestDiff = i, diff
		}
	}
	if best < 0 {
		return nil
	}
	off := 6 + best*16
	size := int(binary.LittleEndian.Uint32(ico[off+8:]))
	start := int(binary.LittleEndian.Uint32(ico[off+12:]))
	if start+size > len(ico) || size <= 0 {
		return nil
	}
	return ico[start : start+size]
}

func makeIcon(want int) uintptr {
	b := icoEntry(iconICO, want)
	if b == nil {
		return 0
	}
	h, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&b[0])),
		uintptr(len(b)),
		1, // fIcon = TRUE
		iconVer,
		uintptr(want), uintptr(want),
		lrDefault,
	)
	return h
}

// setWindowIcon puts the FastGrab logo on the window title bar and taskbar.
// WebView2 windows do not pick up the exe icon on their own, so set it
// explicitly with WM_SETICON.
func setWindowIcon(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	if big := makeIcon(32); big != 0 {
		procSendMessageW.Call(uintptr(hwnd), wmSetIcon, iconBig, big)
	}
	if small := makeIcon(16); small != 0 {
		procSendMessageW.Call(uintptr(hwnd), wmSetIcon, iconSmall, small)
	}
}

// runUI opens FastGrab as a native desktop window (WebView2).
// If the WebView2 runtime is unavailable it falls back to the browser.
func runUI(url string, noBrowser, browserMode bool) {
	if noBrowser {
		select {}
	}
	if browserMode {
		openBrowser(url)
		select {}
	}
	w := webview2.New(false)
	if w == nil {
		log.Printf("WebView2 unavailable, falling back to browser")
		openBrowser(url)
		select {}
	}
	defer w.Destroy()
	w.SetTitle("FastGrab — ফ্রি ডাউনলোড ম্যানেজার")
	fitWindowToWorkArea(w)
	mainWindowHwnd = w.Window()
	setWindowIcon(w.Window())
	w.Navigate(url)
	w.Run()
}
