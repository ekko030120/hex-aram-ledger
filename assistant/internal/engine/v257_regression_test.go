package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func makeMockFivePlayerEOG(gameID int64, gameType string, withEnemies bool) map[string]any {
	allies := []any{
		map[string]any{"puuid": "p1", "summonerId": 101, "riotIdGameName": "玩家甲", "championId": 103, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 21000, "WIN": 1}},
		map[string]any{"puuid": "p2", "summonerId": 102, "riotIdGameName": "玩家乙", "championId": 145, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 22000, "WIN": 1}},
		map[string]any{"puuid": "p3", "summonerId": 103, "riotIdGameName": "玩家丙", "championId": 222, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 23000, "WIN": 1}},
		map[string]any{"puuid": "p4", "summonerId": 104, "riotIdGameName": "玩家丁", "championId": 99, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 24000, "WIN": 1}},
		map[string]any{"puuid": "p5", "summonerId": 105, "riotIdGameName": "玩家戊", "championId": 126, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 30000, "WIN": 1}},
	}
	teams := []any{
		map[string]any{
			"teamId":        100,
			"isPlayerTeam":  true,
			"isWinningTeam": true,
			"players":       allies,
		},
	}
	if withEnemies {
		enemies := make([]any, 0, 5)
		for i := 1; i <= 5; i++ {
			enemies = append(enemies, map[string]any{
				"puuid":          "enemy-" + string(rune('0'+i)),
				"summonerId":     200 + i,
				"riotIdGameName": "对手" + string(rune('A'+i-1)),
				"championId":     86,
				"stats":          map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 19000, "LOSE": 1},
			})
		}
		teams = append(teams, map[string]any{
			"teamId":        200,
			"isPlayerTeam":  false,
			"isWinningTeam": false,
			"players":       enemies,
		})
	}
	queueType := "KIWI"
	if gameType == "CUSTOM_GAME" {
		queueType = "CUSTOM_GAME"
	}
	return map[string]any{
		"gameId":     gameID,
		"gameType":   gameType,
		"queueType":  queueType,
		"gameMode":   "KIWI",
		"mapId":      12,
		"gameLength": 920,
		"localPlayer": map[string]any{
			"puuid":  "p1",
			"teamId": 100,
			"stats":  map[string]any{"WIN": 1},
		},
		"teams": teams,
	}
}

