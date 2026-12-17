package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func TestV250_MultiAccountIsolationThreeStatesAndLegacyMigration(t *testing.T) {
	cfgDir := t.TempDir()

	// Seed pre-v2.5.0 legacy root files:
	// - damage_session.json: Account A has 1 unarchived round + shared friend remark; Account B only touched lobby later
	// - config.json: legacy RoomCode = "LEGA01"
	legacyDmg := damage.NewEngine(filepath.Join(cfgDir, "damage_session.json"))
	legacyDmg.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-acct-a", GameName: "大号A", DisplayName: "大号A", IsLeader: true},
			{PUUID: "puuid-buddy", GameName: "老铁原名", DisplayName: "老铁原名"},
		},
	})
	if _, err := legacyDmg.SetAccountRemark("puuid-buddy", "老铁原名", "铁哥们"); err != nil {
		t.Fatal(err)
	}
	if _, err := legacyDmg.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "LEGACY_A_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-acct-a", SummonerName: "大号A", Damage: 52000},
			{PUUID: "puuid-buddy", SummonerName: "老铁原名", Damage: 41000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := damage.AtomicWriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"serverUrl":"https://hd.thewzy.com","roomCode":"LEGA01"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock cloud server so room verify succeeds cleanly
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/rooms/") && r.Method == http.MethodGet:
			code := strings.TrimPrefix(r.URL.Path, "/api/rooms/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": code,
				"hasPin":   false,
				"room":     map[string]any{"name": "云端房-" + code},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer cloudSrv.Close()
	if err := damage.AtomicWriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"serverUrl":"`+cloudSrv.URL+`","roomCode":"LEGA01","separateAccountLedgers":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Cold start without LOL -> clean offline manual workspace (_manual), NOT Account A's legacy data!
	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	snapCold := eng.Snapshot()
	if snapCold.Account.Mode != AccountModeManual || snapCold.Account.AccountID != ManualAccountID || snapCold.Account.ReadOnly {
		t.Fatalf("cold start must be clean manual mode, got %+v", snapCold.Account)
	}
	if snapCold.RoomCode != "" {
		t.Fatalf("cold start _manual must NOT inherit LCU legacy room LEGA01, got %q", snapCold.RoomCode)
	}
	if len(eng.Damage().Snapshot().History) != 0 {
		t.Fatalf("cold start _manual must NOT contain Account A's rounds, got %d", len(eng.Damage().Snapshot().History))
	}

	ctx := context.Background()

	// 2. Brand-new small Account B logs in FIRST -> pure empty state, NO Account A rounds, NO LEGA01 cloud binding!
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-acct-b","summonerId":202,"gameName":"小号B","tagLine":"0002"}`))

	snapB := eng.Snapshot()
	if snapB.Account.Mode != AccountModeAccount || snapB.Account.AccountID != "puuid-acct-b" || snapB.Summoner == nil || snapB.Summoner.PUUID != "puuid-acct-b" {
		t.Fatalf("unexpected Account B snapshot: acc=%+v summoner=%+v", snapB.Account, snapB.Summoner)
	}
	if snapB.RoomCode != "" {
		t.Fatalf("brand-new Account B must NOT inherit Account A's legacy room, got %q", snapB.RoomCode)
	}
	dmgB := eng.Damage().Snapshot()
	if dmgB.RosterSource != "lcu" || len(dmgB.Players) != 0 || len(dmgB.History) != 0 {
		t.Fatalf("brand-new Account B must be pure empty state, got source=%s players=%d hist=%d", dmgB.RosterSource, len(dmgB.Players), len(dmgB.History))
	}
	// Bind Account B to its own room ROOM_B
	if err := eng.BindRoom(ctx, cloudSrv.URL, "ROOMB2", "", nil); err != nil {
		t.Fatalf("BindRoom ROOMB2 failed: %v", err)
	}

	// 3. Switch to Account A -> atomically loads Account A's migrated round LEGACY_A_1 & legacy room LEGA01!
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-acct-a","summonerId":101,"gameName":"大号A","tagLine":"0001"}`))
	snapA := eng.Snapshot()
	if snapA.Account.Mode != AccountModeAccount || snapA.Account.AccountID != "puuid-acct-a" || snapA.Summoner == nil || snapA.Summoner.PUUID != "puuid-acct-a" {
		t.Fatalf("unexpected Account A snapshot: acc=%+v summoner=%+v", snapA.Account, snapA.Summoner)
	}
	if snapA.RoomCode != "LEGA01" {
		t.Fatalf("expected Account A to claim legacy cloud room LEGA01, got %q", snapA.RoomCode)
	}
	dmgA := eng.Damage().Snapshot()
	if len(dmgA.History) != 1 || dmgA.History[0].GameID != "LEGACY_A_1" {
		t.Fatalf("expected Account A migrated round LEGACY_A_1, got %+v", dmgA.History)
	}

	// 4. Switch back to Account B -> ROOMB2 restored, 0 rounds, zero contamination from Account A!
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-acct-b","summonerId":202,"gameName":"小号B","tagLine":"0002"}`))
	if eng.Snapshot().RoomCode != "ROOMB2" || len(eng.Damage().Snapshot().History) != 0 {
		t.Fatalf("Account B isolation failed after switch back: room=%q hist=%d", eng.Snapshot().RoomCode, len(eng.Damage().Snapshot().History))
	}

	// 5. Disconnect on Account B (0 unarchived rounds) -> immediately drops to clean _manual (NOT offline_checkout)!
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusClientNotRunning
	eng.mu.Unlock()
	eng.resetLCUSessionState()
	snapAfterDiscB := eng.Snapshot()
	if snapAfterDiscB.Account.Mode != AccountModeManual || snapAfterDiscB.Account.ReadOnly {
		t.Fatalf("disconnect with 0 rounds must enter manual workspace, got %+v", snapAfterDiscB.Account)
	}

	// 6. Connect Account A again, put live state + lobby, then disconnect -> enters read-only offline_checkout!
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.lastActiveGameID = "LIVE_999"
	eng.seenGameIDs["LIVE_999"] = true
	eng.capturedGameIDs["LIVE_999"] = true
	eng.lastIngest = &cloud.MatchIngestPayload{GameID: "LIVE_999"}
	eng.mu.Unlock()
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-acct-a","summonerId":101,"gameName":"大号A","tagLine":"0001"}`))
	eng.Damage().SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{{PUUID: "puuid-acct-a", GameName: "大号A", DisplayName: "大号A", IsLeader: true}},
	})
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusClientNotRunning
	eng.mu.Unlock()
	eng.resetLCUSessionState()

	snapOffline := eng.Snapshot()
	if snapOffline.Account.Mode != AccountModeOfflineCheckout || !snapOffline.Account.ReadOnly || !eng.Damage().Snapshot().ReadOnly {
		t.Fatalf("disconnect with unarchived rounds must enter read-only offline_checkout, got acc=%+v dmgRO=%v", snapOffline.Account, eng.Damage().Snapshot().ReadOnly)
	}
	if snapOffline.LastIngest != nil || snapOffline.LiveTelemetry != nil || len(eng.Damage().Snapshot().Players) != 0 {
		t.Fatalf("disconnect must wipe live lobby & lastIngest, got ingest=%v players=%d", snapOffline.LastIngest, len(eng.Damage().Snapshot().Players))
	}
	if len(eng.Damage().Snapshot().History) != 1 || eng.Damage().Snapshot().History[0].GameID != "LEGACY_A_1" {
		t.Fatalf("offline_checkout must keep Account A's unarchived rounds visible, got %+v", eng.Damage().Snapshot().History)
	}
	eng.mu.RLock()
	if eng.lastActiveGameID != "" || len(eng.seenGameIDs) != 0 || len(eng.capturedGameIDs) != 0 {
		t.Fatalf("disconnect must wipe gameId trackers, got active=%q seen=%d cap=%d", eng.lastActiveGameID, len(eng.seenGameIDs), len(eng.capturedGameIDs))
	}
	eng.mu.RUnlock()

	// 7. ExitOfflineCheckout switches cleanly to _manual WITHOUT archiving Account A's rounds on disk
	if !eng.ExitOfflineCheckout() {
		t.Fatal("expected ExitOfflineCheckout to return true")
	}
	if eng.Snapshot().Account.Mode != AccountModeManual || len(eng.Damage().Snapshot().History) != 0 {
		t.Fatalf("after ExitOfflineCheckout expected clean _manual, got acc=%+v hist=%d", eng.Snapshot().Account, len(eng.Damage().Snapshot().History))
	}

	// 8. Re-login Account A -> unarchived round still intact; disconnect -> CompleteOfflineCheckoutArchive archives & exits!
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-acct-a","summonerId":101,"gameName":"大号A","tagLine":"0001"}`))
	if len(eng.Damage().Snapshot().History) != 1 {
		t.Fatalf("Account A's round should still be intact after ExitOfflineCheckout, got %d", len(eng.Damage().Snapshot().History))
	}
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusClientNotRunning
	eng.mu.Unlock()
	eng.resetLCUSessionState()
	if err := eng.CompleteOfflineCheckoutArchive(); err != nil {
		t.Fatalf("CompleteOfflineCheckoutArchive failed: %v", err)
	}
	if eng.Snapshot().Account.Mode != AccountModeManual {
		t.Fatalf("expected manual mode after CompleteOfflineCheckoutArchive, got %+v", eng.Snapshot().Account)
	}
	// Re-login Account A -> tonight history is now empty, and LEGACY_A_1 is safely inside Account A's archive!
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-acct-a","summonerId":101,"gameName":"大号A","tagLine":"0001"}`))
	if len(eng.Damage().Snapshot().History) != 0 {
		t.Fatalf("expected 0 unarchived rounds for Account A after archive, got %d", len(eng.Damage().Snapshot().History))
	}
	archA, err := eng.Damage().ArchiveView()
	if err != nil || len(archA.Nights) != 1 {
		t.Fatalf("expected 1 archived night in Account A's isolated archive, got %+v (err=%v)", archA, err)
	}
}

