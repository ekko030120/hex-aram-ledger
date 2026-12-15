package lcu

import (
	"strings"
	"testing"
)

// Rows taken from the client's own queue table (/lol-game-queues/v1/queues, CN client, 2026-12):
// only matchmade / ranked / custom 极地大乱斗 and 海克斯大乱斗 count; everything else never does.
func TestClassifyGameAgainstTheClientQueueTable(t *testing.T) {
	cases := []struct {
		queueID int
		mapID   int
		mode    string
		qType   string
		custom  bool
		counted bool
		hextech bool
		label   string
	}{
		{450, 12, "ARAM", "ARAM_UNRANKED_5x5", false, true, false, "极地大乱斗"},
		{720, 12, "ARAM", "ARAM_CLASH", false, true, false, "极地大乱斗"},
		{4450, 120, "ARAM", "ARAM_UNRANKED_5x5", false, true, false, "极地大乱斗"},
		{3200, 12, "ARAM", "ARAM_UNRANKED_5x5", true, true, false, "极地大乱斗"},
		{2400, 12, "KIWI", "KIWI", false, true, true, "海克斯大乱斗"},
		{2401, 12, "KIWI", "KIWI", false, true, true, "海克斯大乱斗"},
		{2410, 12, "KIWI", "KIWI_RANKED", false, true, true, "海克斯大乱斗"},
		{2450, 12, "KIWI_JADE", "KIWI", false, true, true, "海克斯大乱斗"},
		{3270, 12, "KIWI", "KIWI", true, true, true, "海克斯大乱斗"},
		{3280, 12, "KIWI_JADE", "KIWI", true, true, true, "海克斯大乱斗"},
		// Howling Abyss queues that are not a 5v5 PvP ARAM
		{452, 12, "ARAM", "ARAM_UNRANKED_1x1", false, false, false, "极地大乱斗 1v1"},
		{860, 12, "ARAM", "ARAM_BOT", false, false, false, "极地大乱斗人机"},
		{861, 12, "ARAM", "ARAM_BOT", false, false, false, "极地大乱斗人机"},
		{4452, 120, "ARAM", "ARAM_BOT", false, false, false, "极地大乱斗人机"},
		{920, 12, "KINGPORO", "KINGPORO", false, false, false, "魄罗王"},
		// Other modes
		{420, 11, "CLASSIC", "RANKED_SOLO_5x5", false, false, false, "召唤师峡谷"},
		{490, 11, "CLASSIC", "NORMAL", false, false, false, "召唤师峡谷"},
		{480, 11, "SWIFTPLAY", "SWIFTPLAY", false, false, false, "召唤师峡谷"},
		{0, 11, "CLASSIC", "", true, false, false, "召唤师峡谷"}, // 自定义 5v5 召唤师峡谷
		{1700, 30, "CHERRY", "CHERRY", false, false, false, "斗魂竞技场"},
		{900, 11, "URF", "URF", false, false, false, "无限火力"},
		{1020, 11, "ONEFORALL", "ONEFORALL", false, false, false, "克隆大作战"},
		{1300, 21, "NEXUSBLITZ", "NEXUSBLITZ", false, false, false, "极限闪击"},
		{1400, 11, "ULTBOOK", "ULTBOOK", false, false, false, "终极魔典"},
		{1810, 33, "STRAWBERRY", "STRAWBERRY", false, false, false, "无尽狂潮"},
		{0, 11, "PRACTICETOOL", "", true, false, false, "训练模式"},
		{2300, 35, "BRAWL", "BRAWL", false, false, false, "其他模式（BRAWL）"},
	}
	for _, c := range cases {
		gameType := "MATCHED_GAME"
		if c.custom {
			gameType = "CUSTOM_GAME"
		}
		// 1. match-history entry / detail (queueId + mapId + gameMode)
		history := map[string]any{"queueId": c.queueID, "mapId": c.mapID, "gameMode": c.mode, "gameType": gameType}
		// 2. end-of-game stats block (gameMode + queueType, usually no queueId / mapId)
		eog := map[string]any{"gameMode": c.mode, "queueType": c.qType, "gameType": gameType}
		for shape, payload := range map[string]map[string]any{"history": history, "eog": eog} {
			v := ClassifyGame(payload)
			if v.Counted != c.counted || v.Hextech != c.hextech || v.Label != c.label || !v.Known {
				t.Errorf("q=%d %s (%s): got %+v, want counted=%v hextech=%v label=%q", c.queueID, c.mode, shape, v, c.counted, c.hextech, c.label)
			}
			if IsAramOrHextechGame(payload) != c.counted || IsHextechQueueOrMode(payload) != (c.counted && c.hextech) {
				t.Errorf("q=%d %s (%s): boolean helpers disagree with the verdict", c.queueID, c.mode, shape)
			}
		}
		// 3. in-game live data (gameMode + map only; bots / 1v1 are caught by queue or isBot elsewhere)
		if !strings.Contains(c.label, "人机") && !strings.Contains(c.label, "1v1") {
			if v := ClassifyGameMode(c.mode, c.mapID); v.Counted != c.counted || v.Hextech != c.hextech {
				t.Errorf("live q=%d %s: got %+v", c.queueID, c.mode, v)
			}
		}
	}
}

