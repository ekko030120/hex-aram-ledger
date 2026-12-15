package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

// RecentTableSummary represents one detected gaming table/session ("一桌") reconstructed from the
// logged-in account's official read-only recent match history, friends list, and co-play signals.
type RecentTableSummary struct {
	ID            string   `json:"id"`
	TableNumber   int      `json:"tableNumber"` // 1 = most recent table
	Kind          string   `json:"kind"`        // "crew" | "custom" | "suspected"
	Title         string   `json:"title"`       // e.g. "5人车队 · 海克斯大乱斗"
	DateLabel     string   `json:"dateLabel"`   // gaming-night YYYY-MM-DD
	TimeRange     string   `json:"timeRange"`   // e.g. "11-21 16:26–19:10"
	StartMs       int64    `json:"startMs"`
	EndMs         int64    `json:"endMs"`
	GameCount     int      `json:"gameCount"`             // valid non-remake games
	RemakeCount   int      `json:"remakeCount,omitempty"` // multiplayer remakes inside this table
	CrewSize      int      `json:"crewSize"`              // peak crew size including self
	QueueName     string   `json:"queueName"`
	IsCustom      bool     `json:"isCustom,omitempty"`
	CoreCrew      []string `json:"coreCrew"`                // core teammate names (excluding self; uses user remarks)
	SubCrew       []string `json:"subCrew,omitempty"`       // occasional substitutes who joined part of the table
	EvidenceLabel string   `json:"evidenceLabel"`           // e.g. "含2位好友" / "近20局共现铁证" / "自定义10人内战"
	SplitReason   string   `json:"splitReason,omitempty"`   // why split from the earlier table right before it
	MergeNote     string   `json:"mergeNote,omitempty"`     // why games inside this table stayed grouped together
	GameIDs       []string `json:"gameIds"`                 // chronological oldest -> newest for clean batch import
	ImportedCount int      `json:"importedCount"`           // games already present in tonight's ledger
	ArchivedCount int      `json:"archivedCount"`           // games already saved in 「按日期」 archive
	SuggestedMode string   `json:"suggestedMode,omitempty"` // "2+2+1" | "solo" | "custom10"
}

// ImportTableResult summarizes a batch import of one detected table.
type ImportTableResult struct {
	ImportedCount   int                  `json:"importedCount"`
	SkippedImported int                  `json:"skippedImported"`
	SkippedArchived int                  `json:"skippedArchived"`
	FailedCount     int                  `json:"failedCount"`
	Errors          []string             `json:"errors,omitempty"`
	Mode            damage.Mode          `json:"mode"`
	Damage          damage.StateSnapshot `json:"damage"`
}

type tableMember struct {
	PUUID       string
	DisplayName string
	PersonKey   string
}

type tableCandidate struct {
	GameID          string
	QueueName       string
	CreatedAtMs     int64
	DurationSec     int
	IsCustom        bool
	IsRemake        bool
	EndOfGameResult string
	HumanCount      int
	Eval            CrewEvaluation
	CrewMembers     []tableMember // confirmed crewmates (or suspected refs), excluding self
	AlreadyImported bool
	ArchivedDate    string
}

const (
	tableSplitHardGapMs      = int64(120 * 60 * 1000) // >= 2h break always starts a new table
	tableSplitSoftGapMs      = int64(45 * 60 * 1000)  // >= 45m break + any roster change starts a new table
	tableMinPrevJaccard      = 0.45                   // allows 5p 1-sub (3/5=0.60), 4p↔5p (3/4=0.75), 4p 1-sub (2/4=0.50); splits 5p 2-sub (2/6=0.33)
	tableMinAnchorJaccard    = 0.35                   // guards against gradual Ship-of-Theseus drift across many games
	tableDefaultFallbackDurS = 15 * 60                // fallback duration if LCU omitted gameDuration
)

