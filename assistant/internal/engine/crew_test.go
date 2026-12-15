package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/liveclient"
)

func setupTestEngineWithCloud(t *testing.T) (*Engine, *[]cloud.MatchIngestPayload, *[]cloud.LiveTelemetryPayload, *[]cloud.AssistantSetupPayload, *sync.Mutex, func()) {
	t.Helper()
	var mu sync.Mutex
	var ingests []cloud.MatchIngestPayload
	var livePushes []cloud.LiveTelemetryPayload
	var setups []cloud.AssistantSetupPayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/CREW88":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": "CREW88",
				"hasPin":   false,
				"status":   "open",
				"room":     map[string]any{"name": "车队共用房"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/CREW88/ingest":
			var p cloud.MatchIngestPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			ingests = append(ingests, p)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"duplicate": false, "ingest": map[string]any{"id": "ing_1"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/CREW88/live-telemetry":
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			livePushes = append(livePushes, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/CREW88/assistant-setup":
			var p cloud.AssistantSetupPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			setups = append(setups, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "puuid-me"
	eng.localGameName = "我本人"
	eng.localSummonerID = 1001
	eng.lcuStatus = lcu.StatusConnected
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = srv.URL
	eng.cfg.RoomCode = "CREW88"
	eng.mu.Unlock()

	return eng, &ingests, &livePushes, &setups, &mu, srv.Close
}

func makeFivePlayerPayload(gameID string, players []cloud.MatchIngestPlayer) cloud.MatchIngestPayload {
	return cloud.MatchIngestPayload{
		GameID:       gameID,
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "victory",
		Players:      players,
	}
}

func TestCrewL1PositiveAndNegativeIroncladProof(t *testing.T) {
	eng, ingests, _, _, mu, cleanup := setupTestEngineWithCloud(t)
	defer cleanup()

	// Seed friend list containing "puuid-friend1" so we can prove L1 negative solo lobby overrides even L3 friends!
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsByPUUID["puuid-friend1"] = lcu.FriendInfo{PUUID: "puuid-friend1", GameName: "偶遇好友"}
	eng.crew.friendsByNormName["偶遇好友"] = lcu.FriendInfo{PUUID: "puuid-friend1", GameName: "偶遇好友"}
	eng.crew.friendsCount = 1
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.mu.Unlock()

	// --- Case A: L1 negative (1 person solo lobby entering queue) ---
	soloLobby := &lcu.LobbySnapshot{
		PartyID: "party-solo-1",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-me", DisplayName: "我本人", GameName: "我本人", IsLeader: true},
		},
	}
	eng.Damage().SyncLobbyMembers(soloLobby)
	eng.noteLobbyHandoff(soloLobby)
	eng.latchLobbyForMatch(true)
	eng.bindHandoffGameID("G_SOLO_1")

	soloPayload := makeFivePlayerPayload("G_SOLO_1", []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", ChampionName: "杰斯", Damage: 41000},
		{PUUID: "puuid-friend1", SummonerName: "偶遇好友", ChampionName: "金克丝", Damage: 39000},
		{PUUID: "puuid-r1", SummonerName: "路人甲", ChampionName: "盖伦", Damage: 25000},
		{PUUID: "puuid-r2", SummonerName: "路人乙", ChampionName: "拉克丝", Damage: 28000},
		{PUUID: "puuid-r3", SummonerName: "路人丙", ChampionName: "泽拉斯", Damage: 33000},
	})
	eng.deliverMatchIngestFull(context.Background(), nil, soloPayload, false, time.Now().UnixMilli())

	if histLen := len(eng.Damage().Snapshot().History); histLen != 0 {
		t.Fatalf("L1 negative solo lobby must block auto-settlement even if matched with an L3 friend, got hist=%d", histLen)
	}
	mu.Lock()
	ingCount := len(*ingests)
	mu.Unlock()
	if ingCount != 0 {
		t.Fatalf("L1 negative solo lobby must block cloud ingest push, got %d pushes", ingCount)
	}
	if snap := eng.Snapshot(); !strings.Contains(snap.LastSoloSkipNotice, "单排") {
		t.Fatalf("expected LastSoloSkipNotice to be set, got %q", snap.LastSoloSkipNotice)
	}

	// --- Case B: L1 positive (4-person premade lobby + 1 random 5th stranger) ---
	crewLobby := &lcu.LobbySnapshot{
		PartyID: "party-crew-4",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-me", DisplayName: "我本人", GameName: "我本人", IsLeader: true},
			{PUUID: "puuid-c2", DisplayName: "车友二", GameName: "车友二"},
			{PUUID: "puuid-c3", DisplayName: "车友三", GameName: "车友三"},
			{PUUID: "puuid-c4", DisplayName: "车友四", GameName: "车友四"},
		},
	}
	eng.Damage().SyncLobbyMembers(crewLobby)
	eng.noteLobbyHandoff(crewLobby)
	eng.latchLobbyForMatch(true)
	eng.bindHandoffGameID("G_CREW_4")

	crewPayload := makeFivePlayerPayload("G_CREW_4", []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", ChampionName: "杰斯", Damage: 41000},
		{PUUID: "puuid-c2", SummonerName: "车友二", ChampionName: "金克丝", Damage: 39000},
		{PUUID: "puuid-c3", SummonerName: "车友三", ChampionName: "盖伦", Damage: 25000},
		{PUUID: "puuid-c4", SummonerName: "车友四", ChampionName: "拉克丝", Damage: 28000},
		{PUUID: "puuid-stranger5", SummonerName: "补位五楼", ChampionName: "泽拉斯", Damage: 99999},
	})
	eng.deliverMatchIngestFull(context.Background(), nil, crewPayload, false, time.Now().UnixMilli())

	ds := eng.Damage().Snapshot()
	if len(ds.History) != 1 || ds.ActiveRound == nil {
		t.Fatalf("expected 4-man crew match to settle, got hist=%d", len(ds.History))
	}
	if len(ds.ActiveRound.ExcludedPlayers) != 1 || ds.ActiveRound.ExcludedPlayers[0].RawDamage != 99999 {
		t.Fatalf("expected 5th stranger stripped into ExcludedPlayers with full damage 99999, got %+v", ds.ActiveRound.ExcludedPlayers)
	}
	if !strings.Contains(ds.ActiveRound.CrewSummary, "4人车队") {
		t.Fatalf("expected CrewSummary to reflect 4-man crew, got %q", ds.ActiveRound.CrewSummary)
	}
	mu.Lock()
	ingCount = len(*ingests)
	mu.Unlock()
	if ingCount != 1 {
		t.Fatalf("expected 1 cloud ingest push for confirmed crew match, got %d", ingCount)
	}
}

