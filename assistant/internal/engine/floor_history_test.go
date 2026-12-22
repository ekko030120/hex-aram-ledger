package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func makeMockAramGameDetail(gameID int64, queueID int, withEnemies bool) map[string]any {
	identities := []map[string]any{
		{"participantId": 1, "player": map[string]any{"puuid": "p1", "summonerId": 101, "gameName": "玩家甲", "tagLine": "1001"}},
		{"participantId": 2, "player": map[string]any{"puuid": "p2", "summonerId": 102, "gameName": "玩家乙", "tagLine": "1002"}},
		{"participantId": 3, "player": map[string]any{"puuid": "p3", "summonerId": 103, "gameName": "玩家丙", "tagLine": "1003"}},
		{"participantId": 4, "player": map[string]any{"puuid": "p4", "summonerId": 104, "gameName": "玩家丁", "tagLine": "1004"}},
		{"participantId": 5, "player": map[string]any{"puuid": "p5", "summonerId": 105, "gameName": "玩家戊", "tagLine": "1005"}},
	}
	participants := []map[string]any{
		{"participantId": 4, "teamId": 100, "championId": 99, "stats": map[string]any{"win": true, "totalDamageDealtToChampions": 24000}},
		{"participantId": 2, "teamId": 100, "championId": 145, "stats": map[string]any{"win": true, "totalDamageDealtToChampions": 22000}},
		{"participantId": 5, "teamId": 100, "championId": 126, "stats": map[string]any{"win": true, "totalDamageDealtToChampions": 30000}},
		{"participantId": 1, "teamId": 100, "championId": 103, "stats": map[string]any{"win": true, "totalDamageDealtToChampions": 21000}},
		{"participantId": 3, "teamId": 100, "championId": 222, "stats": map[string]any{"win": true, "totalDamageDealtToChampions": 23000}},
	}
	if withEnemies {
		for i := 6; i <= 10; i++ {
			identities = append(identities, map[string]any{
				"participantId": i,
				"player": map[string]any{
					"puuid":      "enemy-" + string(rune('0'+i-5)),
					"summonerId": 200 + i,
					"gameName":   "对手" + string(rune('A'+i-6)),
					"tagLine":    "2000",
				},
			})
			participants = append(participants, map[string]any{
				"participantId": i,
				"teamId":        200,
				"championId":    86,
				"stats":         map[string]any{"win": false, "totalDamageDealtToChampions": 18000},
			})
		}
	}
	return map[string]any{
		"gameId":                gameID,
		"queueId":               queueID,
		"gameMode":              "KIWI",
		"mapId":                 12,
		"gameDuration":          960,
		"participantIdentities": identities,
		"participants":          participants,
	}
}

