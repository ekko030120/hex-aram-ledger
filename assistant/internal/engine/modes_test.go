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

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func logText(eng *Engine) string {
	var b strings.Builder
	for _, l := range eng.Snapshot().Logs {
		b.WriteString(l.Message)
		b.WriteString("\n")
	}
	return b.String()
}

// A finished game that is not 极地大乱斗 / 海克斯大乱斗 is written off, never settled.
func TestFinishedGamesOfOtherModesAreNeverSettled(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	ctx := context.Background()
	cases := []struct {
		gid   string
		eog   map[string]any
		label string
	}{
		{"5005", map[string]any{"gameId": "5005", "gameMode": "CLASSIC", "gameType": "CUSTOM_GAME"}, "召唤师峡谷"},
		{"5006", map[string]any{"gameId": "5006", "gameMode": "ARAM", "queueType": "ARAM_BOT", "gameType": "MATCHED_GAME"}, "极地大乱斗人机"},
		{"5007", map[string]any{"gameId": "5007", "gameMode": "CHERRY", "queueType": "CHERRY"}, "斗魂竞技场"},
		{"5009", map[string]any{"gameId": "5009", "gameMode": "ARAM", "queueType": "ARAM_UNRANKED_1x1"}, "极地大乱斗 1v1"},
	}
	for _, c := range cases {
		if !eng.processEogPayload(ctx, nil, c.eog, c.gid) {
			t.Fatalf("%s: the finished game should be written off at once", c.label)
		}
	}
	if h := eng.Damage().Snapshot().History; len(h) != 0 {
		t.Fatalf("other modes must never be settled, got %d rounds", len(h))
	}
	logs := logText(eng)
	for _, c := range cases {
		if !strings.Contains(logs, "刚结束的这局是"+c.label+"，不是大乱斗") {
			t.Fatalf("missing skip notice for %s in logs:\n%s", c.label, logs)
		}
	}

	// An end-of-game block that does not say its mode is not written off: the assistant keeps
	// waiting for the match-history detail (which always carries mode and map).
	if eng.processEogPayload(ctx, nil, map[string]any{"gameId": "5008", "gameType": "CUSTOM_GAME"}, "5008") {
		t.Fatal("an end-of-game block without mode info must not be written off")
	}
	if eng.isGameCaptured("5008") {
		t.Fatal("unknown-mode game must stay open for the history fallback")
	}
}

// Live data (port 2999) of other modes is neither shown nor pushed to the web room.
func TestLiveDataOfOtherModesIsNeitherShownNorPushed(t *testing.T) {
	var mu sync.Mutex
	var pushes []cloud.LiveTelemetryPayload
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/live-telemetry") {
			var tel cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&tel)
			mu.Lock()
			pushes = append(pushes, tel)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer cloudSrv.Close()

	game := func(mode string, mapNo string, extra string) string {
		return `{"activePlayer":{"riotIdGameName":"本人"},
			"gameData":{"gameMode":"` + mode + `","gameTime":300,"mapNumber":` + mapNo + `},
			"allPlayers":[{"riotIdGameName":"本人","championName":"盖伦","team":"ORDER","scores":{"kills":1}}` + extra + `]}`
	}
	var body atomic.Value
	body.Store(game("CLASSIC", "11", ""))
	liveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := body.Load().(string)
		if b == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(b))
	}))
	defer liveSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), CloudClient: cloud.NewClient(), LiveClient: liveclient.NewClient(liveSrv.URL)})
	eng.livePollInterval = 20 * time.Millisecond
	eng.mu.Lock()
	eng.phase = "InProgress"
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "MODE01"
	eng.cfg.AutoRecordSolo = true
	eng.mu.Unlock()
	pushCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(pushes)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go eng.runLiveClientLoop(ctx)

	// 1. Summoner's Rift: notice only, no live overlay, nothing pushed
	waitUntil(t, "rift notice", func() bool { return strings.Contains(eng.Snapshot().ModeNotice, "召唤师峡谷") })
	time.Sleep(120 * time.Millisecond)
	if s := eng.Snapshot(); s.LiveTelemetry != nil || s.LiveClientActive || pushCount() != 0 {
		t.Fatalf("rift game leaked: telemetry=%v active=%v pushes=%d", s.LiveTelemetry != nil, s.LiveClientActive, pushCount())
	}

	// 2. ARAM against bots is not counted either
	body.Store(game("ARAM", "12", `,{"summonerName":"机器人","championName":"安妮","team":"CHAOS","isBot":true,"scores":{}}`))
	waitUntil(t, "bots notice", func() bool { return strings.Contains(eng.Snapshot().ModeNotice, "人机") })
	if pushCount() != 0 {
		t.Fatalf("bot game pushed %d live updates", pushCount())
	}

	// 3. Game over: the notice goes away
	body.Store("")
	waitUntil(t, "notice cleared", func() bool { return eng.Snapshot().ModeNotice == "" })

	// 4. A real Hextech ARAM game is shown and pushed as before
	body.Store(game("KIWI", "12", ""))
	waitUntil(t, "hextech live shown", func() bool { return eng.Snapshot().LiveTelemetry != nil })
	waitUntil(t, "hextech live pushed", func() bool { return pushCount() > 0 })
	if !strings.Contains(logText(eng), "当前对局是召唤师峡谷，不是大乱斗") {
		t.Fatal("missing live skip log")
	}
}

