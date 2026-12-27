//go:build windows

package tray

import (
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procShellNotifyIconW    = modShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW    = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow       = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procTranslateMessage    = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = modUser32.NewProc("DispatchMessageW")
	procPostMessageW        = modUser32.NewProc("PostMessageW")
	procPostQuitMessage     = modUser32.NewProc("PostQuitMessage")
	procLoadIconW           = modUser32.NewProc("LoadIconW")
	procCreatePopupMenu     = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW         = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu      = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu         = modUser32.NewProc("DestroyMenu")
	procGetCursorPos        = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procRegisterWindowMsgW  = modUser32.NewProc("RegisterWindowMessageW")
)

const (
	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo = 0x00000001

	idiApplication = 32512

	wmNull              = 0x0000
	wmDestroy           = 0x0002
	wmCommand           = 0x0111
	wmLButtonUp         = 0x0202
	wmRButtonUp         = 0x0205
	ninBalloonUserClick = 0x0405
	wmTrayEvent         = 0x8020
	wmTrayQuit          = 0x8021

	mfString       = 0x00000000
	mfSeparator    = 0x00000800
	tpmBottomAlign = 0x0020
	tpmLeftAlign   = 0x0000

	cmdOpenUI      = 1001
	cmdToggleHUD   = 1002
	cmdQuit        = 1003
	cmdCheckUpdate = 1004
)

type point struct {
	X, Y int32
}

type wndClassExW struct {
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

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

// notifyIconDataW matches Win32 NOTIFYICONDATAW (V2, cbSize=952 on amd64).
type notifyIconDataW struct {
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
}

type Callbacks struct {
	OnOpenUI       func()
	OnBalloonClick func()
	OnToggleHUD    func()
	OnCheckUpdate  func()
	OnQuit         func()
}

type Tray struct {
	mu                sync.Mutex
	hwnd              uintptr
	nid               notifyIconDataW
	taskbarCreatedMsg uint32
	cb                Callbacks
	ready             chan struct{}
	done              chan struct{}
}

var (
	activeTrayMu sync.Mutex
	activeTray   *Tray
)

func Start(cb Callbacks) *Tray {
	t := &Tray{
		cb:    cb,
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}
	activeTrayMu.Lock()
	activeTray = t
	activeTrayMu.Unlock()

	go t.runLoop()
	<-t.ready
	return t
}

func (t *Tray) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmTrayQuit, 0, 0)
		select {
		case <-t.done:
		case <-time.After(1 * time.Second):
		}
	}
}

func (t *Tray) runLoop() {
	defer close(t.done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("HexAramAssistantTrayWindow")
	title, _ := syscall.UTF16PtrFromString("海克斯大乱斗桌面助手")

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     hInst,
		LpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	// Register TaskbarCreated BEFORE creating the window so trayWndProc never races on taskbarCreatedMsg.
	if tbName, err := syscall.UTF16PtrFromString("TaskbarCreated"); err == nil {
		msgID, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(tbName)))
		t.mu.Lock()
		t.taskbarCreatedMsg = uint32(msgID)
		t.mu.Unlock()
	}

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)

	t.mu.Lock()
	t.hwnd = hwnd
	t.mu.Unlock()

	if hwnd == 0 {
		close(t.ready)
		return
	}

	hIcon, _, _ := procLoadIconW.Call(hInst, 1)
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, idiApplication)
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTrayEvent
	nid.HIcon = hIcon
	tip := syscall.StringToUTF16("海克斯大乱斗桌面助手 (左键打开 · 右键菜单)")
	copy(nid.SzTip[:], tip)

	t.mu.Lock()
	t.nid = nid
	t.mu.Unlock()

	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	// Signal ready only AFTER NIM_ADD completes so immediate ShowBalloon calls never race on nid.HWnd==0.
	close(t.ready)
	defer procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))

	var m msg
	for {
		r1, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r1) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func copyUTF16Bounded(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	for i := range dst {
		dst[i] = 0
	}
	// Strip embedded NUL runes so Win32 UTF-16 buffers never panic or truncate unexpectedly.
	clean := strings.ReplaceAll(s, "\x00", "")
	u16 := utf16.Encode([]rune(clean))
	maxChars := len(dst) - 1
	n := len(u16)
	if n > maxChars {
		n = maxChars
		// Avoid splitting a UTF-16 surrogate pair (high surrogate 0xD800..0xDBFF at the cut edge).
		if n > 0 && u16[n-1] >= 0xD800 && u16[n-1] <= 0xDBFF {
			n--
		}
	}
	copy(dst[:n], u16[:n])
	dst[n] = 0
}

