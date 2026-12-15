package lcu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
)

func TestExtractCoplayEnemyCoPlayersAndTagLine(t *testing.T) {
	detail := map[string]any{
		"gameId":       999001,
		"gameCreation": float64(1734000000000),
		"gameDuration": 900,
		"queueId":      2400,
		"gameMode":     "KIWI",
		"mapId":        12,
		"participantIdentities": []any{
			map[string]any{"participantId": 1, "player": map[string]any{"puuid": "p-me", "gameName": "眼泪成诗", "tagLine": "45213"}},
			map[string]any{"participantId": 2, "player": map[string]any{"puuid": "p-a1", "gameName": "队友甲", "tagLine": "1001"}},
			map[string]any{"participantId": 3, "player": map[string]any{"puuid": "p-a2", "gameName": "队友乙", "tagLine": "1002"}},
			map[string]any{"participantId": 6, "player": map[string]any{"puuid": "p-e1", "gameName": "眼泪成诗", "tagLine": "96365"}},
			map[string]any{"participantId": 7, "player": map[string]any{"puuid": "p-e2", "gameName": "楚岩cy", "tagLine": "8888"}},
		},
		"participants": []any{
			map[string]any{"participantId": 1, "teamId": 100, "championId": 1},
			map[string]any{"participantId": 2, "teamId": 100, "championId": 2},
			map[string]any{"participantId": 3, "teamId": 100, "championId": 3},
			map[string]any{"participantId": 6, "teamId": 200, "championId": 4},
			map[string]any{"participantId": 7, "teamId": 200, "championId": 5},
		},
	}

	rec := ExtractCoplayFromMatchDetail(detail, "p-me", 0)
	if rec == nil {
		t.Fatal("expected non-nil MatchCoplayRecord")
	}
	if rec.IsCustom {
		t.Fatal("expected IsCustom=false")
	}
	if len(rec.CoPlayers) != 2 {
		t.Fatalf("expected 2 ally CoPlayers, got %+v", rec.CoPlayers)
	}
	if rec.CoPlayers[0].TagLine != "1001" || rec.CoPlayers[1].TagLine != "1002" {
		t.Fatalf("expected ally TagLines preserved, got %+v", rec.CoPlayers)
	}
	if len(rec.EnemyCoPlayers) != 2 {
		t.Fatalf("expected 2 EnemyCoPlayers, got %+v", rec.EnemyCoPlayers)
	}
	if rec.EnemyCoPlayers[0].PUUID != "p-e1" || rec.EnemyCoPlayers[0].TagLine != "96365" ||
		rec.EnemyCoPlayers[1].PUUID != "p-e2" || rec.EnemyCoPlayers[1].TagLine != "8888" {
		t.Fatalf("unexpected EnemyCoPlayers: %+v", rec.EnemyCoPlayers)
	}

	// Custom game: all other humans are CoPlayers, EnemyCoPlayers stays empty
	detail["gameType"] = "CUSTOM_GAME"
	recCustom := ExtractCoplayFromMatchDetail(detail, "p-me", 0)
	if recCustom == nil || !recCustom.IsCustom {
		t.Fatalf("expected custom MatchCoplayRecord, got %+v", recCustom)
	}
	if len(recCustom.CoPlayers) != 4 || len(recCustom.EnemyCoPlayers) != 0 {
		t.Fatalf("custom match should put all 4 others into CoPlayers and 0 into EnemyCoPlayers, got co=%d enemy=%d",
			len(recCustom.CoPlayers), len(recCustom.EnemyCoPlayers))
	}
}

