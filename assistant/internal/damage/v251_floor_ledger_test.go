package damage

import (
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestLiveRoundUnlocks212ShuffleLockAndClearsStaleFloorsForNextChampSelect(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "v251_212.json"))
	lobby := &lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "无关风月", IsLeader: true},
			{PUUID: "u2", DisplayName: "Deft"},
			{PUUID: "u3", DisplayName: "任朝暮OwO"},
			{PUUID: "u4", DisplayName: "41200002"},
			{PUUID: "u5", DisplayName: "听细雨点点"},
		},
	}
	eng.SyncLobbyMembers(lobby)
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}

	// Host intentionally shuffles groups for Round 1 (locks groups).
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	snap1 := eng.Snapshot()
	if !snap1.GroupsLocked {
		t.Fatal("expected GroupsLocked=true after ShuffleGroups")
	}

	// A Remake must preserve the drawn lock for the re-queued game.
	remakeRR, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_REMAKE",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 180,
		MatchOutcome:    "remake",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "u1", SummonerName: "无关风月", Damage: 1200},
			{PUUID: "u2", SummonerName: "Deft", Damage: 1100},
			{PUUID: "u3", SummonerName: "任朝暮OwO", Damage: 1000},
			{PUUID: "u4", SummonerName: "41200002", Damage: 900},
			{PUUID: "u5", SummonerName: "听细雨点点", Damage: 800},
		},
	})
	if err != nil || !remakeRR.IsRemake {
		t.Fatalf("expected remake settlement, got rr=%+v err=%v", remakeRR, err)
	}
	if !eng.Snapshot().GroupsLocked {
		t.Fatal("remake must keep drawn GroupsLocked=true for the re-queued match")
	}

	// Now Round 1 settles for real with those locked groups -> ledger recorded, lock released for Round 2!
	soloBefore := snap1.Groups[1].PlayerIDs[0]
	// Use strictly distinct pairwise sums (Sidon set 0,1,4,9,16) so no random shuffle can tie A vs C.
	r1Players := make([]cloud.MatchIngestPlayer, 0, 5)
	for i, p := range snap1.Players {
		dmg := 30000 + i*i*1000
		if p.ID == soloBefore {
			dmg = 60000 // x2 => 120000 always wins
		}
		r1Players = append(r1Players, cloud.MatchIngestPlayer{
			PUUID:        p.PUUID,
			SummonerName: p.Name,
			Damage:       dmg,
			Floor:        i + 1,
		})
	}
	rr1, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_R1",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1080,
		MatchOutcome:    "win",
		Players:         r1Players,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rr1.Ledger) == 0 {
		t.Fatalf("expected Round 1 ledger lines to be recorded automatically, got %+v", rr1)
	}
	afterR1 := eng.Snapshot()
	if afterR1.GroupsLocked {
		t.Fatal("expected GroupsLocked to auto-unlock after settling a live 212 round")
	}
	if afterR1.NightLedger.Rounds != 1 || len(afterR1.NightLedger.Transfers) == 0 {
		t.Fatalf("expected NightLedger to record Round 1 with transfers, got %+v", afterR1.NightLedger)
	}
	sumNet := 0
	for _, b := range afterR1.NightLedger.Balances {
		sumNet += b.Net
	}
	if sumNet != 0 {
		t.Fatalf("expected strict zero-sum NightLedger balances, got sum=%d balances=%+v", sumNet, afterR1.NightLedger.Balances)
	}
	for _, p := range afterR1.Players {
		if p.Floor != 0 {
			t.Fatalf("expected stale champ-select floor cleared on live roster after Round 1, got %+v", p)
		}
	}

	// Round 2 enters ChampSelect with brand new floors: MUST auto-seat 212 immediately!
	changed := eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "u4", Name: "41200002"},
		{Floor: 2, PUUID: "u2", Name: "Deft"},
		{Floor: 3, PUUID: "u1", Name: "无关风月"},
		{Floor: 4, PUUID: "u5", Name: "听细雨点点"},
		{Floor: 5, PUUID: "u3", Name: "任朝暮OwO"},
	})
	if !changed {
		t.Fatal("expected Round 2 ApplyChampSelectFloors to update roster and auto-seat 212")
	}
	snap2 := eng.Snapshot()
	if !snap2.FloorOrdered {
		t.Fatalf("expected FloorOrdered=true in Round 2 ChampSelect, got groups=%+v", snap2.Groups)
	}
	got := map[string]string{}
	for _, g := range snap2.Groups {
		got[g.ID] = strings.Join(g.PlayerIDs, ",") + "|" + g.Subtitle
	}
	if got["A"] != "u4,u2|1-2楼" || got["B"] != "u1|3楼 · 单人双倍" || got["C"] != "u5,u3|4-5楼" {
		t.Fatalf("unexpected Round 2 212 floor seating: %v", got)
	}
}

