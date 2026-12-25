package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func fiveFriendLobby() *lcu.LobbySnapshot {
	return &lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", GameName: "主播一", TagLine: "1111", DisplayName: "主播一", IsLeader: true},
			{PUUID: "p2", GameName: "好友二", DisplayName: "好友二"},
			{PUUID: "p3", GameName: "好友三", DisplayName: "好友三"},
			{PUUID: "p4", GameName: "好友四", DisplayName: "好友四"},
			{PUUID: "p5", GameName: "好友五", DisplayName: "好友五"},
		},
	}
}

func countGroups(players []cloud.AssistantSetupPlayer) map[string]int {
	out := map[string]int{}
	for _, p := range players {
		out[p.Group]++
	}
	return out
}

func TestDamageRevisionAndChangeSignalOnEveryClick(t *testing.T) {
	d := damage.NewEngine("")
	d.SyncLobbyMembers(fiveFriendLobby())
	// drain the lobby-sync signal
	select {
	case <-d.Changes():
	default:
	}
	before := d.Rev()
	if err := d.SetMode(damage.Mode22); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.Changes():
	case <-time.After(time.Second):
		t.Fatal("expected a change signal after switching mode")
	}
	afterMode := d.Rev()
	if afterMode <= before {
		t.Fatalf("rev must grow on mode click: %d -> %d", before, afterMode)
	}
	if err := d.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	snap := d.Snapshot()
	if snap.Rev <= afterMode || snap.Instance == "" || snap.Mode != damage.Mode22 {
		t.Fatalf("unexpected snapshot rev=%d instance=%q mode=%s", snap.Rev, snap.Instance, snap.Mode)
	}
}

func TestAssistantSetupMirrorsRealGroupsButNeverDemoOrPlaceholder(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})

	// Untouched "1号玩家..5号玩家" waiting slots are not real players
	if eng.Damage().Snapshot().Placeholder != true {
		t.Fatal("fresh engine should report the placeholder waiting roster")
	}
	if eng.BuildAssistantSetup().Active {
		t.Fatal("placeholder slots must not be mirrored to the web")
	}

	eng.Damage().SyncLobbyMembers(fiveFriendLobby())
	if err := eng.Damage().SetMode(damage.Mode22); err != nil {
		t.Fatal(err)
	}
	setup := eng.BuildAssistantSetup()
	if !setup.Active || setup.Mode != "2+2" || setup.ModeLabel != "2+2" {
		t.Fatalf("unexpected setup: %+v", setup)
	}
	groups := countGroups(setup.Players)
	if groups["A"] != 2 || groups["B"] != 2 || groups["OUT"] != 1 {
		t.Fatalf("2+2 must mirror A2 / B2 / OUT1, got %v", groups)
	}
	raw, _ := json.Marshal(setup)
	if strings.Contains(string(raw), "puuid") {
		t.Fatalf("setup mirror must not carry player ids: %s", raw)
	}

	// HUD shows the same thing the host clicked
	title, line := hudSetupLines(eng.Damage().Snapshot())
	if !strings.Contains(title, "2+2") || !strings.Contains(line, "场外") {
		t.Fatalf("HUD setup lines missing mode/groups: %q / %q", title, line)
	}

	// Demo data is never mirrored; leaving demo restores the real 2+2 setup
	if err := eng.Damage().LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	if eng.BuildAssistantSetup().Active {
		t.Fatal("demo data must not be mirrored")
	}
	if err := eng.Damage().LoadDemoPreset("exit"); err != nil {
		t.Fatal(err)
	}
	back := eng.BuildAssistantSetup()
	if !back.Active || back.Mode != "2+2" || len(back.Players) != 5 {
		t.Fatalf("exit demo should restore the real setup, got %+v", back)
	}
}