// clusterRecentMatchesIntoTables segments counted ARAM/Hex-ARAM matches into clear tables ("坐过几桌"),
// pure solo random matches, and aborted/unstarted 1-person custom rooms.
func clusterRecentMatchesIntoTables(
	items []tableCandidate,
) (tables []RecentTableSummary, confirmedCount int, soloIDs []string, abortedIDs []string, tableIDByGame map[string]string) {
	tableIDByGame = make(map[string]string, len(items))
	tables = make([]RecentTableSummary, 0)
	if len(items) == 0 {
		return tables, 0, nil, nil, tableIDByGame
	}

	// Separate aborted 1-person custom rooms and pure solo matched games from multiplayer table candidates.
	var crewItems []tableCandidate
	for _, it := range items {
		isAbortedSolo := (it.IsRemake && it.HumanCount < 2) || it.Eval.Source == "L1_custom_solo"
		if isAbortedSolo {
			abortedIDs = append(abortedIDs, it.GameID)
			continue
		}
		if it.Eval.Kind == CrewVerdictSolo || (len(it.CrewMembers) == 0 && !it.IsCustom) {
			if it.IsRemake {
				// Solo remake with no detected teammates is treated as solo/aborted rather than forming a table
				abortedIDs = append(abortedIDs, it.GameID)
			} else {
				soloIDs = append(soloIDs, it.GameID)
			}
			continue
		}
		crewItems = append(crewItems, it)
	}

	if len(crewItems) == 0 {
		return tables, 0, soloIDs, abortedIDs, tableIDByGame
	}

	// Sort chronologically oldest -> newest so gap & roster continuity flow forward in real time.
	sort.SliceStable(crewItems, func(i, j int) bool {
		if crewItems[i].CreatedAtMs != crewItems[j].CreatedAtMs {
			return crewItems[i].CreatedAtMs < crewItems[j].CreatedAtMs
		}
		return crewItems[i].GameID < crewItems[j].GameID
	})

	type tableBuilder struct {
		games       []tableCandidate
		gapsMin     []int
		splitReason string
		memberFreq  map[string]int
		memberName  map[string]string
		anchorKeys  map[string]bool
	}

	keysOf := func(c tableCandidate) map[string]bool {
		m := make(map[string]bool, len(c.CrewMembers))
		for _, cm := range c.CrewMembers {
			if cm.PersonKey != "" {
				m[cm.PersonKey] = true
			}
		}
		return m
	}

	jaccard := func(a, b map[string]bool) (shared int, score float64) {
		for k := range a {
			if b[k] {
				shared++
			}
		}
		union := len(a) + len(b) - shared
		if union == 0 {
			return 0, 1.0
		}
		return shared, float64(shared) / float64(union)
	}

	endMsOf := func(c tableCandidate) int64 {
		if c.CreatedAtMs <= 0 {
			return 0
		}
		dur := c.DurationSec
		if dur <= 0 {
			dur = tableDefaultFallbackDurS
		}
		return c.CreatedAtMs + int64(dur)*1000
	}

	var builders []*tableBuilder
	for _, curr := range crewItems {
		currKeys := keysOf(curr)
		if len(builders) == 0 {
			tb := &tableBuilder{
				games:      []tableCandidate{curr},
				memberFreq: make(map[string]int),
				memberName: make(map[string]string),
				anchorKeys: currKeys,
			}
			for _, cm := range curr.CrewMembers {
				if cm.PersonKey != "" {
					tb.memberFreq[cm.PersonKey]++
					if cm.DisplayName != "" {
						tb.memberName[cm.PersonKey] = cm.DisplayName
					}
				}
			}
			builders = append(builders, tb)
			continue
		}

		curTB := builders[len(builders)-1]
		prev := curTB.games[len(curTB.games)-1]
		prevKeys := keysOf(prev)
		prevEndMs := endMsOf(prev)

		gapUnknown := prevEndMs <= 0 || curr.CreatedAtMs <= 0
		var gapMs int64
		if !gapUnknown {
			gapMs = curr.CreatedAtMs - prevEndMs
			if gapMs < 0 {
				gapMs = 0
			}
		}

		sharedPrev, jacPrev := jaccard(prevKeys, currKeys)
		sharedAnchor, jacAnchor := jaccard(curTB.anchorKeys, currKeys)
		prevSus := prev.Eval.Kind == CrewVerdictSuspected
		currSus := curr.Eval.Kind == CrewVerdictSuspected
		departedPrev := len(prevKeys) - sharedPrev
		// Pure short-gap roster expansion (e.g. 2p -> 4p/5p within 30m with 0 departures) stays in one table.
		isPureExpansion := !gapUnknown && gapMs < 30*60*1000 && departedPrev == 0 && sharedPrev >= 1 && len(currKeys) > len(prevKeys)

		splitReason := ""
		switch {
		case prev.IsCustom != curr.IsCustom:
			if curr.IsCustom {
				splitReason = "玩法切换：匹配车队 → 自定义内战"
			} else {
				splitReason = "玩法切换：自定义内战 → 匹配车队"
			}
			if !gapUnknown && gapMs >= 30*60*1000 {
				splitReason = fmt.Sprintf("距上一桌间隔 %s · %s", formatTableGap(gapMs), splitReason)
			}
		case !gapUnknown && gapMs >= tableSplitHardGapMs:
			if jacPrev < 1.0 {
				changedDesc := describeRosterDelta(prevKeys, currKeys, sharedPrev)
				splitReason = fmt.Sprintf("距上一桌间隔 %s · %s", formatTableGap(gapMs), changedDesc)
			} else {
				splitReason = fmt.Sprintf("距上一桌间隔 %s（超过 2 小时已散场重开）", formatTableGap(gapMs))
			}
		case sharedPrev == 0:
			if !gapUnknown && gapMs >= 15*60*1000 {
				splitReason = fmt.Sprintf("距上一桌间隔 %s · 同玩队友完全更换（0 人重合）", formatTableGap(gapMs))
			} else {
				splitReason = "同玩队友完全更换（0 人重合），已换桌开黑"
			}
		case prevSus != currSus:
			splitReason = "车队确认级别不同（已确认车队 ↔ 疑似车友）"
		case !gapUnknown && gapMs >= tableSplitSoftGapMs && jacPrev < 1.0:
			splitReason = fmt.Sprintf("距上一桌间隔 %s · %s", formatTableGap(gapMs), describeRosterDelta(prevKeys, currKeys, sharedPrev))
		case !gapUnknown && damage.GameNightDate(time.UnixMilli(prevEndMs)) != damage.GameNightDate(time.UnixMilli(curr.CreatedAtMs)) && gapMs >= tableSplitSoftGapMs:
			splitReason = fmt.Sprintf("跨游戏日重开新桌（间隔 %s）", formatTableGap(gapMs))
		case jacPrev < tableMinPrevJaccard && !isPureExpansion:
			splitReason = fmt.Sprintf("%s（队友重合度 %d%% < 45%%）", describeRosterDelta(prevKeys, currKeys, sharedPrev), int(jacPrev*100+0.5))
		case jacAnchor < tableMinAnchorJaccard && sharedAnchor < minAnchorSharedRequired(len(curTB.anchorKeys)) && !isPureExpansion:
			splitReason = fmt.Sprintf("连续换人已偏离初始阵容（与开桌阵容仅 %d 人重合）", sharedAnchor)
		}

		if splitReason != "" {
			tb := &tableBuilder{
				games:       []tableCandidate{curr},
				splitReason: splitReason,
				memberFreq:  make(map[string]int),
				memberName:  make(map[string]string),
				anchorKeys:  currKeys,
			}
			for _, cm := range curr.CrewMembers {
				if cm.PersonKey != "" {
					tb.memberFreq[cm.PersonKey]++
					if cm.DisplayName != "" {
						tb.memberName[cm.PersonKey] = cm.DisplayName
					}
				}
			}
			builders = append(builders, tb)
			continue
		}

		// Merge into current table
		curTB.games = append(curTB.games, curr)
		if isPureExpansion {
			// Monotonic superset expansion (0 departures, short gap): lock the expanded squad as the new anchor
			// so a subsequent 1-sub change on the full squad won't be misjudged against the initial 2-man subset.
			curTB.anchorKeys = currKeys
		}
		if !gapUnknown {
			curTB.gapsMin = append(curTB.gapsMin, int((gapMs+30000)/60000))
		}
		for _, cm := range curr.CrewMembers {
			if cm.PersonKey != "" {
				curTB.memberFreq[cm.PersonKey]++
				if cm.DisplayName != "" {
					curTB.memberName[cm.PersonKey] = cm.DisplayName
				}
			}
		}
	}

	// Materialize summaries in newest-first order (Table #1 = newest confirmed table) while keeping GameIDs oldest -> newest.
	tables = make([]RecentTableSummary, 0, len(builders))
	for bi := len(builders) - 1; bi >= 0; bi-- {
		tb := builders[bi]
		first := tb.games[0]
		last := tb.games[len(tb.games)-1]

		validCount := 0
		remakeCount := 0
		validMemberFreq := make(map[string]int, len(tb.memberFreq))
		peakCrew := 1
		importedCnt := 0
		archivedCnt := 0
		hasFriend := false
		hasAcq := false
		hasLobby := false
		isCustom := false
		isSuspected := true
		queueFreq := make(map[string]int)
		gameIDs := make([]string, 0, len(tb.games))

		for _, g := range tb.games {
			gameIDs = append(gameIDs, g.GameID)
			if g.IsRemake {
				remakeCount++
			} else {
				validCount++
				for _, cm := range g.CrewMembers {
					if cm.PersonKey != "" {
						validMemberFreq[cm.PersonKey]++
					}
				}
			}
			if g.Eval.CrewSize > peakCrew {
				peakCrew = g.Eval.CrewSize
			}
			if g.AlreadyImported {
				importedCnt++
			}
			if g.ArchivedDate != "" {
				archivedCnt++
			}
			if g.IsCustom {
				isCustom = true
			}
			if g.Eval.Kind != CrewVerdictSuspected {
				isSuspected = false
			}
			switch g.Eval.Source {
			case "L1_lobby":
				hasLobby = true
			case "L3_friends":
				if strings.Contains(g.Eval.BadgeLabel, "好友") {
					hasFriend = true
				} else {
					hasAcq = true
				}
			}
			if g.QueueName != "" {
				queueFreq[g.QueueName]++
			}
		}

		// A session containing ONLY remakes (0 finished games) never completed a real table.
		if validCount == 0 {
			abortedIDs = append(abortedIDs, gameIDs...)
			continue
		}

		startMs := first.CreatedAtMs
		endMs := endMsOf(last)
		dateLabel := ""
		timeRange := ""
		if startMs > 0 {
			st := time.UnixMilli(startMs).Local()
			dateLabel = damage.GameNightDate(st)
			if endMs > startMs {
				et := time.UnixMilli(endMs).Local()
				if st.Format("01-02") == et.Format("01-02") {
					timeRange = fmt.Sprintf("%s %s–%s", st.Format("01-02"), st.Format("15:04"), et.Format("15:04"))
				} else {
					timeRange = fmt.Sprintf("%s %s–%s %s", st.Format("01-02"), st.Format("15:04"), et.Format("01-02"), et.Format("15:04"))
				}
			} else {
				timeRange = st.Format("01-02 15:04")
			}
		}

		idDate := strings.ReplaceAll(dateLabel, "-", "")
		if idDate == "" {
			idDate = "recent"
		}
		tableNum := 0
		tableID := ""
		if isSuspected {
			tableID = fmt.Sprintf("sus_%s_%d", idDate, len(tables)+1)
		} else {
			confirmedCount++
			tableNum = confirmedCount
			tableID = fmt.Sprintf("tbl_%s_%d", idDate, tableNum)
		}
		for _, gid := range gameIDs {
			tableIDByGame[gid] = tableID
		}

		// Pick dominant queue name
		queueName := first.QueueName
		bestQ := 0
		for qn, cnt := range queueFreq {
			if cnt > bestQ {
				bestQ = cnt
				queueName = qn
			}
		}

		// Split teammates into CoreCrew vs SubCrew ordered by appearance count DESC, then name
		type mf struct {
			key  string
			name string
			cnt  int
		}
		allMates := make([]mf, 0, len(tb.memberFreq))
		for k, cnt := range tb.memberFreq {
			nm := tb.memberName[k]
			if nm == "" {
				nm = k
			}
			allMates = append(allMates, mf{key: k, name: nm, cnt: cnt})
		}
		sort.SliceStable(allMates, func(i, j int) bool {
			if allMates[i].cnt != allMates[j].cnt {
				return allMates[i].cnt > allMates[j].cnt
			}
			return allMates[i].name < allMates[j].name
		})
		totalG := len(tb.games)
		coreMin := (totalG + 1) / 2 // ceil(totalG / 2)
		if totalG <= 2 {
			coreMin = totalG
		}
		var coreCrew, subCrew []string
		for _, m := range allMates {
			if m.cnt >= coreMin {
				coreCrew = append(coreCrew, m.name)
			} else {
				subCrew = append(subCrew, m.name)
			}
		}
		if len(coreCrew) == 0 && len(subCrew) > 0 {
			coreCrew = subCrew
			subCrew = nil
		}

		kind := "crew"
		title := fmt.Sprintf("%d人车队 · %s", peakCrew, queueName)
		suggestedMode := string(damage.ModeSolo)
		if isSuspected {
			kind = "suspected"
			title = fmt.Sprintf("疑似车友 (%d人) · %s", peakCrew, queueName)
		} else if isCustom {
			kind = "custom"
			title = fmt.Sprintf("%d人自定义内战 · %s", peakCrew, queueName)
			if peakCrew > 5 {
				suggestedMode = string(damage.ModeCustom10)
			} else if peakCrew == 5 {
				suggestedMode = string(damage.Mode221)
			}
		} else {
			if peakCrew >= 5 {
				suggestedMode = string(damage.Mode221)
			}
		}

		allFullAttendance := len(allMates) > 0 && validCount > 0
		for _, m := range allMates {
			if validMemberFreq[m.key] != validCount || m.cnt != totalG {
				allFullAttendance = false
				break
			}
		}

		evidence := buildTableEvidenceLabel(kind, hasLobby, hasFriend, hasAcq, validCount, allFullAttendance)
		mergeNote := buildTableMergeNote(kind, validCount, remakeCount, tb.gapsMin, allFullAttendance, len(subCrew))

		tables = append(tables, RecentTableSummary{
			ID:            tableID,
			TableNumber:   tableNum,
			Kind:          kind,
			Title:         title,
			DateLabel:     dateLabel,
			TimeRange:     timeRange,
			StartMs:       startMs,
			EndMs:         endMs,
			GameCount:     validCount,
			RemakeCount:   remakeCount,
			CrewSize:      peakCrew,
			QueueName:     queueName,
			IsCustom:      isCustom,
			CoreCrew:      coreCrew,
			SubCrew:       subCrew,
			EvidenceLabel: evidence,
			SplitReason:   tb.splitReason,
			MergeNote:     mergeNote,
			GameIDs:       gameIDs,
			ImportedCount: importedCnt,
			ArchivedCount: archivedCnt,
			SuggestedMode: suggestedMode,
		})
	}

	return tables, confirmedCount, soloIDs, abortedIDs, tableIDByGame
}