func TestFloorHistoryPersistsAndPreventsCrossGameContamination(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-match-history/v1/games/1001":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(1001, 2400, true))
		case "/lol-match-history/v1/games/999":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(999, 2400, true))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.mu.Unlock()
	eng.Damage().SetMode(damage.Mode221)

	// Record Game 1001 floors (reversed vs participantId: p5=1F, p4=2F, p2=3F, p1=4F, p3=5F)
	eng.recordGameFloors("1001", lcu.RebuildFloorSnapshot([]lcu.FloorEntry{
		{PUUID: "p5", SummonerName: "玩家戊"},
		{PUUID: "p4", SummonerName: "玩家丁"},
		{PUUID: "p2", SummonerName: "玩家乙"},
		{PUUID: "p1", SummonerName: "玩家甲"},
		{PUUID: "p3", SummonerName: "玩家丙"},
	}))
	if _, err := os.Stat(filepath.Join(cfgDir, "floor_history.json")); err != nil {
		t.Fatalf("expected floor_history.json persisted, stat err: %v", err)
	}

	// Simulate live Game 1002 currently in ChampSelect with totally different floors (p1=1F..p5=5F)
	eng.mu.Lock()
	eng.floorsGameID = "1002"
	eng.floors = lcu.RebuildFloorSnapshot([]lcu.FloorEntry{
		{PUUID: "p1", SummonerName: "玩家甲"},
		{PUUID: "p2", SummonerName: "玩家乙"},
		{PUUID: "p3", SummonerName: "玩家丙"},
		{PUUID: "p4", SummonerName: "玩家丁"},
		{PUUID: "p5", SummonerName: "玩家戊"},
	})
	eng.mu.Unlock()

	// 1. Importing unseen older Game 999 while Game 1002 is live MUST NOT inherit Game 1002's floors!
	p999, err := eng.PullMatchByID(context.Background(), "999")
	if err != nil {
		t.Fatalf("PullMatchByID(999) failed: %v", err)
	}
	for _, pl := range p999.Players {
		if pl.Floor != 0 {
			t.Fatalf("cross-game floor contamination on unseen game 999! player %s got floor %d", pl.SummonerName, pl.Floor)
		}
	}
	snap := eng.Damage().Snapshot()
	if snap.ActiveRound == nil || snap.ActiveRound.FloorsKnown {
		t.Fatalf("expected FloorsKnown=false on unseen game 999, got %+v", snap.ActiveRound)
	}

	// 2. Importing Game 1001 while Game 1002 is live MUST recover Game 1001's exact floors (p2 = 3F in B!)
	p1001, err := eng.PullMatchByID(context.Background(), "1001")
	if err != nil {
		t.Fatalf("PullMatchByID(1001) failed: %v", err)
	}
	if len(p1001.Players) != 5 || p1001.Players[0].PUUID != "p5" || p1001.Players[2].PUUID != "p2" || p1001.Players[2].Floor != 3 {
		t.Fatalf("expected Game 1001 floors recovered (1F=p5, 3F=p2), got %+v", p1001.Players)
	}
	snap = eng.Damage().Snapshot()
	if snap.ActiveRound == nil || !snap.ActiveRound.FloorsKnown {
		t.Fatalf("expected FloorsKnown=true for Game 1001, got %+v", snap.ActiveRound)
	}
	foundP2InB := false
	for _, g := range snap.ActiveRound.Groups {
		if g.ID == "B" {
			for _, sp := range g.Players {
				if sp.PUUID == "p2" {
					foundP2InB = true
				}
			}
		}
	}
	if !foundP2InB {
		t.Fatalf("expected 3F p2 seated in B group for Game 1001, got groups=%+v", snap.ActiveRound.Groups)
	}

	// 3. Restart a brand-new Engine on the same ConfigDir and verify floor_history.json survives restart
	eng2 := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	restored := eng2.floorsForGame("1001", false)
	if restored == nil || restored.ResolveFloor("p2", 0, "", 0, "") != 3 || restored.ResolveFloor("p5", 0, "", 0, "") != 1 {
		t.Fatalf("floor_history.json did not persist across restart: %+v", restored)
	}
	if unseen := eng2.floorsForGame("999", false); unseen != nil {
		t.Fatalf("expected nil floors for unseen game 999 after restart, got %+v", unseen)
	}
}

func TestPullMatchByIDDoesNotLeakCustom10IncludeAllToRegularARAM(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-match-history/v1/games/2001":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(2001, 2400, true))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.mu.Unlock()

	// Tab 0 is in custom10 mode, but we import a regular 5v5 ARAM game (2001)
	eng.Damage().SetMode(damage.ModeCustom10)
	payload, err := eng.PullMatchByID(context.Background(), "2001")
	if err != nil {
		t.Fatalf("PullMatchByID(2001) failed: %v", err)
	}
	if len(payload.Players) != 5 {
		t.Fatalf("expected only 5 allied players for regular ARAM import even when Tab 0 is custom10, got %d (%+v)", len(payload.Players), payload.Players)
	}
}

