package lcu

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"hex-aram-assistant/internal/cloud"
)

// BannedHextechAugments maps the 3 exact ARAM banned Hextech augments.
var BannedHextechAugments = map[int]struct {
	APIName string
	CNName  string
	Tier    string
}{
	1025: {APIName: "ARAM_DiveBomber", CNName: "俯冲轰炸", Tier: "银色"},
	1310: {APIName: "ARAM_ClownCollege", CNName: "小丑学院", Tier: "棱彩"},
	2032: {APIName: "FishBait", CNName: "鲨鱼诱饵", Tier: "金色"},
}

// ARAMQueueIDs lists the counted ARAM / Hextech ARAM queues (checked against the client's queue table);
// it is only consulted when a payload carries no gameMode. Bots / 1v1 are in notCountedAramQueues.
var ARAMQueueIDs = map[int]bool{
	450:  true, // 极地大乱斗
	720:  true, // 极地大乱斗 冠军杯赛
	721:  true, // 极地大乱斗 冠军杯赛
	4450: true, // 极地大乱斗 (新地图版)
	4451: true, // 极地大乱斗 (新地图版)
	2400: true, // 海克斯大乱斗 (KIWI)
	2401: true,
	2410: true, // 海克斯大乱斗 巅峰赛
	2450: true, // 海克斯大乱斗 经典模式版 (KIWI_JADE)
	3200: true, // 嚎哭深渊 自选 自定义
	3210: true, // 嚎哭深渊 征召 自定义
	3220: true, // 嚎哭深渊 全随机 自定义
	3230: true, // 嚎哭深渊 比赛征召 自定义
	3240: true, // 海克斯大乱斗 自定义
	3270: true, // 海克斯大乱斗 自定义 (KIWI)
	3280: true, // 海克斯大乱斗 经典模式版 自定义 (KIWI_JADE)
}

// FloorEntry holds one teammate's 1F-5F position captured in ChampSelect.
type FloorEntry struct {
	Floor        int    `json:"floor"`
	CellID       int    `json:"cellId"`
	SummonerID   int64  `json:"summonerId,omitempty"`
	PUUID        string `json:"puuid,omitempty"`
	SummonerName string `json:"summonerName,omitempty"`
	TagLine      string `json:"tagLine,omitempty"`
	ChampionID   int    `json:"championId,omitempty"`
	ChampionName string `json:"championName,omitempty"`
}

// FloorSnapshot stores the 1F-5F floor ordering captured during ChampSelect.
type FloorSnapshot struct {
	Entries      []FloorEntry
	byPUUID      map[string]int
	bySummonerID map[int64]int
	byFullID     map[string]int
	byName       map[string]int
	nameCounts   map[string]int
	byChampID    map[int]int
	byChampName  map[string]int
}

func normalizeMatchKey(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.Index(s, "#"); idx > 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

// ExtractChampSelectFloors parses `/lol-champ-select/v1/session` into a 1F-5F FloorSnapshot.
func ExtractChampSelectFloors(session map[string]any, champs *ChampionLookup) *FloorSnapshot {
	if session == nil {
		return nil
	}
	rawTeam, ok := session["myTeam"].([]any)
	if !ok || len(rawTeam) == 0 {
		return nil
	}

	entries := make([]FloorEntry, 0, len(rawTeam))
	for _, item := range rawTeam {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cellID := safeInt(m["cellId"])
		sid := safeInt64(m["summonerId"])
		puuid := CleanPUUID(asString(m["puuid"]))
		champID := safeInt(m["championId"])
		if champID == 0 {
			champID = safeInt(m["championPickIntent"])
		}
		name := strings.TrimSpace(firstNonEmpty(
			asString(m["gameName"]),
			asString(m["riotIdGameName"]),
			asString(m["summonerName"]),
		))
		tagLine := strings.TrimSpace(firstNonEmpty(
			asString(m["tagLine"]),
			asString(m["gameTag"]),
			asString(m["riotIdTagLine"]),
			asString(m["riotIdTagline"]),
		))
		if hashIdx := strings.Index(name, "#"); hashIdx > 0 {
			if tagLine == "" {
				tagLine = strings.TrimSpace(name[hashIdx+1:])
			}
			name = strings.TrimSpace(name[:hashIdx])
		}
		champName := ""
		if champID > 0 && champs != nil {
			champName = champs.Lookup(champID)
		}
		entries = append(entries, FloorEntry{
			CellID:       cellID,
			SummonerID:   sid,
			PUUID:        puuid,
			SummonerName: name,
			TagLine:      tagLine,
			ChampionID:   champID,
			ChampionName: champName,
		})
	}
	if len(entries) == 0 {
		return nil
	}

	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].CellID < entries[j].CellID
	})

	return RebuildFloorSnapshot(entries)
}

// RebuildFloorSnapshot assigns 1-based floors in slice order and builds all lookup indices.
func RebuildFloorSnapshot(entries []FloorEntry) *FloorSnapshot {
	if len(entries) == 0 {
		return nil
	}
	copied := make([]FloorEntry, len(entries))
	copy(copied, entries)
	snap := &FloorSnapshot{
		byPUUID:      make(map[string]int, len(copied)),
		bySummonerID: make(map[int64]int, len(copied)),
		byFullID:     make(map[string]int, len(copied)),
		byName:       make(map[string]int, len(copied)),
		nameCounts:   make(map[string]int, len(copied)),
		byChampID:    make(map[int]int, len(copied)),
		byChampName:  make(map[string]int, len(copied)),
	}
	for i := range copied {
		floor := i + 1
		copied[i].Floor = floor
		e := copied[i]
		if e.PUUID != "" {
			snap.byPUUID[e.PUUID] = floor
		}
		if e.SummonerID > 0 {
			snap.bySummonerID[e.SummonerID] = floor
		}
		if nk := normalizeMatchKey(e.SummonerName); nk != "" {
			snap.byName[nk] = floor
			snap.nameCounts[nk]++
			if e.TagLine != "" {
				snap.byFullID[nk+"#"+strings.ToLower(strings.TrimSpace(e.TagLine))] = floor
			}
		}
		if e.ChampionID > 0 {
			snap.byChampID[e.ChampionID] = floor
		}
		if ck := strings.ToLower(strings.TrimSpace(e.ChampionName)); ck != "" {
			snap.byChampName[ck] = floor
		}
	}
	snap.Entries = copied
	return snap
}

