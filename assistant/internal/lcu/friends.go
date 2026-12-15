package lcu

import (
	"context"
	"strings"
	"time"
)

// FriendInfo holds read-only friend metadata returned by GET /lol-chat/v1/friends
// (includes offline friends with puuid / gameName / note).
type FriendInfo struct {
	PUUID    string `json:"puuid,omitempty"`
	GameName string `json:"gameName,omitempty"`
	TagLine  string `json:"tagLine,omitempty"`
	Name     string `json:"name,omitempty"`
	Note     string `json:"note,omitempty"`
	GroupID  int    `json:"groupId,omitempty"`
}

// FetchFriends reads the logged-in account's official LCU friends list via read-only GET /lol-chat/v1/friends.
func FetchFriends(ctx context.Context, client *Client) ([]FriendInfo, error) {
	if client == nil {
		return nil, nil
	}
	var rawList []map[string]any
	if err := client.GetJSON(ctx, "/lol-chat/v1/friends", &rawList); err != nil {
		return nil, err
	}
	out := make([]FriendInfo, 0, len(rawList))
	for _, item := range rawList {
		if item == nil {
			continue
		}
		puuid := CleanPUUID(asString(item["puuid"]))
		gameName := strings.TrimSpace(firstNonEmpty(
			asString(item["gameName"]),
			asString(item["riotIdGameName"]),
		))
		tagLine := strings.TrimSpace(firstNonEmpty(
			asString(item["gameTag"]),
			asString(item["tagLine"]),
			asString(item["riotIdTagLine"]),
		))
		legacyName := strings.TrimSpace(asString(item["name"]))
		if gameName == "" {
			gameName = legacyName
		}
		if idx := strings.Index(gameName, "#"); idx > 0 {
			if tagLine == "" {
				tagLine = strings.TrimSpace(gameName[idx+1:])
			}
			gameName = strings.TrimSpace(gameName[:idx])
		}
		if puuid == "" && gameName == "" && legacyName == "" {
			continue
		}
		out = append(out, FriendInfo{
			PUUID:    puuid,
			GameName: gameName,
			TagLine:  tagLine,
			Name:     legacyName,
			Note:     strings.TrimSpace(asString(item["note"])),
			GroupID:  safeInt(item["groupId"]),
		})
	}
	return out, nil
}

// SessionPartySnapshot captures L2 premade party evidence (`teamParticipantId`)
// from `/lol-gameflow/v1/session` when Riot populates non-zero party IDs.
type SessionPartySnapshot struct {
	GameID          string
	LocalPartyID    string
	SamePartyPUUIDs map[string]bool
	SamePartyNames  map[string]bool
	HasPartyData    bool
	LocalTeamCount  int
}

func cleanPartyID(v any) string {
	s := strings.TrimSpace(asString(v))
	if s == "" || s == "0" || s == EmptyPUUID {
		return ""
	}
	return s
}

