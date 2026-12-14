//go:build windows

package registry

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modAdvapi32          = syscall.NewLazyDLL("advapi32.dll")
	procRegCreateKeyExW  = modAdvapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW   = modAdvapi32.NewProc("RegSetValueExW")
	procRegOpenKeyExW    = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW = modAdvapi32.NewProc("RegQueryValueExW")
	procRegCloseKey      = modAdvapi32.NewProc("RegCloseKey")
)

const (
	hkeyCurrentUser = uintptr(0x80000001)
	keyWrite        = 0x20006
	keyRead         = 0x20019
	regSZ           = 1
)

func setStringValue(hKey uintptr, name, value string) error {
	var namePtr *uint16
	if name != "" {
		p, err := syscall.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		namePtr = p
	}
	u16, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	byteLen := uint32(len(u16) * 2)
	r1, _, _ := procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(byteLen),
	)
	if r1 != 0 {
		return fmt.Errorf("RegSetValueExW failed: code %d", r1)
	}
	return nil
}

func createHKCUKey(subKey string) (uintptr, error) {
	subPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return 0, err
	}
	var hKey uintptr
	r1, _, _ := procRegCreateKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subPtr)),
		0,
		0,
		0,
		keyWrite,
		0,
		uintptr(unsafe.Pointer(&hKey)),
		0,
	)
	if r1 != 0 {
		return 0, fmt.Errorf("RegCreateKeyExW(%s) failed: code %d", subKey, r1)
	}
	return hKey, nil
}

// RegisterHexAramProtocol registers `hexaram://` under HKCU\Software\Classes\hexaram
// without requiring Administrator privileges.
func RegisterHexAramProtocol(exePath string) error {
	if strings.TrimSpace(exePath) == "" {
		p, err := os.Executable()
		if err != nil {
			return err
		}
		exePath = p
	}

	rootKey, err := createHKCUKey(`Software\Classes\hexaram`)
	if err != nil {
		return err
	}
	defer procRegCloseKey.Call(rootKey)

	if err := setStringValue(rootKey, "", "URL:Hex ARAM Assistant Protocol"); err != nil {
		return err
	}
	if err := setStringValue(rootKey, "URL Protocol", ""); err != nil {
		return err
	}

	iconKey, err := createHKCUKey(`Software\Classes\hexaram\DefaultIcon`)
	if err == nil {
		_ = setStringValue(iconKey, "", fmt.Sprintf(`"%s",0`, exePath))
		_, _, _ = procRegCloseKey.Call(iconKey)
	}

	cmdKey, err := createHKCUKey(`Software\Classes\hexaram\shell\open\command`)
	if err != nil {
		return err
	}
	defer procRegCloseKey.Call(cmdKey)

	cmdValue := fmt.Sprintf(`"%s" --uri "%%1"`, exePath)
	return setStringValue(cmdKey, "", cmdValue)
}

// IsHexAramProtocolRegistered checks whether HKCU\Software\Classes\hexaram\shell\open\command exists.
func IsHexAramProtocolRegistered() (bool, string) {
	subPtr, err := syscall.UTF16PtrFromString(`Software\Classes\hexaram\shell\open\command`)
	if err != nil {
		return false, ""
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
		return false, ""
	}
	defer procRegCloseKey.Call(hKey)

	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	var valType uint32
	r1, _, _ = procRegQueryValueExW.Call(
		hKey,
		0,
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || size == 0 {
		return false, ""
	}
	return true, syscall.UTF16ToString(buf[:size/2])
}
