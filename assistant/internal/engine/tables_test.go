package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func TestTableClusteringRealWorldAccountPattern(t *testing.T) {
	// Mirror the exact real-world pattern observed on live CN LCU account:
	// - #00, #01 (12-15 12:06, 12:31): 1-person custom Abort_TooFewPlayers (must NOT form a table or be labeled 自定义内战)
	// - #02..#10 (11-21 16:26~19:10): 9 consecutive 5-man matched Hextech ARAM (non-friends, 1.3-2.3m gaps)
	// - #11..#14 (11-21 07:15~08:21): 4 consecutive 5-man matched Hextech ARAM (non-friends, 2 shared + 2 different, 8h gap)
	// - #15..#17 (11-13 19:38~21:16): 3 Summoner's Rift custom (filtered out as non-ARAM)
	// - #18..#19 (11-13 15:08~15:43): 2 10-man Hextech ARAM custom (5.1m gap, identical 10p swapped sides)
	baseDay := time.Date(2026, 11, 21, 7, 15, 0, 0, time.Local)
	prevWeek := time.Date(2026, 11, 13, 15, 8, 0, 0, time.Local)
	today := time.Date(2026, 12, 15, 12, 6, 0, 0, time.Local)

	type gameSpec struct {
		gid       string
		queueID   int
		mode      string
		gameType  string
		eogRes    string
		start     time.Time
		durSec    int
		team100   []struct{ pu, nm string }
		team200   []struct{ pu, nm string }
	}

	me := struct{ pu, nm string }{"pu-me", "眼泪成诗"}
	p720 := struct{ pu, nm string }{"pu-720", "召唤师72050"}
	pLua := struct{ pu, nm string }{"pu-lua", "LUA"}
	pBurg := struct{ pu, nm string }{"pu-burg", "最喜欢汉堡了"}
	pAdore := struct{ pu, nm string }{"pu-adore", "adore"}
	pKiri := struct{ pu, nm string }{"pu-kiri", "Kirito"}
	pGrape := struct{ pu, nm string }{"pu-grape", "葡萄小果汁儿丶"}

	custBlue := []struct{ pu, nm string }{
		me, {"pu-c1", "迎着阳光盛大逃亡"}, {"pu-c2", "二十岁的金枪"}, {"pu-c3", "回到有她的夏季"}, {"pu-c4", "简单爱"},
	}
	custRed := []struct{ pu, nm string }{
		{"pu-e1", "百善孝为CM"}, {"pu-e2", "我才是奶龙"}, {"pu-e3", "词不达意"}, {"pu-e4", "老鼠神"}, {"pu-e5", "话不说穿"},
	}
	srBlue := []struct{ pu, nm string }{
		me, {"pu-sr1", "麦迪睡不醒"}, {"pu-sr2", "满怀发烧情"}, {"pu-sr3", "惊觉心一缩"}, {"pu-sr4", "Off"},
	}
	srRed := []struct{ pu, nm string }{
		{"pu-sre1", "对手1"}, {"pu-sre2", "对手2"}, {"pu-sre3", "对手3"}, {"pu-sre4", "对手4"}, {"pu-sre5", "对手5"},
	}

	var specs []gameSpec
	// #00, #01: aborted 1p custom
	specs = append(specs,
		gameSpec{gid: "11573125830", queueID: 3270, mode: "KIWI", gameType: "CUSTOM_GAME", eogRes: "Abort_TooFewPlayers", start: today.Add(25 * time.Minute), durSec: 434, team100: []struct{ pu, nm string }{me}},
		gameSpec{gid: "11573099696", queueID: 3270, mode: "KIWI", gameType: "CUSTOM_GAME", eogRes: "Abort_TooFewPlayers", start: today, durSec: 466, team100: []struct{ pu, nm string }{me}},
	)
	// #02..#10: 9 afternoon games (newest first in history list)
	aftStart := time.Date(2026, 11, 21, 16, 26, 0, 0, time.Local)
	for i := 8; i >= 0; i-- {
		st := aftStart.Add(time.Duration(i*18) * time.Minute)
		specs = append(specs, gameSpec{
			gid:      "AFT_" + string(rune('1'+i)),
			queueID:  2400,
			mode:     "KIWI",
			gameType: "MATCHED_GAME",
			eogRes:   "GameComplete",
			start:    st,
			durSec:   16 * 60,
			team100:  []struct{ pu, nm string }{me, p720, pLua, pBurg, pAdore},
			team200:  []struct{ pu, nm string }{{"e1", "r1"}, {"e2", "r2"}, {"e3", "r3"}, {"e4", "r4"}, {"e5", "r5"}},
		})
	}
	// #11..#14: 4 morning games (8h earlier!)
	for i := 3; i >= 0; i-- {
		st := baseDay.Add(time.Duration(i*17) * time.Minute)
		specs = append(specs, gameSpec{
			gid:      "MRN_" + string(rune('1'+i)),
			queueID:  2400,
			mode:     "KIWI",
			gameType: "MATCHED_GAME",
			eogRes:   "GameComplete",
			start:    st,
			durSec:   15 * 60,
			team100:  []struct{ pu, nm string }{me, p720, pLua, pKiri, pGrape},
			team200:  []struct{ pu, nm string }{{"m1", "mr1"}, {"m2", "mr2"}, {"m3", "mr3"}, {"m4", "mr4"}, {"m5", "mr5"}},
		})
	}
	// #15..#17: 3 SR custom games (non-ARAM)
	srStart := time.Date(2026, 11, 13, 19, 38, 0, 0, time.Local)
	for i := 2; i >= 0; i-- {
		specs = append(specs, gameSpec{
			gid:      "SR_" + string(rune('1'+i)),
			queueID:  3130,
			mode:     "CLASSIC",
			gameType: "CUSTOM_GAME",
			eogRes:   "GameComplete",
			start:    srStart.Add(time.Duration(i*35) * time.Minute),
			durSec:   25 * 60,
			team100:  srBlue,
			team200:  srRed,
		})
	}
	// #18..#19: 2 10-man Hextech custom games
	specs = append(specs,
		gameSpec{gid: "CUST_2", queueID: 3270, mode: "KIWI", gameType: "CUSTOM_GAME", eogRes: "GameComplete", start: prevWeek.Add(20 * time.Minute), durSec: 906, team100: custRed, team200: custBlue},
		gameSpec{gid: "CUST_1", queueID: 3270, mode: "KIWI", gameType: "CUSTOM_GAME", eogRes: "GameComplete", start: prevWeek, durSec: 908, team100: custBlue, team200: custRed},
	)

	specByGID := make(map[string]gameSpec, len(specs))
	rawGames := make([]any, 0, len(specs))
	for _, s := range specs {
		specByGID[s.gid] = s
		rawGames = append(rawGames, map[string]any{
			"gameId":           s.gid,
			"queueId":          s.queueID,
			"gameMode":         s.mode,
			"gameType":         s.gameType,
			"endOfGameResult":  s.eogRes,
			"gameCreation":     s.start.UnixMilli(),
			"gameCreationDate": s.start.UTC().Format(time.RFC3339),
			"gameDuration":     s.durSec,
			"participants": []any{
				map[string]any{"championId": 126, "stats": map[string]any{"kills": 10, "deaths": 4, "assists": 12, "win": true, "totalDamageDealtToChampions": 45000}},
			},
		})
	}

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/lol-chat/v1/friends":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"puuid": "pu-sr2", "gameName": "满怀发烧情"},
			})
		case r.URL.Path == "/lol-match-history/v1/products/lol/current-summoner/matches":
			_ = json.NewEncoder(w).Encode(map[string]any{"games": map[string]any{"games": rawGames}})
		case strings.HasPrefix(r.URL.Path, "/lol-match-history/v1/games/"):
			gid := strings.TrimPrefix(r.URL.Path, "/lol-match-history/v1/games/")
			s, ok := specByGID[gid]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			idents := make([]any, 0, len(s.team100)+len(s.team200))
			parts := make([]any, 0, len(s.team100)+len(s.team200))
			pid := 1
			for _, pl := range s.team100 {
				idents = append(idents, map[string]any{"participantId": pid, "player": map[string]any{"puuid": pl.pu, "gameName": pl.nm}})
				parts = append(parts, map[string]any{"participantId": pid, "teamId": 100, "championId": 100 + pid, "stats": map[string]any{"totalDamageDealtToChampions": 30000 + pid*1000, "win": true}})
				pid++
			}
			for _, pl := range s.team200 {
				idents = append(idents, map[string]any{"participantId": pid, "player": map[string]any{"puuid": pl.pu, "gameName": pl.nm}})
				parts = append(parts, map[string]any{"participantId": pid, "teamId": 200, "championId": 100 + pid, "stats": map[string]any{"totalDamageDealtToChampions": 25000 + pid*1000, "win": false}})
				pid++
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"gameId":                s.gid,
				"queueId":               s.queueID,
				"gameMode":              s.mode,
				"gameType":              s.gameType,
				"endOfGameResult":       s.eogRes,
				"gameCreation":          s.start.UnixMilli(),
				"gameDuration":          s.durSec,
				"participantIdentities": idents,
				"participants":          parts,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = me.pu
	eng.localGameName = me.nm
	eng.lcuStatus = lcu.StatusConnected
	eng.lcuClient = lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 3*time.Second)
	eng.mu.Unlock()

	res, err := eng.ListRecentMatches(context.Background())
	if err != nil {
		t.Fatalf("ListRecentMatches failed: %v", err)
	}
	if res.SkippedOtherCount != 3 || !strings.Contains(res.SkippedSummary, "召唤师峡谷") {
		t.Fatalf("expected 3 skipped SR custom games, got count=%d summary=%q", res.SkippedOtherCount, res.SkippedSummary)
	}
	if res.ConfirmedTableCount != 3 || len(res.Tables) != 3 {
		t.Fatalf("expected exactly 3 confirmed tables, got confirmed=%d len=%d tables=%+v", res.ConfirmedTableCount, len(res.Tables), res.Tables)
	}
	if len(res.AbortedMatches) != 2 || len(res.SoloMatches) != 0 {
		t.Fatalf("expected 2 aborted 1p custom matches and 0 pure solo matches, got aborted=%v solo=%v", res.AbortedMatches, res.SoloMatches)
	}
	// Table #1: afternoon 9 games (newest)
	t1 := res.Tables[0]
	if t1.TableNumber != 1 || t1.GameCount != 9 || t1.CrewSize != 5 || t1.Kind != "crew" {
		t.Fatalf("table #1 mismatch: %+v", t1)
	}
	if len(t1.GameIDs) != 9 || t1.GameIDs[0] != "AFT_1" || t1.GameIDs[8] != "AFT_9" {
		t.Fatalf("table #1 GameIDs must be chronological oldest->newest, got %v", t1.GameIDs)
	}
	if !strings.Contains(t1.SplitReason, "小时") || !strings.Contains(t1.SplitReason, "更换了 2 位队友") {
		t.Fatalf("expected table #1 split reason to mention hours gap and 2 swapped teammates, got %q", t1.SplitReason)
	}
	// Table #2: morning 4 games
	t2 := res.Tables[1]
	if t2.TableNumber != 2 || t2.GameCount != 4 || t2.CrewSize != 5 || t2.Kind != "crew" {
		t.Fatalf("table #2 mismatch: %+v", t2)
	}
	if len(t2.GameIDs) != 4 || t2.GameIDs[0] != "MRN_1" || t2.GameIDs[3] != "MRN_4" {
		t.Fatalf("table #2 GameIDs must be chronological oldest->newest, got %v", t2.GameIDs)
	}
	// Table #3: 10p custom 2 games
	t3 := res.Tables[2]
	if t3.TableNumber != 3 || t3.GameCount != 2 || t3.CrewSize != 10 || t3.Kind != "custom" || t3.SuggestedMode != string(damage.ModeCustom10) {
		t.Fatalf("table #3 mismatch: %+v", t3)
	}
	// Verify aborted 1p custom rows are NOT labeled "自定义内战"
	for _, m := range res.Matches {
		if m.GameID == "11573125830" || m.GameID == "11573099696" {
			if !m.AbortedSolo || strings.Contains(m.CrewLabel, "自定义内战") {
				t.Fatalf("aborted 1p custom room must be flagged AbortedSolo and never labeled 自定义内战, got %+v", m)
			}
		}
	}

	// Verify PullLatestMatch skips the two 1p aborted custom rooms and grabs AFT_9!
	pulled, err := eng.PullLatestMatch(context.Background())
	if err != nil {
		t.Fatalf("PullLatestMatch failed: %v", err)
	}
	if pulled.GameID != "AFT_9" {
		t.Fatalf("PullLatestMatch must skip 1p Abort_TooFewPlayers custom rooms and pull AFT_9, got %s", pulled.GameID)
	}
}

