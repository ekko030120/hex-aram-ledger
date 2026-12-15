package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
	mu          sync.Mutex
	timer       *time.Timer
	lastSig     string
	lastRoom    string
	lastPushAt  time.Time
	unsupported bool // cloud server predates /assistant-setup (old deployment)
	lastErr     string
	pushedRev   uint64
	lastActive  bool // last successful push carried a real (non-demo, non-placeholder) setup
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

// runDamageFanout reacts to every damage-engine change: redraw the native HUD, wake every local
// UI window and mirror the new setup to the bound cloud room. A slow heartbeat re-pushes the
// setup so web viewers stay in sync even after the cloud server restarts.
func (e *Engine) runDamageFanout() {
	changes := e.damage.Changes()
	heartbeat := time.NewTicker(45 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case _, ok := <-changes:
			if !ok {
				return
			}
			e.syncHUD()
			e.scheduleSetupPush(300 * time.Millisecond)
		case <-heartbeat.C:
			e.scheduleSetupPush(0)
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
			return "当前仅你 1 人，等待车友进房", "单排路人局不会自动入账 · 车友进房后自动同步"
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
		return title + fmt.Sprintf(" · %d 人各自排名", len(names)), strings.Join(names, " / ")
	}
	if ds.GroupsLocked {
		title += " · 已抽签锁定"
	} else if ds.FloorOrdered {
		title += " · 按选人楼层"
	} else {
		title += " · 尚未抽签"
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
	out := cloud.AssistantSetupPayload{
		Active:       !ds.IsDemo && !ds.Placeholder && !ds.ReadOnly && len(ds.Players) > 0 && !isSoloOrEmptyLCU,
		Mode:         string(play),
		ModeLabel:    ModeLabel(play),
		Formula:      ds.ModeFormula,
		GroupsLocked: ds.GroupsLocked,
		FloorOrdered: ds.FloorOrdered,
		RosterSource: ds.RosterSource,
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
	if e.setup.timer != nil {
		e.setup.timer.Stop()
	}
	e.setup.timer = time.AfterFunc(delay, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		e.pushAssistantSetup(ctx, false)
	})
}

// pushAssistantSetup mirrors the current setup to the bound cloud room. It never changes the cloud
// binding status: setup sync is best-effort and must not break damage pushes.
func (e *Engine) pushAssistantSetup(ctx context.Context, force bool) {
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
	e.setup.mu.Unlock()

	setup.SenderName = sender
	setup.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	err := e.cloudClient.PushAssistantSetup(ctx, srv, code, pin, setup)

	e.setup.mu.Lock()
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
	e.setup.unsupported = false
	e.setup.lastErr = ""
	e.setup.lastSig = ""
	e.setup.lastActive = false
	e.setup.mu.Unlock()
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