func TestCrewL2SessionPartyAndGracefulDegradation(t *testing.T) {
	eng, _, _, _, _, cleanup := setupTestEngineWithCloud(t)
	defer cleanup()

	// Session with non-zero teamParticipantId grouping me + mate2 (party 77) while others have 0 or 88
	sess := map[string]any{
		"gameData": map[string]any{
			"gameId": 88001,
			"teamOne": []any{
				map[string]any{"puuid": "puuid-me", "summonerName": "我本人", "teamParticipantId": 77},
				map[string]any{"puuid": "puuid-m2", "summonerName": "同排队友", "teamParticipantId": 77},
				map[string]any{"puuid": "puuid-o1", "summonerName": "路人一", "teamParticipantId": 88},
				map[string]any{"puuid": "puuid-o2", "summonerName": "路人二", "teamParticipantId": 88},
				map[string]any{"puuid": "puuid-o3", "summonerName": "路人三", "teamParticipantId": 0},
			},
		},
	}
	eng.noteSessionParty(sess)

	players := []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", Damage: 30000},
		{PUUID: "puuid-m2", SummonerName: "同排队友", Damage: 29000},
		{PUUID: "puuid-o1", SummonerName: "路人一", Damage: 25000},
		{PUUID: "puuid-o2", SummonerName: "路人二", Damage: 24000},
		{PUUID: "puuid-o3", SummonerName: "路人三", Damage: 20000},
	}
	eval := eng.evaluateMatchCrew(context.Background(), nil, "88001", time.Now().UnixMilli(), false, players, true)
	if eval.Kind != CrewVerdictConfirmed || eval.Source != "L2_session" || eval.CrewSize != 2 {
		t.Fatalf("expected L2_session 2-person crew, got %+v", eval)
	}
	if !eval.CrewPUUIDs["puuid-m2"] || eval.CrewPUUIDs["puuid-o1"] {
		t.Fatalf("unexpected L2 crew members: %+v", eval.CrewPUUIDs)
	}

	// Graceful degradation when session has teamParticipantId == 0 -> falls back to L3/L4 (here solo)
	sessZero := map[string]any{
		"gameData": map[string]any{
			"gameId": 88002,
			"teamOne": []any{
				map[string]any{"puuid": "puuid-me", "summonerName": "我本人", "teamParticipantId": 0},
				map[string]any{"puuid": "puuid-m2", "summonerName": "同排队友", "teamParticipantId": 0},
			},
		},
	}
	eng.noteSessionParty(sessZero)
	evalDeg := eng.evaluateMatchCrew(context.Background(), nil, "88002", time.Now().UnixMilli(), false, players, true)
	if evalDeg.Kind != CrewVerdictSolo || evalDeg.Source != "solo" {
		t.Fatalf("expected graceful degradation to solo when teamParticipantId=0 and no L3/L4 signals, got %+v", evalDeg)
	}
}