func TestPushAssistantSetupToBoundRoomAndDetectOldServer(t *testing.T) {
	var mu sync.Mutex
	var got []cloud.AssistantSetupPayload
	oldServer := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/rooms/ABC123/assistant-setup" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if oldServer {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"未知的房间接口路径。"}`))
			return
		}
		if r.Header.Get("X-Room-Pin") != "2468" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var p cloud.AssistantSetupPayload
		_ = json.NewDecoder(r.Body).Decode(&p)
		got = append(got, p)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.Damage().SyncLobbyMembers(fiveFriendLobby())
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.cfg.ServerURL = srv.URL
	eng.cfg.RoomCode = "ABC123"
	eng.cfg.Pin = "2468"
	eng.cloudStatus = "connected"
	eng.mu.Unlock()

	ctx := context.Background()
	eng.pushAssistantSetup(ctx, true)
	mu.Lock()
	if len(got) != 1 || got[0].Mode != "2+2+1" {
		mu.Unlock()
		t.Fatalf("expected one 2+2+1 push, got %+v", got)
	}
	groups := countGroups(got[0].Players)
	mu.Unlock()
	if groups["A"] != 2 || groups["B"] != 1 || groups["C"] != 2 {
		t.Fatalf("212 must mirror A2 / B1 (3楼 single) / C2, got %v", groups)
	}
	if label := eng.Snapshot().SetupSync; label != "synced" {
		t.Fatalf("expected setupSync=synced, got %q", label)
	}

	// Unchanged setup within the heartbeat window is not re-sent
	eng.pushAssistantSetup(ctx, false)
	mu.Lock()
	if len(got) != 1 {
		mu.Unlock()
		t.Fatalf("duplicate setup push: %d", len(got))
	}
	oldServer = true
	mu.Unlock()

	// An older cloud deployment answers 404 "未知的房间接口": report it once, keep working
	eng.pushAssistantSetup(ctx, true)
	if label := eng.Snapshot().SetupSync; label != "unsupported" {
		t.Fatalf("expected setupSync=unsupported, got %q", label)
	}
	warns := 0
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "暂不支持实时同步分组") {
			warns++
		}
	}
	eng.pushAssistantSetup(ctx, true)
	warns = 0
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "暂不支持实时同步分组") {
			warns++
		}
	}
	if warns != 1 {
		t.Fatalf("expected exactly one old-server warning, got %d", warns)
	}
}

func TestIngestIsStampedWithTheSettledGroupsAndStrangers(t *testing.T) {
	d := damage.NewEngine("")
	d.SyncLobbyMembers(fiveFriendLobby())
	if err := d.SetMode(damage.Mode22); err != nil {
		t.Fatal(err)
	}
	if err := d.RenamePlayer("p1", "大主播"); err != nil {
		t.Fatal(err)
	}
	payload := cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G_STAMP_1",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "主播一#1111", ChampionName: "杰斯", Damage: 50000},
			{PUUID: "p2", SummonerName: "好友二", ChampionName: "拉克丝", Damage: 30000},
			{PUUID: "p3", SummonerName: "好友三", ChampionName: "吉格斯", Damage: 32000},
			{PUUID: "p4", SummonerName: "好友四", ChampionName: "卡莎", Damage: 28000},
			{PUUID: "p5", SummonerName: "好友五", ChampionName: "泽丽", Damage: 26000},
		},
	}
	rr, err := d.ApplyMatchIngest(payload)
	if err != nil || rr == nil {
		t.Fatalf("settle failed: %v", err)
	}
	stamped := payload
	stamped.Players = append([]cloud.MatchIngestPlayer(nil), payload.Players...)
	annotateIngestWithRound(&stamped, rr)

	if stamped.AssistantMode != "2+2" || len(stamped.WinnerLabels) == 0 {
		t.Fatalf("missing mode/verdict: %+v", stamped)
	}
	snap := d.Snapshot()
	groupOf := map[string]string{}
	for _, g := range snap.Groups {
		for _, pid := range g.PlayerIDs {
			groupOf[pid] = g.ID
		}
	}
	for _, p := range stamped.Players {
		want := groupOf[p.PUUID]
		if want == "" {
			t.Fatalf("player %s missing from groups", p.PUUID)
		}
		if p.Group != want {
			t.Fatalf("player %s stamped %q, assistant had %q", p.PUUID, p.Group, want)
		}
		if p.FactorPct != 100 {
			t.Fatalf("player %s factor %d", p.PUUID, p.FactorPct)
		}
	}
	if stamped.Players[0].DisplayName != "大主播" {
		t.Fatalf("nickname not stamped: %+v", stamped.Players[0])
	}
}

