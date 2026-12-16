package damage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestNeededVotesStrictGreaterThanTwoThirds(t *testing.T) {
	cases := map[int]int{
		1:  1,
		2:  2,
		3:  3, // 2/3 is NOT strictly > 2/3, so must require 3
		4:  3, // 3/4 = 75% > 66.7%
		5:  4, // 4/5 = 80% > 66.7%
		6:  5, // 5/6 = 83.3% > 66.7%
		9:  7, // 7/9 = 77.8% > 66.7%
		10: 7, // 7/10 = 70% > 66.7%
	}
	for voters, want := range cases {
		if got := NeededVotes(voters); got != want {
			t.Fatalf("NeededVotes(%d) = %d, want %d", voters, got, want)
		}
		if got := NeededVotes(voters); got*3 <= voters*2 {
			t.Fatalf("NeededVotes(%d)=%d is not strictly > 2/3", voters, got)
		}
		if voters > 1 && (want-1)*3 > voters*2 {
			t.Fatalf("NeededVotes(%d)=%d is not minimal strict > 2/3", voters, want)
		}
	}
}

func TestExactIntegerHundredthsScoring(t *testing.T) {
	// 58420 * 1.25 * 2 = 146050 exact
	if got := ComputeScoredDamage(58420, 125, 2); got != 146050 {
		t.Fatalf("expected 146050, got %d", got)
	}
	// Rounding half-up: 101 * 1.15 * 1 = 116.15 -> 116; 105 * 1.10 = 115.5 -> 116
	if got := ComputeScoredDamage(101, 115, 1); got != 116 {
		t.Fatalf("expected 116, got %d", got)
	}
	if got := ComputeScoredDamage(105, 110, 1); got != 116 {
		t.Fatalf("expected 116, got %d", got)
	}
}

func TestFactorVotingNonHostExclusionEarlyRejectAndHostTarget(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "session.json"))
	if err := eng.SetManualRoster([]string{"房主甲", "队友乙", "队友丙", "队友丁", "队友戊"}, 0); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	hostID := snap.Players[0].ID
	p2ID := snap.Players[1].ID
	p3ID := snap.Players[2].ID
	p4ID := snap.Players[3].ID
	p5ID := snap.Players[4].ID

	// Reject out-of-range factors
	if _, err := eng.StartFactorVote(p2ID, 99); err == nil {
		t.Fatal("expected factor < 100 to be rejected")
	}
	if _, err := eng.StartFactorVote(p2ID, 501); err == nil {
		t.Fatal("expected factor > 500 to be rejected")
	}

	// 1. Non-host target (p2) is excluded -> 4 eligible voters, needed = 3, host auto-yes = 1
	v, err := eng.StartFactorVote(p2ID, 130)
	if err != nil {
		t.Fatalf("StartFactorVote failed: %v", err)
	}
	if v.TotalVoters != 4 || v.Needed != 3 || v.YesCount != 1 || v.ExcludedPlayerID != p2ID || v.Status != VotePending {
		t.Fatalf("unexpected initial non-host vote state: %+v", v)
	}
	// Excluded non-host target cannot vote
	if _, err := eng.CastVote(p2ID, true); err == nil {
		t.Fatal("excluded non-host target must not be allowed to cast a vote")
	}
	// Two NO votes -> max possible YES becomes 1 + 1 = 2 < 3 -> early auto-rejection!
	v, err = eng.CastVote(p3ID, false)
	if err != nil || v.Status != VotePending {
		t.Fatalf("expected pending after 1 NO vote, got %+v err=%v", v, err)
	}
	v, err = eng.CastVote(p4ID, false)
	if err != nil || v.Status != VoteRejected {
		t.Fatalf("expected early auto-rejection after 2 NO votes (max yes 2 < 3), got %+v err=%v", v, err)
	}
	// Factor must remain unchanged at 100
	if got := eng.Snapshot().Players[1].Factor; got != 100 {
		t.Fatalf("expected rejected vote to leave factor at 100, got %d", got)
	}

	// 2. Retry vote on p2 -> host auto-yes + p3 yes + p4 yes = 3/4 -> instant approval!
	_, err = eng.StartFactorVote(p2ID, 125)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = eng.CastVote(p3ID, true)
	v, err = eng.CastVote(p4ID, true)
	if err != nil || v.Status != VoteApproved {
		t.Fatalf("expected approved after 3/4 YES, got %+v err=%v", v, err)
	}
	if got := eng.Snapshot().Players[1].Factor; got != 125 {
		t.Fatalf("expected approved factor 125, got %d", got)
	}

	// 3. Target is HOST -> host is NOT excluded (5 voters, needed = 4, host auto-yes = 1, needs 3 teammates)
	vh, err := eng.StartFactorVote(hostID, 150)
	if err != nil {
		t.Fatal(err)
	}
	if vh.TotalVoters != 5 || vh.Needed != 4 || vh.YesCount != 1 || vh.ExcludedPlayerID != "" {
		t.Fatalf("unexpected host target vote: %+v", vh)
	}
	_, _ = eng.CastVote(p2ID, true)
	_, _ = eng.CastVote(p3ID, true)
	vh, _ = eng.CastVote(p5ID, true)
	if vh.Status != VoteApproved || eng.Snapshot().Players[0].Factor != 150 {
		t.Fatalf("expected host factor approved at 4/5, got vote=%+v factor=%d", vh, eng.Snapshot().Players[0].Factor)
	}
}

func TestSettlementDualLayerBarsRemakeVoidAndFactorPreservation(t *testing.T) {
	dir := t.TempDir()
	eng := NewEngine(filepath.Join(dir, "session.json"))
	eng.SetSeed(42)

	// Sync from LCU lobby
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "一楼", IsLeader: true, ProfileIconID: 1001},
			{PUUID: "u2", DisplayName: "二楼", ProfileIconID: 1002},
			{PUUID: "u3", DisplayName: "三楼", ProfileIconID: 1003},
			{PUUID: "u4", DisplayName: "四楼", ProfileIconID: 1004},
			{PUUID: "u5", DisplayName: "五楼", ProfileIconID: 1005},
		},
	})

	// Approve factor 1.20x for u5
	_, _ = eng.StartFactorVote("u5", 120)
	_, _ = eng.CastVote("u2", true)
	_, _ = eng.CastVote("u3", true)
	if eng.Snapshot().Players[4].Factor != 120 {
		t.Fatalf("expected u5 factor 120, got %d", eng.Snapshot().Players[4].Factor)
	}

	// Find which player sits in the middle B group (212: the lone 3楼 seat, x2)
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	if !snap.GroupsLocked || len(snap.Groups) != 3 || snap.Groups[1].ID != "B" || snap.Groups[1].Multiplier != 2 || len(snap.Groups[1].PlayerIDs) != 1 {
		t.Fatalf("expected locked 212 groups with the middle B single x2, got %+v", snap.Groups)
	}
	soloID := snap.Groups[1].PlayerIDs[0]

	// Settle Round 1 via LCU MatchIngestPayload where solo player deals 50,000 raw (x2 -> 100,000+) and wins!
	ingPlayers := make([]cloud.MatchIngestPlayer, 0, 5)
	for _, p := range snap.Players {
		dmg := 35000
		if p.ID == soloID {
			dmg = 50000
		}
		ingPlayers = append(ingPlayers, cloud.MatchIngestPlayer{
			SummonerName: p.Name,
			PUUID:        p.PUUID,
			ChampionID:   126,
			ChampionName: "杰斯",
			Damage:       dmg,
			Kills:        10,
			Deaths:       5,
			Assists:      12,
		})
	}
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G1001",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1000,
		MatchOutcome:    "win",
		Players:         ingPlayers,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rr.IsRemake || len(rr.Groups) != 3 || rr.Groups[0].ID != "B" || !rr.Groups[0].IsWinner {
		t.Fatalf("expected the B single x2 to win, got %+v", rr.Groups)
	}
	if rr.Groups[0].ScoredSharePct <= rr.Groups[0].RawSharePct {
		t.Fatalf("expected B single scored share (%.1f%%) > raw share (%.1f%%)", rr.Groups[0].ScoredSharePct, rr.Groups[0].RawSharePct)
	}
	if rr.Groups[0].ScoredBarPct <= rr.Groups[0].RawBarPct {
		t.Fatalf("expected same-scale dual-layer bar scored width > raw width")
	}

	// Apply Remake Round 2 -> MUST NOT count towards valid rounds or wins AND MUST preserve u5 factor=120!
	rrRemake, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G1002",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 185,
		MatchOutcome:    "remake",
		Players:         ingPlayers,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rrRemake.IsRemake {
		t.Fatal("expected Round 2 to be marked IsRemake=true")
	}

	after := eng.Snapshot()
	if after.Leaderboard.ValidRounds != 1 || after.Leaderboard.RemakeRounds != 1 {
		t.Fatalf("expected ValidRounds=1 RemakeRounds=1, got %+v", after.Leaderboard)
	}
	if after.Players[4].Factor != 120 {
		t.Fatalf("expected remake to preserve approved factor 120, got %d", after.Players[4].Factor)
	}

	// Re-syncing LCU lobby preserves approved factor 120
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "一楼", IsLeader: true},
			{PUUID: "u5", DisplayName: "五楼"},
		},
	})
	if eng.Snapshot().Players[1].Factor != 120 {
		t.Fatalf("expected LCU lobby re-sync to preserve approved factor 120, got %d", eng.Snapshot().Players[1].Factor)
	}

	// Reload from disk preserves history & factors
	eng2 := NewEngine(filepath.Join(dir, "session.json"))
	snap2 := eng2.Snapshot()
	if snap2.Leaderboard.ValidRounds != 1 || len(snap2.History) != 2 {
		t.Fatalf("expected persisted session reload, got valid=%d hist=%d", snap2.Leaderboard.ValidRounds, len(snap2.History))
	}
}

func TestDemoPresetsAreCompliantAndRich(t *testing.T) {
	forbidden := []string{"赌", "下注", "转账", "牧场", "买马", "底注", "鸡", "羊", "牛", "红包", "抽水", "筹码"}
	for _, preset := range []string{"5p", "solo", "10p", "remake"} {
		eng := NewEngine("")
		if err := eng.LoadDemoPreset(preset); err != nil {
			t.Fatalf("LoadDemoPreset(%s) failed: %v", preset, err)
		}
		eng.OpenDemoVote()
		snap := eng.Snapshot()
		if len(snap.Players) < 5 {
			t.Fatalf("preset %s has too few players: %d", preset, len(snap.Players))
		}
		if snap.ActiveRound == nil {
			t.Fatalf("preset %s missing ActiveRound", preset)
		}
		texts := []string{snap.ActiveRound.ReportText, snap.Leaderboard.LeaderboardText}
		if snap.ActiveVote != nil {
			texts = append(texts, snap.ActiveVote.Reason)
		}
		for _, txt := range texts {
			for _, bad := range forbidden {
				if strings.Contains(txt, bad) {
					t.Fatalf("preset %s contains forbidden compliance term %q in %q", preset, bad, txt)
				}
			}
		}
	}
}

