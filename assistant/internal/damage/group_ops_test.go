package damage

import (
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func makeFiveLobbySnapshot() *lcu.LobbySnapshot {
	return &lcu.LobbySnapshot{
		PartyID:  "party-5p",
		QueueID:  2400,
		GameMode: "KIWI",
		MapID:    12,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", SummonerID: 1, GameName: "玩家甲", TagLine: "1001", DisplayName: "玩家甲", IsLeader: true},
			{PUUID: "pu-2", SummonerID: 2, GameName: "玩家乙", TagLine: "1002", DisplayName: "玩家乙"},
			{PUUID: "pu-3", SummonerID: 3, GameName: "玩家丙", TagLine: "1003", DisplayName: "玩家丙"},
			{PUUID: "pu-4", SummonerID: 4, GameName: "玩家丁", TagLine: "1004", DisplayName: "玩家丁"},
			{PUUID: "pu-5", SummonerID: 5, GameName: "玩家戊", TagLine: "1005", DisplayName: "玩家戊"},
		},
	}
}

func groupOfPlayer(groups []Group, pid string) (Group, bool) {
	for _, g := range groups {
		for _, id := range g.PlayerIDs {
			if id == pid {
				return g, true
			}
		}
	}
	return Group{}, false
}

func settledGroupOfPlayer(r RoundResult, pid string) (SettledGroup, bool) {
	for _, g := range r.Groups {
		for _, sp := range g.Players {
			if sp.PlayerID == pid {
				return g, true
			}
		}
	}
	return SettledGroup{}, false
}

