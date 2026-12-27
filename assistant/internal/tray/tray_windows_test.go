//go:build windows

package tray

import (
	"syscall"
	"testing"
	"unicode/utf16"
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

func TestCopyUTF16BoundedNulAndSurrogateSafety(t *testing.T) {
	// 1. Embedded NUL must NOT panic and should be stripped cleanly.
	var dst [16]uint16
	copyUTF16Bounded(dst[:], "ab\x00cd")
	if got := syscall.UTF16ToString(dst[:]); got != "abcd" {
		t.Fatalf("expected embedded NUL stripped to 'abcd', got %q", got)
	}

	// 2. Truncation right in the middle of a UTF-16 surrogate pair ('🏆' = 2 code units)
	// must NOT leave an unpaired high surrogate in dst.
	// Buffer len 4 -> maxChars = 3. "ab🏆" encodes to ['a', 'b', high, low] (4 units).
	// Naive cut at 3 leaves ['a', 'b', high, 0]; safe cut must produce "ab".
	var small [4]uint16
	copyUTF16Bounded(small[:], "ab🏆")
	if small[3] != 0 {
		t.Fatalf("expected NUL terminator at last index")
	}
	for i, cu := range small {
		if cu >= 0xD800 && cu <= 0xDBFF {
			t.Fatalf("found unpaired high surrogate 0x%X at index %d", cu, i)
		}
	}
	if got := string(utf16.Decode(small[:2])); got != "ab" {
		t.Fatalf("expected safe prefix 'ab', got %q", got)
	}
	if small[2] != 0 {
		t.Fatalf("expected NUL terminator at index 2 after backing off surrogate pair, got 0x%X", small[2])
	}

	// 3. Empty dst slice must be a safe no-op.
	copyUTF16Bounded(nil, "hello")
}