// A lobby of another mode (TFT, Arena, Summoner's Rift ...) never changes the roster or the mode.
func TestLobbyOfAnotherModeLeavesTheRosterAlone(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	ctx := context.Background()
	member := func(id, name string, leader bool) map[string]any {
		return map[string]any{"puuid": id, "gameName": name, "summonerIconId": 7, "isLeader": leader}
	}
	aram := map[string]any{
		"gameConfig": map[string]any{"queueId": 2400, "gameMode": "KIWI", "mapId": 12, "isCustom": false},
		"members": []any{member("p1", "主播一", true), member("p2", "好友二", false), member("p3", "好友三", false),
			member("p4", "好友四", false), member("p5", "好友五", false)},
	}
	eng.captureLobby(ctx, nil, aram)
	if err := eng.Damage().SetMode(damage.Mode22); err != nil {
		t.Fatal(err)
	}

	tftMembers := []any{}
	for i, n := range []string{"主播一", "好友二", "好友三", "好友四", "好友五", "好友六", "好友七", "好友八"} {
		tftMembers = append(tftMembers, member("t"+string(rune('1'+i)), n, i == 0))
	}
	tft := map[string]any{
		"gameConfig": map[string]any{"queueId": 1090, "gameMode": "TFT", "mapId": 22, "isCustom": false},
		"members":    tftMembers,
	}
	eng.mu.Lock()
	eng.phase = "Lobby"
	eng.mu.Unlock()
	eng.captureLobby(ctx, nil, tft)

	d := eng.Damage().Snapshot()
	if len(d.Players) != 5 || d.Mode != damage.Mode22 {
		t.Fatalf("TFT lobby changed the roster/mode: %d players, mode %s", len(d.Players), d.Mode)
	}
	if !strings.Contains(eng.Snapshot().ModeNotice, "云顶之弈") {
		t.Fatalf("expected a lobby notice, got %q", eng.Snapshot().ModeNotice)
	}

	// Back in a Hextech ARAM lobby: the notice disappears and the roster follows again
	eng.captureLobby(ctx, nil, aram)
	if n := eng.Snapshot().ModeNotice; n != "" {
		t.Fatalf("notice should clear in an ARAM lobby, got %q", n)
	}
}

