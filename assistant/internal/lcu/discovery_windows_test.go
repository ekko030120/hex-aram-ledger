//go:build windows

package lcu

import (
	"os"
	"strings"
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
