package damage

import (
	"fmt"
	"sort"
	"strings"

	"hex-aram-assistant/internal/lcu"
)

// effectiveMode is the style actually played with this many counted players. 212 (2+2+1) needs
// five people and 2+2 needs four; with fewer, everybody plays for themselves (各自为战 / 抓1):
// four friends plus a stranger, or just two friends among strangers, need no extra setting.
func effectiveMode(picked Mode, active int) Mode {
	switch picked {
	case Mode221:
		if active < 5 {
			return ModeSolo
		}
	case Mode22:
		if active < 4 {
			return ModeSolo
		}
	}
	return picked
}

// EffectiveMode is effectiveMode for other packages.
func EffectiveMode(picked Mode, active int) Mode {
	return effectiveMode(picked, active)
}

// playModeLocked is the style tonight's live roster plays right now. Caller holds e.mu.
func (e *Engine) playModeLocked() Mode {
	return effectiveMode(e.mode, len(e.activePlayersLocked()))
}

// ModeDisplayName is how a style is called at the table.
func ModeDisplayName(m Mode) string {
	switch m {
	case Mode221:
		return "212"
	case Mode22:
		return "2+2"
	case ModeSolo:
		return "各自为战"
	case ModeCustom10:
		return "十人自定义"
	}
	return string(m)
}

// completeFloors reports whether every counted player has a distinct champ-select floor.
func completeFloors(players []Player) bool {
	if len(players) == 0 {
		return false
	}
	seen := make(map[int]bool, len(players))
	for _, p := range players {
		if p.Floor <= 0 || seen[p.Floor] {
			return false
		}
		seen[p.Floor] = true
	}
	return true
}

func allSingleGroups(groups []Group) bool {
	if len(groups) == 0 {
		return false
	}
	for _, g := range groups {
		if g.OutsideMain || len(g.PlayerIDs) != 1 {
			return false
		}
	}
	return true
}

// groupsFollowFloorsLocked: champ select fixed the floors and the groups still follow them top to
// bottom (not re-drawn or swapped since).
func (e *Engine) groupsFollowFloorsLocked() bool {
	active := e.activePlayersLocked()
	if !completeFloors(active) {
		return false
	}
	floor := make(map[string]int, len(active))
	for _, p := range active {
		floor[p.ID] = p.Floor
	}
	last := 0
	for _, g := range e.groups {
		for _, id := range g.PlayerIDs {
			f, ok := floor[id]
			if !ok {
				continue
			}
			if f <= last {
				return false
			}
			last = f
		}
	}
	return true
}

// FloorSeat links one champ-select seat (1F = top) to a player.
type FloorSeat struct {
	Floor      int
	PUUID      string
	SummonerID int64
	Name       string
	TagLine    string
}

// ClearLiveFloors removes transient champ-select floor markers from tonight's live roster
// (e.g. when someone dodges ChampSelect and returns to Lobby) and restores neutral group subtitles
// when unlocked. Reports whether anything changed.
func (e *Engine) ClearLiveFloors() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.isDemo || len(e.players) == 0 {
		return false
	}
	changed := false
	for i := range e.players {
		if e.players[i].Floor != 0 {
			e.players[i].Floor = 0
			changed = true
		}
	}
	if !changed {
		return false
	}
	if !e.groupsLocked {
		e.buildDefaultGroupsLocked(false)
	}
	e.persistLocked()
	return true
}

// ApplyChampSelectFloors records where everyone sits in champ select on tonight's live roster, so
// 212 groups read 1-2楼 / 3楼 / 4-5楼 exactly as on the client while the game is still running.
// Groups the host arranged by hand stay as they are. Reports whether anything changed.
func (e *Engine) ApplyChampSelectFloors(seats []FloorSeat) bool {
	return e.ApplyChampSelectFloorsWithBootstrap(seats, false)
}

