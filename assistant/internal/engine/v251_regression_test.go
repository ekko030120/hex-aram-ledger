package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func newMockLCUClient(t *testing.T, handler http.HandlerFunc) (*lcu.Client, lcu.Credentials, func()) {
	t.Helper()
	srv := httptest.NewServer(handler)
	u, err := url.Parse(srv.URL)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	creds := lcu.Credentials{Port: port, Password: "test", Protocol: "http"}
	client := lcu.NewClient(creds, 3*time.Second)
	return client, creds, func() {
		client.CloseIdleConnections()
		srv.Close()
	}
}

func TestMidChampSelectLaunchRecoversLobbyAndAutoSeats212(t *testing.T) {
	lobbyMembers := []map[string]any{
		{"puuid": "p1", "summonerId": 101, "gameName": "无关风月", "tagLine": "86762", "isLeader": true},
		{"puuid": "p2", "summonerId": 102, "gameName": "Deft", "tagLine": "55761"},
		{"puuid": "p3", "summonerId": 103, "gameName": "任朝暮OwO", "tagLine": "33998"},
		{"puuid": "p4", "summonerId": 104, "gameName": "41200002", "tagLine": "73810"},
		{"puuid": "p5", "summonerId": 105, "gameName": "听细雨点点", "tagLine": "60711"},
	}

	_, creds, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"puuid": "p1", "summonerId": 101, "gameName": "无关风月", "tagLine": "86762",
			})
		case "/lol-gameflow/v1/gameflow-phase":
			_ = json.NewEncoder(w).Encode("ChampSelect")
		case "/lol-gameflow/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "ChampSelect",
				"gameData": map[string]any{
					"gameId": 70001,
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
				},
			})
		case "/lol-champ-select/v1/session":
			// Deliberately shuffled cellId order vs lobby order: p4=1F, p2=2F, p5=3F, p1=4F, p3=5F
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId": 70001,
				"myTeam": []any{
					map[string]any{"cellId": 4, "puuid": "p3", "summonerId": 103, "gameName": "任朝暮OwO", "championId": 99},
					map[string]any{"cellId": 2, "puuid": "p5", "summonerId": 105, "gameName": "听细雨点点", "championId": 145},
					map[string]any{"cellId": 0, "puuid": "p4", "summonerId": 104, "gameName": "41200002", "championId": 126},
					map[string]any{"cellId": 3, "puuid": "p1", "summonerId": 101, "gameName": "无关风月", "championId": 103},
					map[string]any{"cellId": 1, "puuid": "p2", "summonerId": 102, "gameName": "Deft", "championId": 222},
				},
			})
		case "/lol-lobby/v2/lobby":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"partyId": "party-5p",
				"gameConfig": map[string]any{
					"queueId": 2400, "gameMode": "KIWI", "mapId": 12, "isCustom": false,
				},
				"members": lobbyMembers,
			})
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_ = json.NewEncoder(w).Encode(map[string]any{"games": map[string]any{"games": []any{}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.runConnectedLCUSession(ctx, creds)
	}()

	var ds damage.StateSnapshot
	var setup cloud.AssistantSetupPayload
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		ds = eng.Damage().Snapshot()
		if len(ds.Players) == 5 && ds.FloorOrdered {
			setup = eng.BuildAssistantSetup()
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	cancel()
	<-done

	if len(ds.Players) != 5 {
		t.Fatalf("expected all 5 lobby players recovered when launching mid-ChampSelect, got %d (%+v)", len(ds.Players), ds.Players)
	}
	if !ds.FloorOrdered || len(ds.Groups) != 3 {
		t.Fatalf("expected FloorOrdered=true 212 groups, got floorOrdered=%v groups=%+v", ds.FloorOrdered, ds.Groups)
	}
	got := map[string]string{}
	for _, g := range ds.Groups {
		got[g.ID] = strings.Join(g.PlayerIDs, ",")
	}
	if got["A"] != "p4,p2" || got["B"] != "p5" || got["C"] != "p1,p3" {
		t.Fatalf("expected 212 floor seating A=p4,p2 B=p5 C=p1,p3, got %v", got)
	}

	if !setup.Active || !setup.FloorOrdered || len(setup.Players) != 5 {
		t.Fatalf("expected BuildAssistantSetup FloorOrdered=true with 5 players, got %+v", setup)
	}
	if setup.Players[0].Floor != 1 || setup.Players[2].Floor != 3 || setup.Players[4].Floor != 5 {
		t.Fatalf("expected setup players to carry 1F..5F floors, got %+v", setup.Players)
	}
}

func TestMidInProgressLaunchRecoversSessionTeamFloorsAnd212(t *testing.T) {
	lobbyMembers := []map[string]any{
		{"puuid": "p1", "summonerId": 101, "gameName": "无关风月", "tagLine": "86762", "isLeader": true},
		{"puuid": "p2", "summonerId": 102, "gameName": "Deft", "tagLine": "55761"},
		{"puuid": "p3", "summonerId": 103, "gameName": "任朝暮OwO", "tagLine": "33998"},
		{"puuid": "p4", "summonerId": 104, "gameName": "41200002", "tagLine": "73810"},
		{"puuid": "p5", "summonerId": 105, "gameName": "听细雨点点", "tagLine": "60711"},
	}

	_, creds, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"puuid": "p1", "summonerId": 101, "gameName": "无关风月", "tagLine": "86762",
			})
		case "/lol-gameflow/v1/gameflow-phase":
			_ = json.NewEncoder(w).Encode("InProgress")
		case "/lol-gameflow/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "InProgress",
				"gameData": map[string]any{
					"gameId": 70002,
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
					"teamOne": []any{
						map[string]any{"puuid": "p3", "summonerId": 103, "riotIdGameName": "任朝暮OwO"},
						map[string]any{"puuid": "p1", "summonerId": 101, "riotIdGameName": "无关风月"},
						map[string]any{"puuid": "p2", "summonerId": 102, "riotIdGameName": "Deft"},
						map[string]any{"puuid": "p5", "summonerId": 105, "riotIdGameName": "听细雨点点"},
						map[string]any{"puuid": "p4", "summonerId": 104, "riotIdGameName": "41200002"},
					},
				},
			})
		case "/lol-lobby/v2/lobby":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"partyId": "party-5p-ingame",
				"gameConfig": map[string]any{
					"queueId": 2400, "gameMode": "KIWI", "mapId": 12, "isCustom": false,
				},
				"members": lobbyMembers,
			})
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_ = json.NewEncoder(w).Encode(map[string]any{"games": map[string]any{"games": []any{}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.runConnectedLCUSession(ctx, creds)
	}()

	var ds damage.StateSnapshot
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		ds = eng.Damage().Snapshot()
		if len(ds.Players) == 5 && ds.FloorOrdered {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	cancel()
	<-done

	if !ds.FloorOrdered || len(ds.Groups) != 3 {
		t.Fatalf("expected fallback session teamOne floors to auto-seat 212 when launching InProgress, got floorOrdered=%v groups=%+v", ds.FloorOrdered, ds.Groups)
	}
	if ds.Groups[1].ID != "B" || len(ds.Groups[1].PlayerIDs) != 1 || ds.Groups[1].PlayerIDs[0] != "p2" {
		t.Fatalf("expected Deft (p2) on 3F doubled B group, got %+v", ds.Groups)
	}
}

func TestChampSelectRetryPollsWhenFirstSessionReturns404(t *testing.T) {
	var csCalls atomic.Int32
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "ChampSelect",
				"gameData": map[string]any{
					"gameId": 70003,
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
				},
			})
		case "/lol-champ-select/v1/session":
			if csCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId": 70003,
				"myTeam": []any{
					map[string]any{"cellId": 0, "puuid": "u5", "gameName": "五"},
					map[string]any{"cellId": 1, "puuid": "u4", "gameName": "四"},
					map[string]any{"cellId": 2, "puuid": "u3", "gameName": "三"},
					map[string]any{"cellId": 3, "puuid": "u2", "gameName": "二"},
					map[string]any{"cellId": 4, "puuid": "u1", "gameName": "一"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "一", IsLeader: true},
			{PUUID: "u2", DisplayName: "二"},
			{PUUID: "u3", DisplayName: "三"},
			{PUUID: "u4", DisplayName: "四"},
			{PUUID: "u5", DisplayName: "五"},
		},
	})
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	lastPhase := "Lobby"
	// First transition into ChampSelect hits 404 on /lol-champ-select/v1/session
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	if eng.Damage().Snapshot().FloorOrdered {
		t.Fatal("first ChampSelect 404 must not pretend FloorOrdered")
	}
	// Second poll tick while still in ChampSelect MUST retry and capture 1F-5F floors!
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	ds := eng.Damage().Snapshot()
	if !ds.FloorOrdered || ds.Groups[0].PlayerIDs[0] != "u5" || ds.Groups[1].PlayerIDs[0] != "u3" {
		t.Fatalf("expected second ChampSelect poll to capture floors and seat 212 (A=u5,u4 B=u3 C=u2,u1), got floorOrdered=%v groups=%+v", ds.FloorOrdered, ds.Groups)
	}
}