func TestLiveManualTeamSelection212AndSurvivesChampSelectAndSettlement(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())

	// Apply initial 1F-5F floors: pu-1..pu-5 => A:[pu-1,pu-2] B:[pu-3] C:[pu-4,pu-5]
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-1", Name: "玩家甲"},
		{Floor: 2, PUUID: "pu-2", Name: "玩家乙"},
		{Floor: 3, PUUID: "pu-3", Name: "玩家丙"},
		{Floor: 4, PUUID: "pu-4", Name: "玩家丁"},
		{Floor: 5, PUUID: "pu-5", Name: "玩家戊"},
	})
	snap := eng.Snapshot()
	if !snap.FloorOrdered || snap.GroupsLocked {
		t.Fatalf("expected unlocked floor-ordered start, got floorOrdered=%v locked=%v", snap.FloorOrdered, snap.GroupsLocked)
	}

	// 1-click assign pu-1 to B (x2 solo): should smart-swap pu-1 <-> pu-3 and auto-lock
	if err := eng.AssignPlayerToGroup("pu-1", "B"); err != nil {
		t.Fatalf("AssignPlayerToGroup failed: %v", err)
	}
	snap = eng.Snapshot()
	if !snap.GroupsLocked || snap.FloorOrdered {
		t.Fatalf("expected locked manual state, got locked=%v floorOrdered=%v", snap.GroupsLocked, snap.FloorOrdered)
	}
	gB, ok := groupOfPlayer(snap.Groups, "pu-1")
	if !ok || gB.ID != "B" || gB.Multiplier != 2 || len(gB.PlayerIDs) != 1 {
		t.Fatalf("expected pu-1 solo x2 in B, got %+v", gB)
	}
	gA, ok := groupOfPlayer(snap.Groups, "pu-3")
	if !ok || gA.ID != "A" || len(gA.PlayerIDs) != 2 {
		t.Fatalf("expected old B player pu-3 smart-swapped into A (2p), got %+v", gA)
	}
	for _, g := range snap.Groups {
		if strings.Contains(g.Subtitle, "楼") {
			t.Fatalf("stale floor subtitle leaked after manual pick: %+v", g)
		}
	}

	// Subsequent ChampSelect update with totally reversed floors MUST NOT overwrite manual picks
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-5", Name: "玩家戊"},
		{Floor: 2, PUUID: "pu-4", Name: "玩家丁"},
		{Floor: 3, PUUID: "pu-2", Name: "玩家乙"},
		{Floor: 4, PUUID: "pu-3", Name: "玩家丙"},
		{Floor: 5, PUUID: "pu-1", Name: "玩家甲"},
	})
	snap = eng.Snapshot()
	if g, _ := groupOfPlayer(snap.Groups, "pu-1"); g.ID != "B" {
		t.Fatalf("ChampSelect overwrote manual 212 team! pu-1 now in %+v", g)
	}

	// Dodge / ClearLiveFloors MUST NOT wipe locked manual teams
	eng.ClearLiveFloors()
	snap = eng.Snapshot()
	if !snap.GroupsLocked {
		t.Fatalf("ClearLiveFloors unexpectedly unlocked manual teams")
	}
	if g, _ := groupOfPlayer(snap.Groups, "pu-1"); g.ID != "B" {
		t.Fatalf("ClearLiveFloors wiped manual 212 team! pu-1 now in %+v", g)
	}

	// Live post-game settlement MUST honor manual teams (pu-1 in B gets x2 => 25000*2 = 50000 wins!)
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:          "live-212-manual",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 900,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-5", SummonerName: "玩家戊", Floor: 1, Damage: 22000},
			{PUUID: "pu-4", SummonerName: "玩家丁", Floor: 2, Damage: 21000},
			{PUUID: "pu-2", SummonerName: "玩家乙", Floor: 3, Damage: 18000},
			{PUUID: "pu-3", SummonerName: "玩家丙", Floor: 4, Damage: 19000},
			{PUUID: "pu-1", SummonerName: "玩家甲", Floor: 5, Damage: 25000},
		},
	}, IngestOptions{Historical: false})
	if err != nil {
		t.Fatalf("ApplyMatchIngestWithOptions failed: %v", err)
	}
	if !rr.GroupsCustomized || !rr.FloorsKnown {
		t.Fatalf("expected GroupsCustomized=true FloorsKnown=true, got custom=%v floors=%v", rr.GroupsCustomized, rr.FloorsKnown)
	}
	sgB, ok := settledGroupOfPlayer(*rr, "pu-1")
	if !ok || sgB.ID != "B" || sgB.Multiplier != 2 || sgB.ScoredDamage != 50000 || !sgB.IsWinner {
		t.Fatalf("expected pu-1 to win in B x2 with 50000 scored damage, got %+v", sgB)
	}

	// UnlockGroups with floors present restores floor-ordered 1-2F / 3F / 4-5F
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-5", Name: "玩家戊"},
		{Floor: 2, PUUID: "pu-4", Name: "玩家丁"},
		{Floor: 3, PUUID: "pu-2", Name: "玩家乙"},
		{Floor: 4, PUUID: "pu-3", Name: "玩家丙"},
		{Floor: 5, PUUID: "pu-1", Name: "玩家甲"},
	})
	eng.UnlockGroups()
	snap = eng.Snapshot()
	if snap.GroupsLocked || !snap.FloorOrdered {
		t.Fatalf("expected UnlockGroups to restore floor ordering, got locked=%v floorOrdered=%v", snap.GroupsLocked, snap.FloorOrdered)
	}
	if g, _ := groupOfPlayer(snap.Groups, "pu-2"); g.ID != "B" {
		t.Fatalf("expected 3F pu-2 back in B after UnlockGroups, got %+v", g)
	}
}

