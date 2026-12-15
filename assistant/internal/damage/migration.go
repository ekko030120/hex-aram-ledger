package damage

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"hex-aram-assistant/internal/lcu"
)

// LegacyMigrationClaimResult describes what data was losslessly migrated for a single PUUID
// from pre-v2.5.0 root damage_session.json / damage_archive.json files.
type LegacyMigrationClaimResult struct {
	SessionMigrated  bool
	ArchiveMigrated  bool
	ClaimedRoundIDs  []string
	ClaimedNightIDs  []string
	MatchedByPlayers bool
}

// ExtractLegacySharedRemarks seeds machine-local remarks.json from a pre-v2.5.0 root
// damage_session.json without overwriting any remark already present in remarks.json.
func ExtractLegacySharedRemarks(legacySessionPath, remarksPath string) error {
	if strings.TrimSpace(legacySessionPath) == "" || strings.TrimSpace(remarksPath) == "" {
		return nil
	}
	raw, err := os.ReadFile(legacySessionPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var ps persistedSession
	if err := json.Unmarshal(raw, &ps); err != nil {
		return nil
	}
	collected := make(map[string]string, len(ps.AliasMemory)+len(ps.Players))
	for k, v := range ps.AliasMemory {
		if trimmed := strings.TrimSpace(v); trimmed != "" && IsSharedAliasKey(k) {
			collected[k] = trimmed
		}
	}
	for _, p := range ps.Players {
		if custom := strings.TrimSpace(p.CustomName); custom != "" {
			for _, k := range playerStrongAliasKeys(p) {
				if IsSharedAliasKey(k) {
					if _, exists := collected[k]; !exists {
						collected[k] = custom
					}
				}
			}
		}
	}
	if len(collected) == 0 {
		return nil
	}
	return SeedSharedRemarksFile(remarksPath, collected)
}

func sessionHasAnyPUUID(ps persistedSession) bool {
	if ps.RosterSource == "lcu" {
		return true
	}
	for _, p := range ps.Players {
		if lcu.CleanPUUID(p.PUUID) != "" || isLikelyPUUID(p.ID) {
			return true
		}
	}
	for _, r := range ps.History {
		for _, sp := range roundPlayersOf(r) {
			if lcu.CleanPUUID(sp.PUUID) != "" || isLikelyPUUID(sp.PlayerID) {
				return true
			}
		}
		for _, sp := range r.ExcludedPlayers {
			if lcu.CleanPUUID(sp.PUUID) != "" || isLikelyPUUID(sp.PlayerID) {
				return true
			}
		}
	}
	for k, entry := range ps.KnownCrew {
		if strings.HasPrefix(k, "puuid:") || lcu.CleanPUUID(entry.PUUID) != "" {
			return true
		}
	}
	return false
}

func archiveHasAnyPUUID(af archiveFile) bool {
	for _, n := range af.Nights {
		for _, p := range n.People {
			if strings.HasPrefix(p.Key, "puuid:") || (strings.HasPrefix(p.Key, "id:") && isLikelyPUUID(strings.TrimPrefix(p.Key, "id:"))) {
				return true
			}
		}
	}
	return false
}

// MigratePureManualLegacy migrates purely manual (PUUID-less) pre-v2.5.0 root session/archive files
// into the accounts/_manual workspace if _manual does not already exist.
func MigratePureManualLegacy(legacySessionPath, legacyArchivePath, manualSessionPath, manualArchivePath string) (bool, error) {
	migrated := false

	var ps persistedSession
	hasSess := false
	if raw, err := os.ReadFile(legacySessionPath); err == nil {
		if json.Unmarshal(raw, &ps) == nil {
			hasSess = true
		}
	}
	var af archiveFile
	hasArch := false
	if raw, err := os.ReadFile(legacyArchivePath); err == nil {
		if json.Unmarshal(raw, &af) == nil {
			hasArch = true
		}
	}
	if !hasSess && !hasArch {
		return false, nil
	}
	if (hasSess && sessionHasAnyPUUID(ps)) || (hasArch && archiveHasAnyPUUID(af)) {
		return false, nil
	}

	if hasSess {
		if _, err := os.Stat(manualSessionPath); os.IsNotExist(err) {
			raw, err := json.MarshalIndent(ps, "", "  ")
			if err != nil {
				return false, err
			}
			if err := AtomicWriteFile(manualSessionPath, raw, 0o600); err != nil {
				return false, err
			}
			migrated = true
		}
	}
	if hasArch {
		if _, err := os.Stat(manualArchivePath); os.IsNotExist(err) {
			raw, err := json.MarshalIndent(af, "", "  ")
			if err != nil {
				return migrated, err
			}
			if err := AtomicWriteFile(manualArchivePath, raw, 0o600); err != nil {
				return migrated, err
			}
			migrated = true
		}
	}
	return migrated, nil
}

func roundHasParticipant(r RoundResult, puuid, gameName, selfAlias string) bool {
	gnNorm := normName(gameName)
	aliasNorm := normName(selfAlias)
	checkSP := func(sp SettledPlayer) bool {
		spPU := lcu.CleanPUUID(sp.PUUID)
		if spPU == "" && isLikelyPUUID(sp.PlayerID) {
			spPU = lcu.CleanPUUID(sp.PlayerID)
		}
		if spPU != "" {
			return spPU == puuid
		}
		if gnNorm != "" {
			if (sp.GameName != "" && normName(sp.GameName) == gnNorm) || normName(sp.Name) == gnNorm {
				return true
			}
		}
		if aliasNorm != "" && normName(sp.Name) == aliasNorm {
			return true
		}
		return false
	}
	for _, sp := range roundPlayersOf(r) {
		if checkSP(sp) {
			return true
		}
	}
	for _, sp := range r.ExcludedPlayers {
		if checkSP(sp) {
			return true
		}
	}
	return false
}

func playersContainPUUID(players []Player, puuid string) bool {
	for _, p := range players {
		if lcu.CleanPUUID(p.PUUID) == puuid || lcu.CleanPUUID(p.ID) == puuid {
			return true
		}
	}
	return false
}

func nightHasParticipant(n ArchivedNight, puuid, gameName, selfAlias string) bool {
	wantPUUIDKey := "puuid:" + puuid
	wantIDKey := "id:" + puuid
	aliasNorm := normName(selfAlias)
	gameNorm := normName(gameName)
	for _, p := range n.People {
		if p.Key == wantPUUIDKey || p.Key == wantIDKey {
			return true
		}
		// Never steal an archived night entry whose Key explicitly belongs to a DIFFERENT PUUID
		// even if two alts share the same remark or name!
		if strings.HasPrefix(p.Key, "puuid:") {
			if lcu.CleanPUUID(strings.TrimPrefix(p.Key, "puuid:")) == puuid {
				return true
			}
			continue
		}
		if strings.HasPrefix(p.Key, "id:") {
			rawID := strings.TrimPrefix(p.Key, "id:")
			if isLikelyPUUID(rawID) {
				if lcu.CleanPUUID(rawID) == puuid {
					return true
				}
				continue
			}
		}
		if aliasNorm != "" && (p.Key == "name:"+aliasNorm || normName(p.Name) == aliasNorm) {
			return true
		}
		if gameNorm != "" && (p.Key == "name:"+gameNorm || normName(p.Name) == gameNorm) {
			return true
		}
	}
	return false
}

// MigrateLegacyForPUUID losslessly claims rounds, memories, and archived nights belonging to
// puuid from pre-v2.5.0 root damage_session.json / damage_archive.json into per-account storage.
// Original root files are never modified or deleted.
func MigrateLegacyForPUUID(
	legacySessionPath, legacyArchivePath, dstSessionPath, dstArchivePath, remarksPath, puuid, gameName string,
	alreadyClaimedRounds, alreadyClaimedNights map[string]bool,
) (LegacyMigrationClaimResult, error) {
	var res LegacyMigrationClaimResult
	cleanPUUID := lcu.CleanPUUID(puuid)
	if cleanPUUID == "" {
		return res, nil
	}

	// Ensure shared remarks are seeded and look up any existing remark for this account
	_ = ExtractLegacySharedRemarks(legacySessionPath, remarksPath)
	sharedRemarks, _, _ := ReadSharedRemarksFile(remarksPath)
	selfAlias := strings.TrimSpace(sharedRemarks["puuid:"+cleanPUUID])
	if selfAlias == "" {
		selfAlias = strings.TrimSpace(sharedRemarks["id:"+cleanPUUID])
	}

	// 1. Migrate matching session data if dstSessionPath does not already exist
	if _, statErr := os.Stat(dstSessionPath); os.IsNotExist(statErr) && legacySessionPath != "" {
		if raw, err := os.ReadFile(legacySessionPath); err == nil {
			var ps persistedSession
			if json.Unmarshal(raw, &ps) == nil && sessionHasAnyPUUID(ps) {
				if len(ps.History) > 0 {
					var matchedRounds []RoundResult
					for _, r := range ps.History {
						if alreadyClaimedRounds != nil && alreadyClaimedRounds[r.ID] {
							continue
						}
						if roundHasParticipant(r, cleanPUUID, gameName, selfAlias) {
							matchedRounds = append(matchedRounds, r)
						}
					}
					if len(matchedRounds) > 0 {
						partPUUIDs := make(map[string]bool)
						partIDs := make(map[string]bool)
						partSIDs := make(map[string]bool)
						partNames := make(map[string]bool)
						partPUUIDs[cleanPUUID] = true
						partIDs[cleanPUUID] = true
						if gn := normName(gameName); gn != "" {
							partNames[gn] = true
						}
						for i := range matchedRounds {
							matchedRounds[i].RoundNumber = i + 1
							if matchedRounds[i].IsRemake {
								matchedRounds[i].ReportText = fmt.Sprintf("【海克斯大乱斗 · 第 %d 局】重开作废（不计胜场，个人系数保留）", i+1)
							} else {
								matchedRounds[i].ReportText = formatRoundReport(matchedRounds[i])
							}
							res.ClaimedRoundIDs = append(res.ClaimedRoundIDs, matchedRounds[i].ID)
							recordSP := func(sp SettledPlayer) {
								if sp.PlayerID != "" {
									partIDs[sp.PlayerID] = true
								}
								if pu := lcu.CleanPUUID(sp.PUUID); pu != "" {
									partPUUIDs[pu] = true
								} else if isLikelyPUUID(sp.PlayerID) {
									partPUUIDs[lcu.CleanPUUID(sp.PlayerID)] = true
								}
								if nk := normName(sp.GameName); nk != "" {
									partNames[nk] = true
								}
								if nk := normName(sp.Name); nk != "" {
									partNames[nk] = true
								}
							}
							for _, sp := range roundPlayersOf(matchedRounds[i]) {
								recordSP(sp)
							}
							for _, sp := range matchedRounds[i].ExcludedPlayers {
								recordSP(sp)
							}
						}
						lobbyBelongsToOwner := playersContainPUUID(ps.Players, cleanPUUID)
						if lobbyBelongsToOwner {
							for _, p := range ps.Players {
								if p.ID != "" {
									partIDs[p.ID] = true
								}
								if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
									partPUUIDs[pu] = true
								} else if isLikelyPUUID(p.ID) {
									partPUUIDs[lcu.CleanPUUID(p.ID)] = true
								}
								if p.SummonerID > 0 {
									partSIDs[fmt.Sprintf("%d", p.SummonerID)] = true
								}
								if nk := normName(p.GameName); nk != "" {
									partNames[nk] = true
								}
								if nk := normName(p.Name); nk != "" {
									partNames[nk] = true
								}
							}
						}

						keyMatchesMatched := func(k string) bool {
							if strings.HasPrefix(k, "puuid:") {
								return partPUUIDs[lcu.CleanPUUID(strings.TrimPrefix(k, "puuid:"))]
							}
							if strings.HasPrefix(k, "sid:") {
								return partSIDs[strings.TrimPrefix(k, "sid:")]
							}
							if strings.HasPrefix(k, "id:") {
								id := strings.TrimPrefix(k, "id:")
								return partIDs[id] || partPUUIDs[lcu.CleanPUUID(id)]
							}
							if strings.HasPrefix(k, "gname:") {
								return partNames[strings.TrimPrefix(k, "gname:")]
							}
							if strings.HasPrefix(k, "name:") {
								return partNames[strings.TrimPrefix(k, "name:")]
							}
							if strings.HasPrefix(k, "gtag:") {
								rest := strings.TrimPrefix(k, "gtag:")
								return partNames[normName(rest)]
							}
							return false
						}

						migrated := persistedSession{
							Mode:                    ps.Mode,
							RosterSource:            "lcu",
							History:                 matchedRounds,
							OvernightDismissedDate:  ps.OvernightDismissedDate,
							TableSwitchDismissedSig: ps.TableSwitchDismissedSig,
							LedgerRule:              ps.LedgerRule,
							FactorMemory:            make(map[string]Factor),
							AliasMemory:             make(map[string]string),
							ExcludedMemory:          make(map[string]bool),
							KnownCrew:               make(map[string]KnownCrewEntry),
						}
						if lobbyBelongsToOwner {
							migrated.Players = ps.Players
							migrated.Groups = ps.Groups
							migrated.GroupsLocked = ps.GroupsLocked
							migrated.LobbySig = ps.LobbySig
							if ps.RosterSource != "" {
								migrated.RosterSource = ps.RosterSource
							}
						}
						for _, h := range ps.Hooks {
							if partIDs[h.PlayerAID] && partIDs[h.PlayerBID] {
								migrated.Hooks = append(migrated.Hooks, h)
							}
						}
						for k, v := range ps.FactorMemory {
							if keyMatchesMatched(k) {
								migrated.FactorMemory[k] = v
							}
						}
						for k, v := range ps.AliasMemory {
							if !IsSharedAliasKey(k) && keyMatchesMatched(k) {
								migrated.AliasMemory[k] = v
							}
						}
						for k, v := range ps.ExcludedMemory {
							if v && keyMatchesMatched(k) {
								migrated.ExcludedMemory[k] = true
							}
						}
						for k, v := range ps.KnownCrew {
							if keyMatchesMatched(k) || (v.PUUID != "" && partPUUIDs[lcu.CleanPUUID(v.PUUID)]) {
								migrated.KnownCrew[k] = v
							}
						}

						// Sync SessionDate / LastRoundAt accurately from the migrated rounds
						latestIdx := len(matchedRounds) - 1
						bestMs := matchedRounds[latestIdx].PlayedAtMs
						for i := range matchedRounds {
							if matchedRounds[i].PlayedAtMs > 0 && matchedRounds[i].PlayedAtMs >= bestMs {
								bestMs = matchedRounds[i].PlayedAtMs
								latestIdx = i
							}
						}
						migrated.LastRoundAt = strings.TrimSpace(matchedRounds[latestIdx].CreatedAt)
						if sd := strings.TrimSpace(matchedRounds[latestIdx].SessionDate); sd != "" {
							migrated.SessionDate = sd
						} else if matchedRounds[latestIdx].PlayedAtMs > 0 {
							migrated.SessionDate = gameNightDate(time.UnixMilli(matchedRounds[latestIdx].PlayedAtMs))
						} else if strings.TrimSpace(ps.SessionDate) != "" {
							migrated.SessionDate = strings.TrimSpace(ps.SessionDate)
						} else if info, sErr := os.Stat(legacySessionPath); sErr == nil {
							migrated.SessionDate = gameNightDate(info.ModTime())
						}

						outBytes, err := json.MarshalIndent(migrated, "", "  ")
						if err != nil {
							return res, err
						}
						if err := AtomicWriteFile(dstSessionPath, outBytes, 0o600); err != nil {
							return res, err
						}
						res.SessionMigrated = true
					}
				} else if len(ps.Players) > 0 && playersContainPUUID(ps.Players, cleanPUUID) {
					// Legacy session had no rounds yet, only a saved live lobby containing this account:
					// filter memories/crew/hooks strictly to participants in this lobby so other accounts'
					// entries never leak into this account's directory.
					partPUUIDs := make(map[string]bool)
					partIDs := make(map[string]bool)
					partSIDs := make(map[string]bool)
					partNames := make(map[string]bool)
					for _, p := range ps.Players {
						if p.ID != "" {
							partIDs[p.ID] = true
						}
						if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
							partPUUIDs[pu] = true
						} else if isLikelyPUUID(p.ID) {
							partPUUIDs[lcu.CleanPUUID(p.ID)] = true
						}
						if p.SummonerID > 0 {
							partSIDs[fmt.Sprintf("%d", p.SummonerID)] = true
						}
						if nk := normName(p.GameName); nk != "" {
							partNames[nk] = true
						}
						if nk := normName(p.Name); nk != "" {
							partNames[nk] = true
						}
					}
					keyMatchesLobby := func(k string) bool {
						if strings.HasPrefix(k, "puuid:") {
							return partPUUIDs[lcu.CleanPUUID(strings.TrimPrefix(k, "puuid:"))]
						}
						if strings.HasPrefix(k, "sid:") {
							return partSIDs[strings.TrimPrefix(k, "sid:")]
						}
						if strings.HasPrefix(k, "id:") {
							id := strings.TrimPrefix(k, "id:")
							return partIDs[id] || partPUUIDs[lcu.CleanPUUID(id)]
						}
						if strings.HasPrefix(k, "gname:") {
							return partNames[strings.TrimPrefix(k, "gname:")]
						}
						if strings.HasPrefix(k, "name:") {
							return partNames[strings.TrimPrefix(k, "name:")]
						}
						if strings.HasPrefix(k, "gtag:") {
							return partNames[normName(strings.TrimPrefix(k, "gtag:"))]
						}
						return false
					}
					migrated := persistedSession{
						Mode:           ps.Mode,
						RosterSource:   ps.RosterSource,
						GroupsLocked:   ps.GroupsLocked,
						Players:        ps.Players,
						Groups:         ps.Groups,
						LobbySig:       ps.LobbySig,
						LedgerRule:     ps.LedgerRule,
						FactorMemory:   make(map[string]Factor),
						AliasMemory:    make(map[string]string),
						ExcludedMemory: make(map[string]bool),
						KnownCrew:      make(map[string]KnownCrewEntry),
					}
					for _, h := range ps.Hooks {
						if partIDs[h.PlayerAID] && partIDs[h.PlayerBID] {
							migrated.Hooks = append(migrated.Hooks, h)
						}
					}
					for k, v := range ps.FactorMemory {
						if keyMatchesLobby(k) {
							migrated.FactorMemory[k] = v
						}
					}
					for k, v := range ps.AliasMemory {
						if !IsSharedAliasKey(k) && keyMatchesLobby(k) {
							migrated.AliasMemory[k] = v
						}
					}
					for k, v := range ps.ExcludedMemory {
						if v && keyMatchesLobby(k) {
							migrated.ExcludedMemory[k] = true
						}
					}
					for k, v := range ps.KnownCrew {
						if keyMatchesLobby(k) || (v.PUUID != "" && partPUUIDs[lcu.CleanPUUID(v.PUUID)]) {
							migrated.KnownCrew[k] = v
						}
					}
					outBytes, err := json.MarshalIndent(migrated, "", "  ")
					if err != nil {
						return res, err
					}
					if err := AtomicWriteFile(dstSessionPath, outBytes, 0o600); err != nil {
						return res, err
					}
					res.SessionMigrated = true
					res.MatchedByPlayers = true
				}
			}
		}
	}

	// 2. Migrate matching archived nights if dstArchivePath does not already exist
	if _, statErr := os.Stat(dstArchivePath); os.IsNotExist(statErr) && legacyArchivePath != "" {
		if raw, err := os.ReadFile(legacyArchivePath); err == nil {
			var af archiveFile
			if json.Unmarshal(raw, &af) == nil && len(af.Nights) > 0 {
				var matchedNights []ArchivedNight
				for _, n := range af.Nights {
					nid := n.ID
					if nid == "" {
						nid = n.Date
					}
					if alreadyClaimedNights != nil && alreadyClaimedNights[nid] {
						continue
					}
					if nightHasParticipant(n, cleanPUUID, gameName, selfAlias) {
						matchedNights = append(matchedNights, n)
						res.ClaimedNightIDs = append(res.ClaimedNightIDs, nid)
					}
				}
				if len(matchedNights) > 0 {
					outAF := archiveFile{Version: 1, Nights: matchedNights}
					outBytes, err := json.MarshalIndent(outAF, "", "  ")
					if err != nil {
						return res, err
					}
					if err := AtomicWriteFile(dstArchivePath, outBytes, 0o600); err != nil {
						return res, err
					}
					res.ArchiveMigrated = true
				}
			}
		}
	}

	return res, nil
}
