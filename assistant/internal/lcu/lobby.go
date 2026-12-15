package lcu

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// EmptyPUUID is Riot's sentinel placeholder UUID for bots or unresolved slots.
const EmptyPUUID = "00000000-0000-0000-0000-000000000000"

// CleanPUUID trims whitespace and rejects Riot's all-zero placeholder PUUID.
func CleanPUUID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == EmptyPUUID {
		return ""
	}
	return s
}

// LobbyMember represents one player currently in an LCU lobby (5p ARAM or 10p custom).
type LobbyMember struct {
	PUUID           string `json:"puuid,omitempty"`
	SummonerID      int64  `json:"summonerId,omitempty"`
	GameName        string `json:"gameName,omitempty"`
	TagLine         string `json:"tagLine,omitempty"`
	DisplayName     string `json:"displayName"`
	ProfileIconID   int    `json:"profileIconId,omitempty"`
	IsLeader        bool   `json:"isLeader"`
	TeamID          int    `json:"teamId,omitempty"` // 100 = blue, 200 = red (custom 10p)
	NeedsNameLookup bool   `json:"-"`                // true when gameName/riotIdGameName/summonerName absent (e.g. only stale summonerInternalName)
}

// LobbySnapshot holds normalized roster info from `/lol-lobby/v2/lobby`.
type LobbySnapshot struct {
	PartyID  string        `json:"partyId,omitempty"`
	Members  []LobbyMember `json:"members"`
	IsCustom bool          `json:"isCustom"`
	QueueID  int           `json:"queueId"`
	GameMode string        `json:"gameMode,omitempty"` // ARAM / KIWI / CLASSIC / TFT ... (gameConfig.gameMode)
	MapID    int           `json:"mapId,omitempty"`
}

func extractMemberMap(m map[string]any, teamID int) LobbyMember {
	puuid := CleanPUUID(asString(m["puuid"]))
	sid := safeInt64(m["summonerId"])
	riotName := strings.TrimSpace(firstNonEmpty(
		asString(m["gameName"]),
		asString(m["riotIdGameName"]),
	))
	legacyName := strings.TrimSpace(asString(m["summonerName"]))
	internalName := strings.TrimSpace(asString(m["summonerInternalName"]))
	gameName := firstNonEmpty(riotName, legacyName, internalName)
	needsLookup := riotName == "" && legacyName == ""

	tagLine := strings.TrimSpace(firstNonEmpty(
		asString(m["tagLine"]),
		asString(m["riotIdTagLine"]),
		asString(m["riotIdTagline"]),
	))
	iconID := firstPositiveInt(
		safeInt(m["summonerIconId"]),
		safeInt(m["profileIconId"]),
		safeInt(m["iconId"]),
	)
	display := gameName
	if idx := strings.Index(display, "#"); idx > 0 {
		if tagLine == "" {
			tagLine = strings.TrimSpace(display[idx+1:])
		}
		display = strings.TrimSpace(display[:idx])
	}
	return LobbyMember{
		PUUID:           puuid,
		SummonerID:      sid,
		GameName:        display,
		TagLine:         tagLine,
		DisplayName:     display,
		ProfileIconID:   iconID,
		IsLeader:        asBool(m["isLeader"]),
		TeamID:          teamID,
		NeedsNameLookup: needsLookup,
	}
}

