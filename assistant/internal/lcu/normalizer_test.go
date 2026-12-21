package lcu

import (
	"encoding/json"
	"testing"
)

func TestChampSelectFloorsAndEogAndMatchHistoryNormalization(t *testing.T) {
	champs := NewChampionLookup()

	// 1. Capture ChampSelect 1F-5F floors (intentionally out of cellId order in JSON)
	champSelectRaw := `{
		"myTeam": [
			{"cellId": 3, "summonerId": 303, "puuid": "p3", "championId": 99, "gameName": "阿伟"},
			{"cellId": 1, "summonerId": 101, "puuid": "p1", "championId": 126, "gameName": "炫神"},
			{"cellId": 2, "summonerId": 202, "puuid": "p2", "championId": 145, "gameName": "龙神"}
		]
	}`
	var cs map[string]any
	if err := json.Unmarshal([]byte(champSelectRaw), &cs); err != nil {
		t.Fatal(err)
	}
	floors := ExtractChampSelectFloors(cs, champs)
	if floors == nil || len(floors.Entries) != 3 {
		t.Fatalf("expected 3 floor entries, got %+v", floors)
	}
	if floors.ResolveFloor("p1", 0, "", 0, "") != 1 ||
		floors.ResolveFloor("", 202, "", 0, "") != 2 ||
		floors.ResolveFloor("", 0, "阿伟#1234", 0, "") != 3 {
		t.Fatalf("unexpected floor mapping: %+v", floors.Entries)
	}

	// 2. Normalize EndOfGame stats block with UPPER_SNAKE_CASE keys, banned augments, and floors
	eogRaw := `{
		"gameId": 99001122,
		"queueId": 2400,
		"gameMode": "KIWI",
		"gameLength": 1050,
		"localPlayer": {"teamId": 100, "stats": {"WIN": 1}},
		"teams": [
			{
				"teamId": 100,
				"isWinningTeam": true,
				"players": [
					{
						"puuid": "p3",
						"summonerId": 303,
						"riotIdGameName": "阿伟",
						"riotIdTagLine": "CN1",
						"championId": 99,
						"stats": {
							"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 41200,
							"TOTAL_DAMAGE_TAKEN": 18500,
							"GOLD_EARNED": 13900,
							"CHAMPIONS_KILLED": 9,
							"NUM_DEATHS": 6,
							"ASSISTS": 22,
							"TOTAL_HEAL": 4200,
							"PENTA_KILLS": 0,
							"PLAYER_AUGMENT_1": 1310
						}
					},
					{
						"puuid": "p1",
						"summonerId": 101,
						"riotIdGameName": "炫神",
						"championId": 126,
						"stats": {
							"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 59100,
							"TOTAL_DAMAGE_TAKEN": 22000,
							"GOLD_EARNED": 16100,
							"CHAMPIONS_KILLED": 17,
							"NUM_DEATHS": 5,
							"ASSISTS": 15,
							"TOTAL_HEAL": 1500,
							"PENTA_KILLS": 1
						}
					},
					{
						"puuid": "p2",
						"summonerId": 202,
						"riotIdGameName": "龙神",
						"championId": 145,
						"stats": {
							"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 48900,
							"TOTAL_DAMAGE_TAKEN": 20100,
							"GOLD_EARNED": 14900,
							"CHAMPIONS_KILLED": 12,
							"NUM_DEATHS": 7,
							"ASSISTS": 19,
							"TOTAL_HEAL": 900,
							"PENTA_KILLS": 0,
							"PLAYER_AUGMENT_2": 2032
						}
					}
				]
			},
			{
				"teamId": 200,
				"isWinningTeam": false,
				"players": [
					{"riotIdGameName": "敌方玩家", "championId": 86, "stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 30000}}
				]
			}
		]
	}`
	var eog map[string]any
	if err := json.Unmarshal([]byte(eogRaw), &eog); err != nil {
		t.Fatal(err)
	}
	res := NormalizeEogStatsBlock(eog, floors, champs, false)
	if res.GameID != "99001122" || res.MatchOutcome != "win" || res.QueueName != "海克斯大乱斗" {
		t.Fatalf("unexpected EOG header: %+v", res)
	}
	if len(res.Players) != 3 {
		t.Fatalf("expected 3 allied players, got %d", len(res.Players))
	}
	// Sorted by floor 1F -> 2F -> 3F
	if res.Players[0].Floor != 1 || res.Players[0].SummonerName != "炫神" || res.Players[0].ChampionName != "杰斯" || res.Players[0].Damage != 59100 || res.Players[0].Pentakills != 1 {
		t.Fatalf("unexpected 1F player: %+v", res.Players[0])
	}
	if res.Players[1].Floor != 2 || res.Players[1].ChampionName != "卡莎" {
		t.Fatalf("unexpected 2F player: %+v", res.Players[1])
	}
	if res.Players[2].Floor != 3 || res.Players[2].ChampionName != "拉克丝" {
		t.Fatalf("unexpected 3F player: %+v", res.Players[2])
	}
	if len(res.BannedAugmentsDetected) != 2 {
		t.Fatalf("expected 2 banned augments (1310 + 2032), got %+v", res.BannedAugmentsDetected)
	}

	// 3. Match-history fallback resolves championId -> Chinese championName even when championName field is absent
	mhRaw := `{
		"gameId": 887766,
		"queueId": 450,
		"gameDuration": 980,
		"participantIdentities": [
			{"participantId": 1, "player": {"puuid": "p1", "summonerId": 101, "gameName": "炫神", "tagLine": "8888"}}
		],
		"participants": [
			{
				"participantId": 1,
				"teamId": 100,
				"championId": 126,
				"stats": {
					"win": false,
					"totalDamageDealtToChampions": 47210,
					"totalDamageTaken": 25000,
					"goldEarned": 14100,
					"kills": 11,
					"deaths": 8,
					"assists": 16,
					"totalHeal": 1900,
					"pentaKills": 0,
					"playerAugment1": 1025
				}
			}
		]
	}`
	var mh map[string]any
	if err := json.Unmarshal([]byte(mhRaw), &mh); err != nil {
		t.Fatal(err)
	}
	mhRes := NormalizeMatchDetail(mh, "p1", 101, floors, champs, false)
	if mhRes.MatchOutcome != "loss" || len(mhRes.Players) != 1 {
		t.Fatalf("unexpected match-history result: %+v", mhRes)
	}
	if mhRes.Players[0].ChampionName != "杰斯" || mhRes.Players[0].Floor != 1 || mhRes.Players[0].Damage != 47210 {
		t.Fatalf("match-history champion/floor mapping failed: %+v", mhRes.Players[0])
	}
	if len(mhRes.BannedAugmentsDetected) != 1 || mhRes.BannedAugmentsDetected[0].AugmentID != 1025 {
		t.Fatalf("expected banned augment 1025, got %+v", mhRes.BannedAugmentsDetected)
	}
}

