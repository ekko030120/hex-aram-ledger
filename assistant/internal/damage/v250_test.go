package damage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestV250_P0_AddAndDeleteRoundHookRecomputeLedgerImmediately(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_session.json"))
	eng.SetLedgerRule(LedgerRule{
		Unit:      "分",
		MainStake: 100, // 1.00
		HookStake: 200, // 2.00 per hook
	})
	if err := eng.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "HOOK_LEDGER_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-a", SummonerName: "甲", Damage: 50000},
			{PUUID: "pu-b", SummonerName: "乙", Damage: 35000},
			{PUUID: "pu-c", SummonerName: "丙", Damage: 20000},
		},
	})
	if err != nil || rr == nil {
		t.Fatalf("ApplyMatchIngest failed: %v", err)
	}

	// Capture net balances before adding a round hook
	snapBefore := eng.Snapshot()
	netBefore := make(map[string]int)
	for _, b := range snapBefore.NightLedger.Balances {
		netBefore[b.Name] = b.Net
	}
	// Solo 3p: 丙 pays 甲 (+100) and 乙 (+100), so 甲=+100, 乙=+100, 丙=-200
	if netBefore["甲"] != 100 || netBefore["乙"] != 100 || netBefore["丙"] != -200 {
		t.Fatalf("unexpected initial solo ledger nets: %+v", netBefore)
	}

	// Add a 1:1 round hook between 甲 (50k) and 乙 (35k) -> 甲 wins +200, 乙 loses -200
	var idA, idB string
	for _, sp := range roundPlayersOf(*rr) {
		if sp.Name == "甲" {
			idA = sp.PlayerID
		}
		if sp.Name == "乙" {
			idB = sp.PlayerID
		}
	}
	updated, err := eng.AddRoundHook(rr.ID, idA, idB, 100, 100, false, true, "补挂验证")
	if err != nil {
		t.Fatalf("AddRoundHook failed: %v", err)
	}
	if len(updated.HookResults) != 1 {
		t.Fatalf("expected 1 hook result, got %d", len(updated.HookResults))
	}
	hookID := updated.HookResults[0].HookID

	snapAfterAdd := eng.Snapshot()
	netAfterAdd := make(map[string]int)
	for _, b := range snapAfterAdd.NightLedger.Balances {
		netAfterAdd[b.Name] = b.Net
	}
	if netAfterAdd["甲"] != 300 || netAfterAdd["乙"] != -100 || netAfterAdd["丙"] != -200 {
		t.Fatalf("AddRoundHook MUST update NightLedger immediately (expected 甲=300, 乙=-100, 丙=-200), got %+v", netAfterAdd)
	}
	hasHookLedgerLine := false
	for _, ln := range snapAfterAdd.ActiveRound.Ledger {
		if ln.Kind == "hook" && ln.FromName == "乙" && ln.ToName == "甲" && ln.Amount == 200 {
			hasHookLedgerLine = true
		}
	}
	if !hasHookLedgerLine {
		t.Fatalf("expected hook ledger entry on ActiveRound after AddRoundHook, got %+v", snapAfterAdd.ActiveRound.Ledger)
	}

	// Now delete that round hook -> ledger MUST revert cleanly to exact pre-hook balances!
	if _, err := eng.DeleteRoundHook(rr.ID, hookID); err != nil {
		t.Fatalf("DeleteRoundHook failed: %v", err)
	}
	snapAfterDel := eng.Snapshot()
	netAfterDel := make(map[string]int)
	for _, b := range snapAfterDel.NightLedger.Balances {
		netAfterDel[b.Name] = b.Net
	}
	if netAfterDel["甲"] != 100 || netAfterDel["乙"] != 100 || netAfterDel["丙"] != -200 {
		t.Fatalf("DeleteRoundHook MUST revert NightLedger immediately (expected 甲=100, 乙=100, 丙=-200), got %+v", netAfterDel)
	}
	for _, ln := range snapAfterDel.ActiveRound.Ledger {
		if ln.Kind == "hook" {
			t.Fatalf("expected no hook ledger lines after DeleteRoundHook, got %+v", snapAfterDel.ActiveRound.Ledger)
		}
	}
}