// ExtractSessionPartyGroups reads non-zero `teamParticipantId` from `/lol-gameflow/v1/session`
// (`gameData.teamOne` / `gameData.teamTwo`). When Riot omits `teamParticipantId`, HasPartyData is false
// so callers gracefully degrade to L3/L4.
func ExtractSessionPartyGroups(sess map[string]any, localPUUID string, localSummonerID int64) *SessionPartySnapshot {
	if sess == nil {
		return nil
	}
	gd := asMap(sess["gameData"])
	if gd == nil {
		return nil
	}
	gid := AsIDString(gd["gameId"])
	if gid == "0" {
		gid = ""
	}
	localPUUID = CleanPUUID(localPUUID)

	type teamMember struct {
		puuid   string
		sid     int64
		name    string
		partyID string
		isLocal bool
	}
	parseTeam := func(raw []any) ([]teamMember, int) {
		members := make([]teamMember, 0, len(raw))
		localIdx := -1
		for _, item := range raw {
			m := asMap(item)
			if m == nil || asBool(m["isBot"]) || asBool(m["botPlayer"]) {
				continue
			}
			pu := CleanPUUID(asString(m["puuid"]))
			sid := safeInt64(m["summonerId"])
			nm := strings.TrimSpace(firstNonEmpty(
				asString(m["riotIdGameName"]),
				asString(m["gameName"]),
				asString(m["summonerName"]),
			))
			pid := cleanPartyID(m["teamParticipantId"])
			isLocal := (localPUUID != "" && pu != "" && pu == localPUUID) ||
				(localSummonerID > 0 && sid > 0 && sid == localSummonerID)
			if isLocal {
				localIdx = len(members)
			}
			members = append(members, teamMember{
				puuid:   pu,
				sid:     sid,
				name:    nm,
				partyID: pid,
				isLocal: isLocal,
			})
		}
		return members, localIdx
	}

	t1, idx1 := parseTeam(asSlice(gd["teamOne"]))
	t2, idx2 := parseTeam(asSlice(gd["teamTwo"]))
	var localTeam []teamMember
	localIdx := -1
	if idx1 >= 0 {
		localTeam = t1
		localIdx = idx1
	} else if idx2 >= 0 {
		localTeam = t2
		localIdx = idx2
	}
	if localIdx < 0 || len(localTeam) == 0 {
		return nil
	}

	localPartyID := localTeam[localIdx].partyID
	snap := &SessionPartySnapshot{
		GameID:          gid,
		LocalPartyID:    localPartyID,
		SamePartyPUUIDs: make(map[string]bool),
		SamePartyNames:  make(map[string]bool),
		HasPartyData:    localPartyID != "",
		LocalTeamCount:  len(localTeam),
	}
	if localPartyID == "" {
		return snap
	}
	for _, m := range localTeam {
		if m.partyID == localPartyID {
			if m.puuid != "" {
				snap.SamePartyPUUIDs[m.puuid] = true
			}
			if nk := normalizeMatchKey(m.name); nk != "" {
				snap.SamePartyNames[nk] = true
			}
		}
	}
	return snap
}

// CoplayMember identifies one human co-player observed in one of the local account's recent games.
type CoplayMember struct {
	PUUID       string
	DisplayName string
	TagLine     string
	NormName    string
	TeamID      int
}

// MatchCoplayRecord summarizes the human co-players from one `/lol-match-history/v1/games/{gameId}` detail.
// For standard queues, teammates on the local player's side are recorded in CoPlayers and human opponents
// are recorded in EnemyCoPlayers (zero extra requests, used as negative pool-collision evidence in L4).
// For CUSTOM_GAME both teams' human players are recorded in CoPlayers so 10-player custom friends count.
type MatchCoplayRecord struct {
	GameID          string
	QueueID         int
	IsCustom        bool
	CreatedAtMs     int64
	DurationSec     int
	IsRemake        bool
	EndOfGameResult string
	HumanCount      int // total distinct human participants (including self) on local team (or both teams for custom)
	LocalTeamID     int
	CoPlayers       []CoplayMember // excludes self & bots
	EnemyCoPlayers  []CoplayMember // non-custom human opponents on the other team, excludes bots
}

// ExtractGameCreationMs extracts the Unix millisecond timestamp from a match-history game/detail payload.
func ExtractGameCreationMs(game map[string]any) int64 {
	if game == nil {
		return 0
	}
	if ms := safeInt64(game["gameCreation"]); ms > 1_000_000_000_000 {
		return ms
	} else if ms > 1_000_000_000 {
		return ms * 1000
	}
	if rawDate := strings.TrimSpace(asString(game["gameCreationDate"])); rawDate != "" {
		if ts, err := time.Parse(time.RFC3339Nano, rawDate); err == nil {
			return ts.UnixMilli()
		}
		if ts, err := time.Parse(time.RFC3339, rawDate); err == nil {
			return ts.UnixMilli()
		}
	}
	return 0
}