func TestCustom10ReturnToAramDemoExitOnRealIngestAndDuplicateRiotIDs(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "session.json"))

	// 1. Entering 10p custom switches to ModeCustom10; returning to 5p standard lobby resets to Mode221
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		IsCustom: true,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", DisplayName: "小明", TagLine: "1111", TeamID: 100, IsLeader: true},
			{PUUID: "b2", DisplayName: "小明", TagLine: "2222", TeamID: 100},
			{PUUID: "b3", DisplayName: "蓝三", TeamID: 100},
			{PUUID: "r1", DisplayName: "红一", TeamID: 200},
			{PUUID: "r2", DisplayName: "红二", TeamID: 200},
			{PUUID: "r3", DisplayName: "红三", TeamID: 200},
		},
	})
	snap10 := eng.Snapshot()
	if snap10.Mode != ModeCustom10 {
		t.Fatalf("expected ModeCustom10 for 6p custom lobby, got %s", snap10.Mode)
	}
	// Duplicate display names must be disambiguated with #tagLine
	if snap10.Players[0].Name != "小明#1111" || snap10.Players[1].Name != "小明#2222" {
		t.Fatalf("expected duplicate Riot IDs disambiguated, got %q and %q", snap10.Players[0].Name, snap10.Players[1].Name)
	}

	// Settle a round and confirm BOTH duplicate-name PUUIDs appear distinctly on leaderboard
	_, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "DUP_1",
		MatchOutcome: "custom",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "b1", SummonerName: "小明#1111", Damage: 40000},
			{PUUID: "b2", SummonerName: "小明#2222", Damage: 25000},
			{PUUID: "b3", SummonerName: "蓝三", Damage: 20000},
			{PUUID: "r1", SummonerName: "红一", Damage: 30000},
			{PUUID: "r2", SummonerName: "红二", Damage: 20000},
			{PUUID: "r3", SummonerName: "红三", Damage: 15000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(eng.Snapshot().Leaderboard.Entries) != 6 {
		t.Fatalf("expected 6 distinct leaderboard entries for distinct PUUIDs, got %d", len(eng.Snapshot().Leaderboard.Entries))
	}

	// Returning to standard 5p ARAM lobby must switch back from ModeCustom10 to Mode221
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		IsCustom: false,
		QueueID:  2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "一楼", IsLeader: true},
			{PUUID: "u2", DisplayName: "二楼"},
			{PUUID: "u3", DisplayName: "三楼"},
			{PUUID: "u4", DisplayName: "四楼"},
			{PUUID: "u5", DisplayName: "五楼"},
		},
	})
	if got := eng.Snapshot().Mode; got != Mode221 {
		t.Fatalf("expected mode to return to Mode221 on standard 5p ARAM lobby, got %s", got)
	}

	// 2. Real LCU match ingest while in Demo mode must exit Demo mode cleanly and adopt real players
	if err := eng.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	if !eng.Snapshot().IsDemo {
		t.Fatal("expected IsDemo=true after LoadDemoPreset")
	}
	_, err = eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "REAL_AFTER_DEMO",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "real1", SummonerName: "真实玩家A", Damage: 51000},
			{PUUID: "real2", SummonerName: "真实玩家B", Damage: 42000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	afterReal := eng.Snapshot()
	if afterReal.IsDemo {
		t.Fatal("expected real LCU ingest to leave demo mode")
	}
	// Real persisted round DUP_1 MUST be preserved (not wiped!) alongside REAL_AFTER_DEMO, with ZERO DEMO_* rounds.
	// Tab 0's live lobby roster (u1..u5) stays decoupled and is NOT overwritten by the finished match.
	if len(afterReal.History) != 2 || afterReal.History[0].GameID != "DUP_1" || afterReal.History[1].GameID != "REAL_AFTER_DEMO" {
		t.Fatalf("expected demo history cleared while preserving real DUP_1 + REAL_AFTER_DEMO, got hist=%d (%+v)", len(afterReal.History), afterReal.History)
	}
	if len(afterReal.History[1].Groups) != 2 || afterReal.History[1].Groups[0].Players[0].Name != "真实玩家A" {
		t.Fatalf("expected REAL_AFTER_DEMO settled directly from ingest players, got %+v", afterReal.History[1].Groups)
	}
	if len(afterReal.Players) != 5 || afterReal.Players[0].PUUID != "u1" {
		t.Fatalf("expected Tab 0 live lobby roster u1..u5 preserved intact, got %+v", afterReal.Players)
	}
}

func TestCustom10TeamSwapRebuildsBlueRedGroups(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "session.json"))
	makeMembers := func(p1Team, p6Team int) *lcu.LobbySnapshot {
		return &lcu.LobbySnapshot{
			IsCustom: true,
			Members: []lcu.LobbyMember{
				{PUUID: "p1", DisplayName: "蓝一", TeamID: p1Team, IsLeader: true},
				{PUUID: "p2", DisplayName: "蓝二", TeamID: 100},
				{PUUID: "p3", DisplayName: "蓝三", TeamID: 100},
				{PUUID: "p4", DisplayName: "蓝四", TeamID: 100},
				{PUUID: "p5", DisplayName: "蓝五", TeamID: 100},
				{PUUID: "p6", DisplayName: "红一", TeamID: p6Team},
				{PUUID: "p7", DisplayName: "红二", TeamID: 200},
				{PUUID: "p8", DisplayName: "红三", TeamID: 200},
				{PUUID: "p9", DisplayName: "红四", TeamID: 200},
				{PUUID: "p10", DisplayName: "红五", TeamID: 200},
			},
		}
	}

	if !eng.SyncLobbyMembers(makeMembers(100, 200)) {
		t.Fatal("initial 10p sync should report changed=true")
	}
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	// Now swap p1 (blue->red) and p6 (red->blue) while keeping the EXACT same 10 PUUIDs!
	if !eng.SyncLobbyMembers(makeMembers(200, 100)) {
		t.Fatal("10p custom team swap with identical PUUID set MUST report changed=true and rebuild groups")
	}
	snap := eng.Snapshot()
	if len(snap.Groups) != 2 {
		t.Fatalf("expected 2 groups (BLUE/RED), got %+v", snap.Groups)
	}
	blueHasP6 := false
	redHasP1 := false
	for _, id := range snap.Groups[0].PlayerIDs {
		if id == "p6" {
			blueHasP6 = true
		}
		if id == "p1" {
			t.Fatal("p1 swapped to red team 200, must not remain in BLUE group")
		}
	}
	for _, id := range snap.Groups[1].PlayerIDs {
		if id == "p1" {
			redHasP1 = true
		}
		if id == "p6" {
			t.Fatal("p6 swapped to blue team 100, must not remain in RED group")
		}
	}
	if !blueHasP6 || !redHasP1 {
		t.Fatalf("expected p6 in BLUE and p1 in RED after custom team swap, got %+v", snap.Groups)
	}
}

func TestDemoModeExitPreservesPersistedHistoryAndFactorsAndPUUIDBannedAugments(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "damage_session.json")
	eng := NewEngine(storePath)

	// 1. Real lobby with two duplicate-name players ("小明#1111" & "小明#2222") + approve factor 1.40x for b1
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", DisplayName: "小明", TagLine: "1111", IsLeader: true},
			{PUUID: "b2", DisplayName: "小明", TagLine: "2222"},
			{PUUID: "b3", DisplayName: "三楼"},
			{PUUID: "b4", DisplayName: "四楼"},
			{PUUID: "b5", DisplayName: "五楼"},
		},
	})
	_, _ = eng.StartFactorVote("b1", 140)
	_, _ = eng.CastVote("b2", true)
	_, _ = eng.CastVote("b3", true)
	_, _ = eng.CastVote("b4", true)
	if got := eng.Snapshot().Players[0].Factor; got != 140 {
		t.Fatalf("expected b1 approved factor 140, got %d", got)
	}

	// Settle Round 1: ONLY b1 (小明#1111) picked banned augment 1025; b2 (小明#2222) did NOT!
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "REAL_GAME_1",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "b1", SummonerName: "小明#1111", Damage: 45000, Augments: []int{1025}},
			{PUUID: "b2", SummonerName: "小明#2222", Damage: 40000, Augments: []int{1001}},
			{PUUID: "b3", SummonerName: "三楼", Damage: 35000},
			{PUUID: "b4", SummonerName: "四楼", Damage: 32000},
			{PUUID: "b5", SummonerName: "五楼", Damage: 30000},
		},
		BannedAugmentsDetected: []cloud.BannedAugmentHit{
			{SummonerName: "小明#1111", PUUID: "b1", AugmentID: 1025, CNName: "俯冲轰炸"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify P1-E: ONLY b1 received banned augment badge; b2 MUST NOT be falsely blamed!
	b1Banned, b2Banned := 0, 0
	for _, g := range rr.Groups {
		for _, p := range g.Players {
			if p.PlayerID == "b1" {
				b1Banned = len(p.BannedAugments)
			}
			if p.PlayerID == "b2" {
				b2Banned = len(p.BannedAugments)
			}
		}
	}
	if b1Banned != 1 || b2Banned != 0 {
		t.Fatalf("expected banned augment attributed ONLY to b1 (got b1=%d b2=%d)", b1Banned, b2Banned)
	}

	// 2. Preview multiple demo presets (5p -> 10p -> remake)
	if err := eng.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	if err := eng.LoadDemoPreset("10p"); err != nil {
		t.Fatal(err)
	}
	if err := eng.LoadDemoPreset("remake"); err != nil {
		t.Fatal(err)
	}

	// 3. Re-reading the SAME lobby (the client is polled every few seconds) keeps the demo the
	// host chose to look at; leaving it (button / lobby change / game start) restores
	// REAL_GAME_1 & b1's 1.40x factor without wiping disk!
	sameLobby := &lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", DisplayName: "小明", TagLine: "1111", IsLeader: true},
			{PUUID: "b2", DisplayName: "小明", TagLine: "2222"},
			{PUUID: "b3", DisplayName: "三楼"},
			{PUUID: "b4", DisplayName: "四楼"},
			{PUUID: "b5", DisplayName: "五楼"},
		},
	}
	eng.SyncLobbyMembers(sameLobby)
	if !eng.Snapshot().IsDemo {
		t.Fatal("re-reading the unchanged lobby must not kick the host out of demo data")
	}
	if !eng.ExitDemo() {
		t.Fatal("ExitDemo should report that demo data was showing")
	}
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "b1", DisplayName: "小明", TagLine: "1111", IsLeader: true},
			{PUUID: "b2", DisplayName: "小明", TagLine: "2222"},
			{PUUID: "b3", DisplayName: "三楼"},
			{PUUID: "b4", DisplayName: "四楼"},
			{PUUID: "b5", DisplayName: "五楼"},
		},
	})
	snap := eng.Snapshot()
	if snap.IsDemo {
		t.Fatal("expected IsDemo=false after returning to real lobby")
	}
	if len(snap.History) != 1 || snap.History[0].GameID != "REAL_GAME_1" {
		t.Fatalf("expected real tonight history REAL_GAME_1 preserved after demo exit, got %+v", snap.History)
	}
	if snap.Players[0].Factor != 140 {
		t.Fatalf("expected b1 approved factor 140 preserved after demo exit, got %d", snap.Players[0].Factor)
	}

	// Reload from disk to confirm damage_session.json was NOT overwritten with empty history!
	reloaded := NewEngine(storePath).Snapshot()
	if len(reloaded.History) != 1 || reloaded.History[0].GameID != "REAL_GAME_1" || reloaded.Players[0].Factor != 140 {
		t.Fatalf("expected persisted damage_session.json intact after demo cycle, got hist=%+v factor=%d", reloaded.History, reloaded.Players[0].Factor)
	}

	// 4. Manual roster preserves duplicate gameName with distinct #tagLine and matches exact full Riot ID on ingest
	engManual := NewEngine(filepath.Join(t.TempDir(), "manual.json"))
	if err := engManual.SetManualRoster([]string{"小明#1111", "小明#2222", "三楼"}, 0); err != nil {
		t.Fatalf("SetManualRoster with distinct tagLines failed: %v", err)
	}
	if len(engManual.Snapshot().Players) != 3 {
		t.Fatalf("expected 3 manual players (preserving distinct tags), got %+v", engManual.Snapshot().Players)
	}
	// Pass ingest in reverse order so stripped-name matching would swap them; exact full-name matching must align correctly!
	rrMan, err := engManual.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "MANUAL_EXACT_1",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "小明#2222", Damage: 66000},
			{SummonerName: "小明#1111", Damage: 22000},
			{SummonerName: "三楼", Damage: 33000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range rrMan.Groups {
		for _, sp := range g.Players {
			if sp.Name == "小明#1111" && sp.RawDamage != 22000 {
				t.Fatalf("expected 小明#1111 damage 22000, got %d", sp.RawDamage)
			}
			if sp.Name == "小明#2222" && sp.RawDamage != 66000 {
				t.Fatalf("expected 小明#2222 damage 66000, got %d", sp.RawDamage)
			}
		}
	}
}