func TestLiveLockSwap22AndCustom10(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())

	// LockGroups locks without shuffling
	before := eng.Snapshot().Groups
	if err := eng.LockGroups(); err != nil {
		t.Fatalf("LockGroups failed: %v", err)
	}
	snap := eng.Snapshot()
	if !snap.GroupsLocked {
		t.Fatalf("expected GroupsLocked=true after LockGroups")
	}
	if len(snap.Groups) != len(before) || snap.Groups[1].PlayerIDs[0] != before[1].PlayerIDs[0] {
		t.Fatalf("LockGroups unexpectedly reshuffled groups")
	}

	// SwapPlayersLocked works EVEN when already locked
	if err := eng.SwapPlayersLocked("pu-1", "pu-5"); err != nil {
		t.Fatalf("SwapPlayersLocked failed while locked: %v", err)
	}
	snap = eng.Snapshot()
	if !snap.GroupsLocked {
		t.Fatalf("expected GroupsLocked=true after SwapPlayersLocked")
	}
	if g, _ := groupOfPlayer(snap.Groups, "pu-5"); g.ID != "A" {
		t.Fatalf("expected pu-5 swapped to A, got %+v", g)
	}
	if g, _ := groupOfPlayer(snap.Groups, "pu-1"); g.ID != "C" {
		t.Fatalf("expected pu-1 swapped to C, got %+v", g)
	}

	// Mode22: assign player to OUT, and reject emptying main pot
	eng.SetMode(Mode22)
	if err := eng.AssignPlayerToGroup("pu-1", "OUT"); err != nil {
		t.Fatalf("Mode22 assign to OUT failed: %v", err)
	}
	snap = eng.Snapshot()
	if g, ok := groupOfPlayer(snap.Groups, "pu-1"); !ok || g.ID != "OUT" || !g.OutsideMain {
		t.Fatalf("expected pu-1 in OUT bench, got %+v", g)
	}
	// Move remaining main-pot players until only 1 remains; trying to move that last main player to OUT must error
	mainRemaining := make([]string, 0)
	for _, g := range snap.Groups {
		if !g.OutsideMain {
			mainRemaining = append(mainRemaining, g.PlayerIDs...)
		}
	}
	if len(mainRemaining) < 2 {
		t.Fatalf("expected at least 2 players left in main pot, got %+v", mainRemaining)
	}
	for _, pid := range mainRemaining[:len(mainRemaining)-1] {
		if err := eng.AssignPlayerToGroup(pid, "OUT"); err != nil {
			t.Fatalf("unexpected error moving %s to OUT while main pot still has >=2 players: %v", pid, err)
		}
	}
	lastMain := mainRemaining[len(mainRemaining)-1]
	if err := eng.AssignPlayerToGroup(lastMain, "OUT"); err == nil {
		t.Fatalf("expected error preventing last main-pot player %s from moving to OUT", lastMain)
	}

	// ModeSolo rejects manual team assignment / locking
	eng.SetMode(ModeSolo)
	if err := eng.AssignPlayerToGroup("pu-1", "A"); err == nil {
		t.Fatalf("expected ModeSolo AssignPlayerToGroup error")
	}
	if err := eng.LockGroups(); err == nil {
		t.Fatalf("expected ModeSolo LockGroups error")
	}

	// ModeCustom10 syncs TeamID on assign
	eng.SetMode(ModeCustom10)
	if err := eng.AssignPlayerToGroup("pu-1", "RED"); err != nil {
		t.Fatalf("ModeCustom10 assign to RED failed: %v", err)
	}
	snap = eng.Snapshot()
	if g, _ := groupOfPlayer(snap.Groups, "pu-1"); g.ID != "RED" {
		t.Fatalf("expected pu-1 in RED, got %+v", g)
	}
	for _, p := range snap.Players {
		if p.ID == "pu-1" && p.TeamID != 200 {
			t.Fatalf("expected pu-1 TeamID=200 after RED assign, got %d", p.TeamID)
		}
	}
}