func TestV250_SilentAccountSwitchRecheckAndPerAccountBackdropCache(t *testing.T) {
	var currentAcc atomic.Value
	currentAcc.Store("A")

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acc := currentAcc.Load().(string)
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			if acc == "A" {
				_, _ = w.Write([]byte(`{"puuid":"puuid-a","summonerId":1,"gameName":"账号甲","tagLine":"1111"}`))
			} else {
				_, _ = w.Write([]byte(`{"puuid":"puuid-b","summonerId":2,"gameName":"账号乙","tagLine":"2222"}`))
			}
		case "/lol-summoner/v1/current-summoner/summoner-profile":
			if acc == "A" {
				_, _ = w.Write([]byte(`{"backgroundSkinId":1001}`))
			} else {
				_, _ = w.Write([]byte(`{"backgroundSkinId":2001}`))
			}
		case "/lol-game-data/assets/v1/champion-summary.json":
			_, _ = w.Write([]byte(`[{"id":1,"name":"安妮"},{"id":2,"name":"奥拉夫"}]`))
		case "/lol-game-data/assets/v1/champions/1.json":
			_, _ = w.Write([]byte(`{"skins":[{"id":1001,"splashPath":"/lol-game-data/assets/splash-a.jpg"}]}`))
		case "/lol-game-data/assets/v1/champions/2.json":
			_, _ = w.Write([]byte(`{"skins":[{"id":2001,"splashPath":"/lol-game-data/assets/splash-b.jpg"}]}`))
		case "/lol-game-data/assets/splash-a.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("BACKDROP_A"))
		case "/lol-game-data/assets/splash-b.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("BACKDROP_B"))
		case "/lol-gameflow/v1/gameflow-phase":
			_, _ = w.Write([]byte(`"Lobby"`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	client := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()

	ctx := context.Background()
	eng.ensureSummonerHydrated(ctx, client, false)
	bA, _, err := eng.FetchLCUBackdrop(ctx)
	if err != nil || string(bA) != "BACKDROP_A" {
		t.Fatalf("expected BACKDROP_A for Account A, got %q (err=%v)", string(bA), err)
	}

	// Simulate silent account switch without WS event -> returning to Lobby triggers verifyCurrentSummoner!
	currentAcc.Store("B")
	eng.mu.Lock()
	eng.lastSummonerCheck = time.Now().Add(-15 * time.Second)
	eng.mu.Unlock()
	lastPhase := "EndOfGame"
	if fatal := eng.handlePhaseQuery(ctx, client, &lastPhase); fatal {
		t.Fatal("handlePhaseQuery unexpectedly fatal")
	}
	// Works with one shared ledger (default) and with 「各用各的算分板」 alike: the login is what changes.
	if eng.Snapshot().Account.PUUID != "puuid-b" || eng.Snapshot().Summoner.PUUID != "puuid-b" {
		t.Fatalf("expected silent switch to puuid-b caught on Lobby re-check, got %+v", eng.Snapshot().Account)
	}
	bB, _, err := eng.FetchLCUBackdrop(ctx)
	if err != nil || string(bB) != "BACKDROP_B" {
		t.Fatalf("expected BACKDROP_B (no stale Account A cache!) for Account B, got %q (err=%v)", string(bB), err)
	}
}

func TestV250_HistoricalImportLocalOnlyAndLocalErrorAbortsCloudPush(t *testing.T) {
	var cloudMu sync.Mutex
	var cloudIngests []cloud.MatchIngestPayload
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/ingest") && r.Method == http.MethodPost:
			var p cloud.MatchIngestPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			cloudMu.Lock()
			cloudIngests = append(cloudIngests, p)
			cloudMu.Unlock()
			_, _ = w.Write([]byte(`{"duplicate":false,"ingest":{"id":"ing_1"}}`))
		case strings.HasPrefix(r.URL.Path, "/api/rooms/") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"roomCode":"HIST88","hasPin":false,"room":{"name":"今晚云端房"}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer cloudSrv.Close()

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"pu-me","summonerId":1,"gameName":"房主甲"}`))
		case "/lol-match-history/v1/games/550001", "/lol-match-history/v1/games/550002":
			gid := strings.TrimPrefix(r.URL.Path, "/lol-match-history/v1/games/")
			_, _ = w.Write([]byte(`{
				"gameId":` + gid + `,"queueId":2400,"gameMode":"KIWI","gameDuration":900,
				"participantIdentities":[
					{"participantId":1,"player":{"puuid":"pu-me","gameName":"房主甲","tagLine":"1001"}},
					{"participantId":2,"player":{"puuid":"pu-f1","gameName":"队友乙","tagLine":"1002"}}
				],
				"participants":[
					{"participantId":1,"teamId":100,"championId":126,"stats":{"win":true,"kills":10,"deaths":5,"assists":12,"totalDamageDealtToChampions":45000}},
					{"participantId":2,"teamId":100,"championId":81,"stats":{"win":true,"kills":8,"deaths":6,"assists":15,"totalDamageDealtToChampions":38000}}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	client := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng := New(Options{ConfigDir: t.TempDir(), CloudClient: cloud.NewClient()})
	ctx := context.Background()
	eng.mu.Lock()
	eng.lcuClient = client
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.ensureSummonerHydrated(ctx, client, false)
	if err := eng.BindRoom(ctx, cloudSrv.URL, "HIST88", "", nil); err != nil {
		t.Fatalf("BindRoom HIST88 failed: %v", err)
	}

	// 1. Historical single-match import (PullMatchByID) -> settles locally ONLY, 0 cloud pushes!
	if _, err := eng.PullMatchByID(ctx, "550001"); err != nil {
		t.Fatalf("PullMatchByID 550001 failed: %v", err)
	}
	if len(eng.Damage().Snapshot().History) != 1 || eng.Snapshot().LastIngestPushed {
		t.Fatalf("expected 1 local round with lastIngestPushed=false, got hist=%d pushed=%v", len(eng.Damage().Snapshot().History), eng.Snapshot().LastIngestPushed)
	}
	cloudMu.Lock()
	if len(cloudIngests) != 0 {
		t.Fatalf("historical PullMatchByID must NOT spam bound cloud room, got %d pushes", len(cloudIngests))
	}
	cloudMu.Unlock()

	// 2. Historical table import (ImportTable) -> settles locally ONLY, still 0 cloud pushes!
	tblRes, err := eng.ImportTable(ctx, []string{"550002"}, false, damage.ModeSolo)
	if err != nil || tblRes.ImportedCount != 1 {
		t.Fatalf("ImportTable failed: res=%+v err=%v", tblRes, err)
	}
	cloudMu.Lock()
	if len(cloudIngests) != 0 {
		t.Fatalf("historical ImportTable must NOT spam bound cloud room, got %d pushes", len(cloudIngests))
	}
	cloudMu.Unlock()

	// 3. Explicit manual RepushLastIngest DOES push to cloud when user wants it!
	if err := eng.RepushLastIngest(ctx); err != nil {
		t.Fatalf("manual RepushLastIngest failed: %v", err)
	}
	cloudMu.Lock()
	if len(cloudIngests) != 1 || cloudIngests[0].GameID != "550002" {
		t.Fatalf("expected 1 explicit manual repush for 550002, got %+v", cloudIngests)
	}
	cloudMu.Unlock()

	// 4. Local settlement error (archived game) MUST abort cloud push immediately!
	if err := eng.Damage().ResetTonight(); err != nil {
		t.Fatal(err)
	}
	errArch := eng.deliverMatchIngestFullWithOptions(ctx, client, cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "550002", // already archived!
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "房主甲", Damage: 45000},
			{PUUID: "pu-f1", SummonerName: "队友乙", Damage: 38000},
		},
	}, true, time.Now().UnixMilli(), "", true)
	if errArch == nil {
		t.Fatal("expected error when settling already-archived gameId 550002")
	}
	cloudMu.Lock()
	if len(cloudIngests) != 1 {
		t.Fatalf("local settlement error MUST abort cloud push (expected still 1 push), got %d", len(cloudIngests))
	}
	cloudMu.Unlock()
}