func minAnchorSharedRequired(anchorSize int) int {
	if anchorSize >= 3 {
		return 2
	}
	return 1
}

func describeRosterDelta(prev, curr map[string]bool, shared int) string {
	departed := len(prev) - shared
	joined := len(curr) - shared
	if departed > 0 && departed == joined {
		return fmt.Sprintf("更换了 %d 位队友", departed)
	}
	parts := make([]string, 0, 2)
	if departed > 0 {
		parts = append(parts, fmt.Sprintf("%d 人离桌", departed))
	}
	if joined > 0 {
		parts = append(parts, fmt.Sprintf("%d 人新进", joined))
	}
	if len(parts) == 0 {
		return "队友变动"
	}
	return strings.Join(parts, "、")
}

func formatTableGap(gapMs int64) string {
	mins := int((gapMs + 30000) / 60000)
	if mins < 60 {
		if mins <= 1 {
			return "1 分钟"
		}
		return fmt.Sprintf("%d 分钟", mins)
	}
	days := mins / (24 * 60)
	rem := mins % (24 * 60)
	hours := rem / 60
	m := rem % 60
	if days > 0 {
		if hours > 0 {
			return fmt.Sprintf("%d 天 %d 小时", days, hours)
		}
		return fmt.Sprintf("%d 天", days)
	}
	if m == 0 {
		return fmt.Sprintf("%d 小时", hours)
	}
	return fmt.Sprintf("%d 小时 %d 分", hours, m)
}

