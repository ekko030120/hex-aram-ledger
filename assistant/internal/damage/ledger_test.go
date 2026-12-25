package damage

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

// netByName sums one game's ledger lines per display name (+ gets, - gives).
func netByName(lines []LedgerLine) map[string]int {
	net := map[string]int{}
	for _, ln := range lines {
		net[ln.FromName] -= ln.Amount
		net[ln.ToName] += ln.Amount
	}
	return net
}

func settleByName(t *testing.T, eng *Engine, dmg map[string]int) *RoundResult {
	t.Helper()
	in := ManualSettleInput{}
	for name, d := range dmg {
		in.Players = append(in.Players, ManualSettlePlayer{Name: name, RawDamage: d})
	}
	rr, err := eng.SettleManual(in)
	if err != nil {
		t.Fatal(err)
	}
	return rr
}

func rosterEngine(t *testing.T, names ...string) *Engine {
	t.Helper()
	eng := NewEngine(filepath.Join(t.TempDir(), "session.json"))
	if err := eng.SetManualRoster(names, 0); err != nil {
		t.Fatal(err)
	}
	return eng
}

func wantNet(t *testing.T, what string, got map[string]int, want map[string]int) {
	t.Helper()
	for name, v := range want {
		if got[name] != v {
			t.Fatalf("%s: %s expected %d, got %d (all: %v)", what, name, v, got[name], got)
		}
	}
	sum := 0
	for _, v := range got {
		sum += v
	}
	if sum != 0 {
		t.Fatalf("%s: a game's ledger must add up to zero, got %v", what, got)
	}
}

// 抓1: with 4 friends (212 picked, not enough people) the lowest gives each of the other three one 主盘.
func TestLedgerEachForThemselvesLowestGivesEveryoneOne(t *testing.T) {
	eng := rosterEngine(t, "甲", "乙", "丙", "丁")
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	rr := settleByName(t, eng, map[string]int{"甲": 40000, "乙": 30000, "丙": 20000, "丁": 10000})
	if rr.Mode != ModeSolo || rr.PickedMode != Mode221 {
		t.Fatalf("expected 4 people to play 各自为战, got mode=%s picked=%s", rr.Mode, rr.PickedMode)
	}
	wantNet(t, "抓1", netByName(rr.Ledger), map[string]int{"甲": 100, "乙": 100, "丙": 100, "丁": -300})
	if !strings.Contains(rr.ReportText, "【本局算分") || !strings.Contains(rr.ReportText, "丁 → 甲 1分") {
		t.Fatalf("expected the copied report to carry the game's entries, got:\n%s", rr.ReportText)
	}

	// Five people playing 各自为战 is 4抓1: the lowest gives each of the other four.
	eng5 := rosterEngine(t, "甲", "乙", "丙", "丁", "戊")
	if err := eng5.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	rr5 := settleByName(t, eng5, map[string]int{"甲": 40000, "乙": 30000, "丙": 20000, "丁": 15000, "戊": 9000})
	wantNet(t, "4抓1", netByName(rr5.Ledger), map[string]int{"甲": 100, "乙": 100, "丙": 100, "丁": 100, "戊": -400})

	// Two tied for last: nobody can be named the loser, the 主盘 is void.
	rrTie := settleByName(t, eng, map[string]int{"甲": 40000, "乙": 30000, "丙": 10000, "丁": 10000})
	if len(rrTie.Ledger) != 0 || !strings.Contains(rrTie.LedgerNote, "垫底并列") {
		t.Fatalf("expected a void 主盘 on a tie for last, got lines=%+v note=%q", rrTie.Ledger, rrTie.LedgerNote)
	}
}

// 212: the lowest group gives to the highest group, the middle group neither wins nor loses; the lone
// 3楼 seat gives or gets two (one per member of a two-person group).
func TestLedger212LowestGroupGivesHighestGroup(t *testing.T) {
	eng := rosterEngine(t, "一楼", "二楼", "三楼", "四楼", "五楼")
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	if snap.EffectiveMode != Mode221 || len(snap.Groups) != 3 {
		t.Fatalf("expected 212 with 5 people, got %s %+v", snap.EffectiveMode, snap.Groups)
	}

	// A=60k, B=三楼 20k×2=40k (last), C=50k (middle): 三楼 gives 一楼 and 二楼 one each.
	rr := settleByName(t, eng, map[string]int{"一楼": 30000, "二楼": 30000, "三楼": 20000, "四楼": 25000, "五楼": 25000})
	wantNet(t, "single last", netByName(rr.Ledger), map[string]int{"一楼": 100, "二楼": 100, "三楼": -200, "四楼": 0, "五楼": 0})

	// 三楼 40k×2=80k first, C=50k last: 四楼 and 五楼 each give 三楼 one.
	rr = settleByName(t, eng, map[string]int{"一楼": 30000, "二楼": 30000, "三楼": 40000, "四楼": 25000, "五楼": 25000})
	wantNet(t, "single first", netByName(rr.Ledger), map[string]int{"三楼": 200, "四楼": -100, "五楼": -100, "一楼": 0, "二楼": 0})

	// A=40k last, C=70k first: seat to seat, 一楼 → 四楼 and 二楼 → 五楼.
	rr = settleByName(t, eng, map[string]int{"一楼": 20000, "二楼": 20000, "三楼": 25000, "四楼": 35000, "五楼": 35000})
	wantNet(t, "duo vs duo", netByName(rr.Ledger), map[string]int{"一楼": -100, "二楼": -100, "四楼": 100, "五楼": 100, "三楼": 0})
	if len(rr.Ledger) != 2 || !strings.Contains(rr.Ledger[0].Note, "A 组 输给 C 组") {
		t.Fatalf("expected two seat-to-seat entries noting A lost to C, got %+v", rr.Ledger)
	}
}

