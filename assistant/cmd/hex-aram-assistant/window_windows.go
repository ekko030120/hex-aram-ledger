//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modWinKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modWinUser32   = syscall.NewLazyDLL("user32.dll")
	modWinGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modWinAdvapi32 = syscall.NewLazyDLL("advapi32.dll")

	procWinExpandEnvironmentStringsW = modWinKernel32.NewProc("ExpandEnvironmentStringsW")
	procWinSystemParametersInfoW     = modWinUser32.NewProc("SystemParametersInfoW")
	procWinGetDC                     = modWinUser32.NewProc("GetDC")
	procWinReleaseDC                 = modWinUser32.NewProc("ReleaseDC")
	procWinGetDeviceCaps             = modWinGdi32.NewProc("GetDeviceCaps")
	procWinRegOpenKeyExW             = modWinAdvapi32.NewProc("RegOpenKeyExW")
	procWinRegQueryValueExW          = modWinAdvapi32.NewProc("RegQueryValueExW")
	procWinRegCloseKey               = modWinAdvapi32.NewProc("RegCloseKey")
)

const (
	winSPIGetWorkArea   = 0x0030
	winLogPixelsX       = 88
	winHKEYCurrentUser  = uintptr(0x80000001)
	winHKEYLocalMachine = uintptr(0x80000002)
	winRegKeyRead       = 0x20019
	winRegSZ            = 1
	winRegExpandSZ      = 2
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

func queryPrimaryWorkAreaAndDPI() (workW, workH, dpi int) {
	dpi = 96
	if hdc, _, _ := procWinGetDC.Call(0); hdc != 0 {
		d, _, _ := procWinGetDeviceCaps.Call(hdc, winLogPixelsX)
		_, _, _ = procWinReleaseDC.Call(0, hdc)
		if d >= 96 && d <= 384 {
			dpi = int(d)
		}
	}
	var wa winRect
	r1, _, _ := procWinSystemParametersInfoW.Call(winSPIGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	if r1 != 0 && wa.Right > wa.Left && wa.Bottom > wa.Top {
		return int(wa.Right - wa.Left), int(wa.Bottom - wa.Top), dpi
	}
	return 1920, 1040, dpi
}

func queryAppPathRegistry(exeName string) string {
	subKey := `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\` + exeName
	subPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return ""
	}
	for _, root := range []uintptr{winHKEYLocalMachine, winHKEYCurrentUser} {
		var hKey uintptr
		r1, _, _ := procWinRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(subPtr)), 0, winRegKeyRead, uintptr(unsafe.Pointer(&hKey)))
		if r1 != 0 || hKey == 0 {
			continue
		}
		buf := make([]uint16, 1024)
		size := uint32(len(buf) * 2)
		var valType uint32
		r2, _, _ := procWinRegQueryValueExW.Call(hKey, 0, 0, uintptr(unsafe.Pointer(&valType)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
		_, _, _ = procWinRegCloseKey.Call(hKey)
		if r2 == 0 && size >= 2 && (valType == winRegSZ || valType == winRegExpandSZ) {
			p := strings.Trim(strings.TrimSpace(syscall.UTF16ToString(buf[:size/2])), `"`)
			if valType == winRegExpandSZ && strings.Contains(p, "%") {
				p = expandAppEnvString(p)
			}
			if p != "" {
				return p
			}
		}
	}
	return ""
}

func expandAppEnvString(raw string) string {
	if raw == "" || !strings.Contains(raw, "%") {
		return raw
	}
	srcPtr, err := syscall.UTF16PtrFromString(raw)
	if err != nil {
		return raw
	}
	buf := make([]uint16, 1024)
	n, _, _ := procWinExpandEnvironmentStringsW.Call(
		uintptr(unsafe.Pointer(srcPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if n == 0 {
		return raw
	}
	if int(n) > len(buf) && n <= 32768 {
		buf = make([]uint16, n)
		n, _, _ = procWinExpandEnvironmentStringsW.Call(
			uintptr(unsafe.Pointer(srcPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
		)
	}
	if n == 0 || int(n) > len(buf) {
		return raw
	}
	return strings.Trim(strings.TrimSpace(syscall.UTF16ToString(buf[:n])), `"`)
}

func discoverChromiumCandidates() []string {
	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		p = strings.Trim(strings.TrimSpace(p), `"`)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}

	// 1. Standard Edge / Chrome locations
	if pf86 := os.Getenv("ProgramFiles(x86)"); pf86 != "" {
		add(filepath.Join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"))
		add(filepath.Join(pf86, "Google", "Chrome", "Application", "chrome.exe"))
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		add(filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"))
		add(filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"))
		add(filepath.Join(pf, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"))
	}
	if lad := os.Getenv("LocalAppData"); lad != "" {
		add(filepath.Join(lad, "Microsoft", "Edge", "Application", "msedge.exe"))
		add(filepath.Join(lad, "Google", "Chrome", "Application", "chrome.exe"))
		add(filepath.Join(lad, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"))
	}

	// 2. Windows Registry App Paths (handles D:\ or custom browser install drives)
	for _, exeName := range []string{"msedge.exe", "chrome.exe", "brave.exe"} {
		if p := queryAppPathRegistry(exeName); p != "" {
			add(p)
		}
	}

	// 3. PATH lookup
	for _, exeName := range []string{"msedge.exe", "chrome.exe", "brave.exe"} {
		if p, err := exec.LookPath(exeName); err == nil && p != "" {
			add(p)
		}
	}
	return out
}