func TestSettledRoundManualTeamSelectionAndResetToFloors(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())
	if err := eng.LockGroups(); err != nil {
		t.Fatal(err)
	}
	liveBefore := eng.Snapshot()

	// Import a historical match with NO floors (different crew / decoupled from Tab 0)
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:          "hist-no-floors",
		QueueName:       "极地大乱斗",
		GameDurationSec: 1020,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "hp-1", SummonerName: "历史甲", Damage: 10000},
			{PUUID: "hp-2", SummonerName: "历史乙", Damage: 12000},
			{PUUID: "hp-3", SummonerName: "历史丙", Damage: 15000},
			{PUUID: "hp-4", SummonerName: "历史丁", Damage: 25000},
			{PUUID: "hp-5", SummonerName: "历史戊", Damage: 26000},
		},
	}, IngestOptions{KeepLiveRoster: true, Historical: true})
	if err != nil {
		t.Fatalf("historical ingest failed: %v", err)
	}
	if rr.FloorsKnown || rr.GroupsCustomized {
		t.Fatalf("expected FloorsKnown=false GroupsCustomized=false for floorless import, got floors=%v custom=%v", rr.FloorsKnown, rr.GroupsCustomized)
	}
	// Default import: A=[hp-1,hp-2]=22000, B=[hp-3]*2=30000, C=[hp-4,hp-5]=51000 => C wins
	if len(rr.WinnerLabels) != 1 || rr.WinnerLabels[0] != "C 组" {
		t.Fatalf("unexpected initial winner: %+v", rr.WinnerLabels)
	}

	// ResetRoundGroupsToFloors MUST fail cleanly when no floors were recorded
	if _, err := eng.ResetRoundGroupsToFloors(rr.ID); err == nil {
		t.Fatalf("expected ResetRoundGroupsToFloors to fail when FloorsKnown=false")
	}

	// Now user corrects the team on Tab 1: hp-5 (26000) was actually the B x2 solo!
	updated, err := eng.AssignRoundPlayerGroup(rr.ID, "hp-5", "B")
	if err != nil {
		t.Fatalf("AssignRoundPlayerGroup failed: %v", err)
	}
	if !updated.GroupsCustomized || updated.FloorsKnown {
		t.Fatalf("expected GroupsCustomized=true FloorsKnown=false, got custom=%v floors=%v", updated.GroupsCustomized, updated.FloorsKnown)
	}
	// Smart swap moved hp-3 into C => A:[hp-1,hp-2]=22000, B:[hp-5]*2=52000, C:[hp-4,hp-3]=40000 => B wins!
	if len(updated.WinnerLabels) != 1 || updated.WinnerLabels[0] != "B 组" {
		t.Fatalf("expected B 组 winner after assigning hp-5 to B, got %+v", updated.WinnerLabels)
	}
	if !strings.Contains(updated.ReportText, "B 组") {
		t.Fatalf("expected refreshed ReportText to reflect new winner, got: %s", updated.ReportText)
	}

	// Verify NightLedger is zero-sum and Leaderboard reflects new winner (hp-5 has 1 win, hp-4 has 0)
	snap := eng.Snapshot()
	sumNet := 0
	for _, b := range snap.NightLedger.Balances {
		sumNet += b.Net
	}
	if sumNet != 0 {
		t.Fatalf("NightLedger not zero-sum after round team edit: sum=%d balances=%+v", sumNet, snap.NightLedger.Balances)
	}
	for _, e := range snap.Leaderboard.Entries {
		if e.Name == "历史戊" && e.Wins != 1 {
			t.Fatalf("expected 历史戊 to have 1 win on leaderboard, got %+v", e)
		}
		if e.Name == "历史丁" && e.Wins != 0 {
			t.Fatalf("expected 历史丁 to have 0 wins on leaderboard after team edit, got %+v", e)
		}
	}

	// Verify Tab 0 live lobby was NEVER mutated!
	if len(snap.Players) != len(liveBefore.Players) || !snap.GroupsLocked || snap.Groups[1].PlayerIDs[0] != liveBefore.Groups[1].PlayerIDs[0] {
		t.Fatalf("Tab 1 team edit leaked into Tab 0! before=%+v after=%+v", liveBefore.Groups, snap.Groups)
	}

	// Test SwapRoundPlayers on Tab 1: swap hp-1 <-> hp-4 => A=[hp-4,hp-2]=37000, C=[hp-1,hp-3]=25000
	swapped, err := eng.SwapRoundPlayers(rr.ID, "hp-1", "hp-4")
	if err != nil {
		t.Fatalf("SwapRoundPlayers failed: %v", err)
	}
	sgA, _ := settledGroupOfPlayer(*swapped, "hp-4")
	if sgA.ID != "A" || sgA.RawDamage != 37000 {
		t.Fatalf("expected hp-4 in A with raw 37000 after swap, got %+v", sgA)
	}

	// Test emptying B temporarily (move hp-5 from B -> C), then restoring B (move hp-4 -> B)
	emptyB, err := eng.AssignRoundPlayerGroup(rr.ID, "hp-5", "C")
	if err != nil {
		t.Fatalf("AssignRoundPlayerGroup moving solo B out failed: %v", err)
	}
	if _, ok := settledGroupOfPlayer(*emptyB, "hp-5"); !ok {
		t.Fatalf("expected hp-5 present after moving B->C")
	}
	restoredB, err := eng.AssignRoundPlayerGroup(rr.ID, "hp-4", "B")
	if err != nil {
		t.Fatalf("AssignRoundPlayerGroup restoring B failed: %v", err)
	}
	sgB2, ok := settledGroupOfPlayer(*restoredB, "hp-4")
	if !ok || sgB2.ID != "B" || sgB2.Multiplier != 2 {
		t.Fatalf("expected hp-4 in B x2 after restoring B, got %+v", sgB2)
	}

	// Reapplying hooks (syncCurrentHooks=true) on the same mode MUST preserve custom teams!
	reapplied, err := eng.RecomputeRound(rr.ID, Mode221, false, true)
	if err != nil {
		t.Fatalf("RecomputeRound(syncCurrentHooks=true) failed: %v", err)
	}
	if !reapplied.GroupsCustomized {
		t.Fatalf("expected RecomputeRound(syncCurrentHooks=true) to preserve GroupsCustomized=true")
	}
	if sgCheck, _ := settledGroupOfPlayer(*reapplied, "hp-4"); sgCheck.ID != "B" {
		t.Fatalf("RecomputeRound(syncCurrentHooks=true) overwrote customized teams: %+v", sgCheck)
	}

	// Now test a round WITH complete floors: customize -> ResetRoundGroupsToFloors restores 1F-5F
	rrFloors, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:          "hist-with-floors",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 840,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "fp-1", SummonerName: "楼层一", Floor: 1, Damage: 20000},
			{PUUID: "fp-2", SummonerName: "楼层二", Floor: 2, Damage: 20000},
			{PUUID: "fp-3", SummonerName: "楼层三", Floor: 3, Damage: 21000},
			{PUUID: "fp-4", SummonerName: "楼层四", Floor: 4, Damage: 15000},
			{PUUID: "fp-5", SummonerName: "楼层五", Floor: 5, Damage: 15000},
		},
	}, IngestOptions{KeepLiveRoster: true, Historical: true})
	if err != nil {
		t.Fatalf("floored ingest failed: %v", err)
	}
	if !rrFloors.FloorsKnown || rrFloors.GroupsCustomized {
		t.Fatalf("expected FloorsKnown=true GroupsCustomized=false, got floors=%v custom=%v", rrFloors.FloorsKnown, rrFloors.GroupsCustomized)
	}
	edited, err := eng.AssignRoundPlayerGroup(rrFloors.ID, "fp-1", "B")
	if err != nil {
		t.Fatal(err)
	}
	if !edited.GroupsCustomized || !edited.FloorsKnown {
		t.Fatalf("expected GroupsCustomized=true FloorsKnown=true after edit")
	}
	resetRes, err := eng.ResetRoundGroupsToFloors(rrFloors.ID)
	if err != nil {
		t.Fatalf("ResetRoundGroupsToFloors failed: %v", err)
	}
	if resetRes.GroupsCustomized || !resetRes.FloorsKnown {
		t.Fatalf("expected GroupsCustomized=false FloorsKnown=true after floor reset, got custom=%v floors=%v", resetRes.GroupsCustomized, resetRes.FloorsKnown)
	}
	if sgF3, _ := settledGroupOfPlayer(*resetRes, "fp-3"); sgF3.ID != "B" {
		t.Fatalf("expected 3F fp-3 back in B after floor reset, got %+v", sgF3)
	}
}