func TestCrewL3FriendsAndAcquaintanceBook(t *testing.T) {
	// Serve read-only /lol-chat/v1/friends including an offline friend
	var friendsHit int32
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-chat/v1/friends" {
			atomic.AddInt32(&friendsHit, 1)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"puuid": "puuid-off-friend", "gameName": "离线老哥", "gameTag": "1234", "availability": "offline", "note": "宿舍"},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer lcuSrv.Close()

	eng, _, _, _, _, cleanup := setupTestEngineWithCloud(t)
	defer cleanup()
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)

	// Also add one local acquaintance (via knownCrew)
	eng.Damage().AddKnownCrew("puuid-acq", "熟人小王", "test")

	players := []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", Damage: 35000},
		{PUUID: "puuid-off-friend", SummonerName: "离线老哥#1234", Damage: 32000},
		{PUUID: "puuid-acq", SummonerName: "熟人小王", Damage: 29000},
		{PUUID: "puuid-rand1", SummonerName: "陌生甲", Damage: 40000},
		{PUUID: "puuid-rand2", SummonerName: "陌生乙", Damage: 45000},
	}
	eval := eng.evaluateMatchCrew(context.Background(), lcuClient, "G_L3", time.Now().UnixMilli(), false, players, false)
	if atomic.LoadInt32(&friendsHit) != 1 {
		t.Fatalf("expected 1 read-only /lol-chat/v1/friends fetch, got %d", atomic.LoadInt32(&friendsHit))
	}
	if eval.Kind != CrewVerdictConfirmed || eval.CrewSize != 3 || !strings.Contains(eval.BadgeLabel, "3人车队") || !strings.Contains(eval.BadgeLabel, "含1好友") {
		t.Fatalf("expected 3-person L3 crew (me + offline friend + local acq), got %+v", eval)
	}
	if eval.CrewPUUIDs["puuid-rand1"] || !eval.CrewPUUIDs["puuid-off-friend"] || !eval.CrewPUUIDs["puuid-acq"] {
		t.Fatalf("unexpected L3 crew map: %+v", eval.CrewPUUIDs)
	}
}