func jsonRoundTripMap(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := lcu.DecodeJSONUseNumber(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func makeChampSelectPayload(gameID int64, order []struct{ puuid, name string }) map[string]any {
	team := make([]any, 0, len(order))
	for i, m := range order {
		team = append(team, map[string]any{
			"cellId":     i,
			"puuid":      m.puuid,
			"summonerId": 100 + i + 1,
			"gameName":   m.name,
			"championId": 100 + i,
		})
	}
	return map[string]any{
		"gameId": gameID,
		"myTeam": team,
	}
}

// HIGH-1a: ChampSelect dodge MUST NOT poison floor_history.json or cause the next real match to lose its 1F-5F floors.
func TestV257_DodgeDoesNotPoisonFloorHistoryOrDropNextMatchFloors(t *testing.T) {
	cfgDir := t.TempDir()
	var currentSessionGID int64 = 1001
	var sessionReturns404 atomic.Bool

	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/session":
			if sessionReturns404.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "InProgress",
				"gameData": map[string]any{
					"gameId": atomic.LoadInt64(&currentSessionGID),
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
				},
			})
		case "/lol-match-history/v1/games/1002":
			_ = json.NewEncoder(w).Encode(makeMockAramGameDetail(1002, 2400, true))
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

	ctx := context.Background()
	lastPhase := "Lobby"

	// Game 1 enters ChampSelect (gid=1001): p1=1F, p2=2F, p3=3F, p4=4F, p5=5F
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p1", "玩家甲"}, {"p2", "玩家乙"}, {"p3", "玩家丙"}, {"p4", "玩家丁"}, {"p5", "玩家戊"},
	}))

	// Someone dodges Game 1 -> back to Matchmaking!
	eng.onPhaseTransition(ctx, client, "Matchmaking", &lastPhase)
	// Even if a stale uncaptured lastActiveGameID lingered (simulating delayed/missed dodge phase),
	// captureActiveGameID MUST NOT bind unbound Game 2 floors without gameIDQueriedForMatch.
	eng.mu.Lock()
	eng.lastActiveGameID = "1001"
	eng.mu.Unlock()

	// Game 2 enters ChampSelect (session transiently 404 so floorsGameID stays "")
	// Reversed floors: p5=1F, p4=2F, p2=3F, p1=4F, p3=5F
	atomic.StoreInt64(&currentSessionGID, 1002)
	sessionReturns404.Store(true)
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p5", "玩家戊"}, {"p4", "玩家丁"}, {"p2", "玩家乙"}, {"p1", "玩家甲"}, {"p3", "玩家丙"},
	}))

	// Game 2 starts (session now returns 1002!) -> captureActiveGameID MUST fetch 1002 and bind Game 2's floors to 1002!
	sessionReturns404.Store(false)
	eng.onPhaseTransition(ctx, client, "InProgress", &lastPhase)

	eng.mu.RLock()
	gotFloorsGID := eng.floorsGameID
	gotActiveGID := eng.lastActiveGameID
	eng.mu.RUnlock()
	if gotActiveGID != "1002" || gotFloorsGID != "1002" {
		t.Fatalf("expected Game 2 bound to 1002 after dodge, got active=%q floorsGID=%q", gotActiveGID, gotFloorsGID)
	}
	// Dodged Game 1 (1001) MUST NOT have been overwritten with Game 2's floors (p2=3F)
	if f1001 := eng.floorsForGame("1001", false); f1001 != nil && f1001.ResolveFloor("p2", 0, "", 0, "") == 3 {
		t.Fatalf("dodged game 1001 floor_history was poisoned with Game 2 floors! %+v", f1001.Entries)
	}
	// Game 2 (1002) MUST have its exact floors persisted even after returning to Lobby
	eng.onPhaseTransition(ctx, client, "Lobby", &lastPhase)
	p1002, err := eng.PullMatchByID(ctx, "1002")
	if err != nil {
		t.Fatalf("PullMatchByID(1002) failed: %v", err)
	}
	if len(p1002.Players) != 5 || p1002.Players[0].PUUID != "p5" || p1002.Players[2].PUUID != "p2" || p1002.Players[2].Floor != 3 {
		t.Fatalf("Game 2 lost its 1F-5F floors after Game 1 dodge! got %+v", p1002.Players)
	}
}

// HIGH-1b: WS ChampSelect arriving BEFORE gameflow-phase "ChampSelect" after a dodge MUST NOT bind Game 2 floors to dodged Game 1's sessionModeGID.
func TestV257_WSChampSelectRaceAfterDodgeDoesNotReuseDodgedSessionModeGID(t *testing.T) {
	cfgDir := t.TempDir()
	var currentSessionGID int64 = 2001

	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "ChampSelect",
				"gameData": map[string]any{
					"gameId": atomic.LoadInt64(&currentSessionGID),
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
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
	eng.mu.Unlock()

	ctx := context.Background()
	lastPhase := "Lobby"

	// Game 1 ChampSelect (gid=2001)
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p1", "玩家甲"}, {"p2", "玩家乙"}, {"p3", "玩家丙"}, {"p4", "玩家丁"}, {"p5", "玩家戊"},
	}))

	// Dodge -> Lobby (must clear sessionModeKnown / sessionModeGID / sessionFetchTried!)
	eng.onPhaseTransition(ctx, client, "Lobby", &lastPhase)

	// Game 2 starts: WS ChampSelect arrives BEFORE gameflow-phase "ChampSelect"
	atomic.StoreInt64(&currentSessionGID, 2002)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p5", "玩家戊"}, {"p4", "玩家丁"}, {"p2", "玩家乙"}, {"p1", "玩家甲"}, {"p3", "玩家丙"},
	}))

	eng.mu.RLock()
	gotFloorsGID := eng.floorsGameID
	gotSessionGID := eng.sessionModeGID
	eng.mu.RUnlock()
	if gotFloorsGID != "2002" || gotSessionGID != "2002" {
		t.Fatalf("WS ChampSelect race after dodge reused stale dodged gid! floorsGID=%q sessionModeGID=%q", gotFloorsGID, gotSessionGID)
	}
	if f2002 := eng.floorsForGame("2002", false); f2002 == nil || f2002.ResolveFloor("p2", 0, "", 0, "") != 3 {
		t.Fatalf("expected Game 2002 floors persisted with p2=3F, got %+v", f2002)
	}
}