func TestDecoupledIngestUseLiveGroupsIfMatching(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())
	// Host manually picks pu-5 as B x2 solo and locks Tab 0
	if err := eng.AssignPlayerToGroup("pu-5", "B"); err != nil {
		t.Fatal(err)
	}

	// PullLatestMatch fallback for just-finished match (no floors in match history, shuffled order)
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:          "just-finished-no-floors",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 900,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-4", SummonerName: "玩家丁", Damage: 16000},
			{PUUID: "pu-1", SummonerName: "玩家甲", Damage: 17000},
			{PUUID: "pu-2", SummonerName: "玩家乙", Damage: 18000},
			{PUUID: "pu-5", SummonerName: "玩家戊", Damage: 24000},
			{PUUID: "pu-3", SummonerName: "玩家丙", Damage: 19000},
		},
	}, IngestOptions{KeepLiveRoster: true, Historical: true, UseLiveGroupsIfMatching: true})
	if err != nil {
		t.Fatalf("ingest failed: %v", err)
	}
	if !rr.GroupsCustomized {
		t.Fatalf("expected GroupsCustomized=true when projected from locked Tab 0")
	}
	sgB, ok := settledGroupOfPlayer(*rr, "pu-5")
	if !ok || sgB.ID != "B" || sgB.Multiplier != 2 || sgB.ScoredDamage != 48000 {
		t.Fatalf("expected pu-5 projected to B x2 (48000), got %+v", sgB)
	}

	// Different crew (only 3/5 overlap) with UseLiveGroupsIfMatching=true must NOT project Tab 0 groups
	rrDiff, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:          "different-crew",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 900,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "玩家甲", Damage: 17000},
			{PUUID: "pu-2", SummonerName: "玩家乙", Damage: 18000},
			{PUUID: "pu-5", SummonerName: "玩家戊", Damage: 24000},
			{PUUID: "other-4", SummonerName: "路人四", Damage: 16000},
			{PUUID: "other-5", SummonerName: "路人五", Damage: 19000},
		},
	}, IngestOptions{KeepLiveRoster: true, Historical: true, UseLiveGroupsIfMatching: true})
	if err != nil {
		t.Fatalf("different crew ingest failed: %v", err)
	}
	if rrDiff.GroupsCustomized {
		t.Fatalf("expected GroupsCustomized=false when roster differs from Tab 0")
	}
}

