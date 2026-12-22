package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/protocol"
)

// Why the web page does not show the latest result. An empty string means it does.
const (
	nightUnsupported = "unsupported" // the deployed web version predates /night-board
	nightOtherPC     = "other_pc"    // another computer keeps score for this room
	nightSettled     = "settled"     // the table was settled and archived on the web
	nightFailed      = "error"       // network or server trouble, repeated automatically
)

// tableArchived is the status the server gives a table that was settled and archived on the web.
const tableArchived = "settled"

// errNoNightBoard means there is nothing to show yet: no games tonight, demo data or a read-only view.
var errNoNightBoard = errors.New("今晚还没有可以同步的对局")

// NightSyncStatus tells the user what friends see on the web page right now.
type NightSyncStatus struct {
	State  string `json:"state"`            // synced / unsupported / other_pc / settled / error
	Rounds int    `json:"rounds"`           // games the page shows
	At     string `json:"at,omitempty"`     // 21:35, the last time the page was updated
	Detail string `json:"detail,omitempty"` // the server's answer when something is wrong
}

// nightSyncView describes one room. It is reset as a whole when the room changes.
type nightSyncView struct {
	server, room string
	triedSig     string // the result sent last, accepted or not
	triedAt      time.Time
	sentAt       time.Time
	sentRounds   int
	problem      string
	detail       string
}

// nightSyncState tracks pushes of tonight's finished result to the bound cloud room.
type nightSyncState struct {
	sendMu sync.Mutex // one push at a time, so an older result never lands after a newer one

	mu           sync.Mutex
	view         nightSyncView
	timer        *time.Timer
	cancel       context.CancelFunc // the push that is on its way
	shuttingDown bool
}

// upToDate reports whether sending this result now would be pointless.
func (v nightSyncView) upToDate(sig string, now time.Time) bool {
	age := now.Sub(v.triedAt)
	switch v.problem {
	case "":
		// Repeating it now and then shows the room that this computer is still the one keeping score.
		return sig == v.triedSig && age < 5*time.Minute
	case nightUnsupported:
		return age < 10*time.Minute
	case nightOtherPC:
		return sig == v.triedSig && age < 3*time.Minute
	case nightSettled:
		// recheckArchivedRoom notices when the table is reopened.
		return sig == v.triedSig && age < 10*time.Minute
	}
	return false
}

func (v nightSyncView) statusFor(server, room string, connected bool) *NightSyncStatus {
	if !connected || room == "" || v.room != room || v.server != server || v.triedAt.IsZero() {
		return nil
	}
	st := &NightSyncStatus{State: "synced", Rounds: v.sentRounds, Detail: v.detail}
	if v.problem != "" {
		st.State = v.problem
	}
	if !v.sentAt.IsZero() {
		st.At = v.sentAt.Format("15:04")
	}
	return st
}

// nightSyncSnapshot reads the state WITHOUT touching e.mu (callers may hold e.mu later).
func (e *Engine) nightSyncSnapshot() nightSyncView {
	e.night.mu.Lock()
	defer e.night.mu.Unlock()
	return e.night.view
}

// startRoomSync mirrors everything to a room that was just bound or verified again.
func (e *Engine) startRoomSync(srv, code, tableStatus string) {
	e.resetSetupSyncForRebind()
	if tableStatus == tableArchived {
		e.noteRoomArchived(srv, code, &cloud.HTTPError{StatusCode: http.StatusLocked, Message: "本桌已清分归档"})
	}
	e.scheduleSetupPush(0)
	e.scheduleNightPush(0)
}

func (e *Engine) resetNightSync() {
	e.night.mu.Lock()
	e.night.view = nightSyncView{}
	e.night.mu.Unlock()
}

