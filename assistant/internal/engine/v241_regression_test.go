package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/liveclient"
)

func makeMockMatchDetailJSON(gameID string, createdMs int64, durationSec int, remake bool, allies, enemies []lcu.CoplayMember) string {
	endResult := "GameComplete"
	if remake {
		endResult = "Abort_Unexpected"
		if durationSec <= 0 {
			durationSec = 185
		}
	}
	if durationSec <= 0 {
		durationSec = 900
	}
	identities := make([]map[string]any, 0, len(allies)+len(enemies)+1)
	participants := make([]map[string]any, 0, len(allies)+len(enemies)+1)
	pid := 1
	addP := func(teamID int, puuid, name, tag string, dmg int) {
		identities = append(identities, map[string]any{
			"participantId": pid,
			"player": map[string]any{
				"puuid":    puuid,
				"gameName": name,
				"tagLine":  tag,
			},
		})
		participants = append(participants, map[string]any{
			"participantId": pid,
			"teamId":        teamID,
			"championId":    100 + pid,
			"stats": map[string]any{
				"win":                         teamID == 100,
				"totalDamageDealtToChampions": dmg,
				"kills":                       5,
				"deaths":                      3,
				"assists":                     10,
				"gameEndedInEarlySurrender":   remake,
			},
		})
		pid++
	}
	addP(100, "puuid-me", "眼泪成诗", "45213", 32000)
	for i, a := range allies {
		addP(100, a.PUUID, a.DisplayName, a.TagLine, 28000-i*1000)
	}
	for i, e := range enemies {
		addP(200, e.PUUID, e.DisplayName, e.TagLine, 25000-i*1000)
	}
	obj := map[string]any{
		"gameId":                gameID,
		"gameCreation":          createdMs,
		"gameDuration":          durationSec,
		"queueId":               2400,
		"gameMode":              "KIWI",
		"mapId":                 12,
		"endOfGameResult":       endResult,
		"participantIdentities": identities,
		"participants":          participants,
	}
	b, _ := json.Marshal(obj)
	return string(b)
}

// A1 [P0]: ImportTable importing a 1-2 game short table MUST preserve existing 20-game recentGameOrder
// so L4 non-friend crew stays Confirmed and random strangers are cleanly stripped.
func TestV241_A1_ImportTablePreservesRecentGameOrderWindow(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	mate := lcu.CoplayMember{PUUID: "puuid-crew", DisplayName: "非好友车友", TagLine: "1001", NormName: "非好友车友"}
	detailByID := map[string]string{
		"10001": makeMockMatchDetailJSON("10001", nowMs-10*60*1000, 900, false, []lcu.CoplayMember{
			mate,
			{PUUID: "puuid-r1", DisplayName: "路人一", TagLine: "1", NormName: "路人一"},
			{PUUID: "puuid-r2", DisplayName: "路人二", TagLine: "2", NormName: "路人二"},
			{PUUID: "puuid-r3", DisplayName: "路人三", TagLine: "3", NormName: "路人三"},
		}, nil),
		"10002": makeMockMatchDetailJSON("10002", nowMs-30*60*1000, 900, false, []lcu.CoplayMember{
			mate,
			{PUUID: "puuid-r4", DisplayName: "路人四", TagLine: "4", NormName: "路人四"},
			{PUUID: "puuid-r5", DisplayName: "路人五", TagLine: "5", NormName: "路人五"},
			{PUUID: "puuid-r6", DisplayName: "路人六", TagLine: "6", NormName: "路人六"},
		}, nil),
	}

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/lol-match-history/v1/games/") {
			gid := strings.TrimPrefix(r.URL.Path, "/lol-match-history/v1/games/")
			if body, ok := detailByID[gid]; ok {
				_, _ = w.Write([]byte(body))
				return
			}
		}
		if r.URL.Path == "/lol-chat/v1/friends" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	lcuClient := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.mu.Lock()
	eng.lcuClient = lcuClient
	eng.lcuStatus = lcu.StatusConnected
	eng.localPUUID = "puuid-me"
	eng.localGameName = "眼泪成诗"
	eng.localTagLine = "45213"
	eng.championsHydrated = true
	eng.mu.Unlock()

	// Seed a 20-game window where non-friend mate appeared in 4 games (10001, 10002, 10003, 10004)
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsFetchedAt = time.Now()
	order := make([]string, 0, 20)
	for i := 1; i <= 20; i++ {
		gid := fmt.Sprintf("%d", 10000+i)
		order = append(order, gid)
		var co []lcu.CoplayMember
		if i <= 4 {
			co = []lcu.CoplayMember{mate}
		}
		if i >= 3 { // keep 10001 & 10002 uncached to force warmCoplayRecordsOnly to fetch them!
			eng.crew.coplayByGameID[gid] = &lcu.MatchCoplayRecord{
				GameID:      gid,
				CreatedAtMs: nowMs - int64(i)*25*60*1000,
				CoPlayers:   co,
				HumanCount:  5,
			}
		}
	}
	eng.crew.recentGameOrder = order
	eng.crew.mu.Unlock()

	// Import only the 2-game short table [10002, 10001]
	res, err := eng.ImportTable(context.Background(), []string{"10002", "10001"}, false, "")
	if err != nil {
		t.Fatalf("ImportTable failed: %v", err)
	}
	if res.ImportedCount != 2 {
		t.Fatalf("expected 2 imported games, got %+v", res)
	}

	// Verify recentGameOrder was NOT collapsed to len 2!
	eng.crew.mu.Lock()
	gotWindowLen := len(eng.crew.recentGameOrder)
	eng.crew.mu.Unlock()
	if gotWindowLen != 20 {
		t.Fatalf("ImportTable MUST NOT overwrite recentGameOrder: expected len=20, got %d", gotWindowLen)
	}

	// Verify strangers were stripped into ExcludedPlayers on EVERY imported round (crew=2: me + mate)
	for _, rr := range res.Damage.History {
		if len(rr.ExcludedPlayers) != 3 {
			t.Fatalf("round %s should have stripped 3 random strangers into ExcludedPlayers (crew=2), got excluded=%d (%+v)",
				rr.GameID, len(rr.ExcludedPlayers), rr.ExcludedPlayers)
		}
	}
}