func TestV250_P1_HistoricalRoundExcludeRestoreDecoupledFromTab0Lobby(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_session.json"))
	// Seed a 5-player live lobby on Tab 0, lock groups, and start an active vote!
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", GameName: "甲", DisplayName: "甲", IsLeader: true},
			{PUUID: "p2", GameName: "乙", DisplayName: "乙"},
			{PUUID: "p3", GameName: "丙", DisplayName: "丙"},
			{PUUID: "p4", GameName: "丁", DisplayName: "丁"},
			{PUUID: "p5", GameName: "戊", DisplayName: "戊"},
		},
	})
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	snapLocked := eng.Snapshot()
	if !snapLocked.GroupsLocked {
		t.Fatal("expected groups locked")
	}
	targetID := snapLocked.Players[1].ID
	if _, err := eng.StartFactorVote(targetID, 125); err != nil {
		t.Fatalf("StartFactorVote failed: %v", err)
	}

	// Settle a historical round with those 5 players
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "HIST_EX_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 50000},
			{PUUID: "p2", SummonerName: "乙", Damage: 40000},
			{PUUID: "p3", SummonerName: "丙", Damage: 30000},
			{PUUID: "p4", SummonerName: "丁", Damage: 25000},
			{PUUID: "p5", SummonerName: "戊", Damage: 20000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil || rr == nil {
		t.Fatalf("ApplyMatchIngestWithOptions failed: %v", err)
	}

	// Exclude p5 from the historical round -> MUST NOT touch Tab 0 players, GroupsLocked, or ActiveVote!
	if _, err := eng.ExcludePlayerFromRound(rr.ID, "p5"); err != nil {
		t.Fatalf("ExcludePlayerFromRound failed: %v", err)
	}
	snapAfterEx := eng.Snapshot()
	if !snapAfterEx.GroupsLocked || snapAfterEx.ActiveVote == nil {
		t.Fatalf("ExcludePlayerFromRound mutated Tab 0 lock/vote! locked=%v vote=%v", snapAfterEx.GroupsLocked, snapAfterEx.ActiveVote)
	}
	for _, p := range snapAfterEx.Players {
		if p.PUUID == "p5" && p.Excluded {
			t.Fatal("ExcludePlayerFromRound MUST NOT mark Tab 0 live lobby player as excluded")
		}
	}

	// Restore p5 to historical round -> still MUST NOT touch Tab 0 lock/vote!
	if _, err := eng.RestorePlayerToRound(rr.ID, "p5"); err != nil {
		t.Fatalf("RestorePlayerToRound failed: %v", err)
	}
	snapAfterRes := eng.Snapshot()
	if !snapAfterRes.GroupsLocked || snapAfterRes.ActiveVote == nil {
		t.Fatalf("RestorePlayerToRound mutated Tab 0 lock/vote! locked=%v vote=%v", snapAfterRes.GroupsLocked, snapAfterRes.ActiveVote)
	}

	// Clear Tab 0 lobby to 0 players (LCU idle) -> historical ExcludePlayerFromRound MUST STILL SUCCEED!
	eng.ClearLiveLobby()
	if len(eng.Snapshot().Players) != 0 {
		t.Fatalf("expected 0 Tab 0 players after ClearLiveLobby")
	}
	if _, err := eng.ExcludePlayerFromRound(rr.ID, "p5"); err != nil {
		t.Fatalf("ExcludePlayerFromRound must NOT be blocked when Tab 0 has <= 2 players, got: %v", err)
	}
	// Missing explicit roundID MUST error cleanly
	if _, err := eng.ExcludePlayerFromRound("nonexistent-round-id", "p4"); err == nil {
		t.Fatal("expected error for unknown explicit roundID")
	}
}