// ApplyChampSelectFloorsWithBootstrap applies 1F-5F champ-select floors onto tonight's live roster
// (supporting both LCU and matching manual rosters). When allowBootstrap is true and the live roster
// is empty or still on untouched placeholder slots (e.g. assistant opened mid-ChampSelect or mid-game
// while /lol-lobby/v2/lobby returned 404), it also bootstraps the live LCU roster directly from seats.
func (e *Engine) ApplyChampSelectFloorsWithBootstrap(seats []FloorSeat, allowBootstrap bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.isDemo || len(seats) == 0 {
		return false
	}

	// Bootstrap live LCU roster from ChampSelect / session floors when Tab 0 has no live players yet.
	if allowBootstrap && (len(e.players) == 0 || e.isUntouchedDefaultSlotRosterLocked()) {
		validSeats := make([]FloorSeat, 0, len(seats))
		for _, s := range seats {
			if s.Floor > 0 && (lcu.CleanPUUID(s.PUUID) != "" || s.SummonerID > 0 || strings.TrimSpace(s.Name) != "") {
				validSeats = append(validSeats, s)
			}
		}
		if len(validSeats) >= 2 && len(validSeats) <= 5 {
			sort.SliceStable(validSeats, func(i, j int) bool {
				return validSeats[i].Floor < validSeats[j].Floor
			})
			nextPlayers := make([]Player, 0, len(validSeats))
			for i, s := range validSeats {
				puuid := lcu.CleanPUUID(s.PUUID)
				id := puuid
				if id == "" && s.SummonerID > 0 {
					id = fmt.Sprintf("sid_%d", s.SummonerID)
				}
				rawName := strings.TrimSpace(s.Name)
				tagLine := strings.TrimSpace(s.TagLine)
				if hashIdx := strings.Index(rawName, "#"); hashIdx > 0 {
					if tagLine == "" {
						tagLine = strings.TrimSpace(rawName[hashIdx+1:])
					}
					rawName = strings.TrimSpace(rawName[:hashIdx])
				}
				if rawName == "" {
					rawName = fmt.Sprintf("%d楼", s.Floor)
				}
				if id == "" {
					id = fmt.Sprintf("lcu_%d_%s", i+1, normName(rawName))
				}
				p := Player{
					ID:          id,
					PUUID:       puuid,
					SummonerID:  s.SummonerID,
					Name:        rawName,
					GameName:    rawName,
					TagLine:     tagLine,
					Floor:       s.Floor,
					IsHost:      i == 0,
					AvatarColor: avatarPalette[i%len(avatarPalette)],
				}
				p.Factor = e.recallFactorLocked(p)
				if alias := e.recallAliasLocked(p); alias != "" {
					p.CustomName = alias
					p.Name = alias
				}
				p.Excluded = e.recallExcludedLocked(p)
				nextPlayers = append(nextPlayers, p)
			}
			activeCnt := 0
			for _, p := range nextPlayers {
				if !p.Excluded {
					activeCnt++
				}
			}
			if activeCnt < 2 {
				for i := range nextPlayers {
					nextPlayers[i].Excluded = false
				}
			}
			// Disambiguate duplicate display names using #tagLine when not custom-aliased
			nameCounts := make(map[string]int, len(nextPlayers))
			for _, p := range nextPlayers {
				nameCounts[normName(p.Name)]++
			}
			for i := range nextPlayers {
				if nextPlayers[i].CustomName == "" && nameCounts[normName(nextPlayers[i].Name)] > 1 && nextPlayers[i].TagLine != "" && !strings.Contains(nextPlayers[i].Name, "#") {
					nextPlayers[i].Name = nextPlayers[i].Name + "#" + nextPlayers[i].TagLine
					nextPlayers[i].GameName = nextPlayers[i].Name
				}
			}
			e.players = nextPlayers
			e.rosterSource = "lcu"
			e.lcuRosterUnconfirmed = false
			if e.mode == ModeCustom10 {
				e.mode = Mode221
			}
			e.groupsLocked = false
			e.buildDefaultGroupsLocked(false)
			e.persistLocked()
			return true
		}
	}

	if len(e.players) == 0 || e.isUntouchedDefaultSlotRosterLocked() {
		return false
	}
	if e.rosterSource != "lcu" && e.rosterSource != "manual" {
		return false
	}

	assignedFloor := make([]int, len(e.players))
	usedSeat := make([]bool, len(seats))

	// Pass 1: exact PUUID / SummonerID matches take strict priority
	for i := range e.players {
		p := e.players[i]
		pPU := lcu.CleanPUUID(p.PUUID)
		for si, s := range seats {
			if usedSeat[si] || s.Floor <= 0 {
				continue
			}
			sPU := lcu.CleanPUUID(s.PUUID)
			if pPU != "" && sPU != "" {
				if pPU == sPU {
					assignedFloor[i] = s.Floor
					usedSeat[si] = true
					break
				}
				continue
			}
			if p.SummonerID > 0 && s.SummonerID > 0 && p.SummonerID == s.SummonerID {
				assignedFloor[i] = s.Floor
				usedSeat[si] = true
				break
			}
		}
	}
	// Pass 2: name fallback only for unmatched players/seats without conflicting PUUID / SummonerID / TagLine
	for i := range e.players {
		if assignedFloor[i] > 0 {
			continue
		}
		for si, s := range seats {
			if usedSeat[si] || s.Floor <= 0 {
				continue
			}
			if seatMatchesPlayer(s, e.players[i]) {
				assignedFloor[i] = s.Floor
				usedSeat[si] = true
				break
			}
		}
	}

	// For a manual roster, only apply floors when every active player matched a distinct floor seat
	// so an unrelated offline roster is never partially overwritten.
	if e.rosterSource == "manual" {
		seen := make(map[int]bool, len(e.players))
		activeTotal := 0
		for i, p := range e.players {
			if p.Excluded {
				continue
			}
			activeTotal++
			fl := assignedFloor[i]
			if fl <= 0 || seen[fl] {
				return false
			}
			seen[fl] = true
		}
		if activeTotal < 2 {
			return false
		}
	}

	changed := false
	for i := range e.players {
		if e.players[i].Floor != assignedFloor[i] {
			e.players[i].Floor = assignedFloor[i]
			changed = true
		}
	}
	needGroupRebuild := !e.groupsLocked && completeFloors(e.activePlayersLocked()) && (changed || !e.groupsFollowFloorsLocked())
	if !changed && !needGroupRebuild {
		return false
	}
	if !e.groupsLocked {
		e.buildDefaultGroupsLocked(false)
	}
	e.persistLocked()
	return true
}