// A2 [P0]: L4 remake lockstep exemption (无关风月 12-05 5-man remake+real -> Confirmed) vs
// high-ELO 7/10 requeue collision (997 12-14 -> Solo/Aborted, never fake 5-man crew).
func TestV241_A2_RemakeLockstepExemptionVsPoolCollision(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "puuid-me"
	eng.localGameName = "无关风月"
	eng.mu.Unlock()

	allies := []lcu.CoplayMember{
		{PUUID: "p-a1", DisplayName: "车友1", NormName: "车友1"},
		{PUUID: "p-a2", DisplayName: "车友2", NormName: "车友2"},
		{PUUID: "p-a3", DisplayName: "车友3", NormName: "车友3"},
		{PUUID: "p-a4", DisplayName: "车友4", NormName: "车友4"},
	}
	enemiesFreshA := []lcu.CoplayMember{
		{PUUID: "p-e1", DisplayName: "敌1", NormName: "敌1"},
		{PUUID: "p-e2", DisplayName: "敌2", NormName: "敌2"},
		{PUUID: "p-e3", DisplayName: "敌3", NormName: "敌3"},
		{PUUID: "p-e4", DisplayName: "敌4", NormName: "敌4"},
		{PUUID: "p-e5", DisplayName: "敌5", NormName: "敌5"},
	}
	enemiesFreshB := []lcu.CoplayMember{
		{PUUID: "p-e6", DisplayName: "敌6", NormName: "敌6"},
		{PUUID: "p-e7", DisplayName: "敌7", NormName: "敌7"},
		{PUUID: "p-e8", DisplayName: "敌8", NormName: "敌8"},
		{PUUID: "p-e9", DisplayName: "敌9", NormName: "敌9"},
		{PUUID: "p-e10", DisplayName: "敌10", NormName: "敌10"},
	}
	enemiesOverlap := []lcu.CoplayMember{
		{PUUID: "p-e1", DisplayName: "敌1", NormName: "敌1"},
		{PUUID: "p-e2", DisplayName: "敌2", NormName: "敌2"},
		{PUUID: "p-e3", DisplayName: "敌3", NormName: "敌3"},
		{PUUID: "p-e8", DisplayName: "敌8", NormName: "敌8"},
		{PUUID: "p-e9", DisplayName: "敌9", NormName: "敌9"},
	}

	evalPlayers := []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "无关风月"},
		{PUUID: "p-a1", SummonerName: "车友1"},
		{PUUID: "p-a2", SummonerName: "车友2"},
		{PUUID: "p-a3", SummonerName: "车友3"},
		{PUUID: "p-a4", SummonerName: "车友4"},
	}

	// Case 1: 无关风月 12-05 — 4/4 ally lockstep, 0 enemy overlap, 5m gap -> EXEMPT & CONFIRMED!
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"G_REAL": {
			GameID: "G_REAL", CreatedAtMs: nowMs, DurationSec: 900,
			IsRemake: false, HumanCount: 10, CoPlayers: allies, EnemyCoPlayers: enemiesFreshB,
		},
		"G_REMAKE": {
			GameID: "G_REMAKE", CreatedAtMs: nowMs - 8*60*1000, DurationSec: 180,
			IsRemake: true, HumanCount: 10, CoPlayers: allies, EnemyCoPlayers: enemiesFreshA,
		},
	}
	eng.crew.recentGameOrder = []string{"G_REAL", "G_REMAKE"}
	eng.crew.mu.Unlock()

	evReal := eng.evaluateMatchCrewWithRemake(context.Background(), nil, "G_REAL", nowMs, false, false, evalPlayers, false)
	evRemake := eng.evaluateMatchCrewWithRemake(context.Background(), nil, "G_REMAKE", nowMs-8*60*1000, false, true, evalPlayers, false)
	if evReal.Kind != CrewVerdictConfirmed || evReal.CrewSize != 5 {
		t.Fatalf("无关风月 12-05 real game after 4/4 lockstep 0-enemy-overlap remake should be 5-man Confirmed, got %+v", evReal)
	}
	if evRemake.Kind != CrewVerdictConfirmed || evRemake.CrewSize != 5 {
		t.Fatalf("无关风月 12-05 4/4 lockstep 0-enemy-overlap remake should be 5-man Confirmed, got %+v", evRemake)
	}

	// Case 2: 997 12-14 — remake instant requeue with 3 overlapping enemies (7/10 pool collision) -> NOT exempt, stays Solo!
	eng.crew.mu.Lock()
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"G_997_REAL": {
			GameID: "G_997_REAL", CreatedAtMs: nowMs, DurationSec: 900,
			IsRemake: false, HumanCount: 10, CoPlayers: allies, EnemyCoPlayers: enemiesOverlap,
		},
		"G_997_REMAKE": {
			GameID: "G_997_REMAKE", CreatedAtMs: nowMs - 5*60*1000, DurationSec: 180,
			IsRemake: true, HumanCount: 10, CoPlayers: allies, EnemyCoPlayers: enemiesFreshA,
		},
	}
	eng.crew.recentGameOrder = []string{"G_997_REAL", "G_997_REMAKE"}
	eng.crew.mu.Unlock()

	ev997Real := eng.evaluateMatchCrewWithRemake(context.Background(), nil, "G_997_REAL", nowMs, false, false, evalPlayers, false)
	ev997Remake := eng.evaluateMatchCrewWithRemake(context.Background(), nil, "G_997_REMAKE", nowMs-5*60*1000, false, true, evalPlayers, false)
	if ev997Real.Kind != CrewVerdictSolo {
		t.Fatalf("997 12-14 7/10 enemy-overlapping remake requeue MUST NOT fabricate 5-man crew, got %+v", ev997Real)
	}
	if ev997Remake.Kind != CrewVerdictSolo {
		t.Fatalf("997 12-14 enemy-overlapping remake MUST stay Solo, got %+v", ev997Remake)
	}
}

// A2 [P0]: Anti-hitchhiking (cnt==2 cannot hitchhike on cnt>=3 core), enemy negative signal (楚岩cy 2 ally + 1 enemy),
// cross-session 2-game downgrade (薄荷水 2 ally 0 enemy >2h -> Suspected), and 50/50 high-MMR pool regular.
func TestV241_A2_NonFriendClusterAntiHitchhikeAndEnemyNegativeSignal(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "puuid-me"
	eng.localGameName = "江秋月"
	eng.mu.Unlock()

	// 1. Core non-friend (cnt=4) + 2 randoms (cnt=2 each) in same prior game:
	// randoms MUST NOT hitchhike on core non-friend AND MUST NOT mutually self-boost!
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"G1": {GameID: "G1", CreatedAtMs: nowMs - 3*3600*1000, CoPlayers: []lcu.CoplayMember{{PUUID: "p-core", DisplayName: "核心车友", NormName: "核心车友"}}},
		"G2": {GameID: "G2", CreatedAtMs: nowMs - 2*3600*1000, CoPlayers: []lcu.CoplayMember{{PUUID: "p-core", DisplayName: "核心车友", NormName: "核心车友"}}},
		"G3": {GameID: "G3", CreatedAtMs: nowMs - 25*60*1000, CoPlayers: []lcu.CoplayMember{
			{PUUID: "p-core", DisplayName: "核心车友", NormName: "核心车友"},
			{PUUID: "p-r1", DisplayName: "路人双排甲", NormName: "路人双排甲"},
			{PUUID: "p-r2", DisplayName: "路人双排乙", NormName: "路人双排乙"},
		}},
	}
	eng.crew.recentGameOrder = []string{"G3", "G2", "G1"}
	eng.crew.mu.Unlock()

	evHitch := eng.evaluateMatchCrew(context.Background(), nil, "G4", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "江秋月"},
		{PUUID: "p-core", SummonerName: "核心车友"},
		{PUUID: "p-r1", SummonerName: "路人双排甲"},
		{PUUID: "p-r2", SummonerName: "路人双排乙"},
	}, false)
	if evHitch.Kind != CrewVerdictConfirmed || evHitch.CrewSize != 2 || !evHitch.CrewPUUIDs["p-core"] || evHitch.CrewPUUIDs["p-r1"] || evHitch.CrewPUUIDs["p-r2"] {
		t.Fatalf("cnt==2 random duo MUST NOT hitchhike on cnt>=3 core or mutually boost; expected CrewSize=2 (only p-core), got %+v", evHitch)
	}

	// 1b. Real 眼泪成诗#45213 10-12 case: core duo (cnt=4) + 3-man stranger premade (cnt=2 each) matched twice in a row:
	// MUST NOT hijack the 2-man core table into a fake 5-man crew (and MUST NOT split the marathon table)!
	eng.crew.mu.Lock()
	eng.crew.coplayByGameID["G3"] = &lcu.MatchCoplayRecord{
		GameID: "G3", CreatedAtMs: nowMs - 25*60*1000,
		CoPlayers: []lcu.CoplayMember{
			{PUUID: "p-core", DisplayName: "一拍兩散", NormName: "一拍兩散"},
			{PUUID: "p-s1", DisplayName: "路人三排1", NormName: "路人三排1"},
			{PUUID: "p-s2", DisplayName: "路人三排2", NormName: "路人三排2"},
			{PUUID: "p-s3", DisplayName: "路人三排3", NormName: "路人三排3"},
		},
	}
	eng.crew.mu.Unlock()
	ev3ManStranger := eng.evaluateMatchCrew(context.Background(), nil, "G4", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "眼泪成诗"},
		{PUUID: "p-core", SummonerName: "一拍兩散"},
		{PUUID: "p-s1", SummonerName: "路人三排1"},
		{PUUID: "p-s2", SummonerName: "路人三排2"},
		{PUUID: "p-s3", SummonerName: "路人三排3"},
	}, false)
	if ev3ManStranger.Kind != CrewVerdictConfirmed || ev3ManStranger.CrewSize != 2 || !ev3ManStranger.CrewPUUIDs["p-core"] ||
		ev3ManStranger.CrewPUUIDs["p-s1"] || ev3ManStranger.CrewPUUIDs["p-s2"] || ev3ManStranger.CrewPUUIDs["p-s3"] {
		t.Fatalf("3-man stranger premade matched twice alongside confirmed core duo MUST NOT hijack into 5-man crew, got %+v", ev3ManStranger)
	}

	// 2. 楚岩cy case: 2 ally games spanning 4h + 1 enemy game in same window -> Solo!
	eng.crew.mu.Lock()
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"G_ALLY1":  {GameID: "G_ALLY1", CreatedAtMs: nowMs - 4*3600*1000, CoPlayers: []lcu.CoplayMember{{PUUID: "p-chuyan", DisplayName: "楚岩cy", NormName: "楚岩cy"}}},
		"G_ENEMY1": {GameID: "G_ENEMY1", CreatedAtMs: nowMs - 2*3600*1000, EnemyCoPlayers: []lcu.CoplayMember{{PUUID: "p-chuyan", DisplayName: "楚岩cy", NormName: "楚岩cy"}}},
	}
	eng.crew.recentGameOrder = []string{"G_ENEMY1", "G_ALLY1"}
	eng.crew.mu.Unlock()

	evChuyan := eng.evaluateMatchCrew(context.Background(), nil, "G_ALLY2", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "江秋月"},
		{PUUID: "p-chuyan", SummonerName: "楚岩cy"},
	}, false)
	if evChuyan.Kind != CrewVerdictSolo {
		t.Fatalf("楚岩cy (2 ally + 1 enemy) MUST be filtered to Solo, got %+v", evChuyan)
	}

	// 3. 薄荷水 case: 2 ally games spanning 4.5h, 0 enemy games -> Suspected (NOT Confirmed)!
	eng.crew.mu.Lock()
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"G_BH1": {GameID: "G_BH1", CreatedAtMs: nowMs - 45*6*60*1000, CoPlayers: []lcu.CoplayMember{{PUUID: "p-bohe", DisplayName: "薄荷水", NormName: "薄荷水"}}},
	}
	eng.crew.recentGameOrder = []string{"G_BH1"}
	eng.crew.mu.Unlock()

	evBohe := eng.evaluateMatchCrew(context.Background(), nil, "G_BH2", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "江秋月"},
		{PUUID: "p-bohe", SummonerName: "薄荷水"},
	}, false)
	if evBohe.Kind != CrewVerdictSuspected {
		t.Fatalf("薄荷水 (2 ally 0 enemy >2h) MUST be Suspected (not auto-Confirmed), got %+v", evBohe)
	}

	// 4. High-MMR 50/50 regular: 3 ally + 3 enemy -> Suspected ("疑似同池撞车"), NOT Confirmed!
	eng.crew.mu.Lock()
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"GA1": {GameID: "GA1", CreatedAtMs: nowMs - 5*3600*1000, CoPlayers: []lcu.CoplayMember{{PUUID: "p-reg", DisplayName: "同池常客", NormName: "同池常客"}}},
		"GA2": {GameID: "GA2", CreatedAtMs: nowMs - 4*3600*1000, CoPlayers: []lcu.CoplayMember{{PUUID: "p-reg", DisplayName: "同池常客", NormName: "同池常客"}}},
		"GE1": {GameID: "GE1", CreatedAtMs: nowMs - 3*3600*1000, EnemyCoPlayers: []lcu.CoplayMember{{PUUID: "p-reg", DisplayName: "同池常客", NormName: "同池常客"}}},
		"GE2": {GameID: "GE2", CreatedAtMs: nowMs - 2*3600*1000, EnemyCoPlayers: []lcu.CoplayMember{{PUUID: "p-reg", DisplayName: "同池常客", NormName: "同池常客"}}},
		"GE3": {GameID: "GE3", CreatedAtMs: nowMs - 1*3600*1000, EnemyCoPlayers: []lcu.CoplayMember{{PUUID: "p-reg", DisplayName: "同池常客", NormName: "同池常客"}}},
	}
	eng.crew.recentGameOrder = []string{"GE3", "GE2", "GE1", "GA2", "GA1"}
	eng.crew.mu.Unlock()

	evPool := eng.evaluateMatchCrew(context.Background(), nil, "GA3", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "puuid-me", SummonerName: "江秋月"},
		{PUUID: "p-reg", SummonerName: "同池常客"},
	}, false)
	if evPool.Kind != CrewVerdictSuspected || evPool.BadgeLabel != "疑似同池撞车" {
		t.Fatalf("high-MMR 3-ally 3-enemy regular MUST be Suspected('疑似同池撞车'), got %+v", evPool)
	}
}