func TestTableClusteringEdgeCasesSubsDriftRemarksAndSolo(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 20, 0, 0, 0, time.Local).UnixMilli()
	minMs := int64(60 * 1000)
	mk := func(gid string, offsetMin int64, durMin int, kind CrewVerdictKind, custom, remake bool, mates ...string) tableCandidate {
		members := make([]tableMember, 0, len(mates))
		for _, nm := range mates {
			members = append(members, tableMember{PUUID: "pu-" + nm, DisplayName: nm, PersonKey: "puuid:pu-" + nm})
		}
		return tableCandidate{
			GameID:      gid,
			QueueName:   "海克斯大乱斗",
			CreatedAtMs: t0 + offsetMin*minMs,
			DurationSec: durMin * 60,
			IsCustom:    custom,
			IsRemake:    remake,
			HumanCount:  1 + len(mates),
			Eval:        CrewEvaluation{Kind: kind, Source: "L4_coplay", CrewSize: 1 + len(mates)},
			CrewMembers: members,
		}
	}

	// 1. Mid-table 1-person sub (5p A,B,C,D -> 3m later A,B,C,E, Jaccard=3/5=0.60) + 4p drop (A,B,C, Jaccard=3/4=0.75) + multiplayer remake -> ALL 1 table!
	cands1 := []tableCandidate{
		mk("G1", 0, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "D"),
		mk("G2", 18, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "E"),
		mk("G3", 36, 4, CrewVerdictConfirmed, false, true, "A", "B", "C", "E"),
		mk("G4", 43, 16, CrewVerdictConfirmed, false, false, "A", "B", "C"),
	}
	tables, confirmed, solo, aborted, _ := clusterRecentMatchesIntoTables(cands1)
	if confirmed != 1 || len(tables) != 1 || tables[0].GameCount != 3 || tables[0].RemakeCount != 1 {
		t.Fatalf("expected 1 table (3 valid + 1 remake) for 1-sub + 4p continuation, got confirmed=%d tables=%+v", confirmed, tables)
	}
	if len(solo) != 0 || len(aborted) != 0 {
		t.Fatalf("unexpected solo=%v aborted=%v", solo, aborted)
	}

	// 2. Rapid 5m room hop with 0 overlap -> MUST split into 2 tables!
	cands2 := []tableCandidate{
		mk("H1", 0, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "D"),
		mk("H2", 20, 15, CrewVerdictConfirmed, false, false, "X", "Y", "Z", "W"),
	}
	tables2, confirmed2, _, _, _ := clusterRecentMatchesIntoTables(cands2)
	if confirmed2 != 2 || len(tables2) != 2 || !strings.Contains(tables2[0].SplitReason, "0 人重合") {
		t.Fatalf("zero-overlap rapid room hop must split into 2 tables, got %+v", tables2)
	}

	// 3. Same 5-man crew separated by 2.5 hours (150m gap) -> MUST split into 2 tables!
	cands3 := []tableCandidate{
		mk("T1", 0, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "D"),
		mk("T2", 165, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "D"),
	}
	tables3, confirmed3, _, _, _ := clusterRecentMatchesIntoTables(cands3)
	if confirmed3 != 2 || len(tables3) != 2 || !strings.Contains(tables3[0].SplitReason, "2 小时") {
		t.Fatalf("same crew separated by >=2h must split into 2 tables, got %+v", tables3)
	}

	// 4. Ship-of-Theseus gradual replacement across 4 games -> anchor guard MUST split!
	cands4 := []tableCandidate{
		mk("D1", 0, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "D"),
		mk("D2", 18, 15, CrewVerdictConfirmed, false, false, "A", "B", "C", "E"),
		mk("D3", 36, 15, CrewVerdictConfirmed, false, false, "A", "B", "E", "F"),
		mk("D4", 54, 15, CrewVerdictConfirmed, false, false, "A", "E", "F", "G"),
	}
	tables4, confirmed4, _, _, _ := clusterRecentMatchesIntoTables(cands4)
	if confirmed4 < 2 || len(tables4) < 2 {
		t.Fatalf("gradual Ship-of-Theseus drift must split via anchor guard, got %+v", tables4)
	}

	// 5. Pure solo + suspected duo (suspected must NOT inflate confirmedCount!)
	cands5 := []tableCandidate{
		{GameID: "S1", CreatedAtMs: t0, DurationSec: 900, HumanCount: 5, Eval: CrewEvaluation{Kind: CrewVerdictSolo, Source: "solo", CrewSize: 1}},
		mk("U1", 30, 15, CrewVerdictSuspected, false, false, "疑似路人"),
		mk("U2", 48, 15, CrewVerdictSuspected, false, false, "疑似路人"),
	}
	tables5, confirmed5, solo5, _, _ := clusterRecentMatchesIntoTables(cands5)
	if confirmed5 != 0 || len(tables5) != 1 || tables5[0].Kind != "suspected" || len(solo5) != 1 {
		t.Fatalf("expected 0 confirmed tables, 1 suspected table, 1 solo match; got confirmed=%d tables=%+v solo=%v", confirmed5, tables5, solo5)
	}

	// 6. Remark-merged smurf account switch mid-table: same PersonKey ("name:老王") -> 100% overlap, stays 1 table!
	cands6 := []tableCandidate{
		{
			GameID: "R1", QueueName: "海克斯大乱斗", CreatedAtMs: t0, DurationSec: 900, HumanCount: 3,
			Eval: CrewEvaluation{Kind: CrewVerdictConfirmed, Source: "L3_friends", CrewSize: 3},
			CrewMembers: []tableMember{
				{PUUID: "pu-wang-main", DisplayName: "老王", PersonKey: "name:老王"},
				{PUUID: "pu-li", DisplayName: "小李", PersonKey: "puuid:pu-li"},
			},
		},
		{
			GameID: "R2", QueueName: "海克斯大乱斗", CreatedAtMs: t0 + 18*minMs, DurationSec: 900, HumanCount: 3,
			Eval: CrewEvaluation{Kind: CrewVerdictConfirmed, Source: "L3_friends", CrewSize: 3},
			CrewMembers: []tableMember{
				{PUUID: "pu-wang-smurf", DisplayName: "老王", PersonKey: "name:老王"},
				{PUUID: "pu-li", DisplayName: "小李", PersonKey: "puuid:pu-li"},
			},
		},
	}
	tables6, confirmed6, _, _, _ := clusterRecentMatchesIntoTables(cands6)
	if confirmed6 != 1 || len(tables6) != 1 || len(tables6[0].SubCrew) != 0 {
		t.Fatalf("remark-merged smurf account switch must stay in 1 table with 0 subs, got %+v", tables6)
	}
}

