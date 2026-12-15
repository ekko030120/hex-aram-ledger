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
	r1Players := make([]cloud.MatchIngestPlayer, 0, 5)
	for i, p := range snap1.Players {
		dmg := 30000 + i*1000
		if p.ID == soloBefore {
			dmg = 42000 // x2 => 84000 wins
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