func TestFormatLeaderboardTextOmitsEmptyChampionBullet(t *testing.T) {
	txtNoChamp := formatLeaderboardText(LeaderboardSummary{
		ValidRounds: 1,
		HighestSingle: &HighestDamageRecord{
			PlayerName:   "1楼房主",
			ChampionName: "",
			RawDamage:    50000,
		},
	})
	if strings.Contains(txtNoChamp, "（ · ") {
		t.Fatalf("expected no stray bullet when ChampionName is empty, got %q", txtNoChamp)
	}
	if !strings.Contains(txtNoChamp, "1楼房主（50,000）") {
		t.Fatalf("expected clean formatting without champion name, got %q", txtNoChamp)
	}

	txtWithChamp := formatLeaderboardText(LeaderboardSummary{
		ValidRounds: 1,
		HighestSingle: &HighestDamageRecord{
			PlayerName:   "炫神",
			ChampionName: "杰斯",
			RawDamage:    58420,
		},
	})
	if !strings.Contains(txtWithChamp, "炫神（杰斯 · 58,420）") {
		t.Fatalf("expected champion name + bullet when present, got %q", txtWithChamp)
	}
}

func TestSoloLobbyAdoptsFullFivePlayerMatchRosterOnIngest(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "session.json"))
	// Solo player queued alone in ARAM lobby (1 member)
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "solo-p1", DisplayName: "眼泪成诗", TagLine: "45213", ProfileIconID: 5, IsLeader: true},
		},
	})
	// Approve 1.50x factor on solo player
	if _, err := eng.StartFactorVote("solo-p1", 150); err != nil {
		t.Fatal(err)
	}

	// Real 5-player Hextech ARAM game finishes
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "11491937261",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1190,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "solo-p1", SummonerName: "眼泪成诗#45213", ChampionID: 166, ChampionName: "阿克尚", Damage: 71226, Kills: 20, Deaths: 15, Assists: 31},
			{PUUID: "p2", SummonerName: "召唤师72050#48016", ChampionID: 904, ChampionName: "不落魔锋", Damage: 78659, Kills: 27, Deaths: 22, Assists: 33, Augments: []int{1310}},
			{PUUID: "p3", SummonerName: "最喜欢汉堡了#71217", ChampionID: 799, ChampionName: "铁血狼母", Damage: 88939, Kills: 24, Deaths: 18, Assists: 40},
			{PUUID: "p4", SummonerName: "adore#54258", ChampionID: 63, ChampionName: "布兰德", Damage: 71439, Kills: 20, Deaths: 20, Assists: 34},
			{PUUID: "p5", SummonerName: "LUA#84361", ChampionID: 30, ChampionName: "卡尔萨斯", Damage: 68786, Kills: 9, Deaths: 22, Assists: 67},
		},
		BannedAugmentsDetected: []cloud.BannedAugmentHit{
			{SummonerName: "召唤师72050#48016", PUUID: "p2", AugmentID: 1310, CNName: "小丑学院"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	// Live lobby stays honestly at 1 solo player (never overwritten by historical/post-game 5 teammates)
	if len(snap.Players) != 1 || snap.Players[0].PUUID != "solo-p1" {
		t.Fatalf("expected solo lobby Tab 0 to stay at 1 real player, got %+v", snap.Players)
	}
	// Settled round contains all 5 match teammates and preserves solo player's 1.50x factor
	roundPlayers := 0
	var soloFactor Factor
	for _, g := range rr.Groups {
		for _, sp := range g.Players {
			roundPlayers++
			if sp.PlayerID == "solo-p1" {
				soloFactor = sp.PersonalFactor
			}
		}
	}
	if roundPlayers != 5 {
		t.Fatalf("expected settled round to contain all 5 match teammates, got %d", roundPlayers)
	}
	if soloFactor != 150 {
		t.Fatalf("expected solo player's 1.50x factor preserved in settled round, got %d", soloFactor)
	}
	if len(rr.BannedAugments) != 1 || rr.BannedAugments[0].AugmentID != 1310 {
		t.Fatalf("expected banned augment 1310 attributed, got %+v", rr.BannedAugments)
	}
}

func TestStaleLCURosterReplacedOnDisjointMatchWhilePreservingManualRoster(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "session.json"))
	// 1. Persisted stale LCU 5-player roster from yesterday with locked groups & an active vote
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "old-1", DisplayName: "旧队友一", IsLeader: true},
			{PUUID: "old-2", DisplayName: "旧队友二"},
			{PUUID: "old-3", DisplayName: "旧队友三"},
			{PUUID: "old-4", DisplayName: "旧队友四"},
			{PUUID: "old-5", DisplayName: "旧队友五"},
		},
	})
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.StartFactorVote("old-1", 125); err != nil {
		t.Fatal(err)
	}

	// Disjoint real LCU match finishes (0 overlapping PUUIDs/names)
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "NEW_SQUAD_1",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "new-1", SummonerName: "新队友A#1001", Damage: 61000},
			{PUUID: "new-2", SummonerName: "新队友B#1002", Damage: 52000},
			{PUUID: "new-3", SummonerName: "新队友C#1003", Damage: 43000},
			{PUUID: "new-4", SummonerName: "新队友D#1004", Damage: 39000},
			{PUUID: "new-5", SummonerName: "新队友E#1005", Damage: 48000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	// Disjoint match MUST settle directly from ing.Players (never Pass 4 onto stale lobby names!)
	// while Tab 0 keeps its live lobby until LCU lobby updates/clears.
	if len(snap.Players) != 5 || snap.Players[0].Name != "旧队友一" {
		t.Fatalf("expected Tab 0 live lobby unchanged until LCU lobby updates, got %+v", snap.Players)
	}
	foundNewA := false
	for _, g := range rr.Groups {
		for _, sp := range g.Players {
			if sp.Name == "旧队友一" {
				t.Fatalf("stale LCU roster names must not receive disjoint match damages: %+v", rr.Groups)
			}
			if sp.Name == "新队友A" && sp.RawDamage == 61000 {
				foundNewA = true
			}
		}
	}
	if !foundNewA {
		t.Fatalf("expected disjoint match settled directly with 新队友A (61000), got %+v", rr.Groups)
	}

	// 2. Manual custom nicknames MUST still be preserved (not overwritten) on ingest
	if err := eng.SetManualRoster([]string{"阿明", "阿红", "阿刚", "阿强", "阿珍"}, 0); err != nil {
		t.Fatal(err)
	}
	_, err = eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "MANUAL_NICK_MATCH",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "x1", SummonerName: "RiotName1", Damage: 50000},
			{PUUID: "x2", SummonerName: "RiotName2", Damage: 40000},
			{PUUID: "x3", SummonerName: "RiotName3", Damage: 30000},
			{PUUID: "x4", SummonerName: "RiotName4", Damage: 20000},
			{PUUID: "x5", SummonerName: "RiotName5", Damage: 10000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := eng.Snapshot().Players[0].Name; got != "阿明" {
		t.Fatalf("manual roster nickname must be preserved on ingest, got %q", got)
	}
}