func TestImportTableChronologicalAndArchiveCurrentFirst(t *testing.T) {
	mrn := time.Date(2026, 11, 21, 7, 15, 0, 0, time.Local)
	aft := time.Date(2026, 11, 21, 16, 26, 0, 0, time.Local)

	games := map[string]map[string]any{
		"11490434876": {
			"gameId": 11490434876, "queueId": 2400, "gameMode": "KIWI", "gameType": "MATCHED_GAME", "gameCreation": mrn.UnixMilli(), "gameDuration": 900,
			"participantIdentities": []any{
				map[string]any{"participantId": 1, "player": map[string]any{"puuid": "pu-me", "gameName": "眼泪成诗"}},
				map[string]any{"participantId": 2, "player": map[string]any{"puuid": "pu-720", "gameName": "召唤师72050"}},
				map[string]any{"participantId": 3, "player": map[string]any{"puuid": "pu-kiri", "gameName": "Kirito"}},
			},
			"participants": []any{
				map[string]any{"participantId": 1, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 40000, "win": true}},
				map[string]any{"participantId": 2, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 30000, "win": true}},
				map[string]any{"participantId": 3, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 10000, "win": true}},
			},
		},
		"11491467000": {
			"gameId": 11491467000, "queueId": 2400, "gameMode": "KIWI", "gameType": "MATCHED_GAME", "gameCreation": aft.UnixMilli(), "gameDuration": 900,
			"participantIdentities": []any{
				map[string]any{"participantId": 1, "player": map[string]any{"puuid": "pu-me", "gameName": "眼泪成诗"}},
				map[string]any{"participantId": 2, "player": map[string]any{"puuid": "pu-720", "gameName": "召唤师72050"}},
				map[string]any{"participantId": 3, "player": map[string]any{"puuid": "pu-burg", "gameName": "最喜欢汉堡了"}},
			},
			"participants": []any{
				map[string]any{"participantId": 1, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 20000, "win": true}},
				map[string]any{"participantId": 2, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 35000, "win": true}},
				map[string]any{"participantId": 3, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 50000, "win": true}},
			},
		},
		"11491492749": {
			"gameId": 11491492749, "queueId": 2400, "gameMode": "KIWI", "gameType": "MATCHED_GAME", "gameCreation": aft.Add(18 * time.Minute).UnixMilli(), "gameDuration": 960,
			"participantIdentities": []any{
				map[string]any{"participantId": 1, "player": map[string]any{"puuid": "pu-me", "gameName": "眼泪成诗"}},
				map[string]any{"participantId": 2, "player": map[string]any{"puuid": "pu-720", "gameName": "召唤师72050"}},
				map[string]any{"participantId": 3, "player": map[string]any{"puuid": "pu-burg", "gameName": "最喜欢汉堡了"}},
			},
			"participants": []any{
				map[string]any{"participantId": 1, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 45000, "win": true}},
				map[string]any{"participantId": 2, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 12000, "win": true}},
				map[string]any{"participantId": 3, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 38000, "win": true}},
			},
		},
	}

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-chat/v1/friends" {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"puuid": "pu-720", "gameName": "召唤师72050"},
				{"puuid": "pu-kiri", "gameName": "Kirito"},
				{"puuid": "pu-burg", "gameName": "最喜欢汉堡了"},
			})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/lol-match-history/v1/games/") {
			gid := strings.TrimPrefix(r.URL.Path, "/lol-match-history/v1/games/")
			if g, ok := games[gid]; ok {
				_ = json.NewEncoder(w).Encode(g)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "pu-me"
	eng.localGameName = "眼泪成诗"
	eng.lcuStatus = lcu.StatusConnected
	eng.lcuClient = lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 3*time.Second)
	eng.mu.Unlock()

	// Import morning table 11490434876
	res1, err := eng.ImportTable(context.Background(), []string{"11490434876"}, false, damage.ModeSolo)
	if err != nil || res1.ImportedCount != 1 {
		t.Fatalf("import morning table failed: res=%+v err=%v", res1, err)
	}

	// Import afternoon table 11491467000->11491492749 with archiveCurrentFirst=true (same gaming date 2026-11-21!)
	res2, err := eng.ImportTable(context.Background(), []string{"11491467000", "11491492749"}, true, damage.ModeSolo)
	if err != nil || res2.ImportedCount != 2 {
		t.Fatalf("import afternoon table failed: res=%+v err=%v", res2, err)
	}
	if len(res2.Damage.History) != 2 || res2.Damage.History[0].GameID != "11491467000" || res2.Damage.History[1].GameID != "11491492749" {
		t.Fatalf("expected 11491467000 then 11491492749 chronologically, got %+v", res2.Damage.History)
	}
	// Archive afternoon table too -> MUST be 2 separate tables on 2026-11-21!
	if err := eng.Damage().ResetTonight(); err != nil {
		t.Fatal(err)
	}
	av, err := eng.Damage().ArchiveView()
	if err != nil || len(av.Nights) != 2 {
		t.Fatalf("expected 2 separate archived tables on 2026-11-21, got err=%v nights=%+v", err, av.Nights)
	}
	// Re-importing 11490434876 must skip as archived
	res3, err := eng.ImportTable(context.Background(), []string{"11490434876"}, false, "")
	if err != nil || res3.SkippedArchived != 1 || res3.ImportedCount != 0 {
		t.Fatalf("re-importing archived game 11490434876 must skip cleanly, got res=%+v err=%v", res3, err)
	}

	// Guard against 1-person custom mislabel in evaluateMatchCrew directly
	ev1p := eng.evaluateMatchCrew(context.Background(), nil, "SOLO_CUST", mrn.UnixMilli(), true, []cloud.MatchIngestPlayer{
		{PUUID: "pu-me", SummonerName: "眼泪成诗"},
	}, false)
	if ev1p.Kind != CrewVerdictSolo || ev1p.Source != "L1_custom_solo" {
		t.Fatalf("1p custom game must return CrewVerdictSolo/L1_custom_solo, got %+v", ev1p)
	}
}