func TestV250_P1_RenamePlayerValidatesHistoricalDuplicatesAndSyncsExcludedPlayers(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_session.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", GameName: "老甲", DisplayName: "老甲", IsLeader: true},
			{PUUID: "p2", GameName: "老乙", DisplayName: "老乙"},
			{PUUID: "p3", GameName: "老丙", DisplayName: "老丙"},
		},
	})
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "RENAME_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "老甲", Damage: 40000},
			{PUUID: "p2", SummonerName: "老乙", Damage: 35000},
			{PUUID: "p3", SummonerName: "老丙", Damage: 30000},
			{PUUID: "p4", SummonerName: "历史路人", Damage: 25000},
		},
	})
	if err != nil || rr == nil {
		t.Fatalf("ingest failed: %v", err)
	}
	// Exclude p3 in historical round so p3 sits in ExcludedPlayers
	if _, err := eng.ExcludePlayerFromRound(rr.ID, "p3"); err != nil {
		t.Fatalf("exclude p3 failed: %v", err)
	}

	// Attempt to rename p1 to "历史路人" (which only exists in historical round, not Tab 0!) -> MUST reject!
	if err := eng.RenamePlayer("p1", "历史路人"); err == nil {
		t.Fatal("expected RenamePlayer to reject collision with historical round participant")
	}

	// Rename p3 (which is in rr.ExcludedPlayers) to "小丙" -> ExcludedPlayers & ExcludedNames MUST sync!
	if err := eng.RenamePlayer("p3", "小丙"); err != nil {
		t.Fatalf("RenamePlayer p3 failed: %v", err)
	}
	snap := eng.Snapshot()
	foundEx := false
	for _, ep := range snap.ActiveRound.ExcludedPlayers {
		if ep.PUUID == "p3" || ep.PlayerID == "p3" {
			foundEx = true
			if ep.Name != "小丙" {
				t.Fatalf("expected ExcludedPlayers name synced to 小丙, got %q", ep.Name)
			}
		}
	}
	if !foundEx {
		t.Fatal("expected p3 in ExcludedPlayers")
	}
	foundExName := false
	for _, en := range snap.ActiveRound.ExcludedNames {
		if en == "小丙" {
			foundExName = true
		}
	}
	if !foundExName {
		t.Fatalf("expected ExcludedNames to include 小丙, got %+v", snap.ActiveRound.ExcludedNames)
	}
}

func TestV250_P1_DeleteRoundAndHistoricalImportMaintainTimestamps(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_session.json"))
	// Settle round 1 from 2 days ago via historical import into empty ledger
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	r1, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "TS_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 30000},
			{PUUID: "p2", SummonerName: "乙", Damage: 20000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: twoDaysAgo.UnixMilli()})
	if err != nil || r1 == nil {
		t.Fatalf("r1 ingest failed: %v", err)
	}
	snap1 := eng.Snapshot()
	if snap1.OvernightLedger != nil {
		t.Fatalf("historical past-day import into empty ledger must NOT trigger spurious OvernightLedger banner: %+v", snap1.OvernightLedger)
	}

	// Settle round 2 today
	r2, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "TS_2",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 35000},
			{PUUID: "p2", SummonerName: "乙", Damage: 25000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: time.Now().UnixMilli()})
	if err != nil || r2 == nil {
		t.Fatalf("r2 ingest failed: %v", err)
	}

	// Delete r2 (latest round) -> sessionDate/lastRoundAt must roll back to r1!
	if _, err := eng.DeleteRound(r2.ID); err != nil {
		t.Fatalf("DeleteRound r2 failed: %v", err)
	}
	eng.mu.RLock()
	gotSessionDate := eng.sessionDate
	gotLastRoundAt := eng.lastRoundAt
	eng.mu.RUnlock()
	if gotSessionDate != GameNightDate(twoDaysAgo) || gotLastRoundAt == "" {
		t.Fatalf("expected sessionDate=%s and non-empty lastRoundAt after deleting r2, got date=%q last=%q", GameNightDate(twoDaysAgo), gotSessionDate, gotLastRoundAt)
	}

	// Delete last remaining round r1 -> sessionDate & lastRoundAt must clear cleanly!
	if _, err := eng.DeleteRound(r1.ID); err != nil {
		t.Fatalf("DeleteRound r1 failed: %v", err)
	}
	eng.mu.RLock()
	gotSessionDate2 := eng.sessionDate
	gotLastRoundAt2 := eng.lastRoundAt
	eng.mu.RUnlock()
	if gotSessionDate2 != "" || gotLastRoundAt2 != "" {
		t.Fatalf("expected empty sessionDate and lastRoundAt when history becomes empty, got date=%q last=%q", gotSessionDate2, gotLastRoundAt2)
	}
}

