//go:build windows

package hud

import (
	"testing"

	"hex-aram-assistant/internal/cloud"
)

func TestHUDFormattingDPIAndWindowLifecycle(t *testing.T) {
	cases := map[int]string{
		0:        "0",
		950:      "950",
		58420:    "58,420",
		1000000:  "1,000,000",
		12345678: "12,345,678",
	}
	for in, want := range cases {
		if got := formatExactNum(in); got != want {
			t.Errorf("formatExactNum(%d) = %q, want %q", in, got, want)
		}
	}

	if got := scalePx(410, 96); got != 410 {
		t.Fatalf("scalePx(410, 96) = %d, want 410", got)
	}
	if got := scalePx(410, 144); got != 615 {
		t.Fatalf("scalePx(410, 144) = %d, want 615", got)
	}
	if got := scalePx(410, 192); got != 820 {
		t.Fatalf("scalePx(410, 192) = %d, want 820", got)
	}

	// Real Win32 HUD lifecycle smoke test (hidden start -> state update -> show -> hide -> clean close)
	ctrl := NewController()
	ctrl.Start(false)
	defer ctrl.Close()

	live := cloud.BuildDemoLiveTelemetry(0)
	ctrl.Update(HUDState{
		RoomCode:  "HUD001",
		LCUStatus: "connected",
		Phase:     "InProgress",
		Live:      &live,
	})
	if ctrl.IsVisible() {
		t.Fatal("HUD should start hidden when initiallyVisible=false")
	}
	if !ctrl.Toggle() {
		t.Fatal("Toggle should show HUD")
	}
	if ctrl.Toggle() {
		t.Fatal("second Toggle should hide HUD")
	}

	// Verify post-game 2+2+1 winner, banned alert, 10p summary, and remake updates render cleanly
	ingest := cloud.BuildDemoMatchIngest()
	ctrl.Show()
	ctrl.Update(HUDState{
		RoomCode:      "HUD001",
		LCUStatus:     "connected",
		Phase:         "EndOfGame",
		MatchMode:     "2+2+1",
		WinnerSummary: "🏆 胜出：C 组 · 计分 116840",
		BannedAlert:   "⚠ 禁选海克斯：老陈(俯冲轰炸)",
		LastIngest:    &ingest,
	})
	remakeIng := cloud.MatchIngestPayload{MatchOutcome: "remake"}
	ctrl.Update(HUDState{
		LCUStatus:     "connected",
		Phase:         "EndOfGame",
		WinnerSummary: "本局判定提前重开 · 自动作废",
		LastIngest:    &remakeIng,
	})
	// Guard against nil LastIngest with non-empty BannedAlert
	ctrl.Update(HUDState{
		LCUStatus:     "connected",
		Phase:         "EndOfGame",
		WinnerSummary: "🏆 胜出：A 组 · 计分 99000",
		BannedAlert:   "⚠ 禁选海克斯：老陈(俯冲轰炸)",
		LastIngest:    nil,
	})
	ctrl.Hide()
}
