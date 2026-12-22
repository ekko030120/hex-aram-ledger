package damage

import (
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

// MEDIUM-3: RecomputeRound MUST NOT leak stale "1-2楼"/"3楼 · 单人双倍" subtitles onto floorless historical rounds,
// MUST NOT borrow an unrelated unlocked live ChampSelect seating, and MUST prefer the historical round's TeamID
// over Tab 0's live TeamID when players switched sides in a later match.
func TestV257_RecomputeRoundNoFloorSubtitleLeakNoUnlockedChampSelectLeakAndPrefersHistoricalTeamID(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "medium3.json"))
	eng.SetMode(Mode221)
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-5", QueueID: 2400, GameMode: "KIWI", MapID: 12,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", DisplayName: "玩家甲", IsLeader: true},
			{PUUID: "p2", DisplayName: "玩家乙"},
			{PUUID: "p3", DisplayName: "玩家丙"},
			{PUUID: "p4", DisplayName: "玩家丁"},
			{PUUID: "p5", DisplayName: "玩家戊"},
		},
	})

	// 1. Historical floorless Game 1 settled in ModeSolo (p1..p5, FloorsKnown=false)
	r1, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G1-FLOORLESS", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "玩家甲", Damage: 20000},
			{PUUID: "p2", SummonerName: "玩家乙", Damage: 21000},
			{PUUID: "p3", SummonerName: "玩家丙", Damage: 22000},
			{PUUID: "p4", SummonerName: "玩家丁", Damage: 23000},
			{PUUID: "p5", SummonerName: "玩家戊", Damage: 24000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, ModeOverride: ModeSolo})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Now live Game 2 enters ChampSelect on Tab 0 (unlocked!) with reversed floors (3F = p2, subtitles "1-2楼" / "3楼 · 单人双倍")
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "p5", Name: "玩家戊"},
		{Floor: 2, PUUID: "p4", Name: "玩家丁"},
		{Floor: 3, PUUID: "p2", Name: "玩家乙"},
		{Floor: 4, PUUID: "p1", Name: "玩家甲"},
		{Floor: 5, PUUID: "p3", Name: "玩家丙"},
	})
	if eng.Snapshot().GroupsLocked {
		t.Fatalf("expected unlocked ChampSelect on Tab 0")
	}

	// Recompute older floorless Game 1 into Mode221: MUST NOT borrow Game 2's unlocked ChampSelect B=[p2]
	// and MUST NOT leak "1-2楼" / "3楼 · 单人双倍" subtitles onto a FloorsKnown=false round!
	re212, err := eng.RecomputeRound(r1.ID, Mode221, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if re212.FloorsKnown {
		t.Fatalf("expected floorless round to stay FloorsKnown=false")
	}
	for _, g := range re212.Groups {
		if strings.Contains(g.Subtitle, "楼") {
			t.Fatalf("stale floor subtitle %q leaked onto floorless round! groups=%+v", g.Subtitle, re212.Groups)
		}
	}
	if sgB, ok := settledGroupOfPlayer(*re212, "p2"); ok && sgB.ID == "B" {
		t.Fatalf("unlocked live Game 2 ChampSelect seating (B=[p2]) leaked into older Game 1! groups=%+v", re212.Groups)
	}
	if sgB, ok := settledGroupOfPlayer(*re212, "p3"); !ok || sgB.ID != "B" {
		t.Fatalf("expected floorless Game 1 to seat from its own order (B=[p3]), got %+v", re212.Groups)
	}

	// 3. Even if Tab 0 IS locked with stale "1-2楼" subtitles crafted into groups, RecomputeRound MUST normalize subtitles!
	eng.mu.Lock()
	eng.groupsLocked = true
	eng.groups[0].Subtitle = "1-2楼"
	eng.groups[1].Subtitle = "3楼 · 单人双倍"
	eng.groups[2].Subtitle = "4-5楼"
	eng.mu.Unlock()
	if _, err := eng.RecomputeRound(r1.ID, ModeSolo, false, false); err != nil {
		t.Fatal(err)
	}
	re212Locked, err := eng.RecomputeRound(r1.ID, Mode221, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range re212Locked.Groups {
		if strings.Contains(g.Subtitle, "楼") {
			t.Fatalf("locked live groups leaked stale floor subtitle %q onto floorless round! groups=%+v", g.Subtitle, re212Locked.Groups)
		}
	}

	// 4. Historical TeamID preference: Custom10 Game 1 has b1 on Blue (100) and r1 on Red (200),
	// then live Tab 0 lobby swaps b1 to Red (200) and r1 to Blue (100). Recomputing Game 1 MUST preserve Game 1's Blue/Red!
	eng2 := NewEngine(filepath.Join(t.TempDir(), "medium3_teamid.json"))
	eng2.SetMode(ModeCustom10)
	rCust, err := eng2.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "CUST-1", QueueName: "海克斯自定义", MatchOutcome: "custom",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "b1", SummonerName: "蓝一", Team10p: "blue", Damage: 30000},
			{PUUID: "b2", SummonerName: "蓝二", Team10p: "blue", Damage: 25000},
			{PUUID: "r1", SummonerName: "红一", Team10p: "red", Damage: 22000},
			{PUUID: "r2", SummonerName: "红二", Team10p: "red", Damage: 20000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	// Live Tab 0 switches b1 <-> r1 sides in a later match
	eng2.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "cust-2", QueueID: 3270, GameMode: "KIWI", MapID: 12, IsCustom: true,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", DisplayName: "蓝一", TeamID: 200, IsLeader: true},
			{PUUID: "b2", DisplayName: "蓝二", TeamID: 100},
			{PUUID: "r1", DisplayName: "红一", TeamID: 100},
			{PUUID: "r2", DisplayName: "红二", TeamID: 200},
		},
	})
	if _, err := eng2.RecomputeRound(rCust.ID, ModeSolo, false, false); err != nil {
		t.Fatal(err)
	}
	reCust, err := eng2.RecomputeRound(rCust.ID, ModeCustom10, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := settledGroupOfPlayer(*reCust, "b1"); !ok || g.ID != "BLUE" {
		t.Fatalf("expected historical b1 to remain BLUE (not overwritten by Tab 0 live RED), got %+v", reCust.Groups)
	}
	if g, ok := settledGroupOfPlayer(*reCust, "r1"); !ok || g.ID != "RED" {
		t.Fatalf("expected historical r1 to remain RED (not overwritten by Tab 0 live BLUE), got %+v", reCust.Groups)
	}
}

