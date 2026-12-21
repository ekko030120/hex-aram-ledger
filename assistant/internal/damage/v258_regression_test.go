package damage

import (
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestV258_BUG2_DelayedDecoupledSettlementProtectsNewerTab0FloorsAndLock(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "bug2.json"))
	// Tab 0 currently holds Game 2's 5-friend lobby with ChampSelect floors and locked manual teams.
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", DisplayName: "一楼甲", IsLeader: true},
			{PUUID: "pu-2", DisplayName: "二楼乙"},
			{PUUID: "pu-3", DisplayName: "三楼丙"},
			{PUUID: "pu-4", DisplayName: "四楼丁"},
			{PUUID: "pu-5", DisplayName: "五楼戊"},
		},
	})
	_ = eng.SetMode(Mode221)
	if !eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-1", Name: "一楼甲"},
		{Floor: 2, PUUID: "pu-2", Name: "二楼乙"},
		{Floor: 3, PUUID: "pu-3", Name: "三楼丙"},
		{Floor: 4, PUUID: "pu-4", Name: "四楼丁"},
		{Floor: 5, PUUID: "pu-5", Name: "五楼戊"},
	}) {
		t.Fatal("expected Game 2 ChampSelect floors applied")
	}
	if err := eng.AssignPlayerToGroup("pu-5", "B"); err != nil {
		t.Fatalf("lock custom 212 failed: %v", err)
	}

	// Case 1: Delayed Game 1 had DIFFERENT crew (pu-x replaced pu-5) -> MUST NOT wipe Tab 0 floors or lock.
	_, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G1_DIFF_CREW",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼甲", Floor: 1, Damage: 30000},
			{PUUID: "pu-2", SummonerName: "二楼乙", Floor: 2, Damage: 28000},
			{PUUID: "pu-3", SummonerName: "三楼丙", Floor: 3, Damage: 25000},
			{PUUID: "pu-4", SummonerName: "四楼丁", Floor: 4, Damage: 22000},
			{PUUID: "pu-x", SummonerName: "旧车友", Floor: 5, Damage: 20000},
		},
	}, IngestOptions{KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	snap1 := eng.Snapshot()
	if !snap1.GroupsLocked {
		t.Fatal("delayed decoupled round from different crew wiped Tab 0 GroupsLocked")
	}
	for _, p := range snap1.Players {
		if p.Floor == 0 {
			t.Fatalf("delayed decoupled round from different crew wiped Tab 0 Floor on %+v", p)
		}
	}

	// Case 2: Delayed Game 1 had SAME 5 friends but DIFFERENT ChampSelect floors (5..1 vs 1..5) -> MUST NOT wipe Tab 0.
	_, err = eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G1_OLD_FLOORS",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼甲", Floor: 5, Damage: 30000},
			{PUUID: "pu-2", SummonerName: "二楼乙", Floor: 4, Damage: 28000},
			{PUUID: "pu-3", SummonerName: "三楼丙", Floor: 3, Damage: 25000},
			{PUUID: "pu-4", SummonerName: "四楼丁", Floor: 2, Damage: 22000},
			{PUUID: "pu-5", SummonerName: "五楼戊", Floor: 1, Damage: 20000},
		},
	}, IngestOptions{KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	snap2 := eng.Snapshot()
	if !snap2.GroupsLocked {
		t.Fatal("delayed decoupled round with older floors wiped Tab 0 GroupsLocked")
	}
	for _, p := range snap2.Players {
		if p.Floor == 0 {
			t.Fatalf("delayed decoupled round with older floors wiped Tab 0 Floor on %+v", p)
		}
	}

	// Case 3: PreserveLiveSetup=true protects Tab 0 even if same crew & same floors (e.g. engine already in Game 2 ChampSelect).
	_, err = eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G1_PRESERVE_FLAG",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼甲", Floor: 1, Damage: 31000},
			{PUUID: "pu-2", SummonerName: "二楼乙", Floor: 2, Damage: 29000},
			{PUUID: "pu-3", SummonerName: "三楼丙", Floor: 3, Damage: 26000},
			{PUUID: "pu-4", SummonerName: "四楼丁", Floor: 4, Damage: 23000},
			{PUUID: "pu-5", SummonerName: "五楼戊", Floor: 5, Damage: 21000},
		},
	}, IngestOptions{PreserveLiveSetup: true})
	if err != nil {
		t.Fatal(err)
	}
	snap3 := eng.Snapshot()
	if !snap3.GroupsLocked {
		t.Fatal("PreserveLiveSetup=true failed to protect Tab 0 GroupsLocked")
	}
	for _, p := range snap3.Players {
		if p.Floor == 0 {
			t.Fatalf("PreserveLiveSetup=true failed to protect Tab 0 Floor on %+v", p)
		}
	}

	// Case 4: Normal decoupled live settlement for the CURRENT game (matching crew + floors, PreserveLiveSetup=false)
	// MUST still clear stale floors and unlock Mode221 GroupsLocked!
	_, err = eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G2_LIVE_CURRENT",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼甲", Floor: 1, Damage: 35000},
			{PUUID: "pu-2", SummonerName: "二楼乙", Floor: 2, Damage: 33000},
			{PUUID: "pu-3", SummonerName: "三楼丙", Floor: 3, Damage: 27000},
			{PUUID: "pu-4", SummonerName: "四楼丁", Floor: 4, Damage: 24000},
			{PUUID: "pu-5", SummonerName: "五楼戊", Floor: 5, Damage: 22000},
		},
	}, IngestOptions{KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	snap4 := eng.Snapshot()
	if snap4.GroupsLocked {
		t.Fatal("normal current-game decoupled settlement must unlock Mode221 GroupsLocked")
	}
	for _, p := range snap4.Players {
		if p.Floor != 0 {
			t.Fatalf("normal current-game decoupled settlement must clear Floor, got %+v", p)
		}
	}
}

