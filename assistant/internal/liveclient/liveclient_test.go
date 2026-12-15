package liveclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"hex-aram-assistant/internal/lcu"
)

func TestFetchAndBuildLiveTelemetry(t *testing.T) {
	sample := `{
		"activePlayer": {"riotIdGameName": "炫神", "level": 14, "currentGold": 1450.5},
		"gameData": {"gameMode": "KIWI", "gameTime": 642.8, "mapName": "Map12", "mapNumber": 12},
		"allPlayers": [
			{
				"riotIdGameName": "炫神",
				"riotIdTagLine": "1234",
				"championName": "杰斯",
				"team": "ORDER",
				"level": 14,
				"isDead": false,
				"respawnTimer": 0,
				"items": [{"itemID": 3004, "price": 2900, "count": 1}, {"itemID": 3158, "price": 900, "count": 1}],
				"scores": {"kills": 11, "deaths": 3, "assists": 15, "creepScore": 44}
			},
			{
				"riotIdGameName": "龙神",
				"championName": "卡莎",
				"team": "ORDER",
				"level": 13,
				"isDead": true,
				"respawnTimer": 16.4,
				"items": [{"itemID": 3124, "price": 3000, "count": 1}],
				"scores": {"kills": 9, "deaths": 4, "assists": 12, "creepScore": 39}
			},
			{
				"riotIdGameName": "敌方盖伦",
				"championName": "盖伦",
				"team": "CHAOS",
				"level": 13,
				"isDead": false,
				"respawnTimer": 0,
				"items": [{"itemID": 3078, "price": 3333, "count": 1}],
				"scores": {"kills": 5, "deaths": 8, "assists": 7, "creepScore": 30}
			}
		],
		"events": {
			"Events": [
				{"EventID": 1, "EventName": "FirstBlood", "EventTime": 58.0, "KillerName": "炫神"},
				{"EventID": 2, "EventName": "Multikill", "EventTime": 610.0, "KillerName": "龙神", "KillStreak": 5}
			]
		}
	}`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sample))
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	data, err := client.FetchAllGameData(context.Background())
	if err != nil {
		t.Fatalf("FetchAllGameData failed: %v", err)
	}

	var cs map[string]any
	_ = json.Unmarshal([]byte(`{"myTeam":[{"cellId":1,"gameName":"龙神","championId":145},{"cellId":2,"gameName":"炫神","championId":126}]}`), &cs)
	floors := lcu.ExtractChampSelectFloors(cs, lcu.NewChampionLookup())

	tel := BuildTelemetry(data, floors, false, "tester")
	if !tel.Active || tel.GameTimeSec != 643 || tel.DamageAvailable {
		t.Fatalf("unexpected telemetry header: %+v", tel)
	}
	if len(tel.Players) != 2 {
		t.Fatalf("expected 2 ORDER teammates, got %d", len(tel.Players))
	}
	// Sorted by floor: 1F=龙神, 2F=炫神
	if tel.Players[0].Floor != 1 || tel.Players[0].SummonerName != "龙神" || tel.Players[0].Pentakills != 1 || !tel.Players[0].IsDead {
		t.Fatalf("unexpected 1F live player: %+v", tel.Players[0])
	}
	if tel.Players[1].Floor != 2 || tel.Players[1].ItemGold != 3800 || tel.Players[1].Kills != 11 {
		t.Fatalf("unexpected 2F live player: %+v", tel.Players[1])
	}
	if len(tel.RecentEvents) != 2 {
		t.Fatalf("expected 2 notable events, got %+v", tel.RecentEvents)
	}

	// Verify optional future-ready damageDealtToChampions passthrough works when present
	dmgVal := 42150.4
	data.AllPlayers[0].Scores.DamageDealtToChampions = &dmgVal
	telWithDmg := BuildTelemetry(data, floors, false, "tester")
	if !telWithDmg.DamageAvailable {
		t.Fatal("expected DamageAvailable=true when Riot scores includes damageDealtToChampions")
	}
	if telWithDmg.Players[1].DamageDealtToChampions == nil || *telWithDmg.Players[1].DamageDealtToChampions != 42150 {
		t.Fatalf("expected passthrough damage 42150, got %+v", telWithDmg.Players[1].DamageDealtToChampions)
	}
}