func TestCustomNicknamePersistsAcrossLCUSyncIngestLiveTelemetryAndRestore(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "session.json")
	eng := NewEngine(store)

	// 1. Real LCU lobby syncs 5 players
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", SummonerID: 101, DisplayName: "Riot_Host", TagLine: "1111", IsLeader: true},
			{PUUID: "u2", SummonerID: 102, DisplayName: "Riot_P2", TagLine: "2222"},
			{PUUID: "u3", SummonerID: 103, DisplayName: "Riot_P3", TagLine: "3333"},
			{PUUID: "u4", SummonerID: 104, DisplayName: "Riot_P4", TagLine: "4444"},
			{PUUID: "u5", SummonerID: 105, DisplayName: "Riot_P5", TagLine: "5555"},
		},
	})

	// 2. Rename u1 & u2 to streamer nicknames
	if err := eng.RenamePlayer("u1", "大司马"); err != nil {
		t.Fatalf("RenamePlayer u1 failed: %v", err)
	}
	if err := eng.RenamePlayer("u2", "姿态"); err != nil {
		t.Fatalf("RenamePlayer u2 failed: %v", err)
	}
	// Duplicate custom name must be rejected
	if err := eng.RenamePlayer("u3", "姿态"); err == nil {
		t.Fatal("expected duplicate nickname error")
	}

	// 3. Subsequent LCU lobby poll MUST preserve custom names (never overwrite back to Riot_Host!)
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", SummonerID: 101, DisplayName: "Riot_Host", TagLine: "1111", IsLeader: true},
			{PUUID: "u2", SummonerID: 102, DisplayName: "Riot_P2", TagLine: "2222"},
			{PUUID: "u3", SummonerID: 103, DisplayName: "Riot_P3", TagLine: "3333"},
			{PUUID: "u4", SummonerID: 104, DisplayName: "Riot_P4", TagLine: "4444"},
			{PUUID: "u5", SummonerID: 105, DisplayName: "Riot_P5", TagLine: "5555"},
		},
	})
	snap := eng.Snapshot()
	if snap.Players[0].Name != "大司马" || snap.Players[0].GameName != "Riot_Host" {
		t.Fatalf("expected custom name preserved with GameName intact, got %+v", snap.Players[0])
	}

	// 4. LiveClient telemetry with Riot ID or empty streamer-mode name must resolve to custom names, NEVER "卡莎"
	tel := cloud.LiveTelemetryPayload{
		Active: true,
		Phase:  "InProgress",
		Players: []cloud.LiveTelemetryPlayer{
			{SummonerName: "Riot_Host#1111", ChampionName: "卡莎", Floor: 1},
			{SummonerName: "", ChampionName: "杰斯", Floor: 2}, // streamer mode empty name -> floor 2 -> 姿态
		},
	}
	eng.ApplyAliasesToLiveTelemetry(&tel)
	if tel.Players[0].SummonerName != "大司马" {
		t.Fatalf("expected live telemetry p0 resolved to 大司马, got %q", tel.Players[0].SummonerName)
	}
	if tel.Players[1].SummonerName != "姿态" {
		t.Fatalf("expected empty-name live telemetry p1 resolved to 姿态 (not champion/1楼队友), got %q", tel.Players[1].SummonerName)
	}

	// 5. Post-game ingest matches by PUUID/GameName and settles under custom name
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "ALIAS_G1",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "u1", SummonerName: "Riot_Host#1111", ChampionName: "卡莎", Damage: 62000},
			{PUUID: "u2", SummonerName: "Riot_P2#2222", ChampionName: "杰斯", Damage: 51000},
			{PUUID: "u3", SummonerName: "Riot_P3#3333", ChampionName: "拉克丝", Damage: 40000},
			{PUUID: "u4", SummonerName: "Riot_P4#4444", ChampionName: "泽丽", Damage: 38000},
			{PUUID: "u5", SummonerName: "Riot_P5#5555", ChampionName: "吉格斯", Damage: 35000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rr.ReportText, "大司马[卡莎]") {
		t.Fatalf("expected report to display custom name + champion separately, got:\n%s", rr.ReportText)
	}

	// 6. Reloading from disk preserves custom names & alias memory, and passing empty name restores original Riot GameName
	reloaded := NewEngine(store)
	if reloaded.Snapshot().Players[0].Name != "大司马" {
		t.Fatalf("expected reloaded custom name 大司马, got %q", reloaded.Snapshot().Players[0].Name)
	}
	if err := reloaded.RenamePlayer("u1", ""); err != nil {
		t.Fatalf("restore GameName failed: %v", err)
	}
	if got := reloaded.Snapshot().Players[0].Name; got != "Riot_Host" {
		t.Fatalf("expected restored GameName Riot_Host, got %q", got)
	}
}

func TestSoloFourFriendsExcludesFifthRandomStrangerAndPostMatchRecompute(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "solo4.json"))
	// 4 friends queue together in LCU lobby
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "f1", DisplayName: "主播A", IsLeader: true},
			{PUUID: "f2", DisplayName: "好友B"},
			{PUUID: "f3", DisplayName: "好友C"},
			{PUUID: "f4", DisplayName: "好友D"},
		},
	})
	if err := eng.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}

	// Match ends with 5 teammates (4 friends + 1 matched random stranger "路人甲" who dealt 99,999 damage!)
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "SOLO_4P_G1",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "stranger-99", SummonerName: "路人甲#9999", ChampionName: "吉格斯", Damage: 99999},
			{PUUID: "f1", SummonerName: "主播A#1001", ChampionName: "杰斯", Damage: 58000},
			{PUUID: "f2", SummonerName: "好友B#1002", ChampionName: "卡莎", Damage: 64000},
			{PUUID: "f3", SummonerName: "好友C#1003", ChampionName: "泽丽", Damage: 49000},
			{PUUID: "f4", SummonerName: "好友D#1004", ChampionName: "拉克丝", Damage: 42000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Must produce direct 4-person solo ranking WITHOUT the 99,999 random stranger and WITHOUT "个人 #" labels!
	if len(rr.SoloRanking) != 4 {
		t.Fatalf("expected 4 ranked solo players, got %d (%+v)", len(rr.SoloRanking), rr.SoloRanking)
	}
	if rr.SoloRanking[0].Player.Name != "好友B" || rr.SoloRanking[0].Rank != 1 || !rr.SoloRanking[0].IsWinner {
		t.Fatalf("expected #1 好友B, got %+v", rr.SoloRanking[0])
	}
	if rr.SoloRanking[1].Player.Name != "主播A" || rr.SoloRanking[1].GapToFirst != 6000 {
		t.Fatalf("expected #2 主播A gap 6000, got %+v", rr.SoloRanking[1])
	}
	if len(rr.WinnerLabels) != 1 || rr.WinnerLabels[0] != "好友B" {
		t.Fatalf("expected real winner name '好友B' (never '个人 #2'), got %+v", rr.WinnerLabels)
	}
	if strings.Contains(rr.ReportText, "个人 #") {
		t.Fatalf("solo report must never contain fake group label '个人 #', got:\n%s", rr.ReportText)
	}
	if len(rr.ExcludedNames) != 1 || rr.ExcludedNames[0] != "路人甲" {
		t.Fatalf("expected unmatched 5th stranger recorded in ExcludedNames, got %+v", rr.ExcludedNames)
	}

	// Now test post-match exclusion: suppose 5 players were settled and user clicks "路人重算" on f4 ("好友D")
	rebuilt, err := eng.ExcludePlayerFromRound(rr.ID, "f4")
	if err != nil {
		t.Fatalf("ExcludePlayerFromRound failed: %v", err)
	}
	if len(rebuilt.SoloRanking) != 3 {
		t.Fatalf("expected 3 solo players after post-match exclusion, got %d", len(rebuilt.SoloRanking))
	}
	for _, sr := range rebuilt.SoloRanking {
		if sr.Player.PlayerID == "f4" {
			t.Fatal("excluded player f4 must no longer appear in solo ranking")
		}
	}
}

func TestMode22OutsideBenchAndSideHooksWithAsymmetricRatiosAndLeaderboard(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "mode22.json"))
	if err := eng.SetManualRoster([]string{"主播阿乐", "老陈", "阿伟", "小胖", "小林"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode22); err != nil {
		t.Fatal(err)
	}

	snap := eng.Snapshot()
	if len(snap.Groups) != 3 || snap.Groups[0].ID != "A" || snap.Groups[1].ID != "B" || snap.Groups[2].ID != "OUT" || !snap.Groups[2].OutsideMain {
		t.Fatalf("expected 5p Mode22 groups A(2), B(2), OUT(1, OutsideMain=true), got %+v", snap.Groups)
	}

	pIDs := make([]string, len(snap.Players))
	for i, p := range snap.Players {
		pIDs[i] = p.ID
	}
	// Add side hook between 场外把挂位 小林 (pIDs[4]) and A组 主播阿乐 (pIDs[0]) with ratio 1 : 1.5 (100 : 150)
	hk1, err := eng.AddHook(pIDs[4], pIDs[0], 100, 150, false, "场外独立把挂")
	if err != nil {
		t.Fatalf("AddHook hk1 failed: %v", err)
	}
	// Add second cross-team hook 老陈 (A) vs 阿伟 (B) at 1 : 1
	hk2, err := eng.AddHook(pIDs[1], pIDs[2], 100, 100, false, "跨组平手")
	if err != nil {
		t.Fatalf("AddHook hk2 failed: %v", err)
	}

	// Round 1:
	// Main 2+2: A = 40,000 + 35,000 = 75,000 vs B = 38,000 + 41,000 = 79,000 -> B组 wins!
	// Outside 小林 = 61,000 (must NOT be added to A or B!)
	// Hook 1 (1 : 1.5): 小林 61,000 * 1 = 61,000 vs 主播阿乐 40,000 * 1.5 = 60,000 -> 小林 wins!
	// Hook 2 (1 : 1):   老陈 35,000 vs 阿伟 38,000 -> 阿伟 wins!
	r1, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: pIDs[0], RawDamage: 40000},
			{PlayerID: pIDs[1], RawDamage: 35000},
			{PlayerID: pIDs[2], RawDamage: 38000},
			{PlayerID: pIDs[3], RawDamage: 41000},
			{PlayerID: pIDs[4], RawDamage: 61000},
		},
	})
	if err != nil {
		t.Fatalf("SettleManual r1 failed: %v", err)
	}
	if len(r1.Groups) != 2 || len(r1.OutsidePlayers) != 1 || r1.OutsidePlayers[0].Name != "小林" {
		t.Fatalf("expected 2 main groups + 1 outside player 小林, got groups=%d outside=%+v", len(r1.Groups), r1.OutsidePlayers)
	}
	if r1.Groups[0].Label != "B 组" || r1.Groups[0].ScoredDamage != 79000 || r1.TotalRawDamage != 154000 {
		t.Fatalf("expected B组 win 79000 & main totalRaw 154000 (excluding outside 小林), got %+v totalRaw=%d", r1.Groups[0], r1.TotalRawDamage)
	}
	if len(r1.HookResults) != 2 {
		t.Fatalf("expected 2 settled hooks, got %+v", r1.HookResults)
	}
	if r1.HookResults[0].HookID != hk1.ID || r1.HookResults[0].WinnerID != pIDs[4] || r1.HookResults[0].RatioLabel != "1 : 1.5" {
		t.Fatalf("expected hk1 won by 小林 at 1 : 1.5, got %+v", r1.HookResults[0])
	}
	if !strings.Contains(r1.HookResults[0].FormulaText, "61,000") || !strings.Contains(r1.HookResults[0].FormulaText, "60,000") {
		t.Fatalf("expected transparent numeric hook formula, got %q", r1.HookResults[0].FormulaText)
	}
	if r1.HookResults[1].HookID != hk2.ID || r1.HookResults[1].WinnerID != pIDs[2] {
		t.Fatalf("expected hk2 won by 阿伟, got %+v", r1.HookResults[1])
	}

	// Round 2: 主播阿乐 45,000 * 1.5 = 67,500 beats 小林 60,000 * 1 = 60,000 -> hk1 cumulative becomes 1 : 1!
	_, err = eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: pIDs[0], RawDamage: 45000},
			{PlayerID: pIDs[1], RawDamage: 44000},
			{PlayerID: pIDs[2], RawDamage: 30000},
			{PlayerID: pIDs[3], RawDamage: 31000},
			{PlayerID: pIDs[4], RawDamage: 60000},
		},
	})
	if err != nil {
		t.Fatalf("SettleManual r2 failed: %v", err)
	}

	// Exact unrounded ratio comparison check (no rounding bias on 1 : 3 ratio)
	if cmp := CompareHookScores(10000, 100, 100, 3333, 100, 300, false); cmp <= 0 {
		t.Fatalf("expected 10000*100 > 3333*300 (1,000,000 vs 999,900), got %d", cmp)
	}
	if cmp := CompareHookScores(30000, 100, 100, 20000, 100, 150, false); cmp != 0 {
		t.Fatalf("expected exact tie 30000*1 == 20000*1.5, got %d", cmp)
	}

	lb := eng.Snapshot().Leaderboard
	if len(lb.HookEntries) != 2 {
		t.Fatalf("expected 2 hook leaderboard entries, got %+v", lb.HookEntries)
	}
	if lb.HookEntries[0].ScoreLabel != "1 : 1" || lb.HookEntries[0].LeaderText != "双方战平" {
		t.Fatalf("expected hk1 cumulative 1 : 1 tie, got %+v", lb.HookEntries[0])
	}
	if !strings.Contains(lb.LeaderboardText, "今晚独立把挂战绩") {
		t.Fatalf("expected leaderboard text to include hook tally, got:\n%s", lb.LeaderboardText)
	}
}

