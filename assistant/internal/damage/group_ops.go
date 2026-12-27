package damage

import (
	"fmt"
	"sort"
	"strings"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func canonicalGroupOrderRank(gid string) int {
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

func hasTeamGroupIDs(groups []Group) bool {
	if len(groups) == 0 {
		return false
	}
	for _, g := range groups {
		if canonicalGroupOrderRank(g.ID) >= 10 {
			return false
		}
	}
	return true
}

func canonicalizeGroupOrder(groups []Group) []Group {
	out := cloneGroupsSlice(groups)
	if len(out) <= 1 || !hasTeamGroupIDs(out) {
		return out
	}
	sort.SliceStable(out, func(i, j int) bool {
		return canonicalGroupOrderRank(out[i].ID) < canonicalGroupOrderRank(out[j].ID)
	})
	return out
}

func groupsFollowFloorsSlice(groups []Group, active []Player) bool {
	if !completeFloors(active) {
		return false
	}
	ordered := canonicalizeGroupOrder(groups)
	floor := make(map[string]int, len(active))
	for _, p := range active {
		floor[p.ID] = p.Floor
	}
	last := 0
	for _, g := range ordered {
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
	return last > 0
}

// ensureCanonicalGroups guarantees that all standard group slots for mode exist in canonical order
// (A/B/C for 212, A/B/OUT for 2+2, BLUE/RED for custom10) while preserving existing player IDs.
func ensureCanonicalGroups(groups []Group, mode Mode) []Group {
	byID := make(map[string][]string, len(groups))
	seen := make(map[string]bool, 10)
	for _, g := range groups {
		gid := strings.ToUpper(strings.TrimSpace(g.ID))
		if g.OutsideMain && gid == "" {
			gid = "OUT"
		}
		for _, pid := range g.PlayerIDs {
			if pid == "" || seen[pid] {
				continue
			}
			seen[pid] = true
			byID[gid] = append(byID[gid], pid)
		}
	}

	switch mode {
	case Mode22:
		return []Group{
			{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: append([]string(nil), byID["A"]...)},
			{ID: "B", Label: "B 组", Multiplier: 1, PlayerIDs: append([]string(nil), byID["B"]...)},
			{ID: "OUT", Label: "场外把挂位", Subtitle: "不计 2+2 主局 · 可独立把挂", Multiplier: 1, OutsideMain: true, PlayerIDs: append([]string(nil), byID["OUT"]...)},
		}
	case ModeCustom10:
		return []Group{
			{ID: "BLUE", Label: "蓝队", Multiplier: 1, PlayerIDs: append([]string(nil), byID["BLUE"]...)},
			{ID: "RED", Label: "红队", Multiplier: 1, Accent: true, PlayerIDs: append([]string(nil), byID["RED"]...)},
		}
	default: // Mode221
		return []Group{
			{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: append([]string(nil), byID["A"]...)},
			{ID: "B", Label: "B 组", Multiplier: 2, Accent: true, PlayerIDs: append([]string(nil), byID["B"]...)},
			{ID: "C", Label: "C 组", Multiplier: 1, PlayerIDs: append([]string(nil), byID["C"]...)},
		}
	}
}

// normalizeGroupsForMode refreshes group subtitles, accents, and x2 solo multipliers cleanly
// after manual team picks, swaps, or floor restoration so stale floor labels never linger.
func normalizeGroupsForMode(groups []Group, mode Mode, active []Player, customized bool) []Group {
	if mode == ModeSolo || len(groups) == 0 {
		return groups
	}
	out := canonicalizeGroupOrder(groups)
	switch mode {
	case Mode221:
		floorOrdered := !customized && len(active) == 5 && len(out) == 3 &&
			len(out[0].PlayerIDs) == 2 && len(out[1].PlayerIDs) == 1 && len(out[2].PlayerIDs) == 2 &&
			groupsFollowFloorsSlice(out, active)
		if floorOrdered {
			out[0].Label, out[0].Subtitle, out[0].Multiplier, out[0].Accent = "A 组", "1-2楼", 1, false
			out[1].Label, out[1].Subtitle, out[1].Multiplier, out[1].Accent = "B 组", "3楼 · 单人双倍", 2, true
			out[2].Label, out[2].Subtitle, out[2].Multiplier, out[2].Accent = "C 组", "4-5楼", 1, false
			return out
		}
		maxSize := 0
		for _, g := range out {
			if !g.OutsideMain && len(g.PlayerIDs) > maxSize {
				maxSize = len(g.PlayerIDs)
			}
		}
		for i := range out {
			if out[i].OutsideMain {
				continue
			}
			n := len(out[i].PlayerIDs)
			switch {
			case n == 0:
				out[i].Subtitle = "待选人"
				if out[i].ID == "B" {
					out[i].Multiplier = 2
					out[i].Accent = true
				} else {
					out[i].Multiplier = 1
					out[i].Accent = false
				}
			case maxSize >= 2 && n == 1:
				out[i].Multiplier = 2
				out[i].Accent = true
				out[i].Subtitle = "单人双倍"
			default:
				out[i].Multiplier = 1
				out[i].Accent = false
				out[i].Subtitle = fmt.Sprintf("%d 人小队", n)
			}
		}
	case Mode22:
		for i := range out {
			if out[i].OutsideMain || out[i].ID == "OUT" {
				out[i].ID = "OUT"
				out[i].Label = "场外把挂位"
				out[i].Subtitle = "不计 2+2 主局 · 可独立把挂"
				out[i].Multiplier = 1
				out[i].Accent = false
				out[i].OutsideMain = true
				continue
			}
			out[i].Multiplier = 1
			out[i].Accent = false
			if len(out[i].PlayerIDs) == 0 {
				out[i].Subtitle = "待选人"
			} else {
				out[i].Subtitle = fmt.Sprintf("%d 人小队", len(out[i].PlayerIDs))
			}
		}
	case ModeCustom10:
		for i := range out {
			out[i].Multiplier = 1
			if out[i].ID == "BLUE" {
				out[i].Label = "蓝队"
				out[i].Accent = false
			} else if out[i].ID == "RED" {
				out[i].Label = "红队"
				out[i].Accent = true
			}
			if len(out[i].PlayerIDs) == 0 {
				out[i].Subtitle = "待选人"
			} else {
				out[i].Subtitle = fmt.Sprintf("%d 人阵营", len(out[i].PlayerIDs))
			}
		}
	}
	return out
}

func isValidGroupIDForMode(mode Mode, gid string) bool {
	switch mode {
	case Mode221:
		return gid == "A" || gid == "B" || gid == "C"
	case Mode22:
		return gid == "A" || gid == "B" || gid == "OUT"
	case ModeCustom10:
		return gid == "BLUE" || gid == "RED"
	default:
		return false
	}
}

// assignPlayerInGroups moves playerID into targetGroupID cleanly.
// In 212 (Mode221), moving a player from a >=2-player group into the solo B group when B currently
// holds 1 player swaps them in a single click so the 2-1-2 shape is preserved immediately.
func assignPlayerInGroups(groups []Group, mode Mode, playerID, targetGroupID string) ([]Group, error) {
	if mode == ModeSolo {
		return nil, fmt.Errorf("各自为战模式不分组，无需选队")
	}
	pid := strings.TrimSpace(playerID)
	dstID := strings.ToUpper(strings.TrimSpace(targetGroupID))
	if pid == "" {
		return nil, fmt.Errorf("请指定要调整分队的玩家")
	}
	if !isValidGroupIDForMode(mode, dstID) {
		return nil, fmt.Errorf("无效的目标分组: %s", targetGroupID)
	}

	next := ensureCanonicalGroups(groups, mode)
	srcIdx, srcPos, dstIdx := -1, -1, -1
	for gi, g := range next {
		if g.ID == dstID {
			dstIdx = gi
		}
		for pi, id := range g.PlayerIDs {
			if id == pid {
				srcIdx, srcPos = gi, pi
			}
		}
	}
	if srcIdx < 0 || dstIdx < 0 {
		return nil, fmt.Errorf("未找到指定的玩家或目标分组")
	}
	if srcIdx == dstIdx {
		return next, nil
	}

	if mode == Mode22 && dstID == "OUT" {
		mainRemaining := 0
		for gi, g := range next {
			if g.OutsideMain {
				continue
			}
			n := len(g.PlayerIDs)
			if gi == srcIdx {
				n--
			}
			mainRemaining += n
		}
		if mainRemaining < 1 {
			return nil, fmt.Errorf("主局至少需要保留 1 位参战玩家")
		}
	}

	if mode == Mode221 && dstID == "B" && len(next[dstIdx].PlayerIDs) == 1 && len(next[srcIdx].PlayerIDs) >= 1 {
		// 1-click swap into the solo x2 seat so B always stays a 1-player x2 seat.
		prevSolo := next[dstIdx].PlayerIDs[0]
		next[srcIdx].PlayerIDs[srcPos] = prevSolo
		next[dstIdx].PlayerIDs[0] = pid
		return next, nil
	}

	next[srcIdx].PlayerIDs = append(next[srcIdx].PlayerIDs[:srcPos], next[srcIdx].PlayerIDs[srcPos+1:]...)
	next[dstIdx].PlayerIDs = append(next[dstIdx].PlayerIDs, pid)
	return next, nil
}

// LockGroups explicitly locks the current live Tab 0 group arrangement without random redrawing
// so subsequent ChampSelect events and post-game settlement preserve the host's chosen teams.
func (e *Engine) LockGroups() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	active := e.activePlayersLocked()
	if len(active) < 2 {
		return fmt.Errorf("至少需要 2 位参战玩家才能锁定分队")
	}
	play := e.playModeLocked()
	if play == ModeSolo {
		return fmt.Errorf("各自为战模式无需锁定分队")
	}
	if !e.groupsValidLocked() {
		e.buildDefaultGroupsLocked(false)
	}
	e.groupsLocked = true
	e.groups = normalizeGroupsForMode(e.groups, play, active, true)
	e.persistLocked()
	return nil
}

// SwapPlayersLocked swaps two active players' group positions on Tab 0 (allowed even when already locked)
// and locks the manual arrangement so ChampSelect updates and settlement never overwrite it.
func (e *Engine) SwapPlayersLocked(idA, idB string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	play := e.playModeLocked()
	if play == ModeSolo {
		return fmt.Errorf("各自为战模式不分组，无需互换")
	}
	if idA == "" || idB == "" || idA == idB {
		return fmt.Errorf("请选择两位不同的玩家进行互换")
	}
	if !e.groupsValidLocked() {
		e.buildDefaultGroupsLocked(false)
	}
	giA, piA := -1, -1
	giB, piB := -1, -1
	for gi, g := range e.groups {
		for pi, pid := range g.PlayerIDs {
			if pid == idA {
				giA, piA = gi, pi
			}
			if pid == idB {
				giB, piB = gi, pi
			}
		}
	}
	if giA < 0 || giB < 0 {
		return fmt.Errorf("未找到指定的玩家")
	}
	e.groups[giA].PlayerIDs[piA], e.groups[giB].PlayerIDs[piB] = e.groups[giB].PlayerIDs[piB], e.groups[giA].PlayerIDs[piA]
	if play == ModeCustom10 {
		e.syncPlayerTeamIDsFromGroupsLocked()
	}
	e.groupsLocked = true
	e.groups = normalizeGroupsForMode(e.groups, play, e.activePlayersLocked(), true)
	e.persistLocked()
	return nil
}

// AssignPlayerToGroup directly assigns an active Tab 0 player to targetGroupID (A/B/C in 212,
// A/B/OUT in 2+2, BLUE/RED in custom10) and locks the manual team selection so ChampSelect
// updates and post-game settlement preserve the host's chosen teams.
func (e *Engine) AssignPlayerToGroup(playerID, targetGroupID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	active := e.activePlayersLocked()
	if len(active) < 2 {
		return fmt.Errorf("当前参战玩家不足 2 人，无法选队")
	}
	play := e.playModeLocked()
	if play == ModeSolo {
		return fmt.Errorf("当前为各自为战模式（212 需满 5 人、2+2 需满 4 人），无法分队")
	}
	if !e.groupsValidLocked() {
		e.buildDefaultGroupsLocked(false)
	}
	next, err := assignPlayerInGroups(e.groups, play, playerID, targetGroupID)
	if err != nil {
		return err
	}
	// Strip empty OUT group in 2+2 only if user didn't put anyone there and mode isn't keeping empty OUT?
	// Keep empty A/B/C/BLUE/RED slots visible on Tab 0 so users can click players into them freely;
	// for 2+2 keep OUT visible only if it has players (since players already have an [外] button on each row).
	if play == Mode22 {
		filtered := make([]Group, 0, len(next))
		for _, g := range next {
			if g.OutsideMain && len(g.PlayerIDs) == 0 {
				continue
			}
			filtered = append(filtered, g)
		}
		next = filtered
	}
	e.groups = normalizeGroupsForMode(next, play, active, true)
	if play == ModeCustom10 {
		e.syncPlayerTeamIDsFromGroupsLocked()
	}
	e.groupsLocked = true
	e.persistLocked()
	return nil
}

func (e *Engine) syncPlayerTeamIDsFromGroupsLocked() {
	teamByPID := make(map[string]int, len(e.players))
	for _, g := range e.groups {
		switch g.ID {
		case "BLUE":
			for _, pid := range g.PlayerIDs {
				teamByPID[pid] = 100
			}
		case "RED":
			for _, pid := range g.PlayerIDs {
				teamByPID[pid] = 200
			}
		}
	}
	for i := range e.players {
		if tid, ok := teamByPID[e.players[i].ID]; ok {
			e.players[i].TeamID = tid
		}
	}
}

func (e *Engine) findEditableRoundLocked(roundID string) (int, error) {
	explicitID := strings.TrimSpace(roundID)
	targetID := explicitID
	if targetID == "" {
		targetID = e.activeRoundID
	}
	for i := range e.history {
		if e.history[i].ID == targetID {
			return i, nil
		}
	}
	if explicitID == "" && len(e.history) > 0 {
		return len(e.history) - 1, nil
	}
	return -1, fmt.Errorf("未找到对应的对局记录")
}

func (e *Engine) recomputeRoundWithLayoutLocked(rIdx int, layout []Group, customized bool) (*RoundResult, error) {
	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局不支持调整分队")
	}
	roundMode := orig.Mode
	if roundMode == "" {
		roundMode = Mode221
	}
	if roundMode == ModeSolo {
		return nil, fmt.Errorf("各自为战局无需分队，请先切换为 212 / 2+2 / 十人自定义")
	}

	inputs := make(map[string]ManualSettlePlayer, len(orig.RawInputs)+10)
	for k, v := range orig.RawInputs {
		inputs[k] = v
	}
	roundPlayers := make([]Player, 0, 10)
	seenPID := make(map[string]bool, 10)
	bannedByPID := make(map[string][]cloud.BannedAugmentHit)
	allBanned := make([]cloud.BannedAugmentHit, 0, len(orig.BannedAugments))
	bannedSeen := make(map[string]bool)

	collect := func(sp SettledPlayer, teamID int) {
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
		roundPlayers = append(roundPlayers, Player{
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
			AvatarColor:   sp.AvatarColor,
		})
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
			if sp.TeamID != 0 {
				pTID = sp.TeamID
			}
			collect(sp, pTID)
		}
	}
	for _, sp := range orig.OutsidePlayers {
		collect(sp, sp.TeamID)
	}
	if len(roundPlayers) < 2 {
		return nil, fmt.Errorf("本局参战玩家不足 2 人，无法调整分队")
	}

	if roundMode == ModeCustom10 {
		teamByPID := make(map[string]int, len(roundPlayers))
		for _, g := range layout {
			if g.ID == "BLUE" {
				for _, pid := range g.PlayerIDs {
					teamByPID[pid] = 100
				}
			} else if g.ID == "RED" {
				for _, pid := range g.PlayerIDs {
					teamByPID[pid] = 200
				}
			}
		}
		for i := range roundPlayers {
			if tid, ok := teamByPID[roundPlayers[i].ID]; ok {
				roundPlayers[i].TeamID = tid
			}
		}
	}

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

	normalizedLayout := normalizeGroupsForMode(layout, roundMode, roundPlayers, customized)

	// Save live Tab 0 state, rebuild this round cleanly, then restore Tab 0 untouched.
	savedMode := e.mode
	savedPlayers := append([]Player(nil), e.players...)
	savedGroups := cloneGroupsSlice(e.groups)
	savedHooks := append([]SideHook(nil), e.hooks...)
	savedLocked := e.groupsLocked
	savedSwapped := e.groupsSwapped

	e.mode = roundMode
	e.players = roundPlayers
	e.hooks = histHooks
	if !e.groupsValidForLocked(normalizedLayout) {
		e.mode = savedMode
		e.players = savedPlayers
		e.groups = savedGroups
		e.hooks = savedHooks
		e.groupsLocked = savedLocked
		e.groupsSwapped = savedSwapped
		return nil, fmt.Errorf("分队数据与本局参战名单不一致")
	}
	e.groups = normalizedLayout
	e.groupsLocked = customized

	rebuilt := e.buildSettledRoundLocked(orig.GameID, orig.QueueName, orig.DurationSec, inputs, bannedByPID, allBanned, orig.ExcludedNames)
	rebuilt.ID = orig.ID
	rebuilt.RoundNumber = orig.RoundNumber
	rebuilt.CreatedAt = orig.CreatedAt
	rebuilt.PlayedAtMs = orig.PlayedAtMs
	rebuilt.SessionDate = orig.SessionDate
	if orig.PickedMode != "" {
		rebuilt.PickedMode = orig.PickedMode
	}
	rebuilt.FloorsKnown = orig.FloorsKnown || completeFloors(roundPlayers)
	rebuilt.GroupsCustomized = customized
	rebuilt.ExcludedPlayers = append([]SettledPlayer(nil), orig.ExcludedPlayers...)
	rebuilt.LayoutsBeforeExclude = cloneLayouts(orig.LayoutsBeforeExclude)
	rebuilt.CrewSummary = orig.CrewSummary
	rebuilt.CrewSource = orig.CrewSource
	rebuilt.ReportText = formatRoundReport(rebuilt)
	e.history[rIdx] = rebuilt
	e.activeRoundID = rebuilt.ID

	e.mode = savedMode
	e.players = savedPlayers
	e.groups = savedGroups
	e.hooks = savedHooks
	e.groupsLocked = savedLocked
	e.groupsSwapped = savedSwapped

	e.persistLocked()
	cp := cloneRoundResult(rebuilt)
	return &cp, nil
}