func buildTableEvidenceLabel(kind string, hasLobby, hasFriend, hasAcq bool, validGames int, allFullAttendance bool) string {
	switch kind {
	case "custom":
		if validGames >= 2 && allFullAttendance {
			return fmt.Sprintf("自定义内战 · %d 局全员重合", validGames)
		}
		return "自定义内战房间"
	case "suspected":
		if validGames >= 2 {
			return fmt.Sprintf("非好友连同 %d 场（待确认）", validGames)
		}
		return "疑似车友（单局偶遇 · 待确认）"
	default:
		parts := make([]string, 0, 2)
		if hasLobby {
			parts = append(parts, "实时大厅铁证")
		} else if hasFriend {
			parts = append(parts, "含好友")
		} else if hasAcq {
			parts = append(parts, "熟人簿")
		} else {
			parts = append(parts, "近期共现识别")
		}
		if validGames >= 2 && allFullAttendance {
			parts = append(parts, fmt.Sprintf("%d 局零换人", validGames))
		}
		return strings.Join(parts, " · ")
	}
}

func buildTableMergeNote(kind string, validGames, remakeGames int, gapsMin []int, allFullAttendance bool, subCount int) string {
	if validGames <= 1 && remakeGames == 0 {
		if kind == "suspected" {
			return "单局疑似车友（待确认）"
		}
		return "单局开黑"
	}
	minGap, maxGap := 0, 0
	for i, g := range gapsMin {
		if i == 0 || g < minGap {
			minGap = g
		}
		if g > maxGap {
			maxGap = g
		}
	}
	gapTxt := ""
	if len(gapsMin) > 0 {
		if minGap == maxGap {
			gapTxt = fmt.Sprintf("局间间隔约 %d 分钟", maxGap)
		} else {
			gapTxt = fmt.Sprintf("局间间隔 %d–%d 分钟", minGap, maxGap)
		}
	}
	gamesTxt := fmt.Sprintf("%d 局连排", validGames)
	if remakeGames > 0 {
		gamesTxt = fmt.Sprintf("有效 %d 局 + 重开 %d 局", validGames, remakeGames)
	}
	rosterTxt := "阵容 100% 相同"
	if !allFullAttendance {
		if subCount > 0 {
			rosterTxt = fmt.Sprintf("核心连排（含 %d 位中途替补）", subCount)
		} else {
			rosterTxt = "核心连排（中途增减员）"
		}
	}
	if gapTxt != "" {
		return fmt.Sprintf("%s · %s · %s", gamesTxt, rosterTxt, gapTxt)
	}
	return fmt.Sprintf("%s · %s", gamesTxt, rosterTxt)
}