func TestV258_NEW5_RemarkMergesMainMatchingRawGameNameAndLocalIDConsistency(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "new5.json"))
	// Game 1: Main account has raw GameName="大飞" (unremarked).
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "NEW5_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-main", SummonerName: "大飞#1001", Damage: 10000}, // last -> -2
			{PUUID: "pu-a", SummonerName: "阿强#1", Damage: 30000},
			{PUUID: "pu-b", SummonerName: "阿伟#2", Damage: 20000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	// Game 2: Alt account "小号99" plays and wins.
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "NEW5_G2", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-alt", SummonerName: "小号99#2002", Damage: 50000}, // first -> +1
			{PUUID: "pu-a", SummonerName: "阿强#1", Damage: 30000},
			{PUUID: "pu-b", SummonerName: "阿伟#2", Damage: 10000}, // last
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}

	// User ONLY remarks the alt account as "大飞" (main's raw GameName is already "大飞"!).
	if _, err := eng.SetAccountRemark("pu-alt", "", "大飞"); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	dafeiRows := 0
	for _, b := range snap.NightLedger.Balances {
		if b.Name == "大飞" {
			dafeiRows++
			if b.Games != 2 || b.Net != -100 {
				t.Fatalf("expected merged 大飞 with 2 games and net -100, got %+v", b)
			}
		}
	}
	if dafeiRows != 1 {
		t.Fatalf("expected exactly 1 merged 大飞 row in NightLedger, got %d: %+v", dafeiRows, snap.NightLedger.Balances)
	}
	lbRows := 0
	for _, e := range snap.Leaderboard.Entries {
		if e.Name == "大飞" {
			lbRows++
			if e.Games != 2 {
				t.Fatalf("expected merged 大飞 with 2 games on Leaderboard, got %+v", e)
			}
		}
	}
	if lbRows != 1 {
		t.Fatalf("expected 1 merged 大飞 on Leaderboard, got %d: %+v", lbRows, snap.Leaderboard.Entries)
	}

	// ResolveDisplayAndPersonKey must return identical personKey for both accounts
	_, keyMain := eng.ResolveDisplayAndPersonKey("pu-main", "大飞#1001")
	_, keyAlt := eng.ResolveDisplayAndPersonKey("pu-alt", "小号99#2002")
	if keyMain != keyAlt || keyMain != "name:大飞" {
		t.Fatalf("expected identical personKey name:大飞, got main=%q alt=%q", keyMain, keyAlt)
	}

	// Same-round collision safety: if a stranger whose raw GameName="大飞" plays IN THE SAME ROUND as pu-alt (remarked "大飞"),
	// they must remain distinct in that round's ledger (not dropped via fk == tk).
	rrCollision, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "NEW5_COLLISION", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-alt", SummonerName: "小号99#2002", Damage: 50000},
			{PUUID: "pu-stranger", SummonerName: "大飞#9999", Damage: 10000}, // stranger with same raw name in same round
			{PUUID: "pu-a", SummonerName: "阿强#1", Damage: 30000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	// Stranger (10k) is last and must pay BOTH pu-alt (50k) and pu-a (30k) => 2 ledger lines.
	if len(rrCollision.Ledger) != 2 {
		t.Fatalf("expected 2 ledger lines on same-round stranger collision, got %+v", rrCollision.Ledger)
	}

	// Local-only ID consistency between isLocalOnlyPlayerID and IsSharedAliasKey
	for _, localID := range []string{"slot_1", "manual_1_a", "lcu_1_a", "ing_1_a", "custom_1_a"} {
		if !isLocalOnlyPlayerID(localID) {
			t.Fatalf("expected isLocalOnlyPlayerID(%q) == true", localID)
		}
		if IsSharedAliasKey("id:" + localID) {
			t.Fatalf("expected IsSharedAliasKey(%q) == false", "id:"+localID)
		}
	}
	if !IsSharedAliasKey("id:real-puuid-123") || !IsSharedAliasKey("puuid:real-puuid-123") {
		t.Fatal("expected real account keys to remain shared alias keys")
	}
}