// ExtractSessionTeamFloors derives a fallback 1F-5F FloorSnapshot from `/lol-gameflow/v1/session`
// (`gameData.teamOne` / `gameData.teamTwo`) when the assistant launches after ChampSelect ended
// (e.g. during GameStart or InProgress). Preserves team slot order (1..5) and backfills championId
// from `gameData.playerChampionSelections` when absent on the team entry.
func ExtractSessionTeamFloors(sess map[string]any, localPUUID string, localSummonerID int64, champs *ChampionLookup) *FloorSnapshot {
	if sess == nil {
		return nil
	}
	gd := asMap(sess["gameData"])
	if gd == nil {
		return nil
	}
	localPUUID = CleanPUUID(localPUUID)
	if localPUUID == "" && localSummonerID <= 0 {
		return nil
	}

	champByPUUID := make(map[string]int)
	champByInternal := make(map[string]int)
	for _, rawSel := range asSlice(gd["playerChampionSelections"]) {
		sel := asMap(rawSel)
		if sel == nil {
			continue
		}
		cid := safeInt(sel["championId"])
		if cid <= 0 {
			continue
		}
		if pu := CleanPUUID(asString(sel["puuid"])); pu != "" {
			champByPUUID[pu] = cid
		}
		if in := strings.ToLower(strings.TrimSpace(asString(sel["summonerInternalName"]))); in != "" {
			champByInternal[in] = cid
		}
	}

	parseTeam := func(raw []any) ([]FloorEntry, bool) {
		entries := make([]FloorEntry, 0, len(raw))
		hasLocal := false
		for idx, item := range raw {
			m := asMap(item)
			if m == nil || asBool(m["isBot"]) || asBool(m["botPlayer"]) {
				continue
			}
			rawPU := strings.TrimSpace(asString(m["puuid"]))
			pu := CleanPUUID(rawPU)
			sid := safeInt64(m["summonerId"])
			if rawPU == EmptyPUUID && sid == 0 {
				continue
			}
			if (localPUUID != "" && pu == localPUUID) || (localSummonerID > 0 && sid == localSummonerID) {
				hasLocal = true
			}
			name := strings.TrimSpace(firstNonEmpty(
				asString(m["riotIdGameName"]),
				asString(m["gameName"]),
				asString(m["summonerName"]),
			))
			tagLine := strings.TrimSpace(firstNonEmpty(
				asString(m["riotIdTagLine"]),
				asString(m["riotIdTagline"]),
				asString(m["tagLine"]),
				asString(m["gameTag"]),
			))
			if hashIdx := strings.Index(name, "#"); hashIdx > 0 {
				if tagLine == "" {
					tagLine = strings.TrimSpace(name[hashIdx+1:])
				}
				name = strings.TrimSpace(name[:hashIdx])
			}
			champID := safeInt(m["championId"])
			if champID <= 0 && pu != "" {
				champID = champByPUUID[pu]
			}
			if champID <= 0 {
				if in := strings.ToLower(strings.TrimSpace(asString(m["summonerInternalName"]))); in != "" {
					champID = champByInternal[in]
				}
			}
			champName := ""
			if champID > 0 && champs != nil {
				champName = champs.Lookup(champID)
			}
			entries = append(entries, FloorEntry{
				CellID:       idx,
				SummonerID:   sid,
				PUUID:        pu,
				SummonerName: name,
				TagLine:      tagLine,
				ChampionID:   champID,
				ChampionName: champName,
			})
		}
		return entries, hasLocal
	}

	var chosen []FloorEntry
	if t1, ok := parseTeam(asSlice(gd["teamOne"])); ok && len(t1) >= 2 && len(t1) <= 5 {
		chosen = t1
	} else if t2, ok := parseTeam(asSlice(gd["teamTwo"])); ok && len(t2) >= 2 && len(t2) <= 5 {
		chosen = t2
	}
	if len(chosen) == 0 {
		return nil
	}
	return RebuildFloorSnapshot(chosen)
}

func fullRiotKeyFromName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	idx := strings.Index(s, "#")
	if idx <= 0 || idx+1 >= len(s) {
		return ""
	}
	gn := strings.TrimSpace(s[:idx])
	tl := strings.TrimSpace(s[idx+1:])
	if gn == "" || tl == "" {
		return ""
	}
	return gn + "#" + tl
}

// ResolveFloor finds the captured 1F-5F floor for a player by strongest available identifier.
func (f *FloorSnapshot) ResolveFloor(puuid string, summonerID int64, name string, champID int, champName string) int {
	if f == nil {
		return 0
	}
	cp := CleanPUUID(puuid)
	if cp != "" {
		if fl, ok := f.byPUUID[cp]; ok {
			return fl
		}
	}
	if summonerID > 0 {
		if fl, ok := f.bySummonerID[summonerID]; ok {
			return fl
		}
	}
	fullKey := fullRiotKeyFromName(name)
	if fullKey != "" {
		if fl, ok := f.byFullID[fullKey]; ok {
			return fl
		}
	}
	if nk := normalizeMatchKey(name); nk != "" && f.nameCounts[nk] <= 1 {
		if fl, ok := f.byName[nk]; ok {
			// Guard against cross-PUUID / cross-TagLine match on duplicate names
			if fl >= 1 && fl <= len(f.Entries) {
				fe := f.Entries[fl-1]
				if cp != "" && fe.PUUID != "" && fe.PUUID != cp {
					fl = 0
				} else if fullKey != "" && fe.TagLine != "" && fullKey != normalizeMatchKey(fe.SummonerName)+"#"+strings.ToLower(strings.TrimSpace(fe.TagLine)) {
					fl = 0
				}
			}
			if fl > 0 {
				return fl
			}
		}
	}
	if champID > 0 {
		if fl, ok := f.byChampID[champID]; ok {
			return fl
		}
	}
	if ck := strings.ToLower(strings.TrimSpace(champName)); ck != "" {
		if fl, ok := f.byChampName[ck]; ok {
			return fl
		}
	}
	return 0
}

func isEmptyFieldValue(v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) == ""
	case json.Number:
		s := strings.TrimSpace(x.String())
		return s == "" || s == "0"
	case float64:
		return x == 0
	case int:
		return x == 0
	case int64:
		return x == 0
	case []any:
		return len(x) == 0
	}
	return false
}