// AssignRoundPlayerGroup directly reassigns one player's team on a settled/imported round (Tab 1)
// and immediately recomputes that round's rankings, ledger, report, and tonight's leaderboard without
// mutating Tab 0's live lobby.
func (e *Engine) AssignRoundPlayerGroup(roundID, playerID, targetGroupID string) (*RoundResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rIdx, err := e.findEditableRoundLocked(roundID)
	if err != nil {
		return nil, err
	}
	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局不支持调整分队")
	}
	roundMode := orig.Mode
	if roundMode == "" {
		roundMode = Mode221
	}
	nextLayout, err := assignPlayerInGroups(layoutOfRound(orig), roundMode, playerID, targetGroupID)
	if err != nil {
		return nil, err
	}
	return e.recomputeRoundWithLayoutLocked(rIdx, nextLayout, true)
}

// SwapRoundPlayers swaps two players' group positions on a settled/imported round (Tab 1)
// and immediately recomputes that round without mutating Tab 0's live lobby.
func (e *Engine) SwapRoundPlayers(roundID, playerA, playerB string) (*RoundResult, error) {
	if playerA == "" || playerB == "" || playerA == playerB {
		return nil, fmt.Errorf("请选择本局中两位不同的玩家进行互换")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	rIdx, err := e.findEditableRoundLocked(roundID)
	if err != nil {
		return nil, err
	}
	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局不支持调整分队")
	}
	roundMode := orig.Mode
	if roundMode == "" {
		roundMode = Mode221
	}
	if roundMode == ModeSolo {
		return nil, fmt.Errorf("各自为战局无需互换分队")
	}
	layout := ensureCanonicalGroups(layoutOfRound(orig), roundMode)
	giA, piA, giB, piB := -1, -1, -1, -1
	for gi, g := range layout {
		for pi, pid := range g.PlayerIDs {
			if pid == playerA {
				giA, piA = gi, pi
			}
			if pid == playerB {
				giB, piB = gi, pi
			}
		}
	}
	if giA < 0 || giB < 0 {
		return nil, fmt.Errorf("未在本局中找到指定的玩家")
	}
	layout[giA].PlayerIDs[piA], layout[giB].PlayerIDs[piB] = layout[giB].PlayerIDs[piB], layout[giA].PlayerIDs[piA]
	return e.recomputeRoundWithLayoutLocked(rIdx, layout, true)
}

