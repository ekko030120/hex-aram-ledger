//go:build windows

package hud

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"hex-aram-assistant/internal/cloud"
)

// HUDSoloRow represents one ranked participant in ModeSolo post-game HUD rendering.
type HUDSoloRow struct {
	Rank         int    `json:"rank"`
	Name         string `json:"name"`
	ChampionName string `json:"championName,omitempty"`
	Kills        int    `json:"kills"`
	Deaths       int    `json:"deaths"`
	Assists      int    `json:"assists"`
	RawDamage    int    `json:"rawDamage"`
	ScoredDamage int64  `json:"scoredDamage"`
	IsWinner     bool   `json:"isWinner,omitempty"`
}

// HUDState is the lightweight view model rendered by the native always-on-top HUD window.
type HUDState struct {
	RoomCode        string                      `json:"roomCode"`
	LCUStatus       string                      `json:"lcuStatus"`
	Phase           string                      `json:"phase"`
	MatchMode       string                      `json:"matchMode,omitempty"`
	OfflineCheckout bool                        `json:"offlineCheckout,omitempty"`
	LiveCloudPaused bool                        `json:"liveCloudPaused,omitempty"`
	WinnerSummary   string                      `json:"winnerSummary,omitempty"`
	BannedAlert     string                      `json:"bannedAlert,omitempty"`
	Live            *cloud.LiveTelemetryPayload `json:"live,omitempty"`
	LastIngest      *cloud.MatchIngestPayload   `json:"lastIngest,omitempty"`
	SoloRows        []HUDSoloRow                `json:"soloRows,omitempty"`
	StatusDetail    string                      `json:"statusDetail"`
	SetupTitle      string                      `json:"setupTitle,omitempty"`  // e.g. "当前模式 2+2 · 已抽签锁定"
	SetupGroups     string                      `json:"setupGroups,omitempty"` // e.g. "A 张三/李四 | B 王五/赵六 | 场外 小七"
}

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetModuleHandleW           = modKernel32.NewProc("GetModuleHandleW")
	procRtlMoveMemory              = modKernel32.NewProc("RtlMoveMemory")
	procSetProcessDPIAware         = modUser32.NewProc("SetProcessDPIAware")
	procRegisterClassExW           = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW            = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow              = modUser32.NewProc("DestroyWindow")
	procShowWindow                 = modUser32.NewProc("ShowWindow")
	procSetWindowPos               = modUser32.NewProc("SetWindowPos")
	procSetLayeredWindowAttributes = modUser32.NewProc("SetLayeredWindowAttributes")
	procDefWindowProcW             = modUser32.NewProc("DefWindowProcW")
	procGetMessageW                = modUser32.NewProc("GetMessageW")
	procTranslateMessage           = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW           = modUser32.NewProc("DispatchMessageW")
	procPostMessageW               = modUser32.NewProc("PostMessageW")
	procPostQuitMessage            = modUser32.NewProc("PostQuitMessage")
	procInvalidateRect             = modUser32.NewProc("InvalidateRect")
	procBeginPaint                 = modUser32.NewProc("BeginPaint")
	procEndPaint                   = modUser32.NewProc("EndPaint")
	procGetClientRect              = modUser32.NewProc("GetClientRect")
	procFillRect                   = modUser32.NewProc("FillRect")
	procFrameRect                  = modUser32.NewProc("FrameRect")
	procDrawTextW                  = modUser32.NewProc("DrawTextW")
	procLoadCursorW                = modUser32.NewProc("LoadCursorW")
	procGetSystemMetrics           = modUser32.NewProc("GetSystemMetrics")
	procSystemParametersInfoW      = modUser32.NewProc("SystemParametersInfoW")
	procScreenToClient             = modUser32.NewProc("ScreenToClient")
	procGetDC                      = modUser32.NewProc("GetDC")
	procReleaseDC                  = modUser32.NewProc("ReleaseDC")

	procCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = modGdi32.NewProc("SelectObject")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procDeleteDC               = modGdi32.NewProc("DeleteDC")
	procBitBlt                 = modGdi32.NewProc("BitBlt")
	procCreateSolidBrush       = modGdi32.NewProc("CreateSolidBrush")
	procCreateFontIndirectW    = modGdi32.NewProc("CreateFontIndirectW")
	procSetBkMode              = modGdi32.NewProc("SetBkMode")
	procSetTextColor           = modGdi32.NewProc("SetTextColor")
	procGetDeviceCaps          = modGdi32.NewProc("GetDeviceCaps")
)

