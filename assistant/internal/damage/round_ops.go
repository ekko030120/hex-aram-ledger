package damage

import (
	"fmt"
	"strings"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

// KnownCrewEntry records a player explicitly observed in a multiplayer lobby or manually confirmed as crew.
type KnownCrewEntry struct {
	PUUID       string `json:"puuid,omitempty"`
	Name        string `json:"name,omitempty"`
	ConfirmedAt string `json:"confirmedAt,omitempty"`
	Source      string `json:"source,omitempty"` // lobby, manual, restored, confirm_banner
}

// OvernightLedgerInfo describes a persisted ledger carried over from a previous calendar day.
type OvernightLedgerInfo struct {
	SessionDate string `json:"sessionDate"`
	DateLabel   string `json:"dateLabel"`
	RoundCount  int    `json:"roundCount"`
	LastTime    string `json:"lastTime,omitempty"`
}

// TableSwitchInfo alerts the user when a live multiplayer lobby switches to a different crew
// (or resumes after a long break) on the same day while an earlier table is still open in tonight's ledger.
type TableSwitchInfo struct {
	PrevRounds    int      `json:"prevRounds"`
	PrevTimeRange string   `json:"prevTimeRange,omitempty"`
	PrevCrew      []string `json:"prevCrew,omitempty"`
	CurrCrew      []string `json:"currCrew,omitempty"`
	Reason        string   `json:"reason"`
	Signature     string   `json:"signature"`
}

// IngestOptions customizes how a post-game or historical match ingest is settled.
type IngestOptions struct {
	// Historical marks a manually imported/pulled past match: never mutates Tab 0 live lobby
	// and never runs Pass 4 index fallback against the current live lobby.
	Historical bool
	// KeepLiveRoster explicitly keeps Tab 0 e.players / e.groups untouched.
	KeepLiveRoster bool
	// PlayedAtMs optionally records the match's real Unix millisecond creation time (from LCU history).
	PlayedAtMs int64
	// CrewPUUIDs / CrewNames optionally specify confirmed crew members (from L1-L4 detection).
	// When >= 2 players in the ingest match this set, all other teammates are placed into ExcludedPlayers.
	CrewPUUIDs map[string]bool
	CrewNames  map[string]bool
	// Optional crew classification badge stored on the settled RoundResult.
	CrewSummary string
	CrewSource  string
	// ModeOverride optionally overrides the settlement mode for this round only.
	ModeOverride Mode
	// UseLiveGroupsIfMatching honors Tab 0's locked/manual teams when pulling the just-finished match
	// whose active players match Tab 0, even while keeping Tab 0 untouched (KeepLiveRoster=true).
	UseLiveGroupsIfMatching bool
	// PreserveLiveSetup protects Tab 0's live floors and locked groups when a delayed match settles
	// after Tab 0 has already moved on to a newer ChampSelect / InProgress match.
	PreserveLiveSetup bool
}

func (e *Engine) now() time.Time {
	if e.nowFn != nil {
		return e.nowFn()
	}
	return time.Now()
}

// SetNowFunc overrides the clock for deterministic overnight-ledger unit tests.
func (e *Engine) SetNowFunc(fn func() time.Time) {
	e.mu.Lock()
	e.nowFn = fn
	e.mu.Unlock()
}

// nightStartHour: a gaming night that runs past midnight still belongs to the evening it started
// (00:00-05:59 counts as the previous day), so the ledger date and the "昨日记录" prompt never
// split one session at midnight.
const nightStartHour = 6

// gameNightDate returns the YYYY-MM-DD of the gaming night that t belongs to.
func gameNightDate(t time.Time) string {
	return t.Local().Add(-nightStartHour * time.Hour).Format("2006-01-02")
}

// GameNightDate exports the gaming-night YYYY-MM-DD boundary (00:00–05:59 belongs to the evening before).
func GameNightDate(t time.Time) string {
	return gameNightDate(t)
}

// ResolveDisplayAndPersonKey resolves an account's display name (applying any user remark) and stable
// person key ("name:<remark>" if remarked, else "puuid:<puuid>", else "name:<norm>") so table clustering
// never splits a table when one friend switches between remarked accounts.
func (e *Engine) ResolveDisplayAndPersonKey(puuid, rawName string) (string, string) {
	pu := lcu.CleanPUUID(puuid)
	clean := strings.TrimSpace(rawName)
	if idx := strings.Index(clean, "#"); idx > 0 {
		clean = strings.TrimSpace(clean[:idx])
	}
	e.mu.RLock()
	alias := e.recallAliasLocked(Player{ID: pu, PUUID: pu, GameName: clean, Name: clean})
	remarked := e.remarkedNamesLocked()
	e.mu.RUnlock()
	if alias != "" {
		return alias, "name:" + normName(alias)
	}
	display := clean
	if nk := normName(clean); nk != "" && remarked[nk] {
		return display, "name:" + nk
	}
	if pu != "" {
		return display, "puuid:" + pu
	}
	return display, "name:" + normName(clean)
}

func (e *Engine) todayDateStr() string {
	return gameNightDate(e.now())
}

func (e *Engine) computeOvernightLedgerLocked() *OvernightLedgerInfo {
	if e.isDemo || len(e.history) == 0 || e.sessionDate == "" {
		return nil
	}
	today := e.todayDateStr()
	if e.sessionDate >= today || e.overnightDismissedDate == today {
		return nil
	}
	yesterday := gameNightDate(e.now().AddDate(0, 0, -1))
	dateLabel := "昨日"
	if e.sessionDate != yesterday {
		if ts, err := time.Parse("2006-01-02", e.sessionDate); err == nil {
			dateLabel = ts.Format("01-02")
		} else {
			dateLabel = e.sessionDate
		}
	}
	lastTime := e.lastRoundAt
	if lastTime == "" && len(e.history) > 0 {
		lastTime = e.history[len(e.history)-1].CreatedAt
	}
	return &OvernightLedgerInfo{
		SessionDate: e.sessionDate,
		DateLabel:   dateLabel,
		RoundCount:  len(e.history),
		LastTime:    lastTime,
	}
}

// ContinueOvernightLedger dismisses the overnight banner for today so the user can keep adding to the existing ledger.
func (e *Engine) ContinueOvernightLedger() {
	e.mu.Lock()
	defer e.mu.Unlock()
	today := e.todayDateStr()
	e.overnightDismissedDate = today
	e.sessionDate = today
	e.persistLocked()
}

func personKeyForLivePlayer(p Player) string {
	return personKeyForLivePlayerWithRemarks(p, nil)
}

func personKeyForLivePlayerWithRemarks(p Player, remarkedNames map[string]bool) string {
	name := strings.TrimSpace(p.Name)
	game := strings.TrimSpace(p.GameName)
	nk := normName(name)
	if name != "" && game != "" && !strings.EqualFold(name, game) {
		return "name:" + nk
	}
	if nk != "" && remarkedNames[nk] {
		return "name:" + nk
	}
	if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
		return "puuid:" + pu
	}
	if id := strings.TrimSpace(p.ID); id != "" && !isLocalOnlyPlayerID(id) {
		return "id:" + id
	}
	if nk != "" {
		return "name:" + nk
	}
	return "id:" + strings.TrimSpace(p.ID)
}