// MEDIUM-1: ModeCustom10 on Tab 0 MUST NOT leak 5 enemy players on regular 5v5 ARAM matches across PullLatestMatch EOG,
// deliverNormalizedMatchDetail, and processEogPayload, while real CUSTOM_GAME still captures all 10 players automatically.
func TestV257_Custom10OnTab0DoesNotLeakEnemiesOnRegularARAMPostGamePaths(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-end-of-game/v1/eog-stats-block":
			_ = json.NewEncoder(w).Encode(makeMockFivePlayerEOG(3001, "MATCHED_GAME", true))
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
	eng.cfg.AutoRecordSolo = true
	eng.mu.Unlock()
	if err := eng.Damage().SetMode(damage.ModeCustom10); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	// 1. PullLatestMatch EOG path on regular 5v5 ARAM -> 5 allies only
	p1, err := eng.PullLatestMatch(ctx)
	if err != nil {
		t.Fatalf("PullLatestMatch EOG failed: %v", err)
	}
	if len(p1.Players) != 5 {
		t.Fatalf("PullLatestMatch EOG leaked enemies in ModeCustom10: got %d players", len(p1.Players))
	}

	// 2. deliverNormalizedMatchDetail path on regular 5v5 ARAM -> 5 allies only
	eng.deliverNormalizedMatchDetail(ctx, nil, jsonRoundTripMap(t, makeMockAramGameDetail(3002, 2400, true)))
	if got := eng.Snapshot().LastIngest; got == nil || got.GameID != "3002" || len(got.Players) != 5 {
		t.Fatalf("deliverNormalizedMatchDetail leaked enemies in ModeCustom10: got %+v", got)
	}

	// 3. processEogPayload path on regular 5v5 ARAM -> 5 allies only
	if !eng.processEogPayload(ctx, nil, makeMockFivePlayerEOG(3003, "MATCHED_GAME", true), "3003") {
		t.Fatalf("expected processEogPayload(3003) to succeed")
	}
	if got := eng.Snapshot().LastIngest; got == nil || got.GameID != "3003" || len(got.Players) != 5 {
		t.Fatalf("processEogPayload leaked enemies in ModeCustom10: got %+v", got)
	}

	// 4. Positive control: real CUSTOM_GAME still includes all 10 players automatically in BOTH paths!
	if !eng.processEogPayload(ctx, nil, makeMockFivePlayerEOG(3004, "CUSTOM_GAME", true), "3004") {
		t.Fatalf("expected processEogPayload(3004 custom) to succeed")
	}
	if got := eng.Snapshot().LastIngest; got == nil || got.GameID != "3004" || len(got.Players) != 10 {
		t.Fatalf("real CUSTOM_GAME EOG must include all 10 players, got %+v", got)
	}

	customDetail := makeMockAramGameDetail(3005, 3270, true)
	customDetail["gameType"] = "CUSTOM_GAME"
	eng.deliverNormalizedMatchDetail(ctx, nil, jsonRoundTripMap(t, customDetail))
	if got := eng.Snapshot().LastIngest; got == nil || got.GameID != "3005" || len(got.Players) != 10 {
		t.Fatalf("real CUSTOM_GAME match detail must include all 10 players, got %+v", got)
	}
}

