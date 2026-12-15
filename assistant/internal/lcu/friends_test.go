package lcu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFetchFriendsIncludesOfflineFriendsAndNotes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-chat/v1/friends" {
			_, _ = w.Write([]byte(`[
				{"puuid":"f1-uuid","gameName":"老陈","gameTag":"2077","availability":"offline","note":"大乱斗车友","groupId":1},
				{"puuid":"f2-uuid","name":"阿伟#8848","availability":"chat","note":""},
				{"puuid":"00000000-0000-0000-0000-000000000000","gameName":"无效","name":""}
			]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := NewClientWithBaseURL(srv.URL, Credentials{Port: 1, Password: "tok", Protocol: "http"}, 2*time.Second)
	friends, err := FetchFriends(context.Background(), client)
	if err != nil {
		t.Fatalf("FetchFriends failed: %v", err)
	}
	if len(friends) != 3 {
		t.Fatalf("expected 3 parsed friends, got %+v", friends)
	}
	if friends[0].PUUID != "f1-uuid" || friends[0].GameName != "老陈" || friends[0].TagLine != "2077" || friends[0].Note != "大乱斗车友" {
		t.Fatalf("unexpected first friend: %+v", friends[0])
	}
	if friends[1].PUUID != "f2-uuid" || friends[1].GameName != "阿伟" || friends[1].TagLine != "8848" {
		t.Fatalf("unexpected second friend: %+v", friends[1])
	}
	if friends[2].PUUID != "" {
		t.Fatalf("expected all-zero PUUID cleaned, got %q", friends[2].PUUID)
	}
}

func TestExtractSessionPartyGroupsAndDegradation(t *testing.T) {
	// 1. With non-zero teamParticipantId (2 friends sharing party 77, 1 random in party 88)
	var sess map[string]any
	err := DecodeJSONUseNumber([]byte(`{
		"gameData": {
			"gameId": 9876543210,
			"teamOne": [
				{"puuid": "me", "summonerId": 1001, "riotIdGameName": "我", "teamParticipantId": 77},
				{"puuid": "f1", "summonerId": 1002, "riotIdGameName": "好友一", "teamParticipantId": 77},
				{"puuid": "s1", "summonerId": 1003, "riotIdGameName": "路人一", "teamParticipantId": 88}
			],
			"teamTwo": [
				{"puuid": "e1", "summonerId": 2001, "riotIdGameName": "敌方一", "teamParticipantId": 77}
			]
		}
	}`), &sess)
	if err != nil {
		t.Fatal(err)
	}
	snap := ExtractSessionPartyGroups(sess, "me", 1001)
	if snap == nil || !snap.HasPartyData || snap.GameID != "9876543210" || snap.LocalPartyID != "77" {
		t.Fatalf("unexpected session party snap: %+v", snap)
	}
	if !snap.SamePartyPUUIDs["me"] || !snap.SamePartyPUUIDs["f1"] || snap.SamePartyPUUIDs["s1"] || snap.SamePartyPUUIDs["e1"] {
		t.Fatalf("expected only same-team party 77 members {me, f1}, got %+v", snap.SamePartyPUUIDs)
	}

	// 2. When Riot omits teamParticipantId (0/missing), gracefully degrades with HasPartyData=false
	var emptySess map[string]any
	_ = DecodeJSONUseNumber([]byte(`{
		"gameData": {
			"gameId": 9876543211,
			"teamOne": [
				{"puuid": "me", "summonerId": 1001, "teamParticipantId": 0},
				{"puuid": "f1", "summonerId": 1002}
			]
		}
	}`), &emptySess)
	snap2 := ExtractSessionPartyGroups(emptySess, "me", 1001)
	if snap2 == nil || snap2.HasPartyData {
		t.Fatalf("expected graceful degradation HasPartyData=false, got %+v", snap2)
	}
}

func TestExtractCoplayFromMatchDetailStandardAndCustom10p(t *testing.T) {
	// Standard ARAM: only same-team human teammates (excluding self and enemy team)
	var std map[string]any
	_ = DecodeJSONUseNumber([]byte(`{
		"gameId": 50001,
		"queueId": 2400,
		"gameType": "MATCHED_GAME",
		"gameCreation": 1734200000000,
		"participantIdentities": [
			{"participantId": 1, "player": {"puuid": "me", "gameName": "自己"}},
			{"participantId": 2, "player": {"puuid": "ally1", "gameName": "队友甲"}},
			{"participantId": 3, "player": {"puuid": "enemy1", "gameName": "对手乙"}}
		],
		"participants": [
			{"participantId": 1, "teamId": 100},
			{"participantId": 2, "teamId": 100},
			{"participantId": 3, "teamId": 200}
		]
	}`), &std)
	rec := ExtractCoplayFromMatchDetail(std, "me", 0)
	if rec == nil || rec.IsCustom || len(rec.CoPlayers) != 1 || rec.CoPlayers[0].PUUID != "ally1" || rec.CreatedAtMs != 1734200000000 {
		t.Fatalf("unexpected standard coplay record: %+v", rec)
	}

	// 10p Custom game: BOTH blue and red team human players count toward co-play (excluding self and bots)
	var cust map[string]any
	_ = DecodeJSONUseNumber([]byte(`{
		"gameId": 50002,
		"queueId": 3270,
		"gameType": "CUSTOM_GAME",
		"gameCreationDate": "2026-12-14T14:00:00Z",
		"participantIdentities": [
			{"participantId": 1, "player": {"puuid": "me", "gameName": "自己"}},
			{"participantId": 2, "player": {"puuid": "blue2", "gameName": "蓝二"}},
			{"participantId": 3, "player": {"puuid": "red1", "gameName": "红一"}},
			{"participantId": 4, "player": {"puuid": "bot1", "gameName": "电脑"}}
		],
		"participants": [
			{"participantId": 1, "teamId": 100},
			{"participantId": 2, "teamId": 100},
			{"participantId": 3, "teamId": 200},
			{"participantId": 4, "teamId": 200, "isBot": true}
		]
	}`), &cust)
	crec := ExtractCoplayFromMatchDetail(cust, "me", 0)
	if crec == nil || !crec.IsCustom || len(crec.CoPlayers) != 2 || crec.CreatedAtMs == 0 {
		t.Fatalf("expected custom 10p coplay to include both blue & red human players (2), got %+v", crec)
	}

	// Standard ARAM where local player cannot be matched (localTeamID == 0) must return nil (never count enemies!)
	if nilRec := ExtractCoplayFromMatchDetail(std, "unknown-local-puuid", 0); nilRec != nil {
		t.Fatalf("expected nil coplay record when local player team cannot be identified in standard match, got %+v", nilRec)
	}

	// Custom game bot with EmptyPUUID + summonerId=0 and omitted isBot flag must be filtered out
	var custEmptyBot map[string]any
	_ = DecodeJSONUseNumber([]byte(`{
		"gameId": 50003,
		"queueId": 0,
		"gameType": "CUSTOM_GAME",
		"participantIdentities": [
			{"participantId": 1, "player": {"puuid": "me", "summonerId": 1001, "gameName": "自己"}},
			{"participantId": 2, "player": {"puuid": "red1", "summonerId": 1002, "gameName": "红一"}},
			{"participantId": 3, "player": {"puuid": "00000000-0000-0000-0000-000000000000", "summonerId": 0, "summonerName": "Garen Bot"}}
		],
		"participants": [
			{"participantId": 1, "teamId": 100},
			{"participantId": 2, "teamId": 200},
			{"participantId": 3, "teamId": 200}
		]
	}`), &custEmptyBot)
	brec := ExtractCoplayFromMatchDetail(custEmptyBot, "me", 1001)
	if brec == nil || len(brec.CoPlayers) != 1 || brec.CoPlayers[0].PUUID != "red1" {
		t.Fatalf("expected EmptyPUUID+sid=0 AI bot filtered out, got %+v", brec)
	}
}

func TestExtractLobbySnapshotExtractsPartyID(t *testing.T) {
	var raw map[string]any
	_ = DecodeJSONUseNumber([]byte(`{
		"partyId": "party-uuid-999",
		"gameConfig": {"queueId": 2400, "gameMode": "KIWI", "mapId": 12},
		"members": [{"puuid": "p1", "gameName": "房主", "isLeader": true}]
	}`), &raw)
	snap := ExtractLobbySnapshot(raw)
	if snap == nil || snap.PartyID != "party-uuid-999" {
		t.Fatalf("expected partyId extracted, got %+v", snap)
	}
}
