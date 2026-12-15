package liveclient

import (
	"testing"
)

func TestBuildTelemetryItemPriceLookupAndZeroCostFreeItems(t *testing.T) {
	data := &AllGameData{
		ActivePlayer: ActivePlayer{
			RiotID:         "眼泪成诗#45213",
			RiotIDGameName: "眼泪成诗",
			RiotIDTagLine:  "45213",
		},
		GameData: LiveGameData{
			GameMode:  "KIWI",
			GameTime:  420,
			MapNumber: 12,
		},
		AllPlayers: []LivePlayer{
			{
				RiotID:         "眼泪成诗#45213",
				RiotIDGameName: "眼泪成诗",
				RiotIDTagLine:  "45213",
				ChampionName:   "阿狸",
				Team:           "ORDER",
				Level:          11,
				Items: []LiveItem{
					{ItemID: 220013, DisplayName: "魄罗佳肴", Price: 500, Count: 1}, // free item: items.json says 0g
					{ItemID: 3078, DisplayName: "三相之力", Price: 333, Count: 1},   // recipe combine price 333 vs total 3333
					{ItemID: 2003, DisplayName: "生命药水", Price: 50, Count: 2},    // miss in lookup -> fallback item.Price*Count
				},
			},
		},
	}

	prices := map[int]int{
		220013: 0,
		3078:   3333,
	}
	tel := BuildTelemetry(data, nil, false, "测试", prices)
	if len(tel.Players) != 1 {
		t.Fatalf("expected 1 player, got %d", len(tel.Players))
	}
	wantGold := 0 + 3333 + 50*2
	if tel.Players[0].ItemGold != wantGold {
		t.Fatalf("expected ItemGold=%d (free 220013=0 + 3078=3333 + fallback potion=100), got %d", wantGold, tel.Players[0].ItemGold)
	}
}

func TestBuildTelemetryDuplicateNameEventsAndAcingTeam(t *testing.T) {
	// Both ORDER (local) and CHAOS (enemy) have a player whose bare RiotIDGameName is "眼泪成诗".
	// LiveClient Events only carry bare names ("眼泪成诗") without tagLines!
	data := &AllGameData{
		ActivePlayer: ActivePlayer{
			RiotID:         "眼泪成诗#45213",
			RiotIDGameName: "眼泪成诗",
			RiotIDTagLine:  "45213",
		},
		GameData: LiveGameData{
			GameMode:  "KIWI",
			GameTime:  900,
			MapNumber: 12,
		},
		AllPlayers: []LivePlayer{
			{RiotID: "眼泪成诗#45213", RiotIDGameName: "眼泪成诗", RiotIDTagLine: "45213", ChampionName: "阿狸", Team: "ORDER", Level: 15},
			{RiotID: "蓝队甲#1", RiotIDGameName: "蓝队甲", RiotIDTagLine: "1", ChampionName: "盖伦", Team: "ORDER", Level: 15},
			{RiotID: "蓝队乙#2", RiotIDGameName: "蓝队乙", RiotIDTagLine: "2", ChampionName: "拉克丝", Team: "ORDER", Level: 15},
			{RiotID: "眼泪成诗#96365", RiotIDGameName: "眼泪成诗", RiotIDTagLine: "96365", ChampionName: "亚索", Team: "CHAOS", Level: 15},
			{RiotID: "红队助攻#9", RiotIDGameName: "红队助攻", RiotIDTagLine: "9", ChampionName: "锤石", Team: "CHAOS", Level: 15},
		},
		Events: LiveEventsWrapper{
			Events: []LiveEvent{
				// Tier 1: VictimName "蓝队甲" is uniquely ORDER -> Killer "眼泪成诗" MUST be CHAOS!
				{EventID: 1, EventName: "ChampionKill", EventTime: 800, KillerName: "眼泪成诗", VictimName: "蓝队甲"},
				// Tier 2: KillerName == VictimName ("眼泪成诗"), Assister "红队助攻" is uniquely CHAOS -> Killer MUST be CHAOS!
				{EventID: 2, EventName: "ChampionKill", EventTime: 805, KillerName: "眼泪成诗", VictimName: "眼泪成诗", Assisters: []string{"红队助攻"}},
				// Tier 3: Multikill 5 within 30s of prior CHAOS ChampionKill -> credits CHAOS "眼泪成诗", NOT ORDER!
				{EventID: 3, EventName: "Multikill", EventTime: 806, KillerName: "眼泪成诗", KillStreak: 5},
				// Ace event with AcingTeam explicitly set
				{EventID: 4, EventName: "Ace", EventTime: 807, Acer: "眼泪成诗", AcingTeam: "CHAOS"},
			},
		},
	}

	tel := BuildTelemetry(data, nil, true, "测试")
	var blueSelf, redEnemy *int
	for i := range tel.Players {
		p := &tel.Players[i]
		if p.Team10p == "blue" && p.ChampionName == "阿狸" {
			v := p.Pentakills
			blueSelf = &v
		}
		if p.Team10p == "red" && p.ChampionName == "亚索" {
			v := p.Pentakills
			redEnemy = &v
		}
	}
	if blueSelf == nil || redEnemy == nil {
		t.Fatalf("missing expected players in telemetry: %+v", tel.Players)
	}
	if *blueSelf != 0 {
		t.Fatalf("ORDER local 眼泪成诗#45213 MUST have Pentakills=0 (not stolen from CHAOS), got %d", *blueSelf)
	}
	if *redEnemy != 1 {
		t.Fatalf("CHAOS enemy 眼泪成诗#96365 MUST have Pentakills=1, got %d", *redEnemy)
	}
	foundPentaEvent := false
	foundAceEvent := false
	for _, ev := range tel.RecentEvents {
		if ev.EventName == "Multikill" && ev.KillStreak == 5 {
			foundPentaEvent = true
		}
		if ev.EventName == "Ace" {
			foundAceEvent = true
		}
	}
	if !foundPentaEvent || !foundAceEvent {
		t.Fatalf("expected both pentakill and ace events, got %+v", tel.RecentEvents)
	}
}