func TestV250_SharedRemarksAcrossAccountsAndNonResurrectionOnDelete(t *testing.T) {
	dir := t.TempDir()
	remarksPath := filepath.Join(dir, "remarks.json")
	accAPath := filepath.Join(dir, "accounts", "acc-a", "damage_session.json")
	accBPath := filepath.Join(dir, "accounts", "acc-b", "damage_session.json")

	engA := NewEngineWithOptions(EngineOptions{
		AccountID:       "acc-a",
		StoragePath:     accAPath,
		RemarksPath:     remarksPath,
		LCUEmptyDefault: true,
	})
	engA.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "acc-a", GameName: "大号甲", DisplayName: "大号甲", IsLeader: true},
			{PUUID: "friend-x", GameName: "原始ID小王", DisplayName: "原始ID小王"},
		},
	})
	if _, err := engA.SetAccountRemark("friend-x", "原始ID小王", "老王"); err != nil {
		t.Fatalf("SetAccountRemark failed: %v", err)
	}

	// Verify no .tmp files left behind
	entries, _ := os.ReadDir(dir)
	for _, ent := range entries {
		if strings.Contains(ent.Name(), ".tmp") {
			t.Fatalf("atomic write left temporary file behind: %s", ent.Name())
		}
	}

	// Brand-new alt Account B opens with same remarks.json -> UI players list MUST stay empty (friend-x must NOT leak!)
	engB := NewEngineWithOptions(EngineOptions{
		AccountID:       "acc-b",
		StoragePath:     accBPath,
		RemarksPath:     remarksPath,
		LCUEmptyDefault: true,
	})
	if len(engB.Snapshot().Players) != 0 {
		t.Fatalf("brand-new alt account B must not show unrelated remarked friends in UI, got %+v", engB.Snapshot().Players)
	}
	// When friend-x joins Account B's lobby -> remark "老王" automatically applies without re-typing!
	engB.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "acc-b", GameName: "小号乙", DisplayName: "小号乙", IsLeader: true},
			{PUUID: "friend-x", GameName: "原始ID小王", DisplayName: "原始ID小王"},
		},
	})
	if got := engB.Snapshot().Players[1].Name; got != "老王" {
		t.Fatalf("expected shared remark '老王' on alt account B, got %q", got)
	}

	// Account B deletes remark ("") -> Account A reloading from disk MUST NOT resurrect "老王"!
	if _, err := engB.SetAccountRemark("friend-x", "原始ID小王", ""); err != nil {
		t.Fatalf("delete remark on B failed: %v", err)
	}
	engAReloaded := NewEngineWithOptions(EngineOptions{
		AccountID:       "acc-a",
		StoragePath:     accAPath,
		RemarksPath:     remarksPath,
		LCUEmptyDefault: true,
	})
	// Check shared remarks file is authoritative (deleted remark stays deleted)
	shared, _, err := ReadSharedRemarksFile(remarksPath)
	if err != nil {
		t.Fatalf("ReadSharedRemarksFile failed: %v", err)
	}
	if shared["puuid:friend-x"] != "" {
		t.Fatalf("expected remark deleted in remarks.json, got %+v", shared)
	}
	// When friend-x next appears in Account A's lobby, its remark must NOT resurrect!
	engAReloaded.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "acc-a", GameName: "大号甲", DisplayName: "大号甲", IsLeader: true},
			{PUUID: "friend-x", GameName: "原始ID小王", DisplayName: "原始ID小王"},
		},
	})
	if got := engAReloaded.Snapshot().Players[1].Name; got != "原始ID小王" {
		t.Fatalf("deleted shared remark resurrected on Account A! expected '原始ID小王', got %q", got)
	}
}

