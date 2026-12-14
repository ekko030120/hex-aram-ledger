package lcu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestExtractLobbySnapshotStandardAndCustom10p(t *testing.T) {
	stdRaw := `{
		"gameConfig": {"queueId": 2400, "isCustom": false},
		"members": [
			{"puuid": "p1", "summonerId": 101, "gameName": "寒冰射日", "tagLine": "CN1", "summonerIconId": 5001, "isLeader": true},
			{"puuid": "p2", "summonerId": 102, "summonerName": "破败之王#2222", "summonerIconId": 5002, "isLeader": false}
		]
	}`
	var std map[string]any
	if err := json.Unmarshal([]byte(stdRaw), &std); err != nil {
		t.Fatal(err)
	}
	snap := ExtractLobbySnapshot(std)
	if snap == nil || snap.IsCustom || snap.QueueID != 2400 || len(snap.Members) != 2 {
		t.Fatalf("unexpected standard lobby snapshot: %+v", snap)
	}
	if !snap.Members[0].IsLeader || snap.Members[0].DisplayName != "寒冰射日" || snap.Members[0].ProfileIconID != 5001 {
		t.Fatalf("unexpected leader member: %+v", snap.Members[0])
	}
	if snap.Members[1].DisplayName != "破败之王" || snap.Members[1].TagLine != "2222" {
		t.Fatalf("expected stripped display name and tagLine, got: %+v", snap.Members[1])
	}

	customRaw := `{
		"gameConfig": {
			"queueId": 0,
			"isCustom": true,
			"customTeam100": [
				{"puuid": "b1", "summonerId": 201, "summonerName": "蓝方一楼"},
				{"puuid": "b2", "summonerId": 202, "summonerName": "蓝方二楼"}
			],
			"customTeam200": [
				{"puuid": "r1", "summonerId": 301, "summonerName": "红方一楼"},
				{"puuid": "rbot", "summonerId": 302, "summonerName": "人机", "isBot": true}
			]
		},
		"members": [
			{"puuid": "b1", "summonerId": 201, "gameName": "蓝方队长", "summonerIconId": 6001, "isLeader": true}
		]
	}`
	var cust map[string]any
	if err := json.Unmarshal([]byte(customRaw), &cust); err != nil {
		t.Fatal(err)
	}
	csnap := ExtractLobbySnapshot(cust)
	if csnap == nil || !csnap.IsCustom || len(csnap.Members) != 3 {
		t.Fatalf("unexpected custom 10p snapshot: %+v", csnap)
	}
	if csnap.Members[0].TeamID != 100 || !csnap.Members[0].IsLeader || csnap.Members[0].ProfileIconID != 6001 {
		t.Fatalf("expected merged leader/icon on custom team 100 member: %+v", csnap.Members[0])
	}
	if csnap.Members[2].TeamID != 200 || csnap.Members[2].DisplayName != "红方一楼" {
		t.Fatalf("unexpected custom team 200 member: %+v", csnap.Members[2])
	}

	// Spectators filtered out, EmptyPUUID cleaned, stale summonerInternalName marks NeedsNameLookup=true
	edgeRaw := `{
		"gameConfig": {"queueId": 2400, "isCustom": false},
		"members": [
			{"puuid": "p-stale", "summonerId": 501, "summonerInternalName": "legacy_internal_xyz", "summonerIconId": 7001, "isLeader": true},
			{"puuid": "00000000-0000-0000-0000-000000000000", "summonerId": 502, "gameName": "空PUUID玩家"},
			{"puuid": "p-spec", "summonerId": 503, "gameName": "观战观众", "isSpectator": true}
		]
	}`
	var edge map[string]any
	if err := DecodeJSONUseNumber([]byte(edgeRaw), &edge); err != nil {
		t.Fatal(err)
	}
	esnap := ExtractLobbySnapshot(edge)
	if esnap == nil || len(esnap.Members) != 2 {
		t.Fatalf("expected spectator filtered leaving 2 members, got %+v", esnap)
	}
	if !esnap.Members[0].NeedsNameLookup {
		t.Fatalf("expected member with only summonerInternalName to require Riot ID lookup: %+v", esnap.Members[0])
	}
	if esnap.Members[1].PUUID != "" {
		t.Fatalf("expected EmptyPUUID to be cleaned to empty string, got %q", esnap.Members[1].PUUID)
	}
}