func TestImportTableDoesNotCorruptLiveTab0ModeOrRoster(t *testing.T) {
	prevWeek := time.Date(2026, 11, 13, 15, 8, 0, 0, time.Local)
	custGame := map[string]any{
		"gameId": 11464308613, "queueId": 3270, "gameMode": "KIWI", "gameType": "CUSTOM_GAME",
		"gameCreation": prevWeek.UnixMilli(), "gameDuration": 908,
		"participantIdentities": []any{
			map[string]any{"participantId": 1, "player": map[string]any{"puuid": "pu-me", "gameName": "眼泪成诗"}},
			map[string]any{"participantId": 2, "player": map[string]any{"puuid": "pu-b2", "gameName": "蓝2"}},
			map[string]any{"participantId": 3, "player": map[string]any{"puuid": "pu-b3", "gameName": "蓝3"}},
			map[string]any{"participantId": 4, "player": map[string]any{"puuid": "pu-b4", "gameName": "蓝4"}},
			map[string]any{"participantId": 5, "player": map[string]any{"puuid": "pu-b5", "gameName": "蓝5"}},
			map[string]any{"participantId": 6, "player": map[string]any{"puuid": "pu-r1", "gameName": "红1"}},
			map[string]any{"participantId": 7, "player": map[string]any{"puuid": "pu-r2", "gameName": "红2"}},
			map[string]any{"participantId": 8, "player": map[string]any{"puuid": "pu-r3", "gameName": "红3"}},
			map[string]any{"participantId": 9, "player": map[string]any{"puuid": "pu-r4", "gameName": "红4"}},
			map[string]any{"participantId": 10, "player": map[string]any{"puuid": "pu-r5", "gameName": "红5"}},
		},
		"participants": []any{
			map[string]any{"participantId": 1, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 40000, "win": true}},
			map[string]any{"participantId": 2, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 30000, "win": true}},
			map[string]any{"participantId": 3, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 25000, "win": true}},
			map[string]any{"participantId": 4, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 20000, "win": true}},
			map[string]any{"participantId": 5, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 15000, "win": true}},
			map[string]any{"participantId": 6, "teamId": 200, "stats": map[string]any{"totalDamageDealtToChampions": 35000, "win": false}},
			map[string]any{"participantId": 7, "teamId": 200, "stats": map[string]any{"totalDamageDealtToChampions": 28000, "win": false}},
			map[string]any{"participantId": 8, "teamId": 200, "stats": map[string]any{"totalDamageDealtToChampions": 24000, "win": false}},
			map[string]any{"participantId": 9, "teamId": 200, "stats": map[string]any{"totalDamageDealtToChampions": 22000, "win": false}},
			map[string]any{"participantId": 10, "teamId": 200, "stats": map[string]any{"totalDamageDealtToChampions": 18000, "win": false}},
		},
	}

	lcuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-chat/v1/friends":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case "/lol-match-history/v1/games/11464308613":
			_ = json.NewEncoder(w).Encode(custGame)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "pu-me"
	eng.localGameName = "眼泪成诗"
	eng.lcuStatus = lcu.StatusConnected
	eng.lcuClient = lcu.NewClientWithBaseURL(lcuSrv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 3*time.Second)
	eng.mu.Unlock()

	// Tab 0 starts with 5 players in Mode221 and locked groups
	if err := eng.Damage().ShuffleGroups(); err != nil {
		t.Fatal(err)
	}
	before := eng.Damage().Snapshot()
	if before.Mode != damage.Mode221 || !before.GroupsLocked || len(before.Players) != 5 {
		t.Fatalf("unexpected initial Tab 0 state: mode=%s locked=%v players=%d", before.Mode, before.GroupsLocked, len(before.Players))
	}

	// Import 10-player custom table: MUST settle round in custom10 WITHOUT mutating live Tab 0 mode, lock, or 5p roster!
	res, err := eng.ImportTable(context.Background(), []string{"11464308613"}, false, damage.ModeCustom10)
	if err != nil || res.ImportedCount != 1 {
		t.Fatalf("ImportTable failed: res=%+v err=%v", res, err)
	}
	if res.Mode != damage.ModeCustom10 || res.Damage.ActiveRound == nil || res.Damage.ActiveRound.Mode != damage.ModeCustom10 {
		t.Fatalf("expected imported round settled in custom10, got res.Mode=%s round=%+v", res.Mode, res.Damage.ActiveRound)
	}
	after := eng.Damage().Snapshot()
	if after.Mode != damage.Mode221 || !after.GroupsLocked || len(after.Players) != 5 {
		t.Fatalf("ImportTable must NOT mutate Tab 0 mode/lock/roster! got mode=%s locked=%v players=%d", after.Mode, after.GroupsLocked, len(after.Players))
	}

	// Re-importing the already-imported game with archiveCurrentFirst=true must be a safe no-op (not archive the open table!)
	resNoop, err := eng.ImportTable(context.Background(), []string{"11464308613"}, true, damage.ModeCustom10)
	if err != nil || resNoop.ImportedCount != 0 || resNoop.SkippedImported != 1 {
		t.Fatalf("expected safe no-op skip on already-imported table, got res=%+v err=%v", resNoop, err)
	}
	if len(eng.Damage().Snapshot().History) != 1 {
		t.Fatalf("no-op re-import must NOT archive/clear the current table")
	}
}