const (
	wsPopup          = 0x80000000
	wsExTopmost      = 0x00000008
	wsExToolWindow   = 0x00000080
	wsExLayered      = 0x00080000
	wsExNoActivate   = 0x08000000
	lwaAlpha         = 0x00000002
	swHide           = 0
	swShowNoActivate = 4
	hwndTopmost      = ^uintptr(0) // (HWND)-1
	swpNoMove        = 0x0002
	swpNoSize        = 0x0001
	swpNoActivate    = 0x0010
	idcArrow         = 32512
	smCxScreen       = 0
	smCyScreen       = 1
	spiGetWorkArea   = 0x0030
	srccopy          = 0x00CC0020
	transparentBk    = 1

	wmDestroy    = 0x0002
	wmPaint      = 0x000F
	wmEraseBkgnd = 0x0014
	wmNCHitTest  = 0x0084
	wmLButtonUp  = 0x0202
	wmDPIChanged = 0x02E0
	wmAppRefresh = 0x8001
	wmAppShow    = 0x8002
	wmAppHide    = 0x8003
	wmAppQuit    = 0x8004

	htClient  = 1
	htCaption = 2

	dtLeft        = 0x0000
	dtRight       = 0x0002
	dtVCenter     = 0x0004
	dtSingleLine  = 0x0020
	dtEndEllipsis = 0x8000
	logPixelsX    = 88

	hudBaseWidth  = 410
	hudBaseHeight = 258
)

type point struct {
	X, Y int32
}

type rect struct {
	Left, Top, Right, Bottom int32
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

type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     rect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type logFontW struct {
	Height         int32
	Width          int32
	Escapement     int32
	Orientation    int32
	Weight         int32
	Italic         uint8
	Underline      uint8
	StrikeOut      uint8
	CharSet        uint8
	OutPrecision   uint8
	ClipPrecision  uint8
	Quality        uint8
	PitchAndFamily uint8
	FaceName       [32]uint16
}

func rgb(r, g, b byte) uintptr {
	return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16
}

// Controller manages the native Win32 Always-On-Top compact HUD overlay.
type Controller struct {
	mu      sync.RWMutex
	state   HUDState
	hwnd    uintptr
	dpi     int32
	visible bool
	started bool
	ready   chan struct{}
	done    chan struct{}
}

var (
	activeHUDMu sync.Mutex
	activeHUD   *Controller
)

func NewController() *Controller {
	return &Controller{
		dpi:   96,
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}
}

func scalePx(px int32, dpi int32) int32 {
	if dpi <= 96 {
		return px
	}
	return int32(math.Round(float64(px) * float64(dpi) / 96.0))
}

func querySystemDPI() int32 {
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return 96
	}
	defer procReleaseDC.Call(0, hdc)
	dpi, _, _ := procGetDeviceCaps.Call(hdc, logPixelsX)
	if dpi < 96 || dpi > 384 {
		return 96
	}
	return int32(dpi)
}

func queryPrimaryWorkArea() rect {
	var wa rect
	r1, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	if r1 != 0 && wa.Right > wa.Left && wa.Bottom > wa.Top {
		return wa
	}
	screenW, _, _ := procGetSystemMetrics.Call(smCxScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if screenW == 0 {
		screenW = 1280
	}
	if screenH == 0 {
		screenH = 720
	}
	return rect{Left: 0, Top: 0, Right: int32(screenW), Bottom: int32(screenH)}
}

func computeInitialHUDRect(wa rect, dpi int32) (posX, posY, winW, winH int32) {
	winW = scalePx(hudBaseWidth, dpi)
	winH = scalePx(hudBaseHeight, dpi)
	availW := wa.Right - wa.Left
	availH := wa.Bottom - wa.Top
	marginX := scalePx(24, dpi)
	marginY := scalePx(72, dpi)
	if availW > 0 && winW > availW-16 {
		winW = availW - 16
		if winW < 280 {
			winW = 280
		}
	}
	if availH > 0 && winH > availH-16 {
		winH = availH - 16
		if winH < 180 {
			winH = 180
		}
	}
	posX = wa.Right - winW - marginX
	if posX < wa.Left+8 {
		posX = wa.Left + 8
	}
	posY = wa.Top + marginY
	if posY+winH > wa.Bottom-8 {
		posY = wa.Bottom - winH - 8
		if posY < wa.Top+8 {
			posY = wa.Top + 8
		}
	}
	return posX, posY, winW, winH
}

func computeDPIChangedHUDRect(suggested *rect, newDPI int32) (x, y, w, h int32, hasPos bool) {
	w = scalePx(hudBaseWidth, newDPI)
	h = scalePx(hudBaseHeight, newDPI)
	if suggested != nil {
		return suggested.Left, suggested.Top, w, h, true
	}
	return 0, 0, w, h, false
}

func (c *Controller) Start(initiallyVisible bool) {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.visible = initiallyVisible
	c.mu.Unlock()

	activeHUDMu.Lock()
	activeHUD = c
	activeHUDMu.Unlock()

	go c.runLoop(initiallyVisible)
	<-c.ready
}

func (c *Controller) IsVisible() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.visible
}