func TestLobbyCountDetection1Through5AndAutoMode(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	allMembers := []lcu.LobbyMember{
		{PUUID: "u1", DisplayName: "无关风月", IsLeader: true},
		{PUUID: "u2", DisplayName: "Deft"},
		{PUUID: "u3", DisplayName: "任朝暮OwO"},
		{PUUID: "u4", DisplayName: "41200002"},
		{PUUID: "u5", DisplayName: "听细雨点点"},
	}
	for n := 1; n <= 5; n++ {
		eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
			QueueID: 2400,
			Members: allMembers[:n],
		})
		ds := eng.Damage().Snapshot()
		if len(ds.Players) != n {
			t.Fatalf("lobby with %d members: expected %d detected players, got %d", n, n, len(ds.Players))
		}
		wantEff := damage.ModeSolo
		if n == 5 {
			wantEff = damage.Mode221
		}
		if ds.EffectiveMode != wantEff {
			t.Fatalf("lobby with %d members (picked 212): expected effectiveMode=%s, got %s", n, wantEff, ds.EffectiveMode)
		}
		setup := eng.BuildAssistantSetup()
		if n == 1 && setup.Active {
			t.Fatal("1-person solo lobby must keep BuildAssistantSetup.Active=false (solo guard)")
		}
		if n >= 2 && (!setup.Active || len(setup.Players) != n) {
			t.Fatalf("lobby with %d members: expected active setup with %d players, got %+v", n, n, setup)
		}
	}
}