// MEDIUM-4: When a 5th friend leaves the post-game lobby before EOG settles, shrinking Tab 0 from 5 to 4,
// confirmed CrewPUUIDs MUST prevent kicking that 5th friend as a stranger and downgrading 212 to 4p ModeSolo.
func TestV257_PostGameFriendLeaveRacePreservesFivePlayer212Crew(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "medium4.json"))
	eng.SetMode(Mode221)
	// Initially 5 friends queued, then p5 leaves the post-game lobby BEFORE EOG finishes -> Tab 0 shrinks to 4!
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-post", QueueID: 2400, GameMode: "KIWI", MapID: 12,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", DisplayName: "甲", IsLeader: true},
			{PUUID: "p2", DisplayName: "乙"},
			{PUUID: "p3", DisplayName: "丙"},
			{PUUID: "p4", DisplayName: "丁"},
		},
	})

	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-FRIEND-LEFT", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Floor: 1, Damage: 20000},
			{PUUID: "p2", SummonerName: "乙", Floor: 2, Damage: 21000},
			{PUUID: "p3", SummonerName: "丙", Floor: 3, Damage: 25000},
			{PUUID: "p4", SummonerName: "丁", Floor: 4, Damage: 19000},
			{PUUID: "p5", SummonerName: "戊", Floor: 5, Damage: 22000},
		},
	}, IngestOptions{
		CrewPUUIDs:  map[string]bool{"p1": true, "p2": true, "p3": true, "p4": true, "p5": true},
		CrewSummary: "5人开黑车队",
		CrewSource:  "L1_lobby",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rr.Mode != Mode221 {
		t.Fatalf("expected 5p 212 preserved when 5th confirmed friend left post-game lobby, got mode=%s", rr.Mode)
	}
	if len(rr.ExcludedPlayers) != 0 {
		t.Fatalf("departed 5th friend must NOT be kicked as stranger! excluded=%+v", rr.ExcludedPlayers)
	}
	if sgC, ok := settledGroupOfPlayer(*rr, "p5"); !ok || sgC.ID != "C" {
		t.Fatalf("expected p5 (5F) seated in C group, got %+v", rr.Groups)
	}

	// Control 1: Genuine 4-friend premade + 1 random stranger (NOT in CrewPUUIDs) MUST still exclude the stranger!
	rr4, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-FOUR-PLUS-STRANGER", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Floor: 1, Damage: 20000},
			{PUUID: "p2", SummonerName: "乙", Floor: 2, Damage: 21000},
			{PUUID: "p3", SummonerName: "丙", Floor: 3, Damage: 25000},
			{PUUID: "p4", SummonerName: "丁", Floor: 4, Damage: 19000},
			{PUUID: "stranger5", SummonerName: "路人五", Floor: 5, Damage: 30000},
		},
	}, IngestOptions{
		CrewPUUIDs: map[string]bool{"p1": true, "p2": true, "p3": true, "p4": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rr4.ExcludedPlayers) != 1 || rr4.ExcludedPlayers[0].PUUID != "stranger5" {
		t.Fatalf("expected genuine stranger5 excluded, got %+v", rr4.ExcludedPlayers)
	}

	// Control 2: Host explicitly excluded p5 on Tab 0 (p5 IS in e.players with Excluded=true) -> MUST honor host's exclusion!
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-5-ex", QueueID: 2400, GameMode: "KIWI", MapID: 12,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", DisplayName: "甲", IsLeader: true},
			{PUUID: "p2", DisplayName: "乙"},
			{PUUID: "p3", DisplayName: "丙"},
			{PUUID: "p4", DisplayName: "丁"},
			{PUUID: "p5", DisplayName: "戊"},
		},
	})
	if err := eng.SetPlayerExcluded("p5", true); err != nil {
		t.Fatal(err)
	}
	rrEx, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-HOST-EXCLUDED", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 20000},
			{PUUID: "p2", SummonerName: "乙", Damage: 21000},
			{PUUID: "p3", SummonerName: "丙", Damage: 25000},
			{PUUID: "p4", SummonerName: "丁", Damage: 19000},
			{PUUID: "p5", SummonerName: "戊", Damage: 22000},
		},
	}, IngestOptions{
		CrewPUUIDs: map[string]bool{"p1": true, "p2": true, "p3": true, "p4": true, "p5": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rrEx.ExcludedPlayers) != 1 || rrEx.ExcludedPlayers[0].PUUID != "p5" {
		t.Fatalf("expected host-excluded p5 to remain excluded, got %+v", rrEx.ExcludedPlayers)
	}
}