func TestCrewL4CoplayThresholdsClusterCrossSessionAndSuspectedConfirm(t *testing.T) {
	eng, ingests, _, _, mu, cleanup := setupTestEngineWithCloud(t)
	defer cleanup()

	nowMs := time.Now().UnixMilli()
	oneHourAgo := nowMs - int64(30*time.Minute/time.Millisecond)
	threeHoursAgo := nowMs - int64(3*time.Hour/time.Millisecond)
	fourHoursAgo := nowMs - int64(4*time.Hour/time.Millisecond)

	// Helper to seed L4 coplay cache
	seedCoplay := func(recs []*lcu.MatchCoplayRecord) {
		eng.crew.mu.Lock()
		eng.crew.initLocked()
		eng.crew.coplayByGameID = make(map[string]*lcu.MatchCoplayRecord)
		eng.crew.coplayCacheOrd = nil
		eng.crew.recentGameOrder = nil
		for _, r := range recs {
			eng.crew.coplayByGameID[r.GameID] = r
			eng.crew.coplayCacheOrd = append(eng.crew.coplayCacheOrd, r.GameID)
			eng.crew.recentGameOrder = append(eng.crew.recentGameOrder, r.GameID)
		}
		eng.crew.mu.Unlock()
	}

	// 1. Single non-friend met 2 games in a row within <= 2h -> CrewVerdictSuspected -> non-blocking confirm banner!
	seedCoplay([]*lcu.MatchCoplayRecord{
		{GameID: "PREV_1", CreatedAtMs: oneHourAgo, CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-duo", DisplayName: "连排小哥", NormName: "连排小哥"}}},
	})
	suspectedPayload := makeFivePlayerPayload("CURR_SUSPECT", []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", ChampionName: "拉克丝", Damage: 34000},
		{PUUID: "puuid-duo", SummonerName: "连排小哥", ChampionName: "泽拉斯", Damage: 36000},
		{PUUID: "puuid-x1", SummonerName: "路人A", ChampionName: "盖伦", Damage: 20000},
		{PUUID: "puuid-x2", SummonerName: "路人B", ChampionName: "艾希", Damage: 22000},
		{PUUID: "puuid-x3", SummonerName: "路人C", ChampionName: "琴女", Damage: 18000},
	})
	eng.deliverMatchIngestFull(context.Background(), nil, suspectedPayload, false, nowMs)

	if len(eng.Damage().Snapshot().History) != 0 {
		t.Fatalf("suspected duo (2 games within <=2h) must NOT silently settle, got hist=%d", len(eng.Damage().Snapshot().History))
	}
	snap := eng.Snapshot()
	if snap.PendingCrewConfirm == nil || snap.PendingCrewConfirm.GameID != "CURR_SUSPECT" {
		t.Fatalf("expected non-blocking PendingCrewConfirm for CURR_SUSPECT, got %+v", snap.PendingCrewConfirm)
	}

	// User clicks "[是车友，入账]" -> settles 2-man crew, strips 3 strangers to ExcludedPlayers, remembers in knownCrew, pushes to cloud!
	rr, err := eng.ResolvePendingCrewConfirm(context.Background(), "CURR_SUSPECT", true)
	if err != nil || rr == nil {
		t.Fatalf("ResolvePendingCrewConfirm accept failed: rr=%+v err=%v", rr, err)
	}
	if len(rr.ExcludedPlayers) != 3 {
		t.Fatalf("expected 3 strangers in ExcludedPlayers after accepting suspected duo, got %d", len(rr.ExcludedPlayers))
	}
	if ok, _ := eng.Damage().IsLocalAcquaintance("puuid-duo", "连排小哥"); !ok {
		t.Fatalf("expected accepted suspected teammate to be persisted in local acquaintance book")
	}
	mu.Lock()
	pushed := len(*ingests)
	mu.Unlock()
	if pushed != 1 {
		t.Fatalf("expected 1 cloud ingest push after confirming suspected duo, got %d", pushed)
	}

	// Test ignore branch as well on another suspected player
	seedCoplay([]*lcu.MatchCoplayRecord{
		{GameID: "PREV_IGN", CreatedAtMs: oneHourAgo, CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-ign", DisplayName: "偶遇撞车", NormName: "偶遇撞车"}}},
	})
	eng.deliverMatchIngestFull(context.Background(), nil, makeFivePlayerPayload("CURR_IGN", []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", Damage: 30000},
		{PUUID: "puuid-ign", SummonerName: "偶遇撞车", Damage: 31000},
	}), false, nowMs)
	if eng.Snapshot().PendingCrewConfirm == nil {
		t.Fatal("expected PendingCrewConfirm for CURR_IGN")
	}
	rrIgn, errIgn := eng.ResolvePendingCrewConfirm(context.Background(), "CURR_IGN", false)
	if errIgn != nil || rrIgn != nil {
		t.Fatalf("expected nil round and nil err on ignore, got rr=%+v err=%v", rrIgn, errIgn)
	}
	if eng.Snapshot().PendingCrewConfirm != nil || len(eng.Damage().Snapshot().History) != 1 {
		t.Fatalf("expected pending cleared and history unchanged at 1")
	}

	// 2. 2 games AND cross-session span > 2h -> direct CrewVerdictConfirmed!
	seedCoplay([]*lcu.MatchCoplayRecord{
		{GameID: "OLD_3H", CreatedAtMs: threeHoursAgo, CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-cross", DisplayName: "跨时段车友", NormName: "跨时段车友"}}},
	})
	evalCross := eng.evaluateMatchCrew(context.Background(), nil, "G_CROSS", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人"},
		{PUUID: "puuid-cross", SummonerName: "跨时段车友"},
		{PUUID: "puuid-r1", SummonerName: "陌生人"},
	}, false)
	if evalCross.Kind != CrewVerdictConfirmed || evalCross.CrewSize != 2 {
		t.Fatalf("expected 2 games with >2h span to be directly confirmed, got %+v", evalCross)
	}

	// 3. 2 games within <= 2h BUT >= 2 repeated teammates in same match (3+ cluster) -> direct CrewVerdictConfirmed!
	seedCoplay([]*lcu.MatchCoplayRecord{
		{GameID: "PREV_CLUSTER", CreatedAtMs: oneHourAgo, CoPlayers: []lcu.CoplayMember{
			{PUUID: "puuid-cl1", DisplayName: "团簇甲", NormName: "团簇甲"},
			{PUUID: "puuid-cl2", DisplayName: "团簇乙", NormName: "团簇乙"},
		}},
	})
	evalCluster := eng.evaluateMatchCrew(context.Background(), nil, "G_CLUSTER", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人"},
		{PUUID: "puuid-cl1", SummonerName: "团簇甲"},
		{PUUID: "puuid-cl2", SummonerName: "团簇乙"},
		{PUUID: "puuid-r1", SummonerName: "路人"},
	}, false)
	if evalCluster.Kind != CrewVerdictConfirmed || evalCluster.CrewSize != 3 {
		t.Fatalf("expected 3+ cluster (2 repeated teammates in same match) to be directly confirmed, got %+v", evalCluster)
	}

	// 4. >= 3 games in recent 20 -> direct CrewVerdictConfirmed!
	seedCoplay([]*lcu.MatchCoplayRecord{
		{GameID: "PREV_A", CreatedAtMs: fourHoursAgo, CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-reg", DisplayName: "老车友", NormName: "老车友"}}},
		{GameID: "PREV_B", CreatedAtMs: oneHourAgo, CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-reg", DisplayName: "老车友", NormName: "老车友"}}},
	})
	eval3 := eng.evaluateMatchCrew(context.Background(), nil, "G_THREE", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人"},
		{PUUID: "puuid-reg", SummonerName: "老车友"},
	}, false)
	if eval3.Kind != CrewVerdictConfirmed || eval3.CrewSize != 2 {
		t.Fatalf("expected >=3 co-play games to be directly confirmed, got %+v", eval3)
	}
}