func TestV250_LosslessLegacyMigrationMixedAccountsCase(t *testing.T) {
	dir := t.TempDir()
	legacySess := filepath.Join(dir, "damage_session.json")
	legacyArch := filepath.Join(dir, "damage_archive.json")
	remarksPath := filepath.Join(dir, "remarks.json")

	// Reproduce the exact real-world pre-v2.5.0 mixed-account disk state:
	// - Account A played Night 1 (archived) + Round A1 (in current history)
	// - Then user switched to Account B (no games yet), so root damage_session.json has players=[Account B] & history=[Round A1]!
	legacyEng := NewEngine(legacySess)
	legacyEng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-a", GameName: "大号A", DisplayName: "大号A", IsLeader: true},
			{PUUID: "puuid-friend", GameName: "好兄弟", DisplayName: "好兄弟"},
		},
	})
	if _, err := legacyEng.SetAccountRemark("puuid-friend", "好兄弟", "铁哥们"); err != nil {
		t.Fatal(err)
	}
	if _, err := legacyEng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "ARCH_A_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-a", SummonerName: "大号A", Damage: 42000},
			{PUUID: "puuid-friend", SummonerName: "好兄弟", Damage: 31000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := legacyEng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	// Now play a round on Account A (unarchived)
	if _, err := legacyEng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "TONIGHT_A_1",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-a", SummonerName: "大号A", Damage: 51000},
			{PUUID: "puuid-friend", SummonerName: "好兄弟", Damage: 39000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Now Account B opens LOL lobby (overwriting root players[] while Account A's round sits in history[])
	legacyEng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-b", GameName: "小号B", DisplayName: "小号B", IsLeader: true},
		},
	})

	// 1. Pure manual migration MUST NOT touch this PUUID-bearing legacy file
	manualMigrated, err := MigratePureManualLegacy(
		legacySess,
		legacyArch,
		filepath.Join(dir, "accounts", "_manual", "damage_session.json"),
		filepath.Join(dir, "accounts", "_manual", "damage_archive.json"),
	)
	if err != nil || manualMigrated {
		t.Fatalf("PUUID legacy file must NOT migrate into _manual, got migrated=%v err=%v", manualMigrated, err)
	}

	claimedRounds := make(map[string]bool)
	claimedNights := make(map[string]bool)

	// 2. Account B logs in FIRST -> must NOT inherit Account A's round or archive!
	accBSess := filepath.Join(dir, "accounts", "puuid-b", "damage_session.json")
	accBArch := filepath.Join(dir, "accounts", "puuid-b", "damage_archive.json")
	resB, err := MigrateLegacyForPUUID(legacySess, legacyArch, accBSess, accBArch, remarksPath, "puuid-b", "小号B", claimedRounds, claimedNights)
	if err != nil {
		t.Fatalf("MigrateLegacyForPUUID B failed: %v", err)
	}
	if resB.SessionMigrated || resB.ArchiveMigrated {
		t.Fatalf("Account B must NOT steal Account A's history/archive! got %+v", resB)
	}

	// 3. Account A logs in -> losslessly claims TONIGHT_A_1 AND ARCH_A_1, stripping Account B's ghost from players[]!
	accASess := filepath.Join(dir, "accounts", "puuid-a", "damage_session.json")
	accAArch := filepath.Join(dir, "accounts", "puuid-a", "damage_archive.json")
	resA, err := MigrateLegacyForPUUID(legacySess, legacyArch, accASess, accAArch, remarksPath, "puuid-a", "大号A", claimedRounds, claimedNights)
	if err != nil {
		t.Fatalf("MigrateLegacyForPUUID A failed: %v", err)
	}
	if !resA.SessionMigrated || !resA.ArchiveMigrated {
		t.Fatalf("expected Account A to claim both session and archive, got %+v", resA)
	}

	engA := NewEngineWithOptions(EngineOptions{
		AccountID:       "puuid-a",
		StoragePath:     accASess,
		RemarksPath:     remarksPath,
		LCUEmptyDefault: true,
	})
	snapA := engA.Snapshot()
	if len(snapA.History) != 1 || snapA.History[0].GameID != "TONIGHT_A_1" {
		t.Fatalf("expected Account A migrated round TONIGHT_A_1, got %+v", snapA.History)
	}
	for _, p := range snapA.Players {
		if p.PUUID == "puuid-b" {
			t.Fatalf("Account B's ghost player leaked into Account A's migrated players: %+v", snapA.Players)
		}
	}
	archA, err := engA.ArchiveView()
	if err != nil || len(archA.Nights) != 1 {
		t.Fatalf("expected 1 migrated archive night for Account A, got %+v (err=%v)", archA, err)
	}
	// Shared remark "铁哥们" seeded into remarks.json automatically
	shared, _, _ := ReadSharedRemarksFile(remarksPath)
	if shared["puuid:puuid-friend"] != "铁哥们" {
		t.Fatalf("expected legacy remark '铁哥们' extracted into remarks.json, got %+v", shared)
	}
	// Original root legacy files remain intact (non-destructive)
	if _, err := os.Stat(legacySess); err != nil {
		t.Fatalf("legacy root damage_session.json must remain intact: %v", err)
	}
}