// Champ select of another mode shows no 1F-5F floors and pushes nothing; the client's
// game session (read once when needed) tells the queue.
func TestChampSelectOfAnotherModeIsNotShownOrPushed(t *testing.T) {
	var pushes int32
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/live-telemetry") {
			atomic.AddInt32(&pushes, 1)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer cloudSrv.Close()

	var sessionJSON atomic.Value
	sessionJSON.Store(`{"phase":"ChampSelect","gameData":{"gameId":777,"isCustomGame":false,
		"queue":{"id":420,"gameMode":"CLASSIC","mapId":11,"type":"RANKED_SOLO_5x5"}},"map":{"id":11,"gameMode":"CLASSIC"}}`)
	var sessionReads int32
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-gameflow/v1/session" {
			atomic.AddInt32(&sessionReads, 1)
			_, _ = w.Write([]byte(sessionJSON.Load().(string)))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer lcuSrv.Close()
	client := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)

	eng := New(Options{ConfigDir: t.TempDir(), CloudClient: cloud.NewClient()})
	eng.mu.Lock()
	eng.lcuClient = client
	eng.phase = "ChampSelect"
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "MODE02"
	eng.cfg.AutoRecordSolo = true
	eng.mu.Unlock()
	ctx := context.Background()
	champSelect := func(gid string) map[string]any {
		var cs map[string]any
		_ = json.Unmarshal([]byte(`{"gameId":`+gid+`,"myTeam":[{"cellId":1,"gameName":"本人","championId":86},{"cellId":2,"gameName":"队友","championId":99}]}`), &cs)
		return cs
	}

	for i := 0; i < 3; i++ { // champ select events repeat; the session is read only once
		eng.captureChampSelect(ctx, client, champSelect("777"))
	}
	time.Sleep(80 * time.Millisecond)
	s := eng.Snapshot()
	if len(s.Floors) != 0 || s.LiveTelemetry != nil || atomic.LoadInt32(&pushes) != 0 {
		t.Fatalf("rift champ select leaked: floors=%d telemetry=%v pushes=%d", len(s.Floors), s.LiveTelemetry != nil, pushes)
	}
	if got := atomic.LoadInt32(&sessionReads); got != 1 {
		t.Fatalf("session should be read once, got %d", got)
	}
	if !strings.Contains(s.ModeNotice, "召唤师峡谷") {
		t.Fatalf("expected a notice, got %q", s.ModeNotice)
	}

	// Next game is Hextech ARAM: the session event arrives and champ select is shown and pushed again
	sessionJSON.Store(`{"phase":"ChampSelect","gameData":{"gameId":778,"queue":{"id":2400,"gameMode":"KIWI","mapId":12,"type":"KIWI"}}}`)
	var sess map[string]any
	_ = json.Unmarshal([]byte(sessionJSON.Load().(string)), &sess)
	eng.captureGameIDFromSession(sess)
	eng.captureChampSelect(ctx, client, champSelect("778"))
	waitUntil(t, "hextech champ select pushed", func() bool { return atomic.LoadInt32(&pushes) == 1 })
	if s := eng.Snapshot(); len(s.Floors) != 2 || s.ModeNotice != "" {
		t.Fatalf("hextech champ select: floors=%d notice=%q", len(s.Floors), s.ModeNotice)
	}
}

// Queues the live data cannot tell apart (ARAM 1v1 is plain "ARAM" on map 12) are caught
// through the client's game session.
func TestLiveGateUsesTheClientSessionForAram1v1(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	var sess map[string]any
	_ = json.Unmarshal([]byte(`{"phase":"InProgress","gameData":{"gameId":901,"queue":{"id":452,"gameMode":"ARAM","mapId":12,"type":"ARAM_UNRANKED_1x1"}}}`), &sess)
	eng.captureGameIDFromSession(sess)
	eng.mu.Lock()
	eng.phase = "InProgress"
	eng.mu.Unlock()
	data := &liveclient.AllGameData{GameData: liveclient.LiveGameData{GameMode: "ARAM", MapNumber: 12},
		AllPlayers: []liveclient.LivePlayer{{ChampionName: "安妮"}, {ChampionName: "盖伦"}}}
	if got := eng.liveSkipLabelFor(data); got != "极地大乱斗 1v1" {
		t.Fatalf("ARAM 1v1 should be skipped, got %q", got)
	}

	// A normal 5v5 ARAM session counts
	_ = json.Unmarshal([]byte(`{"phase":"InProgress","gameData":{"gameId":902,"queue":{"id":450,"gameMode":"ARAM","mapId":12,"type":"ARAM_UNRANKED_5x5"}}}`), &sess)
	eng.captureGameIDFromSession(sess)
	if got := eng.liveSkipLabelFor(data); got != "" {
		t.Fatalf("5v5 ARAM must count, got %q", got)
	}
}