func TestV258_BUG4_HookLeaderboardPreservesNamesWhenOrderSwappedAfterClearLiveLobby(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "bug4.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-a", DisplayName: "张三", IsLeader: true},
			{PUUID: "pu-b", DisplayName: "李四"},
			{PUUID: "pu-c", DisplayName: "王五"},
		},
	})
	_ = eng.SetMode(ModeSolo)
	hk, err := eng.AddHook("pu-a", "pu-b", 100, 100, false, "单挑")
	if err != nil {
		t.Fatal(err)
	}
	// Round 1: 张三 (pu-a) beats 李四 (pu-b)
	if _, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "BUG4_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-a", SummonerName: "张三", Damage: 45000},
			{PUUID: "pu-b", SummonerName: "李四", Damage: 20000},
			{PUUID: "pu-c", SummonerName: "王五", Damage: 30000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Swap A/B orientation on the live hook, then clear live lobby (so e.players is empty)
	if _, err := eng.UpdateHook(hk.ID, "pu-b", "pu-a", 100, 100, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	eng.ClearLiveLobby()

	snap := eng.Snapshot()
	if len(snap.Leaderboard.HookEntries) != 1 {
		t.Fatalf("expected 1 hook summary, got %+v", snap.Leaderboard.HookEntries)
	}
	hs := snap.Leaderboard.HookEntries[0]
	if hs.PlayerAID != "pu-b" || hs.PlayerAName != "李四" || hs.WinsA != 0 {
		t.Fatalf("expected A=李四(pu-b) with 0 wins, got %+v", hs)
	}
	if hs.PlayerBID != "pu-a" || hs.PlayerBName != "张三" || hs.WinsB != 1 {
		t.Fatalf("expected B=张三(pu-a) with 1 win, got %+v", hs)
	}
}

func TestV258_BUG5_ActiveVoteReconcilesOnAddRemoveAndExclude(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "bug5.json"))
	if err := eng.SetManualRoster([]string{"房主", "目标", "队友三", "队友四", "队友五"}, 0); err != nil {
		t.Fatal(err)
	}
	s0 := eng.Snapshot()
	hostID, targetID, p3ID, p4ID, p5ID := s0.Players[0].ID, s0.Players[1].ID, s0.Players[2].ID, s0.Players[3].ID, s0.Players[4].ID

	// Start vote for 目标 (non-host): 4 voters (房主=YES, 队友三, 队友四, 队友五), Needed=3
	v, err := eng.StartFactorVote(targetID, 130)
	if err != nil {
		t.Fatal(err)
	}
	if v.TotalVoters != 4 || v.Needed != 3 {
		t.Fatalf("expected 4 voters needing 3, got %+v", v)
	}

	// 1. AddPlayer adds 队友六 -> TotalVoters=5, Needed=4
	p6, err := eng.AddPlayer("队友六")
	if err != nil {
		t.Fatal(err)
	}
	if av := eng.Snapshot().ActiveVote; av == nil || av.TotalVoters != 5 || av.Needed != 4 {
		t.Fatalf("expected AddPlayer to update vote to 5 voters / Needed 4, got %+v", av)
	}

	// 2. RemovePlayer(队友六) drops ghost voter -> back to TotalVoters=4, Needed=3
	if err := eng.RemovePlayer(p6.ID); err != nil {
		t.Fatal(err)
	}
	if av := eng.Snapshot().ActiveVote; av == nil || av.TotalVoters != 4 || av.Needed != 3 {
		t.Fatalf("expected RemovePlayer to update vote to 4 voters / Needed 3, got %+v", av)
	}

	// 3. Cast YES for 队友三 (now 2 YES: host + p3), then exclude 队友五 -> 3 voters (host YES, p3 YES, p4 pending), Needed=3
	if _, err := eng.CastVote(p3ID, true); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetPlayerExcluded(p5ID, true); err != nil {
		t.Fatal(err)
	}
	av := eng.Snapshot().ActiveVote
	if av == nil || av.TotalVoters != 3 || av.Needed != 3 || av.YesCount != 2 || av.Status != VotePending {
		t.Fatalf("expected Exclude voter to shrink to 3 voters (2 YES, pending), got %+v", av)
	}
	for _, b := range av.Voters {
		if b.PlayerID == p5ID {
			t.Fatalf("excluded voter %s still present in activeVote.Voters", p5ID)
		}
	}

	// 4. Un-exclude 队友五 -> back to 4 voters, Needed=3, preserving host & p3 YES
	if err := eng.SetPlayerExcluded(p5ID, false); err != nil {
		t.Fatal(err)
	}
	av = eng.Snapshot().ActiveVote
	if av == nil || av.TotalVoters != 4 || av.Needed != 3 || av.YesCount != 2 {
		t.Fatalf("expected un-exclude voter to restore 4 voters (2 YES), got %+v", av)
	}

	// 5. Exclude 队友四 after 队友五 votes NO -> 3 voters (host YES, p3 YES, p5 NO) -> early auto-reject!
	if _, err := eng.CastVote(p5ID, false); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetPlayerExcluded(p4ID, true); err != nil {
		t.Fatal(err)
	}
	av = eng.Snapshot().ActiveVote
	if av == nil || av.Status != VoteRejected || av.TotalVoters != 3 {
		t.Fatalf("expected early auto-rejection after excluding last pending voter, got %+v (host=%s)", av, hostID)
	}
}