func seatMatchesPlayer(s FloorSeat, p Player) bool {
	sPU := lcu.CleanPUUID(s.PUUID)
	pPU := lcu.CleanPUUID(p.PUUID)
	if sPU != "" && pPU != "" {
		return sPU == pPU
	}
	if s.SummonerID > 0 && p.SummonerID > 0 {
		return s.SummonerID == p.SummonerID
	}
	sTag := strings.TrimSpace(s.TagLine)
	if sTag == "" {
		sTag = extractTagLine(s.Name)
	}
	pTag := strings.TrimSpace(p.TagLine)
	if pTag == "" {
		pTag = extractTagLine(p.GameName)
	}
	if sTag != "" && pTag != "" && !strings.EqualFold(sTag, pTag) {
		return false
	}
	base := func(n string) string {
		n = strings.TrimSpace(n)
		if i := strings.Index(n, "#"); i > 0 {
			n = n[:i]
		}
		return normName(n)
	}
	if n := base(s.Name); n != "" && (n == base(p.GameName) || n == base(p.Name)) {
		return true
	}
	return false
}

// keepFloorsForSameLobby carries champ-select floors over to a re-read of the same lobby
// (same people), so a lobby event during champ select does not undo the seating.
func keepFloorsForSameLobby(prev, next []Player) {
	if !samePlayerIDSet(prev, next) {
		return
	}
	floorByID := make(map[string]int, len(prev))
	for _, p := range prev {
		if p.Floor > 0 {
			floorByID[p.ID] = p.Floor
		}
	}
	for i := range next {
		if f, ok := floorByID[next[i].ID]; ok {
			next[i].Floor = f
		}
	}
}

// roundPlayersOf lists every counted player of a settled game (groups and outside bench).
func roundPlayersOf(r RoundResult) []SettledPlayer {
	out := make([]SettledPlayer, 0, 6)
	for _, g := range r.Groups {
		out = append(out, g.Players...)
	}
	out = append(out, r.OutsidePlayers...)
	return out
}