func TestSoloLiveTelemetryPausesCloudPushAndNeverWipesSharedRoomOnExit(t *testing.T) {
	eng, _, livePushes, setups, mu, cleanup := setupTestEngineWithCloud(t)
	defer cleanup()

	// 1-person solo lobby -> BuildAssistantSetup must be inactive & pushAssistantSetup must NOT overwrite shared cloud room!
	soloLobby := &lcu.LobbySnapshot{
		PartyID: "party-solo-live",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-me", DisplayName: "我本人", GameName: "我本人", IsLeader: true},
		},
	}
	eng.Damage().SyncLobbyMembers(soloLobby)
	if setup := eng.BuildAssistantSetup(); setup.Active {
		t.Fatalf("1-person LCU lobby BuildAssistantSetup must have Active=false, got %+v", setup)
	}
	eng.pushAssistantSetup(context.Background(), true)
	mu.Lock()
	setupCount := len(*setups)
	mu.Unlock()
	if setupCount != 0 {
		t.Fatalf("1-person LCU lobby must NEVER overwrite shared cloud room assistant-setup, got %d pushes", setupCount)
	}

	// Enter queue solo -> L1 handoff SoloConfirmed = true
	eng.noteLobbyHandoff(soloLobby)
	eng.latchLobbyForMatch(true)

	// Live game data arrives from port 2999
	liveData := &liveclient.AllGameData{
		ActivePlayer: liveclient.ActivePlayer{SummonerName: "我本人#1001"},
		GameData:     liveclient.LiveGameData{GameMode: "ARAM", GameTime: 300, MapNumber: 12},
		AllPlayers: []liveclient.LivePlayer{
			{SummonerName: "我本人#1001", ChampionName: "杰斯", Team: "ORDER", Level: 10},
			{SummonerName: "路人甲#2001", ChampionName: "盖伦", Team: "ORDER", Level: 10},
		},
	}
	eng.applyLiveClientData(context.Background(), liveData)

	// Local UI / HUD MUST still receive LiveTelemetry, while cloud push MUST be paused (0 pushes)!
	snap := eng.Snapshot()
	if snap.LiveTelemetry == nil || !snap.LiveTelemetryCloudPaused {
		t.Fatalf("expected local LiveTelemetry populated AND LiveTelemetryCloudPaused=true, got tel=%v paused=%v", snap.LiveTelemetry != nil, snap.LiveTelemetryCloudPaused)
	}
	mu.Lock()
	liveCount := len(*livePushes)
	mu.Unlock()
	if liveCount != 0 {
		t.Fatalf("expected 0 cloud live-telemetry pushes during solo match, got %d", liveCount)
	}

	// When solo game ends and clearCloudLiveTelemetry(forcePush=true) runs, MUST NOT push Active=false to friends' shared room!
	eng.clearCloudLiveTelemetry(context.Background(), true)
	mu.Lock()
	liveCountAfterClear := len(*livePushes)
	mu.Unlock()
	if liveCountAfterClear != 0 {
		t.Fatalf("exiting a suppressed solo match must NOT send Active=false to wipe friends' shared cloud room, got %d pushes", liveCountAfterClear)
	}

	// Enabling AutoRecordSolo resumes cloud telemetry pushes immediately
	eng.SetAutoRecordSolo(true)
	eng.applyLiveClientData(context.Background(), liveData)
	mu.Lock()
	liveCountOverride := len(*livePushes)
	mu.Unlock()
	if liveCountOverride != 1 {
		t.Fatalf("expected cloud live-telemetry push when AutoRecordSolo=true, got %d", liveCountOverride)
	}
}