// ExtractCoplayFromMatchDetail parses one `/lol-match-history/v1/games/{gameId}` detail into a MatchCoplayRecord.
func ExtractCoplayFromMatchDetail(game map[string]any, localPUUID string, localSummonerID int64) *MatchCoplayRecord {
	if game == nil {
		return nil
	}
	gid := AsIDString(game["gameId"])
	if gid == "" || gid == "0" {
		return nil
	}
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
	participants := asSlice(game["participants"])
	localTeamID := 0
	for _, rawP := range participants {
		p := asMap(rawP)
		if p == nil {
			continue
		}
		pid := safeInt(p["participantId"])
		ident := identities[pid]
		pu := CleanPUUID(firstNonEmpty(asString(p["puuid"]), asString(ident["puuid"])))
		sid := safeInt64(p["summonerId"])
		if sid == 0 && ident != nil {
			sid = safeInt64(ident["summonerId"])
		}
		if (localPUUID != "" && pu == localPUUID) || (localSummonerID > 0 && sid == localSummonerID) {
			localTeamID = safeInt(p["teamId"])
			break
		}
	}

	isCustom := strings.EqualFold(asString(game["gameType"]), "CUSTOM_GAME")
	// For non-custom games, if we cannot identify which team the local player was on,
	// return nil rather than mistakenly counting 5 enemy players as co-players.
	if !isCustom && localTeamID == 0 {
		return nil
	}
	includeBothTeams := isCustom

	coPlayers := make([]CoplayMember, 0, 9)
	enemyCoPlayers := make([]CoplayMember, 0, 5)
	sawSelf := false
	for idx, rawP := range participants {
		p := asMap(rawP)
		if p == nil || asBool(p["botPlayer"]) || asBool(p["isBot"]) {
			continue
		}
		teamID := safeInt(p["teamId"])
		isEnemy := !includeBothTeams && localTeamID > 0 && teamID != localTeamID
		pid := safeInt(p["participantId"])
		if pid == 0 {
			pid = idx + 1
		}
		ident := identities[pid]
		rawPU := strings.TrimSpace(firstNonEmpty(asString(p["puuid"]), asString(ident["puuid"])))
		pu := CleanPUUID(rawPU)
		sid := safeInt64(p["summonerId"])
		if sid == 0 && ident != nil {
			sid = safeInt64(ident["summonerId"])
		}
		// Riot marks custom-game AI bots with EmptyPUUID + summonerId=0 even when isBot/botPlayer is omitted
		if rawPU == EmptyPUUID && sid == 0 {
			continue
		}
		if (localPUUID != "" && pu != "" && pu == localPUUID) || (localSummonerID > 0 && sid > 0 && sid == localSummonerID) {
			if !isEnemy {
				sawSelf = true
			}
			continue // exclude self
		}
		name := strings.TrimSpace(firstNonEmpty(
			asString(p["riotIdGameName"]),
			asString(ident["gameName"]),
			asString(p["summonerName"]),
			asString(ident["summonerName"]),
		))
		tagLine := strings.TrimSpace(firstNonEmpty(
			asString(p["riotIdTagline"]),
			asString(p["riotIdTagLine"]),
			asString(ident["tagLine"]),
			asString(ident["gameTag"]),
		))
		if hashIdx := strings.Index(name, "#"); hashIdx > 0 {
			if tagLine == "" {
				tagLine = strings.TrimSpace(name[hashIdx+1:])
			}
			name = strings.TrimSpace(name[:hashIdx])
		}
		if pu == "" && name == "" {
			continue
		}
		member := CoplayMember{
			PUUID:       pu,
			DisplayName: name,
			TagLine:     tagLine,
			NormName:    normalizeMatchKey(name),
			TeamID:      teamID,
		}
		if isEnemy {
			enemyCoPlayers = append(enemyCoPlayers, member)
		} else {
			coPlayers = append(coPlayers, member)
		}
	}

	humanCount := len(coPlayers)
	if sawSelf {
		humanCount++
	}

	return &MatchCoplayRecord{
		GameID:          gid,
		QueueID:         safeInt(game["queueId"]),
		IsCustom:        isCustom,
		CreatedAtMs:     ExtractGameCreationMs(game),
		DurationSec:     safeInt(game["gameDuration"]),
		IsRemake:        IsRemake(game),
		EndOfGameResult: strings.TrimSpace(asString(game["endOfGameResult"])),
		HumanCount:      humanCount,
		LocalTeamID:     localTeamID,
		CoPlayers:       coPlayers,
		EnemyCoPlayers:  enemyCoPlayers,
	}
}