// MEDIUM-5: Cross-mode LayoutsBeforeExclude MUST NOT corrupt groups when restoring a player after switching mode.
func TestV257_CrossModeLayoutsBeforeExcludeNeverCorruptsRestoredGroups(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "medium5.json"))
	eng.SetMode(Mode221)
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁", "戊"}, 0); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	ids := make([]string, 5)
	for i, p := range snap.Players {
		ids[i] = p.ID
	}

	// Case A: 212 -> exclude p5 -> switch to 2+2 -> restore p5 => MUST remain valid Mode22 (A/B/OUT, no C, no x2!)
	r1, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: ids[0], RawDamage: 20000},
			{PlayerID: ids[1], RawDamage: 21000},
			{PlayerID: ids[2], RawDamage: 25000},
			{PlayerID: ids[3], RawDamage: 18000},
			{PlayerID: ids[4], RawDamage: 19000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ExcludePlayerFromRound(r1.ID, ids[4]); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RecomputeRound(r1.ID, Mode22, false, false); err != nil {
		t.Fatal(err)
	}
	restored22, err := eng.RestorePlayerToRound(r1.ID, ids[4])
	if err != nil {
		t.Fatal(err)
	}
	if restored22.Mode != Mode22 {
		t.Fatalf("expected Mode22 after restore, got %s", restored22.Mode)
	}
	for _, g := range restored22.Groups {
		if g.ID != "A" && g.ID != "B" {
			t.Fatalf("cross-mode corruption in Mode22! unexpected group %+v", g)
		}
		if g.Multiplier > 1 {
			t.Fatalf("cross-mode x2 multiplier leaked into Mode22! %+v", g)
		}
	}
	if len(restored22.OutsidePlayers) != 1 || restored22.OutsidePlayers[0].PlayerID != ids[4] {
		t.Fatalf("expected restored 5th player in OUT bench for Mode22, got out=%+v groups=%+v", restored22.OutsidePlayers, restored22.Groups)
	}

	// Case B: Mode22 -> exclude p5 -> switch to ModeCustom10 -> restore p5 => MUST remain valid BLUE/RED ONLY!
	if _, err := eng.ExcludePlayerFromRound(r1.ID, ids[4]); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RecomputeRound(r1.ID, ModeCustom10, false, false); err != nil {
		t.Fatal(err)
	}
	// Even inject a stale persisted v2.5.6 cross-mode LayoutsBeforeExclude entry directly to test defense-in-depth!
	eng.mu.Lock()
	eng.history[0].LayoutsBeforeExclude = map[string][]Group{
		ids[4]: {
			{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: []string{ids[0], ids[1]}},
			{ID: "B", Label: "B 组", Multiplier: 1, PlayerIDs: []string{ids[2], ids[3]}},
			{ID: "OUT", Label: "场外把挂位", Multiplier: 1, OutsideMain: true, PlayerIDs: []string{ids[4]}},
		},
	}
	eng.mu.Unlock()
	restored10, err := eng.RestorePlayerToRound(r1.ID, ids[4])
	if err != nil {
		t.Fatal(err)
	}
	if restored10.Mode != ModeCustom10 || len(restored10.OutsidePlayers) != 0 {
		t.Fatalf("expected clean ModeCustom10 with no outside bench, got mode=%s out=%d", restored10.Mode, len(restored10.OutsidePlayers))
	}
	for _, g := range restored10.Groups {
		if g.ID != "BLUE" && g.ID != "RED" {
			t.Fatalf("cross-mode corruption in ModeCustom10! unexpected group %+v", g)
		}
	}
}