func (c *Controller) Show() {
	c.mu.Lock()
	c.visible = true
	hwnd := c.hwnd
	c.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppShow, 0, 0)
	}
}

func (c *Controller) Hide() {
	c.mu.Lock()
	c.visible = false
	hwnd := c.hwnd
	c.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppHide, 0, 0)
	}
}

func (c *Controller) Toggle() bool {
	if c.IsVisible() {
		c.Hide()
		return false
	}
	c.Show()
	return true
}

func (c *Controller) Update(st HUDState) {
	c.mu.Lock()
	c.state = st
	hwnd := c.hwnd
	vis := c.visible
	c.mu.Unlock()
	if hwnd != 0 && vis {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppRefresh, 0, 0)
	}
}

func (c *Controller) Close() {
	c.mu.RLock()
	hwnd := c.hwnd
	c.mu.RUnlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppQuit, 0, 0)
		select {
		case <-c.done:
		case <-time.After(1 * time.Second):
		}
	}
}

func (c *Controller) runLoop(initiallyVisible bool) {
	defer close(c.done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procSetProcessDPIAware.Call()
	dpi := querySystemDPI()
	wa := queryPrimaryWorkArea()
	posX, posY, winW, winH := computeInitialHUDRect(wa, dpi)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	className, _ := syscall.UTF16PtrFromString("HexAramAssistantHUDWindow")
	title, _ := syscall.UTF16PtrFromString("海克斯助手 HUD")

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(hudWndProc),
		HInstance:     hInst,
		HCursor:       cursor,
		LpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	exStyle := uintptr(wsExTopmost | wsExToolWindow | wsExLayered | wsExNoActivate)
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsPopup,
		uintptr(posX),
		uintptr(posY),
		uintptr(winW),
		uintptr(winH),
		0,
		0,
		hInst,
		0,
	)

	c.mu.Lock()
	c.hwnd = hwnd
	c.dpi = dpi
	c.mu.Unlock()
	close(c.ready)

	if hwnd == 0 {
		return
	}

	// 91% opaque dark obsidian glass
	_, _, _ = procSetLayeredWindowAttributes.Call(hwnd, 0, 232, lwaAlpha)
	if initiallyVisible {
		_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
		_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}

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

func hudWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	activeHUDMu.Lock()
	ctrl := activeHUD
	activeHUDMu.Unlock()

	switch message {
	case wmEraseBkgnd:
		return 1
	case wmAppRefresh:
		_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmAppShow:
		_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
		_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmAppHide:
		_, _, _ = procShowWindow.Call(hwnd, swHide)
		return 0
	case wmAppQuit:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmNCHitTest:
		x := int32(int16(lParam & 0xffff))
		y := int32(int16((lParam >> 16) & 0xffff))
		pt := point{X: x, Y: y}
		_, _, _ = procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		var rc rect
		_, _, _ = procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		dpi := int32(96)
		if ctrl != nil {
			ctrl.mu.RLock()
			dpi = ctrl.dpi
			ctrl.mu.RUnlock()
		}
		// Top-right close button area
		if pt.X >= rc.Right-scalePx(34, dpi) && pt.X <= rc.Right-scalePx(4, dpi) && pt.Y >= scalePx(4, dpi) && pt.Y <= scalePx(30, dpi) {
			return htClient
		}
		return htCaption
	case wmLButtonUp:
		x := int32(int16(lParam & 0xffff))
		y := int32(int16((lParam >> 16) & 0xffff))
		var rc rect
		_, _, _ = procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		dpi := int32(96)
		if ctrl != nil {
			ctrl.mu.RLock()
			dpi = ctrl.dpi
			ctrl.mu.RUnlock()
		}
		if x >= rc.Right-scalePx(34, dpi) && x <= rc.Right-scalePx(4, dpi) && y >= scalePx(4, dpi) && y <= scalePx(30, dpi) {
			if ctrl != nil {
				ctrl.Hide()
			} else {
				_, _, _ = procShowWindow.Call(hwnd, swHide)
			}
			return 0
		}
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && ctrl != nil {
			ctrl.mu.RLock()
			st := ctrl.state
			dpi := ctrl.dpi
			ctrl.mu.RUnlock()
			paintHUD(hwnd, hdc, st, dpi)
		}
		_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmDPIChanged:
		newDPI := int32(wParam & 0xffff)
		if newDPI >= 96 && newDPI <= 384 && ctrl != nil {
			ctrl.mu.Lock()
			ctrl.dpi = newDPI
			ctrl.mu.Unlock()
			var suggested *rect
			if lParam != 0 {
				var rcSuggested rect
				_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&rcSuggested)), lParam, unsafe.Sizeof(rcSuggested))
				suggested = &rcSuggested
			}
			newX, newY, newW, newH, hasPos := computeDPIChangedHUDRect(suggested, newDPI)
			flags := uintptr(swpNoActivate)
			if !hasPos {
				flags |= swpNoMove
			}
			_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(newX), uintptr(newY), uintptr(newW), uintptr(newH), flags)
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