// ExtractCoplayFromEog extracts a complete MatchCoplayRecord (including EnemyCoPlayers for standard
// non-custom queues) directly from an LCU `/lol-end-of-game/v1/eog-stats-block` payload with zero
// extra HTTP requests, so live-played games preserve enemy negative signals and remake lockstep checks.
func ExtractCoplayFromEog(eog map[string]any, localPUUID string, localSummonerID int64) *MatchCoplayRecord {
	eog = UnwrapEogPayload(eog)
	if len(eog) == 0 {
		return nil
	}
	gid := AsIDString(eog["gameId"])
	if gid == "" || gid == "0" {
		return nil
	}
	teams := asSlice(eog["teams"])
	if len(teams) == 0 {
		return nil
	}

	localPUUID = CleanPUUID(localPUUID)
	localTeamID := 0
	if lp := asMap(eog["localPlayer"]); lp != nil {
		localTeamID = safeInt(lp["teamId"])
	}
	if localTeamID == 0 {
		for _, rawTeam := range teams {
			team := asMap(rawTeam)
			if team == nil {
				continue
			}
			if asBool(team["isPlayerTeam"]) {
				localTeamID = safeInt(team["teamId"])
				break
			}
		}
	}
	if localTeamID == 0 {
		for _, rawTeam := range teams {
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
				pu := CleanPUUID(asString(pl["puuid"]))
				sid := safeInt64(pl["summonerId"])
				if asBool(pl["isLocalPlayer"]) || asBool(pl["localPlayer"]) ||
					(localPUUID != "" && pu == localPUUID) ||
					(localSummonerID > 0 && sid == localSummonerID) {
					if tid > 0 {
						localTeamID = tid
					} else {
						localTeamID = safeInt(pl["teamId"])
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
	if !isCustom && localTeamID == 0 {
		return nil
	}
	includeBothTeams := isCustom

	coPlayers := make([]CoplayMember, 0, 9)
	enemyCoPlayers := make([]CoplayMember, 0, 5)
	sawSelf := false
	for _, rawTeam := range teams {
		team := asMap(rawTeam)
		if team == nil {
			continue
		}
		tid := safeInt(team["teamId"])
		for _, rawPl := range asSlice(team["players"]) {
			pl := asMap(rawPl)
			if pl == nil || asBool(pl["botPlayer"]) || asBool(pl["isBot"]) {
				continue
			}
			teamID := tid
			if teamID == 0 {
				teamID = safeInt(pl["teamId"])
			}
			isEnemy := !includeBothTeams && localTeamID > 0 && teamID != localTeamID
			rawPU := strings.TrimSpace(asString(pl["puuid"]))
			pu := CleanPUUID(rawPU)
			sid := safeInt64(pl["summonerId"])
			if rawPU == EmptyPUUID && sid == 0 {
				continue
			}
			isSelf := asBool(pl["isLocalPlayer"]) || asBool(pl["localPlayer"]) ||
				(localPUUID != "" && pu != "" && pu == localPUUID) ||
				(localSummonerID > 0 && sid > 0 && sid == localSummonerID)
			if isSelf {
				if !isEnemy {
					sawSelf = true
				}
				continue
			}
			name := strings.TrimSpace(firstNonEmpty(
				asString(pl["riotIdGameName"]),
				asString(pl["gameName"]),
				asString(pl["summonerName"]),
			))
			tagLine := strings.TrimSpace(firstNonEmpty(
				asString(pl["riotIdTagLine"]),
				asString(pl["riotIdTagline"]),
				asString(pl["tagLine"]),
				asString(pl["gameTag"]),
			))
			if hashIdx := strings.Index(name, "#"); hashIdx > 0 {
				if tagLine == "" {
					tagLine = strings.TrimSpace(name[hashIdx+1:])
				}
				name = strings.TrimSpace(name[:hashIdx])
			}
			if pu == "" && name == "" {
				continue
			}
			member := CoplayMember{
				PUUID:       pu,
				DisplayName: name,
				TagLine:     tagLine,
				NormName:    normalizeMatchKey(name),
				TeamID:      teamID,
			}
			if isEnemy {
				enemyCoPlayers = append(enemyCoPlayers, member)
			} else {
				coPlayers = append(coPlayers, member)
			}
		}
	}

	humanCount := len(coPlayers)
	if sawSelf {
		humanCount++
	}
	durSec := safeInt(eog["gameLength"])
	if durSec <= 0 {
		durSec = safeInt(eog["gameDuration"])
	}
	return &MatchCoplayRecord{
		GameID:          gid,
		QueueID:         safeInt(eog["queueId"]),
		IsCustom:        isCustom,
		CreatedAtMs:     ExtractGameCreationMs(eog),
		DurationSec:     durSec,
		IsRemake:        IsRemake(eog),
		EndOfGameResult: strings.TrimSpace(asString(eog["endOfGameResult"])),
		HumanCount:      humanCount,
		LocalTeamID:     localTeamID,
		CoPlayers:       coPlayers,
		EnemyCoPlayers:  enemyCoPlayers,
	}
}
