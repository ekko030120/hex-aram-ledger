package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/protocol"
)

// uiHub fans out "state changed" signals to every open local UI window (SSE /api/events),
// so a click in one window (or an LCU event) shows up everywhere immediately.
type uiHub struct {
	mu   sync.Mutex
	subs map[chan struct{}]struct{}
}

func (h *uiHub) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = make(map[chan struct{}]struct{})
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *uiHub) broadcast() {
	h.mu.Lock()
	for ch := range h.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *uiHub) count() int {
	h.mu.Lock()
	n := len(h.subs)
	h.mu.Unlock()
	return n
}

// setupSyncState tracks pushes of the assistant's mode / groups to the bound cloud room.
type setupSyncState struct {
	sendMu sync.Mutex // serializes setup pushes with shutdown disconnect so no stale push lands after bye

	mu             sync.Mutex
	timer          *time.Timer
	inFlightCancel context.CancelFunc
	lastSig        string
	lastRoom       string
	lastPushAt     time.Time
	unsupported    bool // cloud server predates /assistant-setup (old deployment)
	lastErr        string
	pushedRev      uint64
	lastActive     bool // last successful push carried a real (non-demo, non-placeholder) setup
	shuttingDown   bool // prevents late background setup pushes after clean shutdown disconnect
}

// SubscribeUI returns a channel signalled whenever damage state or client status changes.
func (e *Engine) SubscribeUI() (<-chan struct{}, func()) {
	return e.ui.subscribe()
}

// HasActiveUI reports whether at least one local UI window currently holds an open /api/events stream.
func (e *Engine) HasActiveUI() bool {
	return e.ui.count() > 0
}

// StatusSeq increases whenever the client status (phase, LCU, live data, logs) changes.
func (e *Engine) StatusSeq() uint64 {
	return atomic.LoadUint64(&e.statusSeq)
}

func (e *Engine) notifyUI() {
	atomic.AddUint64(&e.statusSeq, 1)
	e.ui.broadcast()
}

// Close stops background fanout goroutines and pending setup-push timers cleanly.
func (e *Engine) Close() {
	e.closeOnce.Do(func() {
		if e.fanoutStop != nil {
			close(e.fanoutStop)
		}
		e.setup.mu.Lock()
		e.setup.shuttingDown = true
		if e.setup.timer != nil {
			e.setup.timer.Stop()
			e.setup.timer = nil
		}
		if e.setup.inFlightCancel != nil {
			e.setup.inFlightCancel()
			e.setup.inFlightCancel = nil
		}
		e.setup.mu.Unlock()
		e.crew.mu.Lock()
		e.crew.closed = true
		if e.crew.warmCancel != nil {
			e.crew.warmCancel()
			e.crew.warmCancel = nil
		}
		e.crew.mu.Unlock()
		e.stopNightSync(true)
	})
}

// runDamageFanout reacts to every damage-engine change: redraw the native HUD, wake every local
// UI window and mirror the new setup and tonight's result to the bound cloud room. A slow heartbeat
// re-pushes both so web viewers stay in sync even after the cloud server restarts, and picks the room
// up again when the network was down at startup.
func (e *Engine) runDamageFanout() {
	changes := e.damage.Changes()
	heartbeat := time.NewTicker(45 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-e.fanoutStop:
			return
		case _, ok := <-changes:
			if !ok {
				return
			}
			e.syncHUD()
			e.scheduleSetupPush(300 * time.Millisecond)
			e.scheduleNightPush(600 * time.Millisecond)
		case <-heartbeat.C:
			e.scheduleSetupPush(0)
			e.scheduleNightPush(0)
			go e.retryUnreachableRoom()
			go e.recheckArchivedRoom()
		}
	}
}