// MEDIUM-2: Delayed Game 1 settlement via processEogPayload or deliverNormalizedMatchDetail MUST NOT steal
// Game 2's unbound ChampSelect / active floors when in ChampSelect or when lastActiveGameID belongs to fresh Game 2.
func TestV257_DelayedSettlementDoesNotBindNextGameChampSelectFloors(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "p1"
	eng.localSummonerID = 101
	eng.cfg.AutoRecordSolo = true
	eng.phase = "ChampSelect"
	eng.floorsGameID = ""
	eng.floors = lcu.RebuildFloorSnapshot([]lcu.FloorEntry{
		{PUUID: "p5", SummonerName: "玩家戊"},
		{PUUID: "p4", SummonerName: "玩家丁"},
		{PUUID: "p2", SummonerName: "玩家乙"},
		{PUUID: "p1", SummonerName: "玩家甲"},
		{PUUID: "p3", SummonerName: "玩家丙"},
	})
	eng.mu.Unlock()

	ctx := context.Background()

	// 1. Delayed Game 5001 arrives via processEogPayload while user is in Game 2 ChampSelect
	if !eng.processEogPayload(ctx, nil, makeMockFivePlayerEOG(5001, "MATCHED_GAME", false), "") {
		t.Fatalf("expected delayed processEogPayload(5001) to settle")
	}
	if got := eng.Snapshot().LastIngest; got == nil || got.GameID != "5001" {
		t.Fatalf("unexpected LastIngest for 5001: %+v", got)
	} else {
		for _, pl := range got.Players {
			if pl.Floor != 0 {
				t.Fatalf("delayed EOG 5001 stole Game 2 ChampSelect floors! %+v", got.Players)
			}
		}
	}
	if fh := eng.floorsForGame("5001", false); fh != nil {
		t.Fatalf("floor_history was poisoned for delayed EOG 5001: %+v", fh)
	}

	// 2. Delayed Game 5002 arrives via deliverNormalizedMatchDetail while in ChampSelect
	eng.deliverNormalizedMatchDetail(ctx, nil, jsonRoundTripMap(t, makeMockAramGameDetail(5002, 2400, true)))
	if got := eng.Snapshot().LastIngest; got == nil || got.GameID != "5002" {
		t.Fatalf("unexpected LastIngest for 5002: %+v", got)
	} else {
		for _, pl := range got.Players {
			if pl.Floor != 0 {
				t.Fatalf("delayed detail 5002 stole Game 2 ChampSelect floors! %+v", got.Players)
			}
		}
	}
	if fh := eng.floorsForGame("5002", false); fh != nil {
		t.Fatalf("floor_history was poisoned for delayed detail 5002: %+v", fh)
	}

	// 3. User moved to InProgress for fresh Game 6002 -> delayed Game 6001 via deliverNormalizedMatchDetail must NOT steal floors
	eng.mu.Lock()
	eng.phase = "InProgress"
	eng.lastActiveGameID = "6002"
	eng.mu.Unlock()
	eng.deliverNormalizedMatchDetail(ctx, nil, jsonRoundTripMap(t, makeMockAramGameDetail(6001, 2400, true)))
	if fh := eng.floorsForGame("6001", false); fh != nil {
		t.Fatalf("delayed detail 6001 stole Game 6002 unbound floors: %+v", fh)
	}

	// 4. Positive control: Game 6002 finishes in EndOfGame with lagged already-captured lastActiveGameID="6001"
	eng.mu.Lock()
	eng.phase = "EndOfGame"
	eng.lastActiveGameID = "6001" // already captured above -> freshLastGID == ""
	eng.mu.Unlock()
	eng.deliverNormalizedMatchDetail(ctx, nil, jsonRoundTripMap(t, makeMockAramGameDetail(6002, 2400, true)))
	if fh := eng.floorsForGame("6002", false); fh == nil || fh.ResolveFloor("p2", 0, "", 0, "") != 3 {
		t.Fatalf("expected live EndOfGame 6002 to bind its own unbound floors, got %+v", fh)
	}
}

// Hygiene 1: Switching accounts in both isolated and shared-ledger modes MUST reset e.floorsGameID alongside e.floors.
func TestV257_AccountSwitchResetsFloorsGameIDInBothModes(t *testing.T) {
	ctx := context.Background()

	// 1. Shared-ledger mode (default)
	engShared := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	engShared.applyCurrentSummoner(ctx, nil, summonerInfo{PUUID: "acc-1", SummonerID: 1, Name: "号一"})
	engShared.mu.Lock()
	engShared.floors = lcu.RebuildFloorSnapshot([]lcu.FloorEntry{{PUUID: "p1", SummonerName: "甲"}, {PUUID: "p2", SummonerName: "乙"}})
	engShared.floorsGameID = "9901"
	engShared.mu.Unlock()

	engShared.applyCurrentSummoner(ctx, nil, summonerInfo{PUUID: "acc-2", SummonerID: 2, Name: "号二"})
	engShared.mu.RLock()
	if engShared.floors != nil || engShared.floorsGameID != "" {
		t.Fatalf("shared-ledger account switch leaked floorsGameID=%q floors=%v", engShared.floorsGameID, engShared.floors)
	}
	engShared.mu.RUnlock()

	// 2. Per-account isolated mode
	engIso := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	engIso.mu.Lock()
	engIso.cfg.SeparateAccountLedgers = true
	engIso.mu.Unlock()
	engIso.applyCurrentSummoner(ctx, nil, summonerInfo{PUUID: "acc-1", SummonerID: 1, Name: "号一"})
	engIso.mu.Lock()
	engIso.floors = lcu.RebuildFloorSnapshot([]lcu.FloorEntry{{PUUID: "p1", SummonerName: "甲"}, {PUUID: "p2", SummonerName: "乙"}})
	engIso.floorsGameID = "9902"
	engIso.mu.Unlock()

	engIso.applyCurrentSummoner(ctx, nil, summonerInfo{PUUID: "acc-2", SummonerID: 2, Name: "号二"})
	engIso.mu.RLock()
	if engIso.floors != nil || engIso.floorsGameID != "" {
		t.Fatalf("isolated account switch leaked floorsGameID=%q floors=%v", engIso.floorsGameID, engIso.floors)
	}
	engIso.mu.RUnlock()
}