// ImportTable imports an entire detected table's games in chronological order (oldest -> newest).
// If archiveCurrentFirst is true and tonight's ledger already has games, the current table is archived
// to 「按日期」 first so two tables never cross-contaminate settlements.
func (e *Engine) ImportTable(ctx context.Context, gameIDs []string, archiveCurrentFirst bool, mode damage.Mode) (*ImportTableResult, error) {
	cleaned := make([]string, 0, len(gameIDs))
	seen := make(map[string]bool, len(gameIDs))
	for _, raw := range gameIDs {
		gid := strings.TrimSpace(raw)
		if gid == "" || gid == "0" || seen[gid] {
			continue
		}
		seen[gid] = true
		cleaned = append(cleaned, gid)
	}
	if len(cleaned) == 0 {
		return nil, fmt.Errorf("没有可导入的对局编号")
	}

	e.mu.RLock()
	client := e.lcuClient
	e.mu.RUnlock()
	if client == nil {
		return nil, fmt.Errorf("未检测到运行中的英雄联盟客户端，请先启动并登录游戏客户端")
	}

	// Exit Demo Mode first so archive checks and existing-round checks operate on real persisted state.
	e.damage.ExitDemo()

	preExisting := make(map[string]bool)
	for _, r := range e.damage.Snapshot().History {
		if r.GameID != "" {
			preExisting[r.GameID] = true
		}
	}
	hasImportable := false
	for _, gid := range cleaned {
		if preExisting[gid] {
			continue
		}
		if _, archived := e.damage.ArchivedGameDate(gid); archived {
			continue
		}
		hasImportable = true
		break
	}

	if archiveCurrentFirst && hasImportable && len(e.damage.Snapshot().History) > 0 {
		if err := e.damage.ResetTonight(); err != nil {
			return nil, fmt.Errorf("归档当前桌失败，已取消导入：%w", err)
		}
		e.ClearLastIngestForGame("")
	}

	var modeOverride damage.Mode
	if mode == damage.Mode221 || mode == damage.Mode22 || mode == damage.ModeSolo || mode == damage.ModeCustom10 {
		modeOverride = mode
	}

	// Ensure L3/L4 cache is warm before importing so crew-stranger stripping is accurate on every round,
	// WITHOUT overwriting recentGameOrder (so importing a 1–2 game table never collapses the full L4 window).
	e.warmCoplayRecordsOnly(ctx, client, cleaned, 2500*time.Millisecond)

	res := &ImportTableResult{}
	existingNow := make(map[string]bool)
	for _, r := range e.damage.Snapshot().History {
		if r.GameID != "" {
			existingNow[r.GameID] = true
		}
	}

	for _, gid := range cleaned {
		if existingNow[gid] {
			res.SkippedImported++
			continue
		}
		if _, archived := e.damage.ArchivedGameDate(gid); archived {
			res.SkippedArchived++
			continue
		}
		p, err := e.pullMatchByIDWithMode(ctx, gid, modeOverride)
		if err != nil {
			res.FailedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", gid, err))
			continue
		}
		if p != nil {
			res.ImportedCount++
			existingNow[gid] = true
		}
	}

	snap := e.damage.Snapshot()
	if snap.ActiveRound != nil && snap.ActiveRound.Mode != "" {
		res.Mode = snap.ActiveRound.Mode
	} else if snap.EffectiveMode != "" {
		res.Mode = snap.EffectiveMode
	} else {
		res.Mode = snap.Mode
	}
	res.Damage = snap

	if res.ImportedCount > 0 {
		e.addLog("ok", fmt.Sprintf("已整桌导入 %d 局战绩（跳过已导入 %d 局、已存档 %d 局）", res.ImportedCount, res.SkippedImported, res.SkippedArchived))
	}
	e.syncHUD()
	return res, nil
}

