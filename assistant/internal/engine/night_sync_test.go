package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
)

// nightRoom is a stand-in for the web server: it records what arrives, in order.
type nightRoom struct {
	mu          sync.Mutex
	order       []string
	boards      []cloud.NightBoardPayload
	status      int    // answer to /night-board (0 = 200)
	errMsg      string // its error text
	getStatus   int    // answer to GET /api/rooms/:code (0 = default)
	getErrMsg   string
	down        bool // GET /api/rooms/:code fails like a server that is restarting
	locked      bool // archived on the web: groups and results are refused
	blockBoard  chan struct{}
	boardInside chan struct{}
	blockSetup  chan struct{}
	setupInside chan struct{}
	getHits     int
}

func (r *nightRoom) archive(on bool) {
	r.mu.Lock()
	r.locked = on
	r.mu.Unlock()
}

func (r *nightRoom) set(status int, msg string) {
	r.mu.Lock()
	r.status, r.errMsg = status, msg
	r.mu.Unlock()
}

func (r *nightRoom) snapshot() ([]string, []cloud.NightBoardPayload) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.order...), append([]cloud.NightBoardPayload(nil), r.boards...)
}

func (r *nightRoom) setGet(status int, msg string) {
	r.mu.Lock()
	r.getStatus, r.getErrMsg = status, msg
	r.mu.Unlock()
}

func (r *nightRoom) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	r.mu.Lock()
	if req.Method == http.MethodGet {
		defer r.mu.Unlock()
		r.getHits++
		if r.getStatus != 0 {
			w.WriteHeader(r.getStatus)
			_, _ = w.Write([]byte(`{"error":"` + r.getErrMsg + `"}`))
			return
		}
		if r.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		status := "open"
		if r.locked {
			status = tableArchived
		}
		_, _ = w.Write([]byte(`{"roomCode":"ABC123","hasPin":false,"status":"` + status + `","room":{"name":"今晚这桌"}}`))
		return
	}
	block := r.blockBoard
	inside := r.boardInside
	isBoard := strings.HasSuffix(req.URL.Path, "/night-board")
	if isBoard && block != nil {
		r.blockBoard = nil
		r.mu.Unlock()
		if inside != nil {
			select {
			case inside <- struct{}{}:
			default:
			}
		}
		select {
		case <-block:
		case <-req.Context().Done():
			return
		}
		r.mu.Lock()
	}
	blockS := r.blockSetup
	insideS := r.setupInside
	isSetup := strings.HasSuffix(req.URL.Path, "/assistant-setup")
	if isSetup && blockS != nil {
		r.blockSetup = nil
		r.mu.Unlock()
		if insideS != nil {
			select {
			case insideS <- struct{}{}:
			default:
			}
		}
		select {
		case <-blockS:
		case <-req.Context().Done():
			return
		}
		r.mu.Lock()
	}
	defer r.mu.Unlock()
	if r.locked {
		w.WriteHeader(http.StatusLocked)
		_, _ = w.Write([]byte(`{"error":"table_settled"}`))
		return
	}
	switch {
	case strings.HasSuffix(req.URL.Path, "/night-board"):
		var b cloud.NightBoardPayload
		_ = json.NewDecoder(req.Body).Decode(&b)
		r.order = append(r.order, "board")
		r.boards = append(r.boards, b)
		if r.status != 0 {
			w.WriteHeader(r.status)
			_, _ = w.Write([]byte(`{"error":"` + r.errMsg + `"}`))
			return
		}
	case strings.HasSuffix(req.URL.Path, "/ingest"):
		r.order = append(r.order, "ingest")
	case strings.HasSuffix(req.URL.Path, "/assistant-setup"):
		var p cloud.AssistantSetupPayload
		_ = json.NewDecoder(req.Body).Decode(&p)
		if p.Disconnect {
			r.order = append(r.order, "bye")
		} else {
			r.order = append(r.order, "setup")
		}
	}
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func newNightEngine(t *testing.T, srvURL string) *Engine {
	t.Helper()
	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	t.Cleanup(eng.Close)
	eng.Damage().SyncLobbyMembers(fiveFriendLobby())
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.cfg.ServerURL = srvURL
	eng.cfg.RoomCode = "ABC123"
	eng.cloudStatus = "connected"
	eng.mu.Unlock()
	return eng
}