// UnwrapEogPayload normalizes both `/lol-end-of-game/v1/eog-stats-block` and
// `/lol-end-of-game/v1/gameclient-eog-stats-block` (which wraps fields under `statsBlock`
// and may carry `statsBlock.players[].augmentPlatformIds` & `queueId`).
func UnwrapEogPayload(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	sb := asMap(raw["statsBlock"])
	if sb == nil {
		return raw
	}
	merged := make(map[string]any, len(raw)+len(sb))
	for k, v := range raw {
		merged[k] = v
	}
	for k, v := range sb {
		if existing, exists := merged[k]; !exists || isEmptyFieldValue(existing) {
			merged[k] = v
		}
	}

	// If teams are missing, synthesize Blue/Red teams from statsBlock.players
	rawTeams := asSlice(merged["teams"])
	sbPlayers := asSlice(sb["players"])
	if len(sbPlayers) == 0 {
		sbPlayers = asSlice(raw["players"])
	}
	if len(rawTeams) == 0 && len(sbPlayers) > 0 {
		teamMap := make(map[int][]any)
		teamOrder := make([]int, 0, 2)
		for _, rp := range sbPlayers {
			pl := asMap(rp)
			if pl == nil {
				continue
			}
			tid := safeInt(pl["teamId"])
			if tid == 0 {
				tid = 100
			}
			if _, ok := teamMap[tid]; !ok {
				teamOrder = append(teamOrder, tid)
			}
			teamMap[tid] = append(teamMap[tid], pl)
		}
		sort.Ints(teamOrder)
		synth := make([]any, 0, len(teamOrder))
		for _, tid := range teamOrder {
			synth = append(synth, map[string]any{
				"teamId":  tid,
				"players": teamMap[tid],
			})
		}
		merged["teams"] = synth
	} else if len(rawTeams) > 0 && len(sbPlayers) > 0 {
		// Merge augmentPlatformIds from statsBlock.players onto matching teams[].players[]
		// strictly enforcing PUUID / SummonerID / TeamID / ChampionID compatibility so an
		// enemy player sharing the same gameName never cross-contaminates allies' banned augments.
		type sbAugEntry struct {
			puuid     string
			sid       int64
			teamID    int
			champID   int
			exactName string
			normName  string
			aids      []any
		}
		sbEntries := make([]sbAugEntry, 0, len(sbPlayers))
		for _, rp := range sbPlayers {
			pl := asMap(rp)
			if pl == nil {
				continue
			}
			aids := asSlice(pl["augmentPlatformIds"])
			if len(aids) == 0 {
				aids = asSlice(pl["augments"])
			}
			gn := strings.TrimSpace(firstNonEmpty(asString(pl["riotIdGameName"]), asString(pl["summonerName"])))
			tl := strings.TrimSpace(firstNonEmpty(asString(pl["riotIdTagLine"]), asString(pl["riotIdTagline"])))
			exact := strings.ToLower(gn)
			if tl != "" && exact != "" && !strings.Contains(exact, "#") {
				exact = strings.ToLower(gn + "#" + tl)
			}
			sbEntries = append(sbEntries, sbAugEntry{
				puuid:     CleanPUUID(asString(pl["puuid"])),
				sid:       safeInt64(pl["summonerId"]),
				teamID:    safeInt(pl["teamId"]),
				champID:   safeInt(pl["championId"]),
				exactName: exact,
				normName:  normalizeMatchKey(gn),
				aids:      aids,
			})
		}
		hasAnySBAug := false
		for _, sbe := range sbEntries {
			if len(sbe.aids) > 0 {
				hasAnySBAug = true
				break
			}
		}
		if hasAnySBAug {
			clonedTeams := make([]any, 0, len(rawTeams))
			for _, rt := range rawTeams {
				team := asMap(rt)
				if team == nil {
					clonedTeams = append(clonedTeams, rt)
					continue
				}
				teamCopy := make(map[string]any, len(team))
				for k, v := range team {
					teamCopy[k] = v
				}
				teamID := safeInt(team["teamId"])
				origPlayers := asSlice(team["players"])
				if len(origPlayers) > 0 {
					clonedPlayers := make([]any, 0, len(origPlayers))
					for _, rp := range origPlayers {
						pl := asMap(rp)
						if pl == nil || len(asSlice(pl["augmentPlatformIds"])) > 0 {
							clonedPlayers = append(clonedPlayers, rp)
							continue
						}
						plPU := CleanPUUID(asString(pl["puuid"]))
						plSID := safeInt64(pl["summonerId"])
						plTeam := safeInt(pl["teamId"])
						if plTeam == 0 {
							plTeam = teamID
						}
						plChamp := safeInt(pl["championId"])
						plGN := strings.TrimSpace(firstNonEmpty(asString(pl["riotIdGameName"]), asString(pl["summonerName"])))
						plTL := strings.TrimSpace(firstNonEmpty(asString(pl["riotIdTagLine"]), asString(pl["riotIdTagline"])))
						plExact := strings.ToLower(plGN)
						if plTL != "" && plExact != "" && !strings.Contains(plExact, "#") {
							plExact = strings.ToLower(plGN + "#" + plTL)
						}
						plNorm := normalizeMatchKey(plGN)

						compat := func(s sbAugEntry) bool {
							if plPU != "" && s.puuid != "" && plPU != s.puuid {
								return false
							}
							if plSID > 0 && s.sid > 0 && plSID != s.sid {
								return false
							}
							if plTeam > 0 && s.teamID > 0 && plTeam != s.teamID {
								return false
							}
							if plChamp > 0 && s.champID > 0 && plChamp != s.champID {
								return false
							}
							if pf, sf := fullRiotKeyFromName(plExact), fullRiotKeyFromName(s.exactName); pf != "" && sf != "" && pf != sf {
								return false
							}
							return true
						}

						var aids []any
						matchedStrong := false
						if plPU != "" {
							for _, s := range sbEntries {
								if s.puuid == plPU {
									aids = s.aids
									matchedStrong = true
									break
								}
							}
						}
						if !matchedStrong && plSID > 0 {
							for _, s := range sbEntries {
								if s.sid == plSID && compat(s) {
									aids = s.aids
									matchedStrong = true
									break
								}
							}
						}
						if !matchedStrong && plTeam > 0 && plChamp > 0 {
							for _, s := range sbEntries {
								if s.teamID == plTeam && s.champID == plChamp && compat(s) && len(s.aids) > 0 {
									aids = s.aids
									matchedStrong = true
									break
								}
							}
						}
						if !matchedStrong && plExact != "" && strings.Contains(plExact, "#") {
							for _, s := range sbEntries {
								if s.exactName == plExact && compat(s) {
									aids = s.aids
									matchedStrong = true
									break
								}
							}
						}
						if !matchedStrong && plNorm != "" {
							var hits []sbAugEntry
							for _, s := range sbEntries {
								if s.normName == plNorm && compat(s) && len(s.aids) > 0 {
									hits = append(hits, s)
								}
							}
							if len(hits) == 1 {
								aids = hits[0].aids
							}
						}
						if len(aids) > 0 {
							plCopy := make(map[string]any, len(pl)+1)
							for k, v := range pl {
								plCopy[k] = v
							}
							plCopy["augmentPlatformIds"] = aids
							clonedPlayers = append(clonedPlayers, plCopy)
						} else {
							clonedPlayers = append(clonedPlayers, rp)
						}
					}
					teamCopy["players"] = clonedPlayers
				}
				clonedTeams = append(clonedTeams, teamCopy)
			}
			merged["teams"] = clonedTeams
		}
	}
	return merged
}