// 212 needs five people: with four counted players everybody plays for themselves (抓1) without
// any extra setting, and 2+2 stays available when the table picks it on purpose.
func TestFourPlayersWith212PickedPlayEachForThemselves(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "four.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	if snap.Mode != Mode221 || snap.EffectiveMode != ModeSolo {
		t.Fatalf("expected picked 212 to play as 各自为战 with 4 people, got mode=%s effective=%s", snap.Mode, snap.EffectiveMode)
	}
	if len(snap.Groups) != 4 {
		t.Fatalf("4 players must be 4 single groups, got %+v", snap.Groups)
	}
	for _, g := range snap.Groups {
		if len(g.PlayerIDs) != 1 || g.Multiplier != 1 {
			t.Fatalf("expected singles at x1, got %+v", g)
		}
	}
	if !strings.Contains(snap.ModeFormula, "自动各自为战") {
		t.Fatalf("expected the formula to say why, got %q", snap.ModeFormula)
	}
	if err := eng.SetMode(Mode22); err != nil {
		t.Fatal(err)
	}
	snap = eng.Snapshot()
	if snap.EffectiveMode != Mode22 || len(snap.Groups) != 2 || len(snap.Groups[0].PlayerIDs) != 2 || len(snap.Groups[1].PlayerIDs) != 2 {
		t.Fatalf("2+2 picked on purpose must stay 2v2 with 4 people, got effective=%s groups=%+v", snap.EffectiveMode, snap.Groups)
	}
}

func TestDemo22PresetCompliantAndValid(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "demo22.json"))
	if err := eng.LoadDemoPreset("2+2"); err != nil {
		t.Fatalf("LoadDemoPreset(2+2) failed: %v", err)
	}
	snap := eng.Snapshot()
	if snap.Mode != Mode22 || len(snap.Hooks) < 1 || snap.ActiveRound == nil || len(snap.ActiveRound.HookResults) < 1 {
		t.Fatalf("expected rich 2+2 demo preset with settled hooks, got mode=%s hooks=%d", snap.Mode, len(snap.Hooks))
	}
	forbidden := []string{"赌", "下注", "转账", "牧场", "买马", "底注", "鸡", "羊", "牛", "红包", "抽水", "筹码"}
	combined := snap.ActiveRound.ReportText + "\n" + snap.Leaderboard.LeaderboardText + "\n" + snap.ModeFormula
	for _, bad := range forbidden {
		if strings.Contains(combined, bad) {
			t.Fatalf("2+2 demo contains forbidden term %q:\n%s", bad, combined)
		}
	}
}

func TestReloadPreservesCustomSwappedAndLockedGroups(t *testing.T) {
	store := filepath.Join(t.TempDir(), "persist_groups.json")
	eng := NewEngine(store)
	eng.SetSeed(42)
	if err := eng.SetManualRoster([]string{"主播A", "好友B", "好友C", "好友D", "场外E"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode22); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	// 1. Swap 主播A (group A) with 场外E (group OUT), then reload: swapped groups MUST survive!
	if err := eng.SwapPlayers(snap.Players[0].ID, snap.Players[4].ID); err != nil {
		t.Fatalf("SwapPlayers failed: %v", err)
	}
	reloadedSwap := NewEngine(store)
	rsSwap := reloadedSwap.Snapshot()
	if len(rsSwap.Groups) != 3 || rsSwap.Groups[2].ID != "OUT" || len(rsSwap.Groups[2].PlayerIDs) != 1 || rsSwap.Groups[2].PlayerIDs[0] != snap.Players[0].ID {
		t.Fatalf("expected swapped OUT group to still contain 主播A after reload, got %+v", rsSwap.Groups)
	}
	if rsSwap.Groups[0].PlayerIDs[0] != snap.Players[4].ID {
		t.Fatalf("expected group A[0] to still be 场外E after reload, got %+v", rsSwap.Groups[0])
	}

	// 2. Shuffle & lock groups, then reload: shuffled group order & GroupsLocked=true MUST survive!
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatalf("ShuffleGroups failed: %v", err)
	}
	shuffledSnap := eng.Snapshot()
	reloadedLocked := NewEngine(store)
	rsLocked := reloadedLocked.Snapshot()
	if !rsLocked.GroupsLocked {
		t.Fatal("expected GroupsLocked=true preserved after disk reload")
	}
	if len(rsLocked.Groups) != len(shuffledSnap.Groups) {
		t.Fatalf("expected %d groups after reload, got %d", len(shuffledSnap.Groups), len(rsLocked.Groups))
	}
	for i := range shuffledSnap.Groups {
		if strings.Join(rsLocked.Groups[i].PlayerIDs, ",") != strings.Join(shuffledSnap.Groups[i].PlayerIDs, ",") {
			t.Fatalf("group %d changed across disk reload: before=%v after=%v", i, shuffledSnap.Groups[i].PlayerIDs, rsLocked.Groups[i].PlayerIDs)
		}
	}
}

func TestCustomizedDefaultSlotsSurviveLCUIngestWithoutWipingNamesOrHooks(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "custom_slots.json"))
	// Streamer renames default slot_1..slot_4 inline, excludes slot_5, and adds a side hook
	if err := eng.RenamePlayer("slot_1", "主播大司马"); err != nil {
		t.Fatal(err)
	}
	if err := eng.RenamePlayer("slot_2", "好友姿态"); err != nil {
		t.Fatal(err)
	}
	if err := eng.RenamePlayer("slot_3", "好友严君泽"); err != nil {
		t.Fatal(err)
	}
	if err := eng.RenamePlayer("slot_4", "好友水晶哥"); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetPlayerExcluded("slot_5", true); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.AddHook("slot_1", "slot_2", 100, 150, false, "主播把挂"); err != nil {
		t.Fatal(err)
	}

	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "CUSTOM_SLOT_G1",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "r1", SummonerName: "RiotName1#1111", ChampionName: "杰斯", Damage: 60000},
			{PUUID: "r2", SummonerName: "RiotName2#2222", ChampionName: "卡莎", Damage: 35000},
			{PUUID: "r3", SummonerName: "RiotName3#3333", ChampionName: "拉克丝", Damage: 40000},
			{PUUID: "r4", SummonerName: "RiotName4#4444", ChampionName: "布隆", Damage: 25000},
			{PUUID: "r5", SummonerName: "", ChampionName: "卡莎", Damage: 50000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	if snap.Players[0].ID != "slot_1" || snap.Players[0].Name != "主播大司马" {
		t.Fatalf("customized default slots must NOT be wiped by LCU ingest, got %+v", snap.Players[0])
	}
	if len(snap.Hooks) != 1 || len(rr.HookResults) != 1 || rr.HookResults[0].PlayerAName != "主播大司马" {
		t.Fatalf("expected side hook on customized slots to stay intact & settle, got hooks=%+v res=%+v", snap.Hooks, rr.HookResults)
	}
	// Anonymous unmatched 5th stranger must NOT show bare champion name "卡莎"
	if len(rr.ExcludedNames) == 0 {
		t.Fatalf("expected excluded names recorded, got %+v", rr.ExcludedNames)
	}
	for _, ex := range rr.ExcludedNames {
		if ex == "卡莎" {
			t.Fatalf("unmatched anonymous stranger must not fall back to bare champion name '卡莎', got %+v", rr.ExcludedNames)
		}
	}
}

func TestAnonymousStrangerNeverStealsFriendNameInTeamResolve(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "anon_stranger.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "f1", DisplayName: "好友1", IsLeader: true},
			{PUUID: "f2", DisplayName: "好友2"},
			{PUUID: "f3", DisplayName: "好友3"},
			{PUUID: "f4", DisplayName: "好友4"},
		},
	})
	if err := eng.RenamePlayer("f3", "主播三号"); err != nil {
		t.Fatal(err)
	}

	// 4 friends + 1 anonymous stranger at Floor 3 (streamer privacy hides stranger's name, while f3 is at Floor 4!)
	tel := cloud.LiveTelemetryPayload{
		Active: true,
		Phase:  "ChampSelect",
		Players: []cloud.LiveTelemetryPlayer{
			{SummonerName: "好友1#1111", ChampionName: "杰斯", Floor: 1},
			{SummonerName: "好友2#2222", ChampionName: "卡莎", Floor: 2},
			{SummonerName: "", ChampionName: "吉格斯", Floor: 3}, // anonymous stranger at floor 3!
			{SummonerName: "好友3#3333", ChampionName: "泽丽", Floor: 4},
			{SummonerName: "好友4#4444", ChampionName: "拉克丝", Floor: 5},
		},
	}
	eng.ApplyAliasesToLiveTelemetry(&tel)
	if tel.Players[3].SummonerName != "主播三号" {
		t.Fatalf("expected f3 at floor 4 to resolve to 主播三号, got %q", tel.Players[3].SummonerName)
	}
	if strings.Contains(tel.Players[2].SummonerName, "主播三号") || strings.Contains(tel.Players[2].SummonerName, "好友3") {
		t.Fatalf("anonymous stranger at floor 3 must NEVER steal friend #3's name, got %q", tel.Players[2].SummonerName)
	}
	if !strings.Contains(tel.Players[2].SummonerName, "路人") {
		t.Fatalf("expected anonymous 5th stranger labeled as 路人, got %q", tel.Players[2].SummonerName)
	}
}