// LOW-1: Degenerate 1-team manual layout MUST NOT mark IsWinner=true, MUST NOT increment Wins++,
// and MUST emit a clear LedgerNote while still settling any independent 1v1 side hooks.
func TestV257_DegenerateSingleTeamLayoutHasNoWinnerNoWinsAndEmitsLedgerNote(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "low1.json"))
	eng.SetMode(Mode22)
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁"}, 0); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	ids := make([]string, 4)
	for i, p := range snap.Players {
		ids[i] = p.ID
	}
	if _, err := eng.AddHookWithOptions(ids[0], ids[1], 100, 100, false, false, "单挑测试"); err != nil {
		t.Fatal(err)
	}
	r1, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: ids[0], RawDamage: 30000},
			{PlayerID: ids[1], RawDamage: 20000},
			{PlayerID: ids[2], RawDamage: 25000},
			{PlayerID: ids[3], RawDamage: 18000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Move all 4 players into group A -> degenerate 1-team layout!
	if _, err := eng.AssignRoundPlayerGroup(r1.ID, ids[2], "A"); err != nil {
		t.Fatal(err)
	}
	updated, err := eng.AssignRoundPlayerGroup(r1.ID, ids[3], "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Groups) != 1 {
		t.Fatalf("expected 1 non-empty group, got %d", len(updated.Groups))
	}
	if updated.Groups[0].IsWinner {
		t.Fatalf("degenerate 1-team group MUST NOT be marked IsWinner=true")
	}
	if len(updated.WinnerLabels) != 0 {
		t.Fatalf("degenerate 1-team round MUST have empty WinnerLabels, got %+v", updated.WinnerLabels)
	}
	if updated.LedgerNote == "" {
		t.Fatalf("expected non-empty LedgerNote explaining < 2 teams")
	}
	// Main ledger lines MUST be absent, while independent 1v1 side hook MUST still settle!
	hookLines := 0
	for _, ln := range updated.Ledger {
		if ln.Kind == ledgerKindMain {
			t.Fatalf("degenerate 1-team round must NOT produce main ledger transfer: %+v", ln)
		}
		if ln.Kind == ledgerKindHook {
			hookLines++
		}
	}
	if hookLines != 1 {
		t.Fatalf("expected 1 independent hook ledger line to still settle, got %d (ledger=%+v)", hookLines, updated.Ledger)
	}
	// Leaderboard MUST NOT increment Wins++ for any player in the degenerate 1-team round!
	lb := eng.Snapshot().Leaderboard
	for _, entry := range lb.Entries {
		if entry.Wins != 0 {
			t.Fatalf("player %s got Wins=%d from degenerate 1-team round!", entry.Name, entry.Wins)
		}
	}
}

