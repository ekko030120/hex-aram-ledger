package damage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestClearLiveLobbyOnlyAffectsLCUAndPreservesManualAndDemo(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "clear_lobby.json"))

	// Manual roster is NOT cleared by ClearLiveLobby
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	if eng.ClearLiveLobby() {
		t.Fatal("ClearLiveLobby must NOT clear a manual roster")
	}
	if len(eng.Snapshot().Players) != 3 {
		t.Fatalf("expected manual 3 players intact, got %d", len(eng.Snapshot().Players))
	}

	// LCU lobby IS cleared by ClearLiveLobby, preserving factors in memory
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", GameName: "房主", DisplayName: "房主", IsLeader: true},
			{PUUID: "u2", GameName: "好友", DisplayName: "好友"},
		},
	})
	if err := eng.RenamePlayer("u2", "大主播"); err != nil {
		t.Fatal(err)
	}
	if !eng.ClearLiveLobby() {
		t.Fatal("ClearLiveLobby should clear LCU lobby")
	}
	if snap := eng.Snapshot(); len(snap.Players) != 0 || snap.RosterSource != "lcu" {
		t.Fatalf("expected 0 players and rosterSource=lcu, got len=%d src=%s", len(snap.Players), snap.RosterSource)
	}
	// Second call is idempotent
	if eng.ClearLiveLobby() {
		t.Fatal("second ClearLiveLobby must be a no-op")
	}
	// Demo mode is NOT disturbed by ClearLiveLobby
	if err := eng.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	if eng.ClearLiveLobby() {
		t.Fatal("ClearLiveLobby must not affect demo mode")
	}
	if !eng.Snapshot().IsDemo {
		t.Fatal("expected still in demo mode")
	}
}

func TestMultiplayerLobbyAutoLiftsExcludedMemoryAndRecordsKnownCrewWhileSameLobbyKeepsManualExclude(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "lobby_unban.json")
	eng := NewEngine(storePath)

	// Step 1: 3-man lobby where p3 is manually excluded as stranger
	lobby3 := &lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", GameName: "我", DisplayName: "我", IsLeader: true},
			{PUUID: "p2", GameName: "友二", DisplayName: "友二"},
			{PUUID: "p3", GameName: "路人三", DisplayName: "路人三"},
		},
	}
	eng.SyncLobbyMembers(lobby3)
	if err := eng.SetPlayerExcluded("p3", true); err != nil {
		t.Fatal(err)
	}

	// Periodic re-read of the SAME lobby MUST preserve manual exclusion of p3!
	eng.SyncLobbyMembers(lobby3)
	for _, p := range eng.Snapshot().Players {
		if p.ID == "p3" && !p.Excluded {
			t.Fatal("same-lobby periodic re-read must NOT undo manual exclusion")
		}
	}

	// Step 2: Leave lobby, then start a NEW 2-man lobby with p3 -> p3's historical excludedMemory MUST auto-lift!
	eng.ClearLiveLobby()
	lobby2 := &lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", GameName: "我", DisplayName: "我", IsLeader: true},
			{PUUID: "p3", GameName: "路人三", DisplayName: "路人三"},
		},
	}
	eng.SyncLobbyMembers(lobby2)
	for _, p := range eng.Snapshot().Players {
		if p.ID == "p3" && p.Excluded {
			t.Fatal("joining a new multiplayer lobby together must auto-lift historical excludedMemory ban")
		}
	}

	// Reload from disk: p3 must be remembered in persistent knownCrew (L3 local acquaintance book)!
	reloaded := NewEngine(storePath)
	ok, reason := reloaded.IsLocalAcquaintance("p3", "路人三")
	if !ok || reason == "" {
		t.Fatalf("expected p3 recognized in persistent local acquaintance book, got ok=%v reason=%q", ok, reason)
	}
	// Unknown stranger with default 100 factor must NOT be treated as acquaintance
	if ok2, r2 := reloaded.IsLocalAcquaintance("stranger-x", "纯路人"); ok2 {
		t.Fatalf("unknown stranger must not match local acquaintance book, got reason=%q", r2)
	}
}