func TestIsRemakeDetectionInEogAndMatchDetail(t *testing.T) {
	champs := NewChampionLookup()

	eogRemakeRaw := `{
		"gameId": 777001,
		"queueId": 2400,
		"gameLength": 195,
		"localPlayer": {"teamId": 100, "stats": {"GAME_ENDED_IN_EARLY_SURRENDER": 1}},
		"teams": [{
			"teamId": 100,
			"isWinningTeam": false,
			"players": [{"puuid":"p1","riotIdGameName":"炫神","championId":126,"stats":{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS":1200}}]
		}]
	}`
	var eog map[string]any
	_ = json.Unmarshal([]byte(eogRemakeRaw), &eog)
	res := NormalizeEogStatsBlock(eog, nil, champs, false)
	if res.MatchOutcome != "remake" {
		t.Fatalf("expected MatchOutcome=remake for early surrender EOG, got %q", res.MatchOutcome)
	}

	mhRemakeRaw := `{
		"gameId": 777002,
		"queueId": 450,
		"invalid": true,
		"gameDuration": 180,
		"participants": [{
			"participantId": 1,
			"teamId": 100,
			"championId": 99,
			"riotIdGameName": "阿伟",
			"stats": {"win": false, "gameEndedInEarlySurrender": true, "totalDamageDealtToChampions": 900}
		}]
	}`
	var mh map[string]any
	_ = json.Unmarshal([]byte(mhRemakeRaw), &mh)
	mhRes := NormalizeMatchDetail(mh, "", 0, nil, champs, false)
	if mhRes.MatchOutcome != "remake" {
		t.Fatalf("expected MatchOutcome=remake for invalid match detail, got %q", mhRes.MatchOutcome)
	}
}

func TestResolveSummonerProfileAndAssetProxyClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v2/summoners/puuid/puuid-1":
			_, _ = w.Write([]byte(`{"gameName":"极地霸主","tagLine":"6666","profileIconId":4567}`))
		case "/lol-summoner/v1/summoners/888":
			_, _ = w.Write([]byte(`{"displayName":"旧名玩家","profileIconId":1234}`))
		case "/lol-summoner/v1/current-summoner/summoner-profile":
			_, _ = w.Write([]byte(`{"backgroundSkinId":126001}`))
		case "/lol-game-data/assets/v1/champions/126.json":
			_, _ = w.Write([]byte(`{"skins":[{"id":126001,"splashPath":"/lol-game-data/assets/v1/champion-splashes/126/126001.jpg"}]}`))
		case "/lol-game-data/assets/v1/champion-splashes/126/126001.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("FAKEJPEG"))
		case "/lol-game-data/assets/v1/profile-icons/4567.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("ICONDATA"))
		case "/lol-game-data/assets/v1/champion-icons/126.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("CHAMPDATA"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClientWithBaseURL(srv.URL, Credentials{Port: 1, Password: "tok", Protocol: "http"}, 2*time.Second)
	ctx := context.Background()

	prof1, ok := ResolveSummonerProfile(ctx, client, "puuid-1", 0)
	if !ok || prof1.GameName != "极地霸主" || prof1.ProfileIconID != 4567 {
		t.Fatalf("unexpected puuid profile: %+v ok=%v", prof1, ok)
	}
	prof2, ok := ResolveSummonerProfile(ctx, client, "missing", 888)
	if !ok || prof2.GameName != "旧名玩家" || prof2.ProfileIconID != 1234 {
		t.Fatalf("unexpected fallback sid profile: %+v ok=%v", prof2, ok)
	}

	splash, ct, err := client.FetchCurrentBackdrop(ctx)
	if err != nil || string(splash) != "FAKEJPEG" || ct != "image/jpeg" {
		t.Fatalf("unexpected backdrop: data=%q ct=%q err=%v", string(splash), ct, err)
	}
	icon, _, err := client.FetchProfileIcon(ctx, 4567)
	if err != nil || string(icon) != "ICONDATA" {
		t.Fatalf("unexpected icon: %q err=%v", string(icon), err)
	}
	champ, _, err := client.FetchChampionIcon(ctx, 126)
	if err != nil || string(champ) != "CHAMPDATA" {
		t.Fatalf("unexpected champ icon: %q err=%v", string(champ), err)
	}

	// Chroma backgroundSkinId resolves parent skin splashPath cleanly
	chromaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner/summoner-profile":
			_, _ = w.Write([]byte(`{"backgroundSkinId":126005}`))
		case "/lol-game-data/assets/v1/champions/126.json":
			_, _ = w.Write([]byte(`{"skins":[{"id":126001,"splashPath":"/lol-game-data/assets/v1/champion-splashes/126/126001.jpg","chromas":[{"id":126005}]}]}`))
		case "/lol-game-data/assets/v1/champion-splashes/126/126001.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("CHROMAPARENT"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer chromaSrv.Close()
	c2 := NewClientWithBaseURL(chromaSrv.URL, Credentials{Port: 1, Password: "tok", Protocol: "http"}, 2*time.Second)
	chromaSplash, _, err := c2.FetchCurrentBackdrop(ctx)
	if err != nil || string(chromaSplash) != "CHROMAPARENT" {
		t.Fatalf("expected chroma backdrop fallback to parent splash, got %q err=%v", string(chromaSplash), err)
	}
}
