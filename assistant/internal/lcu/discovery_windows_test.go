//go:build windows

package lcu

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestQueryProcessCommandLineNativeSelfProcess(t *testing.T) {
	cmd, denied := queryProcessCommandLineNative(uint32(os.Getpid()))
	if denied {
		t.Fatal("expected self process query not to be access denied")
	}
	if strings.TrimSpace(cmd) == "" {
		t.Fatal("expected non-empty command line from NtQueryInformationProcess(60) for current process")
	}
	if !strings.Contains(strings.ToLower(cmd), ".test.exe") && !strings.Contains(strings.ToLower(cmd), "lcu") {
		t.Fatalf("unexpected self command line from NtQueryInformationProcess(60): %q", cmd)
	}
}

func TestReadFileSharedReadsDeleteOnCloseLockfile(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "lockfile")
	pPtr, err := syscall.UTF16PtrFromString(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate LeagueClient.exe opening lockfile with DELETE access (FILE_FLAG_DELETE_ON_CLOSE).
	const (
		deleteAccess        = 0x00010000
		fileFlagDeleteClose = 0x04000000
		shareAll            = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	)
	h, err := syscall.CreateFile(
		pPtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE|deleteAccess,
		shareAll,
		nil,
		syscall.CREATE_ALWAYS,
		fileFlagDeleteClose,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile(DELETE_ON_CLOSE) failed: %v", err)
	}
	defer syscall.CloseHandle(h)

	payload := []byte("LeagueClient:2468:54321:SharedDelTok:https")
	if _, err := syscall.Write(h, payload); err != nil {
		t.Fatalf("Write lockfile failed: %v", err)
	}

	// Confirm Go stdlib os.ReadFile fails with sharing violation, while Discover succeeds via FILE_SHARE_DELETE.
	if _, stdErr := os.ReadFile(lockPath); stdErr == nil {
		t.Log("note: stdlib os.ReadFile unexpectedly succeeded on this Windows build")
	}

	res := Discover(DiscoverOptions{
		ExplicitLockfile: lockPath,
		CandidatePaths:   []string{},
		FindProcess:      func() ProcessInfo { return ProcessInfo{} },
		QueryCmdLine:     func() string { return "" },
		LogDirs:          []string{},
	})
	if res.Creds == nil {
		t.Fatalf("expected Discover to read FILE_FLAG_DELETE_ON_CLOSE lockfile, got diags=%v", res.Diagnostics)
	}
	if res.Creds.Port != 54321 || res.Creds.Password != "SharedDelTok" {
		t.Fatalf("unexpected credentials from shared lockfile: %+v", res.Creds)
	}
}

func TestExpandWindowsEnvString(t *testing.T) {
	t.Setenv("HEX_TEST_DIR", `D:\Games\LOL`)
	got := expandWindowsEnvString(`%HEX_TEST_DIR%\LeagueClient`)
	if got != `D:\Games\LOL\LeagueClient` {
		t.Fatalf("expandWindowsEnvString got %q, want %q", got, `D:\Games\LOL\LeagueClient`)
	}
}

func TestExtractInstallDirFromRegValue(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`"G:\Games\英雄联盟(26)\英雄联盟卸载.exe" /S --silent`, `G:\Games\英雄联盟(26)`},
		{`D:\wegame\英雄联盟(26)\TCLS\Client.exe -run`, `D:\wegame\英雄联盟(26)\TCLS`},
		{`D:\wegame\英雄联盟(26)\英雄联盟卸载.exe`, `D:\wegame\英雄联盟(26)`},
		{`"E:\Riot Games\League of Legends\"`, `E:\Riot Games\League of Legends`},
		{``, ``},
	}
	for _, tc := range cases {
		if got := extractInstallDirFromRegValue(tc.in); got != tc.want {
			t.Errorf("extractInstallDirFromRegValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
