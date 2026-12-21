package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestV259_SoloRemakeClearsStaleSoloSkipPayload(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	localPUUID := "puuid-local-solo-001"

	// Set logged-in local account context and solo lobby snapshot (L1 solo proof)
	eng.mu.Lock()
	eng.localPUUID = localPUUID
	eng.localGameName = "单排测试号"
	eng.mu.Unlock()
	eng.noteLobbyHandoff(&lcu.LobbySnapshot{
		PartyID: "party-solo-1",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: localPUUID, DisplayName: "单排测试号", GameName: "单排测试号", IsLeader: true},
		},
	})

	// 1. Normal solo game intercepted -> stores lastSoloSkipGameID & lastSoloSkipPayload for 1-click override
	soloNormal := cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "game-solo-old-100",
		QueueName:       "海克斯大乱斗",
		MatchOutcome:    "win",
		GameDurationSec: 960,
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "单排测试号", PUUID: localPUUID, Damage: 35000},
			{SummonerName: "路人A", PUUID: "puuid-stranger-a", Damage: 28000},
			{SummonerName: "路人B", PUUID: "puuid-stranger-b", Damage: 24000},
			{SummonerName: "路人C", PUUID: "puuid-stranger-c", Damage: 21000},
			{SummonerName: "路人D", PUUID: "puuid-stranger-d", Damage: 19000},
		},
	}
	eng.deliverMatchIngest(context.Background(), soloNormal)
	snap1 := eng.Snapshot()
	if snap1.LastSoloSkipGameID != "game-solo-old-100" || snap1.LastSoloSkipNotice == "" {
		t.Fatalf("expected LastSoloSkipGameID=game-solo-old-100 after solo normal intercept, got id=%q notice=%q", snap1.LastSoloSkipGameID, snap1.LastSoloSkipNotice)
	}

	// 2. Subsequent solo remake intercepted -> MUST overwrite notice AND clear stale lastSoloSkipGameID/Payload!
	soloRemake := cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "game-solo-remake-101",
		QueueName:       "海克斯大乱斗",
		MatchOutcome:    "remake",
		GameDurationSec: 195,
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "单排测试号", PUUID: localPUUID, Damage: 1200},
			{SummonerName: "路人E", PUUID: "puuid-stranger-e", Damage: 900},
			{SummonerName: "路人F", PUUID: "puuid-stranger-f", Damage: 800},
			{SummonerName: "路人G", PUUID: "puuid-stranger-g", Damage: 700},
			{SummonerName: "路人H", PUUID: "puuid-stranger-h", Damage: 0},
		},
	}
	eng.deliverMatchIngest(context.Background(), soloRemake)

	snap2 := eng.Snapshot()
	if !strings.Contains(snap2.LastSoloSkipNotice, "重开局") {
		t.Fatalf("expected remake notice, got %q", snap2.LastSoloSkipNotice)
	}
	if snap2.LastSoloSkipGameID != "" {
		t.Fatalf("solo remake MUST clear stale LastSoloSkipGameID, got %q", snap2.LastSoloSkipGameID)
	}
	eng.crew.mu.Lock()
	stalePayload := eng.crew.lastSoloSkipPayload
	eng.crew.mu.Unlock()
	if stalePayload != nil {
		t.Fatalf("solo remake MUST clear stale lastSoloSkipPayload, got gameId=%q", stalePayload.GameID)
	}
	if _, err := eng.AcceptLastSoloSkip(context.Background(), ""); err == nil {
		t.Fatal("AcceptLastSoloSkip must fail after solo remake cleared the stale previous solo game")
	}
}

func TestV259_BindRoomNoPinClearsPendingSessionBindPin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/rooms/NOPIN9" {
			_, _ = w.Write([]byte(`{"roomCode":"NOPIN9","hasPin":false,"room":{"name":"免密房间"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	if err := eng.BindRoom(context.Background(), srv.URL, "NOPIN9", "stale-pin", nil); err != nil {
		t.Fatalf("BindRoom failed: %v", err)
	}
	eng.mu.RLock()
	cfgPin := eng.cfg.Pin
	var pendingPin string
	if eng.pendingSessionBind != nil {
		pendingPin = eng.pendingSessionBind.Pin
	}
	eng.mu.RUnlock()
	if cfgPin != "" || pendingPin != "" {
		t.Fatalf("expected empty PIN on both cfg and pendingSessionBind for hasPin=false room, got cfg=%q pending=%q", cfgPin, pendingPin)
	}
	eng.Close()
}

func TestV259_EngineCloseStopsFanoutGoroutineCleanly(t *testing.T) {
	// Warm up runtime and measure baseline goroutines before spinning up a batch of engines
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	before := runtime.NumGoroutine()

	const batch = 12
	engines := make([]*Engine, 0, batch)
	for i := 0; i < batch; i++ {
		engines = append(engines, New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true}))
	}
	for _, e := range engines {
		e.Close()
		// Close must be idempotent
		e.Close()
	}

	// Give fanout goroutines a brief moment to exit cleanly
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected Engine.Close to exit runDamageFanout goroutines cleanly: before=%d after=%d (batch=%d)", before, runtime.NumGoroutine(), batch)
}