func TestPullLatestMatchHonorsTab0Manual212GroupsForJustFinishedGame(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-end-of-game/v1/eog-stats-block":
			// Simulate EOG already dismissed -> PullLatestMatch falls back to Match History
			w.WriteHeader(http.StatusNotFound)
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"games": map[string]any{
					"games": []any{
						map[string]any{
							"gameId":       8888,
							"queueId":      2400,
							"gameMode":     "KIWI",
							"mapId":        12,
							"gameDuration": 960,
						},
					},
				},
			})
		case "/lol-match-history/v1/games/8888":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(8888, 2400, true))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.lastActiveGameID = "8888"
	eng.mu.Unlock()

	eng.Damage().SetMode(damage.Mode221)
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID:  "party-5p",
		QueueID:  2400,
		GameMode: "KIWI",
		MapID:    12,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", SummonerID: 101, GameName: "玩家甲", TagLine: "1001", DisplayName: "玩家甲", IsLeader: true},
			{PUUID: "p2", SummonerID: 102, GameName: "玩家乙", TagLine: "1002", DisplayName: "玩家乙"},
			{PUUID: "p3", SummonerID: 103, GameName: "玩家丙", TagLine: "1003", DisplayName: "玩家丙"},
			{PUUID: "p4", SummonerID: 104, GameName: "玩家丁", TagLine: "1004", DisplayName: "玩家丁"},
			{PUUID: "p5", SummonerID: 105, GameName: "玩家戊", TagLine: "1005", DisplayName: "玩家戊"},
		},
	})
	// Host manually picks p5 (30000 damage) as B x2 solo!
	if err := eng.Damage().AssignPlayerToGroup("p5", "B"); err != nil {
		t.Fatalf("AssignPlayerToGroup failed: %v", err)
	}

	if _, err := eng.PullLatestMatch(context.Background()); err != nil {
		t.Fatalf("PullLatestMatch failed: %v", err)
	}
	snap := eng.Damage().Snapshot()
	if snap.ActiveRound == nil {
		t.Fatalf("expected settled ActiveRound")
	}
	if !snap.ActiveRound.GroupsCustomized {
		t.Fatalf("expected GroupsCustomized=true from Tab 0 locked manual teams")
	}
	if len(snap.ActiveRound.WinnerLabels) != 1 || snap.ActiveRound.WinnerLabels[0] != "B 组" {
		t.Fatalf("expected p5 in B x2 (60000) to win, got winners=%+v groups=%+v", snap.ActiveRound.WinnerLabels, snap.ActiveRound.Groups)
	}
}

func TestChampSelectWithoutGameIDStillPersistsFloorHistoryAcrossInProgressAndLobby(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "ChampSelect",
				"gameData": map[string]any{
					"gameId": 9001,
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
				},
			})
		case "/lol-match-history/v1/games/9001":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(9001, 2400, true))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.mu.Unlock()
	eng.Damage().SetMode(damage.Mode221)

	lastPhase := "Lobby"
	eng.onPhaseTransition(context.Background(), client, "ChampSelect", &lastPhase)
	// Simulate standard Riot/WeGame ChampSelect session payload with NO gameId (0),
	// reversed floors vs participantId: p5=1F, p4=2F, p2=3F, p1=4F, p3=5F.
	eng.captureChampSelect(context.Background(), client, map[string]any{
		"gameId": 0,
		"myTeam": []any{
			map[string]any{"cellId": 0, "puuid": "p5", "summonerId": 105, "gameName": "玩家戊", "championId": 126},
			map[string]any{"cellId": 1, "puuid": "p4", "summonerId": 104, "gameName": "玩家丁", "championId": 99},
			map[string]any{"cellId": 2, "puuid": "p2", "summonerId": 102, "gameName": "玩家乙", "championId": 145},
			map[string]any{"cellId": 3, "puuid": "p1", "summonerId": 101, "gameName": "玩家甲", "championId": 103},
			map[string]any{"cellId": 4, "puuid": "p3", "summonerId": 103, "gameName": "玩家丙", "championId": 222},
		},
	})
	// Advance InProgress -> Lobby (wipes transient e.floors!)
	eng.onPhaseTransition(context.Background(), client, "InProgress", &lastPhase)
	eng.onPhaseTransition(context.Background(), client, "Lobby", &lastPhase)

	// Now importing Game 9001 MUST recover its persisted 1F-5F floors (3F = p2 in B!)
	p9001, err := eng.PullMatchByID(context.Background(), "9001")
	if err != nil {
		t.Fatalf("PullMatchByID(9001) failed: %v", err)
	}
	if len(p9001.Players) != 5 || p9001.Players[2].PUUID != "p2" || p9001.Players[2].Floor != 3 {
		t.Fatalf("lost ChampSelect floors when session lacked gameId! got %+v", p9001.Players)
	}
	snap := eng.Damage().Snapshot()
	if snap.ActiveRound == nil || !snap.ActiveRound.FloorsKnown {
		t.Fatalf("expected FloorsKnown=true for Game 9001, got %+v", snap.ActiveRound)
	}
}