func TestWSLobbyDelete404AndPhaseNoneClearLiveLobby(t *testing.T) {
	var lobbyStatus int32 = http.StatusNotFound
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-lobby/v2/lobby" {
			w.WriteHeader(int(atomic.LoadInt32(&lobbyStatus)))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer lcuSrv.Close()
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)

	eng := New(Options{ConfigDir: t.TempDir()})
	seedLobby := func() {
		eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
			PartyID: "p1",
			QueueID: 2400,
			Members: []lcu.LobbyMember{
				{PUUID: "p1", DisplayName: "甲"},
				{PUUID: "p2", DisplayName: "乙"},
			},
		})
	}

	// 1. Exact /lol-lobby/v2/lobby Delete in Lobby phase -> clears live lobby
	seedLobby()
	lastPhase := "Lobby"
	eng.handleWSEvent(context.Background(), lcuClient, lcu.WSEvent{URI: "/lol-lobby/v2/lobby", EventType: "Delete"}, &lastPhase)
	if ds := eng.Damage().Snapshot(); ds.RosterSource != "lcu" || len(ds.Players) != 0 {
		t.Fatalf("WS exact lobby Delete in Lobby must clear live lobby, got source=%s players=%d", ds.RosterSource, len(ds.Players))
	}

	// 2. Exact /lol-lobby/v2/lobby Delete during ChampSelect (Riot deletes lobby when match starts) -> MUST NOT clear!
	seedLobby()
	eng.mu.Lock()
	eng.phase = "ChampSelect"
	eng.mu.Unlock()
	lastPhase = "ChampSelect"
	eng.handleWSEvent(context.Background(), lcuClient, lcu.WSEvent{URI: "/lol-lobby/v2/lobby", EventType: "Delete"}, &lastPhase)
	if ds := eng.Damage().Snapshot(); len(ds.Players) != 2 {
		t.Fatalf("WS lobby Delete during ChampSelect must NOT clear lobby, got players=%d", len(ds.Players))
	}

	// 3. pollLobby HTTP 404 in None/Lobby -> clears live lobby
	seedLobby()
	eng.mu.Lock()
	eng.phase = "Lobby"
	eng.mu.Unlock()
	eng.pollLobby(context.Background(), lcuClient)
	if ds := eng.Damage().Snapshot(); len(ds.Players) != 0 {
		t.Fatalf("pollLobby HTTP 404 in Lobby must clear live lobby, got players=%d", len(ds.Players))
	}

	// 4. phase == "None" transition -> clears live lobby
	seedLobby()
	prevPhase := "Lobby"
	eng.onPhaseTransition(context.Background(), lcuClient, "None", &prevPhase)
	if ds := eng.Damage().Snapshot(); len(ds.Players) != 0 {
		t.Fatalf("transition to phase=None must clear live lobby, got players=%d", len(ds.Players))
	}
}