func TestManualPickFromOnePersonGroupSwapsCleanlyIntoB(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())

	// Move pu-1 from A -> C => A=[pu-2](1), B=[pu-3](1), C=[pu-4,pu-5,pu-1](3)
	if err := eng.AssignPlayerToGroup("pu-1", "C"); err != nil {
		t.Fatal(err)
	}
	// Clicking B×2 on pu-2 (currently the sole player in A) MUST swap pu-2 <-> pu-3 so B stays 1 player!
	if err := eng.AssignPlayerToGroup("pu-2", "B"); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	gB, ok := groupOfPlayer(snap.Groups, "pu-2")
	if !ok || gB.ID != "B" || len(gB.PlayerIDs) != 1 || gB.Multiplier != 2 {
		t.Fatalf("expected B to remain 1-player x2 with pu-2, got %+v", gB)
	}
	gA, ok := groupOfPlayer(snap.Groups, "pu-3")
	if !ok || gA.ID != "A" || len(gA.PlayerIDs) != 1 {
		t.Fatalf("expected previous B player pu-3 swapped back into A, got %+v", gA)
	}
}

func TestSyncLobbySameLobbyPreservesCustom10LockedManualTeams(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	customLobby := &lcu.LobbySnapshot{
		PartyID:  "custom-10",
		QueueID:  3240,
		GameMode: "KIWI",
		MapID:    12,
		IsCustom: true,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", GameName: "蓝一", DisplayName: "蓝一", TeamID: 100, IsLeader: true},
			{PUUID: "b2", GameName: "蓝二", DisplayName: "蓝二", TeamID: 100},
			{PUUID: "b3", GameName: "蓝三", DisplayName: "蓝三", TeamID: 100},
			{PUUID: "r1", GameName: "红一", DisplayName: "红一", TeamID: 200},
			{PUUID: "r2", GameName: "红二", DisplayName: "红二", TeamID: 200},
			{PUUID: "r3", GameName: "红三", DisplayName: "红三", TeamID: 200},
		},
	}
	eng.SyncLobbyMembers(customLobby)
	// Host manually moves b1 to RED on Tab 0 -> auto-locks
	if err := eng.AssignPlayerToGroup("b1", "RED"); err != nil {
		t.Fatal(err)
	}
	// 5 seconds later, pollLobby re-reads the exact same unchanged LCU lobby snapshot!
	eng.SyncLobbyMembers(customLobby)
	snap := eng.Snapshot()
	if !snap.GroupsLocked {
		t.Fatalf("periodic re-read of unchanged custom10 lobby wiped GroupsLocked")
	}
	if g, _ := groupOfPlayer(snap.Groups, "b1"); g.ID != "RED" {
		t.Fatalf("periodic re-read of unchanged custom10 lobby wiped manual RED assignment: %+v", g)
	}
}

