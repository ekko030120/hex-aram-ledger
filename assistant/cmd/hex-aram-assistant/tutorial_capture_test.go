package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/engine"
	"hex-aram-assistant/internal/lcu"
)

type captureMatchPlayer struct {
	PUUID        string `json:"puuid"`
	GameName     string `json:"gameName"`
	TagLine      string `json:"tagLine"`
	ProfileIcon  int    `json:"profileIcon"`
	ChampionID   int    `json:"championId"`
	ChampionName string `json:"championName"`
	Damage       int    `json:"damage"`
	DamageTaken  int    `json:"damageTaken"`
	Gold         int    `json:"gold"`
	Kills        int    `json:"kills"`
	Deaths       int    `json:"deaths"`
	Assists      int    `json:"assists"`
	Healing      int    `json:"healing"`
	Pentakills   int    `json:"pentakills"`
	Win          bool   `json:"win"`
	Augments     []int  `json:"augments"`
}

type captureMatchRecord struct {
	GameID           string               `json:"gameId"`
	QueueID          int                  `json:"queueId"`
	GameDuration     int                  `json:"gameDuration"`
	GameCreationDate string               `json:"gameCreationDate"`
	TeamID           int                  `json:"teamId"`
	Win              bool                 `json:"win"`
	Players          []captureMatchPlayer `json:"players"`
}