func countPayloadPlayers(game map[string]any) int {
	total := 0
	for _, rt := range asSlice(game["teams"]) {
		if t := asMap(rt); t != nil {
			total += len(asSlice(t["players"]))
		}
	}
	if total == 0 {
		total = len(asSlice(game["participants"]))
	}
	if total == 0 {
		total = len(asSlice(game["players"]))
	}
	return total
}

// GameVerdict says whether a game counts for the damage ledger, and what to call it.
type GameVerdict struct {
	Counted bool   // 极地大乱斗 / 海克斯大乱斗 PvP (incl. Howling Abyss custom rooms)
	Hextech bool   // 海克斯大乱斗 (gameMode KIWI / KIWI_*)
	Known   bool   // the payload says which mode it is (false = cannot tell yet)
	Label   string // 极地大乱斗 / 海克斯大乱斗 / 召唤师峡谷 / 斗魂竞技场 / 极地大乱斗人机 ...
}

// notCountedAramQueues are Howling Abyss queues that are not a real 5v5 PvP ARAM
// (taken from the client's own queue table).
var notCountedAramQueues = map[int]string{
	452:  "极地大乱斗 1v1",
	860:  "极地大乱斗人机",
	861:  "极地大乱斗人机",
	4452: "极地大乱斗人机",
}

var otherModeLabels = map[string]string{
	"CLASSIC":      "召唤师峡谷",
	"SWIFTPLAY":    "召唤师峡谷",
	"CHERRY":       "斗魂竞技场",
	"URF":          "无限火力",
	"ONEFORALL":    "克隆大作战",
	"NEXUSBLITZ":   "极限闪击",
	"ULTBOOK":      "终极魔典",
	"STRAWBERRY":   "无尽狂潮",
	"PRACTICETOOL": "训练模式",
	"TFT":          "云顶之弈",
	"KINGPORO":     "魄罗王",
}

// IsAramFamilyMode reports whether a client gameMode is normal ARAM or Hextech ARAM.
func IsAramFamilyMode(mode string) bool {
	m := strings.ToUpper(strings.TrimSpace(mode))
	return m == "ARAM" || m == "KIWI" || strings.HasPrefix(m, "KIWI_")
}

func isHextechModeName(m string) bool {
	return m == "KIWI" || strings.HasPrefix(m, "KIWI_")
}

func otherModeLabel(m string) string {
	if label, ok := otherModeLabels[m]; ok {
		return label
	}
	if strings.HasPrefix(m, "TUTORIAL") {
		return "新手教程"
	}
	if strings.Contains(m, "URF") {
		return "无限火力"
	}
	return "其他模式（" + m + "）"
}

// ClassifyGameMode judges a game from its gameMode (and map when the mode is missing),
// e.g. for the in-game live data or a lobby.
func ClassifyGameMode(mode string, mapID int) GameVerdict {
	m := strings.ToUpper(strings.TrimSpace(mode))
	switch {
	case isHextechModeName(m):
		return GameVerdict{Counted: true, Hextech: true, Known: true, Label: "海克斯大乱斗"}
	case m == "ARAM":
		return GameVerdict{Counted: true, Known: true, Label: "极地大乱斗"}
	case m != "":
		return GameVerdict{Known: true, Label: otherModeLabel(m)}
	case mapID == 12:
		return GameVerdict{Counted: true, Known: true, Label: "极地大乱斗"}
	case mapID > 0:
		return GameVerdict{Known: true, Label: "其他模式"}
	}
	return GameVerdict{}
}

// ClassifyGame judges an LCU match-history game, match summary or end-of-game payload.
// Only 极地大乱斗 and 海克斯大乱斗 (matchmade, ranked or Howling Abyss custom) count;
// Summoner's Rift (incl. custom 5v5), Arena, URF, bots, ARAM 1v1 and every other mode do not.
func ClassifyGame(game map[string]any) GameVerdict {
	game = UnwrapEogPayload(game)
	if game == nil {
		return GameVerdict{}
	}
	mode := strings.ToUpper(strings.TrimSpace(asString(game["gameMode"])))
	queueID := safeInt(game["queueId"])
	mapID := safeInt(game["mapId"])
	queueType := strings.ToUpper(strings.TrimSpace(asString(game["queueType"])))

	if label, ok := notCountedAramQueues[queueID]; ok {
		return GameVerdict{Known: true, Label: label}
	}
	if strings.Contains(queueType, "BOT") {
		return GameVerdict{Known: true, Label: "极地大乱斗人机"}
	}
	if strings.Contains(queueType, "1X1") {
		return GameVerdict{Known: true, Label: "极地大乱斗 1v1"}
	}
	if mode != "" {
		return ClassifyGameMode(mode, mapID)
	}
	// No gameMode in the payload: trust only unambiguous queue information.
	switch {
	case queueID == 2400 || queueID == 2401 || queueID == 2410 || queueID == 2450 ||
		queueID == 3240 || queueID == 3270 || queueID == 3280 ||
		strings.HasPrefix(queueType, "KIWI") || strings.Contains(queueType, "MAYHEM"):
		return GameVerdict{Counted: true, Hextech: true, Known: true, Label: "海克斯大乱斗"}
	case ARAMQueueIDs[queueID] || strings.HasPrefix(queueType, "ARAM"):
		return GameVerdict{Counted: true, Known: true, Label: "极地大乱斗"}
	case queueID > 0:
		return GameVerdict{Known: true, Label: "其他模式"}
	}
	return ClassifyGameMode("", mapID)
}

// IsHextechQueueOrMode reports whether an LCU game/EOG payload is a counted Hextech ARAM game.
func IsHextechQueueOrMode(game map[string]any) bool {
	v := ClassifyGame(game)
	return v.Counted && v.Hextech
}

// IsAramOrHextechGame reports whether an LCU game/EOG payload counts for the damage ledger
// (see ClassifyGame for exactly which modes).
func IsAramOrHextechGame(game map[string]any) bool {
	return ClassifyGame(game).Counted
}

func detectBannedAugments(summonerName, puuid string, augmentIDs []int) []cloud.BannedAugmentHit {
	var hits []cloud.BannedAugmentHit
	seen := make(map[int]bool)
	cleanPUUID := CleanPUUID(puuid)
	for _, aid := range augmentIDs {
		if info, ok := BannedHextechAugments[aid]; ok && !seen[aid] {
			seen[aid] = true
			hits = append(hits, cloud.BannedAugmentHit{
				SummonerName: summonerName,
				PUUID:        cleanPUUID,
				AugmentID:    aid,
				CNName:       info.CNName,
			})
		}
	}
	return hits
}

