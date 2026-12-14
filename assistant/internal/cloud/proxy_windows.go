//go:build windows

package cloud

import (
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modAdvapi32          = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW    = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW = modAdvapi32.NewProc("RegQueryValueExW")
	procRegCloseKey      = modAdvapi32.NewProc("RegCloseKey")
)

const (
	hkeyCurrentUser = uintptr(0x80000001)
	keyRead         = 0x20019
	regSZ           = 1
	regDword        = 4
)

func readWindowsSystemProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	subPtr, err := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	if err != nil {
		return nil, nil
	}
	var hKey uintptr
	r1, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subPtr)),
		0,
		keyRead,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r1 != 0 {
		return nil, nil
	}
	defer procRegCloseKey.Call(hKey)

	// Check ProxyEnable DWORD == 1
	enPtr, _ := syscall.UTF16PtrFromString("ProxyEnable")
	var valType uint32
	var enabled uint32
	size := uint32(unsafe.Sizeof(enabled))
	r1, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(enPtr)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&enabled)),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || valType != regDword || enabled == 0 {
		return nil, nil
	}

	// Read ProxyServer REG_SZ
	srvPtr, _ := syscall.UTF16PtrFromString("ProxyServer")
	buf := make([]uint16, 1024)
	bufBytes := uint32(len(buf) * 2)
	r1, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(srvPtr)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bufBytes)),
	)
	if r1 != 0 || bufBytes == 0 {
		return nil, nil
	}
	proxyRaw := strings.TrimSpace(syscall.UTF16ToString(buf[:bufBytes/2]))
	return parseWindowsProxyServer(proxyRaw, req.URL.Scheme), nil
}