func TestLiveRosterSettlementAppliesIngestFloorsWhenChampSelectMissed(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "v251_ingest_floors.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "一", IsLeader: true},
			{PUUID: "u2", DisplayName: "二"},
			{PUUID: "u3", DisplayName: "三"},
			{PUUID: "u4", DisplayName: "四"},
			{PUUID: "u5", DisplayName: "五"},
		},
	})
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	// Do NOT call ApplyChampSelectFloors beforehand; ingest carries Floor 1..5 where u4 is 3F!
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_FLOOR_SYNC",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1200,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "u2", SummonerName: "二", Floor: 1, Damage: 25000},
			{PUUID: "u5", SummonerName: "五", Floor: 2, Damage: 26000},
			{PUUID: "u4", SummonerName: "四", Floor: 3, Damage: 36000}, // 3F x2 = 72000 wins
			{PUUID: "u1", SummonerName: "一", Floor: 4, Damage: 20000},
			{PUUID: "u3", SummonerName: "三", Floor: 5, Damage: 21000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rr.Groups) != 3 || rr.Groups[0].ID != "B" || !rr.Groups[0].IsWinner {
		t.Fatalf("expected 3F B group to win, got %+v", rr.Groups)
	}
	if len(rr.Groups[0].Players) != 1 || rr.Groups[0].Players[0].PlayerID != "u4" || rr.Groups[0].Players[0].Floor != 3 {
		t.Fatalf("expected u4 as 3F doubled seat, got %+v", rr.Groups[0].Players)
	}
	// Verify bottom C group (u1, u3) pays B group (u4) 1 stake each (= 2 stakes total).
	if len(rr.Ledger) != 2 {
		t.Fatalf("expected 2 ledger lines (C->B), got %+v", rr.Ledger)
	}
}

func TestBootstrapEmptyRosterFromChampSelectFloors(t *testing.T) {
	eng := NewEngineWithOptions(EngineOptions{
		StoragePath:     filepath.Join(t.TempDir(), "v252_bootstrap.json"),
		LCUEmptyDefault: true,
	})
	if len(eng.Snapshot().Players) != 0 {
		t.Fatalf("expected empty default roster, got %+v", eng.Snapshot().Players)
	}
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	changed := eng.ApplyChampSelectFloorsWithBootstrap([]FloorSeat{
		{Floor: 4, PUUID: "u4", Name: "无关风月", TagLine: "86762"},
		{Floor: 2, PUUID: "u2", Name: "夏小蝶", TagLine: "38147"},
		{Floor: 1, PUUID: "u1", Name: "折木夏凪", TagLine: "16538"},
		{Floor: 5, PUUID: "u5", Name: "落水", TagLine: "54476"},
		{Floor: 3, PUUID: "u3", Name: "ElectronicsS", TagLine: "58516"},
	}, true)
	if !changed {
		t.Fatal("expected ApplyChampSelectFloorsWithBootstrap to populate empty Tab 0 roster")
	}
	snap := eng.Snapshot()
	if snap.RosterSource != "lcu" || len(snap.Players) != 5 || !snap.FloorOrdered {
		t.Fatalf("expected 5 floor-ordered LCU players, got src=%s len=%d floorOrdered=%v", snap.RosterSource, len(snap.Players), snap.FloorOrdered)
	}
	if len(snap.Groups) != 3 || snap.Groups[1].PlayerIDs[0] != "u3" || snap.Groups[1].Multiplier != 2 {
		t.Fatalf("expected 3F ElectronicsS (u3) on doubled B group, got %+v", snap.Groups)
	}
}