// extractEvalTableMembers builds remark-aware non-self teammate identities from a match's CrewEvaluation
// and L4 coplay record for clean table clustering.
func (e *Engine) extractEvalTableMembers(ev CrewEvaluation, rec *lcu.MatchCoplayRecord) []tableMember {
	if rec == nil {
		return nil
	}
	seen := make(map[string]bool)
	out := make([]tableMember, 0, len(rec.CoPlayers))

	addMember := func(puuid, rawName string) {
		disp, pkey := e.damage.ResolveDisplayAndPersonKey(puuid, rawName)
		if pkey == "" {
			pkey = "name:" + normCrewName(rawName)
		}
		if disp == "" {
			disp = displayShortName(rawName)
		}
		if pkey == "" || seen[pkey] {
			return
		}
		seen[pkey] = true
		out = append(out, tableMember{
			PUUID:       lcu.CleanPUUID(puuid),
			DisplayName: disp,
			PersonKey:   pkey,
		})
	}

	switch ev.Kind {
	case CrewVerdictCustom:
		for _, cm := range rec.CoPlayers {
			addMember(cm.PUUID, cm.DisplayName)
		}
	case CrewVerdictConfirmed:
		// Two-pass PUUID-first name claiming prevents a duplicate-name stranger from entering table CrewMembers.
		matched := make([]bool, len(rec.CoPlayers))
		claimedNames := make(map[string]bool, len(rec.CoPlayers))
		for i, cm := range rec.CoPlayers {
			pu := lcu.CleanPUUID(cm.PUUID)
			if pu != "" && ev.CrewPUUIDs[pu] {
				matched[i] = true
				if nk := normCrewName(cm.DisplayName); nk != "" {
					claimedNames[nk] = true
				}
				addMember(pu, cm.DisplayName)
			}
		}
		for i, cm := range rec.CoPlayers {
			if matched[i] {
				continue
			}
			pu := lcu.CleanPUUID(cm.PUUID)
			nk := normCrewName(cm.DisplayName)
			if nk != "" && ev.CrewNames[nk] && !claimedNames[nk] && (pu == "" || len(ev.CrewPUUIDs) == 0) {
				claimedNames[nk] = true
				addMember(pu, cm.DisplayName)
			}
		}
	case CrewVerdictSuspected:
		for _, sr := range ev.SuspectedRefs {
			addMember(sr.PUUID, sr.Name)
		}
	}
	return out
}