func TestCrewFilterExcludedPlayersRestoreAndDeleteRoundAndInPlaceHooks(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "ops.json"))
	// User sits alone in 1-person LCU lobby on Tab 0
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "me", GameName: "房主", DisplayName: "房主", IsLeader: true},
		},
	})

	// Historical import of a 5-player game where crew detector identified 3 crew (me, f1, f2) + 2 strangers (s1, s2)
	r1, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "HIST_101",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1020,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "房主#1111", ChampionID: 126, ChampionName: "杰斯", Damage: 52000, Kills: 14, Deaths: 6, Assists: 18},
			{PUUID: "f1", SummonerName: "好友一#2222", ChampionID: 145, ChampionName: "卡莎", Damage: 46000, Kills: 12, Deaths: 5, Assists: 16},
			{PUUID: "f2", SummonerName: "好友二#3333", ChampionID: 99, ChampionName: "拉克丝", Damage: 38000, Kills: 8, Deaths: 4, Assists: 25},
			{PUUID: "s1", SummonerName: "补位路人甲#4444", ChampionID: 63, ChampionName: "布兰德", Damage: 61000, Kills: 16, Deaths: 9, Assists: 20},
			{PUUID: "s2", SummonerName: "补位路人乙#5555", ChampionID: 54, ChampionName: "墨菲特", Damage: 29000, Kills: 4, Deaths: 8, Assists: 22},
		},
	}, IngestOptions{
		Historical:  true,
		CrewPUUIDs:  map[string]bool{"me": true, "f1": true, "f2": true},
		CrewSummary: "3人车队 · 含2好友",
		CrewSource:  "L3_friends",
	})
	if err != nil {
		t.Fatalf("ApplyMatchIngestWithOptions failed: %v", err)
	}
	// Tab 0 MUST still have ONLY 1 player (me)
	if snap := eng.Snapshot(); len(snap.Players) != 1 || snap.Players[0].PUUID != "me" {
		t.Fatalf("historical import must not touch Tab 0 solo lobby, got %+v", snap.Players)
	}
	// Round 1 must have 3 active players + 2 full ExcludedPlayers with exact damage/KDA/PUUID
	if len(r1.ExcludedPlayers) != 2 || r1.ExcludedPlayers[0].RawDamage != 61000 || r1.ExcludedPlayers[0].PUUID != "s1" {
		t.Fatalf("expected 2 full ExcludedPlayers preserving s1 (61000 dmg), got %+v", r1.ExcludedPlayers)
	}
	if r1.CrewSummary != "3人车队 · 含2好友" {
		t.Fatalf("expected crewSummary preserved, got %q", r1.CrewSummary)
	}

	// Add an in-place side hook directly on Tab 1 (me vs f1 at 1:1.2) while Tab 0 only has 1 player!
	r1Hooked, err := eng.AddRoundHook(r1.ID, "me", "f1", 100, 120, false, true, "昨晚补挂")
	if err != nil {
		t.Fatalf("AddRoundHook failed: %v", err)
	}
	// 52000*1.0 = 52000 vs 46000*1.2 = 55200 -> 好友一 wins!
	if len(r1Hooked.HookResults) != 1 || r1Hooked.HookResults[0].WinnerID != "f1" {
		t.Fatalf("expected f1 to win 1:1.2 hook (55200 > 52000), got %+v", r1Hooked.HookResults)
	}

	// Restore s1 (smurf friend!) back into Round 1 -> lossless 61000 dmg restored & hook preserved!
	r1Restored, err := eng.RestorePlayerToRound(r1.ID, "s1")
	if err != nil {
		t.Fatalf("RestorePlayerToRound failed: %v", err)
	}
	if len(r1Restored.ExcludedPlayers) != 1 || r1Restored.ExcludedPlayers[0].PUUID != "s2" {
		t.Fatalf("expected only s2 remaining in ExcludedPlayers, got %+v", r1Restored.ExcludedPlayers)
	}
	if len(r1Restored.HookResults) != 1 || r1Restored.HookResults[0].WinnerID != "f1" {
		t.Fatalf("expected round hook preserved after restore, got %+v", r1Restored.HookResults)
	}
	foundS1 := false
	for _, g := range r1Restored.Groups {
		for _, sp := range g.Players {
			if sp.PlayerID == "s1" && sp.RawDamage == 61000 && sp.Kills == 16 {
				foundS1 = true
			}
		}
	}
	if !foundS1 {
		t.Fatalf("expected s1 restored with exact 61000 damage and 16 kills, got %+v", r1Restored.Groups)
	}
	// Restored player must also be recorded in knownCrew
	if ok, _ := eng.IsLocalAcquaintance("s1", "补位路人甲"); !ok {
		t.Fatal("restored player must be added to persistent knownCrew")
	}

	// Delete the in-place hook
	r1NoHook, err := eng.DeleteRoundHook(r1.ID, r1Restored.HookResults[0].HookID)
	if err != nil || len(r1NoHook.HookResults) != 0 {
		t.Fatalf("DeleteRoundHook failed: err=%v hooks=%+v", err, r1NoHook.HookResults)
	}

	// Import a 2nd round, then delete Round 1 -> Round 2 renumbers to #1 cleanly
	r2, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "HIST_102", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "房主", Damage: 40000},
			{PUUID: "f1", SummonerName: "好友一", Damage: 35000},
		},
	}, IngestOptions{Historical: true})
	if err != nil {
		t.Fatal(err)
	}
	delGID, err := eng.DeleteRound(r1.ID)
	if err != nil || delGID != "HIST_101" {
		t.Fatalf("DeleteRound failed: gid=%q err=%v", delGID, err)
	}
	snapAfterDel := eng.Snapshot()
	if len(snapAfterDel.History) != 1 || snapAfterDel.History[0].ID != r2.ID || snapAfterDel.History[0].RoundNumber != 1 {
		t.Fatalf("expected Round 2 renumbered to #1 after deleting Round 1, got %+v", snapAfterDel.History)
	}
}