// The client lobby is re-read every few seconds. Re-reading the same lobby must not undo
// what the host clicked (hand-added players, demo view) nor rewrite the session file.
func TestLobbyReReadKeepsWhatTheHostClicked(t *testing.T) {
	dir := t.TempDir()
	d := damage.NewEngine(filepath.Join(dir, "s.json"))
	solo := &lcu.LobbySnapshot{QueueID: 2400, Members: []lcu.LobbyMember{
		{PUUID: "p1", GameName: "主播一", DisplayName: "主播一", IsLeader: true},
	}}
	d.SyncLobbyMembers(solo)

	// 1. idle re-read: no new revision, no disk write
	rev := d.Rev()
	for i := 0; i < 3; i++ {
		if d.SyncLobbyMembers(solo) {
			t.Fatal("unchanged lobby reported as changed")
		}
	}
	if d.Rev() != rev {
		t.Fatalf("idle lobby re-read bumped rev %d -> %d", rev, d.Rev())
	}

	// 2. hand-added friends survive re-reads of the same (solo) lobby
	for _, n := range []string{"小虎", "阿水", "左手", "小天"} {
		if _, err := d.AddPlayer(n); err != nil {
			t.Fatal(err)
		}
	}
	d.SyncLobbyMembers(solo)
	if got := len(d.Snapshot().Players); got != 5 {
		t.Fatalf("hand-added players lost on lobby re-read: %d players", got)
	}

	// 3. demo view survives re-reads of the same lobby, and exiting restores the 5 hand-added
	if err := d.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	d.SyncLobbyMembers(solo)
	if !d.Snapshot().IsDemo {
		t.Fatal("lobby re-read kicked the host out of demo data")
	}
	if err := d.LoadDemoPreset("exit"); err != nil {
		t.Fatal(err)
	}
	if got := len(d.Snapshot().Players); got != 5 {
		t.Fatalf("exit demo should restore the hand-made roster, got %d", got)
	}

	// 4. a real lobby change (a friend joins) takes over again
	duo := &lcu.LobbySnapshot{QueueID: 2400, Members: []lcu.LobbyMember{
		{PUUID: "p1", GameName: "主播一", DisplayName: "主播一", IsLeader: true},
		{PUUID: "p2", GameName: "好友二", DisplayName: "好友二"},
	}}
	if !d.SyncLobbyMembers(duo) {
		t.Fatal("a friend joining must update the roster")
	}
	snap := d.Snapshot()
	if len(snap.Players) != 2 || snap.RosterSource != "lcu" {
		t.Fatalf("roster should follow the lobby again, got %d players (%s)", len(snap.Players), snap.RosterSource)
	}
}