func TestItemPriceLookupHydrateFromLCU(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lol-game-data/assets/v1/items.json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[
			{"id": 220013, "name": "魄罗佳肴", "price": 0, "priceTotal": 0},
			{"id": 2051, "name": "守护者号角", "price": 950, "priceTotal": 950},
			{"id": 3078, "name": "三相之力", "price": 333, "priceTotal": 3333},
			{"id": 9999, "name": "仅基础价装备", "price": 500}
		]`))
	}))
	defer srv.Close()

	client := NewClientWithBaseURL(srv.URL, Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	lookup := NewItemPriceLookup()
	count := lookup.HydrateFromLCU(context.Background(), client)
	if count != 4 {
		t.Fatalf("expected 4 hydrated items, got %d", count)
	}
	snap := lookup.Snapshot()
	if v, ok := snap[220013]; !ok || v != 0 {
		t.Fatalf("expected free item 220013 -> 0 (ok=true), got %d ok=%v", v, ok)
	}
	if snap[2051] != 950 || snap[3078] != 3333 || snap[9999] != 500 {
		t.Fatalf("unexpected item price snapshot: %+v", snap)
	}
}

func TestFloorSnapshotResolveFloorDuplicateNames(t *testing.T) {
	session := map[string]any{
		"myTeam": []any{
			map[string]any{"cellId": 1, "puuid": "p-blue", "gameName": "眼泪成诗", "tagLine": "45213", "championId": 103},
			map[string]any{"cellId": 2, "puuid": "p-dup", "gameName": "眼泪成诗", "tagLine": "96365", "championId": 157},
			map[string]any{"cellId": 3, "puuid": "p-uniq", "gameName": "唯一队友", "tagLine": "0001", "championId": 86},
		},
	}
	floors := ExtractChampSelectFloors(session, NewChampionLookup())
	if floors == nil || len(floors.Entries) != 3 {
		t.Fatalf("expected 3 floor entries, got %+v", floors)
	}
	if f := floors.ResolveFloor("p-blue", 0, "眼泪成诗#96365", 0, ""); f != 1 {
		t.Fatalf("PUUID must win over conflicting name/tag: expected floor 1, got %d", f)
	}
	if f := floors.ResolveFloor("", 0, "眼泪成诗#96365", 0, ""); f != 2 {
		t.Fatalf("full gameName#tagLine must resolve duplicate name to floor 2, got %d", f)
	}
	if f := floors.ResolveFloor("", 0, "眼泪成诗#45213", 0, ""); f != 1 {
		t.Fatalf("full gameName#tagLine must resolve duplicate name to floor 1, got %d", f)
	}
	if f := floors.ResolveFloor("", 0, "眼泪成诗", 0, ""); f != 0 {
		t.Fatalf("ambiguous bare duplicate name without PUUID or tagLine must return 0, got %d", f)
	}
	if f := floors.ResolveFloor("", 0, "唯一队友", 0, ""); f != 3 {
		t.Fatalf("unambiguous bare name must resolve to floor 3, got %d", f)
	}
}

func TestBackfillAugmentsNoCrossTeamDuplicateNameContamination(t *testing.T) {
	// Blue local player: 眼泪成诗#45213 (PUUID p-blue, championId 103) has NO banned augments.
	// Red enemy player:  眼泪成诗#96365 (PUUID p-red, championId 157) picked banned augment 1025 (恶魔契约).
	eog := map[string]any{
		"gameId":       11574635840,
		"gameMode":     "KIWI",
		"queueType":    "KIWI",
		"mapId":        12,
		"gameLength":   1100,
		"localPlayer": map[string]any{
			"puuid":  "p-blue",
			"teamId": 100,
		},
		"teams": []any{
			map[string]any{
				"teamId":        100,
				"isPlayerTeam":  true,
				"players": []any{
					map[string]any{
						"puuid": "p-blue", "riotIdGameName": "眼泪成诗", "riotIdTagLine": "45213",
						"championId": 103, "teamId": 100,
						"stats": map[string]any{
							"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 42000,
							"CHAMPIONS_KILLED":                10,
							"NUM_DEATHS":                      5,
							"ASSISTS":                         15,
						},
					},
				},
			},
			map[string]any{
				"teamId":       200,
				"isPlayerTeam": false,
				"players": []any{
					map[string]any{
						"puuid": "p-red", "riotIdGameName": "眼泪成诗", "riotIdTagLine": "96365",
						"championId": 157, "teamId": 200,
						"stats": map[string]any{
							"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 35000,
							"PLAYER_AUGMENT_1":                1025,
						},
					},
				},
			},
		},
	}

	detail := map[string]any{
		"gameId":       11574635840,
		"queueId":      2400,
		"gameMode":     "KIWI",
		"mapId":        12,
		"gameDuration": 1100,
		"participantIdentities": []any{
			map[string]any{"participantId": 1, "player": map[string]any{"puuid": "p-blue", "gameName": "眼泪成诗", "tagLine": "45213"}},
			map[string]any{"participantId": 6, "player": map[string]any{"puuid": "p-red", "gameName": "眼泪成诗", "tagLine": "96365"}},
		},
		"participants": []any{
			map[string]any{
				"participantId": 1, "teamId": 100, "championId": 103,
				"stats": map[string]any{
					"totalDamageDealtToChampions": 42000,
					"playerAugment1":              1001,
				},
			},
			map[string]any{
				"participantId": 6, "teamId": 200, "championId": 157,
				"stats": map[string]any{
					"totalDamageDealtToChampions": 35000,
					"playerAugment1":              1025,
				},
			},
		},
	}

	p := NormalizeEogStatsBlockWithLocal(eog, "p-blue", 0, nil, NewChampionLookup(), false)
	if len(p.Players) != 1 || p.Players[0].PUUID != "p-blue" {
		t.Fatalf("expected only blue local player, got %+v", p.Players)
	}
	if len(p.BannedAugmentsDetected) != 0 {
		t.Fatalf("Red duplicate-name player's banned augment leaked into EOG blue player: %+v", p.BannedAugmentsDetected)
	}

	// Test BackfillAugmentsFromMatchDetail when Blue player's PUUID is intact -> MUST get 1001, NEVER 1025
	champs := NewChampionLookup()
	BackfillAugmentsFromMatchDetail(&p, detail, champs)
	if len(p.BannedAugmentsDetected) != 0 {
		t.Fatalf("Red duplicate-name banned augment 1025 leaked during BackfillAugmentsFromMatchDetail: %+v", p.BannedAugmentsDetected)
	}
	if len(p.Players[0].Augments) != 1 || p.Players[0].Augments[0] != 1001 {
		t.Fatalf("expected blue player augment [1001], got %+v", p.Players[0].Augments)
	}

	// Test cross-team guard even when target player lacks PUUID (only Team + ChampionID + SummonerName)
	pCross := NormalizeEogStatsBlockWithLocal(eog, "p-blue", 0, nil, champs, false)
	pCross.Players[0].PUUID = ""
	pCross.Players[0].Augments = nil
	detailOnlyRed := map[string]any{
		"gameId":       11574635840,
		"queueId":      2400,
		"gameMode":     "KIWI",
		"mapId":        12,
		"gameDuration": 1100,
		"participantIdentities": []any{
			map[string]any{"participantId": 6, "player": map[string]any{"puuid": "p-red", "gameName": "眼泪成诗", "tagLine": "96365"}},
		},
		"participants": []any{
			map[string]any{
				"participantId": 6, "teamId": 200, "championId": 157,
				"stats": map[string]any{"totalDamageDealtToChampions": 35000, "playerAugment1": 1025},
			},
		},
	}
	BackfillAugmentsFromMatchDetail(&pCross, detailOnlyRed, champs)
	if len(pCross.BannedAugmentsDetected) != 0 || len(pCross.Players[0].Augments) != 0 {
		t.Fatalf("enemy duplicate-name banned augment MUST NOT cross-team backfill onto blue ally: augments=%+v banned=%+v",
			pCross.Players[0].Augments, pCross.BannedAugmentsDetected)
	}
}

func TestExtractCoplayFromEogCapturesAlliesEnemiesAndCustom(t *testing.T) {
	eog := map[string]any{
		"gameId":          99887766,
		"queueId":         2400,
		"gameMode":        "KIWI",
		"gameLength":      1020,
		"endOfGameResult": "GameComplete",
		"localPlayer":     map[string]any{"teamId": 100, "puuid": "p-me"},
		"teams": []any{
			map[string]any{
				"teamId":       100,
				"isPlayerTeam": true,
				"players": []any{
					map[string]any{"puuid": "p-me", "riotIdGameName": "我方本人", "riotIdTagLine": "1001", "isLocalPlayer": true},
					map[string]any{"puuid": "p-a1", "riotIdGameName": "队友甲", "riotIdTagLine": "2001"},
					map[string]any{"puuid": "p-a2", "riotIdGameName": "队友乙", "riotIdTagLine": "2002"},
				},
			},
			map[string]any{
				"teamId": 200,
				"players": []any{
					map[string]any{"puuid": "p-e1", "riotIdGameName": "楚岩cy", "riotIdTagLine": "8888"},
					map[string]any{"puuid": "p-e2", "riotIdGameName": "薄荷水", "riotIdTagLine": "9999"},
				},
			},
		},
	}
	rec := ExtractCoplayFromEog(eog, "p-me", 0)
	if rec == nil {
		t.Fatalf("expected non-nil MatchCoplayRecord from EOG")
	}
	if rec.HumanCount != 3 || len(rec.CoPlayers) != 2 || len(rec.EnemyCoPlayers) != 2 {
		t.Fatalf("unexpected EOG coplay record: human=%d allies=%+v enemies=%+v", rec.HumanCount, rec.CoPlayers, rec.EnemyCoPlayers)
	}
	if rec.EnemyCoPlayers[0].PUUID != "p-e1" || rec.EnemyCoPlayers[0].TagLine != "8888" {
		t.Fatalf("expected enemy tagLine/PUUID preserved, got %+v", rec.EnemyCoPlayers[0])
	}

	// Custom EOG puts both teams into CoPlayers and leaves EnemyCoPlayers empty
	eogCustom := map[string]any{
		"gameId":   99887767,
		"gameType": "CUSTOM_GAME",
		"teams":    eog["teams"],
	}
	recCustom := ExtractCoplayFromEog(eogCustom, "p-me", 0)
	if recCustom == nil || !recCustom.IsCustom || len(recCustom.CoPlayers) != 4 || len(recCustom.EnemyCoPlayers) != 0 {
		t.Fatalf("unexpected custom EOG coplay record: %+v", recCustom)
	}
}

func TestBackfillAugmentsTagLineConflictGuardWithoutPUUIDOrChamp(t *testing.T) {
	target := &cloud.MatchIngestPayload{
		GameID: "11574635840",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "眼泪成诗#45213", Team10p: "blue"},
		},
	}
	source := []cloud.MatchIngestPlayer{
		{SummonerName: "眼泪成诗#96365", Team10p: "blue", Augments: []int{1025}},
	}
	if backfillAugmentsFromPlayers(target, source) {
		t.Fatalf("expected different #TagLine to be blocked from bare-name augment backfill, got %+v", target.Players[0].Augments)
	}
	if len(target.Players[0].Augments) != 0 || len(target.BannedAugmentsDetected) != 0 {
		t.Fatalf("different #TagLine leaked banned augment: %+v", target)
	}
}