func hasEarlySurrenderFlag(m map[string]any) bool {
	if m == nil {
		return false
	}
	return asBool(m["gameEndedInEarlySurrender"]) ||
		safeInt(m["GAME_ENDED_IN_EARLY_SURRENDER"]) > 0 ||
		asBool(m["GAME_ENDED_IN_EARLY_SURRENDER"]) ||
		asBool(m["gameEndedInIGNBSurrender"]) ||
		safeInt(m["GAME_ENDED_IN_IGNB_SURRENDER"]) > 0 ||
		asBool(m["GAME_ENDED_IN_IGNB_SURRENDER"])
}

// IsRemake detects whether an EOG stats block or match-history detail represents an early remake/aborted game.
func IsRemake(payload map[string]any) bool {
	payload = UnwrapEogPayload(payload)
	if payload == nil {
		return false
	}
	if asBool(payload["invalid"]) || asBool(payload["earlySurrenderAccomplished"]) || hasEarlySurrenderFlag(payload) {
		return true
	}
	eogRes := strings.ToLower(strings.TrimSpace(asString(payload["endOfGameResult"])))
	if strings.Contains(eogRes, "abort") || strings.Contains(eogRes, "remake") {
		return true
	}
	if lp := asMap(payload["localPlayer"]); lp != nil {
		if hasEarlySurrenderFlag(lp) || hasEarlySurrenderFlag(asMap(lp["stats"])) {
			return true
		}
	}
	for _, rawTeam := range asSlice(payload["teams"]) {
		team := asMap(rawTeam)
		if team == nil {
			continue
		}
		for _, rawPl := range asSlice(team["players"]) {
			pl := asMap(rawPl)
			if pl == nil {
				continue
			}
			if hasEarlySurrenderFlag(pl) || hasEarlySurrenderFlag(asMap(pl["stats"])) {
				return true
			}
		}
	}
	for _, rawP := range asSlice(payload["participants"]) {
		p := asMap(rawP)
		if p == nil {
			continue
		}
		if hasEarlySurrenderFlag(p) || hasEarlySurrenderFlag(asMap(p["stats"])) {
			return true
		}
	}
	return false
}

// NormalizeEogStatsBlock normalizes `/lol-end-of-game/v1/eog-stats-block` and
// `/lol-end-of-game/v1/gameclient-eog-stats-block` into MatchIngestPayload.
func NormalizeEogStatsBlock(
	eog map[string]any,
	floors *FloorSnapshot,
	champs *ChampionLookup,
	includeAllTeams bool,
) cloud.MatchIngestPayload {
	return NormalizeEogStatsBlockWithLocal(eog, "", 0, floors, champs, includeAllTeams)
}

// NormalizeEogStatsBlockWithLocal normalizes EOG stats blocks using optional localPUUID /
// localSummonerID hints to resolve the local player's team & win/loss even when
// `gameclient-eog-stats-block` omits `localPlayer` and `isPlayerTeam`.
func NormalizeEogStatsBlockWithLocal(
	eog map[string]any,
	localPUUID string,
	localSummonerID int64,
	floors *FloorSnapshot,
	champs *ChampionLookup,
	includeAllTeams bool,
) cloud.MatchIngestPayload {
	eog = UnwrapEogPayload(eog)
	localPUUID = CleanPUUID(localPUUID)
	localPlayer := asMap(eog["localPlayer"])
	localTeamID := safeInt(localPlayer["teamId"])
	var localWin *bool
	lpStats := asMap(localPlayer["stats"])
	if safeInt(lpStats["WIN"]) > 0 || asBool(lpStats["win"]) {
		v := true
		localWin = &v
	} else if safeInt(lpStats["LOSE"]) > 0 || isExplicitFalse(lpStats["win"]) {
		v := false
		localWin = &v
	}

	if localTeamID == 0 {
		for _, rawTeam := range asSlice(eog["teams"]) {
			if team := asMap(rawTeam); team != nil && asBool(team["isPlayerTeam"]) {
				localTeamID = safeInt(team["teamId"])
				break
			}
		}
	}
	if localTeamID == 0 {
		for _, rawTeam := range asSlice(eog["teams"]) {
			team := asMap(rawTeam)
			if team == nil {
				continue
			}
			tid := safeInt(team["teamId"])
			for _, rawPl := range asSlice(team["players"]) {
				pl := asMap(rawPl)
				if pl == nil {
					continue
				}
				pPUUID := CleanPUUID(asString(pl["puuid"]))
				pSID := safeInt64(pl["summonerId"])
				isLocal := asBool(pl["isLocalPlayer"]) || asBool(pl["localPlayer"]) ||
					(localPUUID != "" && pPUUID == localPUUID) ||
					(localSummonerID > 0 && pSID == localSummonerID)
				if isLocal {
					if tid > 0 {
						localTeamID = tid
					} else {
						localTeamID = safeInt(pl["teamId"])
					}
					if localWin == nil {
						st := asMap(pl["stats"])
						if safeInt(st["WIN"]) > 0 || asBool(st["win"]) {
							v := true
							localWin = &v
						} else if safeInt(st["LOSE"]) > 0 || isExplicitFalse(st["win"]) {
							v := false
							localWin = &v
						}
					}
					break
				}
			}
			if localTeamID > 0 {
				break
			}
		}
	}
	isCustom := strings.EqualFold(asString(eog["gameType"]), "CUSTOM_GAME") ||
		strings.EqualFold(asString(eog["queueType"]), "CUSTOM_GAME")
	keepBoth := includeAllTeams || isCustom || localTeamID == 0

	players := make([]cloud.MatchIngestPlayer, 0, 10)
	banned := make([]cloud.BannedAugmentHit, 0)

	for _, rawTeam := range asSlice(eog["teams"]) {
		team := asMap(rawTeam)
		if team == nil {
			continue
		}
		teamID := safeInt(team["teamId"])
		if !keepBoth && localTeamID > 0 && teamID != localTeamID {
			continue
		}
		if localTeamID > 0 && teamID == localTeamID {
			if winVal, ok := team["isWinningTeam"].(bool); ok {
				v := winVal
				localWin = &v
			}
		}

		for _, rawPl := range asSlice(team["players"]) {
			pl := asMap(rawPl)
			if pl == nil || asBool(pl["botPlayer"]) || asBool(pl["isBot"]) {
				continue
			}
			stats := asMap(pl["stats"])
			if localWin == nil && (localTeamID == 0 || teamID == localTeamID) {
				if safeInt(stats["WIN"]) > 0 || asBool(stats["win"]) {
					v := true
					localWin = &v
				} else if safeInt(stats["LOSE"]) > 0 || isExplicitFalse(stats["win"]) {
					v := false
					localWin = &v
				}
			}

			gameName := strings.TrimSpace(firstNonEmpty(
				asString(pl["riotIdGameName"]),
				asString(pl["summonerName"]),
				fmt.Sprintf("玩家%d", len(players)+1),
			))
			tagLine := strings.TrimSpace(firstNonEmpty(
				asString(pl["riotIdTagLine"]),
				asString(pl["riotIdTagline"]),
			))
			displayName := gameName
			if tagLine != "" && !strings.Contains(gameName, "#") {
				displayName = gameName + "#" + tagLine
			}

			puuid := CleanPUUID(asString(pl["puuid"]))
			augments := extractAugmentsFromEog(pl, stats)
			banned = append(banned, detectBannedAugments(displayName, puuid, augments)...)

			champID := safeInt(pl["championId"])
			champName := resolveLocalizedChampionName(champID, asString(pl["championName"]), champs)

			sid := safeInt64(pl["summonerId"])
			floor := 0
			if localTeamID == 0 || teamID == localTeamID {
				floor = floors.ResolveFloor(puuid, sid, displayName, champID, champName)
			}

			players = append(players, cloud.MatchIngestPlayer{
				SummonerName:  displayName,
				PUUID:         puuid,
				ProfileIconID: firstPositiveInt(safeInt(pl["profileIconId"]), safeInt(pl["iconId"])),
				ChampionID:    champID,
				ChampionName:  champName,
				Floor:         floor,
				Team10p:       teamIDToSide(teamID),
				Damage: firstPositiveInt(
					safeInt(stats["TOTAL_DAMAGE_DEALT_TO_CHAMPIONS"]),
					safeInt(stats["totalDamageDealtToChampions"]),
				),
				DamageTaken: firstPositiveInt(
					safeInt(stats["TOTAL_DAMAGE_TAKEN"]),
					safeInt(stats["totalDamageTaken"]),
				),
				Gold: firstPositiveInt(
					safeInt(stats["GOLD_EARNED"]),
					safeInt(stats["goldEarned"]),
				),
				Kills: firstPositiveInt(
					safeInt(stats["CHAMPIONS_KILLED"]),
					safeInt(stats["kills"]),
				),
				Deaths: firstPositiveInt(
					safeInt(stats["NUM_DEATHS"]),
					safeInt(stats["deaths"]),
				),
				Assists: firstPositiveInt(
					safeInt(stats["ASSISTS"]),
					safeInt(stats["assists"]),
				),
				Healing: firstPositiveInt(
					safeInt(stats["TOTAL_HEAL"]),
					safeInt(stats["totalHeal"]),
				),
				Pentakills: firstPositiveInt(
					safeInt(stats["PENTA_KILLS"]),
					safeInt(stats["pentaKills"]),
				),
				Augments: augments,
			})
		}
	}

	// Sort teammates by captured ChampSelect floor when all players on single team have floors
	sortPlayersByFloorIfComplete(players)

	outcome := "win"
	if IsRemake(eog) {
		outcome = "remake"
	} else if isCustom {
		outcome = "custom"
	} else if localWin != nil && !*localWin {
		outcome = "loss"
	}

	queueName := "极地大乱斗"
	if isCustom {
		queueName = "自定义内战"
	} else if IsHextechQueueOrMode(eog) || HasAnyAugments(players) {
		queueName = "海克斯大乱斗"
	}

	return cloud.MatchIngestPayload{
		Source:                 "lcu",
		GameID:                 AsIDString(eog["gameId"]),
		QueueName:              queueName,
		GameDurationSec:        firstPositiveInt(safeInt(eog["gameLength"]), safeInt(eog["gameDuration"])),
		MatchOutcome:           outcome,
		Players:                players,
		BannedAugmentsDetected: banned,
	}
}