func TestLiveClientFirstBloodRecipientAndExactRiotIDTeamMatching(t *testing.T) {
	// Duplicate gameName "小明" on BOTH ORDER (#1111) and CHAOS (#2222); activePlayer is 小明#2222 (CHAOS).
	// FirstBlood uses Riot's real "Recipient" field (NOT "KillerName").
	raw := `{
		"activePlayer": {"riotId": "小明#2222", "riotIdGameName": "小明", "level": 12},
		"gameData": {"gameMode": "KIWI", "gameTime": 300.0, "mapNumber": 12},
		"allPlayers": [
			{"riotId": "小明#1111", "riotIdGameName": "小明", "riotIdTagLine": "1111", "championName": "杰斯", "team": "ORDER", "level": 12, "scores": {"kills": 5, "deaths": 1, "assists": 4}},
			{"riotId": "小明#2222", "riotIdGameName": "小明", "riotIdTagLine": "2222", "championName": "卡莎", "team": "CHAOS", "level": 12, "scores": {"kills": 8, "deaths": 2, "assists": 6}},
			{"riotId": "红队队友#9999", "riotIdGameName": "红队队友", "riotIdTagLine": "9999", "championName": "拉克丝", "team": "CHAOS", "level": 11, "scores": {"kills": 3, "deaths": 2, "assists": 10}}
		],
		"events": {
			"Events": [
				{"EventID": 1, "EventName": "FirstBlood", "EventTime": 45.2, "Recipient": "小明#2222"}
			]
		}
	}`
	var data AllGameData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}

	tel := BuildTelemetry(&data, nil, false, "tester")
	if len(tel.Players) != 2 {
		t.Fatalf("expected 2 CHAOS teammates matched via exact riotId 小明#2222, got %+v", tel.Players)
	}
	for _, p := range tel.Players {
		if p.Team10p != "red" {
			t.Fatalf("expected only CHAOS (red) teammates, got %+v", p)
		}
	}
	if len(tel.RecentEvents) != 1 || tel.RecentEvents[0].EventName != "FirstBlood" || tel.RecentEvents[0].KillerName != "小明#2222" {
		t.Fatalf("expected FirstBlood event from Recipient '小明#2222', got %+v", tel.RecentEvents)
	}
}

func TestFetchAllGameDataRealTencentKiwiPayloadWithResourceTypeString(t *testing.T) {
	// Real payload shape captured from live Tencent CN v16.24 KIWI (海克斯大乱斗) at 127.0.0.1:2999.
	// activePlayer.championStats contains `"resourceType": "MANA"` (string, not float64),
	// which previously broke json.Unmarshal across 100% of real games!
	realPayload := `{
		"activePlayer": {
			"abilities": {"Q": {"abilityLevel": 1, "displayName": "圣锤猛击"}},
			"championStats": {
				"abilityHaste": 0.0,
				"attackDamage": 61.9,
				"maxHealth": 860.48,
				"moveSpeed": 345.0,
				"resourceMax": 366.375,
				"resourceType": "MANA",
				"resourceValue": 366.375
			},
			"currentGold": 1472.25,
			"fullRunes": {},
			"level": 3,
			"riotId": "眼泪成诗#45213",
			"riotIdGameName": "眼泪成诗",
			"riotIdTagLine": "45213",
			"summonerName": "眼泪成诗#45213",
			"teamRelativeColors": true
		},
		"allPlayers": [
			{
				"championName": "圣锤之毅",
				"isBot": false,
				"isDead": false,
				"items": [
					{"canUse": true, "consumable": true, "count": 1, "displayName": "魄罗佳肴", "itemID": 220013, "price": 0, "slot": 6},
					{"canUse": false, "consumable": false, "count": 1, "displayName": "守护者号角", "itemID": 2051, "price": 950, "slot": 0}
				],
				"level": 3,
				"position": "NONE",
				"rawChampionName": "game_character_displayname_Poppy",
				"respawnTimer": 0.0,
				"riotId": "眼泪成诗#45213",
				"riotIdGameName": "眼泪成诗",
				"riotIdTagLine": "45213",
				"runes": null,
				"scores": {"assists": 2, "creepScore": 4, "deaths": 0, "kills": 1, "wardScore": 0.0},
				"skinID": 5,
				"skinName": "军神战甲 波比",
				"summonerName": "眼泪成诗#45213",
				"team": "ORDER"
			}
		],
		"events": {
			"Events": [
				{"EventID": 0, "EventName": "GameStart", "EventTime": 0.026},
				{"EventID": 1, "EventName": "MinionsSpawning", "EventTime": 50.056},
				{"EventID": 2, "EventName": "TurretKilled", "EventTime": 380.0, "KillerName": "Minion_T200L1S11N0067"}
			]
		},
		"gameData": {"gameMode": "KIWI", "gameTime": 68.317, "mapName": "Map12", "mapNumber": 12, "mapTerrain": "Default"}
	}`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(realPayload))
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	data, err := client.FetchAllGameData(context.Background())
	if err != nil {
		t.Fatalf("FetchAllGameData must decode real Riot championStats with string resourceType, got err: %v", err)
	}
	tel := BuildTelemetry(data, nil, false, "眼泪成诗")
	if !tel.Active || tel.GameMode != "KIWI" || tel.MapName != "嚎哭深渊 · 海克斯大乱斗" || tel.GameTimeSec != 68 {
		t.Fatalf("unexpected KIWI telemetry: %+v", tel)
	}
	if len(tel.Players) != 1 || tel.Players[0].ChampionName != "圣锤之毅" || tel.Players[0].ItemGold != 950 || tel.Players[0].Kills != 1 {
		t.Fatalf("unexpected KIWI player: %+v", tel.Players)
	}
	if len(tel.RecentEvents) != 1 || tel.RecentEvents[0].KillerName != "小兵" || tel.RecentEvents[0].Summary != "推掉防御塔 · 小兵 (06:20)" {
		t.Fatalf("expected humanized Minion turret kill event, got %+v", tel.RecentEvents)
	}
}