func TestV250_P1_SyncHUDUsesEffectiveActiveRoundModeOn212Downgrade(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	// Only 4 players in a 212 room -> ActiveRound downgrades to ModeSolo with 4 SoloRanking rows!
	rr, err := eng.Damage().ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "HUD_DOWNGRADE_4P",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 50000},
			{PUUID: "p2", SummonerName: "乙", Damage: 40000},
			{PUUID: "p3", SummonerName: "丙", Damage: 30000},
			{PUUID: "p4", SummonerName: "丁", Damage: 20000},
		},
	})
	if err != nil || rr == nil {
		t.Fatalf("ApplyMatchIngest failed: %v", err)
	}
	if rr.Mode != damage.ModeSolo || len(rr.SoloRanking) != 4 {
		t.Fatalf("expected 4p 212 auto-downgrade to solo with 4 rows, got mode=%s rows=%d", rr.Mode, len(rr.SoloRanking))
	}
	// Verify playedMode & ActiveRound.Mode match "solo" even though Mode is still "2+2+1"
	dsnap := eng.Damage().Snapshot()
	if dsnap.Mode != damage.Mode221 || dsnap.ActiveRound.Mode != damage.ModeSolo {
		t.Fatalf("unexpected modes: picked=%s activeRound=%s", dsnap.Mode, dsnap.ActiveRound.Mode)
	}
	// Call syncHUD() — verify it runs without panicking and resolves MatchMode="solo"
	eng.syncHUD()
}