func TestDuplicateNameStrangerBlockedAcrossL1L2L3AndTableMembers(t *testing.T) {
	eng := New(Options{ConfigDir: t.TempDir()})
	eng.mu.Lock()
	eng.localPUUID = "pu-me"
	eng.localGameName = "眼泪成诗"
	eng.mu.Unlock()

	// 1. L3a official friends: friend has pu-friend-asam; random stranger shares exact name 我就要恰阿萨姆 with pu-stranger-asam
	eng.crew.mu.Lock()
	eng.crew.initLocked()
	eng.crew.friendsByPUUID["pu-friend-asam"] = lcu.FriendInfo{PUUID: "pu-friend-asam", GameName: "我就要恰阿萨姆"}
	eng.crew.friendsByNormName["我就要恰阿萨姆"] = lcu.FriendInfo{PUUID: "pu-friend-asam", GameName: "我就要恰阿萨姆"}
	eng.crew.friendsFetchedAt = time.Now()
	eng.crew.mu.Unlock()

	// Pure solo game matching the duplicate-name stranger -> MUST return CrewVerdictSolo!
	evSolo := eng.evaluateMatchCrew(context.Background(), nil, "G_SOLO_DUP", time.Now().UnixMilli(), false, []cloud.MatchIngestPlayer{
		{PUUID: "pu-me", SummonerName: "眼泪成诗#45213"},
		{PUUID: "pu-stranger-asam", SummonerName: "我就要恰阿萨姆#22222"},
	}, false)
	if evSolo.Kind != CrewVerdictSolo {
		t.Fatalf("duplicate-name stranger with different PUUID must NOT match friend list, got %+v", evSolo)
	}

	// Match with BOTH real friend AND duplicate-name stranger -> extractEvalTableMembers must include ONLY pu-friend-asam!
	evBoth := eng.evaluateMatchCrew(context.Background(), nil, "G_BOTH_DUP", time.Now().UnixMilli(), false, []cloud.MatchIngestPlayer{
		{PUUID: "pu-me", SummonerName: "眼泪成诗#45213"},
		{PUUID: "pu-friend-asam", SummonerName: "我就要恰阿萨姆#11111"},
		{PUUID: "pu-stranger-asam", SummonerName: "我就要恰阿萨姆#22222"},
	}, false)
	if evBoth.Kind != CrewVerdictConfirmed || evBoth.CrewSize != 2 || evBoth.CrewPUUIDs["pu-stranger-asam"] {
		t.Fatalf("expected CrewSize=2 without stranger PUUID, got %+v", evBoth)
	}
	rec := &lcu.MatchCoplayRecord{
		GameID: "G_BOTH_DUP",
		CoPlayers: []lcu.CoplayMember{
			{PUUID: "pu-friend-asam", DisplayName: "我就要恰阿萨姆", NormName: "我就要恰阿萨姆"},
			{PUUID: "pu-stranger-asam", DisplayName: "我就要恰阿萨姆", NormName: "我就要恰阿萨姆"},
		},
	}
	members := eng.extractEvalTableMembers(evBoth, rec)
	if len(members) != 1 || members[0].PUUID != "pu-friend-asam" {
		t.Fatalf("extractEvalTableMembers must exclude duplicate-name stranger, got %+v", members)
	}

	// 2. L1 lobby handoff: friend in lobby, duplicate-name stranger matched on team -> CrewSize must be 2 (not 3!)
	eng.noteLobbyHandoff(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", GameName: "眼泪成诗", DisplayName: "眼泪成诗"},
			{PUUID: "pu-friend-asam", GameName: "我就要恰阿萨姆", DisplayName: "我就要恰阿萨姆"},
		},
	})
	eng.latchLobbyForMatch(true)
	eng.bindHandoffGameID("G_L1_DUP")
	evL1 := eng.evaluateMatchCrew(context.Background(), nil, "G_L1_DUP", time.Now().UnixMilli(), false, []cloud.MatchIngestPlayer{
		{PUUID: "pu-me", SummonerName: "眼泪成诗#45213"},
		{PUUID: "pu-friend-asam", SummonerName: "我就要恰阿萨姆#11111"},
		{PUUID: "pu-stranger-asam", SummonerName: "我就要恰阿萨姆#22222"},
	}, true)
	if evL1.Source != "L1_lobby" || evL1.CrewSize != 2 || evL1.CrewPUUIDs["pu-stranger-asam"] {
		t.Fatalf("L1 lobby match must exclude duplicate-name stranger, got %+v", evL1)
	}

	// 3. L3b knownCrew acquaintance book: known friend pu-friend-asam must NOT match stranger pu-stranger-asam by name
	eng.Damage().AddKnownCrew("pu-friend-asam", "我就要恰阿萨姆", "lobby")
	if isAcq, _ := eng.Damage().IsLocalAcquaintance("pu-stranger-asam", "我就要恰阿萨姆"); isAcq {
		t.Fatalf("IsLocalAcquaintance must NOT match duplicate-name stranger with different PUUID")
	}
}