// 挂包: each 把挂 costs its loser one 挂包; 全员互挂 adds every other pair, never a pair twice.
func TestLedgerHooksAndAllPairs(t *testing.T) {
	eng := rosterEngine(t, "甲", "乙", "丙", "丁")
	snap := eng.Snapshot()
	byName := map[string]string{}
	for _, p := range snap.Players {
		byName[p.Name] = p.ID
	}
	// 乙 gets a 1.5x handicap against 甲: 30k×1.5 = 45k > 40k, so 甲 loses the hook.
	if _, err := eng.AddHookWithOptions(byName["甲"], byName["乙"], 100, 150, false, false, "长期把挂"); err != nil {
		t.Fatal(err)
	}
	dmg := map[string]int{"甲": 40000, "乙": 30000, "丙": 20000, "丁": 10000}
	rr := settleByName(t, eng, dmg)
	wantNet(t, "main + hook", netByName(rr.Ledger), map[string]int{"甲": 0, "乙": 200, "丙": 100, "丁": -300})

	eng.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, AllPairsHook: true})
	rr = settleByName(t, eng, dmg)
	// main: 丁 -3; hook 甲→乙; all pairs (raw damage) 甲>丙, 甲>丁, 乙>丙, 乙>丁, 丙>丁.
	wantNet(t, "all pairs", netByName(rr.Ledger), map[string]int{"甲": 100 * (1 + 1 + 1 - 1), "乙": 100 * (1 + 1 + 1 + 1), "丙": 100 * (1 - 1 - 1 + 1), "丁": 100 * (-3 - 1 - 1 - 1)})
	hookLines := 0
	for _, ln := range rr.Ledger {
		if ln.Kind == ledgerKindHook {
			hookLines++
		}
	}
	if hookLines != 6 {
		t.Fatalf("4 people have 6 pairs, the hooked pair counted once: got %d hook entries %+v", hookLines, rr.Ledger)
	}

	// Two people: the 主盘 already is their duel, no extra 全员互挂 entry.
	duo := rosterEngine(t, "甲", "乙")
	duo.SetLedgerRule(LedgerRule{MainStake: 100, HookStake: 100, AllPairsHook: true})
	rr = settleByName(t, duo, map[string]int{"甲": 30000, "乙": 20000})
	if len(rr.Ledger) != 1 || rr.Ledger[0].FromName != "乙" || rr.Ledger[0].ToName != "甲" || rr.Ledger[0].Amount != 100 {
		t.Fatalf("expected only 乙 → 甲 1, got %+v", rr.Ledger)
	}
}

// The night's payments: everybody's net adds up to zero and settles in few payments.
func TestSettleBalancesZeroSumAndFewPayments(t *testing.T) {
	check := func(name string, balances []LedgerBalance, maxPayments int) {
		t.Helper()
		pays := settleBalances(balances)
		left := map[string]int{}
		for _, b := range balances {
			left[b.Key] = b.Net
		}
		for _, p := range pays {
			if p.Amount <= 0 {
				t.Fatalf("%s: non-positive payment %+v", name, p)
			}
			left[p.FromKey] += p.Amount
			left[p.ToKey] -= p.Amount
		}
		for k, v := range left {
			if v != 0 {
				t.Fatalf("%s: %s not settled (%d left) by %+v", name, k, v, pays)
			}
		}
		if len(pays) > maxPayments {
			t.Fatalf("%s: expected at most %d payments, got %+v", name, maxPayments, pays)
		}
	}
	check("exact pairs", []LedgerBalance{{Key: "a", Net: 300}, {Key: "b", Net: -300}, {Key: "c", Net: 100}, {Key: "d", Net: -100}}, 2)
	check("greedy", []LedgerBalance{{Key: "a", Net: 500}, {Key: "b", Net: 100}, {Key: "c", Net: -300}, {Key: "d", Net: -300}}, 3)
	check("one loser", []LedgerBalance{{Key: "a", Net: 100}, {Key: "b", Net: 100}, {Key: "c", Net: 100}, {Key: "d", Net: 100}, {Key: "e", Net: -400}}, 4)
	check("even", []LedgerBalance{{Key: "a", Net: 0}, {Key: "b", Net: 0}}, 0)
	// Exact Bitmask DP must partition {+700,-400,-300} and {+500,+100,-600} into 4 steps (greedy takes 5).
	check("bitmask dp beats greedy", []LedgerBalance{
		{Key: "a", Name: "A", Net: 700},
		{Key: "b", Name: "B", Net: -400},
		{Key: "c", Name: "C", Net: -300},
		{Key: "d", Name: "D", Net: 500},
		{Key: "e", Name: "E", Net: 100},
		{Key: "f", Name: "F", Net: -600},
	}, 4)
}

// Two friends queued among strangers: only the two count, they play 1v1 and the lower gives the higher.
func TestDuoAmongStrangersPlaysOneVersusOne(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "duo.json"))
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "DUO_1", QueueName: "极地大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "me", SummonerName: "我#1", Damage: 31000},
			{PUUID: "s1", SummonerName: "路人一#2", Damage: 52000},
			{PUUID: "f1", SummonerName: "朋友#3", Damage: 27000},
			{PUUID: "s2", SummonerName: "路人二#4", Damage: 18000},
			{PUUID: "s3", SummonerName: "路人三#5", Damage: 40000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, CrewPUUIDs: map[string]bool{"me": true, "f1": true}, CrewSource: "L3_friends"})
	if err != nil {
		t.Fatal(err)
	}
	if rr.Mode != ModeSolo || len(rr.Groups) != 2 || len(rr.ExcludedPlayers) != 3 {
		t.Fatalf("expected a 1v1 of the two friends with 3 strangers left out, got mode=%s groups=%d excluded=%d", rr.Mode, len(rr.Groups), len(rr.ExcludedPlayers))
	}
	if len(rr.Ledger) != 1 || rr.Ledger[0].FromName != "朋友" || rr.Ledger[0].ToName != "我" {
		t.Fatalf("expected 朋友 → 我 one 主盘, got %+v", rr.Ledger)
	}
}