func resolveLocalizedChampionName(champID int, rawName string, champs *ChampionLookup) string {
	// Prefer localized Chinese name from LCU champion-summary / built-in map over
	// Riot's internal English alias (e.g. "MonkeyKing" -> "孙悟空").
	if champID > 0 && champs != nil {
		if localized, ok := champs.LookupKnown(champID); ok {
			return localized
		}
	}
	if s := strings.TrimSpace(rawName); s != "" {
		return s
	}
	if champID > 0 && champs != nil {
		return champs.Lookup(champID)
	}
	return ""
}

// NormalizeMatchDetail normalizes `/lol-match-history/v1/games/{gameId}` with full championId -> name resolution.
func NormalizeMatchDetail(
	game map[string]any,
	localPUUID string,
	localSummonerID int64,
	floors *FloorSnapshot,
	champs *ChampionLookup,
	includeAllTeams bool,
) cloud.MatchIngestPayload {
	identities := make(map[int]map[string]any)
	for _, rawEntry := range asSlice(game["participantIdentities"]) {
		entry := asMap(rawEntry)
		if entry == nil {
			continue
		}
		pid := safeInt(entry["participantId"])
		plInfo := asMap(entry["player"])
		if pid > 0 && plInfo != nil {
			identities[pid] = plInfo
		}
	}

	localPUUID = CleanPUUID(localPUUID)
	rawParticipants := asSlice(game["participants"])
	participants := make([]any, len(rawParticipants))
	copy(participants, rawParticipants)
	sort.SliceStable(participants, func(i, j int) bool {
		pi := safeInt(asMap(participants[i])["participantId"])
		pj := safeInt(asMap(participants[j])["participantId"])
		if pi == 0 || pj == 0 || pi == pj {
			return false
		}
		return pi < pj
	})
	localTeamID := 0
	for _, rawP := range participants {
		p := asMap(rawP)
		if p == nil {
			continue
		}
		pid := safeInt(p["participantId"])
		ident := identities[pid]
		puuid := CleanPUUID(firstNonEmpty(asString(p["puuid"]), asString(ident["puuid"])))
		sid := safeInt64(p["summonerId"])
		if sid == 0 && ident != nil {
			sid = safeInt64(ident["summonerId"])
		}
		if (localPUUID != "" && puuid == localPUUID) || (localSummonerID > 0 && sid == localSummonerID) {
			localTeamID = safeInt(p["teamId"])
			break
		}
	}

	isCustom := strings.EqualFold(asString(game["gameType"]), "CUSTOM_GAME")
	keepBoth := includeAllTeams || isCustom || localTeamID == 0

	players := make([]cloud.MatchIngestPlayer, 0, 10)
	banned := make([]cloud.BannedAugmentHit, 0)
	var localWin *bool

	for idx, rawP := range participants {
		p := asMap(rawP)
		if p == nil || asBool(p["botPlayer"]) || asBool(p["isBot"]) {
			continue
		}
		teamID := safeInt(p["teamId"])
		if !keepBoth && localTeamID > 0 && teamID != localTeamID {
			continue
		}

		pid := safeInt(p["participantId"])
		if pid == 0 {
			pid = idx + 1
		}
		ident := identities[pid]
		rawPU := strings.TrimSpace(firstNonEmpty(asString(p["puuid"]), asString(ident["puuid"])))
		sid := safeInt64(p["summonerId"])
		if sid == 0 && ident != nil {
			sid = safeInt64(ident["summonerId"])
		}
		// Riot marks custom-game AI bots with EmptyPUUID + summonerId=0 even when isBot/botPlayer is omitted
		if isCustom && rawPU == EmptyPUUID && sid == 0 {
			continue
		}
		stats := asMap(p["stats"])
		if stats == nil {
			stats = p
		}

		gameName := strings.TrimSpace(firstNonEmpty(
			asString(p["riotIdGameName"]),
			asString(ident["gameName"]),
			asString(p["summonerName"]),
			asString(ident["summonerName"]),
			fmt.Sprintf("玩家%d", idx+1),
		))
		tagLine := strings.TrimSpace(firstNonEmpty(
			asString(p["riotIdTagline"]),
			asString(p["riotIdTagLine"]),
			asString(ident["tagLine"]),
		))
		displayName := gameName
		if tagLine != "" && !strings.Contains(gameName, "#") {
			displayName = gameName + "#" + tagLine
		}

		if localWin == nil && (localTeamID == 0 || teamID == localTeamID) {
			if w, ok := stats["win"].(bool); ok {
				v := w
				localWin = &v
			}
		}

		puuid := CleanPUUID(rawPU)

		augments := make([]int, 0, 6)
		seenAug := make(map[int]bool)
		for slot := 1; slot <= 6; slot++ {
			aid := firstPositiveInt(
				safeInt(stats[fmt.Sprintf("playerAugment%d", slot)]),
				safeInt(p[fmt.Sprintf("playerAugment%d", slot)]),
				safeInt(stats[fmt.Sprintf("augment%d", slot)]),
			)
			if aid > 0 && !seenAug[aid] {
				seenAug[aid] = true
				augments = append(augments, aid)
			}
		}
		banned = append(banned, detectBannedAugments(displayName, puuid, augments)...)

		champID := safeInt(p["championId"])
		champName := resolveLocalizedChampionName(champID, asString(p["championName"]), champs)

		floor := 0
		if localTeamID == 0 || teamID == localTeamID {
			floor = floors.ResolveFloor(puuid, sid, displayName, champID, champName)
		}

		players = append(players, cloud.MatchIngestPlayer{
			SummonerName:  displayName,
			PUUID:         puuid,
			ProfileIconID: firstPositiveInt(safeInt(p["profileIconId"]), safeInt(ident["profileIcon"])),
			ChampionID:    champID,
			ChampionName:  champName,
			Floor:         floor,
			Team10p:       teamIDToSide(teamID),
			Damage:        safeInt(stats["totalDamageDealtToChampions"]),
			DamageTaken:   safeInt(stats["totalDamageTaken"]),
			Gold:          safeInt(stats["goldEarned"]),
			Kills:         safeInt(stats["kills"]),
			Deaths:        safeInt(stats["deaths"]),
			Assists:       safeInt(stats["assists"]),
			Healing:       safeInt(stats["totalHeal"]),
			Pentakills:    safeInt(stats["pentaKills"]),
			Augments:      augments,
		})
	}

	sortPlayersByFloorIfComplete(players)

	outcome := "win"
	if IsRemake(game) {
		outcome = "remake"
	} else if isCustom {
		outcome = "custom"
	} else if localWin != nil && !*localWin {
		outcome = "loss"
	}

	queueName := "极地大乱斗"
	if isCustom {
		queueName = "自定义内战"
	} else if IsHextechQueueOrMode(game) || HasAnyAugments(players) {
		queueName = "海克斯大乱斗"
	}

	return cloud.MatchIngestPayload{
		Source:                 "lcu",
		GameID:                 AsIDString(game["gameId"]),
		QueueName:              queueName,
		GameDurationSec:        safeInt(game["gameDuration"]),
		MatchOutcome:           outcome,
		Players:                players,
		BannedAugmentsDetected: banned,
	}
}