// LOW-3: sp.TeamID MUST survive Custom10 -> Solo -> Exclude -> Restore -> Custom10,
// and ShuffleGroups in ModeCustom10 MUST sync Player.TeamID from the shuffled BLUE/RED groups.
func TestV257_Custom10PreservesTeamIDAcrossModeSwitchesExcludeRestoreAndShuffle(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "low3.json"))
	eng.SetMode(ModeCustom10)
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "cust-6", QueueID: 3270, GameMode: "KIWI", MapID: 12, IsCustom: true,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", DisplayName: "蓝一", TeamID: 100, IsLeader: true},
			{PUUID: "b2", DisplayName: "蓝二", TeamID: 100},
			{PUUID: "b3", DisplayName: "蓝三", TeamID: 100},
			{PUUID: "r1", DisplayName: "红一", TeamID: 200},
			{PUUID: "r2", DisplayName: "红二", TeamID: 200},
			{PUUID: "r3", DisplayName: "红三", TeamID: 200},
		},
	})

	// 1. ShuffleGroups in ModeCustom10 MUST sync Player.TeamID with the new BLUE/RED groups!
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	sShuf := eng.Snapshot()
	teamByID := make(map[string]int, len(sShuf.Players))
	for _, p := range sShuf.Players {
		teamByID[p.ID] = p.TeamID
	}
	for _, g := range sShuf.Groups {
		wantTID := 100
		if g.ID == "RED" {
			wantTID = 200
		}
		for _, pid := range g.PlayerIDs {
			if teamByID[pid] != wantTID {
				t.Fatalf("ShuffleGroups did not sync TeamID for %s in %s: got %d want %d", pid, g.ID, teamByID[pid], wantTID)
			}
		}
	}

	// 2. Round settled in Custom10 -> Recompute to Solo -> Exclude r3 -> Restore r3 -> Recompute back to Custom10
	rCust, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "CUST-ROUNDTRIP", QueueName: "海克斯自定义", MatchOutcome: "custom",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "b1", SummonerName: "蓝一", Team10p: "blue", Damage: 30000},
			{PUUID: "b2", SummonerName: "蓝二", Team10p: "blue", Damage: 25000},
			{PUUID: "b3", SummonerName: "蓝三", Team10p: "blue", Damage: 20000},
			{PUUID: "r1", SummonerName: "红一", Team10p: "red", Damage: 28000},
			{PUUID: "r2", SummonerName: "红二", Team10p: "red", Damage: 24000},
			{PUUID: "r3", SummonerName: "红三", Team10p: "red", Damage: 19000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RecomputeRound(rCust.ID, ModeSolo, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ExcludePlayerFromRound(rCust.ID, "r3"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RestorePlayerToRound(rCust.ID, "r3"); err != nil {
		t.Fatal(err)
	}
	backCust, err := eng.RecomputeRound(rCust.ID, ModeCustom10, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range []string{"b1", "b2", "b3"} {
		if g, ok := settledGroupOfPlayer(*backCust, pid); !ok || g.ID != "BLUE" {
			t.Fatalf("lost BLUE team for %s after Custom10->Solo->Exclude->Restore->Custom10: got %+v", pid, backCust.Groups)
		}
	}
	for _, pid := range []string{"r1", "r2", "r3"} {
		if g, ok := settledGroupOfPlayer(*backCust, pid); !ok || g.ID != "RED" {
			t.Fatalf("lost RED team for %s after Custom10->Solo->Exclude->Restore->Custom10: got %+v", pid, backCust.Groups)
		}
	}
}

// Review Regression 4: A 5p floor-ordered Mode221 round where B (3F x2) or C (4-5F) wins has score-ordered
// orig.Groups = [B, C, A]. RecomputeRound (same mode) AND Exclude->Restore (including legacy score-ordered
// LayoutsBeforeExclude) MUST preserve "1-2楼" / "3楼 · 单人双倍" / "4-5楼" subtitles and GroupsCustomized=false.
func TestV257_Review_ScoreOrderedFloorRoundPreservesSubtitlesAcrossRecomputeAndRestore(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "review_floor_subtitles.json"))
	eng.SetMode(Mode221)
	r1, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-B-WINS", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Floor: 1, Damage: 15000},
			{PUUID: "p2", SummonerName: "乙", Floor: 2, Damage: 15000},
			{PUUID: "p3", SummonerName: "丙", Floor: 3, Damage: 30000}, // B = 60,000 -> #1!
			{PUUID: "p4", SummonerName: "丁", Floor: 4, Damage: 22000}, // C = 44,000 -> #2!
			{PUUID: "p5", SummonerName: "戊", Floor: 5, Damage: 22000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Groups[0].ID != "B" || r1.Groups[1].ID != "C" || r1.Groups[2].ID != "A" {
		t.Fatalf("expected score-ordered groups [B, C, A], got %+v", r1.Groups)
	}

	checkFloorSubtitles := func(label string, rr *RoundResult) {
		t.Helper()
		if !rr.FloorsKnown || rr.GroupsCustomized {
			t.Fatalf("%s: expected FloorsKnown=true GroupsCustomized=false, got floors=%v custom=%v", label, rr.FloorsKnown, rr.GroupsCustomized)
		}
		wantSub := map[string]string{"A": "1-2楼", "B": "3楼 · 单人双倍", "C": "4-5楼"}
		for _, g := range rr.Groups {
			if g.Subtitle != wantSub[g.ID] {
				t.Fatalf("%s: group %s subtitle got %q want %q", label, g.ID, g.Subtitle, wantSub[g.ID])
			}
		}
	}

	// 1. Same-mode recompute (e.g. reapplying hooks) MUST keep "1-2楼" / "3楼 · 单人双倍" / "4-5楼"
	reSame, err := eng.RecomputeRound(r1.ID, Mode221, false, true)
	if err != nil {
		t.Fatal(err)
	}
	checkFloorSubtitles("same-mode recompute", reSame)

	// 2. Exclude p5 -> inject legacy pre-v2.5.7 score-ordered [B, C, A] into LayoutsBeforeExclude -> Restore p5
	if _, err := eng.ExcludePlayerFromRound(r1.ID, "p5"); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.history[0].LayoutsBeforeExclude["p5"] = []Group{
		{ID: "B", Label: "B 组", Multiplier: 2, Accent: true, PlayerIDs: []string{"p3"}},
		{ID: "C", Label: "C 组", Multiplier: 1, PlayerIDs: []string{"p4", "p5"}},
		{ID: "A", Label: "A 组", Multiplier: 1, PlayerIDs: []string{"p1", "p2"}},
	}
	eng.mu.Unlock()
	restored, err := eng.RestorePlayerToRound(r1.ID, "p5")
	if err != nil {
		t.Fatal(err)
	}
	checkFloorSubtitles("restore from legacy score-ordered layout", restored)
}

// Review Regression 5: RestorePlayerToRound MUST set GroupsCustomized=true when restoring a floored player
// breaks floor order (e.g. 1F placed into Mode22 OUT), while keeping GroupsCustomized=false on floorless
// unconfirmed rounds so the "待核对分队" warning banner stays visible.
func TestV257_Review_RestorePlayerUpdatesGroupsCustomizedAccurately(t *testing.T) {
	// Case A: Floored round -> exclude 1F (p1) -> switch to Mode22 -> restore p1 into OUT => GroupsCustomized=true!
	eng1 := NewEngine(filepath.Join(t.TempDir(), "restore_custom_floored.json"))
	eng1.SetMode(Mode221)
	rFloored, err := eng1.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-FLOORED-RESTORE", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Floor: 1, Damage: 20000},
			{PUUID: "p2", SummonerName: "乙", Floor: 2, Damage: 21000},
			{PUUID: "p3", SummonerName: "丙", Floor: 3, Damage: 22000},
			{PUUID: "p4", SummonerName: "丁", Floor: 4, Damage: 23000},
			{PUUID: "p5", SummonerName: "戊", Floor: 5, Damage: 24000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng1.ExcludePlayerFromRound(rFloored.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng1.RecomputeRound(rFloored.ID, Mode22, false, false); err != nil {
		t.Fatal(err)
	}
	restoredOut, err := eng1.RestorePlayerToRound(rFloored.ID, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if !restoredOut.GroupsCustomized {
		t.Fatalf("expected GroupsCustomized=true when 1F is restored into Mode22 OUT bench, got %+v", restoredOut)
	}
	if len(restoredOut.OutsidePlayers) != 1 || restoredOut.OutsidePlayers[0].PlayerID != "p1" {
		t.Fatalf("expected p1 in OUT bench, got %+v", restoredOut.OutsidePlayers)
	}

	// Case B: Floorless unconfirmed round -> exclude p5 -> restore p5 => GroupsCustomized MUST stay false!
	eng2 := NewEngine(filepath.Join(t.TempDir(), "restore_custom_floorless.json"))
	eng2.SetMode(Mode221)
	rFloorless, err := eng2.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-FLOORLESS-RESTORE", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 20000},
			{PUUID: "p2", SummonerName: "乙", Damage: 21000},
			{PUUID: "p3", SummonerName: "丙", Damage: 22000},
			{PUUID: "p4", SummonerName: "丁", Damage: 23000},
			{PUUID: "p5", SummonerName: "戊", Damage: 24000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng2.ExcludePlayerFromRound(rFloorless.ID, "p5"); err != nil {
		t.Fatal(err)
	}
	restoredFloorless, err := eng2.RestorePlayerToRound(rFloorless.ID, "p5")
	if err != nil {
		t.Fatal(err)
	}
	if restoredFloorless.FloorsKnown || restoredFloorless.GroupsCustomized {
		t.Fatalf("floorless unconfirmed round must stay FloorsKnown=false GroupsCustomized=false after exclude+restore, got floors=%v custom=%v",
			restoredFloorless.FloorsKnown, restoredFloorless.GroupsCustomized)
	}
}

// Review Regression 6: When 5th friend p5 leaves post-game lobby BEFORE EOG AND host had explicitly excluded
// p4 on Tab 0, MEDIUM-4 fallback MUST include departed friend p5 while STILL honoring host's explicit exclusion of p4.
func TestV257_Review_PostGameFriendLeaveRespectsExplicitHostExclusion(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "medium4_explicit_excl.json"))
	eng.SetMode(Mode221)
	// 5th friend p5 leaves post-game lobby before EOG settles -> Tab 0 shrinks to 4 [p1, p2, p3, p4]
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-ex", QueueID: 2400, GameMode: "KIWI", MapID: 12,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", DisplayName: "甲", IsLeader: true},
			{PUUID: "p2", DisplayName: "乙"},
			{PUUID: "p3", DisplayName: "丙"},
			{PUUID: "p4", DisplayName: "丁"},
		},
	})
	// Host explicitly excludes p4 on Tab 0 -> Tab 0 now has [p1, p2, p3, p4(excluded)]
	if err := eng.SetPlayerExcluded("p4", true); err != nil {
		t.Fatal(err)
	}
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "G-LEAVE-AND-EX", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 20000},
			{PUUID: "p2", SummonerName: "乙", Damage: 21000},
			{PUUID: "p3", SummonerName: "丙", Damage: 22000},
			{PUUID: "p4", SummonerName: "丁", Damage: 23000},
			{PUUID: "p5", SummonerName: "戊", Damage: 24000},
		},
	}, IngestOptions{
		CrewPUUIDs: map[string]bool{"p1": true, "p2": true, "p3": true, "p4": true, "p5": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rr.ExcludedPlayers) != 1 || rr.ExcludedPlayers[0].PUUID != "p4" {
		t.Fatalf("expected p4 to remain excluded while departed friend p5 is included, got excluded=%+v", rr.ExcludedPlayers)
	}
	if _, ok := settledGroupOfPlayer(*rr, "p5"); !ok {
		t.Fatalf("expected departed friend p5 to be included in settled round, got %+v", rr.Groups)
	}
}