// scheduleNightPush turns a burst of clicks into one push.
func (e *Engine) scheduleNightPush(delay time.Duration) {
	e.night.mu.Lock()
	defer e.night.mu.Unlock()
	if e.night.shuttingDown {
		return
	}
	if e.night.timer != nil {
		e.night.timer.Stop()
	}
	e.night.timer = time.AfterFunc(delay, func() {
		e.night.mu.Lock()
		shuttingDown := e.night.shuttingDown
		e.night.mu.Unlock()
		if shuttingDown {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = e.pushNightBoard(ctx, false)
	})
}

// stopNightSync ends pending and running pushes. With final set, no timer starts another one.
func (e *Engine) stopNightSync(final bool) {
	e.night.mu.Lock()
	defer e.night.mu.Unlock()
	if final {
		e.night.shuttingDown = true
	}
	if e.night.timer != nil {
		e.night.timer.Stop()
		e.night.timer = nil
	}
	if e.night.cancel != nil {
		e.night.cancel()
	}
}

// pushNightBoard sends tonight's result to the bound room unless the room already has it. The page
// then shows totals, clearance and every game without anyone filling in a game there.
//
// After a night is archived nothing is sent, so friends keep seeing it until the next game. takeOver
// makes this computer the one that keeps score when another computer did so far.
func (e *Engine) pushNightBoard(ctx context.Context, takeOver bool) error {
	return e.pushNightBoardInternal(ctx, takeOver, false)
}

func (e *Engine) pushNightBoardForShutdown(ctx context.Context) error {
	return e.pushNightBoardInternal(ctx, false, true)
}

func (e *Engine) pushNightBoardInternal(ctx context.Context, takeOver, finalFlush bool) error {
	e.night.sendMu.Lock()
	defer e.night.sendMu.Unlock()

	if !finalFlush {
		e.night.mu.Lock()
		shuttingDown := e.night.shuttingDown
		e.night.mu.Unlock()
		if shuttingDown {
			return context.Canceled
		}
	}

	e.mu.RLock()
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	ready := e.cloudStatus == "connected"
	sender := e.localGameName
	e.mu.RUnlock()
	if !ready || !protocol.IsValidRoomCode(code) || e.IsOfflineCheckoutReadOnly() {
		return errNoNightBoard
	}
	board, ok, emptied := e.damage.NightBoard()
	if !ok && !emptied {
		return errNoNightBoard
	}
	raw, err := json.Marshal(board)
	if err != nil {
		return err
	}
	sig := string(raw)

	pushCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.night.mu.Lock()
	if !finalFlush && e.night.shuttingDown {
		e.night.mu.Unlock()
		return context.Canceled
	}
	if e.night.view.server != srv || e.night.view.room != code {
		e.night.view = nightSyncView{server: srv, room: code}
	}
	prev := e.night.view
	if !takeOver && prev.upToDate(sig, time.Now()) {
		e.night.mu.Unlock()
		return nil
	}
	e.night.cancel = cancel
	e.night.mu.Unlock()

	board.Source = e.nightSourceID()
	board.SenderName = sender
	board.TakeOver = takeOver
	err = e.cloudClient.PushNightBoard(pushCtx, srv, code, pin, board)

	// The room may have been changed while the request was on its way.
	e.mu.RLock()
	sameRoom := e.cloudStatus == "connected" && e.cfg.RoomCode == code && e.cfg.ServerURL == srv
	e.mu.RUnlock()

	e.night.mu.Lock()
	e.night.cancel = nil
	quiet := e.night.shuttingDown || !sameRoom
	resumed := false
	if sameRoom {
		next := nightSyncView{
			server: srv, room: code, triedSig: sig, triedAt: time.Now(),
			sentAt: prev.sentAt, sentRounds: prev.sentRounds,
			problem: nightProblem(err),
		}
		if err == nil {
			if board.Rounds > 0 {
				next.sentAt = next.triedAt
			} else {
				next.sentAt = time.Time{}
			}
			next.sentRounds = board.Rounds
			resumed = prev.problem == nightSettled
		} else {
			next.detail = err.Error()
		}
		e.night.view = next
	}
	e.night.mu.Unlock()
	if resumed {
		e.resumeLivePush()
	}
	if quiet || e.noteRoomLost(srv, code, err) {
		return err
	}
	e.logNightSync(prev, board.Rounds, code, err)
	e.notifyUI()
	return err
}

// showTotalsFirst sends tonight's result before a single game goes out: a page that already shows the
// game does not ask anyone to fill it in.
func (e *Engine) showTotalsFirst(ctx context.Context) error {
	bCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	return e.pushNightBoard(bCtx, false)
}

// skipPostGameIngest reports whether sending /ingest after showTotalsFirst would only repeat a
// known refusal (the table is archived on the web, or it was dissolved / its PIN changed).
func (e *Engine) skipPostGameIngest(boardErr error) bool {
	if nightProblem(boardErr) == nightSettled {
		return true
	}
	e.mu.RLock()
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	errored := e.cloudStatus == "error"
	e.mu.RUnlock()
	if errored {
		return true
	}
	// Even when showTotalsFirst returned nil via upToDate() cache hit (e.g. a concurrent debounce push
	// just recorded 423 for the exact same board), the archived state must still suppress /ingest.
	view := e.nightSyncSnapshot()
	return view.server == srv && view.room == code && view.problem == nightSettled
}

func (e *Engine) isNightShuttingDown() bool {
	e.night.mu.Lock()
	defer e.night.mu.Unlock()
	return e.night.shuttingDown
}

// noteRoomArchived remembers that the table is archived on the web, so the user hears about it before
// tonight's first game and not after it.
func (e *Engine) noteRoomArchived(srv, code string, err error) {
	e.mu.RLock()
	bound := e.cfg.ServerURL == srv && e.cfg.RoomCode == code
	e.mu.RUnlock()
	if !bound {
		return // a late answer from a room this computer has left
	}
	e.night.mu.Lock()
	prev := e.night.view
	if prev.server != srv || prev.room != code {
		prev = nightSyncView{server: srv, room: code}
	}
	next := prev
	next.problem = nightSettled
	next.detail = err.Error()
	next.triedAt = time.Now()
	e.night.view = next
	quiet := e.night.shuttingDown
	e.night.mu.Unlock()
	if !quiet {
		e.logNightSync(prev, 0, code, err)
		e.notifyUI()
	}
}

// noteRoomOpen sends tonight's result at once when an archived table takes updates again.
func (e *Engine) noteRoomOpen(srv, code string) {
	e.night.mu.Lock()
	reopened := e.night.view.problem == nightSettled && e.night.view.server == srv && e.night.view.room == code
	if reopened {
		e.night.view.problem = ""
		e.night.view.detail = ""
		e.night.view.triedSig = ""
	}
	e.night.mu.Unlock()
	if reopened {
		e.resumeLivePush()
		e.addLog("ok", "网页上这一桌已重新开启，今晚的结果会继续自动更新")
		e.scheduleNightPush(0)
	}
}

// recheckArchivedRoom asks whether an archived table was reopened on the web, also while this computer
// has nothing to send yet.
func (e *Engine) recheckArchivedRoom() {
	if e.isNightShuttingDown() {
		return
	}
	view := e.nightSyncSnapshot()
	if view.problem != nightSettled {
		e.resumeLivePush()
		return
	}
	e.mu.RLock()
	bound := e.cloudStatus == "connected" && e.cfg.ServerURL == view.server && e.cfg.RoomCode == view.room
	pin := e.cfg.Pin
	e.mu.RUnlock()
	if !bound || e.isNightShuttingDown() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	room, err := e.cloudClient.VerifyRoom(ctx, view.server, view.room, pin)
	if err != nil {
		e.noteRoomLost(view.server, view.room, err)
		return
	}
	if room.Status != tableArchived {
		e.noteRoomOpen(view.server, view.room)
	}
}

func nightProblem(err error) string {
	if err == nil {
		return ""
	}
	var httpErr *cloud.HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusNotFound, http.StatusMethodNotAllowed:
			if strings.Contains(httpErr.Message, "未知的房间接口") {
				return nightUnsupported
			}
		case http.StatusConflict:
			return nightOtherPC
		case http.StatusLocked:
			return nightSettled
		}
	}
	return nightFailed
}