func TestListRecentMatchesIncludesImportedRoundIDAndCrewBadges(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-chat/v1/friends":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"puuid": "puuid-f1", "gameName": "老铁一", "availability": "online"},
				{"puuid": "puuid-f2", "gameName": "老铁二", "availability": "offline"},
			})
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"games": map[string]any{
					"games": []any{
						map[string]any{
							"gameId":       90001,
							"queueId":      2400,
							"gameMode":     "KIWI",
							"gameDuration": 900,
							"gameCreation": nowMs,
							"participants": []any{map[string]any{"championId": 126, "stats": map[string]any{"kills": 10, "deaths": 3, "assists": 15, "win": true}}},
						},
						map[string]any{
							"gameId":       90002,
							"queueId":      2400,
							"gameMode":     "KIWI",
							"gameDuration": 850,
							"gameCreation": nowMs - 100000,
							"participants": []any{map[string]any{"championId": 222, "stats": map[string]any{"kills": 5, "deaths": 8, "assists": 9, "win": false}}},
						},
					},
				},
			})
		case "/lol-match-history/v1/games/90001":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId":       90001,
				"queueId":      2400,
				"gameCreation": nowMs,
				"participantIdentities": []any{
					map[string]any{"participantId": 1, "player": map[string]any{"puuid": "puuid-me", "gameName": "我本人"}},
					map[string]any{"participantId": 2, "player": map[string]any{"puuid": "puuid-f1", "gameName": "老铁一"}},
					map[string]any{"participantId": 3, "player": map[string]any{"puuid": "puuid-f2", "gameName": "老铁二"}},
					map[string]any{"participantId": 4, "player": map[string]any{"puuid": "puuid-r1", "gameName": "路人一"}},
					map[string]any{"participantId": 5, "player": map[string]any{"puuid": "puuid-r2", "gameName": "路人二"}},
				},
				"participants": []any{
					map[string]any{"participantId": 1, "teamId": 100},
					map[string]any{"participantId": 2, "teamId": 100},
					map[string]any{"participantId": 3, "teamId": 100},
					map[string]any{"participantId": 4, "teamId": 100},
					map[string]any{"participantId": 5, "teamId": 100},
				},
			})
		case "/lol-match-history/v1/games/90002":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId":       90002,
				"queueId":      2400,
				"gameCreation": nowMs - 100000,
				"participantIdentities": []any{
					map[string]any{"participantId": 1, "player": map[string]any{"puuid": "puuid-me", "gameName": "我本人"}},
					map[string]any{"participantId": 2, "player": map[string]any{"puuid": "puuid-s1", "gameName": "陌生甲"}},
					map[string]any{"participantId": 3, "player": map[string]any{"puuid": "puuid-s2", "gameName": "陌生乙"}},
				},
				"participants": []any{
					map[string]any{"participantId": 1, "teamId": 100},
					map[string]any{"participantId": 2, "teamId": 100},
					map[string]any{"participantId": 3, "teamId": 100},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng, _, _, _, _, cleanup := setupTestEngineWithCloud(t)
	defer cleanup()
	eng.mu.Lock()
	eng.lcuClient = lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.mu.Unlock()

	// Pre-import 90001 into damage engine so ImportedRoundID is populated
	rr, err := eng.Damage().ApplyMatchIngestWithOptions(makeFivePlayerPayload("90001", []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "我本人", Damage: 30000},
		{PUUID: "puuid-f1", SummonerName: "老铁一", Damage: 28000},
	}), damage.IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil || rr == nil {
		t.Fatalf("seed round failed: %v", err)
	}

	res, err := eng.ListRecentMatches(context.Background())
	if err != nil {
		t.Fatalf("ListRecentMatches failed: %v", err)
	}
	items := res.Matches
	if len(items) != 2 {
		t.Fatalf("expected 2 recent matches, got %d", len(items))
	}
	if !items[0].AlreadyImported || items[0].ImportedRoundID != rr.ID {
		t.Fatalf("expected match 90001 to carry ImportedRoundID=%s, got %+v", rr.ID, items[0])
	}
	if items[0].CrewBadgeKind != "crew" || items[0].CrewSize != 3 || !strings.Contains(items[0].CrewLabel, "3人车队") {
		t.Fatalf("expected match 90001 crew badge for 3-person crew with 2 friends, got %+v", items[0])
	}
	if items[1].CrewBadgeKind != "solo" || !strings.Contains(items[1].CrewLabel, "单排") {
		t.Fatalf("expected match 90002 solo badge, got %+v", items[1])
	}
}