func sortPlayersByFloorIfComplete(players []cloud.MatchIngestPlayer) {
	if len(players) < 2 || len(players) > 5 {
		return
	}
	seen := make(map[int]bool, len(players))
	for _, p := range players {
		if p.Floor <= 0 || seen[p.Floor] {
			return
		}
		seen[p.Floor] = true
	}
	sort.SliceStable(players, func(i, j int) bool {
		return players[i].Floor < players[j].Floor
	})
}

func extractAugmentsFromEog(pl, stats map[string]any) []int {
	augments := make([]int, 0, 6)
	seen := make(map[int]bool)
	addList := func(rawList []any) {
		for _, rawAid := range rawList {
			aid := safeInt(rawAid)
			if aid > 0 && !seen[aid] {
				seen[aid] = true
				augments = append(augments, aid)
			}
		}
	}
	addList(asSlice(pl["augments"]))
	addList(asSlice(pl["augmentPlatformIds"]))
	if stats != nil {
		addList(asSlice(stats["augmentPlatformIds"]))
	}
	for slot := 1; slot <= 6; slot++ {
		aid := firstPositiveInt(
			safeInt(stats[fmt.Sprintf("PLAYER_AUGMENT_%d", slot)]),
			safeInt(stats[fmt.Sprintf("playerAugment%d", slot)]),
			safeInt(pl[fmt.Sprintf("playerAugment%d", slot)]),
			safeInt(stats[fmt.Sprintf("augment%d", slot)]),
		)
		if aid > 0 && !seen[aid] {
			seen[aid] = true
			augments = append(augments, aid)
		}
	}
	return augments
}

// HasAnyAugments reports whether any player in the payload has at least one augment ID.
func HasAnyAugments(players []cloud.MatchIngestPlayer) bool {
	for _, p := range players {
		if len(p.Augments) > 0 {
			return true
		}
	}
	return false
}