// Hygiene 6: buildCloudRoomPayload MUST order initial cloud seats following ds.Groups when GroupsLocked && !FloorOrdered.
func TestV257_BuildCloudRoomPayloadOrdersInitialSeatsByLockedGroups(t *testing.T) {
	ds := damage.StateSnapshot{
		Mode:          damage.Mode221,
		EffectiveMode: damage.Mode221,
		GroupsLocked:  true,
		FloorOrdered:  false,
		Players: []damage.Player{
			{ID: "p1", Name: "甲", Factor: 100},
			{ID: "p2", Name: "乙", Factor: 100},
			{ID: "p3", Name: "丙", Factor: 100},
			{ID: "p4", Name: "丁", Factor: 100},
			{ID: "p5", Name: "戊", Factor: 100},
		},
		// Host manually put p4,p5 in A, p1 in B (x2), p2,p3 in C (even intentionally given out-of-order slice C, B, A!)
		Groups: []damage.Group{
			{ID: "C", Label: "C 组", Multiplier: 1, PlayerIDs: []string{"p2", "p3"}},
			{ID: "B", Label: "B 组", Multiplier: 2, Accent: true, PlayerIDs: []string{"p1"}},
			{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: []string{"p4", "p5"}},
		},
		LedgerRule: damage.DefaultLedgerRule(),
	}
	payload, _ := buildCloudRoomPayload(ds, "212手选测试", "甲", time.Now())
	rawPlayers, ok := payload["players"].([]map[string]any)
	if !ok || len(rawPlayers) != 5 {
		t.Fatalf("unexpected players payload: %#v", payload["players"])
	}
	gotNames := make([]string, len(rawPlayers))
	for i, pl := range rawPlayers {
		gotNames[i], _ = pl["name"].(string)
	}
	want := []string{"丁", "戊", "甲", "乙", "丙"}
	for i := range want {
		if gotNames[i] != want[i] {
			t.Fatalf("expected locked-group seat order A->B->C %v, got %v", want, gotNames)
		}
	}
}