// A3 [P1]: Table card copy (strict allFullAttendance, remake subtitle consistency, splitReason priority,
// 1-game suspected label, and pure short-gap roster expansion 2p -> 4p -> 5p).
func TestV241_A3_TableCardCopySplitPriorityAndPureExpansion(t *testing.T) {
	baseMs := time.Date(2025, 12, 15, 20, 0, 0, 0, time.Local).UnixMilli()
	m := func(id, name string) tableMember {
		return tableMember{PUUID: id, DisplayName: name, PersonKey: "puuid:" + id}
	}
	mkCand := func(gid string, offsetMin int, durSec int, remake bool, kind CrewVerdictKind, members ...tableMember) tableCandidate {
		return tableCandidate{
			GameID:      gid,
			QueueName:   "海克斯大乱斗",
			CreatedAtMs: baseMs + int64(offsetMin)*60*1000,
			DurationSec: durSec,
			IsRemake:    remake,
			HumanCount:  5,
			Eval: CrewEvaluation{
				Kind:     kind,
				Source:   "L3_friends",
				CrewSize: 1 + len(members),
			},
			CrewMembers: members,
		}
	}

	// 1. 4p -> 5p -> 5p (subCrew == nil because D attended 2/3 >= ceil(3/2)=2, yet D missed game 1!)
	// MUST NOT say "零换人" or "阵容 100% 相同"!
	t1, _, _, _, _ := clusterRecentMatchesIntoTables([]tableCandidate{
		mkCand("G1", 0, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙")),
		mkCand("G2", 20, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙"), m("d", "丁")),
		mkCand("G3", 40, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙"), m("d", "丁")),
	})
	if len(t1) != 1 {
		t.Fatalf("expected 1 table for 4p->5p->5p, got %d", len(t1))
	}
	if strings.Contains(t1[0].EvidenceLabel, "零换人") || strings.Contains(t1[0].MergeNote, "100%") {
		t.Fatalf("4p->5p->5p MUST NOT falsely report 零换人 / 100%% 相同: evidence=%q merge=%q", t1[0].EvidenceLabel, t1[0].MergeNote)
	}
	if !strings.Contains(t1[0].MergeNote, "中途增减员") {
		t.Fatalf("expected 中途增减员 in MergeNote, got %q", t1[0].MergeNote)
	}

	// 2. Remake consistency: 2 valid + 1 remake (all 4 teammates present in all 3) -> "有效 2 局 + 重开 1 局"
	t2, _, _, _, _ := clusterRecentMatchesIntoTables([]tableCandidate{
		mkCand("R1", 0, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙"), m("d", "丁")),
		mkCand("R2", 18, 180, true, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙"), m("d", "丁")),
		mkCand("R3", 24, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙"), m("d", "丁")),
	})
	if len(t2) != 1 || t2[0].GameCount != 2 || t2[0].RemakeCount != 1 {
		t.Fatalf("expected 1 table (valid=2, remake=1), got %+v", t2)
	}
	if !strings.Contains(t2[0].MergeNote, "有效 2 局 + 重开 1 局") {
		t.Fatalf("expected consistent '有效 2 局 + 重开 1 局' in MergeNote, got %q", t2[0].MergeNote)
	}

	// 3. splitReason priority + 1-game isolated suspected table label (任朝暮OwO)
	t3, _, _, _, _ := clusterRecentMatchesIntoTables([]tableCandidate{
		mkCand("S1", 0, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙")),
		// 10m later, 0 overlap, suspected -> MUST prioritize "0 人重合" over "车队确认级别不同"
		mkCand("S2", 25, 900, false, CrewVerdictSuspected, m("x", "孤立疑似")),
		// 3h later, 0 overlap, confirmed -> MUST prioritize ">=2h" over "车队确认级别不同"
		mkCand("S3", 220, 900, false, CrewVerdictConfirmed, m("y", "新队友")),
	})
	if len(t3) != 3 {
		t.Fatalf("expected 3 tables, got %d (%+v)", len(t3), t3)
	}
	// Remember tables are returned newest -> oldest: t3[0]=S3, t3[1]=S2, t3[2]=S1
	if !strings.Contains(t3[0].SplitReason, "小时") {
		t.Fatalf("S3 (>=2h gap) MUST prioritize gap over prevSus!=currSus, got %q", t3[0].SplitReason)
	}
	if !strings.Contains(t3[1].SplitReason, "0 人重合") {
		t.Fatalf("S2 (0 overlap) MUST prioritize 0-overlap over prevSus!=currSus, got %q", t3[1].SplitReason)
	}
	if strings.Contains(t3[1].EvidenceLabel, "连同 2 场") || t3[1].EvidenceLabel != "疑似车友（单局偶遇 · 待确认）" {
		t.Fatalf("1-game isolated suspected table MUST NOT say '连同 2 场', got %q", t3[1].EvidenceLabel)
	}

	// 4. 997 12-15 pure short-gap expansion: 2p -> 4p -> 5p (departed==0, gap<30m) merges into 1 table,
	// AND a subsequent 1-sub game on the expanded 5p squad stays in the same table!
	t4, _, _, _, _ := clusterRecentMatchesIntoTables([]tableCandidate{
		mkCand("E1", 0, 900, false, CrewVerdictConfirmed, m("a", "甲")),
		mkCand("E2", 20, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙")),
		mkCand("E3", 40, 900, false, CrewVerdictConfirmed, m("a", "甲"), m("b", "乙"), m("c", "丙"), m("d", "丁")),
		mkCand("E4", 60, 900, false, CrewVerdictConfirmed, m("b", "乙"), m("c", "丙"), m("d", "丁"), m("e", "戊")),
	})
	if len(t4) != 1 || t4[0].GameCount != 4 || t4[0].CrewSize != 5 {
		t.Fatalf("pure short-gap expansion 2p->4p->5p (+1 sub) must merge into 1 table, got %d tables: %+v", len(t4), t4)
	}
}

// A4 [P2]: 40-game history query (endIndex=39) keeps a 25-game marathon intact without truncating at 20.
func TestV241_A4_FortyGameWindowKeepsMarathonIntact(t *testing.T) {
	baseMs := time.Now().UnixMilli() - 30*20*60*1000
	var requestedEndIndex string
	gamesArr := make([]map[string]any, 0, 25)
	details := make(map[string]string, 25)
	mates := []lcu.CoplayMember{
		{PUUID: "p-d1", DisplayName: "马拉松甲", TagLine: "1", NormName: "马拉松甲"},
		{PUUID: "p-d2", DisplayName: "马拉松乙", TagLine: "2", NormName: "马拉松乙"},
	}
	for i := 25; i >= 1; i-- {
		gid := fmt.Sprintf("200%02d", i)
		ts := baseMs + int64(i)*18*60*1000
		gamesArr = append(gamesArr, map[string]any{
			"gameId":       gid,
			"gameCreation": ts,
			"gameDuration": 900,
			"queueId":      2400,
			"gameMode":     "KIWI",
			"mapId":        12,
			"participants": []any{map[string]any{"championId": 103, "stats": map[string]any{"win": true, "kills": 5, "deaths": 3, "assists": 10, "totalDamageDealtToChampions": 30000}}},
		})
		details[gid] = makeMockMatchDetailJSON(gid, ts, 900, false, mates, nil)
	}
	listResp, _ := json.Marshal(map[string]any{"games": map[string]any{"games": gamesArr}})

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/lol-match-history/v1/products/lol/current-summoner/matches":
			requestedEndIndex = r.URL.Query().Get("endIndex")
			_, _ = w.Write(listResp)
		case strings.HasPrefix(r.URL.Path, "/lol-match-history/v1/games/"):
			gid := strings.TrimPrefix(r.URL.Path, "/lol-match-history/v1/games/")
			_, _ = w.Write([]byte(details[gid]))
		case r.URL.Path == "/lol-chat/v1/friends":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.coplayTailDelay = 1 * time.Millisecond
	client := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.mu.Lock()
	eng.lcuClient = client
	eng.lcuStatus = lcu.StatusConnected
	eng.localPUUID = "puuid-me"
	eng.localGameName = "Deft"
	eng.championsHydrated = true
	eng.mu.Unlock()

	res, err := eng.ListRecentMatches(context.Background())
	if err != nil {
		t.Fatalf("ListRecentMatches failed: %v", err)
	}
	if requestedEndIndex != "39" {
		t.Fatalf("expected ListRecentMatches to request endIndex=39, got %q", requestedEndIndex)
	}
	if len(res.Matches) != 25 {
		t.Fatalf("expected all 25 marathon games returned (not truncated at 20), got %d", len(res.Matches))
	}
	// Wait for progressive tail pre-warm to finish all 25 games
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if eng.crewCacheSummary().CoplayGamesCount >= 25 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	res2, err := eng.ListRecentMatches(context.Background())
	if err != nil {
		t.Fatalf("second ListRecentMatches failed: %v", err)
	}
	if res2.ConfirmedTableCount != 1 || len(res2.Tables) != 1 || res2.Tables[0].GameCount != 25 {
		t.Fatalf("expected 1 intact 25-game marathon table across 20-game cliff, got confirmed=%d tables=%+v",
			res2.ConfirmedTableCount, res2.Tables)
	}
}

// B1 [P0]: Never push Active:false when wasCloudActive==false (seals solo exit, idle close, non-ARAM finish);
// push Active:false once when wasCloudActive==true; monotonic seq prevents late ChampSelect push after dodge.
func TestV241_B1_NeverPushActiveFalseUnlessCloudWasActiveAndChampSelectSeqOrder(t *testing.T) {
	var mu sync.Mutex
	var pushes []cloud.LiveTelemetryPayload
	blockFirstPush := make(chan struct{})
	firstPushEntered := make(chan struct{})
	var delayOnce int32

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/live-telemetry") {
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Phase == "ChampSelect" && atomic.CompareAndSwapInt32(&delayOnce, 1, 2) {
				close(firstPushEntered)
				select {
				case <-blockFirstPush:
				case <-r.Context().Done():
					return
				}
			}
			mu.Lock()
			pushes = append(pushes, p)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer cloudSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), CloudClient: cloud.NewClient()})
	eng.mu.Lock()
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "SAFE01"
	eng.mu.Unlock()

	// 1. Idle close / solo exit / non-ARAM finish when cloudTelemetryActive==false -> MUST send 0 Active:false pushes!
	lastPhase := "InProgress"
	eng.clearCloudLiveTelemetry(context.Background(), true)
	eng.onPhaseTransition(context.Background(), nil, "None", &lastPhase)
	mu.Lock()
	if len(pushes) != 0 {
		t.Fatalf("clearCloudLiveTelemetry MUST send 0 Active:false when cloudTelemetryActive==false, got %+v", pushes)
	}
	mu.Unlock()

	// 2. When cloudTelemetryActive==true -> clearCloudLiveTelemetry sends exactly 1 Active:false, and second call sends 0!
	eng.mu.Lock()
	eng.cloudTelemetryActive = true
	eng.mu.Unlock()
	eng.clearCloudLiveTelemetry(context.Background(), true)
	eng.clearCloudLiveTelemetry(context.Background(), true)
	mu.Lock()
	if len(pushes) != 1 || pushes[0].Active {
		t.Fatalf("expected exactly 1 Active=false push after wasCloudActive=true, got %+v", pushes)
	}
	pushes = nil
	mu.Unlock()

	// 3. ChampSelect dodge race (in-flight HTTP on wire): server may already have received Active:true
	// before TCP cancel, so clearCloudLiveTelemetry MUST serialize after it and guarantee final state Active:false!
	eng.SetAutoRecordSolo(true)
	atomic.StoreInt32(&delayOnce, 1)
	var cs map[string]any
	_ = json.Unmarshal([]byte(`{"myTeam":[{"cellId":1,"puuid":"p1","gameName":"甲","championId":86}]}`), &cs)
	eng.mu.Lock()
	eng.phase = "ChampSelect"
	eng.mu.Unlock()
	eng.captureChampSelect(context.Background(), nil, cs)

	// Wait until the slow ChampSelect HTTP push is in-flight, then trigger dodge -> Lobby
	select {
	case <-firstPushEntered:
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for ChampSelect push to enter handler")
	}
	close(blockFirstPush) // allow server to finish processing the in-flight Active:true
	lastPhase = "ChampSelect"
	eng.onPhaseTransition(context.Background(), nil, "Lobby", &lastPhase)
	time.Sleep(80 * time.Millisecond)

	eng.mu.RLock()
	stillActive := eng.cloudTelemetryActive
	eng.mu.RUnlock()
	if stillActive {
		t.Fatal("dodge transition MUST leave cloudTelemetryActive=false")
	}
	mu.Lock()
	if len(pushes) == 0 || pushes[len(pushes)-1].Active {
		t.Fatalf("after in-flight ChampSelect dodge, final cloud push MUST be Active=false, got %+v", pushes)
	}
	pushes = nil
	mu.Unlock()

	// 4. ChampSelect dodge race (before goroutine acquires livePushMu): monotonic seq drops stale push completely (0 requests!)
	eng.livePushMu.Lock()
	var cs2 map[string]any
	_ = json.Unmarshal([]byte(`{"myTeam":[{"cellId":1,"puuid":"p1","gameName":"甲","championId":99}]}`), &cs2)
	eng.mu.Lock()
	eng.phase = "ChampSelect"
	eng.mu.Unlock()
	eng.captureChampSelect(context.Background(), nil, cs2)
	// Bump seq & cancel before releasing livePushMu (simulates dodge winning the mutex before async ChampSelect push starts HTTP)
	eng.mu.Lock()
	eng.liveTelemetrySeq++
	if eng.cancelChampPush != nil {
		eng.cancelChampPush()
		eng.cancelChampPush = nil
	}
	eng.mu.Unlock()
	eng.livePushMu.Unlock()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	if len(pushes) != 0 {
		t.Fatalf("stale ChampSelect push superseded before HTTP MUST send 0 requests, got %+v", pushes)
	}
	mu.Unlock()
}

// B2 [P0/P1]: Startup phase-before-lobby preserves Tab 0 on mid-game restart; cold-start Fail-Closed;
// Tab 0 requires >=1 non-self overlap; false->true flip retracts Active:false once; stale disk LCU roster won't push setup.
func TestV241_B2_StartupPhaseBeforeLobbyColdStartFailClosedAndStaleDiskRosterGuard(t *testing.T) {
	var mu sync.Mutex
	var livePushes []cloud.LiveTelemetryPayload
	var setupPushes []cloud.AssistantSetupPayload
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/live-telemetry"):
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			livePushes = append(livePushes, p)
			mu.Unlock()
		case strings.HasSuffix(r.URL.Path, "/assistant-setup"):
			var p cloud.AssistantSetupPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			setupPushes = append(setupPushes, p)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer cloudSrv.Close()

	cfgDir := t.TempDir()
	// Pre-populate a saved LCU roster on disk
	preEng := damage.NewEngine(filepath.Join(cfgDir, "damage_session.json"))
	preEng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "old-party",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-me", GameName: "眼泪成诗", TagLine: "45213", DisplayName: "眼泪成诗", IsLeader: true},
			{PUUID: "puuid-old-mate", GameName: "昨天好友", TagLine: "1001", DisplayName: "昨天好友"},
		},
	})

	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	// Hydrate puuid-me via LCU summoner event so v2.5.0's per-PUUID storage switches from
	// clean cold-start _manual workspace and migrates puuid-me's legacy LCU roster (still unconfirmed).
	eng.handleCurrentSummonerEvent(context.Background(), nil, json.RawMessage(`{"puuid":"puuid-me","gameName":"眼泪成诗","tagLine":"45213"}`))
	eng.mu.Lock()
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "ROOM22"
	eng.mu.Unlock()

	// 1. Stale disk LCU roster MUST NOT auto-push assistant-setup before first live LCU confirmation!
	eng.pushAssistantSetup(context.Background(), true)
	mu.Lock()
	if len(setupPushes) != 0 {
		t.Fatalf("unconfirmed disk LCU roster MUST NOT overwrite shared cloud room setup, got %d pushes", len(setupPushes))
	}
	mu.Unlock()

	// 2. Cold-start Fail-Closed when bound to shared room AND Tab 0 has 0 non-self overlap with current solo players!
	soloPlayers := []cloud.LiveTelemetryPlayer{
		{SummonerName: "眼泪成诗#45213", ChampionName: "阿狸", Floor: 1},
		{SummonerName: "纯路人A#999", ChampionName: "盖伦", Floor: 2},
	}
	suppressed, _ := eng.shouldSuppressCloudLiveTelemetry(soloPlayers)
	if !suppressed {
		t.Fatal("cold-start with stale non-overlapping Tab 0 roster MUST be Fail-Closed (suppressed=true)")
	}

	// 3. When 1 non-self Tab 0 teammate accurately overlaps -> allowed (suppressed=false)!
	crewPlayers := []cloud.LiveTelemetryPlayer{
		{SummonerName: "眼泪成诗#45213", ChampionName: "阿狸", Floor: 1},
		{SummonerName: "昨天好友#1001", ChampionName: "盖伦", Floor: 2},
	}
	suppressedCrew, _ := eng.shouldSuppressCloudLiveTelemetry(crewPlayers)
	if suppressedCrew {
		t.Fatal("matching non-self Tab 0 teammate MUST allow cloud push (suppressed=false)")
	}

	// 4. Flip from suppressed=false (cloudTelemetryActive=true) to suppressed=true retracts Active:false ONCE while keeping local HUD telemetry!
	eng.mu.Lock()
	eng.cloudTelemetryActive = true
	eng.lcuStatus = lcu.StatusConnected
	eng.mu.Unlock()
	eng.crew.mu.Lock()
	eng.crew.activeMatchLobby = &LobbyHandoffSnapshot{SoloConfirmed: true, ObservedAt: time.Now()}
	eng.crew.mu.Unlock()

	eng.applyLiveClientData(context.Background(), &liveclient.AllGameData{
		ActivePlayer: liveclient.ActivePlayer{RiotID: "眼泪成诗#45213", RiotIDGameName: "眼泪成诗", RiotIDTagLine: "45213"},
		GameData:     liveclient.LiveGameData{GameMode: "KIWI", GameTime: 60, MapNumber: 12},
		AllPlayers: []liveclient.LivePlayer{
			{RiotID: "眼泪成诗#45213", RiotIDGameName: "眼泪成诗", RiotIDTagLine: "45213", ChampionName: "阿狸", Team: "ORDER", Level: 5},
			{RiotID: "纯路人A#999", RiotIDGameName: "纯路人A", RiotIDTagLine: "999", ChampionName: "盖伦", Team: "ORDER", Level: 5},
		},
	})
	mu.Lock()
	if len(livePushes) != 1 || livePushes[0].Active {
		t.Fatalf("expected single Active=false retraction when suppressed flips false->true, got %+v", livePushes)
	}
	mu.Unlock()
	snap := eng.Snapshot()
	if snap.LiveTelemetry == nil || !snap.LiveTelemetryCloudPaused {
		t.Fatalf("local HUD liveTelemetry must stay visible with LiveTelemetryCloudPaused=true, got tel=%v paused=%v",
			snap.LiveTelemetry != nil, snap.LiveTelemetryCloudPaused)
	}

	// 5. Mid-game restart: handlePhaseQuery -> pollLobby (404) MUST NOT wipe Tab 0 roster during InProgress!
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-gameflow/v1/gameflow-phase":
			_, _ = w.Write([]byte(`"InProgress"`))
		case "/lol-lobby/v2/lobby":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()
	client := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	var phaseTrack string
	eng.handlePhaseQuery(context.Background(), client, &phaseTrack)
	eng.pollLobby(context.Background(), client)
	if len(eng.Damage().Snapshot().Players) != 2 {
		t.Fatalf("InProgress 404 lobby after handlePhaseQuery MUST NOT clear Tab 0 roster, got %+v", eng.Damage().Snapshot().Players)
	}
}

// B3 [P1]: Duplicate-name PUUID strictness (眼泪成诗#45213 vs #96365) across isSelf, recordCoplayFromIngest,
// shouldSuppressCloudLiveTelemetry (floors PUUID first & no cross-PUUID coplayByName sum), and annotateIngest.
func TestV241_B3_DuplicateNameStrictPUUIDAcrossCrewLiveSyncAndHUD(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.localPUUID = "puuid-me"
	eng.localGameName = "眼泪成诗"
	eng.localTagLine = "45213"
	eng.cfg.RoomCode = "DUP01"
	eng.mu.Unlock()

	// 1. recordCoplayFromIngest MUST keep duplicate-name teammate 眼泪成诗#96365 (distinct PUUID) in CoPlayers (not skipped as self!)
	eng.recordCoplayFromIngest(cloud.MatchIngestPayload{
		GameID: "G_DUP1",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-me", SummonerName: "眼泪成诗#45213"},
			{PUUID: "puuid-dup", SummonerName: "眼泪成诗#96365"},
		},
	}, time.Now().UnixMilli())
	eng.crew.mu.Lock()
	rec := eng.crew.coplayByGameID["G_DUP1"]
	eng.crew.mu.Unlock()
	if rec == nil || len(rec.CoPlayers) != 1 || rec.CoPlayers[0].PUUID != "puuid-dup" {
		t.Fatalf("recordCoplayFromIngest MUST NOT treat distinct-PUUID duplicate name as self, got %+v", rec)
	}

	// 2. Two distinct strangers with the SAME bare name "路人甲" (1 game each) MUST NOT sum to 2 in shouldSuppressCloudLiveTelemetry!
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.friendsByPUUID["puuid-friend"] = lcu.FriendInfo{PUUID: "puuid-friend", GameName: "眼泪成诗", TagLine: "11111"}
	eng.crew.friendsByNormList["眼泪成诗"] = []lcu.FriendInfo{{PUUID: "puuid-friend", GameName: "眼泪成诗", TagLine: "11111"}}
	eng.crew.coplayByGameID = map[string]*lcu.MatchCoplayRecord{
		"G_X1": {GameID: "G_X1", CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-s1", DisplayName: "路人甲", TagLine: "101", NormName: "路人甲"}}},
		"G_X2": {GameID: "G_X2", CoPlayers: []lcu.CoplayMember{{PUUID: "puuid-s2", DisplayName: "路人甲", TagLine: "202", NormName: "路人甲"}}},
	}
	eng.crew.recentGameOrder = []string{"G_X2", "G_X1"}
	eng.crew.mu.Unlock()

	// Also put duplicate-name stranger 眼泪成诗#96365 (puuid-dup != puuid-friend) in floors -> MUST remain suppressed (solo)!
	eng.mu.Lock()
	eng.floors = &lcu.FloorSnapshot{
		Entries: []lcu.FloorEntry{
			{Floor: 1, PUUID: "puuid-me", SummonerName: "眼泪成诗", TagLine: "45213", ChampionName: "阿狸"},
			{Floor: 2, PUUID: "puuid-dup", SummonerName: "眼泪成诗", TagLine: "96365", ChampionName: "亚索"},
			{Floor: 3, PUUID: "puuid-s3", SummonerName: "路人甲", TagLine: "303", ChampionName: "盖伦"},
		},
	}
	eng.mu.Unlock()

	suppressed, _ := eng.shouldSuppressCloudLiveTelemetry([]cloud.LiveTelemetryPlayer{
		{SummonerName: "眼泪成诗#45213", ChampionName: "阿狸", Floor: 1},
		{SummonerName: "眼泪成诗#96365", ChampionName: "亚索", Floor: 2},
		{SummonerName: "路人甲#303", ChampionName: "盖伦", Floor: 3},
	})
	if !suppressed {
		t.Fatal("duplicate-name stranger (distinct PUUID) and 1+1 distinct-PUUID same-name strangers MUST NOT bypass solo suppression")
	}

	// 3. annotateIngestWithRoundAndRoster MUST match by PUUID strictly so duplicate-name stranger doesn't steal local alias/factor!
	ing := cloud.MatchIngestPayload{
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-me", SummonerName: "眼泪成诗#45213"},
			{PUUID: "puuid-dup", SummonerName: "眼泪成诗#96365"},
		},
	}
	rr := &damage.RoundResult{
		Mode: damage.ModeSolo,
		Groups: []damage.SettledGroup{
			{ID: "A", Label: "1队", Players: []damage.SettledPlayer{{PUUID: "puuid-me", Name: "本人备注", GameName: "眼泪成诗", PersonalFactor: 200}}},
		},
	}
	roster := []damage.Player{
		{PUUID: "puuid-me", Name: "本人备注", GameName: "眼泪成诗", TagLine: "45213", Factor: 200},
	}
	annotateIngestWithRoundAndRoster(&ing, rr, roster)
	if ing.Players[0].DisplayName != "本人备注" || ing.Players[0].FactorPct != 200 {
		t.Fatalf("expected puuid-me annotated with DisplayName/FactorPct, got %+v", ing.Players[0])
	}
	if ing.Players[1].DisplayName == "本人备注" || ing.Players[1].FactorPct == 200 {
		t.Fatalf("duplicate-name stranger puuid-dup MUST NOT steal puuid-me's DisplayName/FactorPct: %+v", ing.Players[1])
	}
}

// B4 [P1]: items.json priceTotal wired into applyLiveClientData ItemGold (including 0g free items) AND
// live solo 5v5 remake intercepted without polluting history or e.lastIngest (while crew 5v5 remake IS recorded).
func TestV241_B4_ItemsJSONPriceInLiveTelemetryAndSoloRemakeBlocked(t *testing.T) {
	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"puuid-me","summonerId":1,"gameName":"眼泪成诗","tagLine":"45213"}`))
		case "/lol-game-data/assets/v1/items.json":
			_, _ = w.Write([]byte(`[{"id":220013,"price":0,"priceTotal":0},{"id":3078,"price":333,"priceTotal":3333}]`))
		case "/lol-chat/v1/friends":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	client := lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 2*time.Second)
	eng.ensureSummonerHydrated(context.Background(), client, false)
	eng.applyLiveClientData(context.Background(), &liveclient.AllGameData{
		ActivePlayer: liveclient.ActivePlayer{RiotID: "眼泪成诗#45213", RiotIDGameName: "眼泪成诗", RiotIDTagLine: "45213"},
		GameData:     liveclient.LiveGameData{GameMode: "KIWI", GameTime: 300, MapNumber: 12},
		AllPlayers: []liveclient.LivePlayer{
			{
				RiotID: "眼泪成诗#45213", RiotIDGameName: "眼泪成诗", RiotIDTagLine: "45213",
				ChampionName: "阿狸", Team: "ORDER", Level: 9,
				Items: []liveclient.LiveItem{
					{ItemID: 220013, DisplayName: "魄罗佳肴", Price: 500, Count: 1},
					{ItemID: 3078, DisplayName: "三相之力", Price: 333, Count: 1},
				},
			},
		},
	})
	tel := eng.Snapshot().LiveTelemetry
	if tel == nil || len(tel.Players) != 1 || tel.Players[0].ItemGold != 3333 {
		t.Fatalf("expected ItemGold=3333 from hydrated items.json (220013=0 + 3078=3333), got %+v", tel)
	}

	// Solo 5v5 live remake -> intercepted before history or lastIngest!
	eng.crew.mu.Lock()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.activeMatchLobby = &LobbyHandoffSnapshot{SoloConfirmed: true, ObservedAt: time.Now()}
	eng.crew.mu.Unlock()
	remakePayload := cloud.MatchIngestPayload{
		GameID:       "G_SOLO_REMAKE",
		QueueName:    "海克斯大乱斗",
		MatchOutcome: "remake",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-me", SummonerName: "眼泪成诗"},
			{PUUID: "p-r1", SummonerName: "路人1"},
			{PUUID: "p-r2", SummonerName: "路人2"},
			{PUUID: "p-r3", SummonerName: "路人3"},
			{PUUID: "p-r4", SummonerName: "路人4"},
		},
	}
	eng.deliverMatchIngestFull(context.Background(), nil, remakePayload, false, time.Now().UnixMilli())
	if len(eng.Damage().Snapshot().History) != 0 || eng.Snapshot().LastIngest != nil {
		t.Fatalf("solo 5v5 remake MUST NOT pollute history or lastIngest: hist=%d last=%+v",
			len(eng.Damage().Snapshot().History), eng.Snapshot().LastIngest)
	}

	// Crew 5v5 live remake (L1 5-man handoff) -> recorded as remake!
	eng.crew.mu.Lock()
	eng.crew.activeMatchLobby = &LobbyHandoffSnapshot{
		ObservedAt:   time.Now(),
		Members:      []lcu.LobbyMember{{PUUID: "puuid-me", GameName: "眼泪成诗"}, {PUUID: "p-r1", GameName: "车友1"}},
		MemberPUUIDs: map[string]bool{"puuid-me": true, "p-r1": true},
		MemberNames:  map[string]bool{"眼泪成诗": true, "车友1": true},
	}
	eng.crew.mu.Unlock()
	remakePayload.GameID = "G_CREW_REMAKE"
	eng.deliverMatchIngestFull(context.Background(), nil, remakePayload, false, time.Now().UnixMilli())
	if len(eng.Damage().Snapshot().History) != 1 || !eng.Damage().Snapshot().History[0].IsRemake {
		t.Fatalf("crew 5v5 remake should be recorded as remake, got %+v", eng.Damage().Snapshot().History)
	}
}

// B5 [P2]: Reconnect phase logs clear friendly message and exposes Phase=Reconnect.
func TestV241_B5_ReconnectPhaseLogAndHUDState(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	lastPhase := "InProgress"
	eng.onPhaseTransition(context.Background(), nil, "Reconnect", &lastPhase)
	snap := eng.Snapshot()
	if snap.Phase != "Reconnect" {
		t.Fatalf("expected Phase=Reconnect, got %q", snap.Phase)
	}
	foundLog := false
	for _, entry := range snap.Logs {
		if strings.Contains(entry.Message, "检测到对局断线重连中") {
			foundLog = true
			break
		}
	}
	if !foundLog {
		t.Fatalf("expected friendly Reconnect log message, got logs=%+v", snap.Logs)
	}
}

// Review Hardening #1: Live match detail & EOG MUST preserve EnemyCoPlayers across recordCoplayFromIngest
// so consecutive live high-ELO matches retain negative enemy collision signals and remake lockstep checks.
func TestV241_Review_LiveDetailAndEogPreserveEnemyCoPlayers(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "p-me"
	eng.localGameName = "我本人"
	eng.localTagLine = "1001"
	eng.mu.Unlock()

	nowMs := time.Now().UnixMilli()
	// Game 1 delivered via WS EOG where 高分路人甲 is on the ENEMY team
	eog1 := map[string]any{
		"gameId":          55001,
		"queueId":         2400,
		"gameMode":        "KIWI",
		"gameLength":      960,
		"endOfGameResult": "GameComplete",
		"localPlayer":     map[string]any{"teamId": 100, "puuid": "p-me"},
		"teams": []any{
			map[string]any{
				"teamId":       100,
				"isPlayerTeam": true,
				"players": []any{
					map[string]any{"puuid": "p-me", "riotIdGameName": "我本人", "riotIdTagLine": "1001", "isLocalPlayer": true, "championId": 1, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 20000}},
					map[string]any{"puuid": "p-r1", "riotIdGameName": "路人1", "championId": 2, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 15000}},
				},
			},
			map[string]any{
				"teamId": 200,
				"players": []any{
					map[string]any{"puuid": "p-snipe", "riotIdGameName": "楚岩cy", "riotIdTagLine": "8888", "championId": 3, "stats": map[string]any{"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 22000}},
				},
			},
		},
	}
	eng.processEogPayload(context.Background(), nil, eog1, "")

	eng.crew.mu.Lock()
	rec1 := eng.crew.coplayByGameID["55001"]
	eng.crew.mu.Unlock()
	if rec1 == nil || len(rec1.EnemyCoPlayers) != 1 || rec1.EnemyCoPlayers[0].PUUID != "p-snipe" {
		t.Fatalf("EOG delivery MUST preserve EnemyCoPlayers without being clobbered by recordCoplayFromIngest, got %+v", rec1)
	}

	// Game 2 delivered via deliverNormalizedMatchDetail where 楚岩cy is on ENEMY team again
	detail2 := map[string]any{
		"gameId":       55002,
		"gameCreation": float64(nowMs - 600000),
		"gameDuration": 900,
		"queueId":      2400,
		"gameMode":     "KIWI",
		"mapId":        12,
		"participantIdentities": []any{
			map[string]any{"participantId": 1, "player": map[string]any{"puuid": "p-me", "gameName": "我本人", "tagLine": "1001"}},
			map[string]any{"participantId": 2, "player": map[string]any{"puuid": "p-r2", "gameName": "路人2", "tagLine": "2"}},
			map[string]any{"participantId": 6, "player": map[string]any{"puuid": "p-snipe", "gameName": "楚岩cy", "tagLine": "8888"}},
		},
		"participants": []any{
			map[string]any{"participantId": 1, "teamId": 100, "championId": 1, "stats": map[string]any{"totalDamageDealtToChampions": 18000}},
			map[string]any{"participantId": 2, "teamId": 100, "championId": 2, "stats": map[string]any{"totalDamageDealtToChampions": 16000}},
			map[string]any{"participantId": 6, "teamId": 200, "championId": 3, "stats": map[string]any{"totalDamageDealtToChampions": 21000}},
		},
	}
	eng.deliverNormalizedMatchDetail(context.Background(), nil, detail2)
	eng.crew.mu.Lock()
	rec2 := eng.crew.coplayByGameID["55002"]
	eng.crew.mu.Unlock()
	if rec2 == nil || len(rec2.EnemyCoPlayers) != 1 || rec2.EnemyCoPlayers[0].PUUID != "p-snipe" {
		t.Fatalf("deliverNormalizedMatchDetail MUST preserve EnemyCoPlayers without recordCoplayFromIngest clobbering, got %+v", rec2)
	}
}

// Review Hardening #2: When gameID is listed in recentGameOrder but NOT yet present in coplayByGameID
// (e.g. background warm still running or 503), evaluateMatchCrew MUST still count the current match's players!
func TestV241_Review_EvaluateMatchCrewCountsTargetWhenInOrderButUncached(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "p-me"
	eng.localGameName = "我本人"
	eng.mu.Unlock()

	nowMs := time.Now().UnixMilli()
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	// G3 is in recentGameOrder, but coplayByGameID only has G1 and G2 cached so far!
	eng.crew.recentGameOrder = []string{"G3", "G2", "G1"}
	eng.crew.coplayByGameID["G1"] = &lcu.MatchCoplayRecord{
		GameID: "G1", CreatedAtMs: nowMs - 40*60*1000, HumanCount: 5,
		CoPlayers: []lcu.CoplayMember{{PUUID: "p-mate", DisplayName: "真车友", NormName: "真车友"}},
	}
	eng.crew.coplayByGameID["G2"] = &lcu.MatchCoplayRecord{
		GameID: "G2", CreatedAtMs: nowMs - 20*60*1000, HumanCount: 5,
		CoPlayers: []lcu.CoplayMember{{PUUID: "p-mate", DisplayName: "真车友", NormName: "真车友"}},
	}
	eng.crew.mu.Unlock()

	ev := eng.evaluateMatchCrew(context.Background(), nil, "G3", nowMs, false, []cloud.MatchIngestPlayer{
		{PUUID: "p-me", SummonerName: "我本人"},
		{PUUID: "p-mate", SummonerName: "真车友"},
		{PUUID: "p-r1", SummonerName: "路人1"},
	}, true)
	if ev.Kind != CrewVerdictConfirmed || !ev.CrewPUUIDs["p-mate"] {
		t.Fatalf("uncached G3 in recentGameOrder MUST still be counted (2 cached + G3 = 3 -> Confirmed), got %+v", ev)
	}
}

// Review Hardening #3: shouldSuppressCloudLiveTelemetry MUST NOT let a duplicate-name LiveClient stranger
// bypass floors PUUID rejection via bare-name Tab 0 fallback, AND MUST apply enemy negative signal to L4 coplay.
func TestV241_Review_SoloGuardBlocksTab0BareNameBypassAndEnemyPoolRegular(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.localPUUID = "pu-me"
	eng.localGameName = "我本人"
	eng.localTagLine = "1001"
	eng.cfg.RoomCode = "ROOM01"
	// ChampSelect floors captured exact PUUID of teammate 眼泪成诗#96365 (a STRANGER!)
	eng.floors = lcu.ExtractChampSelectFloors(map[string]any{
		"myTeam": []any{
			map[string]any{"cellId": 1, "puuid": "pu-me", "gameName": "我本人", "tagLine": "1001", "championId": 1},
			map[string]any{"cellId": 2, "puuid": "pu-stranger-96365", "gameName": "眼泪成诗", "tagLine": "96365", "championId": 2},
		},
	}, lcu.NewChampionLookup())
	eng.mu.Unlock()

	// Tab 0 holds friend 眼泪成诗 with PUUID="pu-friend-45213" and BLANK TagLine!
	eng.damage.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-old",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", GameName: "我本人", DisplayName: "我本人", IsLeader: true},
			{PUUID: "pu-friend-45213", GameName: "眼泪成诗", DisplayName: "眼泪成诗"},
		},
	})
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.mu.Unlock()

	livePlayers := []cloud.LiveTelemetryPlayer{
		{SummonerName: "我本人#1001", Floor: 1},
		{SummonerName: "眼泪成诗#96365", Floor: 2},
	}
	if suppressed, _ := eng.shouldSuppressCloudLiveTelemetry(livePlayers); !suppressed {
		t.Fatal("duplicate-name stranger resolved by floors PUUID MUST NOT bypass Tab 0 check via blank TagLine bare name")
	}

	// High-ELO pool regular: 2 ally games AND 3 enemy games in recent window -> MUST remain suppressed!
	eng.damage.ClearLiveLobby()
	eng.mu.Lock()
	eng.floors = lcu.ExtractChampSelectFloors(map[string]any{
		"myTeam": []any{
			map[string]any{"cellId": 1, "puuid": "pu-me", "gameName": "我本人", "tagLine": "1001", "championId": 1},
			map[string]any{"cellId": 2, "puuid": "pu-poolreg", "gameName": "楚岩cy", "tagLine": "8888", "championId": 2},
		},
	}, lcu.NewChampionLookup())
	eng.mu.Unlock()
	eng.crew.mu.Lock()
	eng.crew.recentGameOrder = []string{"E3", "E2", "E1", "A2", "A1"}
	for _, gid := range []string{"A1", "A2"} {
		eng.crew.coplayByGameID[gid] = &lcu.MatchCoplayRecord{
			GameID: gid, HumanCount: 5,
			CoPlayers: []lcu.CoplayMember{{PUUID: "pu-poolreg", DisplayName: "楚岩cy", TagLine: "8888", NormName: "楚岩cy"}},
		}
	}
	for _, gid := range []string{"E1", "E2", "E3"} {
		eng.crew.coplayByGameID[gid] = &lcu.MatchCoplayRecord{
			GameID: gid, HumanCount: 5,
			EnemyCoPlayers: []lcu.CoplayMember{{PUUID: "pu-poolreg", DisplayName: "楚岩cy", TagLine: "8888", NormName: "楚岩cy"}},
		}
	}
	eng.crew.mu.Unlock()
	if suppressed, _ := eng.shouldSuppressCloudLiveTelemetry([]cloud.LiveTelemetryPlayer{
		{SummonerName: "我本人#1001", Floor: 1},
		{SummonerName: "楚岩cy#8888", Floor: 2},
	}); !suppressed {
		t.Fatal("high-ELO pool regular with 2 ally + 3 enemy games MUST NOT unlock cloud live telemetry")
	}
}

// Review Hardening #4: Concurrent ChampSelect/LiveClient cancellation, retract on suppressed flip
// while ChampSelect push is in-flight, and room switch never poisoning cloudTelemetryActive for new room.
func TestV241_Review_InFlightChampCancelToSuppressedRetractsAndRoomSwitchSafe(t *testing.T) {
	var mu sync.Mutex
	type pushRec struct {
		room   string
		active bool
	}
	var pushes []pushRec
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/live-telemetry") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			room := ""
			if len(parts) >= 3 {
				room = parts[2]
			}
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Active && room == "ROOMA1" {
				firstOnce.Do(func() {
					close(firstStarted)
					select {
					case <-releaseFirst:
					case <-r.Context().Done():
					}
				})
			}
			mu.Lock()
			pushes = append(pushes, pushRec{room: room, active: p.Active})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer cloudSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "ROOMA1"
	eng.localPUUID = "p-me"
	eng.localGameName = "我本人"
	eng.mu.Unlock()

	// Step 1: Allow ChampSelect push via AutoRecordSolo=true -> starts in-flight HTTP to ROOMA1
	eng.SetAutoRecordSolo(true)
	eng.captureChampSelect(context.Background(), nil, map[string]any{
		"myTeam": []any{
			map[string]any{"cellId": 1, "puuid": "p-me", "gameName": "我本人", "championId": 1},
		},
	})
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight ChampSelect push to start")
	}

	// Step 2: Before ChampSelect push returns (cloudTelemetryActive is still FALSE!), flip to solo-suppressed
	// and receive LiveClient tick -> MUST cancel ChampSelect push AND retract Active:false on ROOMA1!
	eng.SetAutoRecordSolo(false)
	eng.crew.mu.Lock()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.mu.Unlock()
	eng.applyLiveClientData(context.Background(), &liveclient.AllGameData{
		ActivePlayer: liveclient.ActivePlayer{RiotID: "我本人#1", RiotIDGameName: "我本人", RiotIDTagLine: "1"},
		GameData:     liveclient.LiveGameData{GameMode: "KIWI", GameTime: 30, MapNumber: 12},
		AllPlayers: []liveclient.LivePlayer{
			{RiotID: "我本人#1", RiotIDGameName: "我本人", RiotIDTagLine: "1", Team: "ORDER", ChampionName: "阿狸"},
		},
	})
	close(releaseFirst)

	mu.Lock()
	sawRetract := false
	for _, pr := range pushes {
		if pr.room == "ROOMA1" && !pr.active {
			sawRetract = true
		}
	}
	mu.Unlock()
	if !sawRetract {
		t.Fatalf("flipping suppressed=true while ChampSelect push was in-flight MUST send Active:false retract, got pushes=%+v", pushes)
	}

	// Step 3: Room switch while ChampSelect push is in-flight to ROOMA2 -> MUST NOT poison ROOM_B!
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	var secondOnce sync.Once
	cloudSrv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/live-telemetry") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			room := ""
			if len(parts) >= 3 {
				room = parts[2]
			}
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Active && room == "ROOMA2" {
				secondOnce.Do(func() {
					close(secondStarted)
					select {
					case <-releaseSecond:
					case <-r.Context().Done():
					}
				})
			}
			mu.Lock()
			pushes = append(pushes, pushRec{room: room, active: p.Active})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer cloudSrv2.Close()

	eng.mu.Lock()
	eng.cfg.ServerURL = cloudSrv2.URL
	eng.cfg.RoomCode = "ROOMA2"
	eng.cloudTelemetryActive = false
	eng.lastChampSelectSig = ""
	eng.mu.Unlock()
	eng.SetAutoRecordSolo(true)
	eng.captureChampSelect(context.Background(), nil, map[string]any{
		"myTeam": []any{
			map[string]any{"cellId": 1, "puuid": "p-me", "gameName": "我本人", "championId": 2},
		},
	})
	select {
	case <-secondStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second in-flight ChampSelect push")
	}
	// Unbind ROOMA2 -> switch to ROOMB9 while ROOMA2 push is cancelled mid-flight!
	if err := eng.BindRoom(context.Background(), "", "", "", nil); err != nil {
		t.Fatalf("unbind failed: %v", err)
	}
	close(releaseSecond)
	// Wait for cancelled goroutine to finish releasing livePushMu
	eng.livePushMu.Lock()
	eng.livePushMu.Unlock()

	eng.mu.Lock()
	eng.cfg.ServerURL = cloudSrv2.URL
	eng.cfg.RoomCode = "ROOMB9"
	eng.cloudStatus = "connected"
	poisoned := eng.cloudTelemetryActive
	eng.mu.Unlock()
	if poisoned {
		t.Fatal("cancelled push to ROOMA2 MUST NOT poison cloudTelemetryActive after unbind")
	}
	eng.clearCloudLiveTelemetry(context.Background(), true)
	mu.Lock()
	for _, pr := range pushes {
		if pr.room == "ROOMB9" && !pr.active {
			mu.Unlock()
			t.Fatalf("ROOMB9 MUST NEVER receive Active:false from cancelled ROOMA2 push: %+v", pushes)
		}
	}
	mu.Unlock()
}

// Review Hardening #5: Custom 10p remake MUST NOT be falsely intercepted as a solo remake!
func TestV241_Review_Custom10pRemakeNotInterceptedAsSolo(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "p-me"
	eng.localGameName = "我本人"
	eng.mu.Unlock()
	eng.crew.mu.Lock()
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.mu.Unlock()

	players := make([]cloud.MatchIngestPlayer, 0, 10)
	for i := 0; i < 10; i++ {
		pu := fmt.Sprintf("p-%d", i)
		nm := fmt.Sprintf("内战玩家%d", i)
		if i == 0 {
			pu = "p-me"
			nm = "我本人"
		}
		side := "blue"
		if i >= 5 {
			side = "red"
		}
		players = append(players, cloud.MatchIngestPlayer{PUUID: pu, SummonerName: nm, Team10p: side})
	}
	eng.deliverMatchIngestFull(context.Background(), nil, cloud.MatchIngestPayload{
		GameID:       "G_CUST10_REMAKE",
		QueueName:    "自定义内战",
		MatchOutcome: "remake",
		Players:      players,
	}, false, time.Now().UnixMilli())
	if len(eng.Damage().Snapshot().History) != 1 || !eng.Damage().Snapshot().History[0].IsRemake {
		t.Fatalf("custom 10p remake MUST be accepted (not intercepted as solo), got history=%+v", eng.Damage().Snapshot().History)
	}
}

// Review Hardening #6: If applyLiveClientData is in-flight pushing Active:true and clearCloudLiveTelemetry
// runs concurrently (bumping liveTelemetrySeq and waiting on livePushMu), applyLiveClientData MUST still
// mark cloudTelemetryActive=true upon HTTP 200 so clearCloudLiveTelemetry sends Active:false!
func TestV241_Review_ApplyLiveClientInFlightThenClearStillSendsActiveFalse(t *testing.T) {
	var mu sync.Mutex
	var actives []bool
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/live-telemetry") {
			var p cloud.LiveTelemetryPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Active {
				once.Do(func() {
					close(started)
					<-release
				})
			}
			mu.Lock()
			actives = append(actives, p.Active)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer cloudSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.lcuStatus = lcu.StatusConnected
	eng.cloudStatus = "connected"
	eng.cfg.ServerURL = cloudSrv.URL
	eng.cfg.RoomCode = "ROOMLC"
	eng.cfg.AutoRecordSolo = true
	eng.localPUUID = "p-me"
	eng.localGameName = "我本人"
	eng.mu.Unlock()

	doneApply := make(chan struct{})
	go func() {
		defer close(doneApply)
		eng.applyLiveClientData(context.Background(), &liveclient.AllGameData{
			ActivePlayer: liveclient.ActivePlayer{RiotID: "我本人#1", RiotIDGameName: "我本人", RiotIDTagLine: "1"},
			GameData:     liveclient.LiveGameData{GameMode: "KIWI", GameTime: 60, MapNumber: 12},
			AllPlayers: []liveclient.LivePlayer{
				{RiotID: "我本人#1", RiotIDGameName: "我本人", RiotIDTagLine: "1", Team: "ORDER", ChampionName: "阿狸"},
			},
		})
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for applyLiveClientData HTTP push")
	}

	doneClear := make(chan struct{})
	go func() {
		defer close(doneClear)
		eng.clearCloudLiveTelemetry(context.Background(), true)
	}()
	// Wait briefly until clearCloudLiveTelemetry has incremented liveTelemetrySeq and queued behind livePushMu
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.RLock()
		seq := eng.liveTelemetrySeq
		eng.mu.RUnlock()
		if seq >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	<-doneApply
	<-doneClear

	mu.Lock()
	defer mu.Unlock()
	if len(actives) != 2 || !actives[0] || actives[1] {
		t.Fatalf("expected [true, false] sequence on concurrent applyLiveClientData + clearCloudLiveTelemetry, got %+v", actives)
	}
}