func TestRemakeOnlySessionAndSuspectedTableNumbering(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 20, 0, 0, 0, time.Local).UnixMilli()
	minMs := int64(60 * 1000)

	// Older confirmed table (2 games) + newer remake-only session (1 remake) + newest suspected duo (2 games)
	cands := []tableCandidate{
		{
			GameID: "CONF_1", QueueName: "海克斯大乱斗", CreatedAtMs: t0, DurationSec: 900, HumanCount: 5,
			Eval:        CrewEvaluation{Kind: CrewVerdictConfirmed, Source: "L4_coplay", CrewSize: 5},
			CrewMembers: []tableMember{{PUUID: "p1", DisplayName: "A", PersonKey: "puuid:p1"}, {PUUID: "p2", DisplayName: "B", PersonKey: "puuid:p2"}},
		},
		{
			GameID: "CONF_2", QueueName: "海克斯大乱斗", CreatedAtMs: t0 + 18*minMs, DurationSec: 900, HumanCount: 5,
			Eval:        CrewEvaluation{Kind: CrewVerdictConfirmed, Source: "L4_coplay", CrewSize: 5},
			CrewMembers: []tableMember{{PUUID: "p1", DisplayName: "A", PersonKey: "puuid:p1"}, {PUUID: "p2", DisplayName: "B", PersonKey: "puuid:p2"}},
		},
		{
			GameID: "REMAKE_ONLY", QueueName: "海克斯大乱斗", CreatedAtMs: t0 + 240*minMs, DurationSec: 180, HumanCount: 5, IsRemake: true,
			Eval:        CrewEvaluation{Kind: CrewVerdictConfirmed, Source: "L4_coplay", CrewSize: 5},
			CrewMembers: []tableMember{{PUUID: "p1", DisplayName: "A", PersonKey: "puuid:p1"}, {PUUID: "p2", DisplayName: "B", PersonKey: "puuid:p2"}},
		},
		{
			GameID: "SUS_1", QueueName: "海克斯大乱斗", CreatedAtMs: t0 + 480*minMs, DurationSec: 900, HumanCount: 2,
			Eval:        CrewEvaluation{Kind: CrewVerdictSuspected, Source: "L4_suspected", CrewSize: 2},
			CrewMembers: []tableMember{{PUUID: "p9", DisplayName: "疑似", PersonKey: "puuid:p9"}},
		},
		{
			GameID: "SUS_2", QueueName: "海克斯大乱斗", CreatedAtMs: t0 + 498*minMs, DurationSec: 900, HumanCount: 2,
			Eval:        CrewEvaluation{Kind: CrewVerdictSuspected, Source: "L4_suspected", CrewSize: 2},
			CrewMembers: []tableMember{{PUUID: "p9", DisplayName: "疑似", PersonKey: "puuid:p9"}},
		},
	}

	tables, confirmed, _, aborted, _ := clusterRecentMatchesIntoTables(cands)
	if confirmed != 1 {
		t.Fatalf("expected exactly 1 confirmed table (excluding remake-only and suspected), got %d", confirmed)
	}
	if len(aborted) != 1 || aborted[0] != "REMAKE_ONLY" {
		t.Fatalf("expected REMAKE_ONLY routed into abortedIDs, got %v", aborted)
	}
	if len(tables) != 2 {
		t.Fatalf("expected 2 cards (1 suspected + 1 confirmed), got %+v", tables)
	}
	if tables[0].Kind != "suspected" || tables[0].TableNumber != 0 {
		t.Fatalf("suspected card must have TableNumber=0, got %+v", tables[0])
	}
	if tables[1].Kind != "crew" || tables[1].TableNumber != 1 {
		t.Fatalf("confirmed table must be numbered Table #1 even when suspected card is newer, got %+v", tables[1])
	}
}