func TestExcludedPlayerPreservesFloorOnRestoreAndResetToFloors(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	// Import 5p match WITH complete 1F-5F floors, where 3F (p3) was auto-excluded by crew filter
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:          "crew-exclude-floor-preserve",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 900,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "一楼", Floor: 1, Damage: 20000},
			{PUUID: "p2", SummonerName: "二楼", Floor: 2, Damage: 21000},
			{PUUID: "p3", SummonerName: "三楼好友", Floor: 3, Damage: 28000},
			{PUUID: "p4", SummonerName: "四楼", Floor: 4, Damage: 19000},
			{PUUID: "p5", SummonerName: "五楼", Floor: 5, Damage: 18000},
		},
	}, IngestOptions{
		Historical:     true,
		KeepLiveRoster: true,
		CrewPUUIDs:     map[string]bool{"p1": true, "p2": true, "p4": true, "p5": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rr.ExcludedPlayers) != 1 || rr.ExcludedPlayers[0].Floor != 3 {
		t.Fatalf("expected excluded p3 to preserve Floor=3, got %+v", rr.ExcludedPlayers)
	}
	restored, err := eng.RestorePlayerToRound(rr.ID, "p3")
	if err != nil {
		t.Fatalf("RestorePlayerToRound failed: %v", err)
	}
	if !restored.FloorsKnown {
		t.Fatalf("expected restored round to keep FloorsKnown=true, got %+v", restored)
	}
	// ResetRoundGroupsToFloors MUST succeed and put 3F p3 in B
	resetRes, err := eng.ResetRoundGroupsToFloors(restored.ID)
	if err != nil {
		t.Fatalf("ResetRoundGroupsToFloors after restore failed: %v", err)
	}
	if sgB, ok := settledGroupOfPlayer(*resetRes, "p3"); !ok || sgB.ID != "B" || sgB.Players[0].Floor != 3 {
		t.Fatalf("expected restored 3F p3 in B after ResetRoundGroupsToFloors, got %+v", sgB)
	}
}