func (e *Engine) computeTableSwitchLocked() *TableSwitchInfo {
	if e.isDemo || len(e.history) == 0 || e.computeOvernightLedgerLocked() != nil {
		return nil
	}
	if e.rosterSource != "lcu" {
		return nil
	}
	active := e.activePlayersLocked()
	if len(active) < 2 {
		return nil
	}
	// Find latest non-remake round in tonight's ledger
	var lastRound *RoundResult
	validRounds := 0
	var minStartMs, maxEndMs int64
	for i := range e.history {
		r := &e.history[i]
		if r.PlayedAtMs > 0 {
			if minStartMs == 0 || r.PlayedAtMs < minStartMs {
				minStartMs = r.PlayedAtMs
			}
			endMs := r.PlayedAtMs + int64(r.DurationSec)*1000
			if endMs > maxEndMs {
				maxEndMs = endMs
			}
		}
		if !r.IsRemake {
			validRounds++
			lastRound = r
		}
	}
	if lastRound == nil || validRounds == 0 {
		return nil
	}

	remarked := e.remarkedNamesLocked()
	blocked := roundRemarkCollisions(*lastRound, remarked)
	prevSet := make(map[string]string)
	prevOrder := make([]string, 0, 8)
	for _, sp := range roundPlayersOf(*lastRound) {
		k := personKeyWithRemarks(sp, remarked, blocked)
		if _, ok := prevSet[k]; !ok {
			prevSet[k] = sp.Name
			prevOrder = append(prevOrder, k)
		}
	}
	if len(prevSet) < 2 {
		return nil
	}

	currSet := make(map[string]string, len(active))
	currKeys := make([]string, 0, len(active))
	currNames := make([]string, 0, len(active))
	for _, p := range active {
		k := personKeyForLivePlayerWithRemarks(p, remarked)
		if _, ok := currSet[k]; !ok {
			currSet[k] = p.Name
			currKeys = append(currKeys, k)
			currNames = append(currNames, p.Name)
		}
	}
	if len(currSet) < 2 {
		return nil
	}

	shared := 0
	for k := range currSet {
		if _, ok := prevSet[k]; ok {
			shared++
		}
	}
	union := len(prevSet) + len(currSet) - shared
	jaccard := 0.0
	if union > 0 {
		jaccard = float64(shared) / float64(union)
	}
	newcomers := len(currSet) - shared
	departed := len(prevSet) - shared

	var elapsed time.Duration
	if maxEndMs > 0 {
		if d := e.now().Sub(time.UnixMilli(maxEndMs)); d > 0 {
			elapsed = d
		}
	}

	reason := ""
	switch {
	case shared <= 1 && (newcomers > 0 || departed > 0):
		reason = "当前房间几乎全员换人，疑似已开新桌"
	case jaccard < 0.50:
		if elapsed >= 2*time.Hour {
			reason = fmt.Sprintf("距上一桌已间隔 %s，且队友变动较大（重合 %d 人）", formatGapDurationCN(elapsed), shared)
		} else {
			reason = fmt.Sprintf("当前房间队友变动较大（%s），疑似已换新桌", formatLobbyDeltaCN(departed, newcomers))
		}
	case elapsed >= 2*time.Hour && jaccard < 1.0:
		reason = fmt.Sprintf("距上一桌已间隔 %s，且有队友调整", formatGapDurationCN(elapsed))
	case elapsed >= 3*time.Hour:
		reason = fmt.Sprintf("距上一桌已间隔 %s，疑似重新开桌", formatGapDurationCN(elapsed))
	default:
		return nil
	}

	// Build deterministic signature so dismissing applies to this lobby + round count
	sortedKeys := append([]string(nil), currKeys...)
	for i := 1; i < len(sortedKeys); i++ {
		for j := i; j > 0 && sortedKeys[j] < sortedKeys[j-1]; j-- {
			sortedKeys[j], sortedKeys[j-1] = sortedKeys[j-1], sortedKeys[j]
		}
	}
	sig := fmt.Sprintf("%d|%s", len(e.history), strings.Join(sortedKeys, ","))
	if e.tableSwitchDismissedSig == sig {
		return nil
	}

	prevNames := make([]string, 0, len(prevOrder))
	for _, k := range prevOrder {
		prevNames = append(prevNames, prevSet[k])
	}
	timeRange := ""
	if minStartMs > 0 && maxEndMs > 0 {
		timeRange = fmt.Sprintf("%s–%s", time.UnixMilli(minStartMs).Local().Format("15:04"), time.UnixMilli(maxEndMs).Local().Format("15:04"))
	} else if len(e.history) > 0 {
		firstAt := e.history[0].CreatedAt
		lastAt := e.history[len(e.history)-1].CreatedAt
		if firstAt != "" && lastAt != "" && firstAt != lastAt {
			timeRange = firstAt + "–" + lastAt
		} else {
			timeRange = lastAt
		}
	}

	return &TableSwitchInfo{
		PrevRounds:    validRounds,
		PrevTimeRange: timeRange,
		PrevCrew:      prevNames,
		CurrCrew:      currNames,
		Reason:        reason,
		Signature:     sig,
	}
}