// hudSetupLines summarises the current mode and groups for the in-game HUD's waiting screen.
func hudSetupLines(ds damage.StateSnapshot) (string, string) {
	if ds.Placeholder || len(ds.Players) == 0 {
		return "", ""
	}
	if !ds.IsDemo && ds.RosterSource == "lcu" {
		active := 0
		for _, p := range ds.Players {
			if !p.Excluded {
				active++
			}
		}
		if active == 1 {
			return "当前仅你 1 人，等待车友进房", "单排路人局不会自动计入 · 车友进房后自动同步"
		}
	}
	play := playedMode(ds)
	title := "当前模式 " + ModeLabel(play)
	if ds.IsDemo {
		title = "示例数据 · " + ModeLabel(play)
	}
	byID := make(map[string]damage.Player, len(ds.Players))
	for _, p := range ds.Players {
		byID[p.ID] = p
	}
	if play == damage.ModeSolo {
		names := make([]string, 0, len(ds.Players))
		for _, p := range ds.Players {
			if !p.Excluded {
				names = append(names, p.Name)
			}
		}
		if len(names) >= 3 {
			lbl := damage.SoloPayoutShortLabel(ds.LedgerRule.EffectiveSoloMode(len(names)), len(names))
			return title + fmt.Sprintf(" · %d人 %s", len(names), lbl), strings.Join(names, " / ")
		}
		return title + fmt.Sprintf(" · %d 人各自排名", len(names)), strings.Join(names, " / ")
	}
	if ds.GroupsLocked {
		title += " · 已锁定分队"
	} else if ds.FloorOrdered {
		title += " · 按选人楼层"
	} else {
		title += " · 待选队 / 抽签"
	}
	parts := make([]string, 0, len(ds.Groups))
	for _, g := range ds.Groups {
		names := make([]string, 0, len(g.PlayerIDs))
		for _, pid := range g.PlayerIDs {
			if p, ok := byID[pid]; ok && !p.Excluded {
				names = append(names, p.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		label := g.ID
		switch {
		case g.OutsideMain:
			label = "场外"
		case g.ID == "BLUE":
			label = "蓝"
		case g.ID == "RED":
			label = "红"
		}
		seg := label + " " + strings.Join(names, "/")
		if g.Multiplier > 1 {
			seg += fmt.Sprintf("(×%d)", g.Multiplier)
		}
		parts = append(parts, seg)
	}
	return title, strings.Join(parts, " | ")
}

// ModeLabel returns the human label shown for an assistant mode.
func ModeLabel(m damage.Mode) string {
	switch m {
	case damage.Mode22:
		return "2+2"
	case damage.ModeSolo:
		return "各自为战"
	case damage.ModeCustom10:
		return "十人自定义"
	default:
		return "212"
	}
}

// playedMode is the style the counted players actually play: 212 needs five people and 2+2 four,
// fewer play 各自为战 whatever was picked.
func playedMode(ds damage.StateSnapshot) damage.Mode {
	if ds.EffectiveMode != "" {
		return ds.EffectiveMode
	}
	return ds.Mode
}

// BuildAssistantSetup converts the current authoritative damage state into the cloud mirror payload.
// Demo showcase data, the untouched "1号玩家..5号玩家" waiting slots, and a 0- or 1-person LCU solo lobby
// are never mirrored (Active=false), so friends' shared cloud rooms are never overwritten when you sit alone.
func (e *Engine) BuildAssistantSetup() cloud.AssistantSetupPayload {
	ds := e.damage.Snapshot()
	activeCount := 0
	for _, p := range ds.Players {
		if !p.Excluded {
			activeCount++
		}
	}
	isSoloOrEmptyLCU := ds.RosterSource == "lcu" && activeCount < 2
	play := playedMode(ds)
	ruleLabel := ""
	soloPayout := ""
	if play == damage.ModeSolo && activeCount >= 3 {
		eff := ds.LedgerRule.EffectiveSoloMode(activeCount)
		soloPayout = string(eff)
		lbl := damage.SoloPayoutShortLabel(eff, activeCount)
		if activeCount == 3 {
			ruleLabel = "三人场·" + lbl
		} else {
			ruleLabel = lbl
		}
	}
	out := cloud.AssistantSetupPayload{
		Active:       !ds.IsDemo && !ds.Placeholder && !ds.ReadOnly && len(ds.Players) > 0 && !isSoloOrEmptyLCU,
		Mode:         string(play),
		ModeLabel:    ModeLabel(play),
		RuleLabel:    ruleLabel,
		SoloPayout:   soloPayout,
		Formula:      ds.ModeFormula,
		GroupsLocked: ds.GroupsLocked,
		FloorOrdered: ds.FloorOrdered,
		RosterSource: ds.RosterSource,
		AutoScore:    true,
		Rev:          ds.Rev,
		Players:      make([]cloud.AssistantSetupPlayer, 0, len(ds.Players)),
	}
	byID := make(map[string]damage.Player, len(ds.Players))
	for _, p := range ds.Players {
		byID[p.ID] = p
	}
	toSetup := func(p damage.Player) cloud.AssistantSetupPlayer {
		return cloud.AssistantSetupPlayer{
			Name:          p.Name,
			GameName:      p.GameName,
			TagLine:       p.TagLine,
			ProfileIconID: p.ProfileIconID,
			Floor:         p.Floor,
			Multiplier:    1,
			FactorPct:     int(p.Factor),
			IsHost:        p.IsHost,
			Excluded:      p.Excluded,
		}
	}
	placed := make(map[string]bool, len(ds.Players))
	for _, g := range ds.Groups {
		for _, pid := range g.PlayerIDs {
			p, ok := byID[pid]
			if !ok || placed[pid] {
				continue
			}
			placed[pid] = true
			sp := toSetup(p)
			if play != damage.ModeSolo {
				sp.Group = g.ID
				sp.GroupLabel = g.Label
				if g.Multiplier > 1 {
					sp.Multiplier = g.Multiplier
				}
			}
			out.Players = append(out.Players, sp)
		}
	}
	for _, p := range ds.Players {
		if placed[p.ID] {
			continue
		}
		sp := toSetup(p)
		if p.Excluded {
			sp.GroupLabel = "路人（不计）"
		}
		out.Players = append(out.Players, sp)
	}
	for _, h := range ds.Hooks {
		a, okA := byID[h.PlayerAID]
		b, okB := byID[h.PlayerBID]
		if !okA || !okB {
			continue
		}
		out.Hooks = append(out.Hooks, cloud.AssistantSetupHook{
			PlayerA:           a.Name,
			PlayerB:           b.Name,
			RatioA:            h.RatioA,
			RatioB:            h.RatioB,
			RatioLabel:        damage.FormatHookRatio(h.RatioA, h.RatioB),
			UsePersonalFactor: h.UsePersonalFactor,
			SingleRound:       h.SingleRound,
			Active:            h.Active,
		})
	}
	return out
}

func setupSignature(s cloud.AssistantSetupPayload) string {
	s.Rev = 0
	s.UpdatedAt = ""
	s.SenderName = ""
	raw, _ := json.Marshal(s)
	return string(raw)
}

// scheduleSetupPush debounces bursts of clicks into one cloud push.
func (e *Engine) scheduleSetupPush(delay time.Duration) {
	e.setup.mu.Lock()
	defer e.setup.mu.Unlock()
	if e.setup.shuttingDown {
		return
	}
	if e.setup.timer != nil {
		e.setup.timer.Stop()
	}
	e.setup.timer = time.AfterFunc(delay, func() {
		e.setup.mu.Lock()
		shuttingDown := e.setup.shuttingDown
		e.setup.mu.Unlock()
		if shuttingDown {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		e.pushAssistantSetup(ctx, false)
	})
}

// pushAssistantSetup mirrors the current setup to the bound cloud room. It never changes the cloud
// binding status: setup sync is best-effort and must not break damage pushes.
func (e *Engine) pushAssistantSetup(ctx context.Context, force bool) {
	// Cancel any earlier slow setup push immediately before queuing behind sendMu.
	e.setup.mu.Lock()
	if e.setup.shuttingDown {
		e.setup.mu.Unlock()
		return
	}
	if e.setup.inFlightCancel != nil {
		e.setup.inFlightCancel()
	}
	e.setup.mu.Unlock()

	e.setup.sendMu.Lock()
	defer e.setup.sendMu.Unlock()

	if ctx.Err() != nil {
		return
	}
	e.setup.mu.Lock()
	shuttingDown := e.setup.shuttingDown
	e.setup.mu.Unlock()
	if shuttingDown {
		return
	}

	e.mu.RLock()
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	ready := e.cloudStatus == "connected"
	sender := e.localGameName
	e.mu.RUnlock()
	if !ready || !protocol.IsValidRoomCode(code) || e.IsOfflineCheckoutReadOnly() {
		return
	}
	ds := e.damage.Snapshot()
	if ds.ReadOnly {
		return
	}
	activeCount := 0
	for _, p := range ds.Players {
		if !p.Excluded {
			activeCount++
		}
	}
	// Never let a 0- or 1-person LCU solo/empty lobby — OR a stale disk-loaded LCU lobby that has not
	// yet been freshly confirmed by the running client — overwrite or wipe a shared friend cloud room.
	if ds.RosterSource == "lcu" && (activeCount < 2 || e.damage.IsLCURosterUnconfirmed()) {
		return
	}
	setup := e.BuildAssistantSetup()
	if !setup.Active {
		// Never leak demo / placeholder players; just tell the room the previous real setup is gone.
		setup.Players = nil
		setup.Hooks = nil
		setup.Formula = ""
	}
	sig := setupSignature(setup)

	e.setup.mu.Lock()
	if e.setup.shuttingDown {
		e.setup.mu.Unlock()
		return
	}
	if e.setup.unsupported && e.setup.lastRoom == code {
		e.setup.mu.Unlock()
		return
	}
	if !setup.Active && !(e.setup.lastActive && e.setup.lastRoom == code) {
		e.setup.mu.Unlock()
		return
	}
	if !force && sig == e.setup.lastSig && code == e.setup.lastRoom && time.Since(e.setup.lastPushAt) < 40*time.Second {
		e.setup.mu.Unlock()
		return
	}
	pushCtx, pushCancel := context.WithCancel(ctx)
	if e.setup.inFlightCancel != nil {
		e.setup.inFlightCancel()
	}
	e.setup.inFlightCancel = pushCancel
	e.setup.mu.Unlock()
	defer pushCancel()

	setup.SenderName = sender
	setup.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	err := e.cloudClient.PushAssistantSetup(pushCtx, srv, code, pin, setup)
	e.setup.mu.Lock()
	e.setup.inFlightCancel = nil
	e.setup.mu.Unlock()
	if err != nil && pushCtx.Err() != nil && ctx.Err() == nil {
		return // a newer push replaced this one: not a failure
	}

	// Re-verify the bound room did not change (or unbind) while the HTTP call was in flight.
	e.mu.RLock()
	stillSameTarget := e.cloudStatus == "connected" && e.cfg.RoomCode == code && e.cfg.ServerURL == srv
	e.mu.RUnlock()
	if !stillSameTarget {
		return
	}

	e.setup.mu.Lock()
	if e.setup.shuttingDown {
		e.setup.mu.Unlock()
		return
	}
	if err != nil {
		var httpErr *cloud.HTTPError
		firstErr := e.setup.lastErr == ""
		e.setup.lastErr = err.Error()
		if e.setup.lastRoom != code {
			e.setup.lastRoom = code
			e.setup.lastSig = ""
			e.setup.lastActive = false
		}
		if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusMethodNotAllowed) &&
			strings.Contains(httpErr.Message, "未知的房间接口") {
			wasUnsupported := e.setup.unsupported
			e.setup.unsupported = true
			e.setup.lastRoom = code
			e.setup.mu.Unlock()
			if !wasUnsupported {
				e.addLog("warn", "云端网页版本较旧，暂不支持实时同步分组（赛后战绩仍会正常推送）")
			}
			return
		}
		e.setup.mu.Unlock()
		if nightProblem(err) == nightSettled {
			e.noteRoomArchived(srv, code, err)
			return
		}
		if e.noteRoomLost(srv, code, err) {
			return
		}
		if firstErr {
			e.addLog("warn", fmt.Sprintf("同步分组到云端房间失败（稍后自动重试）: %v", err))
		}
		return
	}
	hadErr := e.setup.lastErr != ""
	e.setup.lastErr = ""
	e.setup.unsupported = false
	e.setup.lastSig = sig
	e.setup.lastRoom = code
	e.setup.lastPushAt = time.Now()
	e.setup.pushedRev = setup.Rev
	e.setup.lastActive = setup.Active
	e.setup.mu.Unlock()
	e.noteRoomOpen(srv, code)
	if hadErr {
		e.addLog("ok", "分组已重新同步到云端房间")
	}
	e.notifyUI()
}

type setupSyncView struct {
	lastRoom    string
	pushed      bool
	unsupported bool
	lastErr     string
}

// setupSyncSnapshot reads the setup-sync state WITHOUT touching e.mu (callers may hold e.mu later).
func (e *Engine) setupSyncSnapshot() setupSyncView {
	e.setup.mu.Lock()
	defer e.setup.mu.Unlock()
	return setupSyncView{
		lastRoom:    e.setup.lastRoom,
		pushed:      !e.setup.lastPushAt.IsZero(),
		unsupported: e.setup.unsupported,
		lastErr:     e.setup.lastErr,
	}
}

// setupSyncLabel converts the sync state into a short UI status: synced / unsupported / error / "".
func setupSyncLabel(v setupSyncView, roomCode string, cloudConnected bool) string {
	if !cloudConnected || roomCode == "" || v.lastRoom != roomCode {
		return ""
	}
	switch {
	case v.unsupported:
		return "unsupported"
	case v.lastErr != "":
		return "error"
	case v.pushed:
		return "synced"
	}
	return ""
}

func (e *Engine) resetSetupSyncForRebind() {
	e.setup.mu.Lock()
	if e.setup.timer != nil {
		e.setup.timer.Stop()
		e.setup.timer = nil
	}
	if e.setup.inFlightCancel != nil {
		e.setup.inFlightCancel()
		e.setup.inFlightCancel = nil
	}
	e.setup.unsupported = false
	e.setup.lastErr = ""
	e.setup.lastSig = ""
	e.setup.lastActive = false
	e.setup.mu.Unlock()
	e.stopNightSync(false)
	e.resetNightSync()
}

// notifyAssistantDisconnected tells a previously bound cloud room that this desktop assistant
// unbound from it so web viewers clear the live connected badge right away instead of waiting for TTL.
func (e *Engine) notifyAssistantDisconnected(serverURL, roomCode, pin string) {
	e.notifyAssistantDisconnectedWithTimeout(serverURL, roomCode, pin, 3*time.Second)
}

func (e *Engine) notifyAssistantDisconnectedWithTimeout(serverURL, roomCode, pin string, timeout time.Duration) {
	if !protocol.IsValidRoomCode(roomCode) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = e.cloudClient.PushAssistantSetup(ctx, serverURL, roomCode, pin, cloud.AssistantSetupPayload{
		Active:     false,
		Disconnect: true,
		Mode:       string(damage.ModeSolo),
		Players:    []cloud.AssistantSetupPlayer{},
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	})
}

// NotifyShutdownDisconnect sends whatever the room has not received yet and then says goodbye, so Web
// tabs clear the "桌面助手已连" badge immediately instead of waiting for server TTL. Tonight's result
// stays on the page.
func (e *Engine) NotifyShutdownDisconnect() {
	e.setup.mu.Lock()
	e.setup.shuttingDown = true
	if e.setup.timer != nil {
		e.setup.timer.Stop()
		e.setup.timer = nil
	}
	if e.setup.inFlightCancel != nil {
		e.setup.inFlightCancel()
		e.setup.inFlightCancel = nil
	}
	e.setup.mu.Unlock()
	e.Close()

	e.mu.RLock()
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	connected := e.cloudStatus == "connected" && protocol.IsValidRoomCode(code)
	e.mu.RUnlock()
	if !connected {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	err := e.pushNightBoardForShutdown(ctx)
	cancel()
	if nightProblem(err) == nightFailed && !errors.Is(err, errNoNightBoard) {
		return // the server cannot be reached: do not keep the user waiting for a second timeout
	}
	e.setup.sendMu.Lock()
	e.notifyAssistantDisconnectedWithTimeout(srv, code, pin, 1500*time.Millisecond)
	e.setup.sendMu.Unlock()
}

// annotateIngestWithRoundAndSnapshot stamps grouping, nicknames, personal factors, verdict,
// and the active solo payout rule (when settled in ModeSolo) onto the cloud ingest payload.
func annotateIngestWithRoundAndSnapshot(payload *cloud.MatchIngestPayload, rr *damage.RoundResult, snap damage.StateSnapshot) {
	annotateIngestWithRoundAndRoster(payload, rr, snap.Players)
	if payload == nil || rr == nil || rr.IsRemake {
		return
	}
	if rr.Mode == damage.ModeSolo {
		soloCount := len(rr.SoloRanking)
		if soloCount == 0 {
			for _, g := range rr.Groups {
				soloCount += len(g.Players)
			}
		}
		if soloCount >= 2 {
			payload.AssistantSoloPayout = string(snap.LedgerRule.EffectiveSoloMode(soloCount))
		}
	} else {
		payload.AssistantSoloPayout = ""
	}
}

// annotateIngestWithRound stamps the cloud ingest with the assistant's grouping, nicknames, personal
// factors and verdict for this round, so the web ledger records exactly the same match setup.
func annotateIngestWithRound(payload *cloud.MatchIngestPayload, rr *damage.RoundResult) {
	annotateIngestWithRoundAndRoster(payload, rr, nil)
}

func annotateIngestWithRoundAndRoster(payload *cloud.MatchIngestPayload, rr *damage.RoundResult, roster []damage.Player) {
	if payload == nil || rr == nil || rr.IsRemake {
		return
	}
	rosterByID := make(map[string]damage.Player, len(roster))
	for _, rp := range roster {
		rosterByID[rp.ID] = rp
	}
	type slot struct {
		sp       damage.SettledPlayer
		puuid    string
		gameName string
		tagLine  string
		group    string
		mult     int
	}
	slots := make([]slot, 0, 10)
	addSlot := func(sp damage.SettledPlayer, grp string, mult int) {
		rp := rosterByID[sp.PlayerID]
		pu := lcu.CleanPUUID(sp.PUUID)
		if pu == "" {
			pu = lcu.CleanPUUID(rp.PUUID)
		}
		gn := sp.GameName
		if gn == "" {
			gn = rp.GameName
		}
		tl := strings.TrimSpace(rp.TagLine)
		if tl == "" {
			tl = extractCrewTagLine(gn)
		}
		slots = append(slots, slot{
			sp:       sp,
			puuid:    pu,
			gameName: gn,
			tagLine:  tl,
			group:    grp,
			mult:     mult,
		})
	}
	for _, g := range rr.Groups {
		for _, sp := range g.Players {
			grp := g.ID
			if rr.Mode == damage.ModeSolo {
				grp = ""
			}
			addSlot(sp, grp, g.Multiplier)
		}
	}
	for _, sp := range rr.OutsidePlayers {
		addSlot(sp, "OUT", 1)
	}
	used := make([]bool, len(slots))
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if i := strings.Index(s, "#"); i >= 0 {
			s = s[:i]
		}
		return strings.ToLower(strings.TrimSpace(s))
	}
	slotPUUIDConflicts := func(ipPU string, s slot) bool {
		if ipPU == "" {
			return false
		}
		if s.puuid != "" && s.puuid != ipPU {
			return true
		}
		return false
	}
	slotTagConflicts := func(ipName string, s slot) bool {
		t1 := extractCrewTagLine(ipName)
		if t1 != "" && s.tagLine != "" && !strings.EqualFold(t1, s.tagLine) {
			return true
		}
		return false
	}
	matchedSlot := make([]int, len(payload.Players))
	for i := range matchedSlot {
		matchedSlot[i] = -1
	}

	// Pass 1: exact PUUID matches across ALL payload players take strict priority so a duplicate-name
	// stranger appearing earlier in payload.Players can never steal a settled player's slot.
	for i, ip := range payload.Players {
		ipPU := lcu.CleanPUUID(ip.PUUID)
		if ipPU == "" {
			continue
		}
		for si, s := range slots {
			if !used[si] && (lcu.CleanPUUID(s.sp.PlayerID) == ipPU || (s.puuid != "" && s.puuid == ipPU)) {
				matchedSlot[i] = si
				used[si] = true
				break
			}
		}
	}

	// Pass 2: exact full Riot ID -> norm gameName -> unique champion -> norm display name (PUUID & TagLine strict)
	matchFallback := func(ip cloud.MatchIngestPlayer) int {
		ipPU := lcu.CleanPUUID(ip.PUUID)
		if fid := fullCrewIDKey(ip.SummonerName, ""); fid != "" {
			for si, s := range slots {
				if used[si] || slotPUUIDConflicts(ipPU, s) {
					continue
				}
				if s.tagLine != "" && (fullCrewIDKey(s.gameName, s.tagLine) == fid || fullCrewIDKey(s.sp.Name, s.tagLine) == fid) {
					return si
				}
			}
		}
		if n := norm(ip.SummonerName); n != "" {
			for si, s := range slots {
				if !used[si] && !slotPUUIDConflicts(ipPU, s) && !slotTagConflicts(ip.SummonerName, s) && s.gameName != "" && norm(s.gameName) == n {
					return si
				}
			}
		}
		if ip.ChampionName != "" {
			hit := -1
			for si, s := range slots {
				if !used[si] && !slotPUUIDConflicts(ipPU, s) && s.sp.ChampionName == ip.ChampionName {
					if hit >= 0 {
						hit = -2
						break
					}
					hit = si
				}
			}
			if hit >= 0 {
				return hit
			}
		}
		if n := norm(ip.SummonerName); n != "" {
			for si, s := range slots {
				if !used[si] && !slotPUUIDConflicts(ipPU, s) && !slotTagConflicts(ip.SummonerName, s) && norm(s.sp.Name) == n {
					return si
				}
			}
		}
		return -1
	}
	for i, ip := range payload.Players {
		if matchedSlot[i] >= 0 {
			continue
		}
		if si := matchFallback(ip); si >= 0 {
			matchedSlot[i] = si
			used[si] = true
		}
	}

	for i := range payload.Players {
		ip := &payload.Players[i]
		// Reset prior annotations cleanly in case we re-annotate on RepushLastIngest
		ip.DisplayName = ""
		ip.Group = ""
		ip.GroupMultiplier = 0
		ip.FactorPct = 0
		ip.Excluded = false
		idx := matchedSlot[i]
		if idx < 0 {
			// Present in the game but not counted by the assistant (路人 / excluded)
			ip.Excluded = true
			continue
		}
		s := slots[idx]
		if s.sp.Name != "" && norm(s.sp.Name) != norm(ip.SummonerName) {
			ip.DisplayName = s.sp.Name
		}
		ip.Group = s.group
		if s.mult > 1 {
			ip.GroupMultiplier = s.mult
		}
		ip.FactorPct = int(s.sp.PersonalFactor)
	}
	payload.AssistantMode = string(rr.Mode)
	payload.AssistantModeLabel = ModeLabel(rr.Mode)
	payload.WinnerLabels = append([]string(nil), rr.WinnerLabels...)
}

var cloudAvatarColors = []string{
	"#f59e0b", "#06b6d4", "#10b981", "#ec4899", "#8b5cf6",
	"#f97316", "#3b82f6", "#84cc16", "#ef4444", "#14b8a6",
}

// buildCloudRoomPayload produces a web-schema Room JSON mirroring the desktop assistant's current
// roster, mode, and scoring unit so a 1-click created cloud room opens seamlessly in the browser.
func buildCloudRoomPayload(ds damage.StateSnapshot, roomName, hostName string, now time.Time) (map[string]any, int) {
	nowISO := now.UTC().Format(time.RFC3339)
	roomID := fmt.Sprintf("room_%d_exe", now.UnixMilli())

	name := strings.TrimSpace(roomName)
	if name == "" {
		owner := strings.TrimSpace(hostName)
		if owner == "" {
			owner = "车队"
		}
		name = fmt.Sprintf("%s的海斗桌 (%s)", owner, now.Format("15:04"))
	}
	if rs := []rune(name); len(rs) > 48 {
		name = string(rs[:48])
	}

	play := playedMode(ds)
	rule := ds.NightLedger.Rule

	var realPlayers []damage.Player
	if !ds.IsDemo && !ds.Placeholder {
		for _, p := range ds.Players {
			if p.Excluded || strings.TrimSpace(p.Name) == "" {
				continue
			}
			realPlayers = append(realPlayers, p)
		}
	}

	webMode := "grab_1"
	grab2Variant := "keep3_paired"
	switch play {
	case damage.Mode221, damage.Mode22:
		webMode = "mode_212"
	case damage.ModeCustom10:
		webMode = "custom_10p"
	default:
		soloCount := len(realPlayers)
		if soloCount < 2 {
			soloCount = 5
		}
		switch rule.EffectiveSoloMode(soloCount) {
		case damage.SoloPayoutHeadTail:
			webMode = "grab_2"
			grab2Variant = "head_tail"
		case damage.SoloPayoutWinnerTakesAll:
			webMode = "grab_2"
			grab2Variant = "winner_takes_all"
		case damage.SoloPayoutKeepMid:
			webMode = "grab_2"
			grab2Variant = "keep3_paired"
		default:
			webMode = "grab_1"
		}
	}

	unit := strings.TrimSpace(rule.Unit)
	if unit == "" {
		unit = "分"
	}
	stakeHundredths := rule.MainStake
	if stakeHundredths <= 0 {
		stakeHundredths = 100
	}

	var unitPreset map[string]any
	perMemberCents := stakeHundredths
	switch unit {
	case "鸡", "羊", "牛":
		unitPreset = map[string]any{
			"id":           "friends_dec",
			"name":         "亲友十进制 (10 / 100 / 1000)",
			"description":  "熟人开黑常用：1鸡=10、1羊=100、1牛=1,000",
			"baseUnitName": "积分",
			"units": []map[string]any{
				{"id": "cow", "name": "牛", "emoji": "🐂", "valueCents": 100000},
				{"id": "sheep", "name": "羊", "emoji": "🐑", "valueCents": 10000},
				{"id": "chicken", "name": "鸡", "emoji": "🐔", "valueCents": 1000},
			},
		}
		unitCents := 1000
		if unit == "羊" {
			unitCents = 10000
		} else if unit == "牛" {
			unitCents = 100000
		}
		perMemberCents = (stakeHundredths * unitCents) / 100
	default:
		unitPreset = map[string]any{
			"id":           "custom",
			"name":         fmt.Sprintf("桌面助手 (%s)", unit),
			"description":  fmt.Sprintf("与桌面助手同口径：1%s = 1", unit),
			"baseUnitName": unit,
			"units": []map[string]any{
				{"id": "unit_main", "name": unit, "emoji": "⭐", "valueCents": 100},
			},
		}
	}
	if perMemberCents < 1 {
		perMemberCents = 100
	}
	baseStakeCents := perMemberCents
	if webMode == "mode_212" {
		// In web 212 mode, baseStakeCents is per team (= 2x per member of a duo, 1x for the 3F solo).
		baseStakeCents = perMemberCents * 2
	}

	if len(realPlayers) >= 2 && ds.FloorOrdered {
		sort.SliceStable(realPlayers, func(i, j int) bool {
			fi, fj := realPlayers[i].Floor, realPlayers[j].Floor
			if fi <= 0 {
				fi = 99
			}
			if fj <= 0 {
				fj = 99
			}
			return fi < fj
		})
	} else if len(realPlayers) >= 2 && ds.GroupsLocked && len(ds.Groups) > 0 {
		// Order initial cloud room seats following host's locked groups (A->B->C, A->B->OUT, BLUE->RED)
		// so web 212 / 2+2 / custom10 seats immediately match the host's manual teams.
		groupRank := func(gid string) int {
			switch strings.ToUpper(strings.TrimSpace(gid)) {
			case "A", "BLUE":
				return 0
			case "B", "RED":
				return 1
			case "C":
				return 2
			case "OUT":
				return 3
			default:
				return 10
			}
		}
		orderedGroups := append([]damage.Group(nil), ds.Groups...)
		sort.SliceStable(orderedGroups, func(i, j int) bool {
			return groupRank(orderedGroups[i].ID) < groupRank(orderedGroups[j].ID)
		})
		seatRank := make(map[string]int, len(realPlayers))
		nextRank := 0
		for _, g := range orderedGroups {
			for _, pid := range g.PlayerIDs {
				if _, seen := seatRank[pid]; !seen {
					seatRank[pid] = nextRank
					nextRank++
				}
			}
		}
		sort.SliceStable(realPlayers, func(i, j int) bool {
			ri, oki := seatRank[realPlayers[i].ID]
			rj, okj := seatRank[realPlayers[j].ID]
			if !oki {
				ri = nextRank
			}
			if !okj {
				rj = nextRank
			}
			return ri < rj
		})
	}
	if len(realPlayers) > 10 {
		realPlayers = realPlayers[:10]
	}

	groupByPlayerID := make(map[string]string, len(ds.Players))
	for _, g := range ds.Groups {
		for _, pid := range g.PlayerIDs {
			groupByPlayerID[pid] = strings.ToUpper(strings.TrimSpace(g.ID))
		}
	}
	players := make([]map[string]any, 0, 5)
	usedNames := make(map[string]bool)
	for i, p := range realPlayers {
		pn := strings.TrimSpace(p.Name)
		if rs := []rune(pn); len(rs) > 24 {
			pn = string(rs[:24])
		}
		key := strings.ToLower(pn)
		if pn == "" || usedNames[key] {
			continue
		}
		usedNames[key] = true
		mult := 1.0
		if p.Factor > 0 {
			mult = float64(p.Factor) / 100.0
			if mult < 0.5 {
				mult = 0.5
			} else if mult > 5.0 {
				mult = 5.0
			}
		}
		seat := len(players) + 1
		entry := map[string]any{
			"id":                 fmt.Sprintf("%s_p%d", roomID, seat),
			"name":               pn,
			"seat":               seat,
			"role":               "player",
			"active":             true,
			"avatarColor":        cloudAvatarColors[i%len(cloudAvatarColors)],
			"handicapMultiplier": mult,
			"handicapBonus":      0,
		}
		if webMode == "custom_10p" {
			switch groupByPlayerID[p.ID] {
			case "BLUE":
				entry["team10p"] = "blue"
			case "RED":
				entry["team10p"] = "red"
			default:
				if i < 5 {
					entry["team10p"] = "blue"
				} else {
					entry["team10p"] = "red"
				}
			}
		}
		players = append(players, entry)
	}
	// Pad fresh/solo rooms with standard placeholder seats so the web table auto-renames when the squad joins.
	defaults := []string{"1楼·大飞", "2楼·小虎", "3楼·阿水", "4楼·左手", "5楼·小天"}
	if len(players) < 2 {
		for _, dn := range defaults {
			if len(players) >= 5 {
				break
			}
			if usedNames[strings.ToLower(dn)] {
				continue
			}
			usedNames[strings.ToLower(dn)] = true
			seat := len(players) + 1
			players = append(players, map[string]any{
				"id":                 fmt.Sprintf("%s_p%d", roomID, seat),
				"name":               dn,
				"seat":               seat,
				"role":               "player",
				"active":             true,
				"avatarColor":        cloudAvatarColors[(seat-1)%len(cloudAvatarColors)],
				"handicapMultiplier": 1,
				"handicapBonus":      0,
			})
		}
	}

	maxSeats := 5
	if webMode == "custom_10p" || len(players) > 5 {
		maxSeats = 10
	}

	halfStake := baseStakeCents / 2
	if halfStake < 1 {
		halfStake = 1
	}
	diffRate := baseStakeCents / 10
	if diffRate < 1 {
		diffRate = 1
	}

	defaultRules := map[string]any{
		"main": map[string]any{
			"mode":                webMode,
			"baseStakeCents":      baseStakeCents,
			"grab1PayoutStyle":    "per_winner",
			"grab1TiePolicy":      "void",
			"grab2Variant":        grab2Variant,
			"ladderWeights":       []int{2, 1, 0, -1, -2},
			"mode212VoidOnTie":    true,
			"custom10pVariant":    "team_5v5_damage",
			"custom10pWinnerSide": "blue",
			"princeDoubleStake":   false,
			"voteUndercoverMode":  false,
			"undercoverCaught":    true,
		},
		"metric": map[string]any{
			"metricType":         "damage",
			"rankDirection":      "higher_wins",
			"applyHandicap":      true,
			"killPenaltyPerKill": 0,
		},
		"winLoss": map[string]any{
			"enabled":        false,
			"lossMultiplier": 2,
			"lossExtraGrab":  false,
		},
		"damageGapCrit": map[string]any{
			"enabled":            false,
			"minDamageThreshold": 10000,
			"halfOfFirstEnabled": true,
			"ratioThreshold":     0.5,
			"multiplier":         2,
		},
		"pentakill": map[string]any{
			"bountyPerTeammateCents": 0,
			"exemptFromBottom":       false,
			"doubleMainStake":        false,
		},
		"niuniu": map[string]any{
			"enabled":          false,
			"baseStakeCents":   halfStake,
			"digitMode":        "best_5",
			"shortDigitPolicy": "pad_zero",
			"zeroMode":         "poker_ten",
			"tieBreaker":       "max_digit",
			"topology":         "round_robin",
			"multipliers": map[string]int{
				"no_niu": 1, "niu_1": 1, "niu_2": 1, "niu_3": 1, "niu_4": 1,
				"niu_5": 1, "niu_6": 1, "niu_7": 2, "niu_8": 2, "niu_9": 3,
				"niu_niu": 4, "straight_niu": 5, "full_house_niu": 6, "bomb_niu": 7,
				"five_small_niu": 8, "five_small_bomb": 15, "five_of_a_kind": 20,
			},
		},
		"jinhua": map[string]any{
			"enabled":        false,
			"baseStakeCents": halfStake,
			"zeroMode":       "poker_ten",
			"topology":       "round_robin",
			"multipliers": map[string]int{
				"high_card": 1, "pair": 2, "straight": 3, "leopard": 5,
			},
		},
		"damageDiff": map[string]any{
			"enabled":          false,
			"stepDamage":       1000,
			"ratePerStepCents": diffRate,
			"capCents":         baseStakeCents * 5,
			"mode":             "last_vs_first",
		},
	}

	room := map[string]any{
		"id":                 roomID,
		"name":               name,
		"createdAt":          nowISO,
		"updatedAt":          nowISO,
		"unitPreset":         unitPreset,
		"defaultRules":       defaultRules,
		"players":            players,
		"persistentHooks":    []any{},
		"rounds":             []any{},
		"settlementPayments": []any{},
		// The web shows our totals from the start, also while the roster is still unknown.
		"scoreSource": "desktop",
	}
	return room, maxSeats
}

// CreateAndBindCloudRoom creates a new private cloud table matching the assistant's current roster,
// mode, and unit, then binds the assistant directly to it so friends can view/share right away.
func (e *Engine) CreateAndBindCloudRoom(ctx context.Context, serverURL, roomName, pin string) (*cloud.CreateRoomResponse, error) {
	if e.IsOfflineCheckoutReadOnly() {
		return nil, fmt.Errorf("当前为离线清分只读视图，请先退出离线清分后再开云端房")
	}
	e.mu.RLock()
	srv := strings.TrimSpace(serverURL)
	if srv == "" {
		srv = e.cfg.ServerURL
	}
	hostName := strings.TrimSpace(e.localGameName)
	targetAccountID := e.activeAccountID
	e.mu.RUnlock()

	srv = protocol.NormalizeServerURL(srv)
	if targetAccountID == "" {
		targetAccountID = ManualAccountID
	}
	ds := e.damage.Snapshot()
	roomObj, maxSeats := buildCloudRoomPayload(ds, roomName, hostName, time.Now())

	body := map[string]any{
		"room":       roomObj,
		"visibility": "private",
		"maxSeats":   maxSeats,
	}
	if hostName != "" {
		body["hostNickname"] = hostName
	}
	trimmedPin := strings.TrimSpace(pin)
	if trimmedPin != "" {
		body["pin"] = trimmedPin
	}

	created, err := e.cloudClient.CreateRoom(ctx, srv, body)
	if err != nil {
		e.addLog("error", fmt.Sprintf("一键开云端房失败: %v", err))
		return nil, err
	}

	e.mu.Lock()
	prevSrv := e.cfg.ServerURL
	prevCode := e.cfg.RoomCode
	prevPin := e.cfg.Pin
	prevConnected := e.cloudStatus == "connected" && protocol.IsValidRoomCode(prevCode)
	var cancelPrevChamp context.CancelFunc
	stillSame := e.activeAccountID == targetAccountID || (e.activeAccountID == "" && targetAccountID == ManualAccountID)
	if stillSame {
		if prevCode != "" && prevCode != created.RoomCode {
			e.cloudTelemetryActive = false
			e.liveTelemetrySeq++
			cancelPrevChamp = e.cancelChampPush
			e.cancelChampPush = nil
		}
		e.cfg.ServerURL = srv
		e.cfg.RoomCode = created.RoomCode
		e.cfg.Pin = trimmedPin
		e.cloudStatus = "connected"
		e.cloudError = ""
		e.cloudProblem = ""
		e.telemetryPausedReason = ""
		e.roomName = created.Room.Name
		e.hasPin = created.HasPin || trimmedPin != ""
		if targetAccountID == ManualAccountID {
			e.pendingSessionBind = &AccountCloudBinding{
				ServerURL: srv,
				RoomCode:  created.RoomCode,
				Pin:       trimmedPin,
				Force:     false,
			}
		} else {
			e.pendingSessionBind = nil
		}
		e.saveConfigLocked()
	}
	e.mu.Unlock()

	if cancelPrevChamp != nil {
		cancelPrevChamp()
	}
	if stillSame && prevConnected && prevCode != created.RoomCode {
		e.resetSetupSyncForRebind()
		go e.notifyAssistantDisconnected(prevSrv, prevCode, prevPin)
	}

	e.saveAccountCloudBinding(targetAccountID, AccountCloudBinding{
		ServerURL: srv,
		RoomCode:  created.RoomCode,
		Pin:       trimmedPin,
	})
	if stillSame {
		e.addLog("ok", fmt.Sprintf("已一键创建并绑定云端房间 %s「%s」(%s)", created.RoomCode, created.Room.Name, srv))
		e.syncHUD()
		e.startRoomSync(srv, created.RoomCode, "")
	}
	return created, nil
}