func makeFont(height int32, weight int32) uintptr {
	var lf logFontW
	lf.Height = -height
	lf.Weight = weight
	lf.CharSet = 1 // DEFAULT_CHARSET
	lf.Quality = 5 // CLEARTYPE_QUALITY
	name := syscall.StringToUTF16("Microsoft YaHei UI")
	copy(lf.FaceName[:], name)
	h, _, _ := procCreateFontIndirectW.Call(uintptr(unsafe.Pointer(&lf)))
	return h
}

func drawTextLine(hdc uintptr, text string, left, top, right, bottom int32, color uintptr, flags uintptr) {
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return
	}
	rc := rect{Left: left, Top: top, Right: right, Bottom: bottom}
	_, _, _ = procSetTextColor.Call(hdc, color)
	_, _, _ = procDrawTextW.Call(
		hdc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&rc)),
		flags|dtSingleLine|dtVCenter|dtEndEllipsis,
	)
}

func paintHUD(hwnd, hdc uintptr, st HUDState, dpi int32) {
	s := func(v int32) int32 { return scalePx(v, dpi) }
	var rc rect
	_, _, _ = procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return
	}

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)

	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return
	}
	defer procDeleteObject.Call(bmp)

	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	defer procSelectObject.Call(memDC, oldBmp)

	_, _, _ = procSetBkMode.Call(memDC, transparentBk)

	// Warm Charcoal & Terracotta palette (cohesive with desktop UI & /hud)
	bgBrush, _, _ := procCreateSolidBrush.Call(rgb(38, 38, 36))
	defer procDeleteObject.Call(bgBrush)
	hdrBrush, _, _ := procCreateSolidBrush.Call(rgb(48, 47, 44))
	defer procDeleteObject.Call(hdrBrush)
	rowAltBrush, _, _ := procCreateSolidBrush.Call(rgb(44, 43, 40))
	defer procDeleteObject.Call(rowAltBrush)
	borderBrush, _, _ := procCreateSolidBrush.Call(rgb(217, 119, 87))
	defer procDeleteObject.Call(borderBrush)

	_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&rc)), bgBrush)
	hdrRect := rect{Left: 1, Top: 1, Right: w - 1, Bottom: s(34)}
	_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&hdrRect)), hdrBrush)
	_, _, _ = procFrameRect.Call(memDC, uintptr(unsafe.Pointer(&rc)), borderBrush)

	fontTitle := makeFont(s(14), 700)
	fontBody := makeFont(s(13), 400)
	fontSmall := makeFont(s(11), 400)
	defer procDeleteObject.Call(fontTitle)
	defer procDeleteObject.Call(fontBody)
	defer procDeleteObject.Call(fontSmall)

	oldFont, _, _ := procSelectObject.Call(memDC, fontTitle)
	defer procSelectObject.Call(memDC, oldFont)

	gold := rgb(217, 119, 87)
	ivory := rgb(244, 242, 236)
	muted := rgb(156, 152, 141)
	emerald := rgb(91, 185, 140)
	rose := rgb(224, 108, 117)

	// Header title & live badge
	headerText := "海克斯助手 HUD"
	if st.RoomCode != "" {
		headerText += " · 房号 " + st.RoomCode
	}

	isPostGame := st.Phase == "WaitingForStats" || st.Phase == "PreEndOfGame" || st.Phase == "EndOfGame"
	liveVisible := st.Live != nil && st.Live.Active && !isPostGame

	badge, badgeKind := formatHUDBadge(st, liveVisible)
	badgeColor := muted
	switch badgeKind {
	case "gold":
		badgeColor = gold
	case "emerald":
		badgeColor = emerald
	}
	headerRight := w - s(136)
	badgeLeft := w - s(142)
	if st.LiveCloudPaused && liveVisible {
		headerRight = w - s(182)
		badgeLeft = w - s(186)
	}
	drawTextLine(memDC, headerText, s(12), s(4), headerRight, s(32), gold, dtLeft)
	_, _, _ = procSelectObject.Call(memDC, fontSmall)
	drawTextLine(memDC, badge, badgeLeft, s(5), w-s(36), s(31), badgeColor, dtRight)
	drawTextLine(memDC, "×", w-s(30), s(4), w-s(8), s(30), muted, dtRight)

	// Body area
	y := s(42)
	if liveVisible && len(st.Live.Players) > 0 {
		isChampSelect := st.Live.Phase == "ChampSelect"
		// Column headers
		drawTextLine(memDC, "楼层 / 玩家(英雄)", s(12), y, s(206), y+s(18), muted, dtLeft)
		if isChampSelect {
			drawTextLine(memDC, "阶段", s(276), y, w-s(10), y+s(18), gold, dtRight)
		} else {
			drawTextLine(memDC, "K/D/A", s(208), y, s(272), y+s(18), muted, dtRight)
			metricHdr := "装备经济"
			if st.Live.DamageAvailable {
				metricHdr = "实时伤害"
			}
			drawTextLine(memDC, metricHdr, s(276), y, s(344), y+s(18), gold, dtRight)
			drawTextLine(memDC, "状态", s(348), y, w-s(10), y+s(18), muted, dtRight)
		}
		y += s(22)

		_, _, _ = procSelectObject.Call(memDC, fontBody)
		limit := len(st.Live.Players)
		if limit > 5 {
			limit = 5
		}
		for i := 0; i < limit; i++ {
			p := st.Live.Players[i]
			if i%2 == 1 {
				r := rect{Left: s(6), Top: y, Right: w - s(6), Bottom: y + s(28)}
				_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&r)), rowAltBrush)
			}
			fl := fmt.Sprintf("%dF ", i+1)
			if len(st.Live.Players) > 5 {
				if p.Team10p == "blue" {
					fl = "[蓝] "
				} else if p.Team10p == "red" {
					fl = "[红] "
				}
			} else if p.Floor > 0 {
				fl = fmt.Sprintf("%dF ", p.Floor)
			}
			label := fl + shortName(p.SummonerName)
			if p.ChampionName != "" {
				label += " (" + p.ChampionName + ")"
			}
			if isChampSelect {
				drawTextLine(memDC, label, s(12), y, s(290), y+s(28), ivory, dtLeft)
				drawTextLine(memDC, "已锁定楼层", s(292), y, w-s(10), y+s(28), gold, dtRight)
			} else {
				drawTextLine(memDC, label, s(12), y, s(206), y+s(28), ivory, dtLeft)
				kda := fmt.Sprintf("%d/%d/%d", p.Kills, p.Deaths, p.Assists)
				drawTextLine(memDC, kda, s(208), y, s(272), y+s(28), ivory, dtRight)

				valText := formatCompactNum(p.ItemGold)
				if st.Live.DamageAvailable && p.DamageDealtToChampions != nil {
					valText = formatCompactNum(*p.DamageDealtToChampions)
				}
				drawTextLine(memDC, valText, s(276), y, s(344), y+s(28), gold, dtRight)

				stText := "存活"
				stCol := emerald
				if p.Pentakills > 0 {
					stText = "五杀!"
					stCol = gold
				} else if p.IsDead {
					stText = fmt.Sprintf("复活%ds", int(math.Ceil(p.RespawnTimerSec)))
					stCol = rose
				}
				drawTextLine(memDC, stText, s(348), y, w-s(10), y+s(28), stCol, dtRight)
			}
			y += s(30)
		}
	} else if st.Phase == "Reconnect" {
		_, _, _ = procSelectObject.Call(memDC, fontBody)
		drawTextLine(memDC, "对局断线重连中，重回战场后将自动恢复实时追踪...", s(14), s(76), w-s(14), s(106), gold, dtLeft)
		_, _, _ = procSelectObject.Call(memDC, fontSmall)
		drawTextLine(memDC, "断线期间不清空好友共享房间横幅，重连成功后继续实时同步。", s(14), s(114), w-s(14), s(138), ivory, dtLeft)
		drawTextLine(memDC, "提示：请将游戏画面设为「无边框窗口」以便置顶显示", s(14), s(152), w-s(14), s(176), emerald, dtLeft)
	} else if st.LastIngest != nil && st.LastIngest.MatchOutcome == "remake" {
		_, _, _ = procSelectObject.Call(memDC, fontBody)
		drawTextLine(memDC, "本局已判定提前重开 · 自动作废", s(14), s(76), w-s(14), s(106), gold, dtLeft)
		_, _, _ = procSelectObject.Call(memDC, fontSmall)
		drawTextLine(memDC, "不计入今晚场次与胜场，已通过的个人系数原样保留。", s(14), s(114), w-s(14), s(138), ivory, dtLeft)
		drawTextLine(memDC, "返回大厅开始下一局后将自动恢复实时追踪。", s(14), s(142), w-s(14), s(166), muted, dtLeft)
	} else if st.MatchMode == "solo" && len(st.SoloRows) > 0 {
		hdrLeft := "各自为战结算 · 个人排行"
		if strings.TrimSpace(st.WinnerSummary) != "" && strings.TrimSpace(st.BannedAlert) != "" {
			hdrLeft = strings.TrimSpace(st.WinnerSummary)
		}
		drawTextLine(memDC, hdrLeft, s(12), y, s(206), y+s(18), gold, dtLeft)
		drawTextLine(memDC, "K/D/A", s(208), y, s(272), y+s(18), muted, dtRight)
		drawTextLine(memDC, "最终计分", s(276), y, s(344), y+s(18), gold, dtRight)
		drawTextLine(memDC, "原始伤害", s(348), y, w-s(10), y+s(18), muted, dtRight)
		y += s(22)

		limit := len(st.SoloRows)
		if limit > 5 {
			limit = 5
		}
		_, _, _ = procSelectObject.Call(memDC, fontBody)
		for i := 0; i < limit; i++ {
			row := st.SoloRows[i]
			if i%2 == 1 {
				r := rect{Left: s(6), Top: y, Right: w - s(6), Bottom: y + s(28)}
				_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&r)), rowAltBrush)
			}
			prefix := fmt.Sprintf("#%d ", row.Rank)
			if row.Rank <= 0 {
				prefix = fmt.Sprintf("#%d ", i+1)
			}
			label := prefix + shortName(row.Name)
			if row.ChampionName != "" {
				label += "(" + row.ChampionName + ")"
			}
			nameColor := ivory
			if row.IsWinner {
				nameColor = gold
			}
			drawTextLine(memDC, label, s(12), y, s(206), y+s(28), nameColor, dtLeft)
			drawTextLine(memDC, fmt.Sprintf("%d/%d/%d", row.Kills, row.Deaths, row.Assists), s(208), y, s(272), y+s(28), ivory, dtRight)
			drawTextLine(memDC, formatExactNum(int(row.ScoredDamage)), s(276), y, s(344), y+s(28), gold, dtRight)
			drawTextLine(memDC, formatCompactNum(row.RawDamage), s(348), y, w-s(10), y+s(28), muted, dtRight)
			y += s(30)
		}
	} else if st.LastIngest != nil && len(st.LastIngest.Players) > 0 {
		is10p := len(st.LastIngest.Players) > 5
		hdrLeft := "最近精准结算 · 伤害排行"
		if is10p {
			blueSum, redSum := 0, 0
			for _, p := range st.LastIngest.Players {
				if p.Team10p == "blue" {
					blueSum += p.Damage
				} else if p.Team10p == "red" {
					redSum += p.Damage
				}
			}
			hdrLeft = fmt.Sprintf("蓝 %s vs 红 %s · TOP5", formatCompactNum(blueSum), formatCompactNum(redSum))
		} else if strings.TrimSpace(st.WinnerSummary) != "" && strings.TrimSpace(st.BannedAlert) != "" {
			// When both winner and banned alert exist, show the 2+2+1 group winner here so
			// the footer can show the red banned-augment alert without hiding the winner!
			hdrLeft = strings.TrimSpace(st.WinnerSummary)
		}
		drawTextLine(memDC, hdrLeft, s(12), y, s(206), y+s(18), gold, dtLeft)
		drawTextLine(memDC, "K/D/A", s(208), y, s(272), y+s(18), muted, dtRight)
		drawTextLine(memDC, "精准伤害", s(276), y, s(344), y+s(18), gold, dtRight)
		drawTextLine(memDC, "承伤", s(348), y, w-s(10), y+s(18), muted, dtRight)
		y += s(22)

		sorted := make([]cloud.MatchIngestPlayer, len(st.LastIngest.Players))
		copy(sorted, st.LastIngest.Players)
		sort.SliceStable(sorted, func(i, j int) bool {
			return sorted[i].Damage > sorted[j].Damage
		})
		limit := len(sorted)
		if limit > 5 {
			limit = 5
		}
		_, _, _ = procSelectObject.Call(memDC, fontBody)
		for i := 0; i < limit; i++ {
			p := sorted[i]
			if i%2 == 1 {
				r := rect{Left: s(6), Top: y, Right: w - s(6), Bottom: y + s(28)}
				_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&r)), rowAltBrush)
			}
			prefix := fmt.Sprintf("#%d ", i+1)
			if is10p {
				if p.Team10p == "blue" {
					prefix = "[蓝] "
				} else if p.Team10p == "red" {
					prefix = "[红] "
				}
			} else if p.Floor > 0 {
				prefix = fmt.Sprintf("%dF ", p.Floor)
			}
			label := prefix + shortName(p.SummonerName)
			if p.ChampionName != "" {
				label += "(" + p.ChampionName + ")"
			}
			drawTextLine(memDC, label, s(12), y, s(206), y+s(28), ivory, dtLeft)
			drawTextLine(memDC, fmt.Sprintf("%d/%d/%d", p.Kills, p.Deaths, p.Assists), s(208), y, s(272), y+s(28), ivory, dtRight)
			drawTextLine(memDC, formatExactNum(p.Damage), s(276), y, s(344), y+s(28), gold, dtRight)
			drawTextLine(memDC, formatCompactNum(p.DamageTaken), s(348), y, w-s(10), y+s(28), muted, dtRight)
			y += s(30)
		}
	} else {
		_, _, _ = procSelectObject.Call(memDC, fontBody)
		msg1 := "等待进入极地 / 海克斯大乱斗对局..."
		if st.LCUStatus == "elevation_required" {
			msg1 = "检测到 WeGame 管理员运行，请在主面板点「管理员重启」"
		} else if st.Phase == "Reconnect" {
			msg1 = "对局断线重连中，重回战场后将自动恢复实时追踪..."
		} else if st.StatusDetail != "" {
			msg1 = st.StatusDetail
		}
		drawTextLine(memDC, msg1, s(14), s(72), w-s(14), s(102), ivory, dtLeft)
		_, _, _ = procSelectObject.Call(memDC, fontSmall)
		if strings.TrimSpace(st.SetupTitle) != "" {
			// Mirror exactly what the host picked in the main window (mode + groups).
			drawTextLine(memDC, st.SetupTitle, s(14), s(110), w-s(14), s(134), gold, dtLeft)
			drawTextLine(memDC, st.SetupGroups, s(14), s(136), w-s(14), s(160), ivory, dtLeft)
		} else {
			drawTextLine(memDC, "局中实时同步官方 KDA / 装备经济 / 复活 / 五杀", s(14), s(110), w-s(14), s(134), muted, dtLeft)
			drawTextLine(memDC, "局末零延迟精准拉取全员英雄伤害与三禁海克斯", s(14), s(136), w-s(14), s(160), gold, dtLeft)
		}
		drawTextLine(memDC, "提示：请将游戏画面设为「无边框窗口」以便置顶显示", s(14), s(168), w-s(14), s(192), emerald, dtLeft)
	}

	// Footer
	_, _, _ = procSelectObject.Call(memDC, fontSmall)
	footer := "仅官方只读接口 · 无边框窗口置顶 · 按住任意空白处拖动"
	footerColor := muted
	if st.Live != nil && st.Live.Active {
		if len(st.Live.RecentEvents) > 0 {
			footer = st.Live.RecentEvents[len(st.Live.RecentEvents)-1].Summary
			footerColor = gold
		} else if len(st.Live.Players) > 5 {
			footer = fmt.Sprintf("10人内战进行中 (共 %d 人) · 展示前 5 名，完整战绩见主面板", len(st.Live.Players))
			footerColor = muted
		}
	} else if strings.TrimSpace(st.BannedAlert) != "" {
		footer = st.BannedAlert
		if st.LastIngest != nil && len(st.LastIngest.Players) > 5 && strings.TrimSpace(st.WinnerSummary) != "" {
			footer = strings.TrimSpace(st.WinnerSummary) + " | " + st.BannedAlert
		}
		footerColor = rose
	} else if strings.TrimSpace(st.WinnerSummary) != "" {
		footer = st.WinnerSummary
		footerColor = gold
	}
	drawTextLine(memDC, footer, s(12), h-s(26), w-s(12), h-s(6), footerColor, dtLeft)

	_, _, _ = procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, srccopy)
}