func TestPullMatchByIDHonorsTab0ManualTeamsForJustFinishedMatchOnly(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-match-history/v1/games/8888":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(8888, 2400, true))
		case "/lol-match-history/v1/games/7777":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(7777, 2400, true))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.lastActiveGameID = "8888"
	eng.phase = "Lobby"
	eng.mu.Unlock()

	eng.Damage().SetMode(damage.Mode221)
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-5p", QueueID: 2400, GameMode: "KIWI", MapID: 12,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", SummonerID: 101, GameName: "玩家甲", DisplayName: "玩家甲", IsLeader: true},
			{PUUID: "p2", SummonerID: 102, GameName: "玩家乙", DisplayName: "玩家乙"},
			{PUUID: "p3", SummonerID: 103, GameName: "玩家丙", DisplayName: "玩家丙"},
			{PUUID: "p4", SummonerID: 104, GameName: "玩家丁", DisplayName: "玩家丁"},
			{PUUID: "p5", SummonerID: 105, GameName: "玩家戊", DisplayName: "玩家戊"},
		},
	})
	// Host manually picks p5 (30000 dmg) as B×2
	if err := eng.Damage().AssignPlayerToGroup("p5", "B"); err != nil {
		t.Fatal(err)
	}

	// 1. Importing just-finished Game 8888 via PullMatchByID MUST honor Tab 0's locked B=[p5]!
	if _, err := eng.PullMatchByID(context.Background(), "8888"); err != nil {
		t.Fatal(err)
	}
	snap := eng.Damage().Snapshot()
	if snap.ActiveRound == nil || !snap.ActiveRound.GroupsCustomized || len(snap.ActiveRound.WinnerLabels) != 1 || snap.ActiveRound.WinnerLabels[0] != "B 组" {
		t.Fatalf("expected PullMatchByID(8888) to honor locked Tab 0 B=[p5], got %+v", snap.ActiveRound)
	}

	// 2. Importing older Game 7777 MUST NOT inherit Game 8888's locked Tab 0 groups!
	if _, err := eng.PullMatchByID(context.Background(), "7777"); err != nil {
		t.Fatal(err)
	}
	snap = eng.Damage().Snapshot()
	if snap.ActiveRound == nil || snap.ActiveRound.GroupsCustomized || snap.ActiveRound.FloorsKnown {
		t.Fatalf("expected older Game 7777 to remain uncustomized/floorless, got custom=%v floors=%v", snap.ActiveRound.GroupsCustomized, snap.ActiveRound.FloorsKnown)
	}
}