// A remark names a person: two accounts with the same remark are one row in the ledger and the board.
func TestRemarkMergesAccountsOfOnePerson(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "remark.json"))
	ingest := func(gameID, wangPUUID, wangName string, wang int) {
		t.Helper()
		if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
			Source: "lcu", GameID: gameID, MatchOutcome: "win",
			Players: []cloud.MatchIngestPlayer{
				{PUUID: wangPUUID, SummonerName: wangName, Damage: wang},
				{PUUID: "pa", SummonerName: "阿强#1", Damage: 30000},
				{PUUID: "pb", SummonerName: "阿伟#2", Damage: 20000},
			},
		}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
			t.Fatal(err)
		}
	}
	ingest("G_W1", "w1", "WangSmurf#11", 10000) // 王 is last with his first account
	ingest("G_W2", "w2", "WangMain#22", 45000)  // and first with his second one

	if _, err := eng.SetAccountRemark("w1", "", "老王"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SetAccountRemark("", "WangMain", "老王"); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	var wang *LedgerBalance
	for i, b := range snap.NightLedger.Balances {
		if strings.Contains(b.Name, "Wang") {
			t.Fatalf("both accounts must show the remark, got %+v", snap.NightLedger.Balances)
		}
		if b.Name == "老王" {
			if wang != nil {
				t.Fatalf("老王 must be one row, got %+v", snap.NightLedger.Balances)
			}
			wang = &snap.NightLedger.Balances[i]
		}
	}
	// Game 1: 老王 last gives 阿强 and 阿伟 one each (-2). Game 2: 阿伟 last gives 老王 one (+1).
	if wang == nil || wang.Games != 2 || wang.Net != -100 {
		t.Fatalf("expected 老王 with 2 games and net -1, got %+v", snap.NightLedger.Balances)
	}
	names := 0
	for _, e := range snap.Leaderboard.Entries {
		if e.Name == "老王" {
			names++
			if e.Games != 2 {
				t.Fatalf("expected the board to merge 老王's two accounts, got %+v", e)
			}
		}
	}
	if names != 1 {
		t.Fatalf("expected one 老王 on the board, got %+v", snap.Leaderboard.Entries)
	}
	if !strings.Contains(snap.NightLedger.Text, "老王") || !strings.Contains(snap.NightLedger.Text, "散场清分") {
		t.Fatalf("expected the night's text to use the remark, got %q", snap.NightLedger.Text)
	}

	// 阿强 played game 1 together with 老王: he cannot get the same remark.
	if _, err := eng.SetAccountRemark("pa", "", "老王"); err == nil {
		t.Fatal("two players of the same game must not share a remark")
	}
	// Removing a remark brings the game name back.
	if _, err := eng.SetAccountRemark("w1", "", ""); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range eng.Snapshot().NightLedger.Balances {
		if b.Name == "WangSmurf" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected WangSmurf back after removing the remark, got %+v", eng.Snapshot().NightLedger.Balances)
	}
}

// Changing the rule re-records every game of tonight.
func TestLedgerRuleChangeRecomputesTonight(t *testing.T) {
	eng := rosterEngine(t, "甲", "乙", "丙")
	settleByName(t, eng, map[string]int{"甲": 30000, "乙": 20000, "丙": 10000})
	if n := eng.Snapshot().NightLedger; n.Rounds != 1 || len(n.Transfers) != 2 {
		t.Fatalf("expected one game settled by two payments, got %+v", n)
	}
	rule := eng.SetLedgerRule(LedgerRule{Unit: " 份 ", MainStake: 250, HookStake: -5})
	if rule.Unit != "份" || rule.MainStake != 250 || rule.HookStake != 0 {
		t.Fatalf("expected a cleaned rule, got %+v", rule)
	}
	snap := eng.Snapshot()
	for _, b := range snap.NightLedger.Balances {
		if b.Name == "丙" && b.Net != -500 {
			t.Fatalf("expected 丙 -5 (2.5 to each of two), got %+v", snap.NightLedger.Balances)
		}
	}
	if !strings.Contains(snap.History[0].ReportText, "2.5份") || !strings.Contains(snap.NightLedger.Text, "单位：份") {
		t.Fatalf("expected texts in the new unit, got:\n%s\n%s", snap.History[0].ReportText, snap.NightLedger.Text)
	}
	// The rule survives a restart.
	reloaded := NewEngine(eng.storagePath)
	if r := reloaded.LedgerRule(); r.Unit != "份" || r.MainStake != 250 {
		t.Fatalf("expected the rule to be saved, got %+v", r)
	}
}