func nightGame(id string, dmg ...int) cloud.MatchIngestPayload {
	names := []string{"主播一#1111", "好友二", "好友三", "好友四", "好友五"}
	p := cloud.MatchIngestPayload{Source: "lcu", GameID: id, QueueName: "海克斯大乱斗", MatchOutcome: "win", GameDurationSec: 900}
	for i, d := range dmg {
		p.Players = append(p.Players, cloud.MatchIngestPlayer{
			PUUID: "p" + string(rune('1'+i)), SummonerName: names[i], ChampionName: "杰斯", Damage: d,
		})
	}
	return p
}

// Friends open the link and see the totals: nobody has to fill in a game on the web first.
func TestFinishedGameReachesTheWebAsATotal(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()

	eng.deliverMatchIngest(ctx, nightGame("G1", 40000, 22000, 18000, 30000, 12000))
	order, boards := room.snapshot()
	if len(boards) == 0 || order[0] != "board" || !strings.Contains(strings.Join(order, " "), "ingest") {
		t.Fatalf("the total must arrive before the single game, got %v", order)
	}
	b := boards[0]
	if b.Rounds != 1 || len(b.People) != 5 || len(b.Games) != 1 || b.Source == "" || b.Cleared {
		t.Fatalf("incomplete result: %+v", b)
	}
	st := eng.Snapshot().NightSync
	if st == nil || st.State != "synced" || st.Rounds != 1 || st.At == "" {
		t.Fatalf("status for the desktop window: %+v", st)
	}

	// Nothing changed: no traffic. A changed team: one more push.
	if err := eng.pushNightBoard(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, again := room.snapshot(); len(again) != len(boards) {
		t.Fatalf("unchanged result was sent again (%d -> %d)", len(boards), len(again))
	}
	rid := eng.Damage().Snapshot().History[0].ID
	if _, err := eng.Damage().SwapRoundPlayers(rid, "p1", "p3"); err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); err != nil {
		t.Fatal(err)
	}
	_, after := room.snapshot()
	if len(after) <= len(boards) || after[len(after)-1].Source != b.Source {
		t.Fatalf("a corrected team must reach the web, from the same source")
	}
}

func TestNightBoardAnswersFromTheServer(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		status int
		msg    string
		state  string
		log    string
	}{
		{http.StatusNotFound, "未知的房间接口路径。", nightUnsupported, "云端网页版本较旧"},
		{http.StatusConflict, "another_computer", nightOtherPC, "正由另一台电脑算分"},
		{http.StatusLocked, "table_settled", nightSettled, "已归档"},
		{http.StatusInternalServerError, "boom", nightFailed, "会自动重试"},
	} {
		eng.resetNightSync()
		room.set(tc.status, tc.msg)
		if err := eng.pushNightBoard(ctx, false); err == nil {
			t.Fatalf("%d must be reported", tc.status)
		}
		_ = eng.pushNightBoard(ctx, false)
		if st := eng.Snapshot().NightSync; st == nil || st.State != tc.state {
			t.Fatalf("%d: status %+v, want %s", tc.status, st, tc.state)
		}
		n := 0
		for _, l := range eng.Snapshot().Logs {
			if strings.Contains(l.Message, tc.log) {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%d: want one log line with %q, got %d", tc.status, tc.log, n)
		}
	}

	// The button on the desktop asks the server to follow this computer from now on.
	room.set(0, "")
	if err := eng.SyncRoomNow(ctx); err != nil {
		t.Fatal(err)
	}
	_, boards := room.snapshot()
	if !boards[len(boards)-1].TakeOver {
		t.Fatal("the button must take over scoring from the other computer")
	}
	if st := eng.Snapshot().NightSync; st == nil || st.State != "synced" {
		t.Fatalf("status after the button: %+v", st)
	}
}