func TestV250_MigrationSameRemarkAltCannotStealArchivedNightAndNoMemoryLeak(t *testing.T) {
	dir := t.TempDir()
	legacySess := filepath.Join(dir, "damage_session.json")
	legacyArch := filepath.Join(dir, "damage_archive.json")
	remarksPath := filepath.Join(dir, "remarks.json")

	// Seed shared remarks where BOTH Account A and Account B carry the SAME user remark "老王"
	if err := WriteSharedRemarksFile(remarksPath, map[string]string{
		"puuid:puuid-a": "老王",
		"puuid:puuid-b": "老王",
	}); err != nil {
		t.Fatal(err)
	}

	// Build a legacy archive where Account A played Night 1 with Key="puuid:puuid-a", Name="老王"
	rawArch := `{
		"version": 1,
		"nights": [
			{
				"id": "2026-12-14",
				"date": "2026-12-14",
				"rounds": 1,
				"unit": "分",
				"people": [
					{"key": "puuid:puuid-a", "name": "老王", "games": 1, "wins": 1, "net": 100},
					{"key": "puuid:puuid-f1", "name": "好友甲", "games": 1, "wins": 0, "net": -100}
				]
			}
		]
	}`
	if err := AtomicWriteFile(legacyArch, []byte(rawArch), 0o600); err != nil {
		t.Fatal(err)
	}

	// Build a legacy session matching the exact real-world state:
	// - history has 1 round played by Account A + Friend 1
	// - players / factorMemory / knownCrew / excludedMemory ALSO contain Account B & Account B's buddies!
	legacyEng := NewEngine(legacySess)
	legacyEng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-a", GameName: "大号A", DisplayName: "大号A", IsLeader: true},
			{PUUID: "puuid-f1", GameName: "好友甲", DisplayName: "好友甲"},
		},
	})
	if _, err := legacyEng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    "ONLY_A_ROUND",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-a", SummonerName: "大号A", Damage: 45000},
			{PUUID: "puuid-f1", SummonerName: "好友甲", Damage: 35000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Now Account B enters lobby and configures factor/crew/exclusion for Account B's circle
	legacyEng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-b", GameName: "小号B", DisplayName: "小号B", IsLeader: true},
			{PUUID: "puuid-b-mate", GameName: "小号队友", DisplayName: "小号队友"},
			{PUUID: "puuid-b-stranger", GameName: "小号路人", DisplayName: "小号路人"},
		},
	})
	if err := legacyEng.SetPlayerExcluded("puuid-b-stranger", true); err != nil {
		t.Fatal(err)
	}
	legacyEng.AddKnownCrew("puuid-b-mate", "小号队友", "manual")
	legacyEng.mu.Lock()
	legacyEng.factorMemory["puuid:puuid-b-mate"] = 250
	legacyEng.hooks = append(legacyEng.hooks, SideHook{
		ID: "hk_b", PlayerAID: "puuid-b", PlayerBID: "puuid-b-mate", RatioA: 100, RatioB: 100, Active: true,
	})
	legacyEng.persistLocked()
	legacyEng.mu.Unlock()

	claimedRounds := make(map[string]bool)
	claimedNights := make(map[string]bool)

	// 1. Account B logs in FIRST -> MUST NOT steal Account A's archived Night 1 even though both share remark "老王"!
	resB, err := MigrateLegacyForPUUID(
		legacySess, legacyArch,
		filepath.Join(dir, "accounts", "puuid-b", "damage_session.json"),
		filepath.Join(dir, "accounts", "puuid-b", "damage_archive.json"),
		remarksPath, "puuid-b", "小号B", claimedRounds, claimedNights,
	)
	if err != nil {
		t.Fatal(err)
	}
	if resB.ArchiveMigrated || resB.SessionMigrated {
		t.Fatalf("Account B must NOT steal Account A's archive or session via shared remark! got %+v", resB)
	}

	// 2. Account A logs in -> claims Night 1 & ONLY_A_ROUND, with ZERO leakage of Account B's memories/crew/hooks!
	accASess := filepath.Join(dir, "accounts", "puuid-a", "damage_session.json")
	accAArch := filepath.Join(dir, "accounts", "puuid-a", "damage_archive.json")
	resA, err := MigrateLegacyForPUUID(
		legacySess, legacyArch, accASess, accAArch, remarksPath, "puuid-a", "大号A", claimedRounds, claimedNights,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !resA.SessionMigrated || !resA.ArchiveMigrated {
		t.Fatalf("expected Account A to claim session and archive, got %+v", resA)
	}
	rawMigratedA, err := os.ReadFile(accASess)
	if err != nil {
		t.Fatal(err)
	}
	contentA := string(rawMigratedA)
	for _, forbidden := range []string{"puuid-b-mate", "puuid-b-stranger", "小号队友", "小号路人", "hk_b"} {
		if strings.Contains(contentA, forbidden) {
			t.Fatalf("Account B's data %q leaked into Account A's migrated session!\n%s", forbidden, contentA)
		}
	}
}