func TestOvernightLedgerDetectionContinueResetAndLegacyMtimeFallback(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "overnight.json")
	day1 := time.Date(2026, 12, 14, 23, 40, 0, 0, time.Local)
	day2 := time.Date(2026, 12, 15, 19, 10, 0, 0, time.Local)

	eng1 := NewEngine(storePath)
	eng1.SetNowFunc(func() time.Time { return day1 })
	if err := eng1.SetManualRoster([]string{"甲", "乙"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := eng1.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{Name: "甲", RawDamage: 40000},
			{Name: "乙", RawDamage: 30000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Same day: NO overnight banner
	if ov := eng1.Snapshot().OvernightLedger; ov != nil {
		t.Fatalf("same day must not trigger overnight banner, got %+v", ov)
	}

	// Next day startup: overnight banner MUST appear with "昨日", 1 round, last time "23:40"
	eng2 := NewEngine(storePath)
	eng2.SetNowFunc(func() time.Time { return day2 })
	ov := eng2.Snapshot().OvernightLedger
	if ov == nil || ov.DateLabel != "昨日" || ov.RoundCount != 1 || ov.LastTime != "23:40" {
		t.Fatalf("expected overnight banner for yesterday's ledger, got %+v", ov)
	}

	// Clicking "继续沿用" dismisses banner for today and keeps history intact!
	eng2.ContinueOvernightLedger()
	if snap := eng2.Snapshot(); snap.OvernightLedger != nil || len(snap.History) != 1 {
		t.Fatalf("ContinueOvernightLedger must dismiss banner and preserve history, got ov=%+v hist=%d", snap.OvernightLedger, len(snap.History))
	}

	// Legacy file without sessionDate falls back to file ModTime
	legacyPath := filepath.Join(t.TempDir(), "legacy_ov.json")
	if err := os.WriteFile(legacyPath, []byte(`{
		"mode": "2+2+1",
		"rosterSource": "manual",
		"history": [{"id":"r1","roundNumber":1,"createdAt":"22:15","mode":"2+2+1","groups":[]}]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	yesterdayTime := time.Now().AddDate(0, 0, -1)
	if err := os.Chtimes(legacyPath, yesterdayTime, yesterdayTime); err != nil {
		t.Fatal(err)
	}
	engLegacy := NewEngine(legacyPath)
	if ovL := engLegacy.Snapshot().OvernightLedger; ovL == nil || ovL.DateLabel != "昨日" || ovL.RoundCount != 1 {
		t.Fatalf("expected legacy file mtime fallback overnight banner, got %+v", ovL)
	}
	// Clicking "开启今晚新局" (ResetTonight) clears history and banner!
	if err := engLegacy.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	if snap := engLegacy.Snapshot(); snap.OvernightLedger != nil || len(snap.History) != 0 {
		t.Fatalf("ResetTonight must clear overnight banner and history, got ov=%+v hist=%d", snap.OvernightLedger, len(snap.History))
	}
}

func TestClearLiveLobbyJSONNonNullPlayersAndPlaceholderFalse(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "empty_lcu_json.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "me", GameName: "我本人", DisplayName: "我本人", IsLeader: true},
		},
	})
	if !eng.ClearLiveLobby() {
		t.Fatal("expected ClearLiveLobby to return true")
	}
	snap := eng.Snapshot()
	if snap.Placeholder {
		t.Fatal("empty LCU lobby (rosterSource=lcu, len=0) MUST have Placeholder=false so UI renders empty-lobby card")
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	js := string(raw)
	if !strings.Contains(js, `"players":[]`) {
		t.Fatalf("empty LCU lobby MUST serialize players as [] (never null, which breaks UI sync), got: %s", js)
	}
	if !strings.Contains(js, `"groups":[]`) || !strings.Contains(js, `"hooks":[]`) || !strings.Contains(js, `"history":[]`) {
		t.Fatalf("expected non-null empty arrays for groups/hooks/history, got: %s", js)
	}
}

func TestHistoricalImportSkipsLiveTab0HooksExplicitRoundIDValidationAndRestorePreservesCustomGroups(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "hist_hooks_restore.json"))
	// Tab 0 has a 5-person LCU lobby with custom swapped groups (A=[me, f2] B=[f1] x2 C=[f3, s5]) and an active hook
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "me", GameName: "房主", DisplayName: "房主", IsLeader: true},
			{PUUID: "f1", GameName: "友一", DisplayName: "友一"},
			{PUUID: "f2", GameName: "友二", DisplayName: "友二"},
			{PUUID: "f3", GameName: "友三", DisplayName: "友三"},
			{PUUID: "s5", GameName: "路人五", DisplayName: "路人五"},
		},
	})
	if err := eng.SwapPlayers("f1", "f2"); err != nil {
		t.Fatalf("SwapPlayers failed: %v", err)
	}
	if _, err := eng.AddHookWithOptions("me", "f1", 100, 150, false, true, "下一局单局挂包"); err != nil {
		t.Fatalf("AddHookWithOptions failed: %v", err)
	}

	// 1. Historical import MUST NOT silently run tonight's live Tab 0 single-round package!
	rHist, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "HIST_NO_LIVE_HOOK", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "房主", Damage: 40000},
			{PUUID: "f1", SummonerName: "友一", Damage: 35000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatalf("historical ingest failed: %v", err)
	}
	if len(rHist.HookResults) != 0 {
		t.Fatalf("historical import must NOT inherit live Tab 0 single-round packages, got %+v", rHist.HookResults)
	}

	// 2. Explicit nonexistent roundID in AddRoundHook / RestorePlayerToRound must error (not mutate last round!)
	if _, err := eng.AddRoundHook("nonexistent_round", "me", "f1", 100, 100, false, true, ""); err == nil {
		t.Fatal("expected error for explicit nonexistent roundID in AddRoundHook")
	}
	if _, err := eng.RestorePlayerToRound("nonexistent_round", "s5"); err == nil {
		t.Fatal("expected error for explicit nonexistent roundID in RestorePlayerToRound")
	}

	// 3. Live 5-player settlement with the custom swapped 212, then exclude & restore s5 -> the same layout comes back.
	rLive, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "LIVE_SWAP_5P", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "房主", Damage: 40000},
			{PUUID: "f1", SummonerName: "友一", Damage: 38000},
			{PUUID: "f2", SummonerName: "友二", Damage: 36000},
			{PUUID: "f3", SummonerName: "友三", Damage: 34000},
			{PUUID: "s5", SummonerName: "路人五", Damage: 50000},
		},
	}, IngestOptions{})
	if err != nil {
		t.Fatalf("live ingest failed: %v", err)
	}
	if _, err := eng.ExcludePlayerFromRound(rLive.ID, "s5"); err != nil {
		t.Fatalf("ExcludePlayerFromRound failed: %v", err)
	}
	restored, err := eng.RestorePlayerToRound(rLive.ID, "s5")
	if err != nil {
		t.Fatalf("RestorePlayerToRound failed: %v", err)
	}
	groupMembers := make(map[string][]string)
	groupMult := make(map[string]int)
	for _, g := range restored.Groups {
		groupMult[g.ID] = g.Multiplier
		for _, sp := range g.Players {
			groupMembers[g.ID] = append(groupMembers[g.ID], sp.PlayerID)
		}
	}
	aHas := strings.Join(groupMembers["A"], ",")
	bHas := strings.Join(groupMembers["B"], ",")
	cHas := strings.Join(groupMembers["C"], ",")
	if aHas != "me,f2" || bHas != "f1" || cHas != "f3,s5" || groupMult["B"] != 2 {
		t.Fatalf("expected custom groups preserved (A=me,f2 B=f1 x2 C=f3,s5), got A=%s B=%s C=%s (mult=%d)", aHas, bHas, cHas, groupMult["B"])
	}
}

// A gaming night that runs past midnight is one ledger: no "昨日账本" prompt at 00:30, rounds after
// midnight carry the evening's date, and the prompt only appears on the next evening.
func TestNightPastMidnightStaysOneLedger(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "night.json")
	clock := time.Date(2026, 12, 14, 23, 40, 0, 0, time.Local)
	eng := NewEngine(storePath)
	eng.SetNowFunc(func() time.Time { return clock })
	if err := eng.SetManualRoster([]string{"甲", "乙"}, 0); err != nil {
		t.Fatal(err)
	}
	settle := func() {
		t.Helper()
		if _, err := eng.SettleManual(ManualSettleInput{Players: []ManualSettlePlayer{
			{Name: "甲", RawDamage: 40000}, {Name: "乙", RawDamage: 30000},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	settle()

	clock = time.Date(2026, 12, 15, 0, 30, 0, 0, time.Local) // same night, after midnight
	if ov := eng.Snapshot().OvernightLedger; ov != nil {
		t.Fatalf("no overnight prompt in the middle of the night: %+v", ov)
	}
	settle()
	h := eng.Snapshot().History
	if len(h) != 2 || h[1].SessionDate != "2026-12-14" {
		t.Fatalf("a round at 00:30 belongs to the 12-14 night, got %+v", h[len(h)-1].SessionDate)
	}

	clock = time.Date(2026, 12, 15, 19, 10, 0, 0, time.Local) // next evening
	if ov := eng.Snapshot().OvernightLedger; ov == nil || ov.DateLabel != "昨日" || ov.RoundCount != 2 {
		t.Fatalf("next evening must offer to start a new ledger, got %+v", ov)
	}
}