func TestBuildTelemetryKiwiJadeAndEventActorHumanization(t *testing.T) {
	data := &AllGameData{
		ActivePlayer: ActivePlayer{RiotID: "甲#1001", RiotIDGameName: "甲", RiotIDTagLine: "1001"},
		GameData:     LiveGameData{GameMode: "KIWI_JADE", GameTime: 185, MapNumber: 12, MapName: "Map12"},
		AllPlayers: []LivePlayer{
			{RiotID: "甲#1001", RiotIDGameName: "甲", RiotIDTagLine: "1001", ChampionName: "杰斯", Team: "ORDER", Level: 8},
		},
		Events: LiveEventsWrapper{
			Events: []LiveEvent{
				{EventID: 1, EventName: "FirstBlood", EventTime: 65, Recipient: "Turret_OrderTurretShrine_A"},
				{EventID: 2, EventName: "Ace", EventTime: 180, Acer: "Minion_T100L0S01N0001"},
			},
		},
	}
	tel := BuildTelemetry(data, nil, false, "甲")
	if tel.MapName != "嚎哭深渊 · 海克斯大乱斗" {
		t.Fatalf("expected KIWI_JADE map name to resolve to 海克斯大乱斗, got %q", tel.MapName)
	}
	if len(tel.RecentEvents) != 2 {
		t.Fatalf("expected 2 notable events, got %+v", tel.RecentEvents)
	}
	if tel.RecentEvents[0].KillerName != "防御塔" || tel.RecentEvents[1].KillerName != "小兵" {
		t.Fatalf("expected FirstBlood/Ace entity actors humanized, got %+v", tel.RecentEvents)
	}
}

func TestDisplayPlayerNameNeverSubstitutesChampionName(t *testing.T) {
	// Streamer privacy mode: all name fields empty, ChampionName="卡莎".
	// displayPlayerName must return "" (NOT "卡莎"), and BuildTelemetry should backfill from FloorSnapshot when available.
	p := LivePlayer{ChampionName: "卡莎", RiotIDTagLine: "1234", Team: "ORDER"}
	if got := displayPlayerName(p); got != "" {
		t.Fatalf("displayPlayerName must never fall back to ChampionName or bare #tagLine, got %q", got)
	}
	var cs map[string]any
	_ = json.Unmarshal([]byte(`{"myTeam":[{"cellId":1,"gameName":"主播阿乐","championId":145}]}`), &cs)
	lookup := lcu.NewChampionLookup()
	floors := lcu.ExtractChampSelectFloors(cs, lookup)
	data := &AllGameData{
		GameData: LiveGameData{GameMode: "KIWI", GameTime: 120, MapNumber: 12},
		AllPlayers: []LivePlayer{
			{ChampionName: "卡莎", Team: "ORDER", Level: 6},
		},
	}
	tel := BuildTelemetry(data, floors, false, "")
	if len(tel.Players) != 1 || tel.Players[0].SummonerName == "卡莎" {
		t.Fatalf("telemetry player name must never become champion name 卡莎, got %+v", tel.Players)
	}
}
