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
	"hex-aram-assistant/internal/protocol"
)

func TestEngineBindURIAndDemoSimulationEndToEnd(t *testing.T) {
	var mu sync.Mutex
	var livePushes []cloud.LiveTelemetryPayload
	var ingestPushes []cloud.MatchIngestPayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/DEMO99":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": "DEMO99",
				"hasPin":   false,
				"status":   "open",
				"room":     map[string]any{"name": "端到端演示桌"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/DEMO99/live-telemetry":
			var tel cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&tel)
			mu.Lock()
			livePushes = append(livePushes, tel)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/DEMO99/ingest":
			var ing cloud.MatchIngestPayload
			_ = json.NewDecoder(r.Body).Decode(&ing)
			mu.Lock()
			ingestPushes = append(ingestPushes, ing)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"duplicate": false,
				"ingest":    map[string]any{"id": "ing_e2e_1"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	eng := New(Options{
		ConfigDir: t.TempDir(),
	})

	ctx := context.Background()
	uri := protocol.BuildHexAramURI(srv.URL, "DEMO99", "")
	if err := eng.ApplyURI(ctx, uri); err != nil {
		t.Fatalf("ApplyURI failed: %v", err)
	}

	snap := eng.Snapshot()
	if snap.CloudStatus != "connected" || snap.RoomCode != "DEMO99" || snap.RoomName != "端到端演示桌" {
		t.Fatalf("unexpected snapshot after URI bind: %+v", snap)
	}

	ing, err := eng.RunDemoSimulation(ctx, true)
	if err != nil {
		t.Fatalf("RunDemoSimulation failed: %v", err)
	}
	if ing == nil || len(ing.Players) != 5 {
		t.Fatalf("unexpected demo ingest: %+v", ing)
	}

	mu.Lock()
	liveCount := len(livePushes)
	ingestCount := len(ingestPushes)
	mu.Unlock()

	if liveCount != 2 {
		t.Fatalf("expected 2 live telemetry pushes, got %d", liveCount)
	}
	if ingestCount != 1 {
		t.Fatalf("expected 1 post-game ingest push, got %d", ingestCount)
	}
	finalSnap := eng.Snapshot()
	if finalSnap.PushedCount != 1 || finalSnap.LastIngest == nil {
		t.Fatalf("unexpected final snapshot: %+v", finalSnap)
	}
}

func TestEnginePinPreservationSeedSeenLargeGameIDRepushAndChampSelectThrottle(t *testing.T) {
	var telemetryCount int32
	var ingestCount int32

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/PIN888":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": "PIN888",
				"hasPin":   true,
				"status":   "open",
				"room":     map[string]any{"name": "口令保护桌"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/PIN888/verify-pin":
			if r.Header.Get("X-Room-Pin") != "2468" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"message": "口令错误"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/PIN888/live-telemetry":
			if r.Header.Get("X-Room-Pin") != "2468" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			atomic.AddInt32(&telemetryCount, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/PIN888/ingest":
			if r.Header.Get("X-Room-Pin") != "2468" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			atomic.AddInt32(&ingestCount, 1)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"duplicate": false,
				"ingest":    map[string]any{"id": "ing_pin_1"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cloudSrv.Close()

	var summonerLookups int32
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			// 10-digit integer gameId becomes float64 in Go map[string]any; must NOT turn into 7.001234567e+09!
			_, _ = w.Write([]byte(`{"games":{"games":[{"gameId": 7001234567}]}}`))
		case "/lol-summoner/v1/summoners/101":
			atomic.AddInt32(&summonerLookups, 1)
			_, _ = w.Write([]byte(`{"gameName":"炫神"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	ctx := context.Background()

	// 1. Capture match while unbound -> locally stored, NOT marked seenGameIDs yet, repushable after bind
	eng.deliverMatchIngest(ctx, cloud.BuildDemoMatchIngest())
	if s := eng.Snapshot(); s.LastIngest == nil || s.LastIngestPushed {
		t.Fatalf("expected local LastIngest with LastIngestPushed=false when unbound, got %+v", s)
	}

	// 2. Bind PIN-protected room with empty PIN MUST fail
	if err := eng.BindRoom(ctx, cloudSrv.URL, "PIN888", "", nil); err == nil {
		t.Fatal("expected BindRoom to reject empty PIN for PIN-protected room")
	}

	// 3. Bind with valid PIN succeeds
	if err := eng.BindRoom(ctx, cloudSrv.URL, "PIN888", "2468", nil); err != nil {
		t.Fatalf("BindRoom with valid PIN failed: %v", err)
	}

	// 4. Re-bind SAME room toggling includeAllTeams with empty PIN preserves saved PIN!
	allTeams := true
	if err := eng.BindRoom(ctx, cloudSrv.URL, "PIN888", "", &allTeams); err != nil {
		t.Fatalf("re-binding same room with empty PIN should preserve saved PIN, got: %v", err)
	}
	if snap := eng.Snapshot(); !snap.PinSet || !snap.IncludeAllTeams {
		t.Fatalf("expected PinSet=true and IncludeAllTeams=true, got %+v", snap)
	}

	// 5. Repush previously unbound match succeeds with preserved PIN
	if err := eng.RepushLastIngest(ctx); err != nil {
		t.Fatalf("RepushLastIngest failed: %v", err)
	}
	if snap := eng.Snapshot(); !snap.LastIngestPushed || snap.PushedCount != 1 {
		t.Fatalf("expected LastIngestPushed=true and PushedCount=1, got %+v", snap)
	}

	// 6. seedSeenMatches formats 10-digit JSON float64 gameId without scientific notation
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.seedSeenMatches(ctx, lcuClient)
	if !eng.isGameSeen("7001234567") {
		t.Fatal("expected 10-digit gameId 7001234567 to be marked seen (without scientific notation mismatch)")
	}

	// 7. captureChampSelect caches summoner lookups and throttles identical WS bursts
	// Opt into solo recording here so the single-player ChampSelect fixture isn't held by Fail-Closed solo guard.
	eng.SetAutoRecordSolo(true)
	for i := 0; i < 5; i++ {
		var cs map[string]any
		_ = json.Unmarshal([]byte(`{"myTeam":[{"cellId":1,"summonerId":101,"championId":126}]}`), &cs)
		eng.captureChampSelect(ctx, lcuClient, cs)
	}
	time.Sleep(150 * time.Millisecond)
	if got := atomic.LoadInt32(&summonerLookups); got != 1 {
		t.Fatalf("expected 1 cached summoner lookup across 5 WS bursts, got %d", got)
	}
	if got := atomic.LoadInt32(&telemetryCount); got != 1 {
		t.Fatalf("expected 1 throttled ChampSelect telemetry push across 5 identical bursts, got %d", got)
	}
	if got := atomic.LoadInt32(&ingestCount); got != 1 {
		t.Fatalf("expected 1 ingest push, got %d", got)
	}
}

func TestEngineLobbySyncAssetProxyAndRemakeHandling(t *testing.T) {
	var profileCalls int32
	var iconCalls int32

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v2/summoners/puuid/p-2":
			atomic.AddInt32(&profileCalls, 1)
			_, _ = w.Write([]byte(`{"gameName":"冰霜女巫","tagLine":"001","profileIconId":4020}`))
		case "/lol-game-data/assets/v1/profile-icons/4020.jpg":
			atomic.AddInt32(&iconCalls, 1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("JPEG4020"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.mu.Lock()
	eng.lcuClient = lcuClient
	eng.mu.Unlock()

	ctx := context.Background()
	var lobby map[string]any
	_ = json.Unmarshal([]byte(`{
		"gameConfig": {"queueId": 2400},
		"members": [
			{"puuid": "p-1", "summonerId": 1, "gameName": "寒冰队长", "summonerIconId": 4010, "isLeader": true},
			{"puuid": "p-2", "summonerId": 2}
		]
	}`), &lobby)

	// Capture lobby twice -> summoner lookup cached
	eng.captureLobby(ctx, lcuClient, lobby)
	eng.captureLobby(ctx, lcuClient, lobby)
	if got := atomic.LoadInt32(&profileCalls); got != 1 {
		t.Fatalf("expected 1 cached summoner profile lookup, got %d", got)
	}
	dsnap := eng.Damage().Snapshot()
	if len(dsnap.Players) != 2 || dsnap.Players[1].Name != "冰霜女巫" || dsnap.Players[1].ProfileIconID != 4020 {
		t.Fatalf("unexpected synced damage roster: %+v", dsnap.Players)
	}

	// Asset proxy fetches and caches profile icon
	b1, ct1, err := eng.FetchLCUProfileIcon(ctx, 4020)
	if err != nil || string(b1) != "JPEG4020" || ct1 != "image/jpeg" {
		t.Fatalf("FetchLCUProfileIcon failed: data=%q ct=%q err=%v", string(b1), ct1, err)
	}
	_, _, _ = eng.FetchLCUProfileIcon(ctx, 4020)
	if got := atomic.LoadInt32(&iconCalls); got != 1 {
		t.Fatalf("expected 1 cached LCU icon fetch, got %d", got)
	}

	// Deliver remake ingest -> recorded locally as remake, leaderboard valid rounds remains 0
	eng.deliverMatchIngest(ctx, cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "REMAKE_999",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 185,
		MatchOutcome:    "remake",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "寒冰队长", PUUID: "p-1", Damage: 800},
			{SummonerName: "冰霜女巫", PUUID: "p-2", Damage: 600},
		},
	})
	dsnap2 := eng.Damage().Snapshot()
	if dsnap2.ActiveRound == nil || !dsnap2.ActiveRound.IsRemake || dsnap2.Leaderboard.ValidRounds != 0 || dsnap2.Leaderboard.RemakeRounds != 1 {
		t.Fatalf("expected remake recorded cleanly without counting valid round: %+v", dsnap2.Leaderboard)
	}
}

func TestConsecutiveTwoGameStaleEogGuardDirectGameFetchAndAugmentBackfill(t *testing.T) {
	var eogCalls int32
	var directGameCalls int32

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"p-me","summonerId":9007199254740995,"gameName":"房主甲"}`))
		case "/lol-gameflow/v1/session":
			_, _ = w.Write([]byte(`{"gameData":{"gameId":2002}}`))
		case "/lol-end-of-game/v1/eog-stats-block":
			n := atomic.AddInt32(&eogCalls, 1)
			if n <= 2 {
				// First 2 attempts still return STALE Game 1 (1001) EOG cache!
				_, _ = w.Write([]byte(`{
					"gameId": 1001,
					"queueId": 2400,
					"gameMode": "KIWI",
					"localPlayer": {"teamId": 100, "stats": {"WIN": 1}},
					"teams": [{"teamId": 100, "isWinningTeam": true, "players": [{"puuid":"p-me","riotIdGameName":"房主甲","championId":126,"stats":{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS":40000}}]}]
				}`))
				return
			}
			// Attempt 3: Game 2 (2002) EOG arrives WITHOUT augments -> triggers backfill from /games/2002!
			_, _ = w.Write([]byte(`{
				"gameId": 2002,
				"queueId": 2400,
				"gameMode": "KIWI",
				"gameLength": 960,
				"localPlayer": {"teamId": 100, "stats": {"WIN": 1}},
				"teams": [{"teamId": 100, "isWinningTeam": true, "players": [
					{"puuid":"p-me","riotIdGameName":"房主甲","championId":62,"championName":"MonkeyKing","stats":{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS":55000}}
				]}]
			}`))
		case "/lol-end-of-game/v1/gameclient-eog-stats-block":
			w.WriteHeader(http.StatusNotFound)
		case "/lol-match-history/v1/games/2002":
			_, _ = w.Write([]byte(`{
				"gameId": 2002,
				"queueId": 2400,
				"gameMode": "KIWI",
				"participants": [
					{"participantId": 1, "teamId": 100, "puuid": "p-me", "championId": 62, "stats": {"win": true, "totalDamageDealtToChampions": 55000, "playerAugment1": 1025}}
				]
			}`))
		case "/lol-match-history/v1/games/3003":
			c := atomic.AddInt32(&directGameCalls, 1)
			if c == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{
				"gameId": 3003,
				"queueId": 2450,
				"gameMode": "KIWI",
				"gameDuration": 880,
				"participants": [
					{"participantId": 1, "teamId": 100, "puuid": "p-me", "riotIdGameName": "房主甲", "championId": 126, "stats": {"win": true, "totalDamageDealtToChampions": 61000, "playerAugment1": 1310}},
					{"participantId": 2, "teamId": 200, "puuid": "p-enemy", "riotIdGameName": "对手", "championId": 81, "stats": {"win": false, "totalDamageDealtToChampions": 30000}}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.SetAutoRecordSolo(true)
	eng.eogRetryDelay = 10 * time.Millisecond
	eng.eogMaxAttempts = 5
	eng.directGameBackoffs = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}
	eng.mhRetryDelay = 10 * time.Millisecond
	eng.backfillRetryDelay = 10 * time.Millisecond

	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	ctx := context.Background()

	// Seed Game 1 (1001) as already captured
	eng.mu.Lock()
	eng.capturedGameIDs["1001"] = true
	eng.lastActiveGameID = "1001"
	eng.mu.Unlock()

	// Enter Game 2 (InProgress) -> captures new lastActiveGameID = "2002"
	lastPhase := "Lobby"
	eng.onPhaseTransition(ctx, lcuClient, "GameStart", &lastPhase)
	if gid := eng.getLastActiveGameID(); gid != "2002" {
		t.Fatalf("expected lastActiveGameID updated to 2002, got %q", gid)
	}

	// Run post-game fetch -> MUST skip stale 1001 EOG on attempts 1-2, capture 2002 on attempt 3, AND backfill augment 1025!
	eng.fetchAndPushPostGame(ctx, lcuClient)
	snap := eng.Snapshot()
	if snap.LastIngest == nil || snap.LastIngest.GameID != "2002" {
		t.Fatalf("expected Game 2 (2002) captured after stale Game 1 EOG retries, got %+v", snap.LastIngest)
	}
	if snap.LastIngest.Players[0].ChampionName != "孙悟空" {
		t.Fatalf("expected localized champion 孙悟空, got %q", snap.LastIngest.Players[0].ChampionName)
	}
	if len(snap.LastIngest.BannedAugmentsDetected) != 1 || snap.LastIngest.BannedAugmentsDetected[0].AugmentID != 1025 {
		t.Fatalf("expected augment backfill to detect banned augment 1025, got %+v", snap.LastIngest.BannedAugmentsDetected)
	}

	// Test direct GET /lol-match-history/v1/games/{lastActiveGameID} when EOG stays stale/404 for Game 3 (3003)
	eng.mu.Lock()
	eng.lastActiveGameID = "3003"
	eng.eogMaxAttempts = 1
	eng.mu.Unlock()
	eng.fetchAndPushPostGame(ctx, lcuClient)
	snap3 := eng.Snapshot()
	if snap3.LastIngest == nil || snap3.LastIngest.GameID != "3003" || snap3.LastIngest.QueueName != "海克斯大乱斗" {
		t.Fatalf("expected direct games/3003 fetch with backoff to succeed, got %+v", snap3.LastIngest)
	}
	if atomic.LoadInt32(&directGameCalls) < 2 {
		t.Fatalf("expected backoff retry on direct games/3003, calls=%d", atomic.LoadInt32(&directGameCalls))
	}

	// If expectedGID matches a non-ARAM game (Summoner's Rift queueId 420), processEogPayload MUST return true immediately to stop wasted retries!
	srEog := map[string]any{
		"gameId":   "4004",
		"queueId":  420,
		"gameMode": "CLASSIC",
		"mapId":    11,
	}
	if !eng.processEogPayload(ctx, lcuClient, srEog, "4004") {
		t.Fatal("expected processEogPayload to return true immediately for matched non-ARAM expectedGID")
	}
}

func TestLazyLoginHydrationDeleteIgnoreNegativeTTLStaleInternalNameLivePhaseGuardAndCleanup(t *testing.T) {
	var champSummaryCalls int32
	var matchHistCalls int32
	var profileAttempts int32
	var puuidLookups int32
	var cloudLivePushes []cloud.LiveTelemetryPayload
	var cloudMu sync.Mutex

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/CLN001":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": "CLN001", "hasPin": false, "status": "open", "room": map[string]any{"name": "测试房"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/CLN001/live-telemetry":
			var tel cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&tel)
			cloudMu.Lock()
			cloudLivePushes = append(cloudLivePushes, tel)
			cloudMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cloudSrv.Close()

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-game-data/assets/v1/champion-summary.json":
			atomic.AddInt32(&champSummaryCalls, 1)
			_, _ = w.Write([]byte(`[{"id":62,"name":"齐天大圣·测试"}]`))
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			atomic.AddInt32(&matchHistCalls, 1)
			_, _ = w.Write([]byte(`{"games":{"games":[{"gameId":9990001}]}}`))
		case "/lol-summoner/v2/summoners/puuid/p-stale":
			n := atomic.AddInt32(&profileAttempts, 1)
			if n == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"gameName":"真实RiotID","tagLine":"8888","profileIconId":4001}`))
		case "/lol-summoner/v2/summoners/puuid/p-cs-1":
			atomic.AddInt32(&puuidLookups, 1)
			_, _ = w.Write([]byte(`{"gameName":"选人PUUID解析","profileIconId":4002}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.negCacheTTL = 25 * time.Millisecond
	ctx := context.Background()
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)

	if err := eng.BindRoom(ctx, cloudSrv.URL, "CLN001", "", nil); err != nil {
		t.Fatal(err)
	}

	// 1. WS Delete events for champ-select / eog-stats-block / gameclient-eog-stats-block MUST be ignored
	lastPhase := "None"
	eng.handleWSEvent(ctx, lcuClient, lcu.WSEvent{
		URI: "/lol-champ-select/v1/session", EventType: "Delete", Data: json.RawMessage(`{"myTeam":[{"cellId":1,"gameName":"幽灵"}]}`),
	}, &lastPhase)
	if len(eng.Snapshot().Floors) != 0 {
		t.Fatal("Delete event on champ-select must be ignored")
	}

	// 2. Lazy login hydration via WS /lol-summoner/v1/current-summoner with 64-bit summonerId
	eng.handleWSEvent(ctx, lcuClient, lcu.WSEvent{
		URI:       "lol-summoner/v1/current-summoner",
		EventType: "Create",
		Data:      json.RawMessage(`{"puuid":"p-lazy","summonerId":9007199254740995,"gameName":"延迟登录者"}`),
	}, &lastPhase)
	eng.mu.RLock()
	gotPUUID := eng.localPUUID
	gotSID := eng.localSummonerID
	eng.mu.RUnlock()
	if gotPUUID != "p-lazy" || gotSID != 9007199254740995 {
		t.Fatalf("expected lazy WS hydration to set puuid & 64-bit sid, got %q %d", gotPUUID, gotSID)
	}
	if atomic.LoadInt32(&champSummaryCalls) != 1 || atomic.LoadInt32(&matchHistCalls) != 1 || !eng.isGameSeen("9990001") {
		t.Fatalf("expected lazy login to trigger HydrateFromLCU & seedSeenMatches")
	}

	// 3. Stale summonerInternalName triggers ResolveSummonerProfile; transient 500 is NOT permanently cached!
	var lobby map[string]any
	_ = lcu.DecodeJSONUseNumber([]byte(`{
		"gameConfig": {"queueId": 2400},
		"members": [{"puuid":"p-stale","summonerId":501,"summonerInternalName":"old_garbled_name","summonerIconId":4001,"isLeader":true}]
	}`), &lobby)
	eng.captureLobby(ctx, lcuClient, lobby) // attempt 1 -> 500 (short negative TTL)
	time.Sleep(35 * time.Millisecond)
	eng.captureLobby(ctx, lcuClient, lobby) // attempt 2 -> recovers with "真实RiotID"!
	if got := eng.Damage().Snapshot().Players[0].Name; got != "真实RiotID" {
		t.Fatalf("expected stale summonerInternalName upgraded to 真实RiotID after negative TTL expiry, got %q", got)
	}

	// 4. captureChampSelect with json.Number summonerId prefers puuid lookup
	var cs map[string]any
	_ = lcu.DecodeJSONUseNumber([]byte(`{"myTeam":[{"cellId":1,"puuid":"p-cs-1","summonerId":9007199254740999,"championId":126}]}`), &cs)
	eng.captureChampSelect(ctx, lcuClient, cs)
	if atomic.LoadInt32(&puuidLookups) != 1 || len(eng.Snapshot().Floors) != 1 || eng.Snapshot().Floors[0].SummonerName != "选人PUUID解析" {
		t.Fatalf("expected captureChampSelect to prefer puuid lookup with json.Number, lookups=%d floors=%+v", puuidLookups, eng.Snapshot().Floors)
	}

	// 5. LiveClient MUST NOT overwrite LCU post-game phase back to InProgress & passes includeAll in ModeCustom10
	_ = eng.Damage().SetMode(damage.ModeCustom10)
	eng.mu.Lock()
	eng.phase = "WaitingForStats"
	eng.mu.Unlock()
	eng.applyLiveClientData(ctx, &liveclient.AllGameData{
		ActivePlayer: liveclient.ActivePlayer{RiotID: "蓝一#1111", RiotIDGameName: "蓝一"},
		GameData:     liveclient.LiveGameData{GameMode: "ARAM", GameTime: 600, MapNumber: 12},
		AllPlayers: []liveclient.LivePlayer{
			{RiotID: "蓝一#1111", RiotIDGameName: "蓝一", ChampionName: "杰斯", Team: "ORDER", Level: 12},
			{RiotID: "红一#2222", RiotIDGameName: "红一", ChampionName: "卡莎", Team: "CHAOS", Level: 12},
		},
	})
	snapAfterLive := eng.Snapshot()
	if snapAfterLive.Phase != "WaitingForStats" {
		t.Fatalf("LiveClient must NOT overwrite post-game phase WaitingForStats back to InProgress, got %q", snapAfterLive.Phase)
	}
	if snapAfterLive.LiveTelemetry == nil || len(snapAfterLive.LiveTelemetry.Players) != 2 {
		t.Fatalf("ModeCustom10 must automatically includeAll teams in live telemetry, got %+v", snapAfterLive.LiveTelemetry)
	}

	// 6. WaitingForStats -> Lobby MUST unconditionally clear cloud liveTelemetry and floors!
	lastPhase = "WaitingForStats"
	eng.onPhaseTransition(ctx, lcuClient, "Lobby", &lastPhase)
	if len(eng.Snapshot().Floors) != 0 {
		t.Fatal("expected floors cleared on transition to Lobby")
	}
	cloudMu.Lock()
	lastCleared := len(cloudLivePushes) > 0 && !cloudLivePushes[len(cloudLivePushes)-1].Active
	cloudMu.Unlock()
	if !lastCleared {
		t.Fatalf("expected WaitingForStats -> Lobby to push Active=false cloud telemetry clear, got %+v", cloudLivePushes)
	}

	// 7. RepushLastIngest MUST refuse to push a "remake" match to cloud
	eng.deliverMatchIngest(ctx, cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "REMAKE_GUARD_1",
		MatchOutcome: "remake",
		Players:      []cloud.MatchIngestPlayer{{SummonerName: "房主甲", Damage: 500}},
	})
	if err := eng.RepushLastIngest(ctx); err == nil {
		t.Fatal("expected RepushLastIngest to reject pushing a remake match to cloud")
	}

	// 8. Disconnect cleanup resets localPUUID, caches, floors, and phase
	eng.resetLCUSessionState()
	eng.mu.RLock()
	cleaned := eng.localPUUID == "" && eng.localSummonerID == 0 && len(eng.summonerProfileCache) == 0 && eng.floors == nil && eng.phase == "None"
	eng.mu.RUnlock()
	if !cleaned {
		t.Fatal("expected resetLCUSessionState to clear all LCU session caches & state")
	}
}

func TestStaleGame1SessionFailureStillCapturesGame2AndFastGameClientAugmentBackfill(t *testing.T) {
	var eogCalls int32
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"p-me","summonerId":101,"gameName":"房主甲"}`))
		case "/lol-gameflow/v1/session":
			// Simulate /gameflow/session transiently returning 404 during Game 2 so lastActiveGameID stays Game 1 ("1001")!
			w.WriteHeader(http.StatusNotFound)
		case "/lol-end-of-game/v1/eog-stats-block":
			n := atomic.AddInt32(&eogCalls, 1)
			if n == 1 {
				// Attempt 1 returns stale Game 1 ("1001")
				_, _ = w.Write([]byte(`{
					"gameId": 1001, "queueId": 2400, "gameMode": "KIWI",
					"localPlayer": {"teamId": 100, "stats": {"WIN": 1}},
					"teams": [{"teamId": 100, "isWinningTeam": true, "players": [{"puuid":"p-me","riotIdGameName":"房主甲","championId":126,"stats":{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS":40000}}]}]
				}`))
				return
			}
			// Attempt 2 returns brand-new Game 2 ("2002") WITHOUT augments (match-history /games/2002 is 404!)
			_, _ = w.Write([]byte(`{
				"gameId": 2002, "queueId": 2400, "gameMode": "KIWI", "gameLength": 910,
				"localPlayer": {"teamId": 100, "stats": {"WIN": 1}},
				"teams": [{"teamId": 100, "isWinningTeam": true, "players": [{"puuid":"p-me","riotIdGameName":"房主甲","championId":126,"stats":{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS":56000}}]}]
			}`))
		case "/lol-end-of-game/v1/gameclient-eog-stats-block":
			// Fast in-memory gameclient-eog-stats-block already has augmentPlatformIds [2032] for Game 2!
			if atomic.LoadInt32(&eogCalls) >= 2 {
				_, _ = w.Write([]byte(`{
					"gameId": 2002,
					"statsBlock": {
						"queueId": 2400,
						"gameMode": "KIWI",
						"players": [{"puuid":"p-me","teamId":100,"riotIdGameName":"房主甲","championId":126,"augmentPlatformIds":[2032],"stats":{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS":56000,"WIN":1}}]
					}
				}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.SetAutoRecordSolo(true)
	eng.eogRetryDelay = 10 * time.Millisecond
	eng.eogMaxAttempts = 5
	eng.directGameBackoffs = []time.Duration{10 * time.Millisecond}
	eng.mhRetryDelay = 10 * time.Millisecond
	eng.backfillRetryDelay = 10 * time.Millisecond

	ctx := context.Background()
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)

	// Game 1 ("1001") already captured and lastActiveGameID still holds "1001"
	eng.mu.Lock()
	eng.capturedGameIDs["1001"] = true
	eng.lastActiveGameID = "1001"
	eng.postGameSettled = true
	eng.mu.Unlock()

	// Transition through Lobby -> InProgress -> WaitingForStats (with /gameflow/session 404!)
	lastPhase := "EndOfGame"
	eng.onPhaseTransition(ctx, lcuClient, "Lobby", &lastPhase)
	eng.onPhaseTransition(ctx, lcuClient, "InProgress", &lastPhase)
	eng.onPhaseTransition(ctx, lcuClient, "WaitingForStats", &lastPhase)

	// Wait briefly for background post-game fetch goroutine to finish
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := eng.Snapshot()
		if snap.LastIngest != nil && snap.LastIngest.GameID == "2002" {
			if len(snap.LastIngest.BannedAugmentsDetected) != 1 || snap.LastIngest.BannedAugmentsDetected[0].AugmentID != 2032 {
				t.Fatalf("expected fast gameclient-eog augment backfill (2032), got %+v", snap.LastIngest.BannedAugmentsDetected)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("Game 2 (2002) was NOT captured when lastActiveGameID was stale Game 1 (1001); snap=%+v", eng.Snapshot().LastIngest)
}

func TestPullLatestMatchImportsPreSeededHistoryAndClearsLiveTelemetryOn2999Exit(t *testing.T) {
	var cloudMu sync.Mutex
	var cloudLivePushes []cloud.LiveTelemetryPayload
	var cloudIngests []cloud.MatchIngestPayload
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/live-telemetry"):
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			cloudMu.Lock()
			cloudLivePushes = append(cloudLivePushes, p)
			cloudMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/ingest"):
			var p cloud.MatchIngestPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			cloudMu.Lock()
			cloudIngests = append(cloudIngests, p)
			cloudMu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ok":true,"duplicate":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cloudSrv.Close()

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"p-1","summonerId":1001,"gameName":"眼泪成诗"}`))
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_, _ = w.Write([]byte(`{"games":{"games":[{"gameId":11491937261,"queueId":2400,"gameMode":"KIWI"}]}}`))
		case "/lol-match-history/v1/games/11491937261":
			_, _ = w.Write([]byte(`{
				"gameId":11491937261,"queueId":2400,"gameMode":"KIWI","gameDuration":1190,
				"participantIdentities":[
					{"participantId":1,"player":{"puuid":"p-1","gameName":"眼泪成诗","tagLine":"45213"}},
					{"participantId":2,"player":{"puuid":"p-2","gameName":"队友乙","tagLine":"1002"}}
				],
				"participants":[
					{"participantId":1,"teamId":100,"championId":166,"stats":{"win":true,"kills":18,"deaths":10,"assists":22,"totalDamageDealtToChampions":71226}},
					{"participantId":2,"teamId":100,"championId":904,"stats":{"win":true,"kills":20,"deaths":12,"assists":25,"totalDamageDealtToChampions":78659,"playerAugment1":1310}}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	var liveOpen int32 = 1
	liveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.LoadInt32(&liveOpen) == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{
			"activePlayer":{"riotId":"眼泪成诗#45213","riotIdGameName":"眼泪成诗","riotIdTagLine":"45213","championStats":{"resourceType":"MANA"}},
			"gameData":{"gameMode":"KIWI","gameTime":120,"mapNumber":12},
			"allPlayers":[{"riotId":"眼泪成诗#45213","riotIdGameName":"眼泪成诗","riotIdTagLine":"45213","championName":"阿克尚","team":"ORDER","level":8,"scores":{"kills":2,"deaths":1,"assists":3}}]
		}`))
	}))
	defer liveSrv.Close()

	eng := New(Options{
		ConfigDir:   t.TempDir(),
		CloudClient: cloud.NewClient(),
		LiveClient:  liveclient.NewClient(liveSrv.URL),
	})
	eng.livePollInterval = 20 * time.Millisecond

	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.mu.Lock()
	eng.lcuClient = lcuClient
	eng.lcuStatus = lcu.StatusConnected
	eng.localPUUID = "p-1"
	eng.localGameName = "眼泪成诗"
	eng.phase = "InProgress"
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "TEST99"
	// Opt into solo telemetry push so step 1 tests active-push -> 2999-exit Active=false clearing.
	eng.cfg.AutoRecordSolo = true
	// Mark 11491937261 as pre-seeded (as happens on startup via seedSeenMatches)
	eng.seenGameIDs["11491937261"] = true
	eng.mu.Unlock()

	// 1. LiveClient loop becomes active then port 2999 closes while LCU stays connected -> MUST clear liveTelemetry & push Active=false!
	loopCtx, loopCancel := context.WithCancel(context.Background())
	defer loopCancel()
	go eng.runLiveClientLoop(loopCtx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if eng.Snapshot().LiveClientActive {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !eng.Snapshot().LiveClientActive {
		t.Fatal("expected runLiveClientLoop to become active against liveSrv")
	}

	atomic.StoreInt32(&liveOpen, 0)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := eng.Snapshot()
		if !snap.LiveClientActive && snap.LiveTelemetry == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	loopCancel()

	snap := eng.Snapshot()
	if snap.LiveClientActive || snap.LiveTelemetry != nil {
		t.Fatalf("expected liveTelemetry cleared immediately when port 2999 closed while LCU connected, got active=%v tel=%+v", snap.LiveClientActive, snap.LiveTelemetry)
	}
	cloudMu.Lock()
	hasClearedPush := len(cloudLivePushes) > 0 && !cloudLivePushes[len(cloudLivePushes)-1].Active
	cloudMu.Unlock()
	if !hasClearedPush {
		t.Fatalf("expected Active=false cloud telemetry push when 2999 exited with LCU connected, got %+v", cloudLivePushes)
	}

	// 2. Manual PullLatestMatch MUST import pre-seeded match 11491937261, settle locally into ActiveRound
	// without overwriting Tab 0's roster, and push to cloud!
	ing, err := eng.PullLatestMatch(context.Background())
	if err != nil {
		t.Fatalf("PullLatestMatch failed: %v", err)
	}
	if ing.GameID != "11491937261" || len(ing.Players) != 2 || len(ing.BannedAugmentsDetected) != 1 {
		t.Fatalf("unexpected PullLatestMatch payload: %+v", ing)
	}
	dSnap := eng.Damage().Snapshot()
	if len(dSnap.History) != 1 || dSnap.History[0].GameID != "11491937261" || dSnap.ActiveRound == nil {
		t.Fatalf("expected PullLatestMatch to settle into damage engine, got hist=%d active=%v", len(dSnap.History), dSnap.ActiveRound)
	}
	settledCount := len(dSnap.ActiveRound.OutsidePlayers)
	for _, g := range dSnap.ActiveRound.Groups {
		settledCount += len(g.Players)
	}
	if settledCount != 2 {
		t.Fatalf("expected 2 settled players in ActiveRound, got %d (%+v)", settledCount, dSnap.ActiveRound)
	}
	if dSnap.RosterSource != "manual" || len(dSnap.Players) != 5 {
		t.Fatalf("expected PullLatestMatch not to overwrite Tab 0 roster, got source=%s players=%d", dSnap.RosterSource, len(dSnap.Players))
	}
	cloudMu.Lock()
	ingCount := len(cloudIngests)
	cloudMu.Unlock()
	if ingCount != 1 {
		t.Fatalf("expected PullLatestMatch to push match ingest to bound cloud room, got %d", ingCount)
	}
}

func TestSyncHUDFiltersUnmatchedFifthStrangerAndPopulatesSoloRows(t *testing.T) {
	// Always use a temp dir: New(Options{}) would read and overwrite the real user's
	// %LOCALAPPDATA%\HexAramAssistant session (roster, history, bound room).
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "f1", DisplayName: "主播一", IsLeader: true},
			{PUUID: "f2", DisplayName: "好友二"},
			{PUUID: "f3", DisplayName: "好友三"},
			{PUUID: "f4", DisplayName: "好友四"},
		},
	})
	if err := eng.Damage().SetMode(damage.ModeSolo); err != nil {
		t.Fatal(err)
	}
	ing := cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "HUD_SOLO_4P",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "stranger-x", SummonerName: "路人甲#9999", ChampionName: "吉格斯", Damage: 99999},
			{PUUID: "f1", SummonerName: "主播一#1111", ChampionName: "杰斯", Damage: 58000},
			{PUUID: "f2", SummonerName: "好友二#2222", ChampionName: "卡莎", Damage: 64000},
			{PUUID: "f3", SummonerName: "好友三#3333", ChampionName: "泽丽", Damage: 49000},
			{PUUID: "f4", SummonerName: "好友四#4444", ChampionName: "拉克丝", Damage: 42000},
		},
	}
	rr, err := eng.Damage().ApplyMatchIngest(ing)
	if err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.lastIngest = &ing
	eng.mu.Unlock()
	// Exercise syncHUD path (no panic, filters unmatched stranger cleanly)
	eng.RefreshHUD()
	if len(rr.SoloRanking) != 4 || rr.SoloRanking[0].Player.Name != "好友二" {
		t.Fatalf("expected 4p solo ranking excluding 路人甲, got %+v", rr.SoloRanking)
	}
}
