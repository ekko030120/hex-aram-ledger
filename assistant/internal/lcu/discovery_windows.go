//go:build windows

package lcu

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modNtdll    = syscall.NewLazyDLL("ntdll.dll")

	procCreateToolhelp32Snapshot   = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW            = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW             = modKernel32.NewProc("Process32NextW")
	procQueryFullProcessImageNameW = modKernel32.NewProc("QueryFullProcessImageNameW")
	procExpandEnvironmentStringsW  = modKernel32.NewProc("ExpandEnvironmentStringsW")
	procOpenProcessToken           = modAdvapi32.NewProc("OpenProcessToken")
	procGetTokenInformation        = modAdvapi32.NewProc("GetTokenInformation")
	procRegOpenKeyExW              = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW           = modAdvapi32.NewProc("RegQueryValueExW")
	procRegCloseKey                = modAdvapi32.NewProc("RegCloseKey")
	procShellExecuteW              = modShell32.NewProc("ShellExecuteW")
	procNtQueryInformationProcess  = modNtdll.NewProc("NtQueryInformationProcess")
)

const (
	th32csSnapProcess              = 0x00000002
	processQueryLimitedInformation = 0x1000
	processCommandLineInformation  = 60
	tokenQuery                     = 0x0008
	tokenElevationInfoClass        = 20
	createNoWindow                 = 0x08000000
	swShowNormal                   = 1

	hkeyCurrentUser  = uintptr(0x80000001)
	hkeyLocalMachine = uintptr(0x80000002)
	regKeyRead       = 0x20019
	regSZ            = 1
	regExpandSZ      = 2

	ntStatusSuccess            = 0x00000000
	ntStatusBufferOverflow     = 0x80000005
	ntStatusInfoLengthMismatch = 0xC0000004
	ntStatusBufferTooSmall     = 0xC0000023
	ntStatusAccessDenied       = 0xC0000022
)

type processEntry32W struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

type tokenElevation struct {
	TokenIsElevated uint32
}

type unicodeString struct {
	Length        uint16
	MaximumLength uint16
	Buffer        uintptr
}

// IsCurrentProcessElevated checks whether this assistant currently runs with UAC admin token.
func IsCurrentProcessElevated() bool {
	hProc, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	var token syscall.Token
	r1, _, _ := procOpenProcessToken.Call(uintptr(hProc), tokenQuery, uintptr(unsafe.Pointer(&token)))
	if r1 == 0 {
		return false
	}
	defer token.Close()

	var elev tokenElevation
	var retLen uint32
	r1, _, _ = procGetTokenInformation.Call(
		uintptr(token),
		tokenElevationInfoClass,
		uintptr(unsafe.Pointer(&elev)),
		unsafe.Sizeof(elev),
		uintptr(unsafe.Pointer(&retLen)),
	)
	return r1 != 0 && elev.TokenIsElevated != 0
}

