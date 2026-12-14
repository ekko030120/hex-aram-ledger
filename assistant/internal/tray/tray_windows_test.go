//go:build windows

package tray

import (
	"testing"
	"unsafe"

	"hex-aram-assistant/internal/registry"
)

func TestNotifyIconDataWStructSizeAndRegistryRead(t *testing.T) {
	// NOTIFYICONDATAW_V2_SIZE on 64-bit Windows is 952 bytes.
	if got := unsafe.Sizeof(notifyIconDataW{}); got != 952 {
		t.Fatalf("expected notifyIconDataW size 952 on windows/amd64, got %d", got)
	}
	// Ensure non-mutating registry check runs cleanly without panicking
	_, _ = registry.IsHexAramProtocolRegistered()
}