// ResetRoundGroupsToFloors restores a settled/imported 212 or 2+2 round back to its captured
// ChampSelect 1F-5F floor seating (1-2楼 / 3楼 / 4-5楼) when complete floors were recorded.
func (e *Engine) ResetRoundGroupsToFloors(roundID string) (*RoundResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rIdx, err := e.findEditableRoundLocked(roundID)
	if err != nil {
		return nil, err
	}
	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局不支持复位分队")
	}
	roundMode := orig.Mode
	if roundMode == "" {
		roundMode = Mode221
	}
	if roundMode != Mode221 && roundMode != Mode22 {
		return nil, fmt.Errorf("仅 212 / 2+2 对局支持按选人楼层复位")
	}
	sps := roundPlayersOf(orig)
	seenFloor := make(map[int]bool, len(sps))
	for _, sp := range sps {
		if sp.Floor <= 0 || seenFloor[sp.Floor] {
			return nil, fmt.Errorf("本局未记录完整选人楼层，无法按楼层复位（请直接手动选队）")
		}
		seenFloor[sp.Floor] = true
	}
	sort.SliceStable(sps, func(i, j int) bool { return sps[i].Floor < sps[j].Floor })
	ids := make([]string, len(sps))
	for i, sp := range sps {
		ids[i] = sp.PlayerID
	}
	var layout []Group
	if roundMode == Mode22 {
		var gA, gB, gOut []string
		if len(ids) >= 4 {
			gA = ids[:2]
			gB = ids[2:4]
			if len(ids) > 4 {
				gOut = ids[4:]
			}
		} else {
			return nil, fmt.Errorf("本局人数不足，无法按 2+2 复位")
		}
		layout = []Group{
			{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: gA},
			{ID: "B", Label: "B 组", Multiplier: 1, PlayerIDs: gB},
		}
		if len(gOut) > 0 {
			layout = append(layout, Group{ID: "OUT", Label: "场外把挂位", Subtitle: "不计 2+2 主局 · 可独立把挂", Multiplier: 1, OutsideMain: true, PlayerIDs: gOut})
		}
	} else {
		if len(ids) < 5 {
			return nil, fmt.Errorf("本局人数不足 5 人，无法按 212 复位")
		}
		gA := []string{ids[0], ids[1]}
		gB := []string{ids[2]}
		gC := []string{ids[3], ids[4]}
		for i := 5; i < len(ids); i++ {
			if i%2 == 1 {
				gA = append(gA, ids[i])
			} else {
				gC = append(gC, ids[i])
			}
		}
		layout = []Group{
			{ID: "A", Label: "A 组", Subtitle: "1-2楼", Multiplier: 1, PlayerIDs: gA},
			{ID: "B", Label: "B 组", Subtitle: "3楼 · 单人双倍", Multiplier: 2, Accent: true, PlayerIDs: gB},
			{ID: "C", Label: "C 组", Subtitle: "4-5楼", Multiplier: 1, PlayerIDs: gC},
		}
	}
	return e.recomputeRoundWithLayoutLocked(rIdx, layout, false)
}