func TestCustomGameAIBotWithEmptyPUUIDIgnoredInNormalizeMatchDetail(t *testing.T) {
	detail := map[string]any{
		"gameId": 9999001, "queueId": 3270, "gameMode": "KIWI", "gameType": "CUSTOM_GAME",
		"endOfGameResult": "Abort_TooFewPlayers", "gameDuration": 240,
		"participantIdentities": []any{
			map[string]any{"participantId": 1, "player": map[string]any{"puuid": "pu-me", "summonerId": 1001, "gameName": "眼泪成诗"}},
			map[string]any{"participantId": 2, "player": map[string]any{"puuid": lcu.EmptyPUUID, "summonerId": 0, "summonerName": "Garen Bot"}},
		},
		"participants": []any{
			map[string]any{"participantId": 1, "teamId": 100, "stats": map[string]any{"totalDamageDealtToChampions": 1000}},
			map[string]any{"participantId": 2, "teamId": 200, "stats": map[string]any{"totalDamageDealtToChampions": 500}},
		},
	}
	p := lcu.NormalizeMatchDetail(detail, "pu-me", 1001, nil, nil, true)
	if len(p.Players) != 1 || p.Players[0].PUUID != "pu-me" || p.MatchOutcome != "remake" {
		t.Fatalf("custom-game AI bot with EmptyPUUID+sid=0 must be ignored, got %+v", p)
	}
}