// 212 follows the champ-select floors, and a lobby re-read during champ select keeps them.
func TestChampSelectFloorsSeat212(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "floors.json"))
	lobby := &lcu.LobbySnapshot{QueueID: 2400, Members: []lcu.LobbyMember{
		{PUUID: "u1", DisplayName: "阿一", IsLeader: true},
		{PUUID: "u2", DisplayName: "阿二"},
		{PUUID: "u3", DisplayName: "阿三"},
		{PUUID: "u4", DisplayName: "阿四"},
		{PUUID: "u5", DisplayName: "阿五"},
	}}
	eng.SyncLobbyMembers(lobby)
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	// Champ select seats them differently from the lobby order.
	changed := eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "u3"}, {Floor: 2, PUUID: "u1"}, {Floor: 3, Name: "阿五#CN1"}, {Floor: 4, PUUID: "u2"}, {Floor: 5, PUUID: "u4"},
	})
	if !changed {
		t.Fatal("expected floors to change the roster")
	}
	check := func(when string) {
		t.Helper()
		snap := eng.Snapshot()
		if !snap.FloorOrdered || len(snap.Groups) != 3 {
			t.Fatalf("%s: expected floor-ordered 212, got ordered=%v groups=%+v", when, snap.FloorOrdered, snap.Groups)
		}
		got := map[string]string{}
		for _, g := range snap.Groups {
			got[g.ID] = strings.Join(g.PlayerIDs, ",") + "|" + g.Subtitle
		}
		if got["A"] != "u3,u1|1-2楼" || got["B"] != "u5|3楼 · 单人双倍" || got["C"] != "u2,u4|4-5楼" {
			t.Fatalf("%s: expected A=1-2楼 B=3楼 C=4-5楼, got %v", when, got)
		}
	}
	check("after champ select")
	eng.SyncLobbyMembers(lobby) // the client re-sends the lobby during champ select
	check("after a lobby re-read")
	if eng.ApplyChampSelectFloors([]FloorSeat{{Floor: 1, PUUID: "u3"}, {Floor: 2, PUUID: "u1"}, {Floor: 3, PUUID: "u5"}, {Floor: 4, PUUID: "u2"}, {Floor: 5, PUUID: "u4"}}) {
		t.Fatal("the same seating again must not count as a change")
	}

	// 重新抽签 draws random locked groups; 解除锁定 goes back to the floor groups.
	eng.mu.Lock()
	eng.rng = rand.New(rand.NewSource(7))
	eng.mu.Unlock()
	followed := 0
	for i := 0; i < 8; i++ {
		if err := eng.ShuffleGroups(); err != nil {
			t.Fatal(err)
		}
		if eng.Snapshot().FloorOrdered {
			followed++
		}
	}
	if followed == 8 {
		t.Fatal("drawing lots must not keep claiming the floor order")
	}
	if !eng.Snapshot().GroupsLocked {
		t.Fatal("drawing lots locks the groups")
	}
	eng.UnlockGroups()
	check("after unlocking a draw")

	// A settled game keeps the floors on its players.
	rr, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "FLOOR_G1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "u1", SummonerName: "阿一", Damage: 30000},
			{PUUID: "u2", SummonerName: "阿二", Damage: 30000},
			{PUUID: "u3", SummonerName: "阿三", Damage: 30000},
			{PUUID: "u4", SummonerName: "阿四", Damage: 30000},
			{PUUID: "u5", SummonerName: "阿五", Damage: 20000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range rr.Groups {
		if g.ID == "B" && (len(g.Players) != 1 || g.Players[0].PlayerID != "u5" || g.Players[0].Floor != 3) {
			t.Fatalf("expected 阿五 on 3楼 as the doubled seat, got %+v", g)
		}
	}
}

// Ending a night saves it by date; a second save the same night joins it; a game on a later night
// starts a new ledger by itself; a broken archive never loses tonight.
func TestNightsAreArchivedByDate(t *testing.T) {
	dir := t.TempDir()
	clock := time.Date(2026, 12, 14, 21, 0, 0, 0, time.Local)
	eng := NewEngine(filepath.Join(dir, "session.json"))
	eng.SetNowFunc(func() time.Time { return clock })
	if err := eng.SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	settleByName(t, eng, map[string]int{"甲": 30000, "乙": 20000, "丙": 10000})
	settleByName(t, eng, map[string]int{"甲": 10000, "乙": 20000, "丙": 30000})
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	if len(eng.Snapshot().History) != 0 {
		t.Fatal("ending the night must start an empty ledger")
	}
	clock = clock.Add(90 * time.Minute) // 22:30, same night
	settleByName(t, eng, map[string]int{"甲": 30000, "乙": 20000, "丙": 10000})
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	view, err := eng.ArchiveView()
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Nights) != 1 || view.Nights[0].Date != "2026-12-14" || view.Nights[0].Rounds != 3 || len(view.Nights[0].Games) != 3 {
		t.Fatalf("expected one night 2026-12-14 with 3 games, got %+v", view.Nights)
	}
	net := map[string]int{}
	for _, p := range view.Nights[0].People {
		net[p.Name] = p.Net
	}
	// 丙 lost games 1 and 3 (-2 each), 甲 lost game 2 (-2): 甲 +1-2+1=0, 乙 +3, 丙 -3.
	if net["甲"] != 0 || net["乙"] != 300 || net["丙"] != -300 {
		t.Fatalf("unexpected night totals %v", net)
	}

	// Next evening: one game without pressing anything, the earlier night is already archived.
	clock = time.Date(2026, 12, 15, 20, 30, 0, 0, time.Local)
	settleByName(t, eng, map[string]int{"甲": 30000, "乙": 20000, "丙": 10000})
	// The evening after, the 15th rolls over by itself when the first game of the 16th settles.
	clock = time.Date(2026, 12, 16, 20, 30, 0, 0, time.Local)
	rr := settleByName(t, eng, map[string]int{"甲": 30000, "乙": 20000, "丙": 10000})
	if snap := eng.Snapshot(); len(snap.History) != 1 || rr.RoundNumber != 1 || rr.SessionDate != "2026-12-16" {
		t.Fatalf("expected the 16th to start its own ledger, got %d games, round %d on %s", len(snap.History), rr.RoundNumber, rr.SessionDate)
	}
	view, err = eng.ArchiveView()
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Nights) != 2 || view.Nights[0].Date != "2026-12-15" || view.Nights[1].Date != "2026-12-14" {
		t.Fatalf("expected nights 15th and 14th newest first, got %+v", view.Nights)
	}
	for _, tot := range view.Totals {
		if tot.Name == "甲" && (tot.Nights != 3 || tot.Games != 5) {
			t.Fatalf("expected 甲 over 3 nights and 5 games (tonight included), got %+v", tot)
		}
	}

	if err := eng.DeleteArchivedNight("2026-12-14"); err != nil {
		t.Fatal(err)
	}
	if view, _ = eng.ArchiveView(); len(view.Nights) != 1 {
		t.Fatalf("expected one night left, got %+v", view.Nights)
	}
	if err := eng.DeleteArchivedNight("2026-12-14"); err == nil {
		t.Fatal("deleting a missing night must say so")
	}

	// A damaged archive file: ending the night fails and tonight stays.
	if err := os.WriteFile(filepath.Join(dir, archiveFileName), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err == nil {
		t.Fatal("expected an error when the archive cannot be written")
	}
	if len(eng.Snapshot().History) != 1 {
		t.Fatal("tonight must be kept when archiving fails")
	}
}