// ConfirmRoundGroups marks a settled/imported round's current team layout as verified by the user
// (useful when a floorless historical import's default grouping already matches what was played).
func (e *Engine) ConfirmRoundGroups(roundID string) (*RoundResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rIdx, err := e.findEditableRoundLocked(roundID)
	if err != nil {
		return nil, err
	}
	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局无需核对分队")
	}
	if orig.Mode == ModeSolo {
		return nil, fmt.Errorf("各自为战局无需核对分队")
	}
	if !orig.GroupsCustomized {
		e.history[rIdx].GroupsCustomized = true
		e.activeRoundID = orig.ID
		e.persistLocked()
	}
	cp := cloneRoundResult(e.history[rIdx])
	return &cp, nil
}

// projectLiveGroupsToRoundPlayers projects Tab 0's locked/manual groups onto a decoupled round's
// active players when both sides represent the exact same crew (matched strictly by PUUID -> ID -> name).
func projectLiveGroupsToRoundPlayers(liveGroups []Group, livePlayers []Player, roundPlayers []Player, playMode Mode) ([]Group, bool) {
	if len(liveGroups) == 0 || playMode == ModeSolo {
		return nil, false
	}
	activeRound := make([]Player, 0, len(roundPlayers))
	for _, rp := range roundPlayers {
		if !rp.Excluded {
			activeRound = append(activeRound, rp)
		}
	}
	if len(activeRound) < 2 {
		return nil, false
	}
	activeLive := make([]Player, 0, len(livePlayers))
	for _, lp := range livePlayers {
		if !lp.Excluded {
			activeLive = append(activeLive, lp)
		}
	}
	if len(activeLive) != len(activeRound) {
		return nil, false
	}
	// Map each live player ID -> matching roundPlayer ID deterministically (PUUID priority, then ID, then GameName/Name)
	liveToRound := make(map[string]string, len(activeRound))
	usedRound := make(map[string]bool, len(activeRound))
	// Pass 1: exact PUUID or ID
	for _, lp := range activeLive {
		lpu := lcu.CleanPUUID(lp.PUUID)
		for _, rp := range activeRound {
			if usedRound[rp.ID] {
				continue
			}
			rpu := lcu.CleanPUUID(rp.PUUID)
			if (lpu != "" && rpu != "" && lpu == rpu) || lp.ID == rp.ID {
				liveToRound[lp.ID] = rp.ID
				usedRound[rp.ID] = true
				break
			}
		}
	}
	// Pass 2: normalized gameName / displayName (guarded against conflicting PUUIDs)
	for _, lp := range activeLive {
		if _, ok := liveToRound[lp.ID]; ok {
			continue
		}
		lpu := lcu.CleanPUUID(lp.PUUID)
		lgn := normName(lp.GameName)
		lnm := normName(lp.Name)
		for _, rp := range activeRound {
			if usedRound[rp.ID] {
				continue
			}
			rpu := lcu.CleanPUUID(rp.PUUID)
			if lpu != "" && rpu != "" && lpu != rpu {
				continue
			}
			rgn := normName(rp.GameName)
			rnm := normName(rp.Name)
			if (lgn != "" && (lgn == rgn || lgn == rnm)) || (lnm != "" && (lnm == rnm || lnm == rgn)) {
				liveToRound[lp.ID] = rp.ID
				usedRound[rp.ID] = true
				break
			}
		}
	}
	if len(usedRound) != len(activeRound) {
		return nil, false
	}
	out := make([]Group, 0, len(liveGroups))
	placed := 0
	for _, g := range liveGroups {
		pids := make([]string, 0, len(g.PlayerIDs))
		for _, lpid := range g.PlayerIDs {
			if rpid, ok := liveToRound[lpid]; ok {
				pids = append(pids, rpid)
				placed++
			}
		}
		if len(pids) == 0 {
			continue
		}
		cp := g
		cp.PlayerIDs = pids
		out = append(out, cp)
	}
	if placed != len(activeRound) || !groupsFitMode(out, playMode) {
		return nil, false
	}
	return normalizeGroupsForMode(out, playMode, activeRound, true), true
}

func roundHasCompleteFloors(r RoundResult) bool {
	sps := roundPlayersOf(r)
	if len(sps) < 2 {
		return false
	}
	seen := make(map[int]bool, len(sps))
	for _, sp := range sps {
		if sp.Floor <= 0 || seen[sp.Floor] {
			return false
		}
		seen[sp.Floor] = true
	}
	return true
}