func TestTencentHN10Queue2400And2450ExcludeArena1700AndGameClientEogAnd64BitIDs(t *testing.T) {
	champs := NewChampionLookup()

	// 1. Exclude Arena (1700 / CHERRY) & Practice Tool; include 2450 (Mayhem Classic), EOG queueType, 10p custom
	if IsAramOrHextechGame(map[string]any{"queueId": 1700, "gameMode": "CHERRY", "mapId": 30}) {
		t.Fatal("Arena queue 1700 / CHERRY must NOT be treated as ARAM/Hextech")
	}
	if IsAramOrHextechGame(map[string]any{"queueId": 1700, "gameMode": "CLASSIC"}) {
		t.Fatal("queueId 1700 must be excluded")
	}
	if IsAramOrHextechGame(map[string]any{"gameType": "CUSTOM_GAME", "gameMode": "PRACTICETOOL", "mapId": 11}) {
		t.Fatal("PRACTICETOOL must be excluded")
	}
	if !IsAramOrHextechGame(map[string]any{"queueId": 2450, "gameMode": "KIWI"}) {
		t.Fatal("queueId 2450 (Mayhem Classic) must be included")
	}
	if !IsAramOrHextechGame(map[string]any{"queueType": "ARAM_UNRANKED_5x5"}) {
		t.Fatal("EOG queueType ARAM_UNRANKED_5x5 must be included")
	}
	// Custom rooms count only on Howling Abyss: a custom 5v5 on Summoner's Rift is another mode
	if IsAramOrHextechGame(map[string]any{"gameType": "CUSTOM_GAME", "gameMode": "CLASSIC"}) {
		t.Fatal("custom Summoner's Rift (CLASSIC) must NOT be counted")
	}
	if !IsAramOrHextechGame(map[string]any{"gameType": "CUSTOM_GAME", "gameMode": "ARAM"}) {
		t.Fatal("custom Howling Abyss EOG without mapId must be counted")
	}

	// 2. Tencent HN10 q_2400 snapshot structure:
	//    - 64-bit summonerId > 2^53 decoded via DecodeJSONUseNumber
	//    - internal English championName "MonkeyKing" (id 62) -> localized Chinese "孙悟空"
	//    - botPlayer: true filtered out
	//    - localPlayer omits teamId -> resolved via team.isPlayerTeam == true
	//    - EmptyPUUID ignored
	hn10Raw := `{
		"gameId": 7200123456789012,
		"queueId": 2450,
		"gameMode": "KIWI",
		"gameLength": 1020,
		"localPlayer": {},
		"teams": [
			{
				"teamId": 100,
				"isPlayerTeam": true,
				"isWinningTeam": true,
				"players": [
					{
						"puuid": "puuid-wukong",
						"summonerId": 9007199254740995,
						"riotIdGameName": "齐天大圣",
						"riotIdTagLine": "HN10",
						"championId": 62,
						"championName": "MonkeyKing",
						"stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 64210, "CHAMPIONS_KILLED": 18, "NUM_DEATHS": 6, "ASSISTS": 20}
					},
					{
						"puuid": "00000000-0000-0000-0000-000000000000",
						"summonerId": 99,
						"summonerName": "人机盖伦",
						"botPlayer": true,
						"championId": 86,
						"stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 5000}
					}
				]
			},
			{
				"teamId": 200,
				"isPlayerTeam": false,
				"isWinningTeam": false,
				"players": [
					{
						"puuid": "puuid-enemy",
						"riotIdGameName": "对手",
						"championId": 81,
						"championName": "Ezreal",
						"stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 33000}
					}
				]
			}
		]
	}`
	var hn10 map[string]any
	if err := DecodeJSONUseNumber([]byte(hn10Raw), &hn10); err != nil {
		t.Fatal(err)
	}
	// Verify 64-bit integer precision preserved without float64 rounding
	t0 := hn10["teams"].([]any)[0].(map[string]any)
	p0 := t0["players"].([]any)[0].(map[string]any)
	if gotSID := SafeInt64(p0["summonerId"]); gotSID != 9007199254740995 {
		t.Fatalf("expected exact 64-bit summonerId 9007199254740995, got %d", gotSID)
	}
	res := NormalizeEogStatsBlock(hn10, nil, champs, false)
	if res.GameID != "7200123456789012" {
		t.Fatalf("expected exact 64-bit gameId, got %q", res.GameID)
	}
	if res.QueueName != "海克斯大乱斗" || res.MatchOutcome != "win" {
		t.Fatalf("unexpected queue/outcome for 2450: %+v", res)
	}
	if len(res.Players) != 1 {
		t.Fatalf("expected 1 allied non-bot player via isPlayerTeam fallback, got %+v", res.Players)
	}
	if res.Players[0].ChampionName != "孙悟空" {
		t.Fatalf("expected localized Chinese champion '孙悟空' over 'MonkeyKing', got %q", res.Players[0].ChampionName)
	}

	// 3. gameclient-eog-stats-block with top-level queueId:0 & statsBlock.queueId:2400 + augmentPlatformIds
	gcRaw := `{
		"gameId": 888999001,
		"queueId": 0,
		"statsBlock": {
			"queueId": 2400,
			"gameMode": "KIWI",
			"gameLength": 995,
			"players": [
				{
					"puuid": "p-gc-1",
					"teamId": 100,
					"riotIdGameName": "测试甲",
					"championId": 126,
					"championName": "Jayce",
					"augmentPlatformIds": [1001, 1025],
					"stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 51200, "WIN": 1}
				}
			]
		}
	}`
	var gc map[string]any
	if err := DecodeJSONUseNumber([]byte(gcRaw), &gc); err != nil {
		t.Fatal(err)
	}
	if !IsAramOrHextechGame(gc) {
		t.Fatal("expected gameclient-eog-stats-block with statsBlock.queueId=2400 to match ARAM/Hextech")
	}
	gcRes := NormalizeEogStatsBlock(gc, nil, champs, false)
	if gcRes.GameID != "888999001" || len(gcRes.Players) != 1 || gcRes.Players[0].ChampionName != "杰斯" {
		t.Fatalf("unexpected gameclient-eog normalized payload: %+v", gcRes)
	}
	if len(gcRes.BannedAugmentsDetected) != 1 || gcRes.BannedAugmentsDetected[0].AugmentID != 1025 || gcRes.BannedAugmentsDetected[0].PUUID != "p-gc-1" {
		t.Fatalf("expected banned augment 1025 with PUUID p-gc-1 from augmentPlatformIds, got %+v", gcRes.BannedAugmentsDetected)
	}

	// 4. gameEndedInIGNBSurrender detected as Remake
	ignb := map[string]any{
		"gameId": 777009,
		"teams": []any{
			map[string]any{
				"teamId": 100,
				"players": []any{
					map[string]any{"gameEndedInIGNBSurrender": true},
				},
			},
		},
	}
	if !IsRemake(ignb) {
		t.Fatal("expected gameEndedInIGNBSurrender to be detected by IsRemake")
	}

	// 5. gameclient-eog-stats-block with BOTH teams, no localPlayer/isPlayerTeam -> resolves local Team 200 & WIN via localPUUID
	gcRedRaw := `{
		"gameId": 888999002,
		"statsBlock": {
			"queueId": 2400,
			"gameMode": "KIWI",
			"players": [
				{"puuid": "p-blue-1", "teamId": 100, "riotIdGameName": "蓝一", "championId": 126, "stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 40000, "LOSE": 1}},
				{"puuid": "p-red-me", "teamId": 200, "riotIdGameName": "红方本尊", "championId": 126, "augmentPlatformIds": [1310], "stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 52000, "WIN": 1}}
			]
		}
	}`
	var gcRed map[string]any
	if err := DecodeJSONUseNumber([]byte(gcRedRaw), &gcRed); err != nil {
		t.Fatal(err)
	}
	gcRedRes := NormalizeEogStatsBlockWithLocal(gcRed, "p-red-me", 0, nil, champs, false)
	if gcRedRes.MatchOutcome != "win" || len(gcRedRes.Players) != 1 || gcRedRes.Players[0].SummonerName != "红方本尊" || gcRedRes.Players[0].Team10p != "red" {
		t.Fatalf("expected red-team local player win filtered cleanly via localPUUID, got %+v", gcRedRes)
	}

	// 6. Mirror-match augment backfill matches by (team10p, championId) without cross-team contamination
	mirrorTarget := NormalizeEogStatsBlockWithLocal(map[string]any{
		"gameId":   "888999003",
		"queueId":  2400,
		"gameMode": "KIWI",
		"teams": []any{
			map[string]any{"teamId": 100, "players": []any{
				map[string]any{"riotIdGameName": "蓝杰斯", "championId": 126, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 40000}},
			}},
			map[string]any{"teamId": 200, "players": []any{
				map[string]any{"riotIdGameName": "红杰斯", "championId": 126, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 42000}},
			}},
		},
	}, "", 0, nil, champs, true)
	mirrorDetail := map[string]any{
		"gameId":   "888999003",
		"queueId":  2400,
		"gameMode": "KIWI",
		"participants": []any{
			map[string]any{"participantId": 1, "teamId": 100, "championId": 126, "stats": map[string]any{"playerAugment1": 1001}},
			map[string]any{"participantId": 2, "teamId": 200, "championId": 126, "stats": map[string]any{"playerAugment1": 1025}},
		},
	}
	if !BackfillAugmentsFromMatchDetail(&mirrorTarget, mirrorDetail, champs) {
		t.Fatal("expected mirror-match augment backfill to succeed")
	}
	if len(mirrorTarget.Players[0].Augments) != 1 || mirrorTarget.Players[0].Augments[0] != 1001 {
		t.Fatalf("blue Jayce must receive 1001 (not red Jayce's 1025!), got %+v", mirrorTarget.Players[0].Augments)
	}
	if len(mirrorTarget.Players[1].Augments) != 1 || mirrorTarget.Players[1].Augments[0] != 1025 {
		t.Fatalf("red Jayce must receive 1025, got %+v", mirrorTarget.Players[1].Augments)
	}
}