// The demo never writes an archive and stays free of table slang.
func TestDemoLedgerStaysNeutral(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "demo.json"))
	if err := eng.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	snap := eng.Snapshot()
	if snap.NightLedger.Rounds == 0 || len(snap.NightLedger.Transfers) == 0 {
		t.Fatalf("expected the demo to show a night ledger, got %+v", snap.NightLedger)
	}
	for _, bad := range []string{"鸡", "转账", "红包", "赌"} {
		if strings.Contains(snap.NightLedger.Text, bad) || strings.Contains(snap.ActiveRound.ReportText, bad) {
			t.Fatalf("demo texts must stay neutral, found %q", bad)
		}
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(eng.storagePath), archiveFileName)); !os.IsNotExist(err) {
		t.Fatalf("the demo must not create an archive, stat err=%v", err)
	}
}

// Games saved by older versions kept the account only in the player id: after loading, remarks
// still find those players and merge their accounts.
func TestRemarkWorksOnGamesSavedByOlderVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.json")
	eng := NewEngine(path)
	const alt1 = "98757cfd-7cbb-5072-b708-a4977cbab2f0"
	const alt2 = "53ebec11-c980-56aa-8e2d-a47ffd288671"
	const other1 = "9144738f-1378-5594-b3fb-2daa86105b8f"
	const other2 = "31b28ab5-2e18-54ff-9a94-037613296578"
	for i, alt := range []string{alt1, alt2} {
		name := []string{"无敌提莫队长", "xiongweinb"}[i]
		if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
			Source: "lcu", GameID: "OLD_" + name, MatchOutcome: "win",
			Players: []cloud.MatchIngestPlayer{
				{PUUID: alt, SummonerName: name, Damage: 30000},
				{PUUID: other1, SummonerName: "鹿渊迢迢", Damage: 40000},
				{PUUID: other2, SummonerName: "愿梦中唯有暮光i", Damage: 20000},
			},
		}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
			t.Fatal(err)
		}
	}
	// What an older version left on disk: no PUUID, no game name.
	eng.mu.Lock()
	for hi := range eng.history {
		for gi := range eng.history[hi].Groups {
			for pi := range eng.history[hi].Groups[gi].Players {
				eng.history[hi].Groups[gi].Players[pi].PUUID = ""
				eng.history[hi].Groups[gi].Players[pi].GameName = ""
			}
		}
	}
	eng.persistLocked()
	eng.mu.Unlock()

	reloaded := NewEngine(path)
	for _, r := range reloaded.Snapshot().History {
		for _, g := range r.Groups {
			p := g.Players[0]
			if p.PUUID != p.PlayerID || p.GameName != p.Name {
				t.Fatalf("expected PUUID and game name filled in from the old save, got %+v", p)
			}
		}
	}
	if _, err := reloaded.SetAccountRemark(alt1, "无敌提莫队长", "阿熊"); err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.SetAccountRemark(alt2, "xiongweinb", "阿熊"); err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, b := range reloaded.Snapshot().NightLedger.Balances {
		if b.Name == "阿熊" {
			rows++
			if b.Games != 2 {
				t.Fatalf("expected 阿熊 with both games, got %+v", b)
			}
		}
	}
	if rows != 1 {
		t.Fatalf("expected the two accounts merged into one 阿熊, got %+v", reloaded.Snapshot().NightLedger.Balances)
	}
}

// A game saved by ending the night is not recorded again when the client hands it over a second time.
func TestArchivedGameIsNotCountedTwice(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "twice.json"))
	payload := cloud.MatchIngestPayload{
		Source: "lcu", GameID: "TWICE_1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "a", SummonerName: "甲", Damage: 30000},
			{PUUID: "b", SummonerName: "乙", Damage: 20000},
		},
	}
	if _, err := eng.ApplyMatchIngestWithOptions(payload, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	if date, ok := eng.ArchivedGameDate("TWICE_1"); !ok || date == "" {
		t.Fatalf("expected the game to be found in the archive, got %q %v", date, ok)
	}
	_, err := eng.ApplyMatchIngestWithOptions(payload, IngestOptions{Historical: true, KeepLiveRoster: true})
	if err == nil || !strings.Contains(err.Error(), "按日期") {
		t.Fatalf("expected the second record to be refused, got %v", err)
	}
	if n := len(eng.Snapshot().History); n != 0 {
		t.Fatalf("tonight must stay empty, got %d games", n)
	}
	view, err := eng.ArchiveView()
	if err != nil || len(view.Nights) != 1 || view.Nights[0].Rounds != 1 {
		t.Fatalf("expected one archived game, got %+v (%v)", view.Nights, err)
	}
}