// backfillSettledIdentityLocked completes settled players saved by older versions, which kept the
// account only in the player id: the PUUID (that id) and the game name (the shown name, unless it is
// a remark), so remarks and "same person" matching also work on those games.
func (e *Engine) backfillSettledIdentityLocked() {
	gameNameByID := make(map[string]string)
	for _, p := range e.players {
		if g := strings.TrimSpace(p.GameName); g != "" {
			gameNameByID[p.ID] = g
		}
	}
	for _, r := range e.history {
		for _, sp := range roundPlayersOf(r) {
			if g := strings.TrimSpace(sp.GameName); g != "" {
				gameNameByID[sp.PlayerID] = g
			}
		}
	}
	fix := func(sp *SettledPlayer) {
		if sp.PUUID == "" && isLikelyPUUID(sp.PlayerID) {
			sp.PUUID = lcu.CleanPUUID(sp.PlayerID)
		}
		if strings.TrimSpace(sp.GameName) != "" {
			return
		}
		if g, ok := gameNameByID[sp.PlayerID]; ok {
			sp.GameName = g
			return
		}
		alias := e.recallAliasLocked(Player{ID: sp.PlayerID, PUUID: sp.PUUID})
		if alias == "" || !strings.EqualFold(alias, strings.TrimSpace(sp.Name)) {
			sp.GameName = sp.Name // not a remark: the shown name is the game name
		}
	}
	for i := range e.history {
		r := &e.history[i]
		for gi := range r.Groups {
			for pi := range r.Groups[gi].Players {
				fix(&r.Groups[gi].Players[pi])
			}
		}
		for oi := range r.OutsidePlayers {
			fix(&r.OutsidePlayers[oi])
		}
		for ei := range r.ExcludedPlayers {
			fix(&r.ExcludedPlayers[ei])
		}
		for si := range r.SoloRanking {
			fix(&r.SoloRanking[si].Player)
		}
	}
}

// syncHistoryRemarksLocked reconciles tonight's settled rounds against the machine-local
// authoritative remarks.json when an account's session loads from disk, so remarks added, edited,
// or deleted while logged into another alt stay consistent across tonight's leaderboard and ledger
// without splitting the same friend into two rows or collapsing two players in the same round.
func (e *Engine) syncHistoryRemarksLocked() {
	if e.remarksPath == "" || !e.sharedRemarksLoaded || len(e.history) == 0 {
		return
	}
	resolveTarget := func(sp SettledPlayer) (string, bool) {
		pu := lcu.CleanPUUID(sp.PUUID)
		if pu == "" && isLikelyPUUID(sp.PlayerID) {
			pu = lcu.CleanPUUID(sp.PlayerID)
		}
		if pu == "" {
			return "", false
		}
		// Authoritative lookup using strong keys only (remarks.json).
		for _, k := range []string{"puuid:" + pu, "id:" + pu} {
			if alias := strings.TrimSpace(e.aliasMemory[k]); alias != "" {
				return alias, true
			}
		}
		if g := strings.TrimSpace(sp.GameName); g != "" {
			return g, true
		}
		return "", false
	}

	for hi := range e.history {
		r := &e.history[hi]
		// Collect all distinct participants in this round and compute their collision-free target names.
		desiredByPID := make(map[string]string)
		nameOwners := make(map[string]string) // lower(name) -> owner playerId
		consider := func(sp SettledPlayer) {
			if sp.PlayerID == "" {
				return
			}
			if _, done := desiredByPID[sp.PlayerID]; done {
				return
			}
			cand := strings.TrimSpace(sp.Name)
			if target, ok := resolveTarget(sp); ok && target != "" {
				cand = target
			}
			low := strings.ToLower(cand)
			if owner, taken := nameOwners[low]; taken && owner != sp.PlayerID {
				// Avoid collapsing two distinct players in the same round onto the same display name.
				cand = strings.TrimSpace(sp.Name)
				low = strings.ToLower(cand)
			}
			desiredByPID[sp.PlayerID] = cand
			if low != "" {
				nameOwners[low] = sp.PlayerID
			}
		}
		for _, sp := range roundPlayersOf(*r) {
			consider(sp)
		}
		for _, sp := range r.ExcludedPlayers {
			consider(sp)
		}

		renamed := make(map[string]string)
		for gi := range r.Groups {
			for pi := range r.Groups[gi].Players {
				sp := &r.Groups[gi].Players[pi]
				if want, ok := desiredByPID[sp.PlayerID]; ok && want != "" && sp.Name != want {
					sp.Name = want
					renamed[sp.PlayerID] = want
					if r.Mode == ModeSolo && len(r.Groups[gi].Players) == 1 {
						r.Groups[gi].Label = want
					}
				}
			}
		}
		for si := range r.SoloRanking {
			sp := &r.SoloRanking[si].Player
			if want, ok := renamed[sp.PlayerID]; ok {
				sp.Name = want
			}
		}
		for oi := range r.OutsidePlayers {
			sp := &r.OutsidePlayers[oi]
			if want, ok := desiredByPID[sp.PlayerID]; ok && want != "" && sp.Name != want {
				sp.Name = want
				renamed[sp.PlayerID] = want
			}
		}
		for ei := range r.ExcludedPlayers {
			sp := &r.ExcludedPlayers[ei]
			if want, ok := desiredByPID[sp.PlayerID]; ok && want != "" && sp.Name != want {
				oldName := sp.Name
				sp.Name = want
				for eni, en := range r.ExcludedNames {
					if strings.EqualFold(strings.TrimSpace(en), strings.TrimSpace(oldName)) {
						r.ExcludedNames[eni] = want
					}
				}
			}
		}
		if len(renamed) == 0 {
			continue
		}
		for hki := range r.HookResults {
			hk := &r.HookResults[hki]
			if n, ok := renamed[hk.PlayerAID]; ok {
				hk.PlayerAName = n
			}
			if n, ok := renamed[hk.PlayerBID]; ok {
				hk.PlayerBName = n
			}
			if n, ok := renamed[hk.WinnerID]; ok {
				hk.WinnerName = n
			}
			hk.RuleSummary = BuildHookRuleSummary(hk.PlayerAName, hk.PlayerBName, hk.RatioA, hk.RatioB, hk.UsePersonalFactor)
			hk.FormulaText = formatSettledHookFormula(*hk)
		}
		if !r.IsRemake && r.Mode == ModeSolo {
			winners := make([]string, 0, 1)
			if len(r.Groups) >= 2 {
				for _, g := range r.Groups {
					if g.IsWinner {
						winners = append(winners, g.Label)
					}
				}
			}
			r.WinnerLabels = winners
		}
	}
}