// ExtractLobbySnapshot normalizes `/lol-lobby/v2/lobby` covering both standard queue `members`
// and 10-player custom lobbies (`gameConfig.customTeam100` / `customTeam200`).
func ExtractLobbySnapshot(lobby map[string]any) *LobbySnapshot {
	if lobby == nil {
		return nil
	}
	gc := asMap(lobby["gameConfig"])
	partyID := strings.TrimSpace(firstNonEmpty(
		asString(lobby["partyId"]),
		asString(asMap(lobby["localMember"])["partyId"]),
	))
	queueID := safeInt(gc["queueId"])
	isCustom := asBool(gc["isCustom"])
	gameMode := strings.TrimSpace(asString(gc["gameMode"]))
	mapID := safeInt(gc["mapId"])

	// Index lobby.members by PUUID / SummonerID so customTeam entries inherit leader & icons
	memberByPUUID := make(map[string]LobbyMember)
	memberBySID := make(map[int64]LobbyMember)
	rawMembers := asSlice(lobby["members"])
	standardMembers := make([]LobbyMember, 0, len(rawMembers))
	for _, raw := range rawMembers {
		m := asMap(raw)
		if m == nil {
			continue
		}
		if asBool(m["isBot"]) || asBool(m["isSpectator"]) {
			continue
		}
		lm := extractMemberMap(m, safeInt(m["teamId"]))
		if lm.PUUID == "" && lm.SummonerID == 0 && lm.DisplayName == "" {
			continue
		}
		if lm.PUUID != "" {
			memberByPUUID[lm.PUUID] = lm
		}
		if lm.SummonerID > 0 {
			memberBySID[lm.SummonerID] = lm
		}
		standardMembers = append(standardMembers, lm)
	}

	team100 := asSlice(gc["customTeam100"])
	team200 := asSlice(gc["customTeam200"])
	if len(team100) > 0 || len(team200) > 0 {
		isCustom = true
		combined := make([]LobbyMember, 0, len(team100)+len(team200))
		seen := make(map[string]bool)
		appendTeam := func(list []any, tid int) {
			for _, raw := range list {
				m := asMap(raw)
				if m == nil || asBool(m["isBot"]) || asBool(m["isSpectator"]) {
					continue
				}
				lm := extractMemberMap(m, tid)
				if lm.PUUID == "" && lm.SummonerID == 0 && lm.DisplayName == "" {
					continue
				}
				// Merge richer info from lobby.members
				mergeRef := func(ref LobbyMember) {
					if (lm.DisplayName == "" || (lm.NeedsNameLookup && !ref.NeedsNameLookup)) && ref.DisplayName != "" {
						lm.DisplayName = ref.DisplayName
						lm.GameName = ref.GameName
						lm.NeedsNameLookup = ref.NeedsNameLookup
					}
					if lm.TagLine == "" {
						lm.TagLine = ref.TagLine
					}
					if lm.ProfileIconID == 0 {
						lm.ProfileIconID = ref.ProfileIconID
					}
					if ref.IsLeader {
						lm.IsLeader = true
					}
				}
				if ref, ok := memberByPUUID[lm.PUUID]; ok && lm.PUUID != "" {
					mergeRef(ref)
				} else if ref, ok := memberBySID[lm.SummonerID]; ok && lm.SummonerID > 0 {
					mergeRef(ref)
				}
				key := lm.PUUID
				if key == "" && lm.SummonerID > 0 {
					key = fmt.Sprintf("sid:%d", lm.SummonerID)
				}
				if key == "" {
					key = "name:" + normalizeMatchKey(lm.DisplayName)
				}
				if seen[key] {
					continue
				}
				seen[key] = true
				combined = append(combined, lm)
			}
		}
		appendTeam(team100, 100)
		appendTeam(team200, 200)
		if len(combined) > 0 {
			return &LobbySnapshot{
				PartyID:  partyID,
				Members:  combined,
				IsCustom: true,
				QueueID:  queueID,
				GameMode: gameMode,
				MapID:    mapID,
			}
		}
	}

	if len(standardMembers) == 0 {
		return nil
	}
	return &LobbySnapshot{
		PartyID:  partyID,
		Members:  standardMembers,
		IsCustom: isCustom,
		QueueID:  queueID,
		GameMode: gameMode,
		MapID:    mapID,
	}
}

// SummonerProfile holds resolved display name, tag, and profile icon ID from LCU summoner endpoints.
type SummonerProfile struct {
	GameName      string
	TagLine       string
	ProfileIconID int
}

// ResolveSummonerProfile resolves missing summoner display name / profile icon ID via
// `/lol-summoner/v2/summoners/puuid/{puuid}` with fallback to `/lol-summoner/v1/summoners/{id}`.
func ResolveSummonerProfile(ctx context.Context, client *Client, puuid string, summonerID int64) (SummonerProfile, bool) {
	if client == nil {
		return SummonerProfile{}, false
	}
	type respSchema struct {
		GameName      string `json:"gameName"`
		TagLine       string `json:"tagLine"`
		DisplayName   string `json:"displayName"`
		ProfileIconID int    `json:"profileIconId"`
	}
	parse := func(r respSchema) (SummonerProfile, bool) {
		name := strings.TrimSpace(r.GameName)
		if name == "" {
			name = strings.TrimSpace(r.DisplayName)
		}
		if name == "" && r.ProfileIconID == 0 {
			return SummonerProfile{}, false
		}
		return SummonerProfile{
			GameName:      name,
			TagLine:       strings.TrimSpace(r.TagLine),
			ProfileIconID: r.ProfileIconID,
		}, true
	}

	if p := CleanPUUID(puuid); p != "" {
		var r respSchema
		if err := client.GetJSON(ctx, "/lol-summoner/v2/summoners/puuid/"+url.PathEscape(p), &r); err == nil {
			if prof, ok := parse(r); ok {
				return prof, true
			}
		}
	}
	if summonerID > 0 {
		var r respSchema
		if err := client.GetJSON(ctx, fmt.Sprintf("/lol-summoner/v1/summoners/%d", summonerID), &r); err == nil {
			if prof, ok := parse(r); ok {
				return prof, true
			}
		}
	}
	return SummonerProfile{}, false
}