func TestPullLatestMatchDoesNotContaminateCachedEOGWithNextGameChampSelectFloors(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-end-of-game/v1/eog-stats-block":
			// Stale Game 1001 EOG cached in client while user is already in ChampSelect for Game 1002
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId":     1001,
				"queueType":  "KIWI",
				"gameMode":   "KIWI",
				"gameLength": 920,
				"localPlayer": map[string]any{
					"teamId": 100,
					"stats":  map[string]any{"WIN": 1},
				},
				"teams": []any{
					map[string]any{
						"teamId":        100,
						"isPlayerTeam":  true,
						"isWinningTeam": true,
						"players": []any{
							map[string]any{"puuid": "p1", "summonerId": 101, "riotIdGameName": "玩家甲", "championId": 103, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 20000}},
							map[string]any{"puuid": "p2", "summonerId": 102, "riotIdGameName": "玩家乙", "championId": 145, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 21000}},
							map[string]any{"puuid": "p3", "summonerId": 103, "riotIdGameName": "玩家丙", "championId": 222, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 22000}},
							map[string]any{"puuid": "p4", "summonerId": 104, "riotIdGameName": "玩家丁", "championId": 99, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 23000}},
							map[string]any{"puuid": "p5", "summonerId": 105, "riotIdGameName": "玩家戊", "championId": 126, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 24000}},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	eng := New(Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.phase = "ChampSelect"
	eng.floorsGameID = ""
	// Live ChampSelect floors belong to the NEW Game 1002!
	eng.floors = lcu.RebuildFloorSnapshot([]lcu.FloorEntry{
		{PUUID: "p5", SummonerName: "玩家戊"},
		{PUUID: "p4", SummonerName: "玩家丁"},
		{PUUID: "p3", SummonerName: "玩家丙"},
		{PUUID: "p2", SummonerName: "玩家乙"},
		{PUUID: "p1", SummonerName: "玩家甲"},
	})
	eng.mu.Unlock()

	p, err := eng.PullLatestMatch(context.Background())
	if err != nil {
		t.Fatalf("PullLatestMatch failed: %v", err)
	}
	for _, pl := range p.Players {
		if pl.Floor != 0 {
			t.Fatalf("next-game ChampSelect floors contaminated cached EOG 1001! got %+v", p.Players)
		}
	}
}

func TestRepushLastIngestReflectsTab1ManualTeamEdit(t *testing.T) {
	var received []cloud.MatchIngestPayload
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/rooms/ABCD12/ingest" {
			var p cloud.MatchIngestPayload
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			received = append(received, p)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"duplicate": false, "ingest": map[string]any{"id": "ing-1"}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer cloudSrv.Close()

	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-match-history/v1/games/5050" {
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(5050, 2400, true))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	defer cleanup()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "ABCD12"
	eng.cloudStatus = "connected"
	eng.mu.Unlock()

	// Import floorless historical match 5050 (default order puts p3 in B×2)
	if _, err := eng.PullMatchByID(context.Background(), "5050"); err != nil {
		t.Fatalf("PullMatchByID(5050) failed: %v", err)
	}
	snap := eng.Damage().Snapshot()
	if snap.ActiveRound == nil {
		t.Fatal("expected ActiveRound after PullMatchByID")
	}

	// User edits teams on Tab 1: pick p5 (30000 dmg) into B×2 -> B wins (60000 vs A & C)
	if _, err := eng.Damage().AssignRoundPlayerGroup(snap.ActiveRound.ID, "p5", "B"); err != nil {
		t.Fatalf("AssignRoundPlayerGroup failed: %v", err)
	}

	// Click 「重新同步到网页」 -> cloud room MUST receive ForceRepush=true with p5 in B (mult=2) & updated WinnerLabels
	if err := eng.RepushLastIngest(context.Background()); err != nil {
		t.Fatalf("RepushLastIngest failed: %v", err)
	}
	if len(received) != 1 {
		t.Fatalf("expected 1 cloud ingest, got %d", len(received))
	}
	got := received[0]
	if !got.ForceRepush {
		t.Fatalf("expected ForceRepush=true on RepushLastIngest")
	}
	if len(got.WinnerLabels) != 1 || got.WinnerLabels[0] != "B 组" {
		t.Fatalf("expected updated WinnerLabels=[B 组], got %+v", got.WinnerLabels)
	}
	byPUUID := make(map[string]cloud.MatchIngestPlayer, len(got.Players))
	for _, pl := range got.Players {
		byPUUID[pl.PUUID] = pl
	}
	if byPUUID["p5"].Group != "B" || byPUUID["p5"].GroupMultiplier != 2 {
		t.Fatalf("expected p5 annotated as B (mult=2) after Tab 1 edit, got %+v", byPUUID["p5"])
	}
	if byPUUID["p3"].Group == "B" || byPUUID["p3"].GroupMultiplier == 2 {
		t.Fatalf("expected old solo p3 to lose B/mult=2 after Tab 1 edit, got %+v", byPUUID["p3"])
	}
}