// ContinueCurrentTable dismisses the active same-day table-switch prompt so games continue in the same ledger.
func (e *Engine) ContinueCurrentTable() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if info := e.computeTableSwitchLocked(); info != nil {
		e.tableSwitchDismissedSig = info.Signature
		e.persistLocked()
	}
}

func formatLobbyDeltaCN(departed, newcomers int) string {
	switch {
	case departed > 0 && newcomers > 0:
		return fmt.Sprintf("换下 %d 人、新进 %d 人", departed, newcomers)
	case departed > 0:
		return fmt.Sprintf("%d 人离队", departed)
	case newcomers > 0:
		return fmt.Sprintf("新进 %d 人", newcomers)
	default:
		return "队友变动"
	}
}

func formatGapDurationCN(d time.Duration) string {
	mins := int(d.Minutes())
	if mins < 60 {
		if mins <= 1 {
			return "1 分钟"
		}
		return fmt.Sprintf("%d 分钟", mins)
	}
	days := mins / (24 * 60)
	rem := mins % (24 * 60)
	h := rem / 60
	m := rem % 60
	if days > 0 {
		if h > 0 {
			return fmt.Sprintf("%d 天 %d 小时", days, h)
		}
		return fmt.Sprintf("%d 天", days)
	}
	if m == 0 {
		return fmt.Sprintf("%d 小时", h)
	}
	return fmt.Sprintf("%d 小时 %d 分", h, m)
}

// ClearLiveLobby clears the real-time LCU lobby roster (Tab 0) when the user leaves the lobby
// (WS Delete / HTTP 404 / phase == "None"). Manual offline rosters and demo previews are left untouched.
func (e *Engine) ClearLiveLobby() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.isDemo || e.rosterSource != "lcu" {
		return false
	}
	if len(e.players) == 0 && e.lobbySig == "" && len(e.groups) == 0 {
		return false
	}
	for _, p := range e.players {
		e.rememberFactorLocked(p)
		if p.CustomName != "" {
			e.rememberAliasLocked(p)
		}
		if p.Excluded {
			e.rememberExcludedLocked(p)
		}
	}
	e.players = nil
	e.groups = nil
	e.groupsLocked = false
	e.activeVote = nil
	e.lobbySig = ""
	e.lcuRosterUnconfirmed = false
	e.persistLocked()
	return true
}