// Review Regression 7: Exhaustive 4x4 mode pair matrix for Exclude -> Recompute -> Restore
// (including injected stale LayoutsBeforeExclude) MUST never leak cross-mode group IDs or multipliers.
func TestV257_Review_CrossModeExcludeSwitchRestoreFull4x4Matrix(t *testing.T) {
	allModes := []Mode{Mode221, Mode22, ModeSolo, ModeCustom10}
	for _, fromMode := range allModes {
		for _, toMode := range allModes {
			eng := NewEngine(filepath.Join(t.TempDir(), "matrix.json"))
			eng.SetMode(fromMode)
			rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
				GameID: "G-MATRIX", QueueName: "海克斯自定义", MatchOutcome: "win",
				Players: []cloud.MatchIngestPlayer{
					{PUUID: "p1", SummonerName: "甲", Team10p: "blue", Floor: 1, Damage: 25000},
					{PUUID: "p2", SummonerName: "乙", Team10p: "blue", Floor: 2, Damage: 22000},
					{PUUID: "p3", SummonerName: "丙", Team10p: "blue", Floor: 3, Damage: 21000},
					{PUUID: "p4", SummonerName: "丁", Team10p: "red", Floor: 4, Damage: 24000},
					{PUUID: "p5", SummonerName: "戊", Team10p: "red", Floor: 5, Damage: 19000},
				},
			}, IngestOptions{Historical: true, KeepLiveRoster: true, ModeOverride: fromMode})
			if err != nil {
				t.Fatalf("%s->%s ingest failed: %v", fromMode, toMode, err)
			}
			// Capture original layout before exclude, exclude p5, switch to toMode, even inject stale fromMode layout
			origLayout := layoutOfRound(*rr)
			if _, err := eng.ExcludePlayerFromRound(rr.ID, "p5"); err != nil {
				t.Fatalf("%s->%s exclude failed: %v", fromMode, toMode, err)
			}
			if _, err := eng.RecomputeRound(rr.ID, toMode, false, false); err != nil {
				t.Fatalf("%s->%s recompute failed: %v", fromMode, toMode, err)
			}
			eng.mu.Lock()
			eng.history[0].LayoutsBeforeExclude = map[string][]Group{"p5": origLayout}
			eng.mu.Unlock()
			restored, err := eng.RestorePlayerToRound(rr.ID, "p5")
			if err != nil {
				t.Fatalf("%s->%s restore failed: %v", fromMode, toMode, err)
			}
			if restored.Mode != toMode {
				t.Fatalf("%s->%s expected restored mode %s, got %s", fromMode, toMode, toMode, restored.Mode)
			}
			restoredLayout := layoutOfRound(*restored)
			if !groupsFitMode(restoredLayout, toMode) {
				t.Fatalf("%s->%s restored layout does not fit %s: %+v", fromMode, toMode, toMode, restoredLayout)
			}
			total := len(restored.OutsidePlayers)
			for _, g := range restored.Groups {
				total += len(g.Players)
			}
			if total != 5 {
				t.Fatalf("%s->%s expected 5 active players after restore, got %d", fromMode, toMode, total)
			}
		}
	}
}