func TestListRecentMatchesPullMatchByIDAndAccountSwitchReset(t *testing.T) {
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"acc-b-puuid","summonerId":17555783049,"gameName":"鹿渊迢迢","tagLine":"46381","profileIconId":5,"summonerLevel":25}`))
		case r.URL.Path == "/lol-game-data/assets/v1/champion-summary.json":
			_, _ = w.Write([]byte(`[{"id":876,"name":"含羞蓓蕾"},{"id":114,"name":"无双剑姬"},{"id":24,"name":"武器大师"}]`))
		case strings.HasPrefix(r.URL.Path, "/lol-match-history/v1/products/lol/current-summoner/matches"):
			_, _ = w.Write([]byte(`{"games":{"games":[
				{"gameId":301097254101,"queueId":2400,"gameMode":"KIWI","mapId":12,"gameDuration":987,"gameCreationDate":"2026-12-07T16:01:08.369Z","participants":[{"championId":876,"stats":{"win":true,"kills":13,"deaths":9,"assists":25,"totalDamageDealtToChampions":67989}}]},
				{"gameId":301097200000,"queueId":420,"gameMode":"CLASSIC","mapId":11,"gameDuration":1800,"participants":[{"championId":24,"stats":{"win":false,"kills":1,"deaths":5,"assists":2,"totalDamageDealtToChampions":10000}}]},
				{"gameId":301097193660,"queueId":2400,"gameMode":"KIWI","mapId":12,"gameDuration":1209,"gameCreationDate":"2026-12-07T15:39:35.130Z","participants":[{"championId":114,"stats":{"win":true,"kills":10,"deaths":13,"assists":31,"totalDamageDealtToChampions":49113}}]},
				{"gameId":301097100000,"queueId":860,"gameMode":"ARAM","mapId":12,"gameDuration":600,"participants":[{"championId":24,"stats":{"win":true,"kills":10,"deaths":0,"assists":10,"totalDamageDealtToChampions":20000}}]}
			]}}`))
		case r.URL.Path == "/lol-match-history/v1/games/301097193660":
			_, _ = w.Write([]byte(`{"gameId":301097193660,"queueId":2400,"gameMode":"KIWI","mapId":12,"gameDuration":1209,
				"participantIdentities":[
					{"participantId":1,"player":{"puuid":"acc-b-puuid","summonerId":17555783049,"gameName":"鹿渊迢迢","tagLine":"46381"}},
					{"participantId":2,"player":{"puuid":"friend-2","summonerId":2002,"gameName":"愿梦中唯有暮光i","tagLine":"45329"}}
				],
				"participants":[
					{"participantId":1,"teamId":200,"championId":114,"stats":{"win":true,"kills":10,"deaths":13,"assists":31,"totalDamageDealtToChampions":49113,"playerAugment1":1071}},
					{"participantId":2,"teamId":200,"championId":24,"stats":{"win":true,"kills":12,"deaths":8,"assists":20,"totalDamageDealtToChampions":38000,"playerAugment1":1310}}
				]}`))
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
	res, err := eng.ListRecentMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 2 || res.SkippedOtherCount != 2 {
		t.Fatalf("expected 2 counted matches and 2 skipped, got matches=%d skipped=%d", len(res.Matches), res.SkippedOtherCount)
	}
	if res.Matches[0].ChampionName != "含羞蓓蕾" || res.Matches[1].AlreadyImported {
		t.Fatalf("unexpected match summary: %+v", res.Matches)
	}

	// Select Solo mode before pulling the 2nd match -> settled round MUST respect Solo mode!
	if err := eng.Damage().SetMode(damage.ModeSolo); err != nil {
		t.Fatal(err)
	}
	ing, err := eng.PullMatchByID(ctx, "301097193660")
	if err != nil || ing == nil {
		t.Fatalf("PullMatchByID failed: %v", err)
	}
	ds := eng.Damage().Snapshot()
	if ds.ActiveRound == nil || ds.ActiveRound.Mode != damage.ModeSolo || ds.ActiveRound.GameID != "301097193660" {
		t.Fatalf("expected pulled match settled in solo mode, got %+v", ds.ActiveRound)
	}
	if len(ds.ActiveRound.BannedAugments) != 1 || ds.ActiveRound.BannedAugments[0].AugmentID != 1310 {
		t.Fatalf("expected banned augment 1310 detected, got %+v", ds.ActiveRound.BannedAugments)
	}

	// Re-listing now marks 301097193660 as AlreadyImported
	res2, err := eng.ListRecentMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Matches[1].AlreadyImported {
		t.Fatalf("expected 301097193660 marked alreadyImported=true")
	}

	// Switching accounts clears stale tagLine / lastIngest / seenGameIDs
	eng.handleCurrentSummonerEvent(ctx, nil, json.RawMessage(`{"puuid":"acc-c-puuid","summonerId":99999,"gameName":"新号无Tag","tagLine":"","profileIconId":1,"summonerLevel":10}`))
	snapAfter := eng.Snapshot()
	if snapAfter.Summoner == nil || snapAfter.Summoner.Name != "新号无Tag" || snapAfter.Summoner.TagLine != "" || snapAfter.LastIngest != nil {
		t.Fatalf("account switch left stale summoner/ingest state: %+v", snapAfter)
	}
}

func TestRepushLastIngestSendsForceRepushWithRecomputedMode(t *testing.T) {
	var mu sync.Mutex
	var received []cloud.MatchIngestPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/rooms/REPU11/ingest" {
			var p cloud.MatchIngestPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			received = append(received, p)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"duplicate":false,"ingest":{"id":"ing_1"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.cfg.ServerURL = srv.URL
	eng.cfg.RoomCode = "REPU11"
	eng.cloudStatus = "connected"
	eng.mu.Unlock()

	// Initial auto-ingest settled as 2+2+1 (ForceRepush=false)
	payload := cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G_REPU_1",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "一#1", Damage: 50000},
			{PUUID: "p2", SummonerName: "二#2", Damage: 40000},
			{PUUID: "p3", SummonerName: "三#3", Damage: 35000},
			{PUUID: "p4", SummonerName: "四#4", Damage: 25000},
			{PUUID: "p5", SummonerName: "五#5", Damage: 20000},
		},
	}
	eng.deliverMatchIngest(context.Background(), payload)

	// Recompute round to solo, then click RepushLastIngest -> must send ForceRepush=true & AssistantMode="solo"
	rr := eng.Damage().RoundByGameID("G_REPU_1")
	if rr == nil {
		t.Fatal("expected RoundByGameID to find G_REPU_1")
	}
	if _, err := eng.Damage().RecomputeRound(rr.ID, damage.ModeSolo, true, false); err != nil {
		t.Fatal(err)
	}
	if err := eng.RepushLastIngest(context.Background()); err != nil {
		t.Fatalf("RepushLastIngest failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 {
		t.Fatalf("expected 2 ingest pushes, got %d", len(received))
	}
	if received[0].ForceRepush || received[0].AssistantMode != "2+2+1" {
		t.Fatalf("first auto-push unexpected: force=%v mode=%s", received[0].ForceRepush, received[0].AssistantMode)
	}
	if !received[1].ForceRepush || received[1].AssistantMode != "solo" || received[1].AssistantModeLabel != "各自为战" {
		t.Fatalf("second RepushLastIngest must set ForceRepush=true & mode=solo, got %+v", received[1])
	}
}

func TestCreateAndBindCloudRoomMapsRosterModeAndUnit(t *testing.T) {
	var mu sync.Mutex
	var createBody map[string]any
	setupPushed := make(chan cloud.AssistantSetupPayload, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			createBody = body
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"roomCode":"NEW789","hostToken":"tok_abc","hasPin":true,"room":{"name":"测试桌"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms/NEW789/assistant-setup":
			var p cloud.AssistantSetupPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			select {
			case setupPushed <- p:
			default:
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.Damage().SyncLobbyMembers(fiveFriendLobby())
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	_ = eng.Damage().SetLedgerRule(damage.LedgerRule{Unit: "鸡", MainStake: 100, HookStake: 100})

	created, err := eng.CreateAndBindCloudRoom(context.Background(), srv.URL, "测试桌", "1357")
	if err != nil {
		t.Fatalf("CreateAndBindCloudRoom failed: %v", err)
	}
	if created.RoomCode != "NEW789" {
		t.Fatalf("expected roomCode NEW789, got %q", created.RoomCode)
	}

	snap := eng.Snapshot()
	if snap.CloudStatus != "connected" || snap.RoomCode != "NEW789" || !snap.HasPin {
		t.Fatalf("expected connected room NEW789 with pin, got status=%s code=%s hasPin=%v", snap.CloudStatus, snap.RoomCode, snap.HasPin)
	}

	mu.Lock()
	vis := createBody["visibility"]
	pin := createBody["pin"]
	roomObj := createBody["room"].(map[string]any)
	defaultRules := roomObj["defaultRules"].(map[string]any)
	mainRule := defaultRules["main"].(map[string]any)
	unitPreset := roomObj["unitPreset"].(map[string]any)
	players := roomObj["players"].([]any)
	mu.Unlock()

	if vis != "private" || pin != "1357" {
		t.Fatalf("expected private room with pin 1357, got vis=%v pin=%v", vis, pin)
	}
	if mainRule["mode"] != "mode_212" {
		t.Fatalf("expected mode_212 for 2+2+1, got %v", mainRule["mode"])
	}
	// 1 鸡 = 1000 cents per duo member -> 2000 cents per team in web 212 mode
	if int(mainRule["baseStakeCents"].(float64)) != 2000 {
		t.Fatalf("expected baseStakeCents=2000 for 212 1鸡, got %v", mainRule["baseStakeCents"])
	}
	if unitPreset["id"] != "friends_dec" {
		t.Fatalf("expected friends_dec preset for 鸡, got %v", unitPreset["id"])
	}
	if len(players) != 5 {
		t.Fatalf("expected 5 real players, got %d", len(players))
	}
	if roomObj["scoreSource"] != "desktop" {
		t.Fatalf("the web must know from the start who keeps score, got %v", roomObj["scoreSource"])
	}

	// Verify fresh/placeholder engine pads with 5 default seats and uses custom unit for 分
	emptyEng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	emptyRoom, maxSeats := buildCloudRoomPayload(emptyEng.Damage().Snapshot(), "", "", time.Now())
	if maxSeats != 5 || len(emptyRoom["players"].([]map[string]any)) != 5 {
		t.Fatalf("expected 5 padded placeholder seats, got maxSeats=%d", maxSeats)
	}
	emptyPreset := emptyRoom["unitPreset"].(map[string]any)
	if emptyPreset["baseUnitName"] != "分" {
		t.Fatalf("expected baseUnitName=分, got %v", emptyPreset["baseUnitName"])
	}

	select {
	case p := <-setupPushed:
		if p.Mode != "2+2+1" {
			t.Fatalf("expected immediate 2+2+1 setup push, got %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected assistant-setup push after CreateAndBindCloudRoom")
	}
}

func TestDisconnectNotificationAndCustom10GroupMapping(t *testing.T) {
	discCh := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/rooms/OLD111":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"roomCode":"OLD111","hasPin":false,"room":{"name":"旧桌"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/rooms":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"roomCode":"NEW222","hostToken":"tok","hasPin":false,"room":{"name":"新桌"}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/assistant-setup"):
			var p cloud.AssistantSetupPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Disconnect {
				parts := strings.Split(r.URL.Path, "/")
				if len(parts) >= 4 {
					discCh <- parts[3]
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx := context.Background()
	if err := eng.BindRoom(ctx, srv.URL, "OLD111", "", nil); err != nil {
		t.Fatalf("BindRoom OLD111 failed: %v", err)
	}
	if _, err := eng.CreateAndBindCloudRoom(ctx, srv.URL, "新桌", ""); err != nil {
		t.Fatalf("CreateAndBindCloudRoom failed: %v", err)
	}
	select {
	case code := <-discCh:
		if code != "OLD111" {
			t.Fatalf("expected disconnect for OLD111, got %q", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected disconnect notification for OLD111 when creating NEW222")
	}
	if err := eng.BindRoom(ctx, "", "", "", nil); err != nil {
		t.Fatalf("unbind failed: %v", err)
	}
	select {
	case code := <-discCh:
		if code != "NEW222" {
			t.Fatalf("expected disconnect for NEW222, got %q", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected disconnect notification for NEW222 on unbind")
	}

	// custom10 preserves explicit BLUE/RED groups even when interleaved in Players slice
	ds := damage.StateSnapshot{
		Mode:          damage.ModeCustom10,
		EffectiveMode: damage.ModeCustom10,
		Players: []damage.Player{
			{ID: "p1", Name: "红一"},
			{ID: "p2", Name: "蓝一"},
			{ID: "p3", Name: "红二"},
			{ID: "p4", Name: "蓝二"},
		},
		Groups: []damage.Group{
			{ID: "RED", PlayerIDs: []string{"p1", "p3"}},
			{ID: "BLUE", PlayerIDs: []string{"p2", "p4"}},
		},
	}
	room, maxSeats := buildCloudRoomPayload(ds, "十人内战", "", time.Now())
	if maxSeats != 10 {
		t.Fatalf("expected maxSeats=10, got %d", maxSeats)
	}
	players := room["players"].([]map[string]any)
	want := []string{"red", "blue", "red", "blue"}
	for i, w := range want {
		if players[i]["team10p"] != w {
			t.Fatalf("player %d (%v) expected team10p=%s, got %v", i, players[i]["name"], w, players[i]["team10p"])
		}
	}
}

func TestBuildAssistantSetupAndHUDForSoloPayoutModes(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	defer eng.Close()

	if err := eng.Damage().SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	eng.Damage().SetLedgerRule(damage.LedgerRule{
		Unit:      "鸡",
		MainStake: 100,
		HookStake: 100,
		SoloMode:  damage.SoloPayoutKeepMid,
		Solo3Mode: "",
	})
	setup := eng.BuildAssistantSetup()
	if !setup.Active || setup.Mode != "solo" || setup.SoloPayout != "head_tail" || setup.RuleLabel != "三人场·1收2跑3出" {
		t.Fatalf("3p keep_mid should canonicalize to head_tail + 三人场·1收2跑3出, got %+v", setup)
	}
	title, sub := hudSetupLines(eng.Damage().Snapshot())
	if !strings.Contains(title, "1收2跑3出") || !strings.Contains(sub, "甲") {
		t.Fatalf("expected HUD title to show active 3p solo rule, got %q / %q", title, sub)
	}

	eng.Damage().SetLedgerRule(damage.LedgerRule{
		Unit:      "鸡",
		MainStake: 100,
		HookStake: 100,
		SoloMode:  damage.SoloPayoutGrab1,
		Solo3Mode: damage.SoloPayoutWinnerTakesAll,
	})
	setup2 := eng.BuildAssistantSetup()
	if setup2.SoloPayout != "winner_all" || setup2.RuleLabel != "三人场·2、3给1" {
		t.Fatalf("3p winner_all expected soloPayout=winner_all + 三人场·2、3给1, got %+v", setup2)
	}
	if setupSignature(setup) == setupSignature(setup2) {
		t.Fatalf("expected setupSignature to change when SoloPayout changes")
	}
}