func TestV258_NEW6_SetAccountRemarkUpdatesSoloGroupLabelsAndActiveVote(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "new6.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", DisplayName: "HostOrig", IsLeader: true},
			{PUUID: "pu-2", DisplayName: "TargetOrig"},
			{PUUID: "pu-3", DisplayName: "VoterOrig"},
		},
	})
	_ = eng.SetMode(ModeSolo)
	if _, err := eng.StartFactorVote("pu-2", 140); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SetAccountRemark("pu-2", "", "目标大名"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SetAccountRemark("pu-3", "", "投票大名"); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	foundSoloLabel := false
	for _, g := range snap.Groups {
		if len(g.PlayerIDs) == 1 && g.PlayerIDs[0] == "pu-2" && g.Label == "目标大名" {
			foundSoloLabel = true
		}
	}
	if !foundSoloLabel {
		t.Fatalf("expected ModeSolo group label updated to 目标大名, got %+v", snap.Groups)
	}
	if snap.ActiveVote == nil || snap.ActiveVote.TargetName != "目标大名" || snap.ActiveVote.ExcludedName != "目标大名" {
		t.Fatalf("expected ActiveVote target/excluded updated, got %+v", snap.ActiveVote)
	}
	foundVoterName := false
	for _, b := range snap.ActiveVote.Voters {
		if b.PlayerID == "pu-3" && b.Name == "投票大名" {
			foundVoterName = true
		}
	}
	if !foundVoterName {
		t.Fatalf("expected ActiveVote voter name updated to 投票大名, got %+v", snap.ActiveVote.Voters)
	}
}