// Someone archived the table on the web: say so before the first game, and catch up once it is reopened.
func TestArchivedTableIsReportedAndCaughtUp(t *testing.T) {
	room := &nightRoom{}
	room.archive(true)
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()
	eng.mu.Lock()
	account := eng.activeAccountID
	eng.mu.Unlock()

	eng.verifyBoundRoomForAccount(account, srv.URL, "ABC123", "")
	eng.pushAssistantSetup(ctx, true)
	eng.recheckArchivedRoom()
	if st := eng.Snapshot().NightSync; st == nil || st.State != nightSettled {
		t.Fatalf("status before the first game: %+v", st)
	}
	n := 0
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "已归档") {
			n++
		}
		if strings.Contains(l.Message, "同步分组到云端房间失败") {
			t.Fatalf("an archived table is not a network failure: %s", l.Message)
		}
	}
	if n != 1 {
		t.Fatalf("want one log line, got %d", n)
	}

	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); nightProblem(err) != nightSettled {
		t.Fatalf("want the refusal, got %v", err)
	}

	room.archive(false)
	eng.recheckArchivedRoom() // the next heartbeat
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, boards := room.snapshot(); len(boards) > 0 && boards[len(boards)-1].Rounds == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the game never reached the reopened table")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		if st := eng.Snapshot().NightSync; st != nil && st.State == "synced" && st.Rounds == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("status after reopening: %+v", eng.Snapshot().NightSync)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The live in-game view must come back by itself, without binding the room again.
func TestLiveViewResumesAfterATemporaryRefusal(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	refuse := func(code string, status int, msg string) {
		eng.handleTelemetryPushError(srv.URL, code, &cloud.HTTPError{StatusCode: status, Message: msg})
	}
	paused := func() bool {
		eng.mu.RLock()
		defer eng.mu.RUnlock()
		return eng.telemetryPausedReason != ""
	}

	refuse("ABC123", http.StatusTooManyRequests, "推送过于频繁，请稍后再试。")
	if !paused() || eng.Snapshot().CloudStatus != "connected" {
		t.Fatal("too many requests: want a pause, the room itself is fine")
	}
	eng.recheckArchivedRoom() // the next heartbeat
	if paused() {
		t.Fatal("still paused after the heartbeat")
	}

	room.archive(true)
	refuse("ABC123", http.StatusLocked, "该桌已清分归档")
	eng.recheckArchivedRoom()
	if st := eng.Snapshot().NightSync; !paused() || st == nil || st.State != nightSettled {
		t.Fatalf("an archived table stays paused and says why: %+v", st)
	}
	room.archive(false)
	eng.recheckArchivedRoom()
	if paused() {
		t.Fatal("still paused after the table was reopened")
	}

	refuse("OLD999", http.StatusLocked, "该桌已清分归档") // late answers of a room left behind
	refuse("OLD999", http.StatusNotFound, "房间已被解散或不存在。")
	if s := eng.Snapshot(); paused() || s.CloudStatus != "connected" || (s.NightSync != nil && s.NightSync.State == nightSettled) {
		t.Fatalf("another room's answer must not touch this one: %+v", s.NightSync)
	}
	refuse("ABC123", http.StatusNotFound, "房间已被解散或不存在。")
	if s := eng.Snapshot(); s.CloudStatus != "error" || s.CloudProblem != roomGone {
		t.Fatalf("status=%s problem=%s", s.CloudStatus, s.CloudProblem)
	}
}