func TestSessionVerdictForCustomRooms(t *testing.T) {
	cases := []struct {
		json    string
		counted bool
		label   string
	}{
		{`{"gameData":{"isCustomGame":true,"queue":{"id":-1,"gameMode":"ARAM","mapId":12}}}`, true, "极地大乱斗"},
		{`{"gameData":{"isCustomGame":true,"queue":{"id":-1,"gameMode":"","mapId":0}},"map":{"id":12,"gameMode":"KIWI"}}`, true, "海克斯大乱斗"},
		{`{"gameData":{"isCustomGame":true,"queue":{"id":-1,"gameMode":"CLASSIC","mapId":11}}}`, false, "召唤师峡谷"},
		{`{"gameData":{"queue":{"id":1700,"gameMode":"CHERRY","mapId":30,"type":"CHERRY"}}}`, false, "斗魂竞技场"},
		{`{"gameData":{"queue":{"id":-1,"gameMode":"","mapId":0}}}`, false, ""}, // idle client: says nothing
	}
	for _, c := range cases {
		var sess map[string]any
		if err := json.Unmarshal([]byte(c.json), &sess); err != nil {
			t.Fatal(err)
		}
		v := sessionGameVerdict(sess)
		if v.Counted != c.counted || v.Label != c.label {
			t.Errorf("%s: got %+v", c.json, v)
		}
	}
}

func TestAramBotAnd1v1LobbiesAreSkippedAndStaleSessionNoticeClears(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	ctx := context.Background()

	// Seed a real 5-player ARAM roster first
	member := func(id, name string, leader bool) map[string]any {
		return map[string]any{"puuid": id, "gameName": name, "summonerIconId": 5, "isLeader": leader}
	}
	aramLobby := map[string]any{
		"gameConfig": map[string]any{"queueId": 2400, "gameMode": "KIWI", "mapId": 12, "isCustom": false},
		"members":    []any{member("p1", "甲", true), member("p2", "乙", false), member("p3", "丙", false), member("p4", "丁", false), member("p5", "戊", false)},
	}
	eng.captureLobby(ctx, nil, aramLobby)

	// 1. ARAM Bot lobby (queueId 860, gameMode "ARAM") must be skipped!
	botLobby := map[string]any{
		"gameConfig": map[string]any{"queueId": 860, "gameMode": "ARAM", "mapId": 12, "isCustom": false},
		"members":    []any{member("p1", "甲", true)},
	}
	eng.mu.Lock()
	eng.phase = "Lobby"
	eng.mu.Unlock()
	eng.captureLobby(ctx, nil, botLobby)
	if len(eng.Damage().Snapshot().Players) != 5 {
		t.Fatalf("ARAM bot lobby must not touch roster, got %d players", len(eng.Damage().Snapshot().Players))
	}
	if !strings.Contains(eng.Snapshot().ModeNotice, "极地大乱斗人机") {
		t.Fatalf("expected bot lobby notice, got %q", eng.Snapshot().ModeNotice)
	}

	// 2. ARAM 1v1 lobby (queueId 452, gameMode "ARAM") must also be skipped!
	oneVOneLobby := map[string]any{
		"gameConfig": map[string]any{"queueId": 452, "gameMode": "ARAM", "mapId": 12, "isCustom": false},
		"members":    []any{member("p1", "甲", true)},
	}
	eng.captureLobby(ctx, nil, oneVOneLobby)
	if !strings.Contains(eng.Snapshot().ModeNotice, "1v1") {
		t.Fatalf("expected 1v1 lobby notice, got %q", eng.Snapshot().ModeNotice)
	}

	// 3. Stale Summoner's Rift sessionSkipLabel MUST clear when entering a real ARAM lobby or leaving to None!
	eng.noteSessionMode(map[string]any{
		"gameData": map[string]any{
			"gameId": 888,
			"queue":  map[string]any{"id": 420, "gameMode": "CLASSIC", "mapId": 11, "type": "RANKED_SOLO_5x5"},
		},
	})
	eng.captureLobby(ctx, nil, aramLobby)
	if n := eng.Snapshot().ModeNotice; n != "" {
		t.Fatalf("real ARAM lobby must clear stale non-ARAM session notice, got %q", n)
	}

	// Leaving back to None clears any leftover lobby/session skip flags
	eng.captureLobby(ctx, nil, botLobby)
	lastPhase := "Lobby"
	eng.onPhaseTransition(ctx, nil, "None", &lastPhase)
	if n := eng.Snapshot().ModeNotice; n != "" {
		t.Fatalf("phase None must clear mode notice, got %q", n)
	}
}