func TestV258_NEW7_WorkspaceMergePersistsMemoriesWhenNoNewRounds(t *testing.T) {
	dir := t.TempDir()
	remarksPath := filepath.Join(dir, "remarks.json")
	srcPath := filepath.Join(dir, "src_session.json")
	dstPath := filepath.Join(dir, "dst_session.json")

	// Source workspace has NO rounds, only factorMemory, aliasMemory, excludedMemory, knownCrew.
	src := NewEngine(srcPath)
	src.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-mem-1", DisplayName: "MemFriend", IsLeader: true},
			{PUUID: "pu-mem-2", DisplayName: "MemStranger"},
		},
	})
	if _, err := src.SetAccountRemark("pu-mem-1", "", "记忆好友"); err != nil {
		t.Fatal(err)
	}
	src.AddKnownCrew("pu-mem-1", "MemFriend", "manual")
	// Approve factor 150 via host vote so factorMemory records pu-mem-1=150
	if _, err := src.StartFactorVote("pu-mem-1", 150); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CastVote("pu-mem-2", true); err != nil {
		t.Fatal(err)
	}

	// Destination workspace starts empty and absorbs src (0 rounds, 0 archives).
	dst := NewEngineWithOptions(EngineOptions{
		StoragePath: dstPath,
		RemarksPath: remarksPath,
	})
	res, err := dst.AbsorbWorkspaces([]WorkspaceSource{{SessionPath: srcPath}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed() {
		t.Fatalf("expected 0 rounds/nights absorbed, got %+v", res)
	}

	// Reload dst from disk AND verify remarks.json was flushed!
	reloaded := NewEngineWithOptions(EngineOptions{
		StoragePath: dstPath,
		RemarksPath: remarksPath,
	})
	aliases, exists, err := ReadSharedRemarksFile(remarksPath)
	if err != nil || !exists || aliases["puuid:pu-mem-1"] != "记忆好友" {
		t.Fatalf("expected remarks.json persisted with 记忆好友, got exists=%v err=%v aliases=%+v", exists, err, aliases)
	}
	reloaded.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-mem-1", DisplayName: "MemFriend", IsLeader: true},
			{PUUID: "pu-mem-2", DisplayName: "MemStranger"},
		},
	})
	rsnap := reloaded.Snapshot()
	if rsnap.Players[0].Name != "记忆好友" || rsnap.Players[0].Factor != 150 {
		t.Fatalf("expected reloaded dst to recall absorbed remark & factor 150, got %+v", rsnap.Players[0])
	}
	if ok, _ := reloaded.IsLocalAcquaintance("pu-mem-1", "MemFriend"); !ok {
		t.Fatal("expected reloaded dst to recall absorbed knownCrew")
	}
}

func TestV258_BUG9_ModeOverrideOnLivePathDoesNotMutateLiveGroups(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "bug9.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁", "戊"}, 0); err != nil {
		t.Fatal(err)
	}
	_ = eng.SetMode(Mode221)
	s0 := eng.Snapshot()
	// Lock custom 212 teams: move 戊 to B
	if err := eng.AssignPlayerToGroup(s0.Players[4].ID, "B"); err != nil {
		t.Fatal(err)
	}
	groupsBefore := eng.Snapshot().Groups

	// Settle with Historical=false and ModeOverride=ModeSolo (entering live-roster path!)
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "BUG9_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "甲", Damage: 40000},
			{SummonerName: "乙", Damage: 35000},
			{SummonerName: "丙", Damage: 30000},
			{SummonerName: "丁", Damage: 25000},
			{SummonerName: "戊", Damage: 20000},
		},
	}, IngestOptions{Historical: false, ModeOverride: ModeSolo})
	if err != nil {
		t.Fatal(err)
	}
	if rr.Mode != ModeSolo || rr.GroupsCustomized {
		t.Fatalf("expected round settled as ModeSolo with GroupsCustomized=false, got mode=%s custom=%v", rr.Mode, rr.GroupsCustomized)
	}
	after := eng.Snapshot()
	if after.Mode != Mode221 || len(after.Groups) != 3 {
		t.Fatalf("expected live Tab 0 to remain Mode221 with 3 groups, got mode=%s groups=%+v", after.Mode, after.Groups)
	}
	// Verify Tab 0's 3 groups preserved A/B/C structure (not mutated into 5 solo groups!)
	if after.Groups[0].ID != "A" || after.Groups[1].ID != "B" || after.Groups[2].ID != "C" {
		t.Fatalf("expected Tab 0 groups A/B/C intact, before=%+v after=%+v", groupsBefore, after.Groups)
	}
	if strings.Join(after.Groups[1].PlayerIDs, ",") != s0.Players[4].ID {
		t.Fatalf("expected Tab 0 B group member preserved before unlock/normalize, got %+v", after.Groups)
	}
}