func TestExcludePlayerFromRoundPreservesHistoricalGroupsFactorsHooksAndOutsideBannedAugments(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "hist_exclude.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁", "路人戊"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	ids := make([]string, 5)
	for i, p := range snap.Players {
		ids[i] = p.ID
	}
	// 212 by seat: A=[甲,乙] B=[丙]x2 C=[丁,路人戊]. Swap 乙 and 丁 by hand -> A=[甲,丁] B=[丙] C=[乙,路人戊].
	if err := eng.SwapPlayers(ids[1], ids[3]); err != nil {
		t.Fatal(err)
	}
	hk, err := eng.AddHook(ids[0], ids[1], 100, 100, false, "R1把挂")
	if err != nil {
		t.Fatal(err)
	}
	// Round 1: A=甲40k+丁25k=65k, B=丙30k*2=60k, C=乙50k+戊45k=95k -> C first, B last.
	r1, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "HIST_G1",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "甲", Damage: 40000},
			{SummonerName: "乙", Damage: 50000},
			{SummonerName: "丙", Damage: 30000},
			{SummonerName: "丁", Damage: 25000},
			{SummonerName: "路人戊", Damage: 45000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Mode != Mode221 || len(r1.Groups) != 3 || r1.Groups[0].ID != "C" || r1.Groups[2].ID != "B" {
		t.Fatalf("expected the swapped 212 to settle C first and B last, got %+v", r1.Groups)
	}

	// After round 1 the hook ratio and 甲's factor change: round 1 must keep what it was played with.
	noteChanged := "改后比例"
	if _, err := eng.UpdateHook(hk.ID, ids[0], ids[1], 200, 100, nil, nil, &noteChanged); err != nil {
		t.Fatal(err)
	}
	v, err := eng.StartFactorVote(ids[0], 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, voter := range v.Voters {
		res, err := eng.CastVote(voter.PlayerID, true)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status == VoteApproved {
			break
		}
	}

	// 路人戊 was a stranger after all: without him four people are left, who play for themselves.
	rebuilt, err := eng.ExcludePlayerFromRound(r1.ID, ids[4])
	if err != nil {
		t.Fatalf("ExcludePlayerFromRound failed: %v", err)
	}
	if rebuilt.Mode != ModeSolo || rebuilt.PickedMode != Mode221 || len(rebuilt.Groups) != 4 {
		t.Fatalf("expected 4 people left to play 各自为战, got mode=%s picked=%s groups=%+v", rebuilt.Mode, rebuilt.PickedMode, rebuilt.Groups)
	}
	wantOrder := []string{"乙", "甲", "丙", "丁"}
	wantScore := []int64{50000, 40000, 30000, 25000} // 甲 keeps round 1's 1.0x, not the new 2.0x
	for i, g := range rebuilt.Groups {
		if g.Players[0].Name != wantOrder[i] || g.ScoredDamage != wantScore[i] {
			t.Fatalf("place %d: expected %s %d, got %s %d (%+v)", i+1, wantOrder[i], wantScore[i], g.Players[0].Name, g.ScoredDamage, rebuilt.Groups)
		}
	}
	// Historical hook keeps round 1's 1:1 ratio (乙 wins 50k > 40k), not the current 2:1 (甲 80k > 50k).
	if len(rebuilt.HookResults) != 1 || rebuilt.HookResults[0].WinnerID != ids[1] || rebuilt.HookResults[0].RatioLabel != "1 : 1" {
		t.Fatalf("expected historical R1 hook preserved at 1:1 with 乙 winning, got %+v", rebuilt.HookResults)
	}
	// 抓1: 丁 is last and gives each of the other three one 主盘; the hook costs 甲 one 挂包.
	unitsFrom := map[string]int{}
	for _, ln := range rebuilt.Ledger {
		unitsFrom[ln.FromName] += ln.Amount
	}
	if unitsFrom["丁"] != 300 || unitsFrom["甲"] != 100 || len(rebuilt.Ledger) != 4 {
		t.Fatalf("expected 丁 -3 主盘 and 甲 -1 挂包, got %+v", rebuilt.Ledger)
	}

	// Restoring him brings back exactly the hand-swapped 212.
	restored, err := eng.RestorePlayerToRound(r1.ID, ids[4])
	if err != nil {
		t.Fatalf("RestorePlayerToRound failed: %v", err)
	}
	members := map[string]string{}
	for _, g := range restored.Groups {
		names := make([]string, 0, 2)
		for _, p := range g.Players {
			names = append(names, p.Name)
		}
		members[g.ID] = strings.Join(names, ",")
	}
	if restored.Mode != Mode221 || members["A"] != "甲,丁" || members["B"] != "丙" || members["C"] != "乙,路人戊" {
		t.Fatalf("expected the swapped 212 back (A=甲,丁 B=丙 C=乙,路人戊), got mode=%s %v", restored.Mode, members)
	}
	if len(restored.LayoutsBeforeExclude) != 0 {
		t.Fatalf("restoring must consume the remembered layout, got %+v", restored.LayoutsBeforeExclude)
	}
}

func TestEditHookOpponentsAndSwapNeverCorruptsHistoricalLeaderboardWins(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "hook_edit_lb.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁"}, 0); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	p1, p2, p3, p4 := snap.Players[0].ID, snap.Players[1].ID, snap.Players[2].ID, snap.Players[3].ID

	hk, err := eng.AddHook(p1, p2, 100, 100, false, "单挑")
	if err != nil {
		t.Fatal(err)
	}
	// Round 1: 乙 beats 甲
	if _, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: p1, RawDamage: 30000},
			{PlayerID: p2, RawDamage: 45000},
			{PlayerID: p3, RawDamage: 35000},
			{PlayerID: p4, RawDamage: 20000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Swap A/B on the SAME pair (p2 vs p1): 乙's historical win MUST still belong to 乙 (now WinsA=1, WinsB=0)!
	noteSwap := "对调后"
	if _, err := eng.UpdateHook(hk.ID, p2, p1, 100, 100, nil, nil, &noteSwap); err != nil {
		t.Fatal(err)
	}
	lbSwap := eng.Snapshot().Leaderboard
	if len(lbSwap.HookEntries) != 1 || lbSwap.HookEntries[0].PlayerAID != p2 || lbSwap.HookEntries[0].WinsA != 1 || lbSwap.HookEntries[0].WinsB != 0 || lbSwap.HookEntries[0].Draws != 0 {
		t.Fatalf("swapping hook A/B must attribute historical win to 乙 (WinsA=1), got %+v", lbSwap.HookEntries)
	}

	// Now edit hook opponents from p2 vs p1 -> p1 vs p3 and play Round 2 where 丙 beats 甲!
	noteOpp := "换对手"
	if _, err := eng.UpdateHook(hk.ID, p1, p3, 100, 100, nil, nil, &noteOpp); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: p1, RawDamage: 25000},
			{PlayerID: p2, RawDamage: 30000},
			{PlayerID: p3, RawDamage: 50000},
			{PlayerID: p4, RawDamage: 20000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	lb := eng.Snapshot().Leaderboard
	if len(lb.HookEntries) != 2 {
		t.Fatalf("editing opponents must keep 2 separate matchup entries without turning historical wins into draws, got %+v", lb.HookEntries)
	}
	for _, he := range lb.HookEntries {
		if he.Draws != 0 {
			t.Fatalf("no historical win should be miscounted as a draw: %+v", he)
		}
	}
}

func TestSoloLobbyStaysDecoupledFromPulledHistoryAndUpdatesLive(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "solo_pull_decoupled.json")
	eng := NewEngine(storePath)

	// 1. User sits alone in an ARAM lobby
	soloMe := &lcu.LobbySnapshot{
		QueueID:  450,
		GameMode: "ARAM",
		MapID:    12,
		Members: []lcu.LobbyMember{
			{PUUID: "me-puuid", SummonerID: 17555783049, GameName: "鹿渊迢迢", DisplayName: "鹿渊迢迢", TagLine: "46381", IsLeader: true},
		},
	}
	eng.SyncLobbyMembers(soloMe)
	if len(eng.Snapshot().Players) != 1 {
		t.Fatalf("expected 1 solo player initially, got %d", len(eng.Snapshot().Players))
	}

	// 2. User pulls their latest 5-player Hextech ARAM game -> Round 1 has 5 players, Tab 0 stays honestly at 1!
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "301097254101",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "f1", SummonerName: "给你一jio要么#57636", ChampionName: "战争之影", Damage: 48272},
			{PUUID: "f2", SummonerName: "毒一样得男人#37077", ChampionName: "探险家", Damage: 24214},
			{PUUID: "f3", SummonerName: "愿梦中唯有暮光i#45329", ChampionName: "武器大师", Damage: 37934},
			{PUUID: "me-puuid", SummonerName: "鹿渊迢迢#46381", ChampionName: "含羞蓓蕾", Damage: 67989},
			{PUUID: "f5", SummonerName: "无敌提莫队长#94578", ChampionName: "荣耀行刑官", Damage: 34223},
		},
	}, IngestOptions{Historical: true})
	if err != nil || rr == nil {
		t.Fatalf("ApplyMatchIngestWithOptions failed: %v", err)
	}
	if len(eng.Snapshot().Players) != 1 {
		t.Fatalf("Tab 0 live solo lobby must NOT be overwritten to 5 players on historical import, got %d", len(eng.Snapshot().Players))
	}

	// 3. Reload from disk -> Tab 0 still reflects real 1-person lobby (no legacy 5-player ghost self-heal!)
	reloaded := NewEngine(storePath)
	if got := len(reloaded.Snapshot().Players); got != 1 {
		t.Fatalf("reloaded engine must keep honest 1-player lobby, got %d", got)
	}

	// 4. A friend joins the lobby -> real multiplayer lobby updates Tab 0 to 2 players!
	duoLobby := &lcu.LobbySnapshot{
		QueueID:  2400,
		GameMode: "KIWI",
		MapID:    12,
		Members: []lcu.LobbyMember{
			{PUUID: "me-puuid", GameName: "鹿渊迢迢", DisplayName: "鹿渊迢迢", IsLeader: true},
			{PUUID: "f3", GameName: "愿梦中唯有暮光i", DisplayName: "愿梦中唯有暮光i"},
		},
	}
	if !reloaded.SyncLobbyMembers(duoLobby) {
		t.Fatal("2-player lobby must update roster")
	}
	if got := len(reloaded.Snapshot().Players); got != 2 {
		t.Fatalf("expected 2 players after friend joined, got %d", got)
	}

	// 5. Leaving the lobby clears Tab 0 LCU roster cleanly!
	if !reloaded.ClearLiveLobby() {
		t.Fatal("ClearLiveLobby must clear LCU roster on lobby exit")
	}
	if got := len(reloaded.Snapshot().Players); got != 0 {
		t.Fatalf("expected 0 players after leaving lobby, got %d", got)
	}

	// 6. Account switch into solo lobby shows the new account alone
	otherSolo := &lcu.LobbySnapshot{
		QueueID:  450,
		GameMode: "ARAM",
		MapID:    12,
		Members: []lcu.LobbyMember{
			{PUUID: "other-acc", GameName: "新登录小号", DisplayName: "新登录小号", IsLeader: true},
		},
	}
	if !eng.SyncLobbyMembers(otherSolo) {
		t.Fatal("different account solo lobby should update Tab 0")
	}
	if snap := eng.Snapshot(); len(snap.Players) != 1 || snap.Players[0].PUUID != "other-acc" {
		t.Fatalf("expected new account solo roster, got %+v", snap.Players)
	}
}

