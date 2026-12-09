//go:build windows

package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

//go:embed icon.ico
var embeddedIconICO []byte

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetModuleHandleW       = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW       = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW        = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow          = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW         = modUser32.NewProc("DefWindowProcW")
	procGetMessageW            = modUser32.NewProc("GetMessageW")
	procTranslateMessage       = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW       = modUser32.NewProc("DispatchMessageW")
	procPostMessageW           = modUser32.NewProc("PostMessageW")
	procPostQuitMessage        = modUser32.NewProc("PostQuitMessage")
	procRegisterWindowMessageW = modUser32.NewProc("RegisterWindowMessageW")
	procLoadIconW              = modUser32.NewProc("LoadIconW")
	procCreateIconFromResEx    = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon            = modUser32.NewProc("DestroyIcon")
	procCreatePopupMenu        = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW            = modUser32.NewProc("AppendMenuW")
	procDestroyMenu            = modUser32.NewProc("DestroyMenu")
	procTrackPopupMenu         = modUser32.NewProc("TrackPopupMenu")
	procSetForegroundWindow    = modUser32.NewProc("SetForegroundWindow")
	procGetCursorPos           = modUser32.NewProc("GetCursorPos")
	procShellNotifyIconW       = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW          = modShell32.NewProc("ShellExecuteW")
)

const (
	wmNull          = 0x0000
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmCommand       = 0x0111
	wmContextMenu   = 0x007B
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmApp           = 0x8000
	wmTrayCallback  = wmApp + 1

	nimAdd     = 0x00000000
	nimDelete  = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString       = 0x00000000
	mfSeparator    = 0x00000800
	tpmLeftAlign   = 0x0000
	tpmBottomAlign = 0x0020
	tpmRightButton = 0x0002

	swShowNormal   = 1
	idiApplication = 32512
	wsOverlapped   = 0x00000000

	menuIDOpen  = 1001
	menuIDLocal = 1002
	menuIDQuit  = 1003
)

type winPoint struct {
	x, y int32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

type winTrayState struct {
	mu               sync.Mutex
	cfg              trayConfig
	cancel           context.CancelFunc
	hwnd             uintptr
	hIcon            uintptr
	customIcon       bool
	wmTaskbarCreated uint32
}

var activeWinTray *winTrayState

func runTray(ctx context.Context, cancel context.CancelFunc, cfg trayConfig) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	state := &winTrayState{cfg: cfg, cancel: cancel}
	activeWinTray = state
	defer func() { activeWinTray = nil }()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("CastBridgeTrayWnd")
	wndTitle, _ := syscall.UTF16PtrFromString("Cast Bridge")

	taskbarMsgName, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarMsgName)))
	state.wmTaskbarCreated = uint32(msgID)

	hIcon, custom := loadEmbeddedICO(embeddedIconICO)
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, idiApplication)
	}
	state.hIcon = hIcon
	state.customIcon = custom
	defer func() {
		if state.customIcon && state.hIcon != 0 {
			_, _, _ = procDestroyIcon.Call(state.hIcon)
		}
	}()

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		hIcon:         hIcon,
		hIconSm:       hIcon,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(wndTitle)),
		wsOverlapped,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		<-ctx.Done()
		return
	}
	state.hwnd = hwnd

	addTrayIcon(hwnd, hIcon, cfg.Tooltip)
	defer removeTrayIcon(hwnd)

	doneWatcher := make(chan struct{})
	defer close(doneWatcher)
	go func() {
		select {
		case <-ctx.Done():
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		case <-doneWatcher:
		}
	}()

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	cancel()
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	st := activeWinTray
	if st != nil && st.wmTaskbarCreated != 0 && msg == st.wmTaskbarCreated {
		addTrayIcon(hwnd, st.hIcon, st.cfg.Tooltip)
		return 0
	}

	switch msg {
	case wmTrayCallback:
		switch uint32(lParam) {
		case wmLButtonDblClk:
			if st != nil {
				openBrowser(st.cfg.OpenURL)
			}
		case wmRButtonUp, wmContextMenu:
			showTrayMenu(hwnd)
		}
		return 0

	case wmCommand:
		switch uint16(wParam & 0xffff) {
		case menuIDOpen:
			if st != nil {
				openBrowser(st.cfg.OpenURL)
			}
		case menuIDLocal:
			if st != nil {
				openBrowser(st.cfg.LocalURL)
			}
		case menuIDQuit:
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
		return 0

	case wmClose:
		removeTrayIcon(hwnd)
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func addTrayIcon(hwnd, hIcon uintptr, tooltip string) {
	if tooltip == "" {
		tooltip = "Cast Bridge"
	}
	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             hwnd,
		uID:              1,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayCallback,
		hIcon:            hIcon,
	}
	if utf16, err := syscall.UTF16FromString(tooltip); err == nil {
		copy(nid.szTip[:len(nid.szTip)-1], utf16)
	}
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func removeTrayIcon(hwnd uintptr) {
	nid := notifyIconDataW{
		cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:   hwnd,
		uID:    1,
	}
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func showTrayMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendMenuItem(hMenu, mfString, menuIDOpen, "Open")
	appendMenuItem(hMenu, mfString, menuIDLocal, "Local")
	_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendMenuItem(hMenu, mfString, menuIDQuit, "Quit")

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(
		hMenu,
		tpmLeftAlign|tpmBottomAlign|tpmRightButton,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)
}

func appendMenuItem(hMenu uintptr, flags, id uintptr, label string) {
	text, err := syscall.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(text)))
}

// loadEmbeddedICO extracts the best 32x32 (or closest) icon image from a raw
// .ico file buffer and creates a Win32 HICON via CreateIconFromResourceEx.
func loadEmbeddedICO(data []byte) (uintptr, bool) {
	if len(data) < 6 {
		return 0, false
	}
	resType := binary.LittleEndian.Uint16(data[2:4])
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if resType != 1 || count <= 0 || len(data) < 6+count*16 {
		return 0, false
	}

	bestIdx := -1
	bestScore := -1
	for i := 0; i < count; i++ {
		base := 6 + i*16
		w := int(data[base])
		if w == 0 {
			w = 256
		}
		size := int(binary.LittleEndian.Uint32(data[base+8 : base+12]))
		offset := int(binary.LittleEndian.Uint32(data[base+12 : base+16]))
		if size <= 0 || offset < 0 || offset+size > len(data) {
			continue
		}
		score := 0
		switch {
		case w == 32:
			score = 1000
		case w == 48 || w == 64:
			score = 800
		case w == 16:
			score = 700
		default:
			score = 500 - absInt(w-32)
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return 0, false
	}

	base := 6 + bestIdx*16
	size := binary.LittleEndian.Uint32(data[base+8 : base+12])
	offset := binary.LittleEndian.Uint32(data[base+12 : base+16])
	img := data[offset : offset+size]
	hIcon, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&img[0])),
		uintptr(len(img)),
		1,          // fIcon = TRUE
		0x00030000, // ver = 3.0
		32,
		32,
		0,
	)
	return hIcon, hIcon != 0
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func openBrowser(rawURL string) {
	if rawURL == "" {
		return
	}
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	target, err := syscall.UTF16PtrFromString(rawURL)
	if err != nil {
		return
	}
	_, _, _ = procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		swShowNormal,
	)
}