func TestEndingTheNightKeepsTheResultOnTheWeb(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()
	rr, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000))
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := eng.Damage().ResetTonight(); err != nil {
		t.Fatal(err)
	}
	_, before := room.snapshot()
	if err := eng.pushNightBoard(ctx, false); err != errNoNightBoard {
		t.Fatalf("an archived night must not be replaced by nothing: %v", err)
	}
	if _, after := room.snapshot(); len(after) != len(before) {
		t.Fatal("ending the night wiped the page")
	}

	// Deleting the only game does clear it.
	rr, err = eng.Damage().ApplyMatchIngest(nightGame("G2", 40000, 22000, 18000, 30000, 12000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Damage().DeleteRound(rr.ID); err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, after := room.snapshot(); !after[len(after)-1].Cleared {
		t.Fatalf("expected the page to be cleared: %+v", after[len(after)-1])
	}
}

// Quitting right after a game must not lose it, and the goodbye comes last.
func TestQuitSendsWhatTheRoomDoesNotHaveYet(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}
	eng.NotifyShutdownDisconnect()
	order, boards := room.snapshot()
	if len(boards) == 0 || order[len(order)-1] != "bye" {
		t.Fatalf("want the result and then the goodbye, got %v", order)
	}
	n := len(order)
	eng.scheduleNightPush(0)
	time.Sleep(60 * time.Millisecond)
	if order, _ = room.snapshot(); len(order) != n {
		t.Fatalf("something was sent after the goodbye: %v", order)
	}
}

// The assistant often starts together with Windows, before the network is up.
func TestRoomIsPickedUpAgainAfterANetworkFailure(t *testing.T) {
	room := &nightRoom{down: true}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	eng.mu.Lock()
	eng.cloudStatus = "unbound"
	account := eng.activeAccountID
	eng.mu.Unlock()

	eng.verifyBoundRoomForAccount(account, srv.URL, "ABC123", "")
	if s := eng.Snapshot(); s.CloudStatus != "error" {
		t.Fatalf("cloudStatus=%s", s.CloudStatus)
	}
	eng.retryUnreachableRoom()
	eng.retryUnreachableRoom()
	lines := 0
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "房间 ABC123") {
			lines++
		}
	}
	if lines != 1 {
		t.Fatalf("retries must stay quiet, got %d log lines", lines)
	}

	room.mu.Lock()
	room.down = false
	room.mu.Unlock()
	eng.retryUnreachableRoom()
	if s := eng.Snapshot(); s.CloudStatus != "connected" || s.RoomName != "今晚这桌" {
		t.Fatalf("the room was not picked up again: %s %q", s.CloudStatus, s.RoomName)
	}
}

