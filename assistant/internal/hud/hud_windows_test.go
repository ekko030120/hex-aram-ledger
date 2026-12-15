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

	// Verify HUD work-area placement on standard 1080p, small 1366x768, and high-DPI tiny screens
	x1, y1, w1, h1 := computeInitialHUDRect(rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}, 96)
	if w1 != 410 || h1 != 258 || x1 != 1920-410-24 || y1 != 72 {
		t.Fatalf("unexpected 1080p HUD rect: (%d,%d %dx%d)", x1, y1, w1, h1)
	}
	x2, y2, w2, h2 := computeInitialHUDRect(rect{Left: 0, Top: 40, Right: 1024, Bottom: 600}, 144)
	if x2 < 8 || y2 < 48 || x2+w2 > 1024 || y2+h2 > 600 {
		t.Fatalf("HUD rect exceeded small high-DPI work area: (%d,%d %dx%d)", x2, y2, w2, h2)
	}
	// Verify WM_DPICHANGED honors Windows PerMonitorV2 suggested origin instead of SWP_NOMOVE
	dx, dy, dw, dh, hasPos := computeDPIChangedHUDRect(&rect{Left: 2000, Top: 120, Right: 2600, Bottom: 500}, 144)
	if !hasPos || dx != 2000 || dy != 120 || dw != scalePx(hudBaseWidth, 144) || dh != scalePx(hudBaseHeight, 144) {
		t.Fatalf("unexpected WM_DPICHANGED rect: (%d,%d %dx%d hasPos=%v)", dx, dy, dw, dh, hasPos)
	}
	if _, _, _, _, ok := computeDPIChangedHUDRect(nil, 120); ok {
		t.Fatal("expected hasPos=false when WM_DPICHANGED suggested rect is nil")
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
		RoomCode:      "HUD001",
		LCUStatus:     "connected",
		Phase:         "EndOfGame",
		WinnerSummary: "本局判定提前重开 · 自动作废",
		LastIngest:    &remakeIng,
	})
	// Guard against nil LastIngest with non-empty BannedAlert
	ctrl.Update(HUDState{
		RoomCode:      "HUD001",
		LCUStatus:     "connected",
		Phase:         "EndOfGame",
		WinnerSummary: "🏆 胜出：A 组 · 计分 99000",
		BannedAlert:   "⚠ 禁选海克斯：老陈(俯冲轰炸)",
		LastIngest:    nil,
	})
	// Verify ModeSolo post-game HUD renders direct #1..#N SoloRows cleanly
	ctrl.Update(HUDState{
		RoomCode:      "HUD001",
		LCUStatus:     "connected",
		Phase:         "EndOfGame",
		MatchMode:     "solo",
		WinnerSummary: "🏆 个人第1：主播A · 计分 64000",
		SoloRows: []HUDSoloRow{
			{Rank: 1, Name: "主播A", ChampionName: "卡莎", Kills: 15, Deaths: 4, Assists: 18, RawDamage: 64000, ScoredDamage: 64000, IsWinner: true},
			{Rank: 2, Name: "好友B", ChampionName: "杰斯", Kills: 11, Deaths: 6, Assists: 15, RawDamage: 48000, ScoredDamage: 57600},
		},
	})
	// Verify v2.4.1 LiveCloudPaused & Reconnect states render cleanly on real Win32 window
	ctrl.Update(HUDState{
		RoomCode:        "HUD001",
		LCUStatus:       "connected",
		Phase:           "InProgress",
		LiveCloudPaused: true,
		Live:            &live,
	})
	ctrl.Update(HUDState{
		RoomCode:  "HUD001",
		LCUStatus: "connected",
		Phase:     "Reconnect",
		LastIngest: &cloud.MatchIngestPayload{
			Players: []cloud.MatchIngestPlayer{{SummonerName: "上一局玩家", Damage: 50000}},
		},
	})
	ctrl.Hide()
}

func TestFormatHUDBadgeSoloPausedAndReconnect(t *testing.T) {
	if got, kind := formatHUDBadge(HUDState{
		LiveCloudPaused: true,
		Live:            &cloud.LiveTelemetryPayload{Active: true, Phase: "ChampSelect"},
	}, true); got != "单排 · 仅本机" || kind != "gold" {
		t.Fatalf("expected ('单排 · 仅本机', 'gold') for ChampSelect solo paused, got (%q, %q)", got, kind)
	}
	if got, kind := formatHUDBadge(HUDState{
		LiveCloudPaused: true,
		Live:            &cloud.LiveTelemetryPayload{Active: true, Phase: "InProgress", GameTimeSec: 125},
	}, true); got != "单排 · 仅本机 02:05" || kind != "gold" {
		t.Fatalf("expected ('单排 · 仅本机 02:05', 'gold') for InProgress solo paused, got (%q, %q)", got, kind)
	}
	if got, kind := formatHUDBadge(HUDState{Phase: "Reconnect"}, false); got != "重连中" || kind != "gold" {
		t.Fatalf("expected ('重连中', 'gold') on Phase=Reconnect, got (%q, %q)", got, kind)
	}
	if got, kind := formatHUDBadge(HUDState{
		Phase: "InProgress",
		Live:  &cloud.LiveTelemetryPayload{Active: true, Phase: "InProgress", GameTimeSec: 65},
	}, true); got != "对局 01:05" || kind != "emerald" {
		t.Fatalf("expected ('对局 01:05', 'emerald') on active live telemetry, got (%q, %q)", got, kind)
	}
	if got, kind := formatHUDBadge(HUDState{Phase: "ChampSelect"}, false); got != "选人中" || kind != "gold" {
		t.Fatalf("expected ('选人中', 'gold') on Phase=ChampSelect, got (%q, %q)", got, kind)
	}
	// Nil Live with liveVisible=true must NOT panic
	if got, kind := formatHUDBadge(HUDState{Phase: "None"}, true); got != "待机中" || kind != "muted" {
		t.Fatalf("expected graceful fallback ('待机中', 'muted') when Live==nil, got (%q, %q)", got, kind)
	}
	// Offline checkout badge & 212->solo downgrade badge
	if got, kind := formatHUDBadge(HUDState{OfflineCheckout: true}, false); got != "离线结账" || kind != "gold" {
		t.Fatalf("expected ('离线结账', 'gold') on OfflineCheckout=true, got (%q, %q)", got, kind)
	}
	if got, kind := formatHUDBadge(HUDState{
		MatchMode: "solo",
		SoloRows:  []HUDSoloRow{{Rank: 1, Name: "甲"}},
	}, false); got != "各自为战结算" || kind != "gold" {
		t.Fatalf("expected ('各自为战结算', 'gold') on solo settlement, got (%q, %q)", got, kind)
	}
}