func TestClassifyGameWithoutGameModeOnlyTrustsUnambiguousQueueInfo(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]any
		counted bool
		known   bool
	}{
		{"queueType ARAM", map[string]any{"queueType": "ARAM_UNRANKED_5x5"}, true, true},
		{"queueId 2400", map[string]any{"queueId": 2400}, true, true},
		{"queueId 450", map[string]any{"queueId": 450}, true, true},
		{"queueId 860 bots", map[string]any{"queueId": 860}, false, true},
		{"queueId 420", map[string]any{"queueId": 420}, false, true},
		{"howling abyss custom", map[string]any{"gameType": "CUSTOM_GAME", "mapId": 12}, true, true},
		{"rift custom", map[string]any{"gameType": "CUSTOM_GAME", "mapId": 11}, false, true},
		// Says nothing about the mode: not counted, but not "known other mode" either, so the
		// assistant waits for the match-history detail instead of writing the game off.
		{"custom without map", map[string]any{"gameType": "CUSTOM_GAME"}, false, false},
	}
	for _, c := range cases {
		v := ClassifyGame(c.payload)
		if v.Counted != c.counted || v.Known != c.known {
			t.Errorf("%s: got %+v, want counted=%v known=%v", c.name, v, c.counted, c.known)
		}
	}
}

func TestMatchDetailIsLabelledNormalOrHextechAram(t *testing.T) {
	build := func(queueID, mode string, augment string) map[string]any {
		raw := `{
			"gameId": 7001, "queueId": ` + queueID + `, "mapId": 12, "gameMode": "` + mode + `", "gameType": "MATCHED_GAME", "gameDuration": 1100,
			"participantIdentities": [
				{"participantId": 1, "player": {"puuid": "me", "gameName": "本人"}},
				{"participantId": 2, "player": {"puuid": "mate", "gameName": "队友"}}
			],
			"participants": [
				{"participantId": 1, "teamId": 100, "championId": 1, "stats": {"win": true, "totalDamageDealtToChampions": 30000` + augment + `}},
				{"participantId": 2, "teamId": 100, "championId": 2, "stats": {"win": true, "totalDamageDealtToChampions": 25000}}
			]
		}`
		var m map[string]any
		if err := DecodeJSONUseNumber([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	normal := NormalizeMatchDetail(build("450", "ARAM", ""), "me", 0, nil, NewChampionLookup(), false)
	if normal.QueueName != "极地大乱斗" || len(normal.Players) != 2 || normal.MatchOutcome != "win" {
		t.Fatalf("normal ARAM: %+v", normal)
	}
	hextech := NormalizeMatchDetail(build("2400", "KIWI", `, "playerAugment1": 1310`), "me", 0, nil, NewChampionLookup(), false)
	if hextech.QueueName != "海克斯大乱斗" {
		t.Fatalf("Hextech ARAM: %+v", hextech)
	}
}