func TestSoloPayoutModesThreePlayersMultiHeadcountAndTies(t *testing.T) {
	// 1. Three-player solo: test all three core rules (3给1/2, 1收2跑3出, 2/3给1).
	eng3 := rosterEngine(t, "甲", "乙", "丙")
	if err := eng3.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	r3 := settleByName(t, eng3, map[string]int{"甲": 40000, "乙": 25000, "丙": 10000})
	// Default grab_1: 丙 gives 1 to 甲 and 1 to 乙.
	wantNet(t, "3p grab_1", netByName(r3.Ledger), map[string]int{"甲": 100, "乙": 100, "丙": -200})

	// Switch to head_tail (1收2跑3出): 丙 -> 甲 1, 乙 0.
	eng3.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutHeadTail})
	snap := eng3.Snapshot()
	wantNet(t, "3p head_tail", netByName(snap.History[0].Ledger), map[string]int{"甲": 100, "乙": 0, "丙": -100})
	if !strings.Contains(snap.ModeFormula, "1收2跑3出") || !strings.Contains(snap.History[0].FormulaSummary, "1收2跑3出") {
		t.Fatalf("expected formula refreshed to 1收2跑3出, got mode=%q round=%q", snap.ModeFormula, snap.History[0].FormulaSummary)
	}
	if !strings.Contains(snap.History[0].ReportText, "1收2跑3出") {
		t.Fatalf("expected report text updated with 1收2跑3出, got:\n%s", snap.History[0].ReportText)
	}
	if nb, ok, _ := eng3.NightBoard(); !ok || !strings.Contains(nb.RuleLabel, "1收2跑3出") {
		t.Fatalf("expected NightBoard.RuleLabel to mention 1收2跑3出, got ok=%v label=%q", ok, nb.RuleLabel)
	}

	// Switch to winner_all (三人场 2、3给1): 乙 -> 甲 1, 丙 -> 甲 1.
	eng3.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutWinnerTakesAll})
	snap = eng3.Snapshot()
	wantNet(t, "3p winner_all", netByName(snap.History[0].Ledger), map[string]int{"甲": 200, "乙": -100, "丙": -100})
	if !strings.Contains(snap.ModeFormula, "2、3给1") || !strings.Contains(snap.History[0].FormulaSummary, "2、3给1") {
		t.Fatalf("expected formula refreshed to 2、3给1, got mode=%q round=%q", snap.ModeFormula, snap.History[0].FormulaSummary)
	}
	if nb, ok, _ := eng3.NightBoard(); !ok || !strings.Contains(nb.RuleLabel, "2、3给1") {
		t.Fatalf("expected NightBoard.RuleLabel to mention 2、3给1, got ok=%v label=%q", ok, nb.RuleLabel)
	}

	// 2. Three-player tie edge cases across head_tail and winner_all.
	eng3.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutHeadTail})
	rTieTop := settleByName(t, eng3, map[string]int{"甲": 40000, "乙": 40000, "丙": 10000})
	if len(rTieTop.Ledger) != 0 || !strings.Contains(rTieTop.LedgerNote, "第一名并列") {
		t.Fatalf("head_tail top tie must void, got lines=%+v note=%q", rTieTop.Ledger, rTieTop.LedgerNote)
	}
	rTieBot := settleByName(t, eng3, map[string]int{"甲": 40000, "乙": 10000, "丙": 10000})
	if len(rTieBot.Ledger) != 0 || !strings.Contains(rTieBot.LedgerNote, "垫底并列") {
		t.Fatalf("head_tail bottom tie must void, got lines=%+v note=%q", rTieBot.Ledger, rTieBot.LedgerNote)
	}
	// Switch to winner_all: top tie still voids, but bottom tie (2nd==3rd) is VALID (both pay #1).
	eng3.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutWinnerTakesAll})
	snap = eng3.Snapshot()
	if len(snap.History[1].Ledger) != 0 || !strings.Contains(snap.History[1].LedgerNote, "第一名并列") {
		t.Fatalf("winner_all top tie must void, got %+v %q", snap.History[1].Ledger, snap.History[1].LedgerNote)
	}
	wantNet(t, "winner_all bottom tie valid", netByName(snap.History[2].Ledger), map[string]int{"甲": 200, "乙": -100, "丙": -100})

	// 3. Four-player & five-player solo across all four modes + boundary tie checks.
	eng5 := rosterEngine(t, "甲", "乙", "丙", "丁", "戊")
	if err := eng5.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	settleByName(t, eng5, map[string]int{"甲": 50000, "乙": 40000, "丙": 30000, "丁": 20000, "戊": 10000})
	eng5.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, SoloMode: SoloPayoutHeadTail})
	wantNet(t, "5p head_tail", netByName(eng5.Snapshot().History[0].Ledger), map[string]int{"甲": 100, "乙": 0, "丙": 0, "丁": 0, "戊": -100})
	eng5.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, SoloMode: SoloPayoutWinnerTakesAll})
	wantNet(t, "5p winner_all", netByName(eng5.Snapshot().History[0].Ledger), map[string]int{"甲": 400, "乙": -100, "丙": -100, "丁": -100, "戊": -100})
	eng5.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, SoloMode: SoloPayoutKeepMid})
	wantNet(t, "5p keep_mid", netByName(eng5.Snapshot().History[0].Ledger), map[string]int{"甲": 100, "乙": 100, "丙": 0, "丁": -100, "戊": -100})

	// 5p keep_mid boundary ties (#2==#3 or #3==#4 void; #1==#2 or #4==#5 valid).
	rMidTie1 := settleByName(t, eng5, map[string]int{"甲": 50000, "乙": 30000, "丙": 30000, "丁": 20000, "戊": 10000})
	if len(rMidTie1.Ledger) != 0 || !strings.Contains(rMidTie1.LedgerNote, "关键名次并列") {
		t.Fatalf("5p keep_mid #2==#3 must void, got %+v %q", rMidTie1.Ledger, rMidTie1.LedgerNote)
	}
	rMidTie2 := settleByName(t, eng5, map[string]int{"甲": 50000, "乙": 40000, "丙": 20000, "丁": 20000, "戊": 10000})
	if len(rMidTie2.Ledger) != 0 || !strings.Contains(rMidTie2.LedgerNote, "关键名次并列") {
		t.Fatalf("5p keep_mid #3==#4 must void, got %+v %q", rMidTie2.Ledger, rMidTie2.LedgerNote)
	}
	rTopSym := settleByName(t, eng5, map[string]int{"甲": 50000, "乙": 50000, "丙": 30000, "丁": 20000, "戊": 10000})
	wantNet(t, "5p keep_mid #1==#2 valid", netByName(rTopSym.Ledger), map[string]int{"甲": 100, "乙": 100, "丙": 0, "丁": -100, "戊": -100})

	// 4p keep_mid (2抓2对位) and boundary tie (#2==#3 void) + head_tail middle tie valid.
	eng4 := rosterEngine(t, "甲", "乙", "丙", "丁")
	_ = eng4.SetMode(ModeSolo)
	eng4.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, SoloMode: SoloPayoutKeepMid})
	r4 := settleByName(t, eng4, map[string]int{"甲": 40000, "乙": 30000, "丙": 20000, "丁": 10000})
	wantNet(t, "4p keep_mid", netByName(r4.Ledger), map[string]int{"甲": 100, "乙": 100, "丙": -100, "丁": -100})
	r4Tie := settleByName(t, eng4, map[string]int{"甲": 40000, "乙": 25000, "丙": 25000, "丁": 10000})
	if len(r4Tie.Ledger) != 0 || !strings.Contains(r4Tie.LedgerNote, "关键名次并列") {
		t.Fatalf("4p keep_mid #2==#3 must void, got %+v %q", r4Tie.Ledger, r4Tie.LedgerNote)
	}
	eng4.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, SoloMode: SoloPayoutHeadTail})
	wantNet(t, "4p head_tail middle tie valid", netByName(eng4.Snapshot().History[1].Ledger), map[string]int{"甲": 100, "乙": 0, "丙": 0, "丁": -100})

	// 4. Dedicated 3-player override (Solo3Mode) in a mixed 4p + 3p night + persistence across restart.
	mixPath := filepath.Join(t.TempDir(), "mixed.json")
	mix := NewEngine(mixPath)
	mix.SetLedgerRule(LedgerRule{Unit: "鸡", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutGrab1, Solo3Mode: SoloPayoutWinnerTakesAll})
	if _, err := mix.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "MIX_4P", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 40000},
			{PUUID: "p2", SummonerName: "乙", Damage: 30000},
			{PUUID: "p3", SummonerName: "丙", Damage: 20000},
			{PUUID: "p4", SummonerName: "丁", Damage: 10000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := mix.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "MIX_3P", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "p1", SummonerName: "甲", Damage: 40000},
			{PUUID: "p2", SummonerName: "乙", Damage: 25000},
			{PUUID: "p3", SummonerName: "丙", Damage: 10000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true}); err != nil {
		t.Fatal(err)
	}
	mixSnap := mix.Snapshot()
	// 4p stays 3抓1; 3p uses Solo3Mode (2、3给1).
	wantNet(t, "mix 4p grab_1", netByName(mixSnap.History[0].Ledger), map[string]int{"甲": 100, "乙": 100, "丙": 100, "丁": -300})
	wantNet(t, "mix 3p winner_all", netByName(mixSnap.History[1].Ledger), map[string]int{"甲": 200, "乙": -100, "丙": -100})
	if nb, ok, _ := mix.NightBoard(); !ok || !strings.Contains(nb.RuleLabel, "三人场·2、3给1") {
		t.Fatalf("expected mixed NightBoard.RuleLabel to include 三人场·2、3给1, got %q", nb.RuleLabel)
	}

	// Reload from disk: SoloMode and Solo3Mode must persist intact.
	reloaded := NewEngine(mixPath)
	if r := reloaded.LedgerRule(); r.SoloMode != SoloPayoutGrab1 || r.Solo3Mode != SoloPayoutWinnerTakesAll || r.Unit != "鸡" {
		t.Fatalf("expected persisted solo rules, got %+v", r)
	}

	// 5. Demo isolation regression (BUG #5): editing LedgerRule inside Demo mode must NOT overwrite real rule on exit.
	if err := reloaded.LoadDemoPreset("solo"); err != nil {
		t.Fatal(err)
	}
	reloaded.SetLedgerRule(LedgerRule{Unit: "牛", MainStake: 900, SoloMode: SoloPayoutHeadTail, Solo3Mode: SoloPayoutHeadTail})
	if err := reloaded.LoadDemoPreset("exit"); err != nil {
		t.Fatal(err)
	}
	if r := reloaded.LedgerRule(); r.Unit != "鸡" || r.MainStake != 100 || r.SoloMode != SoloPayoutGrab1 || r.Solo3Mode != SoloPayoutWinnerTakesAll {
		t.Fatalf("demo mode leaked LedgerRule into real session: %+v", r)
	}

	// 6. SoloSummaryTag / IsDefault / nl.Text accuracy across modes & headcounts.
	defExplicit3 := LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutGrab1, Solo3Mode: SoloPayoutGrab1}
	if !defExplicit3.IsDefault() {
		t.Fatalf("expected (grab_1, grab_1) rule to satisfy IsDefault()")
	}
	if tag := defExplicit3.SoloSummaryTag(); tag != "" {
		t.Fatalf("expected empty SoloSummaryTag for (grab_1, grab_1), got %q", tag)
	}
	kmWithHT3 := LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutKeepMid, Solo3Mode: SoloPayoutHeadTail}
	if tag := kmWithHT3.SoloSummaryTag(); tag != "保三对位" {
		t.Fatalf("expected compact 保三对位 for (keep_mid, head_tail), got %q", tag)
	}
	// Pure 212 night must NOT display solo3 rule tag in nl.Text or NightBoard.RuleLabel.
	eng212 := rosterEngine(t, "甲", "乙", "丙", "丁", "戊")
	_ = eng212.SetMode(Mode221)
	eng212.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutGrab1, Solo3Mode: SoloPayoutWinnerTakesAll})
	settleByName(t, eng212, map[string]int{"甲": 50000, "乙": 40000, "丙": 30000, "丁": 20000, "戊": 10000})
	snap212 := eng212.Snapshot()
	if strings.Contains(snap212.NightLedger.Text, "三人场") || strings.Contains(snap212.NightLedger.Text, "2、3给1") {
		t.Fatalf("pure 212 night must not print solo3 tag in nl.Text, got:\n%s", snap212.NightLedger.Text)
	}
	if nb, ok, _ := eng212.NightBoard(); !ok || nb.RuleLabel != "" {
		t.Fatalf("pure 212 night must have empty NightBoard.RuleLabel, got ok=%v label=%q", ok, nb.RuleLabel)
	}
	// 4p-only keep_mid night uses 2抓2对位 label cleanly.
	if nb4, ok, _ := eng4.NightBoard(); !ok || nb4.RuleLabel != "各自为战·首尾对决" {
		t.Fatalf("expected 4p head_tail NightBoard.RuleLabel=各自为战·首尾对决, got ok=%v label=%q", ok, nb4.RuleLabel)
	}
	eng4.SetLedgerRule(LedgerRule{Unit: "分", MainStake: 100, SoloMode: SoloPayoutKeepMid})
	if nb4km, ok, _ := eng4.NightBoard(); !ok || nb4km.RuleLabel != "各自为战·2抓2对位" {
		t.Fatalf("expected 4p keep_mid NightBoard.RuleLabel=各自为战·2抓2对位, got ok=%v label=%q", ok, nb4km.RuleLabel)
	}

	// 7. Workspace merge: legacy v2.6.0 session (no soloMode) absorbed into empty v2.6.1 workspace
	// whose user toggled solo3Mode back to grab_1 (still functionally default) adopts src's unit cleanly,
	// while a newer v2.6.1 workspace with custom solo3Mode=winner_all keeps its custom rule.
	mergeDir := t.TempDir()
	srcPath := filepath.Join(mergeDir, "src_v260.json")
	dstPath := filepath.Join(mergeDir, "dst_v261.json")
	srcEng := NewEngine(srcPath)
	srcEng.SetLedgerRule(LedgerRule{Unit: "鸡", MainStake: 100, HookStake: 100})
	if _, err := srcEng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "LEG_M1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "m1", SummonerName: "甲", Damage: 30000},
			{PUUID: "m2", SummonerName: "乙", Damage: 20000},
			{PUUID: "m3", SummonerName: "丙", Damage: 10000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: 1735000000000}); err != nil {
		t.Fatal(err)
	}
	dstEng := NewEngine(dstPath)
	dstEng.SetLedgerRule(defExplicit3) // empty dst toggled back to default grab_1/grab_1
	if _, err := dstEng.AbsorbWorkspaces([]WorkspaceSource{{SessionPath: srcPath}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := dstEng.LedgerRule(); got.Unit != "鸡" {
		t.Fatalf("expected empty default-equivalent dst to adopt src unit 鸡, got %+v", got)
	}
	// Now give dst a newer round with Solo3Mode=winner_all and absorb an older legacy workspace: custom rule survives.
	dstEng.SetLedgerRule(LedgerRule{Unit: "羊", MainStake: 100, HookStake: 100, SoloMode: SoloPayoutGrab1, Solo3Mode: SoloPayoutWinnerTakesAll})
	if _, err := dstEng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "NEW_M2", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "m1", SummonerName: "甲", Damage: 40000},
			{PUUID: "m2", SummonerName: "乙", Damage: 25000},
			{PUUID: "m3", SummonerName: "丙", Damage: 10000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: 1735100000000}); err != nil {
		t.Fatal(err)
	}
	olderPath := filepath.Join(mergeDir, "older_v260.json")
	olderEng := NewEngine(olderPath)
	olderEng.SetLedgerRule(LedgerRule{Unit: "牛", MainStake: 100, HookStake: 100})
	if _, err := olderEng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "OLD_M0", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "m1", SummonerName: "甲", Damage: 25000},
			{PUUID: "m2", SummonerName: "乙", Damage: 15000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: 1734900000000}); err != nil {
		t.Fatal(err)
	}
	if _, err := dstEng.AbsorbWorkspaces([]WorkspaceSource{{SessionPath: olderPath}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := dstEng.LedgerRule(); got.Unit != "羊" || got.Solo3Mode != SoloPayoutWinnerTakesAll {
		t.Fatalf("older workspace overwrote newer solo3Mode rule: %+v", got)
	}
}