// logNightSync writes a log line only when the situation changes, not with every game.
func (e *Engine) logNightSync(prev nightSyncView, rounds int, code string, err error) {
	problem := nightProblem(err)
	if problem == prev.problem && !(problem == "" && prev.sentAt.IsZero()) {
		return
	}
	switch problem {
	case "":
		if rounds > 0 {
			e.addLog("ok", fmt.Sprintf("网页房间 %s 已显示今晚 %d 局的总分，朋友打开链接就能看", code, rounds))
		}
	case nightUnsupported:
		e.addLog("warn", "云端网页版本较旧，还不能直接显示今晚总分；网页更新后会自动同步，现在仍可在网页逐局填入")
	case nightOtherPC:
		e.addLog("info", fmt.Sprintf("房间 %s 正由另一台电脑算分，本机的结果没有上传；要以本机为准，请点「重新同步到网页」", code))
	case nightSettled:
		e.addLog("warn", "网页上这一桌已归档，新打的局不会显示；到网页「结算」点「重新开启算分」后会自动补上")
	default:
		e.addLog("warn", fmt.Sprintf("今晚的结果暂时没有同步到网页，会自动重试: %v", err))
	}
}

// nightSourceID returns this installation's random id, creating it the first time.
func (e *Engine) nightSourceID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.NightSource == "" {
		buf := make([]byte, 8)
		if _, err := rand.Read(buf); err != nil {
			return "local"
		}
		e.cfg.NightSource = hex.EncodeToString(buf)
		e.saveConfigLocked()
	}
	return e.cfg.NightSource
}