// Review Regression 1: Non-in-game WS /lol-gameflow/v1/session carrying dodged gameId MUST NOT re-poison
// sessionModeGID / lastActiveGameID; FailedToLaunch & WS-session-before-ChampSelect dodge MUST clear dodged
// lastActiveGameID so Game 2 EOG is never rejected; direct ChampSelect->ChampSelect with different roster
// MUST invalidate stale sessionModeGID.
func TestV257_Review_DodgeSessionEventAndFailedLaunchAndDirectJumpHardening(t *testing.T) {
	cfgDir := t.TempDir()
	var currentSessionGID int64 = 7101
	var sessionReturns404 atomic.Bool

	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/session":
			if sessionReturns404.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": "ChampSelect",
				"gameData": map[string]any{
					"gameId": atomic.LoadInt64(&currentSessionGID),
					"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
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
	eng.cfg.AutoRecordSolo = true
	eng.mu.Unlock()

	ctx := context.Background()
	lastPhase := "Lobby"

	// 1. Game 1 ChampSelect (gid=7101), then dodged -> Matchmaking
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p1", "玩家甲"}, {"p2", "玩家乙"}, {"p3", "玩家丙"}, {"p4", "玩家丁"}, {"p5", "玩家戊"},
	}))
	eng.onPhaseTransition(ctx, client, "Matchmaking", &lastPhase)

	// Residual WS /lol-gameflow/v1/session for Matchmaking still carrying dodged gameId=7101!
	eng.captureGameIDFromSessionWithClient(ctx, client, map[string]any{
		"phase": "Matchmaking",
		"gameData": map[string]any{
			"gameId": 7101,
			"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
		},
	})
	eng.mu.RLock()
	if eng.sessionModeKnown || eng.sessionModeGID != "" || eng.lastActiveGameID != "" {
		t.Fatalf("Matchmaking session event re-poisoned state! known=%v modeGID=%q activeGID=%q",
			eng.sessionModeKnown, eng.sessionModeGID, eng.lastActiveGameID)
	}
	eng.mu.RUnlock()

	// 2. Game 2: WS /lol-gameflow/v1/session (ChampSelect, 7102) arrives BEFORE onPhaseTransition("ChampSelect"),
	// then Game 2 is dodged via FailedToLaunch -> Lobby -> lastActiveGameID MUST be cleared!
	atomic.StoreInt64(&currentSessionGID, 7102)
	eng.captureGameIDFromSessionWithClient(ctx, client, map[string]any{
		"phase": "ChampSelect",
		"gameData": map[string]any{
			"gameId": 7102,
			"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
		},
	})
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.onPhaseTransition(ctx, client, "FailedToLaunch", &lastPhase)
	eng.onPhaseTransition(ctx, client, "Lobby", &lastPhase)
	if got := eng.getFreshExpectedGameID(); got != "" {
		t.Fatalf("expected dodged/failed Game 7102 cleared from lastActiveGameID, got %q", got)
	}

	// 3. Game 3 (7103) enters ChampSelect, then dodges directly into Game 4 (7104) ChampSelect with NO intermediate
	// phase event (only different floor order in ChampSelect payload, gameId=0)!
	atomic.StoreInt64(&currentSessionGID, 7103)
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p1", "玩家甲"}, {"p2", "玩家乙"}, {"p3", "玩家丙"}, {"p4", "玩家丁"}, {"p5", "玩家戊"},
	}))
	atomic.StoreInt64(&currentSessionGID, 7104)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p5", "玩家戊"}, {"p4", "玩家丁"}, {"p2", "玩家乙"}, {"p1", "玩家甲"}, {"p3", "玩家丙"},
	}))
	eng.mu.RLock()
	gotFloorsGID := eng.floorsGameID
	gotSessionGID := eng.sessionModeGID
	eng.mu.RUnlock()
	if gotFloorsGID != "7104" || gotSessionGID != "7104" {
		t.Fatalf("direct ChampSelect->ChampSelect with new floor order reused dodged 7103! floorsGID=%q sessionModeGID=%q", gotFloorsGID, gotSessionGID)
	}

	// 4. Even if Game 4 is dodged directly after WS-session-before-ChampSelect -> Game 5 (7105) with transient session 404
	// MUST settle via processEogPayload (never rejected by stale dodged expectedGID)!
	eng.onPhaseTransition(ctx, client, "Matchmaking", &lastPhase)
	if got := eng.getFreshExpectedGameID(); got != "" {
		t.Fatalf("expected dodged Game 7104 cleared on Matchmaking, got %q", got)
	}
	sessionReturns404.Store(true)
	eng.onPhaseTransition(ctx, client, "ChampSelect", &lastPhase)
	eng.captureChampSelect(ctx, client, makeChampSelectPayload(0, []struct{ puuid, name string }{
		{"p5", "玩家戊"}, {"p4", "玩家丁"}, {"p2", "玩家乙"}, {"p1", "玩家甲"}, {"p3", "玩家丙"},
	}))
	eng.onPhaseTransition(ctx, client, "InProgress", &lastPhase)
	eng.onPhaseTransition(ctx, client, "EndOfGame", &lastPhase)
	if !eng.processEogPayload(ctx, nil, makeMockFivePlayerEOG(7105, "MATCHED_GAME", false), eng.getFreshExpectedGameID()) {
		t.Fatalf("Game 7105 EOG failed to settle after dodge chain!")
	}
	if fh := eng.floorsForGame("7105", false); fh == nil || fh.ResolveFloor("p2", 0, "", 0, "") != 3 {
		t.Fatalf("expected Game 7105 floors persisted with p2=3F, got %+v", fh)
	}
}