func TestExtractSessionTeamFloorsFallback(t *testing.T) {
	champs := NewChampionLookup()
	sess := map[string]any{
		"phase": "InProgress",
		"gameData": map[string]any{
			"gameId": 99001122,
			"queue":  map[string]any{"id": 2400, "gameMode": "KIWI", "mapId": 12},
			"teamOne": []any{
				map[string]any{"puuid": "e1", "summonerId": 1, "riotIdGameName": "敌一"},
				map[string]any{"puuid": "e2", "summonerId": 2, "riotIdGameName": "敌二"},
			},
			"teamTwo": []any{
				map[string]any{"puuid": "p-a", "summonerId": 11, "riotIdGameName": "炫神", "riotIdTagLine": "1004"},
				map[string]any{"puuid": "p-b", "summonerId": 12, "riotIdGameName": "Deft", "riotIdTagLine": "55761"},
				map[string]any{"puuid": "p-c", "summonerId": 13, "riotIdGameName": "任朝暮OwO", "riotIdTagLine": "33998"},
				map[string]any{"puuid": "p-d", "summonerId": 14, "riotIdGameName": "41200002", "riotIdTagLine": "73810"},
				map[string]any{"puuid": "p-e", "summonerId": 15, "riotIdGameName": "听细雨点点", "riotIdTagLine": "60711"},
			},
			"playerChampionSelections": []any{
				map[string]any{"puuid": "p-a", "championId": 126},
				map[string]any{"puuid": "p-c", "championId": 99},
			},
		},
	}

	floors := ExtractSessionTeamFloors(sess, "p-a", 11, champs)
	if floors == nil || len(floors.Entries) != 5 {
		t.Fatalf("expected 5 session team floor entries, got %+v", floors)
	}
	if floors.ResolveFloor("p-a", 0, "", 0, "") != 1 ||
		floors.ResolveFloor("p-c", 0, "", 0, "") != 3 ||
		floors.ResolveFloor("p-e", 0, "", 0, "") != 5 {
		t.Fatalf("unexpected floor order: %+v", floors.Entries)
	}
	if floors.Entries[0].ChampionID != 126 || floors.Entries[2].ChampionID != 99 {
		t.Fatalf("expected championId backfilled from playerChampionSelections, got %+v", floors.Entries)
	}
}