func TestWrongRoomOrPinIsNotRetried(t *testing.T) {
	for _, tc := range []struct {
		status int
		msg    string
		want   string
	}{
		{http.StatusNotFound, "未找到房间码为 ABC123 的联机房间。", roomGone},
		{http.StatusNotFound, "<html>404 Not Found</html>", roomUnreachable},
		{http.StatusForbidden, "口令错误", roomRefused},
		{http.StatusTooManyRequests, "", roomUnreachable},
		{http.StatusBadGateway, "", roomUnreachable},
	} {
		if got := roomProblem(&cloud.HTTPError{StatusCode: tc.status, Message: tc.msg}); got != tc.want {
			t.Fatalf("%d %q: %s, want %s", tc.status, tc.msg, got, tc.want)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"房间不存在"}`))
	}))
	defer srv.Close()
	_, err := cloud.NewClient().VerifyRoom(context.Background(), srv.URL, "ABC123", "")
	if err == nil || roomProblem(err) != roomGone || !strings.Contains(err.Error(), "房间不存在") {
		t.Fatalf("a missing room must be reported as such: %v", err)
	}
}

// The room was dissolved while in use: no endless "will retry", but a clear state the window explains.
func TestDissolvedRoomStopsTheMirroring(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}
	room.set(http.StatusNotFound, "房间已被解散或不存在。")
	_ = eng.pushNightBoard(context.Background(), false)
	if s := eng.Snapshot(); s.CloudStatus != "error" || s.CloudProblem != roomGone || s.NightSync != nil {
		t.Fatalf("status=%s problem=%s night=%+v", s.CloudStatus, s.CloudProblem, s.NightSync)
	}
	if err := eng.pushNightBoard(context.Background(), false); err != errNoNightBoard {
		t.Fatalf("nothing more may be sent there: %v", err)
	}
}

func TestSyncRoomNowDoesNotSwallowBoardErrorsAndGuardsOfflineReadOnly(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()

	// Seed a real game + lastIngest
	eng.deliverMatchIngest(ctx, nightGame("G1", 40000, 22000, 18000, 30000, 12000))

	// 1. Real /night-board failure (500 / 429 / 400) MUST NOT be swallowed even though /ingest returns 200.
	for _, tc := range []struct {
		code int
		msg  string
	}{
		{http.StatusInternalServerError, "server_boom"},
		{http.StatusTooManyRequests, "rate_limited"},
		{http.StatusBadRequest, "bad_board"},
	} {
		room.set(tc.code, tc.msg)
		beforeOrder, _ := room.snapshot()
		err := eng.SyncRoomNow(ctx)
		if err == nil {
			t.Fatalf("HTTP %d from /night-board must NOT be swallowed by SyncRoomNow", tc.code)
		}
		afterOrder, _ := room.snapshot()
		for _, op := range afterOrder[len(beforeOrder):] {
			if op == "ingest" {
				t.Fatalf("HTTP %d from /night-board must not fall back to /ingest", tc.code)
			}
		}
	}

	// 2. Old server without /night-board (404 未知的房间接口) DOES fall back to RepushLastIngest and succeeds.
	room.set(http.StatusNotFound, "未知的房间接口路径。")
	if err := eng.SyncRoomNow(ctx); err != nil {
		t.Fatalf("unsupported /night-board should fall back to RepushLastIngest, got %v", err)
	}

	// 3. Offline checkout read-only mode rejects both SyncRoomNow and RepushLastIngest.
	room.set(0, "")
	eng.mu.Lock()
	eng.accountMode = AccountModeOfflineCheckout
	eng.mu.Unlock()
	if err := eng.SyncRoomNow(ctx); err == nil {
		t.Fatal("SyncRoomNow must be rejected in offline read-only mode")
	}
	if err := eng.RepushLastIngest(ctx); err == nil {
		t.Fatal("RepushLastIngest must be rejected in offline read-only mode")
	}
}

func TestRecheckArchivedRoomDetectsDissolvedAndPinChanged(t *testing.T) {
	for _, tc := range []struct {
		name        string
		getStatus   int
		getErrMsg   string
		wantProblem string
	}{
		{"dissolved_404", http.StatusNotFound, "未找到房间码为 ABC123 的联机房间。", roomGone},
		{"pin_changed_403", http.StatusForbidden, "口令错误", roomRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			room := &nightRoom{locked: true}
			srv := httptest.NewServer(room)
			defer srv.Close()
			eng := newNightEngine(t, srv.URL)
			eng.noteRoomArchived(srv.URL, "ABC123", &cloud.HTTPError{StatusCode: http.StatusLocked, Message: "本桌已清分归档"})
			if st := eng.Snapshot().NightSync; st == nil || st.State != nightSettled {
				t.Fatalf("expected settled state before recheck, got %+v", st)
			}

			room.setGet(tc.getStatus, tc.getErrMsg)
			eng.recheckArchivedRoom()
			snap := eng.Snapshot()
			if snap.CloudStatus != "error" || snap.CloudProblem != tc.wantProblem {
				t.Fatalf("expected cloudStatus=error problem=%s, got status=%s problem=%s", tc.wantProblem, snap.CloudStatus, snap.CloudProblem)
			}
		})
	}
}

func TestShutdownBlocksQueuedDebouncePushAfterGoodbye(t *testing.T) {
	block := make(chan struct{})
	room := &nightRoom{
		blockBoard:  block,
		boardInside: make(chan struct{}, 1),
	}
	srv := httptest.NewServer(room)
	defer srv.Close()
	defer close(block)
	eng := newNightEngine(t, srv.URL)
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}

	// Start an in-flight push that holds e.night.sendMu inside the test server.
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		_ = eng.pushNightBoard(context.Background(), false)
	}()
	select {
	case <-room.boardInside:
	case <-time.After(2 * time.Second):
		t.Fatal("first push never reached test server")
	}

	// Queue a second debounced push that will block waiting for e.night.sendMu.
	eng.scheduleNightPush(1 * time.Millisecond)
	time.Sleep(25 * time.Millisecond)

	// Trigger graceful shutdown while the first push is in flight and the debounced push is waiting on sendMu.
	eng.NotifyShutdownDisconnect()
	<-firstDone
	time.Sleep(50 * time.Millisecond)

	order, _ := room.snapshot()
	if len(order) == 0 || order[len(order)-1] != "bye" {
		t.Fatalf("expected bye to be the final request with no late /night-board after it, got %v", order)
	}
}

func TestRemakeOnlySyncDoesNotSkipFirstRealRoundConfirmationLog(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()

	remake := nightGame("R1", 100, 200, 300, 400, 500)
	remake.MatchOutcome = "remake"
	if _, err := eng.Damage().ApplyMatchIngest(remake); err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := eng.Snapshot().NightSync; st == nil || st.At != "" || st.Rounds != 0 {
		t.Fatalf("remake-only sync must not stamp sentAt: %+v", st)
	}

	// First real round must print the confirmation log once.
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "已显示今晚 1 局的总分") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("first real round after remake-only sync must log confirmation, logs=%+v", eng.Snapshot().Logs)
	}
}

func TestPostGameSkipsRedundantIngestOnArchivedOrLostRoom(t *testing.T) {
	t.Run("archived_423", func(t *testing.T) {
		room := &nightRoom{locked: true}
		srv := httptest.NewServer(room)
		defer srv.Close()
		eng := newNightEngine(t, srv.URL)

		eng.deliverMatchIngest(context.Background(), nightGame("G1", 40000, 22000, 18000, 30000, 12000))
		order, _ := room.snapshot()
		for _, op := range order {
			if op == "ingest" {
				t.Fatalf("must skip redundant /ingest when /night-board returned 423 archived, got %v", order)
			}
		}
		for _, l := range eng.Snapshot().Logs {
			if strings.Contains(l.Message, "这一局的战绩没有推到网页") {
				t.Fatalf("misleading ingest retry log must not appear for archived table: %s", l.Message)
			}
		}
	})

	t.Run("dissolved_404", func(t *testing.T) {
		room := &nightRoom{}
		room.set(http.StatusNotFound, "房间已被解散或不存在。")
		srv := httptest.NewServer(room)
		defer srv.Close()
		eng := newNightEngine(t, srv.URL)

		eng.deliverMatchIngest(context.Background(), nightGame("G1", 40000, 22000, 18000, 30000, 12000))
		order, _ := room.snapshot()
		for _, op := range order {
			if op == "ingest" {
				t.Fatalf("must skip redundant /ingest after 404 room-lost, got %v", order)
			}
		}
		if s := eng.Snapshot(); s.CloudStatus != "error" || s.CloudProblem != roomGone {
			t.Fatalf("expected cloudStatus=error problem=gone, got %s %s", s.CloudStatus, s.CloudProblem)
		}
	})
}

func TestSkipPostGameIngestEvenWhenArchivedSigCachedByUpToDate(t *testing.T) {
	room := &nightRoom{locked: true}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()

	// Settle G1 and record 423 in e.night.view with exact board signature (simulating fanout racing ahead of showTotalsFirst).
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}
	if err := eng.pushNightBoard(ctx, false); nightProblem(err) != nightSettled {
		t.Fatalf("expected initial 423 nightSettled, got %v", err)
	}
	// Second push hits upToDate() cache and returns nil!
	if err := eng.showTotalsFirst(ctx); err != nil {
		t.Fatalf("expected cached upToDate nil from showTotalsFirst, got %v", err)
	}
	// skipPostGameIngest MUST STILL return true despite boardErr == nil!
	if !eng.skipPostGameIngest(nil) {
		t.Fatal("skipPostGameIngest must still skip /ingest when cached night view is nightSettled")
	}
	// Re-delivering the same game must not send /ingest or emit misleading retry error.
	eng.deliverMatchIngestWithForce(ctx, nightGame("G1", 40000, 22000, 18000, 30000, 12000), true)
	order, _ := room.snapshot()
	for _, op := range order {
		if op == "ingest" {
			t.Fatalf("must not send /ingest on archived room even after upToDate cache hit, got %v", order)
		}
	}
}

func TestShutdownBlocksInFlightSetupPushAfterGoodbye(t *testing.T) {
	block := make(chan struct{})
	room := &nightRoom{
		blockSetup:  block,
		setupInside: make(chan struct{}, 1),
	}
	srv := httptest.NewServer(room)
	defer srv.Close()
	defer close(block)
	eng := newNightEngine(t, srv.URL)

	// Start an in-flight setup push holding setup.sendMu inside the test server.
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		eng.pushAssistantSetup(context.Background(), true)
	}()
	select {
	case <-room.setupInside:
	case <-time.After(2 * time.Second):
		t.Fatal("first setup push never reached test server")
	}

	// Queue a debounced setup push behind setup.sendMu.
	eng.scheduleSetupPush(1 * time.Millisecond)
	time.Sleep(25 * time.Millisecond)

	// Trigger graceful shutdown: in-flight setup push is canceled before disconnect:true is sent.
	eng.NotifyShutdownDisconnect()
	<-firstDone
	time.Sleep(50 * time.Millisecond)

	order, _ := room.snapshot()
	if len(order) == 0 || order[len(order)-1] != "bye" {
		t.Fatalf("expected bye to be the final request with no late /assistant-setup after it, got %v", order)
	}
}

func TestUnbindCancelsPendingNightAndSetupPushes(t *testing.T) {
	room := &nightRoom{}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}

	eng.scheduleSetupPush(30 * time.Millisecond)
	eng.scheduleNightPush(30 * time.Millisecond)
	if err := eng.BindRoom(context.Background(), srv.URL, "", "", nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)

	order, _ := room.snapshot()
	for _, op := range order {
		if op == "board" || op == "setup" {
			t.Fatalf("pending timers must be canceled on room unbind, got %v", order)
		}
	}
}

func TestSyncRoomNowAfterReopenResumesLivePushImmediately(t *testing.T) {
	room := &nightRoom{locked: true}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	ctx := context.Background()
	if _, err := eng.Damage().ApplyMatchIngest(nightGame("G1", 40000, 22000, 18000, 30000, 12000)); err != nil {
		t.Fatal(err)
	}

	eng.handleTelemetryPushError(srv.URL, "ABC123", &cloud.HTTPError{StatusCode: http.StatusLocked, Message: "已归档"})
	eng.mu.RLock()
	pausedBefore := eng.telemetryPausedReason != ""
	eng.mu.RUnlock()
	if !pausedBefore {
		t.Fatal("expected telemetry to be paused after 423")
	}

	room.archive(false)
	if err := eng.SyncRoomNow(ctx); err != nil {
		t.Fatalf("SyncRoomNow after reopen failed: %v", err)
	}
	eng.mu.RLock()
	pausedAfter := eng.telemetryPausedReason != ""
	eng.mu.RUnlock()
	if pausedAfter {
		t.Fatal("SyncRoomNow succeeding after reopen must resume live telemetry push immediately")
	}
}

func TestRecheckArchivedRoomAbortsWhenShuttingDown(t *testing.T) {
	room := &nightRoom{locked: true}
	srv := httptest.NewServer(room)
	defer srv.Close()
	eng := newNightEngine(t, srv.URL)
	eng.noteRoomArchived(srv.URL, "ABC123", &cloud.HTTPError{StatusCode: http.StatusLocked, Message: "已归档"})
	eng.Close()
	eng.recheckArchivedRoom()
	room.mu.Lock()
	hits := room.getHits
	room.mu.Unlock()
	if hits != 0 {
		t.Fatalf("recheckArchivedRoom must not hit VerifyRoom after Close(), got %d hits", hits)
	}
}