// Review Regression 2: Delayed Game 1 settlement while Game 2 is already InProgress (with transient session 404,
// gameIDQueriedForMatch=false, lastActiveGameID still Game 1) MUST NOT steal Game 2's unbound floors;
// and PullLatestMatch EOG MUST ignore already-captured lastActiveGameID when binding fresh Game 2 unbound floors.
func TestV257_Review_DelayedGame1DuringGame2InProgressAndPullLatestEOGUnboundFloors(t *testing.T) {
	cfgDir := t.TempDir()
	client, _, cleanup := newMockLCUClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-end-of-game/v1/eog-stats-block":
			_ = json.NewEncoder(w).Encode(makeMockFivePlayerEOG(8202, "MATCHED_GAME", false))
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
	eng.cfg.AutoRecordSolo = true
	// Game 1 (8201) has NOT settled yet; user already entered Game 2 ChampSelect -> InProgress with session 404!
	eng.phase = "InProgress"
	eng.lastActiveGameID = "8201"
	eng.gameIDQueriedForMatch = false
	eng.floorsGameID = ""
	eng.floors = lcu.RebuildFloorSnapshot([]lcu.FloorEntry{
		{PUUID: "p5", SummonerName: "玩家戊"},
		{PUUID: "p4", SummonerName: "玩家丁"},
		{PUUID: "p2", SummonerName: "玩家乙"},
		{PUUID: "p1", SummonerName: "玩家甲"},
		{PUUID: "p3", SummonerName: "玩家丙"},
	})
	eng.mu.Unlock()

	ctx := context.Background()
	// Delayed Game 1 (8201) arrives via deliverNormalizedMatchDetail during Game 2 InProgress -> MUST NOT steal Game 2 floors!
	eng.deliverNormalizedMatchDetail(ctx, nil, jsonRoundTripMap(t, makeMockAramGameDetail(8201, 2400, true)))
	if fh := eng.floorsForGame("8201", false); fh != nil {
		t.Fatalf("delayed Game 8201 stole Game 2 unbound floors during Game 2 InProgress! %+v", fh)
	}

	// Now 8201 is captured, Game 2 (8202) finishes on EOG while lastActiveGameID still lags at captured "8201":
	// PullLatestMatch EOG MUST still bind Game 2's unbound floors to 8202!
	eng.mu.Lock()
	eng.phase = "EndOfGame"
	eng.mu.Unlock()
	p8202, err := eng.PullLatestMatch(ctx)
	if err != nil {
		t.Fatalf("PullLatestMatch(8202) failed: %v", err)
	}
	if p8202.GameID != "8202" || len(p8202.Players) != 5 || p8202.Players[2].PUUID != "p2" || p8202.Players[2].Floor != 3 {
		t.Fatalf("expected PullLatestMatch EOG 8202 to preserve unbound Game 2 floors (p2=3F), got %+v", p8202.Players)
	}
}

// Review Regression 3: buildCloudRoomPayload preserves deterministic order when multiple players are absent from ds.Groups.
func TestV257_Review_BuildCloudRoomPayloadUnrankedPlayersStayStable(t *testing.T) {
	ds := damage.StateSnapshot{
		Mode:          damage.Mode22,
		EffectiveMode: damage.Mode22,
		GroupsLocked:  true,
		FloorOrdered:  false,
		Players: []damage.Player{
			{ID: "u1", Name: "未分组一", Factor: 100},
			{ID: "p2", Name: "乙", Factor: 100},
			{ID: "u2", Name: "未分组二", Factor: 100},
			{ID: "p1", Name: "甲", Factor: 100},
			{ID: "u3", Name: "未分组三", Factor: 100},
		},
		Groups: []damage.Group{
			{ID: "B", Label: "B 组", Multiplier: 1, PlayerIDs: []string{"p2"}},
			{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: []string{"p1"}},
		},
		LedgerRule: damage.DefaultLedgerRule(),
	}
	payload, _ := buildCloudRoomPayload(ds, "稳定性测试", "甲", time.Now())
	rawPlayers := payload["players"].([]map[string]any)
	got := make([]string, len(rawPlayers))
	for i, pl := range rawPlayers {
		got[i], _ = pl["name"].(string)
	}
	want := []string{"甲", "乙", "未分组一", "未分组二", "未分组三"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected stable seat order %v, got %v", want, got)
		}
	}
}