func TestNormalizeMatchDetailSortsByParticipantIDAndRejectsDuplicateFloors(t *testing.T) {
	champs := NewChampionLookup()
	detailRaw := `{
		"gameId": 778899,
		"queueId": 2400,
		"gameMode": "KIWI",
		"gameDuration": 960,
		"participantIdentities": [
			{"participantId": 1, "player": {"puuid": "p1", "summonerId": 1, "gameName": "一号"}},
			{"participantId": 2, "player": {"puuid": "p2", "summonerId": 2, "gameName": "二号"}},
			{"participantId": 3, "player": {"puuid": "p3", "summonerId": 3, "gameName": "三号"}},
			{"participantId": 4, "player": {"puuid": "p4", "summonerId": 4, "gameName": "四号"}},
			{"participantId": 5, "player": {"puuid": "p5", "summonerId": 5, "gameName": "五号"}}
		],
		"participants": [
			{"participantId": 5, "teamId": 100, "championId": 126, "stats": {"win": true, "totalDamageDealtToChampions": 50000}},
			{"participantId": 2, "teamId": 100, "championId": 145, "stats": {"win": true, "totalDamageDealtToChampions": 20000}},
			{"participantId": 4, "teamId": 100, "championId": 99,  "stats": {"win": true, "totalDamageDealtToChampions": 40000}},
			{"participantId": 1, "teamId": 100, "championId": 103, "stats": {"win": true, "totalDamageDealtToChampions": 10000}},
			{"participantId": 3, "teamId": 100, "championId": 222, "stats": {"win": true, "totalDamageDealtToChampions": 30000}}
		]
	}`
	var detail map[string]any
	if err := json.Unmarshal([]byte(detailRaw), &detail); err != nil {
		t.Fatal(err)
	}
	res := NormalizeMatchDetail(detail, "p1", 1, nil, champs, false)
	if len(res.Players) != 5 {
		t.Fatalf("expected 5 players, got %d", len(res.Players))
	}
	wantOrder := []string{"一号", "二号", "三号", "四号", "五号"}
	for i, want := range wantOrder {
		if res.Players[i].SummonerName != want || res.Players[i].Floor != 0 {
			t.Fatalf("index %d: want %s (floor=0), got %+v", i, want, res.Players[i])
		}
	}

	// Duplicate floors must not trigger floor re-sorting
	dupFloors := &FloorSnapshot{
		byPUUID: map[string]int{
			"p5": 1,
			"p4": 1,
			"p3": 2,
			"p2": 3,
			"p1": 4,
		},
	}
	resDup := NormalizeMatchDetail(detail, "p1", 1, dupFloors, champs, false)
	for i, want := range wantOrder {
		if resDup.Players[i].SummonerName != want {
			t.Fatalf("duplicate floors unexpectedly reordered player %d: want %s, got %+v", i, want, resDup.Players[i])
		}
	}
}