// SyncRoomNow is the 「重新同步到网页」 button: the room shows this computer's result from now on. The
// last game is sent again as well, for web versions that only know single games.
func (e *Engine) SyncRoomNow(ctx context.Context) error {
	if e.IsOfflineCheckoutReadOnly() {
		return errors.New("当前处于「离线清分」只读模式，不能同步到网页房间")
	}
	e.mu.RLock()
	bound := e.cloudStatus == "connected" && protocol.IsValidRoomCode(e.cfg.RoomCode)
	e.mu.RUnlock()
	if !bound {
		return errors.New("请先绑定网页房间，再同步")
	}
	bCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	boardErr := e.pushNightBoard(bCtx, true)
	cancel()
	if boardErr != nil {
		if nightProblem(boardErr) == nightUnsupported {
			return e.RepushLastIngest(ctx)
		}
		return boardErr
	}
	e.mu.RLock()
	last := e.lastIngest
	e.mu.RUnlock()
	if last != nil && e.damage.RoundByGameID(last.GameID) != nil {
		_ = e.RepushLastIngest(ctx)
	}
	return nil
}

// Why the bound room cannot be used. The window gives different advice for each.
const (
	roomUnreachable = "unreachable" // network down or server busy: checked again automatically
	roomGone        = "gone"        // expired or dissolved: a new room is needed
	roomRefused     = "refused"     // wrong PIN
)

func roomProblem(err error) string {
	var httpErr *cloud.HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusForbidden:
			return roomRefused
		case http.StatusNotFound:
			// A proxy's own 404 page, shown while the server restarts, says nothing about the room.
			if strings.Contains(httpErr.Message, "房间") {
				return roomGone
			}
		}
	}
	return roomUnreachable
}

// setRoomErrorLocked stops the mirroring to the bound room. The caller holds e.mu.
func (e *Engine) setRoomErrorLocked(err error) {
	e.cloudStatus = "error"
	e.cloudError = err.Error()
	e.cloudProblem = roomProblem(err)
	e.telemetryPausedReason = err.Error()
}

// noteRoomLost tells the user that the room was dissolved or got another PIN while it was in use.
func (e *Engine) noteRoomLost(srv, code string, err error) bool {
	if nightProblem(err) != nightFailed || roomProblem(err) == roomUnreachable {
		return false
	}
	e.mu.Lock()
	lost := e.cloudStatus == "connected" && e.cfg.ServerURL == srv && e.cfg.RoomCode == code
	if lost {
		e.setRoomErrorLocked(err)
	}
	e.mu.Unlock()
	if lost {
		e.addLog("error", fmt.Sprintf("云端房间 %s 已经用不了: %v", code, err))
		e.syncHUD()
	}
	return true
}

// retryUnreachableRoom checks the bound room again after a network failure. Without it, starting the
// assistant before the network is up would leave friends without any update for the whole night.
func (e *Engine) retryUnreachableRoom() {
	if e.isNightShuttingDown() {
		return
	}
	e.mu.RLock()
	account := e.activeAccountID
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	retry := e.cloudStatus == "error" && e.cloudProblem == roomUnreachable
	e.mu.RUnlock()
	if retry && protocol.IsValidRoomCode(code) && !e.isNightShuttingDown() {
		e.verifyBoundRoom(account, srv, code, pin, true)
	}
}
