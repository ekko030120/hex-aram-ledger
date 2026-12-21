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
)

func TestV258_BUG1_SavedPinPreservedAndPendingForcedCloudBindScoped(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/rooms/PIN777" {
			_, _ = w.Write([]byte(`{"roomCode":"PIN777","hasPin":true,"room":{"name":"带口令房"}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/rooms/PIN777/verify-pin" && r.Header.Get("X-Room-Pin") == "4321" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	// 1. BindRoom saves PIN into accounts/_manual/cloud_binding.json; PendingForcedCloudBind MUST be false.
	eng := New(Options{ConfigDir: dir, DisableAutoUpdate: true})
	if err := eng.BindRoom(context.Background(), srv.URL, "PIN777", "4321", nil); err != nil {
		t.Fatalf("BindRoom failed: %v", err)
	}
	if _, forced := eng.PendingForcedCloudBind(); forced {
		t.Fatal("BindRoom must not produce a forced pending cloud bind")
	}

	// 2. Clean restart without --room loads RoomCode + Pin from disk.
	eng2 := New(Options{ConfigDir: dir, DisableAutoUpdate: true})
	if eng2.cfg.RoomCode != "PIN777" || eng2.cfg.Pin != "4321" {
		t.Fatalf("expected persisted room+pin loaded from disk, got room=%q pin=%q", eng2.cfg.RoomCode, eng2.cfg.Pin)
	}

	// 3. Defense-in-depth: even if InitialRoom matches saved room without InitialPin, saved PIN is preserved!
	eng3 := New(Options{ConfigDir: dir, InitialServer: srv.URL, InitialRoom: "PIN777", DisableAutoUpdate: true})
	if eng3.cfg.Pin != "4321" {
		t.Fatalf("expected defense-in-depth PIN preservation when InitialRoom matches saved room, got pin=%q", eng3.cfg.Pin)
	}

	// 4. Fresh URI / CLI --room --pin launch exposes PendingForcedCloudBind with exact PIN.
	eng4 := New(Options{
		ConfigDir:         t.TempDir(),
		InitialServer:     srv.URL,
		InitialRoom:       "URI888",
		InitialPin:        "9876",
		DisableAutoUpdate: true,
	})
	b, forced := eng4.PendingForcedCloudBind()
	if !forced || b.RoomCode != "URI888" || b.Pin != "9876" {
		t.Fatalf("expected forced pending bind URI888/9876, got forced=%v bind=%+v", forced, b)
	}
}

func TestV258_NEW1_NotifyShutdownDisconnectSendsDisconnectAndStopsPendingPush(t *testing.T) {
	var disconnectCalls int32
	var postDisconnectSetupCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/rooms/QUIT99" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"roomCode":"QUIT99","hasPin":false,"room":{"name":"退出测试房"}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/rooms/QUIT99/assistant-setup" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if disc, _ := body["disconnect"].(bool); disc {
				atomic.AddInt32(&disconnectCalls, 1)
			} else if atomic.LoadInt32(&disconnectCalls) > 0 {
				atomic.AddInt32(&postDisconnectSetupCalls, 1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	if err := eng.BindRoom(context.Background(), srv.URL, "QUIT99", "", nil); err != nil {
		t.Fatal(err)
	}
	eng.scheduleSetupPush(50 * time.Millisecond)
	eng.NotifyShutdownDisconnect()
	time.Sleep(120 * time.Millisecond)

	if atomic.LoadInt32(&disconnectCalls) != 1 {
		t.Fatalf("expected 1 synchronous disconnect call on shutdown, got %d", disconnectCalls)
	}
	if atomic.LoadInt32(&postDisconnectSetupCalls) != 0 {
		t.Fatalf("expected 0 setup pushes after shutdown disconnect, got %d", postDisconnectSetupCalls)
	}
}

func TestV258_NEW2_PostGameEarlyLeaveAndCrewConfirmPreserveLockedManual212Teams(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "pu-1"
	eng.localGameName = "一楼甲"
	eng.mu.Unlock()

	lobby5 := &lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", DisplayName: "一楼甲", IsLeader: true},
			{PUUID: "pu-2", DisplayName: "二楼乙"},
			{PUUID: "pu-3", DisplayName: "三楼丙"},
			{PUUID: "pu-4", DisplayName: "四楼丁"},
			{PUUID: "pu-5", DisplayName: "五楼戊"},
		},
	}
	eng.Damage().SyncLobbyMembers(lobby5)
	_ = eng.Damage().SetMode(damage.Mode221)
	// Host locks custom 212 teams: move pu-5 into B (solo x2)!
	if err := eng.Damage().AssignPlayerToGroup("pu-5", "B"); err != nil {
		t.Fatal(err)
	}
	// Mark all 5 as known crew so L2 recognizes the 5-person crew.
	for _, m := range lobby5.Members {
		eng.Damage().AddKnownCrew(m.PUUID, m.DisplayName, "manual")
	}

	// Simulate entering WaitingForStats (postGameSettled=false), then a teammate leaves the lobby early!
	eng.mu.Lock()
	eng.phase = "WaitingForStats"
	eng.postGameSettled = false
	eng.mu.Unlock()

	shrunkLobbyJSON, _ := json.Marshal(map[string]any{
		"gameConfig": map[string]any{"queueId": 2400},
		"members": []map[string]any{
			{"puuid": "pu-1", "summonerName": "一楼甲", "isLeader": true},
			{"puuid": "pu-2", "summonerName": "二楼乙"},
			{"puuid": "pu-3", "summonerName": "三楼丙"},
			{"puuid": "pu-4", "summonerName": "四楼丁"},
		},
	})
	lastPhase := "WaitingForStats"
	eng.handleWSEvent(context.Background(), nil, lcu.WSEvent{
		URI:       "/lol-lobby/v2/lobby",
		EventType: "Update",
		Data:      shrunkLobbyJSON,
	}, &lastPhase)

	// Tab 0 MUST still hold all 5 players and locked manual B=[pu-5]!
	ds := eng.Damage().Snapshot()
	if len(ds.Players) != 5 || !ds.GroupsLocked {
		t.Fatalf("post-game lobby churn corrupted Tab 0 before EOG settled! players=%d locked=%v", len(ds.Players), ds.GroupsLocked)
	}

	// Now settle via AcceptLastSoloSkip -> MUST preserve Tab 0's locked manual B=[pu-5]!
	payload := cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "NEW2_SOLO_ACCEPT",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼甲", Damage: 30000},
			{PUUID: "pu-2", SummonerName: "二楼乙", Damage: 30000},
			{PUUID: "pu-3", SummonerName: "三楼丙", Damage: 25000},
			{PUUID: "pu-4", SummonerName: "四楼丁", Damage: 25000},
			{PUUID: "pu-5", SummonerName: "五楼戊", Damage: 40000}, // solo B x2 = 80k -> wins!
		},
	}
	eng.crew.mu.Lock()
	eng.crew.lastSoloSkipGameID = payload.GameID
	eng.crew.lastSoloSkipPayload = &payload
	eng.crew.mu.Unlock()

	rr, err := eng.AcceptLastSoloSkip(context.Background(), payload.GameID)
	if err != nil {
		t.Fatal(err)
	}
	if !rr.GroupsCustomized {
		t.Fatalf("expected AcceptLastSoloSkip to preserve locked manual 212 teams, got %+v", rr)
	}
	foundCustomB := false
	for _, g := range rr.Groups {
		if g.ID == "B" && len(g.Players) == 1 && g.Players[0].PUUID == "pu-5" {
			foundCustomB = true
		}
	}
	if !foundCustomB {
		t.Fatalf("expected B=[pu-5] in AcceptLastSoloSkip settled round, got %+v", rr.Groups)
	}

	// Now re-lock B=[pu-4], put pendingCrewConfirm, and resolve while still in Lobby -> MUST preserve B=[pu-4]!
	eng.Damage().SyncLobbyMembers(lobby5)
	_ = eng.Damage().SetMode(damage.Mode221)
	if err := eng.Damage().AssignPlayerToGroup("pu-4", "B"); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.phase = "Lobby"
	eng.mu.Unlock()
	payload2 := payload
	payload2.GameID = "NEW2_CREW_CONFIRM"
	eng.crew.mu.Lock()
	eng.crew.pendingConfirm = &PendingCrewConfirmation{
		GameID:  payload2.GameID,
		payload: payload2,
		crewEval: CrewEvaluation{
			SuspectedRefs: []suspectedMemberRef{
				{PUUID: "pu-2", Name: "二楼乙"},
				{PUUID: "pu-3", Name: "三楼丙"},
				{PUUID: "pu-4", Name: "四楼丁"},
				{PUUID: "pu-5", Name: "五楼戊"},
			},
		},
	}
	eng.crew.mu.Unlock()

	rr2, err := eng.ResolvePendingCrewConfirm(context.Background(), payload2.GameID, true)
	if err != nil {
		t.Fatal(err)
	}
	foundCustomB2 := false
	for _, g := range rr2.Groups {
		if g.ID == "B" && len(g.Players) == 1 && g.Players[0].PUUID == "pu-4" {
			foundCustomB2 = true
		}
	}
	if !rr2.GroupsCustomized || !foundCustomB2 {
		t.Fatalf("expected ResolvePendingCrewConfirm to preserve locked manual B=[pu-4], got custom=%v groups=%+v", rr2.GroupsCustomized, rr2.Groups)
	}
}

func TestV258_NEW3_DodgeViaReadyCheckOrFailedToLaunchClearsTab0Floors(t *testing.T) {
	for _, abortPhase := range []string{"ReadyCheck", "FailedToLaunch", "TerminatedInError"} {
		t.Run(abortPhase, func(t *testing.T) {
			eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
			eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
				QueueID: 2400,
				Members: []lcu.LobbyMember{
					{PUUID: "pu-1", DisplayName: "一楼", IsLeader: true},
					{PUUID: "pu-2", DisplayName: "二楼"},
					{PUUID: "pu-3", DisplayName: "三楼"},
					{PUUID: "pu-4", DisplayName: "四楼"},
					{PUUID: "pu-5", DisplayName: "五楼"},
				},
			})
			_ = eng.Damage().SetMode(damage.Mode221)
			if !eng.Damage().ApplyChampSelectFloors([]damage.FloorSeat{
				{Floor: 1, PUUID: "pu-1"},
				{Floor: 2, PUUID: "pu-2"},
				{Floor: 3, PUUID: "pu-3"},
				{Floor: 4, PUUID: "pu-4"},
				{Floor: 5, PUUID: "pu-5"},
			}) {
				t.Fatal("expected floors set in ChampSelect")
			}

			lastPhase := "ChampSelect"
			eng.onPhaseTransition(context.Background(), nil, abortPhase, &lastPhase)
			eng.onPhaseTransition(context.Background(), nil, "Matchmaking", &lastPhase)

			snap := eng.Damage().Snapshot()
			if snap.FloorOrdered {
				t.Fatalf("expected FloorOrdered=false after ChampSelect -> %s -> Matchmaking", abortPhase)
			}
			for _, p := range snap.Players {
				if p.Floor != 0 {
					t.Fatalf("expected Floor=0 after %s dodge, got %+v", abortPhase, p)
				}
			}
		})
	}
}

func TestV258_NEW7_CreateAndBindHandoffAndPushAssistantSetupRoomSwitchGuard(t *testing.T) {
	// Part A: CreateAndBindCloudRoom in SeparateAccountLedgers mode while AccountModeManual
	// sets non-forced pendingSessionBind so first fresh LOL account inherits the room.
	var mu sync.Mutex
	var slowRoomASetupStarted = make(chan struct{})
	var releaseSlowRoomASetup = make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms":
			_, _ = w.Write([]byte(`{"roomCode":"CRT123","hostToken":"tok","hasPin":true,"room":{"name":"一键房"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/ROOMBB":
			_, _ = w.Write([]byte(`{"roomCode":"ROOMBB","hasPin":false,"room":{"name":"房间B"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/CRT123/assistant-setup":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if disc, _ := body["disconnect"].(bool); disc {
				_, _ = w.Write([]byte(`{"ok":true}`))
				return
			}
			mu.Lock()
			ch := slowRoomASetupStarted
			slowRoomASetupStarted = nil
			mu.Unlock()
			if ch != nil {
				close(ch)
				<-releaseSlowRoomASetup
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"room A error"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/ROOMBB/assistant-setup":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.cfg.SeparateAccountLedgers = true
	eng.mu.Unlock()
	if err := eng.Damage().SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	created, err := eng.CreateAndBindCloudRoom(context.Background(), srv.URL, "一键房", "5566")
	if err != nil || created.RoomCode != "CRT123" {
		t.Fatalf("CreateAndBindCloudRoom failed: %v %+v", err, created)
	}
	eng.mu.RLock()
	hasPending := eng.pendingSessionBind != nil && eng.pendingSessionBind.RoomCode == "CRT123" && eng.pendingSessionBind.Pin == "5566" && !eng.pendingSessionBind.Force
	eng.mu.RUnlock()
	if !hasPending {
		t.Fatal("expected CreateAndBindCloudRoom in ManualAccountID to preserve non-forced pendingSessionBind")
	}

	// Part B: While Room A's setup push is in flight, switch to Room B -> Room A's failure MUST NOT stamp Room B!
	<-slowRoomASetupStarted
	if err := eng.BindRoom(context.Background(), srv.URL, "ROOMBB", "", nil); err != nil {
		t.Fatalf("BindRoom ROOMBB failed: %v", err)
	}
	// Let Room B push succeed first
	eng.pushAssistantSetup(context.Background(), true)
	// Now release slow Room A error response
	close(releaseSlowRoomASetup)
	time.Sleep(60 * time.Millisecond)

	view := eng.setupSyncSnapshot()
	if view.lastRoom != "ROOMBB" || view.lastErr != "" {
		t.Fatalf("stale in-flight Room A push corrupted Room B setup state! view=%+v", view)
	}

	// Verify fresh account inherits CRT123 in SeparateAccountLedgers mode (using a fresh engine)
	engHand := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	engHand.mu.Lock()
	engHand.cfg.SeparateAccountLedgers = true
	engHand.mu.Unlock()
	if _, err := engHand.CreateAndBindCloudRoom(context.Background(), srv.URL, "一键房", "5566"); err != nil {
		t.Fatal(err)
	}
	engHand.applyCurrentSummoner(context.Background(), nil, summonerInfo{PUUID: "fresh-acc-puuid", Name: "新号"})
	snap := engHand.Snapshot()
	if snap.RoomCode != "CRT123" || !strings.EqualFold(snap.CloudStatus, "connected") {
		t.Fatalf("expected fresh account to inherit CreateAndBindCloudRoom CRT123, got room=%q status=%q", snap.RoomCode, snap.CloudStatus)
	}
}

func TestV258_BUG2_EngineDelayedEogDuringNewChampSelectProtectsNewGameFloorsAndLock(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "pu-1"
	eng.localGameName = "一楼"
	eng.mu.Unlock()
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", DisplayName: "一楼", IsLeader: true},
			{PUUID: "pu-2", DisplayName: "二楼"},
			{PUUID: "pu-3", DisplayName: "三楼"},
			{PUUID: "pu-4", DisplayName: "四楼"},
			{PUUID: "pu-5", DisplayName: "五楼"},
		},
	})
	for _, id := range []string{"pu-1", "pu-2", "pu-3", "pu-4", "pu-5"} {
		eng.Damage().AddKnownCrew(id, id, "manual")
	}
	_ = eng.Damage().SetMode(damage.Mode221)
	// Game 2 has already entered ChampSelect with fresh floors & locked teams + active liveTelemetry!
	eng.Damage().ApplyChampSelectFloors([]damage.FloorSeat{
		{Floor: 1, PUUID: "pu-1"},
		{Floor: 2, PUUID: "pu-2"},
		{Floor: 3, PUUID: "pu-3"},
		{Floor: 4, PUUID: "pu-4"},
		{Floor: 5, PUUID: "pu-5"},
	})
	if err := eng.Damage().AssignPlayerToGroup("pu-5", "B"); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.phase = "ChampSelect"
	eng.lastActiveGameID = "GAME2_ACTIVE"
	eng.liveTelemetry = &cloud.LiveTelemetryPayload{Active: true, Phase: "ChampSelect"}
	eng.mu.Unlock()

	// Delayed Game 1 EOG arrives while Game 2 is already in ChampSelect!
	eng.deliverMatchIngestFull(context.Background(), nil, cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "GAME1_DELAYED",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼", Floor: 5, Damage: 40000},
			{PUUID: "pu-2", SummonerName: "二楼", Floor: 4, Damage: 35000},
			{PUUID: "pu-3", SummonerName: "三楼", Floor: 3, Damage: 30000},
			{PUUID: "pu-4", SummonerName: "四楼", Floor: 2, Damage: 25000},
			{PUUID: "pu-5", SummonerName: "五楼", Floor: 1, Damage: 20000},
		},
	}, false, time.Now().UnixMilli())

	ds := eng.Damage().Snapshot()
	if len(ds.History) != 1 || ds.History[0].GameID != "GAME1_DELAYED" {
		t.Fatalf("expected GAME1_DELAYED settled into history, got %+v", ds.History)
	}
	// Tab 0 MUST still hold Game 2's ChampSelect floors (1..5), GroupsLocked=true, AND liveTelemetry!
	if !ds.GroupsLocked {
		t.Fatal("delayed Game 1 settlement wiped Game 2's GroupsLocked")
	}
	for i, p := range ds.Players {
		if p.Floor != i+1 {
			t.Fatalf("delayed Game 1 settlement wiped Game 2's Floor on %+v", p)
		}
	}
	if snap := eng.Snapshot(); snap.LiveTelemetry == nil || !snap.LiveTelemetry.Active {
		t.Fatalf("delayed Game 1 settlement wiped Game 2's liveTelemetry: %+v", snap.LiveTelemetry)
	}
}

func TestV258_NEW2_InFlightPostGameProtectsLocked212OnQuickPlayAgainLobbyAndLeaveNone(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "pu-1"
	eng.localGameName = "一楼"
	eng.mu.Unlock()
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", DisplayName: "一楼", IsLeader: true},
			{PUUID: "pu-2", DisplayName: "二楼"},
			{PUUID: "pu-3", DisplayName: "三楼"},
			{PUUID: "pu-4", DisplayName: "四楼"},
			{PUUID: "pu-5", DisplayName: "五楼"},
		},
	})
	for _, id := range []string{"pu-1", "pu-2", "pu-3", "pu-4", "pu-5"} {
		eng.Damage().AddKnownCrew(id, id, "manual")
	}
	_ = eng.Damage().SetMode(damage.Mode221)
	// Lock custom 212 teams: A={pu-1,pu-3}, B={pu-5}, C={pu-2,pu-4}
	if err := eng.Damage().AssignPlayerToGroup("pu-5", "B"); err != nil {
		t.Fatal(err)
	}
	if err := eng.Damage().AssignPlayerToGroup("pu-3", "A"); err != nil {
		t.Fatal(err)
	}
	if !eng.Damage().Snapshot().GroupsLocked {
		t.Fatal("expected GroupsLocked=true before quick Play Again")
	}

	// Simulate async EOG backfill in flight while user already clicked "Play Again" -> Lobby
	// (where pu-5 hasn't joined yet, so a 4-member lobby WS update arrives) AND then left -> None.
	eng.mu.Lock()
	eng.phase = "EndOfGame"
	eng.postGameInFlight = true
	eng.mu.Unlock()

	lastPhase := "EndOfGame"
	eng.onPhaseTransition(context.Background(), nil, "Lobby", &lastPhase)
	fourLobby, _ := json.Marshal(map[string]any{
		"gameConfig": map[string]any{"queueId": 2400, "gameMode": "KIWI"},
		"members": []map[string]any{
			{"puuid": "pu-1", "gameName": "一楼", "isLeader": true},
			{"puuid": "pu-2", "gameName": "二楼"},
			{"puuid": "pu-3", "gameName": "三楼"},
			{"puuid": "pu-4", "gameName": "四楼"},
		},
	})
	eng.handleWSEvent(context.Background(), nil, lcu.WSEvent{
		EventType: "Update",
		URI:       "/lol-lobby/v2/lobby",
		Data:      fourLobby,
	}, &lastPhase)
	// Even transitioning to None while postGameInFlight=true MUST NOT wipe Tab 0 yet!
	eng.onPhaseTransition(context.Background(), nil, "None", &lastPhase)

	mid := eng.Damage().Snapshot()
	if len(mid.Players) != 5 || !mid.GroupsLocked {
		t.Fatalf("quick Play Again / Leave Lobby during postGameInFlight wiped Tab 0! players=%d locked=%v", len(mid.Players), mid.GroupsLocked)
	}

	// Now EOG finishes and settles: locked manual B={pu-5} MUST be honored!
	eng.deliverMatchIngestFull(context.Background(), nil, cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "QUICK_PLAY_AGAIN_G1",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼", Floor: 1, Damage: 40000},
			{PUUID: "pu-2", SummonerName: "二楼", Floor: 2, Damage: 35000},
			{PUUID: "pu-3", SummonerName: "三楼", Floor: 3, Damage: 30000},
			{PUUID: "pu-4", SummonerName: "四楼", Floor: 4, Damage: 25000},
			{PUUID: "pu-5", SummonerName: "五楼", Floor: 5, Damage: 20000},
		},
	}, false, time.Now().UnixMilli())
	// Release postGameInFlight and trigger deferred drain reconciliation
	eng.mu.Lock()
	eng.postGameInFlight = false
	eng.mu.Unlock()
	eng.reconcileAfterPostGameDrain(context.Background(), nil)

	after := eng.Damage().Snapshot()
	if len(after.History) != 1 {
		t.Fatalf("expected 1 settled round, got %d", len(after.History))
	}
	foundB5 := false
	for _, g := range after.History[0].Groups {
		if g.ID == "B" && len(g.Players) == 1 && g.Players[0].PUUID == "pu-5" {
			foundB5 = true
		}
	}
	if !foundB5 {
		t.Fatalf("expected settled round to preserve locked manual B={pu-5}, got %+v", after.History[0].Groups)
	}
	// After drain in phase=None, deferred ClearLiveLobby MUST have cleaned up live lobby!
	if len(after.Players) != 0 {
		t.Fatalf("expected deferred ClearLiveLobby after postGameInFlight drain in phase=None, got %d players", len(after.Players))
	}
}

func TestV258_NEW1_NotifyShutdownDisconnectCancelsInFlightSetupPush(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	var mu sync.Mutex
	var sawDisconnect bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/SHDC01":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": "SHDC01",
				"hasPin":   false,
				"room":     map[string]any{"name": "关机取消在途推送"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/SHDC01/assistant-setup":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if disc, _ := body["disconnect"].(bool); disc {
				mu.Lock()
				sawDisconnect = true
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "disconnected": true})
				return
			}
			select {
			case <-started:
			default:
				close(started)
			}
			<-r.Context().Done()
			select {
			case <-canceled:
			default:
				close(canceled)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	if err := eng.Damage().SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.BindRoom(context.Background(), srv.URL, "SHDC01", "", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight setup push to start")
	}

	eng.NotifyShutdownDisconnect()

	select {
	case <-canceled:
	case <-time.After(1 * time.Second):
		t.Fatal("expected NotifyShutdownDisconnect to cancel in-flight setup push HTTP request")
	}
	mu.Lock()
	gotDisc := sawDisconnect
	mu.Unlock()
	if !gotDisc {
		t.Fatal("expected NotifyShutdownDisconnect to send disconnect: true")
	}
}