// ShowBalloon displays a native Windows taskbar notification toast above the tray icon.
func (t *Tray) ShowBalloon(title, message string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	nid := t.nid
	t.mu.Unlock()
	if nid.HWnd == 0 {
		return
	}
	nid.UFlags = nifInfo
	nid.UVersion = 10000
	nid.DwInfoFlags = niifInfo
	copyUTF16Bounded(nid.SzInfoTitle[:], title)
	copyUTF16Bounded(nid.SzInfo[:], message)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (t *Tray) readdTrayIcon() {
	t.mu.Lock()
	nid := t.nid
	t.mu.Unlock()
	if nid.HWnd != 0 {
		_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}
}

func trayWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	activeTrayMu.Lock()
	tr := activeTray
	activeTrayMu.Unlock()

	if tr != nil {
		tr.mu.Lock()
		tbMsg := tr.taskbarCreatedMsg
		tr.mu.Unlock()
		if tbMsg != 0 && message == tbMsg {
			tr.readdTrayIcon()
			return 0
		}
	}

	switch message {
	case wmTrayQuit:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmTrayEvent:
		switch lParam {
		case wmLButtonUp:
			if tr != nil && tr.cb.OnOpenUI != nil {
				go tr.cb.OnOpenUI()
			}
			return 0
		case ninBalloonUserClick:
			if tr != nil {
				if tr.cb.OnBalloonClick != nil {
					go tr.cb.OnBalloonClick()
				} else if tr.cb.OnOpenUI != nil {
					go tr.cb.OnOpenUI()
				}
			}
			return 0
		case wmRButtonUp:
			showContextMenu(hwnd)
			return 0
		}
	case wmCommand:
		cmdID := wParam & 0xffff
		if tr != nil {
			switch cmdID {
			case cmdOpenUI:
				if tr.cb.OnOpenUI != nil {
					go tr.cb.OnOpenUI()
				}
			case cmdToggleHUD:
				if tr.cb.OnToggleHUD != nil {
					go tr.cb.OnToggleHUD()
				}
			case cmdCheckUpdate:
				if tr.cb.OnCheckUpdate != nil {
					go tr.cb.OnCheckUpdate()
				}
			case cmdQuit:
				if tr.cb.OnQuit != nil {
					go tr.cb.OnQuit()
				}
			}
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

func showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	lblOpen, _ := syscall.UTF16PtrFromString("打开控制台")
	lblHud, _ := syscall.UTF16PtrFromString("开启 / 隐藏 置顶悬浮窗 (HUD)")
	lblUpdate, _ := syscall.UTF16PtrFromString("检查更新")
	lblQuit, _ := syscall.UTF16PtrFromString("退出海克斯助手")

	_, _, _ = procAppendMenuW.Call(menu, mfString, cmdOpenUI, uintptr(unsafe.Pointer(lblOpen)))
	_, _, _ = procAppendMenuW.Call(menu, mfString, cmdToggleHUD, uintptr(unsafe.Pointer(lblHud)))
	_, _, _ = procAppendMenuW.Call(menu, mfString, cmdCheckUpdate, uintptr(unsafe.Pointer(lblUpdate)))
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(menu, mfString, cmdQuit, uintptr(unsafe.Pointer(lblQuit)))

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(menu, tpmLeftAlign|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	// Per Microsoft KB135788, post WM_NULL so popup menu dismisses cleanly when clicking outside.
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)
}