func formatHUDBadge(st HUDState, liveVisible bool) (badge string, colorKind string) {
	if st.OfflineCheckout {
		return "离线结账", "gold"
	}
	if liveVisible && st.Live != nil {
		if st.Live.Phase == "ChampSelect" {
			if st.LiveCloudPaused {
				return "单排 · 仅本机", "gold"
			}
			return "选人 1F-5F", "gold"
		}
		if st.LiveCloudPaused {
			b := fmt.Sprintf("单排 · 仅本机 %02d:%02d", st.Live.GameTimeSec/60, st.Live.GameTimeSec%60)
			if st.Live.IsDemo {
				b = "演示 " + b
			}
			return b, "gold"
		}
		var b string
		if len(st.Live.Players) > 5 {
			b = fmt.Sprintf("10人 %02d:%02d", st.Live.GameTimeSec/60, st.Live.GameTimeSec%60)
		} else {
			b = fmt.Sprintf("对局 %02d:%02d", st.Live.GameTimeSec/60, st.Live.GameTimeSec%60)
		}
		if st.Live.IsDemo {
			b = "演示 " + b
		}
		return b, "emerald"
	}
	if st.Phase == "Reconnect" {
		return "重连中", "gold"
	}
	if st.LastIngest != nil && st.LastIngest.MatchOutcome == "remake" {
		return "提前重开 · 作废", "gold"
	}
	if st.MatchMode == "solo" && len(st.SoloRows) > 0 {
		return "各自为战结算", "gold"
	}
	if st.LastIngest != nil && len(st.LastIngest.Players) > 0 {
		if len(st.LastIngest.Players) > 5 {
			return "10人结算 · TOP5", "gold"
		}
		return "局末精准伤害", "gold"
	}
	if st.Phase == "ChampSelect" {
		return "选人中", "gold"
	}
	return "待机中", "muted"
}

func shortName(s string) string {
	if idx := strings.Index(s, "#"); idx > 0 {
		return s[:idx]
	}
	return s
}

func formatCompactNum(v int) string {
	if v >= 10000 {
		return fmt.Sprintf("%.1fk", float64(v)/1000.0)
	}
	return fmt.Sprintf("%d", v)
}

func formatExactNum(v int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := fmt.Sprintf("%d", v)
	n := len(s)
	if n <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	rem := n % 3
	if rem > 0 {
		out.WriteString(s[:rem])
		if n > rem {
			out.WriteByte(',')
		}
	}
	for i := rem; i < n; i += 3 {
		out.WriteString(s[i : i+3])
		if i+3 < n {
			out.WriteByte(',')
		}
	}
	return out.String()
}