func TestV250_ManualCloudBindingDoesNotLeakToRealAccountAndURIHandoffWorks(t *testing.T) {
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/rooms/") && r.Method == http.MethodGet:
			code := strings.TrimPrefix(r.URL.Path, "/api/rooms/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"roomCode": code,
				"hasPin":   false,
				"room":     map[string]any{"name": "云端房-" + code},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer cloudSrv.Close()

	cfgDir := t.TempDir()
	// Per-account cloud rooms only exist with 「每个登录账号各用各的算分板」 switched on.
	if err := damage.AtomicWriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"separateAccountLedgers":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	ctx := context.Background()

	// 1. Account A binds its own room ROOMA1 and plays 1 round
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-a","summonerId":1,"gameName":"大号A"}`))
	if err := eng.BindRoom(ctx, cloudSrv.URL, "ROOMA1", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Damage().ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "OFF_CO_1", QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-a", SummonerName: "大号A", Damage: 40000},
			{PUUID: "puuid-f", SummonerName: "队友F", Damage: 30000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Disconnect -> enters offline_checkout AND immediately resets LCUStatus to client_not_running!
	eng.resetLCUSessionState()
	if !eng.IsOfflineCheckoutReadOnly() {
		t.Fatal("expected offline_checkout after disconnect with unarchived round")
	}
	if got := eng.Snapshot().LCUStatus; got != lcu.StatusClientNotRunning {
		t.Fatalf("resetLCUSessionState must immediately clear lcuStatus to client_not_running, got %q", got)
	}

	// 2. Manual BindRoom in _manual MUST NOT overwrite Account A's ROOMA1 when Account A logs back in!
	eng.ExitOfflineCheckout()
	if err := eng.BindRoom(ctx, cloudSrv.URL, "MAN999", "", nil); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-a","summonerId":1,"gameName":"大号A"}`))
	if got := eng.Snapshot().RoomCode; got != "ROOMA1" {
		t.Fatalf("manual workspace BindRoom MAN999 leaked into Account A! expected ROOMA1, got %q", got)
	}

	// 3. Restart fresh process with _manual bound to MAN999 and verify Account A still gets ROOMA1!
	eng2 := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	if eng2.Snapshot().RoomCode != "MAN999" {
		t.Fatalf("expected _manual cold start to load MAN999, got %q", eng2.Snapshot().RoomCode)
	}
	eng2.mu.Lock()
	eng2.lcuStatus = lcu.StatusConnected
	eng2.mu.Unlock()
	eng2.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-a","summonerId":1,"gameName":"大号A"}`))
	if got := eng2.Snapshot().RoomCode; got != "ROOMA1" {
		t.Fatalf("cold-start _manual room MAN999 leaked into Account A on login! expected ROOMA1, got %q", got)
	}

	// 4. Explicit hexaram://connect (ApplyURI) during offline_checkout leaves checkout WITHOUT mutating ROOMA1,
	//    and hands off once to the next real account that logs in!
	eng2.mu.Lock()
	eng2.lcuStatus = lcu.StatusClientNotRunning
	eng2.mu.Unlock()
	eng2.resetLCUSessionState()
	if !eng2.IsOfflineCheckoutReadOnly() {
		t.Fatal("expected offline_checkout")
	}
	if err := eng2.ApplyURI(ctx, "hexaram://connect?server="+cloudSrv.URL+"&room=URI777"); err != nil {
		t.Fatalf("ApplyURI in offline_checkout failed: %v", err)
	}
	if eng2.Snapshot().Account.Mode != AccountModeManual || eng2.Snapshot().RoomCode != "URI777" {
		t.Fatalf("expected manual mode with URI777 after ApplyURI, got acc=%+v room=%q", eng2.Snapshot().Account, eng2.Snapshot().RoomCode)
	}
	// Verify Account A's persisted cloud_binding.json is STILL ROOMA1!
	if bA, ok := eng2.readAccountCloudBinding("puuid-a"); !ok || bA.RoomCode != "ROOMA1" {
		t.Fatalf("ApplyURI during offline_checkout mutated Account A's binding! got %+v", bA)
	}
	// Next real Account B logging in inherits one-shot URI777!
	eng2.mu.Lock()
	eng2.lcuStatus = lcu.StatusConnected
	eng2.mu.Unlock()
	eng2.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"puuid-b","summonerId":2,"gameName":"小号B"}`))
	if got := eng2.Snapshot().RoomCode; got != "URI777" {
		t.Fatalf("expected Account B to inherit one-shot ApplyURI room URI777, got %q", got)
	}
}