func TestV258_BUG2_FloorlessDelayedMatchAndSingleRoundHookProtected(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "bug2_floorless_hook.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-1", DisplayName: "一楼", IsLeader: true},
			{PUUID: "pu-2", DisplayName: "二楼"},
			{PUUID: "pu-3", DisplayName: "三楼"},
			{PUUID: "pu-4", DisplayName: "四楼"},
			{PUUID: "pu-5", DisplayName: "五楼"},
		},
	})
	_ = eng.SetMode(Mode221)
	if !eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "pu-1"},
		{Floor: 2, PUUID: "pu-2"},
		{Floor: 3, PUUID: "pu-3"},
		{Floor: 4, PUUID: "pu-4"},
		{Floor: 5, PUUID: "pu-5"},
	}) {
		t.Fatal("expected Game 2 ChampSelect floors applied")
	}
	if err := eng.AssignPlayerToGroup("pu-5", "B"); err != nil {
		t.Fatal(err)
	}
	// Host sets a single-round hook ("只算下一局") for Game 2.
	if _, err := eng.AddHookWithOptions("pu-1", "pu-2", 100, 100, false, true, "第二局单挑"); err != nil {
		t.Fatal(err)
	}

	// Case A: Delayed floorless Game 1 (Floor: 0 for all players, e.g. assistant launched mid-Game 1)
	// settles via decoupled path even WITHOUT PreserveLiveSetup: MUST NOT wipe Tab 0's Game 2 floors or lock!
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "DELAYED_FLOORLESS_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼", Floor: 0, Damage: 40000},
			{PUUID: "pu-2", SummonerName: "二楼", Floor: 0, Damage: 35000},
			{PUUID: "pu-3", SummonerName: "三楼", Floor: 0, Damage: 30000},
			{PUUID: "pu-4", SummonerName: "四楼", Floor: 0, Damage: 25000},
			{PUUID: "pu-5", SummonerName: "五楼", Floor: 0, Damage: 20000},
		},
	}, IngestOptions{KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	afterA := eng.Snapshot()
	if !afterA.GroupsLocked {
		t.Fatal("floorless delayed Game 1 wiped Tab 0 Game 2 GroupsLocked")
	}
	for i, p := range afterA.Players {
		if p.Floor != i+1 {
			t.Fatalf("floorless delayed Game 1 wiped Tab 0 Game 2 floor on %+v", p)
		}
	}

	// Case B: Delayed Game 1 with PreserveLiveSetup=true MUST NOT evaluate or consume Game 2's SingleRound hook!
	// First re-enable the single-round hook if Case A ran it (Case A had PreserveLiveSetup=false), then test Case B.
	if _, err := eng.AddHookWithOptions("pu-3", "pu-4", 100, 100, false, true, "第二局单局挂"); err != nil {
		t.Fatal(err)
	}
	rrB, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "DELAYED_PRESERVE_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-1", SummonerName: "一楼", Floor: 1, Damage: 40000},
			{PUUID: "pu-2", SummonerName: "二楼", Floor: 2, Damage: 35000},
			{PUUID: "pu-3", SummonerName: "三楼", Floor: 3, Damage: 30000},
			{PUUID: "pu-4", SummonerName: "四楼", Floor: 4, Damage: 25000},
			{PUUID: "pu-5", SummonerName: "五楼", Floor: 5, Damage: 20000},
		},
	}, IngestOptions{KeepLiveRoster: true, PreserveLiveSetup: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, hr := range rrB.HookResults {
		if hr.SingleRound {
			t.Fatalf("delayed match with PreserveLiveSetup=true must not hijack Game 2 SingleRound hook: %+v", hr)
		}
	}
	afterB := eng.Snapshot()
	foundActiveSingle := false
	for _, h := range afterB.Hooks {
		if h.PlayerAID == "pu-3" && h.PlayerBID == "pu-4" && h.SingleRound && h.Active {
			foundActiveSingle = true
		}
	}
	if !foundActiveSingle {
		t.Fatalf("delayed match with PreserveLiveSetup=true deactivated Game 2 SingleRound hook! hooks=%+v", afterB.Hooks)
	}
}