func backfillAugmentsFromPlayers(target *cloud.MatchIngestPayload, sourcePlayers []cloud.MatchIngestPlayer) bool {
	if target == nil || len(target.Players) == 0 || !HasAnyAugments(sourcePlayers) {
		return false
	}
	type srcEntry struct {
		puuid     string
		team      string
		champID   int
		exactName string
		normName  string
		augments  []int
	}
	srcs := make([]srcEntry, 0, len(sourcePlayers))
	champCounts := make(map[int]int, len(sourcePlayers))
	for _, mp := range sourcePlayers {
		if mp.ChampionID > 0 {
			champCounts[mp.ChampionID]++
		}
		srcs = append(srcs, srcEntry{
			puuid:     CleanPUUID(mp.PUUID),
			team:      strings.ToLower(strings.TrimSpace(mp.Team10p)),
			champID:   mp.ChampionID,
			exactName: strings.ToLower(strings.TrimSpace(mp.SummonerName)),
			normName:  normalizeMatchKey(mp.SummonerName),
			augments:  mp.Augments,
		})
	}

	updated := false
	banned := make([]cloud.BannedAugmentHit, 0)
	for i := range target.Players {
		p := &target.Players[i]
		if len(p.Augments) == 0 {
			cp := CleanPUUID(p.PUUID)
			pTeam := strings.ToLower(strings.TrimSpace(p.Team10p))
			pExact := strings.ToLower(strings.TrimSpace(p.SummonerName))
			pNorm := normalizeMatchKey(p.SummonerName)

			// Never cross-fill augments across different PUUIDs, different teams, different champions, or different #TagLines.
			compat := func(s srcEntry) bool {
				if cp != "" && s.puuid != "" && cp != s.puuid {
					return false
				}
				if pTeam != "" && s.team != "" && pTeam != s.team {
					return false
				}
				if p.ChampionID > 0 && s.champID > 0 && p.ChampionID != s.champID {
					return false
				}
				if pf, sf := fullRiotKeyFromName(pExact), fullRiotKeyFromName(s.exactName); pf != "" && sf != "" && pf != sf {
					return false
				}
				return true
			}

			var found []int
			matchedExactPUUID := false
			// 1. Exact PUUID match (authoritative even if that source player had 0 augments!)
			if cp != "" {
				for _, s := range srcs {
					if s.puuid == cp {
						found = s.augments
						matchedExactPUUID = true
						break
					}
				}
			}
			// 2. Exact (Team10p, ChampionID) match — unique per team in ARAM/Hextech ARAM
			if !matchedExactPUUID && len(found) == 0 && p.ChampionID > 0 && pTeam != "" {
				var hits []srcEntry
				for _, s := range srcs {
					if s.team == pTeam && s.champID == p.ChampionID && compat(s) && len(s.augments) > 0 {
						hits = append(hits, s)
					}
				}
				if len(hits) == 1 {
					found = hits[0].augments
				}
			}
			// 3. Exact full Riot ID (gameName#tagLine) match within compatible team/PUUID
			if !matchedExactPUUID && len(found) == 0 && pExact != "" && strings.Contains(pExact, "#") {
				for _, s := range srcs {
					if s.exactName == pExact && compat(s) && len(s.augments) > 0 {
						found = s.augments
						break
					}
				}
			}
			// 4. Bare normName fallback ONLY when unique among compatible (same-team, non-conflicting PUUID/champ) entries
			if !matchedExactPUUID && len(found) == 0 && pNorm != "" {
				var hits []srcEntry
				for _, s := range srcs {
					if s.normName == pNorm && compat(s) && len(s.augments) > 0 {
						hits = append(hits, s)
					}
				}
				if len(hits) == 1 {
					found = hits[0].augments
				}
			}
			// 5. Unique ChampionID fallback (still guarded by compat so never crosses teams/PUUIDs)
			if !matchedExactPUUID && len(found) == 0 && p.ChampionID > 0 && champCounts[p.ChampionID] == 1 {
				for _, s := range srcs {
					if s.champID == p.ChampionID && compat(s) && len(s.augments) > 0 {
						found = s.augments
						break
					}
				}
			}
			if len(found) > 0 {
				p.Augments = append([]int(nil), found...)
				updated = true
			}
		}
		banned = append(banned, detectBannedAugments(p.SummonerName, p.PUUID, p.Augments)...)
	}
	if updated {
		target.BannedAugmentsDetected = banned
	}
	return updated
}

// BackfillAugmentsFromMatchDetail merges missing Hextech augments from `/lol-match-history/v1/games/{gameId}`
// into an EOG MatchIngestPayload and recomputes BannedAugmentsDetected.
func BackfillAugmentsFromMatchDetail(target *cloud.MatchIngestPayload, detail map[string]any, champs *ChampionLookup) bool {
	if target == nil || detail == nil || len(target.Players) == 0 {
		return false
	}
	mh := NormalizeMatchDetail(detail, "", 0, nil, champs, true)
	return backfillAugmentsFromPlayers(target, mh.Players)
}

// BackfillAugmentsFromEog merges missing Hextech augments from `/lol-end-of-game/v1/gameclient-eog-stats-block`
// (which exposes `statsBlock.players[].augmentPlatformIds` immediately in memory) into an EOG payload.
func BackfillAugmentsFromEog(target *cloud.MatchIngestPayload, gcEog map[string]any, champs *ChampionLookup) bool {
	if target == nil || gcEog == nil || len(target.Players) == 0 {
		return false
	}
	unwrapped := UnwrapEogPayload(gcEog)
	if target.GameID != "" {
		if gid := AsIDString(unwrapped["gameId"]); gid != "" && gid != "0" && gid != target.GameID {
			return false
		}
	}
	src := NormalizeEogStatsBlockWithLocal(unwrapped, "", 0, nil, champs, true)
	return backfillAugmentsFromPlayers(target, src.Players)
}

func teamIDToSide(teamID int) string {
	switch teamID {
	case 100:
		return "blue"
	case 200:
		return "red"
	default:
		return ""
	}
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		if math.Trunc(x) == x {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		return ""
	}
}

// AsIDString safely formats JSON numeric or string IDs (such as 10-digit LoL gameId)
// without Go's default float64 scientific notation (`7.001234567e+09`).
func AsIDString(v any) string {
	return strings.TrimSpace(asString(v))
}

func asBool(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

func isExplicitFalse(v any) bool {
	b, ok := v.(bool)
	return ok && !b
}

// SafeInt converts JSON numbers (including json.Number), ints, or numeric strings into non-negative int.
func SafeInt(v any) int {
	return safeInt(v)
}

func safeInt(v any) int {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			if i < 0 {
				return 0
			}
			return int(i)
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return int(math.Round(f))
		}
		return 0
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
			return 0
		}
		return int(math.Round(x))
	case int:
		if x < 0 {
			return 0
		}
		return x
	case int64:
		if x < 0 {
			return 0
		}
		return int(x)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil || f < 0 {
			return 0
		}
		return int(math.Round(f))
	default:
		return 0
	}
}

// SafeInt64 converts JSON numbers (including json.Number with full 64-bit precision), ints, or strings.
func SafeInt64(v any) int64 {
	return safeInt64(v)
}

func safeInt64(v any) int64 {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			if i < 0 {
				return 0
			}
			return i
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return int64(math.Round(f))
		}
		return 0
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
			return 0
		}
		return int64(math.Round(x))
	case int64:
		if x < 0 {
			return 0
		}
		return x
	case int:
		if x < 0 {
			return 0
		}
		return int64(x)
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err != nil || i < 0 {
			return 0
		}
		return i
	default:
		return 0
	}
}

func firstNonEmpty(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func firstPositiveInt(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}