// TestTutorialCaptureHarness runs the real desktop engine + HTTP UI server against a
// deterministic mock LCU fed by real read-only match JSON, driven by promo/capture_tutorial_shots.py.
// Skipped during normal `go test ./...` unless HEX_RUN_CAPTURE=1 is set.
func TestTutorialCaptureHarness(t *testing.T) {
	if os.Getenv("HEX_RUN_CAPTURE") != "1" {
		t.Skip("set HEX_RUN_CAPTURE=1 to run tutorial screenshot capture harness")
	}

	appPort, err := strconv.Atoi(strings.TrimSpace(os.Getenv("HEX_CAPTURE_PORT")))
	if err != nil || appPort <= 0 {
		t.Fatalf("invalid HEX_CAPTURE_PORT: %q", os.Getenv("HEX_CAPTURE_PORT"))
	}
	ctrlPort, err := strconv.Atoi(strings.TrimSpace(os.Getenv("HEX_CAPTURE_CTRL_PORT")))
	if err != nil || ctrlPort <= 0 {
		t.Fatalf("invalid HEX_CAPTURE_CTRL_PORT: %q", os.Getenv("HEX_CAPTURE_CTRL_PORT"))
	}
	matchesPath := strings.TrimSpace(os.Getenv("HEX_MATCHES_JSON"))
	rawMatches, err := os.ReadFile(matchesPath)
	if err != nil {
		t.Fatalf("read HEX_MATCHES_JSON (%s): %v", matchesPath, err)
	}
	var allMatches []captureMatchRecord
	if err := json.Unmarshal(rawMatches, &allMatches); err != nil {
		t.Fatalf("parse HEX_MATCHES_JSON: %v", err)
	}
	byGID := make(map[string]captureMatchRecord, len(allMatches))
	for _, m := range allMatches {
		byGID[m.GameID] = m
	}
	g1, ok1 := byGID["11557824585"]
	g2, ok2 := byGID["11557900692"]
	g3, ok3 := byGID["11557622124"]
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("expected games 11557824585, 11557900692, 11557622124 in %s", matchesPath)
	}

	// Pseudonymize all 5 players consistently across all 3 real matches into the 5 virtual streamer names
	// (炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶) so NO real player IGN appears in any tutorial frame or screenshot.
	type aliasEntry struct {
		name string
		tag  string
	}
	virtualByFloor := []aliasEntry{
		{name: "迷离之道", tag: "1001"}, // 1F (A group, Round 2 Yi 119,749 dmg)
		{name: "冰块哥", tag: "1002"},   // 2F (A group)
		{name: "石页", tag: "1003"},    // 3F (B group solo x2, Round 1 & 3 winner)
		{name: "炫神", tag: "1004"},    // 4F (C group host, Round 1 raw dmg #1 66,417)
		{name: "酱油瓶", tag: "1005"},   // 5F (C group)
	}
	aliasByPUUID := make(map[string]aliasEntry, len(g1.Players))
	for i, pl := range g1.Players {
		if i < len(virtualByFloor) {
			aliasByPUUID[pl.PUUID] = virtualByFloor[i]
		}
	}
	applyAliases := func(m *captureMatchRecord) {
		for i := range m.Players {
			if al, ok := aliasByPUUID[m.Players[i].PUUID]; ok {
				m.Players[i].GameName = al.name
				m.Players[i].TagLine = al.tag
			}
		}
	}
	applyAliases(&g1)
	applyAliases(&g2)
	applyAliases(&g3)
	byGID[g1.GameID] = g1
	byGID[g2.GameID] = g2
	byGID[g3.GameID] = g3

	// Optional read-only asset proxy from locally running WeGame LCU (never writes or mutates anything).
	var realAssetClient *lcu.Client
	if disc := lcu.Discover(lcu.DiscoverOptions{}); disc.Creds != nil {
		realAssetClient = lcu.NewClient(*disc.Creds, 4*time.Second)
		defer realAssetClient.CloseIdleConnections()
	}

	// Host account is 4F 炫神 (index 3 in g1.Players).
	hostPl := g1.Players[3]

	buildLobbyMembers := func(count int) []map[string]any {
		// 1p: 炫神; 3p: 炫神 + 迷离之道 + 石页; 5p: all 5 virtual teammates
		var pick []captureMatchPlayer
		switch count {
		case 1:
			pick = []captureMatchPlayer{hostPl}
		case 3:
			pick = []captureMatchPlayer{hostPl, g1.Players[0], g1.Players[2]}
		default:
			pick = append([]captureMatchPlayer(nil), g1.Players...)
		}
		out := make([]map[string]any, 0, len(pick))
		for idx, pl := range pick {
			out = append(out, map[string]any{
				"puuid":          pl.PUUID,
				"summonerId":     int64(1001 + idx),
				"gameName":       pl.GameName,
				"tagLine":        pl.TagLine,
				"summonerName":   pl.GameName,
				"profileIconId":  pl.ProfileIcon,
				"isLeader":       pl.PUUID == hostPl.PUUID,
				"teamId":         100,
			})
		}
		return out
	}

	buildChampSelect := func(m captureMatchRecord) map[string]any {
		gidNum, _ := strconv.ParseInt(m.GameID, 10, 64)
		myTeam := make([]any, 0, len(m.Players))
		for i, pl := range m.Players {
			myTeam = append(myTeam, map[string]any{
				"cellId":        i,
				"puuid":         pl.PUUID,
				"summonerId":    int64(1001 + i),
				"gameName":      pl.GameName,
				"tagLine":       pl.TagLine,
				"championId":    pl.ChampionID,
				"profileIconId": pl.ProfileIcon,
				"team":          1,
			})
		}
		return map[string]any{
			"gameId": gidNum,
			"myTeam": myTeam,
		}
	}

	buildEogBlock := func(m captureMatchRecord) map[string]any {
		gidNum, _ := strconv.ParseInt(m.GameID, 10, 64)
		players := make([]any, 0, len(m.Players))
		var localPlayer map[string]any
		for i, pl := range m.Players {
			winVal := 0
			loseVal := 1
			if m.Win {
				winVal = 1
				loseVal = 0
			}
			augs := make([]any, 0, len(pl.Augments))
			for _, a := range pl.Augments {
				augs = append(augs, a)
			}
			entry := map[string]any{
				"puuid":              pl.PUUID,
				"summonerId":         int64(1001 + i),
				"riotIdGameName":     pl.GameName,
				"riotIdTagLine":      pl.TagLine,
				"summonerName":       pl.GameName,
				"profileIconId":      pl.ProfileIcon,
				"championId":         pl.ChampionID,
				"championName":       pl.ChampionName,
				"teamId":             100,
				"isLocalPlayer":      pl.PUUID == hostPl.PUUID,
				"augmentPlatformIds": augs,
				"stats": map[string]any{
					"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": pl.Damage,
					"TOTAL_DAMAGE_TAKEN":              pl.DamageTaken,
					"GOLD_EARNED":                     pl.Gold,
					"CHAMPIONS_KILLED":                pl.Kills,
					"NUM_DEATHS":                      pl.Deaths,
					"ASSISTS":                         pl.Assists,
					"TOTAL_HEAL":                      pl.Healing,
					"PENTA_KILLS":                     pl.Pentakills,
					"WIN":                             winVal,
					"LOSE":                            loseVal,
				},
			}
			players = append(players, entry)
			if pl.PUUID == hostPl.PUUID {
				localPlayer = entry
			}
		}
		return map[string]any{
			"gameId":       gidNum,
			"queueId":      m.QueueID,
			"gameMode":     "KIWI",
			"gameType":     "MATCHED_GAME",
			"gameLength":   m.GameDuration,
			"localPlayer":  localPlayer,
			"teams": []any{
				map[string]any{
					"teamId":       100,
					"isPlayerTeam": true,
					"players":      players,
				},
			},
		}
	}

	baseNowMs := time.Now().UnixMilli()
	creationByGID := map[string]int64{
		g1.GameID: baseNowMs - 70*60*1000,
		g2.GameID: baseNowMs - 45*60*1000,
		g3.GameID: baseNowMs - 20*60*1000,
	}

	buildMatchDetail := func(m captureMatchRecord) map[string]any {
		gidNum, _ := strconv.ParseInt(m.GameID, 10, 64)
		participants := make([]any, 0, len(m.Players))
		identities := make([]any, 0, len(m.Players))
		for i, pl := range m.Players {
			pid := i + 1
			st := map[string]any{
				"totalDamageDealtToChampions": pl.Damage,
				"totalDamageTaken":            pl.DamageTaken,
				"goldEarned":                  pl.Gold,
				"kills":                       pl.Kills,
				"deaths":                      pl.Deaths,
				"assists":                     pl.Assists,
				"totalHeal":                   pl.Healing,
				"pentaKills":                  pl.Pentakills,
				"win":                         m.Win,
			}
			for ai, aid := range pl.Augments {
				if ai < 6 {
					st[fmt.Sprintf("playerAugment%d", ai+1)] = aid
				}
			}
			participants = append(participants, map[string]any{
				"participantId": pid,
				"teamId":        100,
				"championId":    pl.ChampionID,
				"stats":         st,
			})
			identities = append(identities, map[string]any{
				"participantId": pid,
				"player": map[string]any{
					"puuid":        pl.PUUID,
					"summonerId":   int64(1001 + i),
					"gameName":     pl.GameName,
					"tagLine":      pl.TagLine,
					"summonerName": pl.GameName,
					"profileIcon":  pl.ProfileIcon,
				},
			})
		}
		return map[string]any{
			"gameId":                gidNum,
			"queueId":               m.QueueID,
			"mapId":                 12,
			"gameMode":              "KIWI",
			"gameType":              "MATCHED_GAME",
			"gameDuration":          m.GameDuration,
			"gameCreation":          creationByGID[m.GameID],
			"gameCreationDate":      m.GameCreationDate,
			"participants":          participants,
			"participantIdentities": identities,
		}
	}

	buildRecentMatchesList := func() map[string]any {
		ordered := []captureMatchRecord{g3, g2, g1}
		games := make([]any, 0, len(ordered))
		for _, m := range ordered {
			gidNum, _ := strconv.ParseInt(m.GameID, 10, 64)
			me := m.Players[0]
			for _, pl := range m.Players {
				if pl.PUUID == hostPl.PUUID {
					me = pl
					break
				}
			}
			games = append(games, map[string]any{
				"gameId":       gidNum,
				"queueId":      m.QueueID,
				"mapId":        12,
				"gameMode":     "KIWI",
				"gameType":     "MATCHED_GAME",
				"gameDuration": m.GameDuration,
				"gameCreation": creationByGID[m.GameID],
				"participants": []any{
					map[string]any{
						"participantId": 1,
						"teamId":        100,
						"championId":    me.ChampionID,
						"stats": map[string]any{
							"kills":                       me.Kills,
							"deaths":                      me.Deaths,
							"assists":                     me.Assists,
							"totalDamageDealtToChampions": me.Damage,
							"win":                         m.Win,
						},
					},
				},
			})
		}
		return map[string]any{"games": map[string]any{"games": games}}
	}

	var mu sync.RWMutex
	phase := "Lobby"
	lobbyCount := 1
	activeMatch := g1
	eogMatch := (*captureMatchRecord)(nil)
	showRecentHistory := false
	friendsList := make([]map[string]any, 0, len(g1.Players))
	for i, pl := range g1.Players {
		if pl.PUUID == hostPl.PUUID {
			continue
		}
		friendsList = append(friendsList, map[string]any{
			"puuid":      pl.PUUID,
			"summonerId": int64(1001 + i),
			"gameName":   pl.GameName,
			"gameTag":    pl.TagLine,
			"name":       pl.GameName,
		})
	}

	mockLCU := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/lol-game-data/assets/") || p == "/lol-summoner/v1/current-summoner/summoner-profile" {
			if realAssetClient != nil {
				raw, ct, err := realAssetClient.GetBinary(r.Context(), r.URL.RequestURI())
				if err == nil && len(raw) > 0 {
					w.Header().Set("Content-Type", ct)
					_, _ = w.Write(raw)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		mu.RLock()
		curPhase := phase
		curLobbyCount := lobbyCount
		curMatch := activeMatch
		curEog := eogMatch
		curShowRecent := showRecentHistory
		mu.RUnlock()

		switch {
		case p == "/lol-summoner/v1/current-summoner":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"puuid":         hostPl.PUUID,
				"summonerId":    int64(1004),
				"gameName":      hostPl.GameName,
				"tagLine":       hostPl.TagLine,
				"displayName":   hostPl.GameName,
				"profileIconId": hostPl.ProfileIcon,
				"summonerLevel": 412,
			})
		case p == "/lol-chat/v1/friends":
			_ = json.NewEncoder(w).Encode(friendsList)
		case p == "/lol-gameflow/v1/gameflow-phase":
			_ = json.NewEncoder(w).Encode(curPhase)
		case p == "/lol-lobby/v2/lobby":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"partyId": fmt.Sprintf("party-tut-%dp", curLobbyCount),
				"gameConfig": map[string]any{
					"queueId":  2400,
					"gameMode": "KIWI",
					"mapId":    12,
					"isCustom": false,
				},
				"members": buildLobbyMembers(curLobbyCount),
			})
		case p == "/lol-gameflow/v1/session":
			gidNum, _ := strconv.ParseInt(curMatch.GameID, 10, 64)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"phase": curPhase,
				"gameData": map[string]any{
					"gameId": gidNum,
					"queue": map[string]any{
						"id":       2400,
						"gameMode": "KIWI",
						"mapId":    12,
					},
				},
			})
		case p == "/lol-champ-select/v1/session":
			if curPhase == "ChampSelect" {
				_ = json.NewEncoder(w).Encode(buildChampSelect(curMatch))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case p == "/lol-end-of-game/v1/eog-stats-block" || p == "/lol-end-of-game/v1/gameclient-eog-stats-block":
			if curPhase == "EndOfGame" && curEog != nil {
				_ = json.NewEncoder(w).Encode(buildEogBlock(*curEog))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case strings.HasPrefix(p, "/lol-match-history/v1/games/"):
			gid := strings.TrimPrefix(p, "/lol-match-history/v1/games/")
			if m, ok := byGID[gid]; ok {
				_ = json.NewEncoder(w).Encode(buildMatchDetail(m))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case p == "/lol-match-history/v1/products/lol/current-summoner/matches":
			if curShowRecent {
				_ = json.NewEncoder(w).Encode(buildRecentMatchesList())
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"games": map[string]any{"games": []any{}}})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockLCU.Close()

	mockURL, _ := url.Parse(mockLCU.URL)
	mockPort, _ := strconv.Atoi(mockURL.Port())

	tmpDir := t.TempDir()
	lockPath := filepath.Join(tmpDir, "lockfile")
	lockContent := fmt.Sprintf("LeagueClient:9999:%d:tutorial-pass:http", mockPort)
	if err := os.WriteFile(lockPath, []byte(lockContent), 0o600); err != nil {
		t.Fatalf("write mock lockfile: %v", err)
	}

	eng := engine.New(engine.Options{
		ConfigDir:         filepath.Join(tmpDir, "cfg"),
		DisableAutoUpdate: true,
		DiscoverOpts: lcu.DiscoverOptions{
			ExplicitLockfile: lockPath,
			ProbeFn:          func(c *lcu.Credentials) bool { return true },
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go eng.Run(ctx)

	// Wait until mock LCU connects & host account workspace is active, then set pure Ranch unit = 鸡.
	waitCond := func(timeout time.Duration, pred func() bool) bool {
		dl := time.Now().Add(timeout)
		for time.Now().Before(dl) {
			if pred() {
				return true
			}
			time.Sleep(40 * time.Millisecond)
		}
		return false
	}

	if !waitCond(8*time.Second, func() bool {
		s := eng.Snapshot()
		return s.LCUStatus == lcu.StatusConnected && s.Summoner != nil && len(eng.Damage().Snapshot().Players) == 1
	}) {
		t.Fatalf("engine failed to connect to mock LCU: %+v", eng.Snapshot())
	}
	eng.Damage().SetLedgerRule(damage.LedgerRule{Unit: "鸡", MainStake: 100, HookStake: 100})
	// Leave Disclaimer unaccepted initially so the capture script verifies and screenshots the first-run modal natively!

	// Start real desktop HTTP UI server
	appLn, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", appPort))
	if err != nil {
		t.Fatalf("listen appPort %d: %v", appPort, err)
	}
	appSrv := &http.Server{Handler: buildHandler(ctx, eng, appPort, cancel)}
	go func() { _ = appSrv.Serve(appLn) }()
	defer appSrv.Close()

	// Step controller server
	quitCh := make(chan struct{})
	var quitOnce sync.Once
	roundIDs := make([]string, 0, 3)

	settleMatch := func(m captureMatchRecord, expectRounds int) error {
		mu.Lock()
		activeMatch = m
		phase = "ChampSelect"
		eogMatch = nil
		mu.Unlock()
		if !waitCond(6*time.Second, func() bool {
			s := eng.Snapshot()
			ds := eng.Damage().Snapshot()
			return s.Phase == "ChampSelect" && ds.FloorOrdered && len(ds.Players) == 5
		}) {
			return fmt.Errorf("timeout waiting for ChampSelect on game %s", m.GameID)
		}
		mCopy := m
		mu.Lock()
		eogMatch = &mCopy
		phase = "EndOfGame"
		mu.Unlock()
		if !waitCond(8*time.Second, func() bool {
			return len(eng.Damage().Snapshot().History) >= expectRounds
		}) {
			return fmt.Errorf("timeout waiting for settled round %d (game %s), history=%d",
				expectRounds, m.GameID, len(eng.Damage().Snapshot().History))
		}
		ds := eng.Damage().Snapshot()
		foundID := ""
		for _, hr := range ds.History {
			if hr.GameID == m.GameID {
				foundID = hr.ID
			}
		}
		if foundID == "" && len(ds.History) > 0 {
			foundID = ds.History[len(ds.History)-1].ID
		}
		if foundID != "" {
			roundIDs = append(roundIDs, foundID)
		}
		return nil
	}

	ctrlMux := http.NewServeMux()
	ctrlMux.HandleFunc("/step", func(w http.ResponseWriter, r *http.Request) {
		step := r.URL.Query().Get("name")
		switch step {
		case "lobby1":
			mu.Lock()
			phase = "Lobby"
			lobbyCount = 1
			mu.Unlock()
			if !waitCond(10*time.Second, func() bool { return len(eng.Damage().Snapshot().Players) == 1 }) {
				http.Error(w, "timeout waiting for 1p lobby", http.StatusInternalServerError)
				return
			}
		case "lobby3":
			mu.Lock()
			phase = "Lobby"
			lobbyCount = 3
			mu.Unlock()
			if !waitCond(10*time.Second, func() bool { return len(eng.Damage().Snapshot().Players) == 3 }) {
				http.Error(w, "timeout waiting for 3p lobby", http.StatusInternalServerError)
				return
			}
		case "lobby5":
			mu.Lock()
			phase = "Lobby"
			lobbyCount = 5
			mu.Unlock()
			if !waitCond(10*time.Second, func() bool { return len(eng.Damage().Snapshot().Players) == 5 }) {
				http.Error(w, "timeout waiting for 5p lobby", http.StatusInternalServerError)
				return
			}
		case "champselect":
			mu.Lock()
			activeMatch = g1
			phase = "ChampSelect"
			mu.Unlock()
			if !waitCond(10*time.Second, func() bool { return eng.Damage().Snapshot().FloorOrdered }) {
				http.Error(w, "timeout waiting for ChampSelect FloorOrdered", http.StatusInternalServerError)
				return
			}
		case "enable_recent":
			mu.Lock()
			showRecentHistory = true
			mu.Unlock()
		case "disable_recent":
			mu.Lock()
			showRecentHistory = false
			mu.Unlock()
		case "settle1":
			if err := settleMatch(g1, 1); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		case "settle2":
			if err := settleMatch(g2, 2); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		case "settle3":
			if err := settleMatch(g3, 3); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		case "select_r1":
			if len(roundIDs) < 1 {
				http.Error(w, "round 1 not settled", http.StatusInternalServerError)
				return
			}
			if err := eng.Damage().SelectRound(roundIDs[0]); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		case "select_r2":
			if len(roundIDs) < 2 {
				http.Error(w, "round 2 not settled", http.StatusInternalServerError)
				return
			}
			if err := eng.Damage().SelectRound(roundIDs[1]); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		case "hooks_vote":
			// Clean 5p Lobby + realistic persistent hook ("持续把挂") + single-round duel ("单局单挑") + pending >2/3 vote!
			mu.Lock()
			phase = "Lobby"
			lobbyCount = 5
			eogMatch = nil
			mu.Unlock()
			waitCond(5*time.Second, func() bool {
				return eng.Snapshot().Phase == "Lobby" && !eng.Damage().Snapshot().FloorOrdered
			})
			ds := eng.Damage().Snapshot()
			byName := make(map[string]string, len(ds.Players))
			for _, pl := range ds.Players {
				byName[pl.Name] = pl.ID
			}
			if byName["炫神"] != "" && byName["迷离之道"] != "" {
				_, _ = eng.Damage().AddHookWithOptions(byName["炫神"], byName["迷离之道"], 100, 100, false, false, "今晚 1:1 持续把挂")
			}
			if byName["石页"] != "" && byName["酱油瓶"] != "" {
				_, _ = eng.Damage().AddHookWithOptions(byName["石页"], byName["酱油瓶"], 150, 100, false, true, "下局 1.5:1 单局单挑")
			}
			if byName["迷离之道"] != "" {
				_, _ = eng.Damage().StartFactorVote(byName["迷离之道"], 120)
				if byName["石页"] != "" {
					_, _ = eng.Damage().CastVote(byName["石页"], true)
				}
			}
		case "vote":
			// Clean 5p Lobby (no stale ChampSelect floors) + realistic pending >2/3 vote!
			mu.Lock()
			phase = "Lobby"
			lobbyCount = 5
			eogMatch = nil
			mu.Unlock()
			waitCond(5*time.Second, func() bool {
				return eng.Snapshot().Phase == "Lobby" && !eng.Damage().Snapshot().FloorOrdered
			})
			ds := eng.Damage().Snapshot()
			targetID := ""
			secondVoterID := ""
			for _, pl := range ds.Players {
				if pl.Name == "迷离之道" {
					targetID = pl.ID
				} else if pl.Name == "石页" {
					secondVoterID = pl.ID
				}
			}
			if targetID != "" {
				_, _ = eng.Damage().StartFactorVote(targetID, 120)
				if secondVoterID != "" {
					_, _ = eng.Damage().CastVote(secondVoterID, true)
				}
			}
		case "quit":
			quitOnce.Do(func() { close(quitCh) })
		default:
			http.Error(w, "unknown step: "+step, http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	ctrlLn, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", ctrlPort))
	if err != nil {
		t.Fatalf("listen ctrlPort %d: %v", ctrlPort, err)
	}
	ctrlSrv := &http.Server{Handler: ctrlMux}
	go func() { _ = ctrlSrv.Serve(ctrlLn) }()
	defer ctrlSrv.Close()

	select {
	case <-quitCh:
	case <-time.After(170 * time.Second):
		t.Fatalf("tutorial capture harness timed out waiting for quit")
	}
}