func TestV258_NEW5_LegacySavedMainAccountReloadedAndArchivedAfterAltRemark(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "session.json")
	remarksPath := filepath.Join(dir, "remarks.json")

	// Session 1 (pre-remark): Main account ("大飞", pu-main) plays Round 1 -> saved with puuid:pu-main ledger keys.
	eng1 := NewEngineWithOptions(EngineOptions{StoragePath: storePath, RemarksPath: remarksPath})
	_ = eng1.SetMode(ModeSolo)
	eng1.SetLedgerRule(LedgerRule{MainStake: 10, Unit: "分"})
	if _, err := eng1.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "LEG_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-main", SummonerName: "大飞", Damage: 45000},
			{PUUID: "pu-other", SummonerName: "队友甲", Damage: 25000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}

	// Reload from disk in a fresh engine, remark alt (pu-alt) as "大飞", play Round 2 with alt!
	eng2 := NewEngineWithOptions(EngineOptions{StoragePath: storePath, RemarksPath: remarksPath})
	if _, err := eng2.SetAccountRemark("pu-alt", "小号999", "大飞"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng2.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "LEG_G2", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-alt", SummonerName: "小号999", Damage: 42000},
			{PUUID: "pu-other", SummonerName: "队友甲", Damage: 22000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}

	snap := eng2.Snapshot()
	if len(snap.NightLedger.Balances) != 2 {
		t.Fatalf("expected 2 unified people after reload+remark, got %+v", snap.NightLedger.Balances)
	}
	// Archive via ResetTonight and verify the archived night ALSO merges both accounts into 1 person!
	eng2.ResetTonight()
	arch, err := eng2.ArchiveView()
	if err != nil {
		t.Fatal(err)
	}
	if len(arch.Nights) != 1 {
		t.Fatalf("expected 1 archived night, got %+v", arch.Nights)
	}
	if len(arch.Nights[0].People) != 2 {
		t.Fatalf("expected 2 merged people in archived night, got %+v", arch.Nights[0].People)
	}
	foundMerged := false
	for _, p := range arch.Nights[0].People {
		if p.Name == "大飞" && p.Games == 2 && p.Wins == 2 && p.Net == 20 {
			foundMerged = true
		}
	}
	if !foundMerged {
		t.Fatalf("expected archived person 大飞 with games=2 wins=2 net=20, got %+v", arch.Nights[0].People)
	}

	// Part B: Archived night saved BEFORE remarking alt (contains puuid:pu-main "大飞" + puuid:pu-alt "小号999")
	// MUST fold both into one unified person in ArchiveView() once alt is remarked "大飞" later!
	dir2 := t.TempDir()
	engOld := NewEngineWithOptions(EngineOptions{
		StoragePath: filepath.Join(dir2, "session.json"),
		RemarksPath: filepath.Join(dir2, "remarks.json"),
	})
	_ = engOld.SetMode(ModeSolo)
	engOld.SetLedgerRule(LedgerRule{MainStake: 10, Unit: "分"})
	if _, err := engOld.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "PRE_ARCH_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-main", SummonerName: "大飞", Damage: 45000},
			{PUUID: "pu-other", SummonerName: "队友甲", Damage: 25000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := engOld.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "PRE_ARCH_G2", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-alt", SummonerName: "小号999", Damage: 43000},
			{PUUID: "pu-other", SummonerName: "队友甲", Damage: 23000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	// Archive BEFORE any remark exists!
	engOld.ResetTonight()
	// Now remark ONLY the alt as "大飞" after archiving:
	if _, err := engOld.SetAccountRemark("pu-alt", "小号999", "大飞"); err != nil {
		t.Fatal(err)
	}
	arch2, err := engOld.ArchiveView()
	if err != nil {
		t.Fatal(err)
	}
	if len(arch2.Nights) != 1 || len(arch2.Nights[0].People) != 2 || len(arch2.Totals) != 2 {
		t.Fatalf("expected pre-remark archived night to fold main+remarked alt into 2 people/totals, got people=%+v totals=%+v", arch2.Nights[0].People, arch2.Totals)
	}
	foundTotal := false
	for _, tot := range arch2.Totals {
		if tot.Name == "大飞" && tot.Games == 2 && tot.Wins == 2 && tot.Net == 20 {
			foundTotal = true
		}
	}
	if !foundTotal {
		t.Fatalf("expected ArchiveView Totals 大飞 games=2 wins=2 net=20, got %+v", arch2.Totals)
	}
}