func TestRecomputeRoundSwitchesModesAndAutoCompletesSingleRoundPackageHooks(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "recompute_hooks.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁", "戊"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	snap0 := eng.Snapshot()
	ids := make([]string, 5)
	for i, p := range snap0.Players {
		ids[i] = p.ID
	}

	// Settle Round 1 under 212 by seat: A=甲60k+乙10k=70k wins, C=丁25k+戊40k=65k, B=丙20k*2=40k last
	r1, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: ids[0], RawDamage: 60000}, // 甲 highest individual
			{PlayerID: ids[1], RawDamage: 10000},
			{PlayerID: ids[2], RawDamage: 20000},
			{PlayerID: ids[3], RawDamage: 25000},
			{PlayerID: ids[4], RawDamage: 40000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Mode != Mode221 || len(r1.WinnerLabels) != 1 || r1.WinnerLabels[0] != "A 组" {
		t.Fatalf("expected A 组 to win in 212, got mode=%s winners=%v", r1.Mode, r1.WinnerLabels)
	}

	// Switch Round 1 to 个人赛 (solo) -> 甲 (60,000) MUST win and Tab 0 mode must sync to solo!
	r1Solo, err := eng.RecomputeRound(r1.ID, ModeSolo, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r1Solo.Mode != ModeSolo || len(r1Solo.SoloRanking) != 5 || r1Solo.SoloRanking[0].Player.Name != "甲" {
		t.Fatalf("expected 甲 #1 in solo recompute, got mode=%s ranking=%+v", r1Solo.Mode, r1Solo.SoloRanking)
	}
	if eng.Mode() != ModeSolo {
		t.Fatalf("expected live mode synced to solo, got %s", eng.Mode())
	}
	if lb := eng.Snapshot().Leaderboard; lb.TopWinnerName != "甲" || lb.TopWinnerWins != 1 {
		t.Fatalf("leaderboard must reflect solo recompute winner 甲, got %+v", lb)
	}

	// Add 1 persistent 把挂 (甲 vs 乙, 1:1) AND 1 single-round 单局挂包 (丙 vs 丁, 1:1)
	persistHk, err := eng.AddHookWithOptions(ids[0], ids[1], 100, 100, false, false, "长期把挂")
	if err != nil {
		t.Fatal(err)
	}
	pkgHk, err := eng.AddHookWithOptions(ids[2], ids[3], 100, 100, false, true, "单局挂包")
	if err != nil {
		t.Fatal(err)
	}

	// Recompute Round 1 into 2+2 with syncCurrentHooks=true -> A(70k) beats B(45k), 戊 is OUT, both hooks evaluated,
	// AND single-round package must immediately auto-deactivate so it is NEVER double-charged in Round 2!
	r1TwoTwo, err := eng.RecomputeRound(r1.ID, Mode22, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if r1TwoTwo.Mode != Mode22 || len(r1TwoTwo.OutsidePlayers) != 1 || len(r1TwoTwo.HookResults) != 2 {
		t.Fatalf("expected 2+2 with 1 outside + 2 hook results, got mode=%s out=%d hooks=%d",
			r1TwoTwo.Mode, len(r1TwoTwo.OutsidePlayers), len(r1TwoTwo.HookResults))
	}
	if !r1TwoTwo.HookResults[1].SingleRound {
		t.Fatalf("expected second hook result marked SingleRound=true, got %+v", r1TwoTwo.HookResults[1])
	}
	var pActiveAfterRecompute, pkgActiveAfterRecompute bool
	for _, h := range eng.Snapshot().Hooks {
		if h.ID == persistHk.ID {
			pActiveAfterRecompute = h.Active
		}
		if h.ID == pkgHk.ID {
			pkgActiveAfterRecompute = h.Active
		}
	}
	if !pActiveAfterRecompute || pkgActiveAfterRecompute {
		t.Fatalf("after RecomputeRound(syncCurrentHooks=true), persistent hook must stay active (%v) and single-round package must auto-deactivate (%v)",
			pActiveAfterRecompute, pkgActiveAfterRecompute)
	}

	// Re-arm a fresh single-round package for Round 2 (e.g. clicking "再挂一局") and verify SettleManual settles BOTH and auto-deactivates it again.
	rearmed := true
	if _, err := eng.UpdateHookWithOptions(pkgHk.ID, "", "", 0, 0, nil, nil, &rearmed, nil); err != nil {
		t.Fatal(err)
	}
	r2, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: ids[0], RawDamage: 30000},
			{PlayerID: ids[1], RawDamage: 35000},
			{PlayerID: ids[2], RawDamage: 40000},
			{PlayerID: ids[3], RawDamage: 20000},
			{PlayerID: ids[4], RawDamage: 25000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.HookResults) != 2 {
		t.Fatalf("expected both hooks settled in Round 2 after re-arming, got %d", len(r2.HookResults))
	}
	var pActive, pkgActive bool
	for _, h := range eng.Snapshot().Hooks {
		if h.ID == persistHk.ID {
			pActive = h.Active
		}
		if h.ID == pkgHk.ID {
			pkgActive = h.Active
		}
	}
	if !pActive || pkgActive {
		t.Fatalf("persistent hook must stay active (%v) and single-round package must auto-deactivate (%v)", pActive, pkgActive)
	}
}

func TestPulledConsecutiveMatchesWithDifferentRandomTeammatesNeverMisattributeBannedAugments(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "diff_strangers.json"))
	// Real 2-friend lobby on Tab 0
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "me", GameName: "鹿渊迢迢", DisplayName: "鹿渊迢迢", TagLine: "46381", IsLeader: true},
			{PUUID: "fr", GameName: "愿梦中唯有暮光i", DisplayName: "愿梦中唯有暮光i", TagLine: "45329"},
		},
	})
	// Add a hook between the two returning friends (me vs fr)
	if _, err := eng.AddHook("me", "fr", 100, 100, false, "好友把挂"); err != nil {
		t.Fatal(err)
	}
	// Pull Game 1 (me + friend + 3 strangers A/B/C)
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G1",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "鹿渊迢迢#46381", Damage: 50000},
			{PUUID: "fr", SummonerName: "愿梦中唯有暮光i#45329", Damage: 40000},
			{PUUID: "s1", SummonerName: "给你一jio要么#57636", Damage: 30000},
			{PUUID: "s2", SummonerName: "毒一样得男人#37077", Damage: 25000},
			{PUUID: "s3", SummonerName: "无敌提莫队长#94578", Damage: 20000},
		},
	}, IngestOptions{Historical: true}); err != nil {
		t.Fatal(err)
	}

	// Pull Game 2 (me + friend + 3 NEW strangers, one picked banned augment 1310 小丑学院)
	r2, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "G2",
		MatchOutcome: "loss",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "鹿渊迢迢#46381", Damage: 51396},
			{PUUID: "fr", SummonerName: "愿梦中唯有暮光i#45329", Damage: 42000},
			{PUUID: "lin", SummonerName: "天上掉下个琳妹妹#11111", Damage: 35000, Augments: []int{1310}},
			{PUUID: "n2", SummonerName: "新队友二#22222", Damage: 28000},
			{PUUID: "n3", SummonerName: "新队友三#33333", Damage: 22000},
		},
		BannedAugmentsDetected: []cloud.BannedAugmentHit{
			{SummonerName: "天上掉下个琳妹妹#11111", PUUID: "lin", AugmentID: 1310, CNName: "小丑学院"},
		},
	}, IngestOptions{Historical: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.BannedAugments) != 1 || r2.BannedAugments[0].SummonerName != "天上掉下个琳妹妹" {
		t.Fatalf("banned augment must be attributed to 天上掉下个琳妹妹, got %+v", r2.BannedAugments)
	}
	if len(r2.HookResults) != 1 || r2.HookResults[0].PlayerAID != "me" || r2.HookResults[0].PlayerBID != "fr" {
		t.Fatalf("hook between returning friends must survive and settle in Game 2, got %+v", r2.HookResults)
	}
}

