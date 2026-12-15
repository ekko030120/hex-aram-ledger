package engine

import (
	"context"
	"testing"
)

// While the client sits idle (no lobby), the 2.5 s phase poll must not wake the UI windows:
// each wake-up makes every open window refetch its status and redraw.
func TestIdleClientPollsDoNotWakeTheUI(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	ctx := context.Background()
	last := ""
	eng.onPhaseTransition(ctx, nil, "None", &last) // the phase change itself may redraw once
	before := eng.StatusSeq()
	for i := 0; i < 8; i++ {
		eng.onPhaseTransition(ctx, nil, "None", &last)
	}
	if after := eng.StatusSeq(); after != before {
		t.Fatalf("idle polls woke the UI %d times", after-before)
	}

	// A real change still reaches the UI
	eng.onPhaseTransition(ctx, nil, "Lobby", &last)
	if eng.StatusSeq() == before {
		t.Fatal("a phase change must still wake the UI")
	}
}