func TestV250_SharedRemarksSyncIntoOtherAccountTonightHistoryOnReload(t *testing.T) {
	dir := t.TempDir()
	remarksPath := filepath.Join(dir, "remarks.json")
	accAPath := filepath.Join(dir, "accounts", "acc-a", "damage_session.json")
	accBPath := filepath.Join(dir, "accounts", "acc-b", "damage_session.json")

	// 1. Account A plays Round 1 with friend-x (before any remark exists)
	engA := NewEngineWithOptions(EngineOptions{
		AccountID: "acc-a", StoragePath: accAPath, RemarksPath: remarksPath, LCUEmptyDefault: true,
	})
	if err := engA.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "SYNC_REM_1", QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "acc-a", SummonerName: "大号甲", Damage: 50000},
			{PUUID: "friend-x", SummonerName: "原始小王", Damage: 30000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Account B sets shared remark friend-x -> "老王"
	engB := NewEngineWithOptions(EngineOptions{
		AccountID: "acc-b", StoragePath: accBPath, RemarksPath: remarksPath, LCUEmptyDefault: true,
	})
	if _, err := engB.SetAccountRemark("friend-x", "原始小王", "老王"); err != nil {
		t.Fatal(err)
	}

	// 3. Switch back to Account A -> Round 1 MUST immediately show "老王", and Round 2 MUST merge into ONE person!
	engA2 := NewEngineWithOptions(EngineOptions{
		AccountID: "acc-a", StoragePath: accAPath, RemarksPath: remarksPath, LCUEmptyDefault: true,
	})
	snap1 := engA2.Snapshot()
	if snap1.ActiveRound == nil || snap1.ActiveRound.SoloRanking[1].Player.Name != "老王" {
		t.Fatalf("expected Account A's Round 1 to sync shared remark '老王' on reload, got %+v", snap1.ActiveRound)
	}
	if _, err := engA2.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "SYNC_REM_2", QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "acc-a", SummonerName: "大号甲", Damage: 35000},
			{PUUID: "friend-x", SummonerName: "原始小王", Damage: 48000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	snap2 := engA2.Snapshot()
	if len(snap2.NightLedger.Balances) != 2 {
		t.Fatalf("friend-x split into multiple ledger rows across rounds! balances=%+v", snap2.NightLedger.Balances)
	}

	// 4. Account B deletes remark ("") -> Account A reloading reverts Round 1 & Round 2 back to "原始小王"!
	if _, err := engB.SetAccountRemark("friend-x", "原始小王", ""); err != nil {
		t.Fatal(err)
	}
	engA3 := NewEngineWithOptions(EngineOptions{
		AccountID: "acc-a", StoragePath: accAPath, RemarksPath: remarksPath, LCUEmptyDefault: true,
	})
	for _, r := range engA3.Snapshot().History {
		for _, sp := range roundPlayersOf(r) {
			if sp.PUUID == "friend-x" && sp.Name != "原始小王" {
				t.Fatalf("deleted shared remark lingered in Account A round %d: got %q, want '原始小王'", r.RoundNumber, sp.Name)
			}
		}
	}
}

func TestV250_ConcurrentAtomicWriteFileNeverCollides(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "concurrent.json")
	errs := make(chan error, 64)
	for g := 0; g < 8; g++ {
		go func(id int) {
			for i := 0; i < 8; i++ {
				if err := AtomicWriteFile(dst, []byte(`{"ok":true}`), 0o600); err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}(g)
	}
	for g := 0; g < 8; g++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent AtomicWriteFile failed: %v", err)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, ent := range entries {
		if strings.Contains(ent.Name(), ".tmp") {
			t.Fatalf("leftover .tmp file after concurrent writes: %s", ent.Name())
		}
	}
}