func TestChampSelectDodgeClearsFloorsAndSwapFollowedBySameFloorsRealigns(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "v252_dodge_swap.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "u1", DisplayName: "一", IsLeader: true},
			{PUUID: "u2", DisplayName: "二"},
			{PUUID: "u3", DisplayName: "三"},
			{PUUID: "u4", DisplayName: "四"},
			{PUUID: "u5", DisplayName: "五"},
		},
	})
	_ = eng.SetMode(Mode221)
	seats := []FloorSeat{
		{Floor: 1, PUUID: "u1", Name: "一"},
		{Floor: 2, PUUID: "u2", Name: "二"},
		{Floor: 3, PUUID: "u3", Name: "三"},
		{Floor: 4, PUUID: "u4", Name: "四"},
		{Floor: 5, PUUID: "u5", Name: "五"},
	}
	if !eng.ApplyChampSelectFloors(seats) {
		t.Fatal("expected initial floor seating to apply")
	}
	// Host manually swaps 1F (u1) and 3F (u3) without locking groups
	if err := eng.SwapPlayers("u1", "u3"); err != nil {
		t.Fatal(err)
	}
	if eng.Snapshot().FloorOrdered {
		t.Fatal("expected FloorOrdered=false after SwapPlayers")
	}
	// Next ChampSelect arrives with identical floor integers: MUST still re-align groups to 1F-5F!
	if !eng.ApplyChampSelectFloors(seats) {
		t.Fatal("expected ApplyChampSelectFloors to re-align groups even when numeric floors match")
	}
	if !eng.Snapshot().FloorOrdered || eng.Snapshot().Groups[1].PlayerIDs[0] != "u3" {
		t.Fatalf("expected 3F u3 restored to B group, got %+v", eng.Snapshot().Groups)
	}
	// Dodging back to Lobby clears stale champ-select floors cleanly
	if !eng.ClearLiveFloors() {
		t.Fatal("expected ClearLiveFloors to clear stale floors")
	}
	afterDodge := eng.Snapshot()
	if afterDodge.FloorOrdered {
		t.Fatal("expected FloorOrdered=false after dodge ClearLiveFloors")
	}
	for _, p := range afterDodge.Players {
		if p.Floor != 0 {
			t.Fatalf("expected Floor=0 after dodge, got %+v", p)
		}
	}
}

func TestManualRosterReceivesChampSelectFloorsAndDecoupledLiveRoundUnlocks(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "v252_manual_decoupled.json"))
	if err := eng.SetManualRoster([]string{"折木夏凪", "夏小蝶", "ElectronicsS", "无关风月", "落水"}, 3); err != nil {
		t.Fatal(err)
	}
	_ = eng.SetMode(Mode221)
	ok := eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "p1", Name: "落水"},
		{Floor: 2, PUUID: "p2", Name: "无关风月"},
		{Floor: 3, PUUID: "p3", Name: "折木夏凪"},
		{Floor: 4, PUUID: "p4", Name: "夏小蝶"},
		{Floor: 5, PUUID: "p5", Name: "ElectronicsS"},
	})
	if !ok {
		t.Fatal("expected manual roster with matching names to receive ChampSelect floors")
	}
	snap := eng.Snapshot()
	if !snap.FloorOrdered || snap.Groups[1].PlayerIDs[0] != "manual_1_折木夏凪" {
		t.Fatalf("expected 折木夏凪 on 3F B group for manual roster, got %+v", snap.Groups)
	}

	// Shuffle to lock groups, then settle a live round via decoupled path (KeepLiveRoster=true, Historical=false):
	// must clear stale floors and unlock Mode221 groupsLocked for the next match!
	if err := eng.ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	_, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_DECOUPLED_LIVE",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 1100,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "落水", Floor: 1, Damage: 25000},
			{PUUID: "p2", SummonerName: "无关风月", Floor: 2, Damage: 35000},
			{PUUID: "p3", SummonerName: "折木夏凪", Floor: 3, Damage: 40000},
			{PUUID: "p4", SummonerName: "夏小蝶", Floor: 4, Damage: 22000},
			{PUUID: "p5", SummonerName: "ElectronicsS", Floor: 5, Damage: 30000},
		},
	}, IngestOptions{KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	after := eng.Snapshot()
	if after.GroupsLocked {
		t.Fatal("expected decoupled live non-remake round to unlock Mode221 groupsLocked")
	}
	for _, p := range after.Players {
		if p.Floor != 0 {
			t.Fatalf("expected decoupled live round to clear stale Floor on live roster, got %+v", p)
		}
	}
}