func TestMidChampSelect404LobbyBootstrapsRosterAndFloors(t *testing.T) {
	_, creds, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"puuid": "p4", "summonerId": 104, "gameName": "无关风月", "tagLine": "86762",
			})
		case "/lol-gameflow/v1/gameflow-phase":
			_ = json.NewEncoder(w).Encode("ChampSelect")
		case "/lol-gameflow/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "ChampSelect",
				"gameData": map[string]any{
					"gameId": 70011,
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
				},
			})
		case "/lol-champ-select/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId": 70011,
				"myTeam": []any{
					map[string]any{"cellId": 0, "puuid": "p1", "summonerId": 101, "gameName": "折木夏凪", "tagLine": "16538", "championId": 777},
					map[string]any{"cellId": 1, "puuid": "p2", "summonerId": 102, "gameName": "夏小蝶", "tagLine": "38147", "championId": 145},
					map[string]any{"cellId": 2, "puuid": "p3", "summonerId": 103, "gameName": "ElectronicsS", "tagLine": "58516", "championId": 134},
					map[string]any{"cellId": 3, "puuid": "p4", "summonerId": 104, "gameName": "无关风月", "tagLine": "86762", "championId": 895},
					map[string]any{"cellId": 4, "puuid": "p5", "summonerId": 105, "gameName": "落水", "tagLine": "54476", "championId": 22},
				},
			})
		case "/lol-lobby/v2/lobby":
			// Simulate WeGame / mid-match 404 on lobby endpoint
			w.WriteHeader(http.StatusNotFound)
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_ = json.NewEncoder(w).Encode(map[string]any{"games": map[string]any{"games": []any{}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.runConnectedLCUSession(ctx, creds)
	}()

	var ds damage.StateSnapshot
	var snap Snapshot
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		ds = eng.Damage().Snapshot()
		snap = eng.Snapshot()
		if len(ds.Players) == 5 && ds.FloorOrdered && snap.LiveTelemetry != nil {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	cancel()
	<-done

	if len(ds.Players) != 5 || !ds.FloorOrdered || len(ds.Groups) != 3 {
		t.Fatalf("expected 5 bootstrapped floor-ordered players even when /lol-lobby/v2/lobby returns 404, got players=%d floorOrdered=%v groups=%+v", len(ds.Players), ds.FloorOrdered, ds.Groups)
	}
	if ds.Groups[1].PlayerIDs[0] != "p3" {
		t.Fatalf("expected ElectronicsS (p3) on 3F B group, got %+v", ds.Groups)
	}
	// Also verify ChampSelect liveTelemetry MapName is NOT duplicated with the badge text
	if snap.LiveTelemetry == nil || snap.LiveTelemetry.MapName == "选人阶段 · 1F-5F 楼层已锁定" {
		t.Fatalf("expected clean non-duplicate MapName in ChampSelect telemetry, got %+v", snap.LiveTelemetry)
	}
}

func TestCaptureActiveGameIDRecoversFallbackFloorsAfterChampSelectGameIDQuery(t *testing.T) {
	var inGame atomic.Bool
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/session":
			if !inGame.Load() {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"phase": "ChampSelect",
					"gameData": map[string]any{
						"gameId": 70012,
						"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "InProgress",
				"gameData": map[string]any{
					"gameId": 70012,
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
					"teamOne": []any{
						map[string]any{"puuid": "p1", "summonerId": 101, "riotIdGameName": "折木夏凪"},
						map[string]any{"puuid": "p2", "summonerId": 102, "riotIdGameName": "夏小蝶"},
						map[string]any{"puuid": "p3", "summonerId": 103, "riotIdGameName": "ElectronicsS"},
						map[string]any{"puuid": "p4", "summonerId": 104, "riotIdGameName": "无关风月"},
						map[string]any{"puuid": "p5", "summonerId": 105, "riotIdGameName": "落水"},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "p4"
	eng.localSummonerID = 104
	eng.mu.Unlock()
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p4", DisplayName: "无关风月", IsLeader: true},
			{PUUID: "p1", DisplayName: "折木夏凪"},
			{PUUID: "p2", DisplayName: "夏小蝶"},
			{PUUID: "p3", DisplayName: "ElectronicsS"},
			{PUUID: "p5", DisplayName: "落水"},
		},
	})
	_ = eng.Damage().SetMode(damage.Mode221)

	ctx := context.Background()
	lastPhase := "Lobby"
	// ChampSelect hits 404 on champ-select session, but champSelectSkipped/session query records gameId=70012
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureActiveGameID(ctx, client)
	if eng.Damage().Snapshot().FloorOrdered {
		t.Fatal("floors should not be set before teamOne is available")
	}

	// Now game transitions to InProgress with teamOne populated: MUST re-query session because e.floors is still nil!
	inGame.Store(true)
	eng.onPhaseTransition(ctx, client, "InProgress", &lastPhase)
	ds := eng.Damage().Snapshot()
	if !ds.FloorOrdered || ds.Groups[1].PlayerIDs[0] != "p3" {
		t.Fatalf("expected InProgress fallback floors to seat ElectronicsS (p3) on 3F B group even after earlier ChampSelect gameId query, got floorOrdered=%v groups=%+v", ds.FloorOrdered, ds.Groups)
	}

	// Returning to Lobby (e.g. after dodge/exit) clears stale champ-select floors on live roster
	eng.onPhaseTransition(ctx, client, "Lobby", &lastPhase)
	if eng.Damage().Snapshot().FloorOrdered {
		t.Fatal("expected returning to Lobby from in-game phase to clear stale floors")
	}
}

func TestAcceptLastSoloSkipAllowsOneClickLedgerRecovery(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "me-puuid"
	eng.localGameName = "无关风月"
	eng.mu.Unlock()

	// Non-friend 5-stack with no L1/L2/L3/L4 proof gets intercepted by solo guard
	payload := cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_VOICE_STACK",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1120,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "队友A", Floor: 1, Damage: 30000},
			{PUUID: "p2", SummonerName: "队友B", Floor: 2, Damage: 28000},
			{PUUID: "p3", SummonerName: "队友C", Floor: 3, Damage: 41000},
			{PUUID: "me-puuid", SummonerName: "无关风月", Floor: 4, Damage: 35000},
			{PUUID: "p5", SummonerName: "队友E", Floor: 5, Damage: 21000},
		},
	}
	eng.deliverMatchIngest(context.Background(), payload)
	snap := eng.Snapshot()
	if snap.LastSoloSkipGameID != "G_VOICE_STACK" || snap.LastSoloSkipNotice == "" {
		t.Fatalf("expected solo-skip notice with recoverable gameId=G_VOICE_STACK, got %+v", snap)
	}
	if len(eng.Damage().Snapshot().History) != 0 {
		t.Fatal("intercepted match must not auto-settle before user clicks accept")
	}

	// Host clicks "这局是开黑 · 立刻记账": settles immediately with ledger lines!
	rr, err := eng.AcceptLastSoloSkip(context.Background(), "G_VOICE_STACK")
	if err != nil {
		t.Fatalf("AcceptLastSoloSkip failed: %v", err)
	}
	if rr == nil || len(rr.Ledger) == 0 {
		t.Fatalf("expected settled round with ledger lines, got %+v", rr)
	}
	if eng.Snapshot().LastSoloSkipGameID != "" || eng.Snapshot().LastSoloSkipNotice != "" {
		t.Fatal("expected solo-skip notice cleared after AcceptLastSoloSkip")
	}
	if eng.Damage().Snapshot().NightLedger.Rounds != 1 {
		t.Fatalf("expected NightLedger.Rounds=1, got %+v", eng.Damage().Snapshot().NightLedger)
	}
}