func cloneKnownCrew(src map[string]KnownCrewEntry) map[string]KnownCrewEntry {
	dst := make(map[string]KnownCrewEntry, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (e *Engine) rememberKnownCrewLocked(puuid, name, source string) {
	if e.knownCrew == nil {
		e.knownCrew = make(map[string]KnownCrewEntry)
	}
	cleanPUUID := lcu.CleanPUUID(puuid)
	cleanName := strings.TrimSpace(name)
	if hashIdx := strings.Index(cleanName, "#"); hashIdx > 0 {
		cleanName = strings.TrimSpace(cleanName[:hashIdx])
	}
	entry := KnownCrewEntry{
		PUUID:       cleanPUUID,
		Name:        cleanName,
		ConfirmedAt: e.now().Local().Format("2006-01-02 15:04"),
		Source:      source,
	}
	if cleanPUUID != "" {
		e.knownCrew["puuid:"+cleanPUUID] = entry
	}
	if nk := normName(cleanName); nk != "" {
		e.knownCrew["gname:"+nk] = entry
	}
}

func (e *Engine) clearExcludedForMemberLocked(puuid string, summonerID int64, name string) {
	if p := lcu.CleanPUUID(puuid); p != "" {
		delete(e.excludedMemory, "puuid:"+p)
		delete(e.excludedMemory, "id:"+p)
	}
	if summonerID > 0 {
		delete(e.excludedMemory, fmt.Sprintf("sid:%d", summonerID))
		delete(e.excludedMemory, fmt.Sprintf("id:sid_%d", summonerID))
	}
	if nk := normName(name); nk != "" {
		delete(e.excludedMemory, "gname:"+nk)
	}
}

// AddKnownCrew records a player into the persistent local acquaintance book and clears any prior stranger ban.
func (e *Engine) AddKnownCrew(puuid, name, source string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearExcludedForMemberLocked(puuid, 0, name)
	e.rememberKnownCrewLocked(puuid, name, source)
	e.persistLocked()
}

// IsLocalAcquaintance checks whether a player appears in the persistent local acquaintance book
// (aliasMemory, non-default factorMemory > 100, or knownCrew).
// When caller supplies a non-empty PUUID, exact PUUID keys take precedence and a display name
// belonging to a DIFFERENT known PUUID is never false-matched (protects against duplicate Riot IDs).
func (e *Engine) IsLocalAcquaintance(puuid, name string) (bool, string) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	cp := lcu.CleanPUUID(puuid)
	nk := normName(name)
	gtk := fullGameTagKey(name, "")

	if cp != "" {
		for _, k := range []string{"puuid:" + cp, "id:" + cp} {
			if alias, ok := e.aliasMemory[k]; ok && strings.TrimSpace(alias) != "" {
				return true, "熟人备注"
			}
		}
		for _, k := range []string{"puuid:" + cp, "id:" + cp} {
			if f, ok := e.factorMemory[k]; ok && f > DefaultFactor {
				return true, "已设系数"
			}
		}
		for _, k := range []string{"puuid:" + cp, "id:" + cp} {
			if _, ok := e.knownCrew[k]; ok {
				return true, "曾同房车友"
			}
		}
	}
	if gtk != "" {
		if alias, ok := e.aliasMemory[gtk]; ok && strings.TrimSpace(alias) != "" {
			return true, "熟人备注"
		}
		if f, ok := e.factorMemory[gtk]; ok && f > DefaultFactor {
			return true, "已设系数"
		}
	}

	if nk == "" {
		return false, ""
	}
	if cp != "" && e.hasConflictingPUUIDForNameLocked(cp, nk) {
		return false, ""
	}
	// If caller passed a full Riot ID (gameName#tagLine), block bare-name matching against a
	// different tagLine stored in current roster, gtag memories, or knownCrew.
	if tl := extractTagLine(name); tl != "" && e.hasConflictingTagLineForNameLocked(tl, nk) {
		return false, ""
	}
	for _, k := range []string{"gname:" + nk, "name:" + nk} {
		if alias, ok := e.aliasMemory[k]; ok && strings.TrimSpace(alias) != "" {
			return true, "熟人备注"
		}
	}
	for _, k := range []string{"gname:" + nk, "name:" + nk} {
		if f, ok := e.factorMemory[k]; ok && f > DefaultFactor {
			return true, "已设系数"
		}
	}
	if entry, ok := e.knownCrew["gname:"+nk]; ok {
		if cp == "" || entry.PUUID == "" || entry.PUUID == cp {
			return true, "曾同房车友"
		}
	}
	return false, ""
}

// DeleteRound removes a round from tonight's history, renumbers remaining rounds cleanly,
// updates activeRoundID, and returns the deleted round's gameId (if any).
func (e *Engine) DeleteRound(roundID string) (string, error) {
	targetID := strings.TrimSpace(roundID)
	if targetID == "" {
		return "", fmt.Errorf("请指定要删除的对局")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	idx := -1
	for i := range e.history {
		if e.history[i].ID == targetID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("未找到对应的对局记录")
	}
	deletedGameID := e.history[idx].GameID
	e.history = append(e.history[:idx], e.history[idx+1:]...)
	for i := range e.history {
		e.history[i].RoundNumber = i + 1
		if e.history[i].IsRemake {
			e.history[i].ReportText = fmt.Sprintf("【海克斯大乱斗 · 第 %d 局】重开作废（不计胜场，个人系数保留）", i+1)
		} else {
			e.history[i].ReportText = formatRoundReport(e.history[i])
		}
	}
	if len(e.history) == 0 {
		if !e.isDemo {
			e.nightEmptied = true
		}
		e.activeRoundID = ""
		e.sessionDate = ""
		e.lastRoundAt = ""
	} else {
		if e.activeRoundID == targetID {
			nextIdx := idx - 1
			if nextIdx < 0 {
				nextIdx = 0
			}
			e.activeRoundID = e.history[nextIdx].ID
		}
		e.syncSessionTimestampsLocked()
	}
	e.persistLocked()
	return deletedGameID, nil
}

// syncSessionTimestampsLocked keeps e.lastRoundAt and e.sessionDate consistent with the
// chronologically latest round currently present in e.history (never overwritten by an older
// historical import or left stale after deleting the latest round).
func (e *Engine) syncSessionTimestampsLocked() {
	if len(e.history) == 0 {
		e.sessionDate = ""
		e.lastRoundAt = ""
		return
	}
	latestIdx := len(e.history) - 1
	bestMs := e.history[latestIdx].PlayedAtMs
	for i := range e.history {
		if e.history[i].PlayedAtMs > 0 && e.history[i].PlayedAtMs >= bestMs {
			bestMs = e.history[i].PlayedAtMs
			latestIdx = i
		}
	}
	latest := e.history[latestIdx]
	e.lastRoundAt = strings.TrimSpace(latest.CreatedAt)
	if sd := strings.TrimSpace(latest.SessionDate); sd != "" {
		e.sessionDate = sd
	} else if latest.PlayedAtMs > 0 {
		e.sessionDate = gameNightDate(time.UnixMilli(latest.PlayedAtMs))
	}
}

// RestorePlayerToRound restores a previously auto- or manually-excluded player (with their full
// damage, KDA, champion, and PUUID preserved in RoundResult.ExcludedPlayers) back into the round,
// clears their stranger ban, records them in knownCrew, and recomputes the round faithfully.
func (e *Engine) RestorePlayerToRound(roundID, playerID string) (*RoundResult, error) {
	pid := strings.TrimSpace(playerID)
	if pid == "" {
		return nil, fmt.Errorf("请指定要恢复的玩家")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	explicitID := strings.TrimSpace(roundID)
	targetID := explicitID
	if targetID == "" {
		targetID = e.activeRoundID
	}
	rIdx := -1
	for i := range e.history {
		if e.history[i].ID == targetID {
			rIdx = i
			break
		}
	}
	if rIdx < 0 && explicitID == "" && len(e.history) > 0 {
		rIdx = len(e.history) - 1
	}
	if rIdx < 0 {
		return nil, fmt.Errorf("未找到对应的对局记录")
	}
	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局无需恢复玩家")
	}

	exIdx := -1
	for i, ep := range orig.ExcludedPlayers {
		if ep.PlayerID == pid || (ep.PUUID != "" && ep.PUUID == pid) {
			exIdx = i
			break
		}
	}
	if exIdx < 0 {
		return nil, fmt.Errorf("该玩家不在本局已排除名单中，或历史版本未记录其完整伤害")
	}
	restoredSP := orig.ExcludedPlayers[exIdx]
	remainingExPlayers := make([]SettledPlayer, 0, len(orig.ExcludedPlayers)-1)
	for i, ep := range orig.ExcludedPlayers {
		if i != exIdx {
			remainingExPlayers = append(remainingExPlayers, ep)
		}
	}

	// Clear stranger exclusion memory & record as known crew
	puuid := lcu.CleanPUUID(restoredSP.PUUID)
	if puuid == "" && isLikelyPUUID(restoredSP.PlayerID) {
		puuid = lcu.CleanPUUID(restoredSP.PlayerID)
	}
	baseName := restoredSP.GameName
	if baseName == "" {
		baseName = restoredSP.Name
	}
	e.clearExcludedForMemberLocked(puuid, 0, baseName)
	e.clearExcludedForMemberLocked(puuid, 0, restoredSP.Name)
	e.rememberKnownCrewLocked(puuid, baseName, "restored")

	// Reconstruct round participants including restoredSP (never mutating Tab 0's live lobby or locked groups)
	inputs := make(map[string]ManualSettlePlayer, len(orig.RawInputs)+10)
	for k, v := range orig.RawInputs {
		inputs[k] = v
	}
	roundPlayers := make([]Player, 0, 10)
	seenPID := make(map[string]bool, 10)
	bannedByPID := make(map[string][]cloud.BannedAugmentHit)
	allBanned := make([]cloud.BannedAugmentHit, 0, len(orig.BannedAugments)+len(restoredSP.BannedAugments))
	bannedSeen := make(map[string]bool)

	addSP := func(sp SettledPlayer, teamID int) {
		if sp.PlayerID == "" || seenPID[sp.PlayerID] {
			return
		}
		seenPID[sp.PlayerID] = true
		if _, exists := inputs[sp.PlayerID]; !exists {
			inputs[sp.PlayerID] = ManualSettlePlayer{
				PlayerID:     sp.PlayerID,
				Name:         sp.Name,
				ChampionID:   sp.ChampionID,
				ChampionName: sp.ChampionName,
				RawDamage:    sp.RawDamage,
				Kills:        sp.Kills,
				Deaths:       sp.Deaths,
				Assists:      sp.Assists,
			}
		}
		if len(sp.BannedAugments) > 0 {
			bannedByPID[sp.PlayerID] = append([]cloud.BannedAugmentHit(nil), sp.BannedAugments...)
			for _, b := range sp.BannedAugments {
				k := fmt.Sprintf("%s:%d", sp.PlayerID, b.AugmentID)
				if !bannedSeen[k] {
					bannedSeen[k] = true
					allBanned = append(allBanned, b)
				}
			}
		}
		spPUUID := lcu.CleanPUUID(sp.PUUID)
		if spPUUID == "" && isLikelyPUUID(sp.PlayerID) {
			spPUUID = lcu.CleanPUUID(sp.PlayerID)
		}
		gName := sp.GameName
		if gName == "" {
			gName = sp.Name
		}
		f := sp.PersonalFactor
		if f <= 0 {
			f = DefaultFactor
		}
		col := sp.AvatarColor
		if col == "" {
			col = avatarPalette[len(roundPlayers)%len(avatarPalette)]
		}
		p := Player{
			ID:            sp.PlayerID,
			PUUID:         spPUUID,
			Name:          sp.Name,
			GameName:      gName,
			ProfileIconID: sp.ProfileIconID,
			ChampionID:    sp.ChampionID,
			ChampionName:  sp.ChampionName,
			TeamID:        teamID,
			Floor:         sp.Floor,
			Factor:        clampFactor(f),
			AvatarColor:   col,
		}
		if alias := e.recallAliasLocked(p); alias != "" {
			p.CustomName = alias
			p.Name = alias
		}
		roundPlayers = append(roundPlayers, p)
	}

	for _, g := range orig.Groups {
		baseTID := 0
		if g.ID == "BLUE" {
			baseTID = 100
		} else if g.ID == "RED" {
			baseTID = 200
		}
		for _, sp := range g.Players {
			pTID := baseTID
			if pTID == 0 {
				pTID = sp.TeamID
			}
			addSP(sp, pTID)
		}
	}
	for _, sp := range orig.OutsidePlayers {
		addSP(sp, sp.TeamID)
	}
	addSP(restoredSP, restoredSP.TeamID)

	// Reconstruct historical hooks
	histHooks := make([]SideHook, 0, len(orig.HookResults))
	for _, hk := range orig.HookResults {
		if !seenPID[hk.PlayerAID] || !seenPID[hk.PlayerBID] {
			continue
		}
		histHooks = append(histHooks, SideHook{
			ID:                hk.HookID,
			PlayerAID:         hk.PlayerAID,
			PlayerBID:         hk.PlayerBID,
			RatioA:            hk.RatioA,
			RatioB:            hk.RatioB,
			UsePersonalFactor: hk.UsePersonalFactor,
			SingleRound:       hk.SingleRound,
			Active:            true,
			Note:              hk.Note,
		})
	}

	// Build updated ExcludedNames removing restored player's name
	restoredLower := strings.ToLower(strings.TrimSpace(restoredSP.Name))
	restoredBaseLower := strings.ToLower(strings.TrimSpace(baseName))
	extraExcludedNames := make([]string, 0, len(remainingExPlayers))
	for _, ep := range remainingExPlayers {
		extraExcludedNames = append(extraExcludedNames, ep.Name)
	}
	for _, en := range orig.ExcludedNames {
		low := strings.ToLower(strings.TrimSpace(en))
		if low != "" && low != restoredLower && low != restoredBaseLower {
			extraExcludedNames = append(extraExcludedNames, en)
		}
	}

	histMode := orig.PickedMode
	if histMode == "" {
		histMode = orig.Mode
	}
	if histMode == "" {
		histMode = e.mode
	}

	savedMode := e.mode
	savedPlayers := append([]Player(nil), e.players...)
	savedGroups := cloneGroupsSlice(e.groups)
	savedHooks := append([]SideHook(nil), e.hooks...)
	savedSwapped := e.groupsSwapped

	e.mode = histMode
	e.players = roundPlayers
	e.hooks = histHooks
	playTarget := effectiveMode(histMode, len(roundPlayers))
	hasOwnFloors := completeFloors(roundPlayers)
	rebuiltCustomized := false
	if before, ok := orig.LayoutsBeforeExclude[restoredSP.PlayerID]; ok && e.groupsValidForLocked(before) && groupsFitMode(before, playTarget) {
		rebuiltCustomized = orig.GroupsCustomized || (hasOwnFloors && playTarget != ModeSolo && !groupsFollowFloorsSlice(before, roundPlayers))
		e.groups = normalizeGroupsForMode(before, playTarget, roundPlayers, rebuiltCustomized)
	} else if extended, ok := buildRestoredGroupsFromOrig(orig, restoredSP, playTarget); ok && e.groupsValidForLocked(extended) && groupsFitMode(extended, playTarget) {
		rebuiltCustomized = orig.GroupsCustomized || (hasOwnFloors && playTarget != ModeSolo && !groupsFollowFloorsSlice(extended, roundPlayers))
		e.groups = normalizeGroupsForMode(extended, playTarget, roundPlayers, rebuiltCustomized)
	} else {
		e.buildDefaultGroupsLocked(false)
		rebuiltCustomized = false
	}

	rebuilt := e.buildSettledRoundLocked(orig.GameID, orig.QueueName, orig.DurationSec, inputs, bannedByPID, allBanned, extraExcludedNames)
	rebuilt.ID = orig.ID
	rebuilt.RoundNumber = orig.RoundNumber
	rebuilt.CreatedAt = orig.CreatedAt
	rebuilt.PlayedAtMs = orig.PlayedAtMs
	rebuilt.SessionDate = orig.SessionDate
	rebuilt.CrewSummary = orig.CrewSummary
	rebuilt.CrewSource = orig.CrewSource
	rebuilt.FloorsKnown = hasOwnFloors
	rebuilt.GroupsCustomized = rebuiltCustomized
	rebuilt.ExcludedPlayers = remainingExPlayers
	rebuilt.LayoutsBeforeExclude = cloneLayouts(orig.LayoutsBeforeExclude)
	delete(rebuilt.LayoutsBeforeExclude, restoredSP.PlayerID)
	if len(rebuilt.LayoutsBeforeExclude) == 0 {
		rebuilt.LayoutsBeforeExclude = nil
	}
	rebuilt.ReportText = formatRoundReport(rebuilt)
	e.history[rIdx] = rebuilt
	e.activeRoundID = rebuilt.ID

	e.mode = savedMode
	e.players = savedPlayers
	e.groups = savedGroups
	e.hooks = savedHooks
	e.groupsSwapped = savedSwapped

	e.persistLocked()
	cp := cloneRoundResult(rebuilt)
	return &cp, nil
}

// AddRoundHook adds and immediately evaluates a 1v1 side hook directly on a settled round (Tab 1 in-place),
// completely independent of Tab 0's live lobby roster so solo users can replay/annotate historical rounds cleanly.
func (e *Engine) AddRoundHook(roundID, playerAID, playerBID string, ratioA, ratioB int, usePersonal, singleRound bool, note string) (*RoundResult, error) {
	if playerAID == "" || playerBID == "" || playerAID == playerBID {
		return nil, fmt.Errorf("请选择本局中两位不同的参战玩家")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	explicitID := strings.TrimSpace(roundID)
	targetID := explicitID
	if targetID == "" {
		targetID = e.activeRoundID
	}
	rIdx := -1
	for i := range e.history {
		if e.history[i].ID == targetID {
			rIdx = i
			break
		}
	}
	if rIdx < 0 && explicitID == "" && len(e.history) > 0 {
		rIdx = len(e.history) - 1
	}
	if rIdx < 0 {
		return nil, fmt.Errorf("未找到对应的对局记录")
	}
	rr := e.history[rIdx]
	if rr.IsRemake {
		return nil, fmt.Errorf("重开作废局不支持补挂把挂")
	}

	byPID := make(map[string]SettledPlayer, 10)
	for _, g := range rr.Groups {
		for _, sp := range g.Players {
			byPID[sp.PlayerID] = sp
		}
	}
	for _, sp := range rr.OutsidePlayers {
		byPID[sp.PlayerID] = sp
	}
	spA, okA := byPID[playerAID]
	spB, okB := byPID[playerBID]
	if !okA || !okB {
		return nil, fmt.Errorf("所选玩家不在本局参战名单中")
	}

	rA := clampHookRatio(ratioA)
	rB := clampHookRatio(ratioB)
	fA := clampFactor(spA.PersonalFactor)
	fB := clampFactor(spB.PersonalFactor)
	scoreA := ComputeHookScore(spA.RawDamage, fA, rA, usePersonal)
	scoreB := ComputeHookScore(spB.RawDamage, fB, rB, usePersonal)
	cmp := CompareHookScores(spA.RawDamage, fA, rA, spB.RawDamage, fB, rB, usePersonal)
	winnerID := "draw"
	winnerName := "平局"
	if cmp > 0 {
		winnerID = spA.PlayerID
		winnerName = spA.Name
	} else if cmp < 0 {
		winnerID = spB.PlayerID
		winnerName = spB.Name
	}
	sh := SettledHook{
		HookID:            e.nextIDLocked("rhook"),
		PlayerAID:         spA.PlayerID,
		PlayerAName:       spA.Name,
		PlayerBID:         spB.PlayerID,
		PlayerBName:       spB.Name,
		RatioA:            rA,
		RatioB:            rB,
		RatioLabel:        FormatHookRatio(rA, rB),
		UsePersonalFactor: usePersonal,
		SingleRound:       singleRound,
		RawA:              spA.RawDamage,
		RawB:              spB.RawDamage,
		FactorA:           fA,
		FactorB:           fB,
		ScoreA:            scoreA,
		ScoreB:            scoreB,
		WinnerID:          winnerID,
		WinnerName:        winnerName,
		RuleSummary:       BuildHookRuleSummary(spA.Name, spB.Name, rA, rB, usePersonal),
		Note:              strings.TrimSpace(note),
	}
	sh.FormulaText = formatSettledHookFormula(sh)

	// Replace an existing hook for the exact same pair + kind if present, otherwise append.
	replaced := false
	hooksCopy := append([]SettledHook(nil), rr.HookResults...)
	for i, existing := range hooksCopy {
		samePair := (existing.PlayerAID == spA.PlayerID && existing.PlayerBID == spB.PlayerID) ||
			(existing.PlayerAID == spB.PlayerID && existing.PlayerBID == spA.PlayerID)
		if samePair && existing.SingleRound == singleRound {
			sh.HookID = existing.HookID
			hooksCopy[i] = sh
			replaced = true
			break
		}
	}
	if !replaced {
		hooksCopy = append(hooksCopy, sh)
	}
	rr.HookResults = hooksCopy
	e.applyLedgerLocked(&rr)
	e.history[rIdx] = rr
	e.activeRoundID = rr.ID
	e.persistLocked()
	cp := cloneRoundResult(rr)
	return &cp, nil
}

// DeleteRoundHook removes one settled side hook directly from a round (Tab 1 in-place).
func (e *Engine) DeleteRoundHook(roundID, hookID string) (*RoundResult, error) {
	hid := strings.TrimSpace(hookID)
	if hid == "" {
		return nil, fmt.Errorf("请指定要删除的把挂记录")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	targetID := strings.TrimSpace(roundID)
	if targetID == "" {
		targetID = e.activeRoundID
	}
	rIdx := -1
	for i := range e.history {
		if e.history[i].ID == targetID {
			rIdx = i
			break
		}
	}
	if rIdx < 0 {
		return nil, fmt.Errorf("未找到对应的对局记录")
	}
	rr := e.history[rIdx]
	kept := make([]SettledHook, 0, len(rr.HookResults))
	found := false
	for _, hk := range rr.HookResults {
		if hk.HookID == hid {
			found = true
			continue
		}
		kept = append(kept, hk)
	}
	if !found {
		return nil, fmt.Errorf("未在本局中找到该条把挂记录")
	}
	rr.HookResults = kept
	e.applyLedgerLocked(&rr)
	e.history[rIdx] = rr
	e.persistLocked()
	cp := cloneRoundResult(rr)
	return &cp, nil
}

// buildRestoredGroupsFromOrig preserves a round's existing custom group pairings when restoring
// a previously excluded player back into Mode221, Mode22, or ModeCustom10.
func buildRestoredGroupsFromOrig(orig RoundResult, restoredSP SettledPlayer, mode Mode) ([]Group, bool) {
	if mode == ModeSolo || len(orig.Groups) == 0 {
		return nil, false
	}
	groups := make([]Group, 0, len(orig.Groups)+2)
	for _, sg := range orig.Groups {
		pids := make([]string, 0, len(sg.Players))
		for _, sp := range sg.Players {
			if sp.PlayerID != "" {
				pids = append(pids, sp.PlayerID)
			}
		}
		if len(pids) == 0 {
			continue
		}
		groups = append(groups, Group{
			ID:         sg.ID,
			Label:      sg.Label,
			Subtitle:   sg.Subtitle,
			Multiplier: sg.Multiplier,
			Accent:     sg.Accent,
			PlayerIDs:  pids,
		})
	}
	if len(orig.OutsidePlayers) > 0 {
		outIDs := make([]string, 0, len(orig.OutsidePlayers))
		for _, sp := range orig.OutsidePlayers {
			if sp.PlayerID != "" {
				outIDs = append(outIDs, sp.PlayerID)
			}
		}
		if len(outIDs) > 0 {
			groups = append(groups, Group{
				ID:          "OUT",
				Label:       "场外把挂位",
				Subtitle:    "不计 2+2 主局 · 可独立把挂",
				Multiplier:  1,
				OutsideMain: true,
				PlayerIDs:   outIDs,
			})
		}
	}

	switch mode {
	case ModeCustom10:
		blueIdx, redIdx := -1, -1
		for i := range groups {
			if groups[i].ID == "BLUE" {
				blueIdx = i
			} else if groups[i].ID == "RED" {
				redIdx = i
			}
		}
		if blueIdx < 0 || redIdx < 0 {
			return nil, false
		}
		if restoredSP.TeamID == 100 {
			groups[blueIdx].PlayerIDs = append(groups[blueIdx].PlayerIDs, restoredSP.PlayerID)
		} else if restoredSP.TeamID == 200 {
			groups[redIdx].PlayerIDs = append(groups[redIdx].PlayerIDs, restoredSP.PlayerID)
		} else if len(groups[blueIdx].PlayerIDs) <= len(groups[redIdx].PlayerIDs) {
			groups[blueIdx].PlayerIDs = append(groups[blueIdx].PlayerIDs, restoredSP.PlayerID)
		} else {
			groups[redIdx].PlayerIDs = append(groups[redIdx].PlayerIDs, restoredSP.PlayerID)
		}
		groups[blueIdx].Subtitle = fmt.Sprintf("%d 人阵营", len(groups[blueIdx].PlayerIDs))
		groups[redIdx].Subtitle = fmt.Sprintf("%d 人阵营", len(groups[redIdx].PlayerIDs))
		return groups, true

	case Mode221:
		// Two 2-person teams + the restored 5th player: the 212 layout puts the lone doubled seat in
		// the middle (B), the two teams keep their members as A and C.
		if len(groups) == 2 && !groups[0].OutsideMain && !groups[1].OutsideMain &&
			len(groups[0].PlayerIDs) == 2 && len(groups[1].PlayerIDs) == 2 {
			top, bottom := groups[0], groups[1]
			if bottom.ID < top.ID {
				top, bottom = bottom, top
			}
			top.ID, top.Label = "A", "A 组"
			bottom.ID, bottom.Label = "C", "C 组"
			return []Group{top, {
				ID:         "B",
				Label:      "B 组",
				Subtitle:   "单人双倍",
				Multiplier: 2,
				Accent:     true,
				PlayerIDs:  []string{restoredSP.PlayerID},
			}, bottom}, true
		}
		// If a 3-group round had a player removed from a 2p team (leaving a 1p non-accent team), restore into it.
		if len(groups) == 3 {
			for i := range groups {
				if !groups[i].OutsideMain && !groups[i].Accent && len(groups[i].PlayerIDs) == 1 {
					groups[i].PlayerIDs = append(groups[i].PlayerIDs, restoredSP.PlayerID)
					return normalizeGroupMultipliersAfterRemoval(groups, Mode221), true
				}
			}
		}
		return nil, false

	case Mode22:
		mainIdxs := make([]int, 0, 2)
		outIdx := -1
		for i := range groups {
			if groups[i].OutsideMain {
				outIdx = i
			} else {
				mainIdxs = append(mainIdxs, i)
			}
		}
		if len(mainIdxs) == 2 {
			// Fill an incomplete main team first (e.g. 3 -> 4 players)
			for _, mi := range mainIdxs {
				if len(groups[mi].PlayerIDs) < 2 {
					groups[mi].PlayerIDs = append(groups[mi].PlayerIDs, restoredSP.PlayerID)
					groups[mi].Subtitle = fmt.Sprintf("%d 人小队", len(groups[mi].PlayerIDs))
					return groups, true
				}
			}
			// Both A and B already have 2 players -> place restored player in OUT bench preserving A & B!
			if outIdx >= 0 {
				groups[outIdx].PlayerIDs = append(groups[outIdx].PlayerIDs, restoredSP.PlayerID)
			} else {
				groups = append(groups, Group{
					ID:          "OUT",
					Label:       "场外把挂位",
					Subtitle:    "不计 2+2 主局 · 可独立把挂",
					Multiplier:  1,
					OutsideMain: true,
					PlayerIDs:   []string{restoredSP.PlayerID},
				})
			}
			return groups, true
		}
		return nil, false
	}
	return nil, false
}