// SetAccountRemark gives one game account a remark (备注), e.g. the friend's real nickname. It is
// remembered for that account, shown instead of the game name everywhere (tonight's games included),
// and every account carrying the same remark counts as the same person in the ledger and the stats,
// so switching accounts never splits anyone. An empty remark removes it.
func (e *Engine) SetAccountRemark(puuid, gameName, remark string) (string, error) {
	puuid = lcu.CleanPUUID(puuid)
	gameName = strings.TrimSpace(gameName)
	if i := strings.Index(gameName, "#"); i > 0 {
		gameName = strings.TrimSpace(gameName[:i])
	}
	if puuid == "" && gameName == "" {
		return "", fmt.Errorf("缺少游戏账号信息，无法写备注")
	}
	clean := strings.TrimSpace(remark)
	if rs := []rune(clean); len(rs) > 24 {
		clean = string(rs[:24])
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	isAccount := func(pu, id, gname string) bool {
		if puuid != "" {
			return lcu.CleanPUUID(pu) == puuid || lcu.CleanPUUID(id) == puuid
		}
		g := strings.TrimSpace(gname)
		if i := strings.Index(g, "#"); i > 0 {
			g = strings.TrimSpace(g[:i])
		}
		return g != "" && strings.EqualFold(g, gameName)
	}

	// A remark names one person: that person's accounts may share it, two players of one game never.
	if clean != "" {
		for _, r := range e.history {
			has, clash := false, false
			for _, sp := range roundPlayersOf(r) {
				if isAccount(sp.PUUID, sp.PlayerID, sp.GameName) {
					has = true
				} else if strings.EqualFold(strings.TrimSpace(sp.Name), clean) {
					clash = true
				}
			}
			for _, sp := range r.ExcludedPlayers {
				if isAccount(sp.PUUID, sp.PlayerID, sp.GameName) {
					has = true
				} else if strings.EqualFold(strings.TrimSpace(sp.Name), clean) {
					clash = true
				}
			}
			if has && clash {
				return "", fmt.Errorf("第 %d 局里已经有另一个人叫「%s」：同一局的两个人不能用同一个备注", r.RoundNumber, clean)
			}
		}
		inLobby := false
		clashLobby := false
		for _, p := range e.players {
			if isAccount(p.PUUID, p.ID, p.GameName) {
				inLobby = true
			} else if strings.EqualFold(strings.TrimSpace(p.Name), clean) {
				clashLobby = true
			}
		}
		if inLobby && clashLobby {
			return "", fmt.Errorf("房间里已经有另一个人叫「%s」，请换一个备注", clean)
		}
	}

	account := Player{ID: puuid, PUUID: puuid, GameName: gameName, CustomName: clean}
	e.rememberAliasLocked(account)

	display := clean
	updatedLive := make(map[string]string)
	for i := range e.players {
		p := &e.players[i]
		if !isAccount(p.PUUID, p.ID, p.GameName) {
			continue
		}
		p.CustomName = clean
		if clean != "" {
			p.Name = clean
		} else if p.GameName != "" {
			p.Name = p.GameName
		}
		display = p.Name
		updatedLive[p.ID] = p.Name
		e.rememberAliasLocked(*p)
	}
	if len(updatedLive) > 0 {
		if e.playModeLocked() == ModeSolo {
			for gi := range e.groups {
				if len(e.groups[gi].PlayerIDs) == 1 {
					if nm, ok := updatedLive[e.groups[gi].PlayerIDs[0]]; ok {
						e.groups[gi].Label = nm
					}
				}
			}
		}
		if e.activeVote != nil {
			if nm, ok := updatedLive[e.activeVote.TargetPlayerID]; ok {
				e.activeVote.TargetName = nm
			}
			if nm, ok := updatedLive[e.activeVote.ExcludedPlayerID]; ok {
				e.activeVote.ExcludedName = nm
			}
			for vi := range e.activeVote.Voters {
				if nm, ok := updatedLive[e.activeVote.Voters[vi].PlayerID]; ok {
					e.activeVote.Voters[vi].Name = nm
				}
			}
		}
	}

	nameFor := func(sp *SettledPlayer) string {
		if strings.TrimSpace(sp.GameName) == "" {
			sp.GameName = sp.Name // keep the game name before the remark replaces it
		}
		if clean != "" {
			return clean
		}
		return strings.TrimSpace(sp.GameName)
	}
	for hi := range e.history {
		r := &e.history[hi]
		renamed := make(map[string]string)
		for gi := range r.Groups {
			for pi := range r.Groups[gi].Players {
				sp := &r.Groups[gi].Players[pi]
				if isAccount(sp.PUUID, sp.PlayerID, sp.GameName) {
					sp.Name = nameFor(sp)
					renamed[sp.PlayerID] = sp.Name
					if display == "" {
						display = sp.Name
					}
					if r.Mode == ModeSolo && len(r.Groups[gi].Players) == 1 {
						r.Groups[gi].Label = sp.Name
					}
				}
			}
		}
		for si := range r.SoloRanking {
			sp := &r.SoloRanking[si].Player
			if n, ok := renamed[sp.PlayerID]; ok {
				sp.Name = n
			}
		}
		for oi := range r.OutsidePlayers {
			sp := &r.OutsidePlayers[oi]
			if isAccount(sp.PUUID, sp.PlayerID, sp.GameName) {
				sp.Name = nameFor(sp)
				renamed[sp.PlayerID] = sp.Name
			}
		}
		excludedChanged := false
		for ei := range r.ExcludedPlayers {
			sp := &r.ExcludedPlayers[ei]
			if isAccount(sp.PUUID, sp.PlayerID, sp.GameName) {
				oldName := sp.Name
				sp.Name = nameFor(sp)
				excludedChanged = true
				for eni, en := range r.ExcludedNames {
					if strings.EqualFold(strings.TrimSpace(en), strings.TrimSpace(oldName)) {
						r.ExcludedNames[eni] = sp.Name
					}
				}
			}
		}
		if len(renamed) == 0 {
			if excludedChanged && !r.IsRemake {
				r.ReportText = formatRoundReport(*r)
			}
			continue
		}
		for hki := range r.HookResults {
			hk := &r.HookResults[hki]
			if n, ok := renamed[hk.PlayerAID]; ok {
				hk.PlayerAName = n
			}
			if n, ok := renamed[hk.PlayerBID]; ok {
				hk.PlayerBName = n
			}
			if n, ok := renamed[hk.WinnerID]; ok {
				hk.WinnerName = n
			}
			hk.RuleSummary = BuildHookRuleSummary(hk.PlayerAName, hk.PlayerBName, hk.RatioA, hk.RatioB, hk.UsePersonalFactor)
			hk.FormulaText = formatSettledHookFormula(*hk)
		}
		if !r.IsRemake && r.Mode == ModeSolo {
			winners := make([]string, 0, 1)
			if len(r.Groups) >= 2 {
				for _, g := range r.Groups {
					if g.IsWinner {
						winners = append(winners, g.Label)
					}
				}
			}
			r.WinnerLabels = winners
		}
		if !r.IsRemake {
			r.ReportText = formatRoundReport(*r)
		}
	}
	e.refreshLedgerLocked()
	e.persistLocked()
	if display == "" {
		display = gameName
	}
	return display, nil
}

// groupsFitMode reports whether groups suit the style being played: 各自为战 needs one group per
// player (without team IDs); 212 requires A/B/C; 2+2 requires A/B/OUT (non-doubled main teams);
// custom10 requires BLUE/RED.
func groupsFitMode(groups []Group, mode Mode) bool {
	if len(groups) == 0 {
		return false
	}
	switch mode {
	case ModeSolo:
		if !allSingleGroups(groups) {
			return false
		}
		for _, g := range groups {
			if g.OutsideMain || isValidGroupIDForMode(Mode221, g.ID) || isValidGroupIDForMode(Mode22, g.ID) || isValidGroupIDForMode(ModeCustom10, g.ID) {
				return false
			}
		}
		return true
	case Mode221:
		if allSingleGroups(groups) {
			return false
		}
		seen := make(map[string]bool, len(groups))
		for _, g := range groups {
			if g.OutsideMain || !isValidGroupIDForMode(Mode221, g.ID) || seen[g.ID] {
				return false
			}
			seen[g.ID] = true
		}
		return true
	case Mode22:
		if allSingleGroups(groups) {
			return false
		}
		seen := make(map[string]bool, len(groups))
		for _, g := range groups {
			if !isValidGroupIDForMode(Mode22, g.ID) || seen[g.ID] {
				return false
			}
			if g.ID == "OUT" && !g.OutsideMain {
				return false
			}
			if g.ID != "OUT" && (g.OutsideMain || g.Multiplier > 1) {
				return false
			}
			seen[g.ID] = true
		}
		return true
	case ModeCustom10:
		seen := make(map[string]bool, len(groups))
		for _, g := range groups {
			if g.OutsideMain || !isValidGroupIDForMode(ModeCustom10, g.ID) || seen[g.ID] {
				return false
			}
			seen[g.ID] = true
		}
		return true
	}
	return true
}

// layoutOfRound turns a settled game's groups back into a group layout (outside bench included).
func layoutOfRound(r RoundResult) []Group {
	out := make([]Group, 0, len(r.Groups)+1)
	for _, g := range r.Groups {
		ids := make([]string, 0, len(g.Players))
		for _, p := range g.Players {
			ids = append(ids, p.PlayerID)
		}
		out = append(out, Group{
			ID: g.ID, Label: g.Label, Subtitle: g.Subtitle, Multiplier: g.Multiplier, Accent: g.Accent, PlayerIDs: ids,
		})
	}
	if len(r.OutsidePlayers) > 0 {
		ids := make([]string, 0, len(r.OutsidePlayers))
		for _, p := range r.OutsidePlayers {
			ids = append(ids, p.PlayerID)
		}
		out = append(out, Group{
			ID: "OUT", Label: "场外把挂位", Subtitle: "不计 2+2 主局 · 可独立把挂", Multiplier: 1, OutsideMain: true, PlayerIDs: ids,
		})
	}
	return canonicalizeGroupOrder(out)
}

func cloneLayouts(src map[string][]Group) map[string][]Group {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string][]Group, len(src))
	for k, v := range src {
		dst[k] = cloneGroupsSlice(v)
	}
	return dst
}