func queryProcessImagePath(pid uint32) string {
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil || h == 0 {
		return ""
	}
	defer syscall.CloseHandle(h)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r1, _, _ := procQueryFullProcessImageNameW.Call(
		uintptr(h),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 == 0 || size == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

// findAllLeagueProcessesPlatform enumerates ALL running LeagueClientUx.exe and
// LeagueClient.exe (low-spec mode) PIDs via Toolhelp32, prioritizing LeagueClientUx.exe.
// Succeeds even when the game client was launched elevated by WeGame.
func findAllLeagueProcessesPlatform() []ProcessInfo {
	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return nil
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var uxProcs []ProcessInfo
	var coreProcs []ProcessInfo
	var entry processEntry32W
	entry.Size = uint32(unsafe.Sizeof(entry))
	r1, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	for r1 != 0 {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, "LeagueClientUx.exe") {
			uxProcs = append(uxProcs, ProcessInfo{
				Found:   true,
				PID:     int(entry.ProcessID),
				Name:    name,
				ExePath: queryProcessImagePath(entry.ProcessID),
			})
		} else if strings.EqualFold(name, "LeagueClient.exe") {
			coreProcs = append(coreProcs, ProcessInfo{
				Found:   true,
				PID:     int(entry.ProcessID),
				Name:    name,
				ExePath: queryProcessImagePath(entry.ProcessID),
			})
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		r1, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	}
	return append(uxProcs, coreProcs...)
}

func readRegistryStringValue(root uintptr, subKey, valueName string) string {
	subPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return ""
	}
	var hKey uintptr
	r1, _, _ := procRegOpenKeyExW.Call(
		root,
		uintptr(unsafe.Pointer(subPtr)),
		0,
		regKeyRead,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r1 != 0 || hKey == 0 {
		return ""
	}
	defer procRegCloseKey.Call(hKey)

	valPtr, err := syscall.UTF16PtrFromString(valueName)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	var valType uint32
	r1, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valPtr)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || size < 2 || (valType != regSZ && valType != regExpandSZ) {
		return ""
	}
	val := strings.TrimSpace(syscall.UTF16ToString(buf[:size/2]))
	if valType == regExpandSZ && strings.Contains(val, "%") {
		val = expandWindowsEnvString(val)
	}
	return val
}

func expandWindowsEnvString(raw string) string {
	if raw == "" || !strings.Contains(raw, "%") {
		return raw
	}
	srcPtr, err := syscall.UTF16PtrFromString(raw)
	if err != nil {
		return raw
	}
	buf := make([]uint16, 1024)
	n, _, _ := procExpandEnvironmentStringsW.Call(
		uintptr(unsafe.Pointer(srcPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if n == 0 {
		return raw
	}
	if int(n) > len(buf) && n <= 32768 {
		buf = make([]uint16, n)
		n, _, _ = procExpandEnvironmentStringsW.Call(
			uintptr(unsafe.Pointer(srcPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
		)
	}
	if n == 0 || int(n) > len(buf) {
		return raw
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf[:n]))
}

// readFileHeadSharedPlatform opens path with FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE.
// Go's stdlib os.Open / os.ReadFile omits FILE_SHARE_DELETE on Windows, causing ERROR_SHARING_VIOLATION
// when LeagueClient.exe holds lockfile with FILE_FLAG_DELETE_ON_CLOSE or rotates active logs.
func readFileHeadSharedPlatform(path string, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	h, err := syscall.CreateFile(
		pathPtr,
		syscall.GENERIC_READ,
		shareAll,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)

	var out bytes.Buffer
	chunkSize := 4096
	if maxBytes < chunkSize {
		chunkSize = maxBytes
	}
	chunk := make([]byte, chunkSize)
	for out.Len() < maxBytes {
		rem := maxBytes - out.Len()
		if rem < len(chunk) {
			chunk = chunk[:rem]
		}
		n, rErr := syscall.Read(h, chunk)
		if n > 0 {
			out.Write(chunk[:n])
		}
		if rErr != nil {
			if out.Len() > 0 {
				break
			}
			return nil, rErr
		}
		if n == 0 {
			break
		}
	}
	return out.Bytes(), nil
}

func readFileSharedPlatform(path string) ([]byte, error) {
	return readFileHeadSharedPlatform(path, 4<<20)
}

// extractInstallDirFromRegValue parses a Windows registry install/uninstall path
// (including quoted/unquoted .exe paths with trailing CLI flags like `"D:\LOL\uninst.exe" /S`)
// into its clean base directory.
func extractInstallDirFromRegValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		if end := strings.Index(s[1:], `"`); end >= 0 {
			s = strings.TrimSpace(s[1 : 1+end])
		} else {
			s = strings.Trim(s, `"`)
		}
	} else {
		lower := strings.ToLower(s)
		if idx := strings.Index(lower, ".exe"); idx >= 0 {
			after := idx + 4
			if after == len(s) || s[after] == ' ' || s[after] == '\t' {
				s = strings.TrimSpace(s[:after])
			}
		}
	}
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if s == "" {
		return ""
	}
	if strings.HasSuffix(strings.ToLower(s), ".exe") {
		s = filepath.Dir(s)
	}
	return strings.TrimRight(strings.TrimSpace(s), `/\`)
}

// discoverInstallDirsPlatform locates LoL install directories via Tencent Windows Registry
// keys and Riot's ProgramData RiotClientInstalls.json without spawning any subprocesses.
func discoverInstallDirsPlatform() []string {
	var dirs []string
	seen := make(map[string]bool)
	addDir := func(d string) {
		d = strings.TrimRight(strings.TrimSpace(d), `/\`)
		if d == "" {
			return
		}
		key := strings.ToLower(d)
		if !seen[key] {
			seen[key] = true
			dirs = append(dirs, d)
		}
	}

	// 1. Tencent WeGame / 国服 Registry keys
	regChecks := []struct {
		root uintptr
		key  string
		val  string
	}{
		{hkeyCurrentUser, `Software\Tencent\LOL`, "InstallPath"},
		{hkeyCurrentUser, `Software\Tencent\LOL`, "InstallDir"},
		{hkeyCurrentUser, `Software\Tencent\LOL`, "setup"},
		{hkeyLocalMachine, `SOFTWARE\WOW6432Node\Tencent\LOL`, "InstallPath"},
		{hkeyLocalMachine, `SOFTWARE\Tencent\LOL`, "InstallPath"},
		{hkeyLocalMachine, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟`, "InstallLocation"},
		{hkeyLocalMachine, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟`, "InstallSource"},
		{hkeyLocalMachine, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟`, "UninstallString"},
		{hkeyLocalMachine, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟`, "InstallLocation"},
		{hkeyLocalMachine, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟`, "InstallSource"},
		{hkeyLocalMachine, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟`, "UninstallString"},
	}
	for _, rc := range regChecks {
		if raw := readRegistryStringValue(rc.root, rc.key, rc.val); raw != "" {
			p := extractInstallDirFromRegValue(raw)
			if p == "" {
				continue
			}
			addDir(p)
			base := filepath.Base(p)
			if strings.EqualFold(base, "TCLS") || strings.EqualFold(base, "Game") || strings.EqualFold(base, "LeagueClient") {
				addDir(filepath.Dir(p))
			}
		}
	}

	// 2. Riot Global RiotClientInstalls.json
	progData := os.Getenv("ProgramData")
	if progData == "" {
		progData = `C:\ProgramData`
	}
	if raw, err := os.ReadFile(filepath.Join(progData, "Riot Games", "RiotClientInstalls.json")); err == nil {
		for _, d := range ParseRiotClientInstallsJSON(raw) {
			addDir(d)
		}
	}
	return dirs
}

func findLeagueProcessPlatform() ProcessInfo {
	procs := findAllLeagueProcessesPlatform()
	if len(procs) == 0 {
		return ProcessInfo{}
	}
	return procs[0]
}

// decodeUnicodeStringBuffer safely extracts the UTF-16LE string from a buffer returned by
// NtQueryInformationProcess(ProcessCommandLineInformation) without unsafe uintptr->Pointer casts.
func decodeUnicodeStringBuffer(buf []byte) string {
	headerSize := int(unsafe.Sizeof(unicodeString{}))
	if len(buf) < headerSize {
		return ""
	}
	us := (*unicodeString)(unsafe.Pointer(&buf[0]))
	if us.Length == 0 || us.Buffer == 0 {
		return ""
	}
	base := uintptr(unsafe.Pointer(&buf[0]))
	if us.Buffer < base {
		return ""
	}
	offset := int(us.Buffer - base)
	byteLen := int(us.Length)
	if offset < headerSize || byteLen <= 0 || offset+byteLen > len(buf) {
		return ""
	}
	n := byteLen / 2
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		off := offset + i*2
		u16[i] = uint16(buf[off]) | uint16(buf[off+1])<<8
	}
	return syscall.UTF16ToString(u16)
}

// queryProcessCommandLineNative reads a process's command line directly via Win32
// OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION) + ntdll!NtQueryInformationProcess(60)
// with zero subprocess creation.
func queryProcessCommandLineNative(pid uint32) (string, bool) {
	if pid == 0 {
		return "", false
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil || h == 0 {
		return "", errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)

	if err := procNtQueryInformationProcess.Find(); err != nil {
		return "", false
	}

	bufSize := uint32(8192)
	for attempt := 0; attempt < 2; attempt++ {
		buf := make([]byte, bufSize)
		var retLen uint32
		r1, _, _ := procNtQueryInformationProcess.Call(
			uintptr(h),
			processCommandLineInformation,
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(bufSize),
			uintptr(unsafe.Pointer(&retLen)),
		)
		status := uint32(r1)
		if status == ntStatusSuccess {
			return strings.TrimSpace(decodeUnicodeStringBuffer(buf)), false
		}
		if status == ntStatusAccessDenied {
			return "", true
		}
		if (status == ntStatusInfoLengthMismatch || status == ntStatusBufferTooSmall || status == ntStatusBufferOverflow) && retLen > bufSize && retLen <= 1<<20 {
			bufSize = retLen + 64
			continue
		}
		return "", false
	}
	return "", false
}

func runHiddenCommand(timeout time.Duration, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(stdout.String())
}

// queryLeagueCommandLinePlatform enumerates ALL LeagueClientUx.exe PIDs and queries every PID
// natively via NtQueryInformationProcess(60) (zero subprocesses on success or ACCESS_DENIED).
// Falls back to hidden PowerShell Get-CimInstance only if native query yielded no valid LCU
// parameters without encountering ACCESS_DENIED.
func queryLeagueCommandLinePlatform() string {
	procs := findAllLeagueProcessesPlatform()
	lines := make([]string, 0, len(procs))
	uxProcCount := 0
	anyAccessDenied := false
	hasValidParams := false

	for _, p := range procs {
		if p.PID <= 0 {
			continue
		}
		// Only LeagueClientUx.exe carries --app-port / --remoting-auth-token on its command line
		if p.Name != "" && !strings.EqualFold(p.Name, "LeagueClientUx.exe") {
			continue
		}
		uxProcCount++
		cmd, denied := queryProcessCommandLineNative(uint32(p.PID))
		if denied {
			anyAccessDenied = true
			continue
		}
		if cmd != "" {
			lines = append(lines, cmd)
			if strings.Contains(cmd, "--app-port=") && strings.Contains(cmd, "--remoting-auth-token=") {
				hasValidParams = true
			}
		}
	}

	if hasValidParams {
		return strings.Join(lines, "\n")
	}
	// In low-spec mode (only LeagueClient.exe running, zero LeagueClientUx.exe) or when native
	// OpenProcess/NtQuery hit ACCESS_DENIED without valid params, avoid spawning PowerShell.
	if uxProcCount == 0 || (anyAccessDenied && !hasValidParams) {
		return ""
	}

	// Non-ACCESS_DENIED fallback: hidden PowerShell Get-CimInstance (no deprecated wmic.exe).
	psOut := runHiddenCommand(
		4*time.Second,
		"powershell",
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		"[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; Get-CimInstance Win32_Process -Filter \"Name='LeagueClientUx.exe'\" | Select-Object -ExpandProperty CommandLine",
	)
	if strings.Contains(psOut, "--app-port=") {
		return psOut
	}
	if len(lines) > 0 {
		return strings.Join(lines, "\n")
	}
	return ""
}

// RelaunchElevated triggers the standard Windows UAC prompt ("runas") to relaunch this
// assistant with Administrator privileges so WeGame-elevated LeagueClientUx.exe can be read.
func RelaunchElevated(extraArgs []string) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	cwd := filepath.Dir(exePath)

	quoted := make([]string, 0, len(extraArgs))
	for _, a := range extraArgs {
		if strings.ContainsAny(a, " \t\"") {
			quoted = append(quoted, `"`+strings.ReplaceAll(a, `"`, `\"`)+`"`)
		} else {
			quoted = append(quoted, a)
		}
	}
	paramStr := strings.Join(quoted, " ")

	verbPtr, _ := syscall.UTF16PtrFromString("runas")
	filePtr, _ := syscall.UTF16PtrFromString(exePath)
	paramPtr, _ := syscall.UTF16PtrFromString(paramStr)
	dirPtr, _ := syscall.UTF16PtrFromString(cwd)

	r1, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(filePtr)),
		uintptr(unsafe.Pointer(paramPtr)),
		uintptr(unsafe.Pointer(dirPtr)),
		swShowNormal,
	)
	if r1 <= 32 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return callErr
		}
		return os.ErrPermission
	}
	return nil
}