func TestLegacyOnePlayerSessionDoesNotSelfHealGhostsAndSupportsTab1RoundOperations(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "legacy_v200.json")
	// Simulate legacy session: mode=solo, live lobby has 1 player, history has 5-player Round 1
	legacyJSON := `{
		"mode": "solo",
		"rosterSource": "lcu",
		"players": [
			{"id":"11111111-1111-1111-1111-111111111111","puuid":"11111111-1111-1111-1111-111111111111","name":"鹿渊迢迢","gameName":"鹿渊迢迢","tagLine":"46381","isHost":true,"factor":100}
		],
		"groups": [{"id":"P1","label":"鹿渊迢迢","multiplier":1,"playerIds":["11111111-1111-1111-1111-111111111111"]}],
		"history": [{
			"id": "round_1",
			"roundNumber": 1,
			"gameId": "301097254101",
			"queueName": "海克斯大乱斗",
			"mode": "2+2+1",
			"durationSec": 1000,
			"groups": [
				{"id":"A","label":"A 组","multiplier":1,"players":[
					{"playerId":"11111111-1111-1111-1111-111111111111","name":"鹿渊迢迢","rawDamage":50000,"personalFactor":100,"groupMultiplier":1,"scoredDamage":50000},
					{"playerId":"22222222-2222-2222-2222-222222222222","name":"队友乙","rawDamage":40000,"personalFactor":100,"groupMultiplier":1,"scoredDamage":40000}
				]},
				{"id":"B","label":"B 组","multiplier":1,"players":[
					{"playerId":"33333333-3333-3333-3333-333333333333","name":"队友丙","rawDamage":35000,"personalFactor":100,"groupMultiplier":1,"scoredDamage":35000},
					{"playerId":"44444444-4444-4444-4444-444444444444","name":"路人丁","rawDamage":20000,"personalFactor":100,"groupMultiplier":1,"scoredDamage":20000}
				]},
				{"id":"C","label":"C 组","multiplier":2,"players":[
					{"playerId":"55555555-5555-5555-5555-555555555555","name":"队友戊","rawDamage":45000,"personalFactor":100,"groupMultiplier":2,"scoredDamage":90000}
				]}
			]
		}]
	}`
	if err := os.WriteFile(storePath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(storePath)
	snap := eng.Snapshot()
	// Tab 0 MUST stay honestly at 1 solo player (NO selfHealRosterFromHistoryLocked pulling 5 ghosts!)
	if len(snap.Players) != 1 || snap.Players[0].Name != "鹿渊迢迢" {
		t.Fatalf("1-player session must NOT self-heal 5 historical ghosts onto Tab 0, got %+v", snap.Players)
	}
	// Even while sitting alone on Tab 0, Tab 1 round operations work seamlessly in-place:
	// 1. Add a round hook directly on Round 1
	rrHook, err := eng.AddRoundHook("round_1", "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", 100, 100, false, true, "补挂单局")
	if err != nil || len(rrHook.HookResults) != 1 || rrHook.HookResults[0].WinnerName != "鹿渊迢迢" {
		t.Fatalf("AddRoundHook while solo on Tab 0 failed: err=%v rr=%+v", err, rrHook)
	}
	// 2. Exclude 路人丁 from Round 1 -> saves full SettledPlayer in ExcludedPlayers
	rr, err := eng.ExcludePlayerFromRound("round_1", "44444444-4444-4444-4444-444444444444")
	if err != nil {
		t.Fatalf("ExcludePlayerFromRound failed: %v", err)
	}
	if len(rr.ExcludedNames) != 1 || rr.ExcludedNames[0] != "路人丁" || len(rr.ExcludedPlayers) != 1 || rr.ExcludedPlayers[0].RawDamage != 20000 {
		t.Fatalf("expected 路人丁 recorded in ExcludedNames and ExcludedPlayers with 20000 dmg, got names=%+v players=%+v", rr.ExcludedNames, rr.ExcludedPlayers)
	}
	// 3. Restore 路人丁 losslessly back into Round 1!
	restored, err := eng.RestorePlayerToRound("round_1", "44444444-4444-4444-4444-444444444444")
	if err != nil {
		t.Fatalf("RestorePlayerToRound failed: %v", err)
	}
	if len(restored.ExcludedPlayers) != 0 || len(restored.ExcludedNames) != 0 {
		t.Fatalf("expected restored round to have 0 excluded players, got %+v / %+v", restored.ExcludedPlayers, restored.ExcludedNames)
	}
}

func TestExcludeHistoricalOffRosterPlayerPreservesSingleRoundHookAndOtherTeammates(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "hist_exclude.json"))
	// Game 1: me + f1 + f2 + s1 + s2 with a single-round package between me & f1 added in-place on Round 1
	if _, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "H1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "我", Damage: 50000},
			{PUUID: "f1", SummonerName: "友一", Damage: 40000},
			{PUUID: "f2", SummonerName: "友二", Damage: 35000},
			{PUUID: "s1", SummonerName: "路一", Damage: 25000},
			{PUUID: "s2", SummonerName: "路二", Damage: 15000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	r1ID := eng.Snapshot().History[0].ID
	if _, err := eng.AddRoundHook(r1ID, "me", "f1", 100, 100, false, true, "第一局挂包"); err != nil {
		t.Fatal(err)
	}

	// Game 2 with completely different teammates
	if _, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "H2", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "我", Damage: 42000},
			{PUUID: "f1", SummonerName: "友一", Damage: 38000},
			{PUUID: "n1", SummonerName: "新三", Damage: 31000},
			{PUUID: "n2", SummonerName: "新四", Damage: 29000},
			{PUUID: "n3", SummonerName: "新五", Damage: 21000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Now inspect Game 1 and exclude off-roster stranger s2 -> must succeed, keep f2 & s1, AND preserve SingleRound=true on the hook!
	rebuilt, err := eng.ExcludePlayerFromRound(r1ID, "s2")
	if err != nil {
		t.Fatalf("ExcludePlayerFromRound on historical off-roster player failed: %v", err)
	}
	count := 0
	for _, g := range rebuilt.Groups {
		count += len(g.Players)
	}
	if count != 4 {
		t.Fatalf("expected 4 remaining players in historical Round 1, got %d", count)
	}
	if len(rebuilt.HookResults) != 1 || !rebuilt.HookResults[0].SingleRound {
		t.Fatalf("historical single-round hook flag must survive ExcludePlayerFromRound, got %+v", rebuilt.HookResults)
	}
}

func TestLeaderboardSeparatesPersistentHookAndSingleRoundPackageForSamePair(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "dual_hooks.json"))
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙", "丁", "戊"}, 0); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 5)
	for i, p := range eng.Snapshot().Players {
		ids[i] = p.ID
	}
	if _, err := eng.AddHookWithOptions(ids[0], ids[1], 100, 100, false, false, "持续把挂"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.AddHookWithOptions(ids[0], ids[1], 100, 150, false, true, "单局挂包"); err != nil {
		t.Fatal(err)
	}
	_, err := eng.SettleManual(ManualSettleInput{
		Players: []ManualSettlePlayer{
			{PlayerID: ids[0], RawDamage: 40000},
			{PlayerID: ids[1], RawDamage: 30000}, // 1:1 甲 wins; 1:1.5 乙(45000) wins!
			{PlayerID: ids[2], RawDamage: 25000},
			{PlayerID: ids[3], RawDamage: 20000},
			{PlayerID: ids[4], RawDamage: 15000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	lb := eng.Snapshot().Leaderboard
	if len(lb.HookEntries) != 2 {
		t.Fatalf("expected 2 distinct hook leaderboard entries (persistent vs single-round), got %+v", lb.HookEntries)
	}
	if lb.HookEntries[0].SingleRound == lb.HookEntries[1].SingleRound {
		t.Fatalf("expected one persistent and one single-round entry, got %+v", lb.HookEntries)
	}
}

func TestRecomputePreservesCustomGroupsWithExcludedStrangerAndSingleSideCustomPreservesMode(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "custom_and_excluded.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p1", GameName: "一", DisplayName: "一", IsLeader: true},
			{PUUID: "p2", GameName: "二", DisplayName: "二"},
			{PUUID: "p3", GameName: "三", DisplayName: "三"},
			{PUUID: "p4", GameName: "四", DisplayName: "四"},
			{PUUID: "p5", GameName: "路人五", DisplayName: "路人五"},
		},
	})
	if err := eng.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	// Single-sided 5-player custom game must NOT force ModeCustom10
	r1, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:       "lcu",
		GameID:       "CUSTOM5",
		MatchOutcome: "custom",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "一", Team10p: "blue", Damage: 50000},
			{PUUID: "p2", SummonerName: "二", Team10p: "blue", Damage: 40000},
			{PUUID: "p3", SummonerName: "三", Team10p: "blue", Damage: 35000},
			{PUUID: "p4", SummonerName: "四", Team10p: "blue", Damage: 30000},
			{PUUID: "p5", SummonerName: "路人五", Team10p: "blue", Damage: 15000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if eng.Mode() != ModeSolo || r1.Mode != ModeSolo {
		t.Fatalf("single-side 5p custom game must keep user mode solo, got live=%s round=%s", eng.Mode(), r1.Mode)
	}
	// Exclude stranger p5, switch to Mode22, swap p1 with p3 so A=[p3,p2], B=[p1,p4]
	if _, err := eng.ExcludePlayerFromRound(r1.ID, "p5"); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(Mode22); err != nil {
		t.Fatal(err)
	}
	if err := eng.SwapPlayers("p1", "p3"); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := eng.RecomputeRound(r1.ID, Mode22, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// With A=[p3(35k),p2(40k)]=75k and B=[p1(50k),p4(30k)]=80k, B must win (whereas default A=[p1,p2]=90k would have A win)!
	if len(rebuilt.WinnerLabels) != 1 || rebuilt.WinnerLabels[0] != "B 组" {
		t.Fatalf("expected custom swapped groups preserved with B 组 winning (80k vs 75k), got winners=%v groups=%+v",
			rebuilt.WinnerLabels, rebuilt.Groups)
	}
}

func TestSwitchAccountStoragePreservesActiveDemoAndRestoresRealAccount(t *testing.T) {
	dir := t.TempDir()
	accPath := filepath.Join(dir, "acc_real.json")
	remarksPath := filepath.Join(dir, "remarks.json")

	// Seed a real account with 1 persisted round on disk.
	seed := NewEngineWithOptions(EngineOptions{
		AccountID:   "real_acc_1",
		StoragePath: accPath,
		RemarksPath: remarksPath,
	})
	if err := seed.SetManualRoster([]string{"迷离之道", "冰块哥", "石页", "炫神", "酱油瓶"}, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.SettleManual(ManualSettleInput{
		QueueName: "海克斯大乱斗",
		Players: []ManualSettlePlayer{
			{PlayerID: seed.Snapshot().Players[0].ID, RawDamage: 50000},
			{PlayerID: seed.Snapshot().Players[1].ID, RawDamage: 30000},
			{PlayerID: seed.Snapshot().Players[2].ID, RawDamage: 60000},
			{PlayerID: seed.Snapshot().Players[3].ID, RawDamage: 40000},
			{PlayerID: seed.Snapshot().Players[4].ID, RawDamage: 20000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate launching with --demo while LCU connects and triggers SwitchAccountStorage.
	eng := NewEngine(filepath.Join(dir, "manual.json"))
	if err := eng.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	eng.OpenDemoVote()
	eng.SwitchAccountStorage("real_acc_1", accPath, remarksPath, true)

	snapDemo := eng.Snapshot()
	if !snapDemo.IsDemo || len(snapDemo.History) == 0 || snapDemo.ActiveVote == nil {
		t.Fatalf("SwitchAccountStorage must preserve active demo showcase & vote, got isDemo=%v hist=%d vote=%v",
			snapDemo.IsDemo, len(snapDemo.History), snapDemo.ActiveVote)
	}

	// Leaving demo mode must restore the newly switched real account's persisted round.
	if !eng.ExitDemo() {
		t.Fatal("expected ExitDemo to report true")
	}
	snapReal := eng.Snapshot()
	if snapReal.IsDemo || len(snapReal.History) != 1 || snapReal.AccountID != "real_acc_1" {
		t.Fatalf("expected ExitDemo to restore real_acc_1 with 1 round, got isDemo=%v hist=%d acc=%q",
			snapReal.IsDemo, len(snapReal.History), snapReal.AccountID)
	}
}