func TestRecomputeRoundPreservesOwnFloorsAndCustomGroupsAcrossLiveTab0Changes(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())

	// Game 1 settled with its OWN captured floors: 3F = pu-5
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-1", Name: "玩家甲"},
		{Floor: 2, PUUID: "pu-2", Name: "玩家乙"},
		{Floor: 3, PUUID: "pu-5", Name: "玩家戊"},
		{Floor: 4, PUUID: "pu-3", Name: "玩家丙"},
		{Floor: 5, PUUID: "pu-4", Name: "玩家丁"},
	})
	r1, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		GameID:          "G1-FLOOR",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 900,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "玩家甲", Floor: 1, Damage: 20000},
			{PUUID: "pu-2", SummonerName: "玩家乙", Floor: 2, Damage: 20000},
			{PUUID: "pu-5", SummonerName: "玩家戊", Floor: 3, Damage: 25000},
			{PUUID: "pu-3", SummonerName: "玩家丙", Floor: 4, Damage: 18000},
			{PUUID: "pu-4", SummonerName: "玩家丁", Floor: 5, Damage: 18000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Verify post-settlement cleared stale "1-2楼" subtitles on Tab 0!
	afterG1 := eng.Snapshot()
	for _, g := range afterG1.Groups {
		if strings.Contains(g.Subtitle, "楼") {
			t.Fatalf("stale floor subtitle lingered on Tab 0 after live settlement: %+v", g)
		}
	}

	// Now Game 2 starts on Tab 0 with DIFFERENT floors (3F = pu-1)!
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-4", Name: "玩家丁"},
		{Floor: 2, PUUID: "pu-3", Name: "玩家丙"},
		{Floor: 3, PUUID: "pu-1", Name: "玩家甲"},
		{Floor: 4, PUUID: "pu-2", Name: "玩家乙"},
		{Floor: 5, PUUID: "pu-5", Name: "玩家戊"},
	})

	// 1. Reapplying hooks to Game 1 (same mode) MUST keep Game 1's own B=[pu-5], NOT overwrite with Game 2's B=[pu-1]!
	reHooked, err := eng.RecomputeRound(r1.ID, Mode221, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if sgB, _ := settledGroupOfPlayer(*reHooked, "pu-5"); sgB.ID != "B" {
		t.Fatalf("RecomputeRound(syncCurrentHooks) overwrote Game 1 floors with Game 2 Tab 0! pu-5 in %+v", sgB)
	}

	// 2. Switching Game 1 to solo and back to 212 (even with syncLiveMode=true) MUST use Game 1's OWN captured floors (3F=pu-5)!
	if _, err := eng.RecomputeRound(r1.ID, ModeSolo, true, false); err != nil {
		t.Fatal(err)
	}
	back212, err := eng.RecomputeRound(r1.ID, Mode221, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if sgB, _ := settledGroupOfPlayer(*back212, "pu-5"); sgB.ID != "B" || !back212.FloorsKnown {
		t.Fatalf("switching Game 1 solo->212 lost Game 1's captured 3F=pu-5! got %+v floorsKnown=%v", sgB, back212.FloorsKnown)
	}

	// 3. Re-clicking 212 (syncCurrentHooks=false) on a manually edited round MUST preserve custom teams!
	if _, err := eng.AssignRoundPlayerGroup(r1.ID, "pu-2", "B"); err != nil {
		t.Fatal(err)
	}
	reClicked, err := eng.RecomputeRound(r1.ID, Mode221, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reClicked.GroupsCustomized {
		t.Fatalf("re-clicking same mode wiped GroupsCustomized")
	}
	if sgB, _ := settledGroupOfPlayer(*reClicked, "pu-2"); sgB.ID != "B" {
		t.Fatalf("re-clicking same mode wiped manual B=[pu-2]: got %+v", sgB)
	}
}

func TestSettleManualDemoPresetsAndConfirmRoundGroups(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁", "戊"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	snap0 := eng.Snapshot()
	// Host manually picks 戊 as B×2 -> auto-locks
	if err := eng.AssignPlayerToGroup(snap0.Players[4].ID, "B"); err != nil {
		t.Fatal(err)
	}
	rr, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: snap0.Players[0].ID, RawDamage: 20000},
			{PlayerID: snap0.Players[1].ID, RawDamage: 20000},
			{PlayerID: snap0.Players[2].ID, RawDamage: 18000},
			{PlayerID: snap0.Players[3].ID, RawDamage: 18000},
			{PlayerID: snap0.Players[4].ID, RawDamage: 30000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rr.GroupsCustomized {
		t.Fatalf("expected SettleManual with locked manual teams to set GroupsCustomized=true")
	}

	// Floorless historical import -> ConfirmRoundGroups marks it verified without changing teams
	histRR, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:       "confirm-me",
		QueueName:    "极地大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "c1", SummonerName: "一", Damage: 15000},
			{PUUID: "c2", SummonerName: "二", Damage: 16000},
			{PUUID: "c3", SummonerName: "三", Damage: 25000},
			{PUUID: "c4", SummonerName: "四", Damage: 14000},
			{PUUID: "c5", SummonerName: "五", Damage: 14000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	if histRR.FloorsKnown || histRR.GroupsCustomized {
		t.Fatalf("expected unverified floorless round initially")
	}
	confirmed, err := eng.ConfirmRoundGroups(histRR.ID)
	if err != nil {
		t.Fatalf("ConfirmRoundGroups failed: %v", err)
	}
	if !confirmed.GroupsCustomized {
		t.Fatalf("expected GroupsCustomized=true after ConfirmRoundGroups")
	}

	// Demo presets 5p and 2+2 MUST NOT carry unverified floorless rounds
	for _, preset := range []string{"5p", "2+2"} {
		if err := eng.LoadDemoPreset(preset); err != nil {
			t.Fatal(err)
		}
		ds := eng.Snapshot()
		for _, r := range ds.History {
			if !r.IsRemake && (r.Mode == Mode221 || r.Mode == Mode22) && !r.FloorsKnown && !r.GroupsCustomized {
				t.Fatalf("demo preset %s round %d has false unverified warning (floorsKnown=false, groupsCustomized=false)", preset, r.RoundNumber)
			}
		}
	}
}
