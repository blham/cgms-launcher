//go:build windows

package main

// 2.1.5 알림 칸(트레이) 아이콘 + 윈도우 알림. 창을 닫아도 런처가 아이콘으로 남아 탈취 시간 · 월드 보스 · 광맥을 알려 줌.
// 아이콘을 누르면 창, 알림을 누르면 출정(게임 켜기), 오른쪽 클릭 메뉴로 끄기.

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmTray          = 0x8000 + 1 // WM_APP+1
	ninSelect       = 0x0400     // WM_USER
	ninBalloonClick = 0x0400 + 5
	wmLButtonUp     = 0x0202
	wmLButtonDbl    = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B
	wmCommand       = 0x0111
	wmDestroy       = 0x0002
	nimAdd          = 0
	nimModify       = 1
	nimDelete       = 2
	nimSetVersion   = 4
	nifMessage      = 1
	nifIcon         = 2
	nifTip          = 4
	nifInfo         = 0x10
	niifInfo        = 1
	niifLargeIcon   = 0x20
)

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type trayMsg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	kernel32t            = windows.NewLazySystemDLL("kernel32.dll")
	procShellNotifyIcon  = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClassEx  = user32.NewProc("RegisterClassExW")
	procCreateWindowEx   = user32.NewProc("CreateWindowExW")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procGetMessage       = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessage  = user32.NewProc("DispatchMessageW")
	procLoadImage        = user32.NewProc("LoadImageW")
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procAppendMenu       = user32.NewProc("AppendMenuW")
	procTrackPopupMenu   = user32.NewProc("TrackPopupMenu")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procPostMessage      = user32.NewProc("PostMessageW")
	procGetModuleHandle  = kernel32t.NewProc("GetModuleHandleW")

	trayMu     sync.Mutex
	trayHwnd   uintptr
	trayNid    notifyIconData
	trayOn     bool
	trayAction string // 마지막 알림을 눌렀을 때: "play" | "open"
)

func traySupported() bool { return true }

func utf16Fill(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = append(u[:len(dst)-1], 0)
	}
	copy(dst, u)
}

// 알림 칸 아이콘을 띄움 (한 번만)
func startTray() {
	trayMu.Lock()
	if trayOn {
		trayMu.Unlock()
		return
	}
	trayOn = true
	trayMu.Unlock()
	ready := make(chan bool, 1)
	go func() {
		runtime.LockOSThread()
		hinst, _, _ := procGetModuleHandle.Call(0)
		cls, _ := windows.UTF16PtrFromString("AsiaWarTray")
		wc := wndClassEx{LpfnWndProc: windows.NewCallback(trayProc), HInstance: hinst, LpszClassName: cls}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
		// HWND_MESSAGE(-3): 보이지 않는 메시지 전용 창
		h, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)), 0, 0, 0, 0, 0, ^uintptr(2), 0, hinst, 0)
		if h == 0 {
			logger.Printf("알림 칸 아이콘을 못 만듦: %v", err)
			ready <- false
			return
		}
		icon, _, _ := procLoadImage.Call(hinst, 1, 1 /*IMAGE_ICON*/, 0, 0, 0x40|0x8000 /*LR_DEFAULTSIZE|LR_SHARED*/)
		trayMu.Lock()
		trayHwnd = h
		trayNid = notifyIconData{HWnd: h, UID: 1, UFlags: nifMessage | nifIcon | nifTip, UCallbackMessage: wmTray, HIcon: icon}
		trayNid.CbSize = uint32(unsafe.Sizeof(trayNid))
		utf16Fill(trayNid.SzTip[:], appName+" — 누르면 열려요")
		procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&trayNid)))
		trayNid.UVersion = 4
		procShellNotifyIcon.Call(nimSetVersion, uintptr(unsafe.Pointer(&trayNid)))
		trayMu.Unlock()
		ready <- true
		var m trayMsg
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	if <-ready {
		logger.Printf("알림 칸 아이콘 켬")
	}
}

func stopTray() {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayHwnd != 0 {
		procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&trayNid)))
	}
}

// 윈도우 알림 (알림 칸 풍선 → 윈도우 10 · 11 은 알림 센터 알림으로 보임)
func trayNotify(title, text, action string) {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayHwnd == 0 {
		return
	}
	trayAction = action
	n := trayNid
	n.UFlags = nifInfo
	utf16Fill(n.SzInfoTitle[:], title)
	utf16Fill(n.SzInfo[:], text)
	n.DwInfoFlags = niifInfo | niifLargeIcon
	procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&n)))
	logger.Printf("알림: %s — %s", title, text)
}

const (
	menuOpen = 1 + iota
	menuPlay
	menuMute
	menuQuit
)

func trayProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmTray:
		switch lparam & 0xFFFF { // NOTIFYICON_VERSION_4: 아래 16비트가 일
		case wmLButtonUp, wmLButtonDbl, ninSelect:
			go showLauncherWindow()
		case ninBalloonClick:
			trayMu.Lock()
			a := trayAction
			trayMu.Unlock()
			go func() {
				showLauncherWindow()
				if a == "play" && !gameRunning() {
					play()
				}
			}()
		case wmRButtonUp, wmContextMenu:
			trayMenu(hwnd)
		}
		return 0
	case wmCommand:
		switch wparam & 0xFFFF {
		case menuOpen:
			go showLauncherWindow()
		case menuPlay:
			go func() { showLauncherWindow(); play() }()
		case menuMute:
			cfgMu.Lock()
			cfg.NoAlerts = !cfg.NoAlerts
			cfgMu.Unlock()
			saveConfig()
		case menuQuit:
			stopTray()
			go quitLauncher(0)
		}
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wparam, lparam)
	return r
}

func trayMenu(hwnd uintptr) {
	m, _, _ := procCreatePopupMenu.Call()
	add := func(id int, s string, flags uintptr) {
		p, _ := windows.UTF16PtrFromString(s)
		procAppendMenu.Call(m, flags, uintptr(id), uintptr(unsafe.Pointer(p)))
	}
	cfgMu.Lock()
	muted := cfg.NoAlerts
	cfgMu.Unlock()
	add(menuOpen, "런처 열기", 0)
	if !gameRunning() {
		add(menuPlay, "출정 (게임 켜기)", 0)
	}
	mute := "전쟁 알림 끄기"
	if muted {
		mute = "전쟁 알림 켜기"
	}
	add(menuMute, mute, 0)
	procAppendMenu.Call(m, 0x800 /*MF_SEPARATOR*/, 0, 0)
	add(menuQuit, fmt.Sprintf("%s 끄기", appName), 0)
	var pt struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForeground.Call(hwnd) // 메뉴 밖을 누르면 닫히게
	procTrackPopupMenu.Call(m, 0x20 /*TPM_RIGHTALIGN*/, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	procPostMessage.Call(hwnd, 0, 0, 0)
	procDestroyMenu.Call(m)
}
