package damage

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
)

func nightBoardIngest(gameID string, dmg [5]int) cloud.MatchIngestPayload {
	names := []string{"玩家甲", "玩家乙", "玩家丙", "玩家丁", "玩家戊"}
	champs := []string{"杰斯", "拉克丝", "吉格斯", "卡莎", "泽丽"}
	p := cloud.MatchIngestPayload{
		Source: "lcu", GameID: gameID, QueueName: "海克斯大乱斗", GameDurationSec: 900, MatchOutcome: "win",
	}
	for i := range names {
		p.Players = append(p.Players, cloud.MatchIngestPlayer{
			PUUID: "pu-" + string(rune('1'+i)), SummonerName: names[i], ChampionName: champs[i], Damage: dmg[i],
		})
	}
	return p
}

// The web only shows what NightBoard returns, so it has to agree with the desktop's own totals.
func TestNightBoardAgreesWithTonightsLedger(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatal(err)
	}
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())
	eng.SetLedgerRule(LedgerRule{Unit: "鸡", MainStake: 100, HookStake: 100})
	if _, ok, emptied := eng.NightBoard(); ok || emptied {
		t.Fatal("a night without games must not be sent")
	}
	if _, err := eng.AddHookWithOptions("pu-1", "pu-4", 100, 100, false, false, "把挂"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ApplyMatchIngest(nightBoardIngest("G1", [5]int{41000, 22000, 18000, 30000, 12000})); err != nil {
		t.Fatal(err)
	}
	remake := nightBoardIngest("G2", [5]int{10, 20, 30, 40, 50})
	remake.MatchOutcome = "remake"
	if _, err := eng.ApplyMatchIngest(remake); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetMode(ModeSolo); err != nil {
		t.Fatal(err)
	}
	r3, err := eng.ApplyMatchIngest(nightBoardIngest("G3", [5]int{20000, 26000, 31000, 9000, 15000}))
	if err != nil {
		t.Fatal(err)
	}
	// 玩家戊 turns out to be a stranger: not counted, and never named on the web.
	if _, err := eng.ExcludePlayerFromRound(r3.ID, "pu-5"); err != nil {
		t.Fatal(err)
	}
	// A remark written after the game shows in every game, like in the totals.
	if err := eng.RenamePlayer("pu-1", "大飞"); err != nil {
		t.Fatal(err)
	}

	board, ok, _ := eng.NightBoard()
	if !ok {
		t.Fatal("expected a board")
	}
	nl := eng.Snapshot().NightLedger
	if board.Unit != "鸡" || board.Rounds != 2 || board.Remakes != 1 || len(board.Games) != 3 || board.Date == "" {
		t.Fatalf("wrong header: %+v", board)
	}
	if board.Text != nl.Text || len(board.Transfers) != len(nl.Transfers) {
		t.Fatalf("report or clearance differs from the desktop: %+v", board.Transfers)
	}
	if len(board.People) != len(nl.Balances) {
		t.Fatalf("people=%d balances=%d", len(board.People), len(nl.Balances))
	}
	perGame := map[string]int{}
	for _, g := range board.Games {
		sum := 0
		for _, p := range g.Players {
			perGame[p.Name] += p.Net
			sum += p.Net
		}
		if sum != 0 {
			t.Fatalf("game %d is not balanced: %+v", g.No, g.Players)
		}
	}
	for i, b := range nl.Balances {
		p := board.People[i]
		if p.Name != b.Name || p.Net != b.Net || p.Games != b.Games {
			t.Fatalf("person %d: board %+v, desktop %+v", i, p, b)
		}
		if perGame[p.Name] != p.Net {
			t.Fatalf("%s: games add up to %d, total says %d", p.Name, perGame[p.Name], p.Net)
		}
	}
	if _, old := perGame["玩家甲"]; old || board.Games[0].Players[0].Name != "大飞" {
		t.Fatalf("the games still show the old name: %+v", board.Games[0].Players)
	}
	if !board.Games[1].Remake || len(board.Games[1].Players) != 0 {
		t.Fatalf("a remake carries no scores: %+v", board.Games[1])
	}
	g3 := board.Games[2]
	if len(g3.Players) != 4 {
		t.Fatalf("the stranger was counted: %+v", g3.Players)
	}
	lasts := 0
	for _, p := range board.People {
		lasts += p.Lasts
	}
	if lasts != 2 { // 玩家丙 alone with 18000 x 2 in game 1, 玩家丁 with 9000 in game 3
		t.Fatalf("lasts=%d, want 2: %+v", lasts, board.People)
	}
	if len(board.Hooks) != 1 || board.Hooks[0].WinsA+board.Hooks[0].WinsB == 0 {
		t.Fatalf("head-to-head score missing: %+v", board.Hooks)
	}

	raw, _ := json.Marshal(board)
	for _, private := range []string{"pu-1", "pu-5", "puuid", "summonerId"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("%q must not leave this computer: %s", private, raw)
		}
	}
}

func TestNightBoardIsSentOnlyForRealGames(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())
	rr, err := eng.ApplyMatchIngest(nightBoardIngest("G1", [5]int{41000, 22000, 18000, 30000, 12000}))
	if err != nil {
		t.Fatal(err)
	}

	if err := eng.LoadDemoPreset("5p"); err != nil {
		t.Fatal(err)
	}
	if _, ok, emptied := eng.NightBoard(); ok || emptied {
		t.Fatal("demo data must stay on this computer")
	}
	for _, r := range eng.Snapshot().History { // clicking around in the demo changes nothing online
		if _, err := eng.DeleteRound(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.LoadDemoPreset("exit"); err != nil {
		t.Fatal(err)
	}

	eng.SetReadOnly(true)
	if _, ok, emptied := eng.NightBoard(); ok || emptied {
		t.Fatal("the read-only view must not be sent")
	}
	eng.SetReadOnly(false)
	if b, ok, _ := eng.NightBoard(); !ok || b.Rounds != 1 {
		t.Fatalf("the real night is back after the demo: ok=%v %+v", ok, b)
	}

	// Deleting the last game clears the page ...
	if _, err := eng.DeleteRound(rr.ID); err != nil {
		t.Fatal(err)
	}
	if b, ok, emptied := eng.NightBoard(); ok || !emptied || !b.Cleared {
		t.Fatalf("the page must be cleared: ok=%v emptied=%v %+v", ok, emptied, b)
	}
	// ... but ending the night leaves the final result there.
	if _, err := eng.ApplyMatchIngest(nightBoardIngest("G2", [5]int{41000, 22000, 18000, 30000, 12000})); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	if _, ok, emptied := eng.NightBoard(); ok || emptied {
		t.Fatal("ending the night must not clear the page")
	}
}

func TestNightBoardAvgDamageRoundingMatchesLeaderboard(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	eng.SyncLobbyMembers(makeFiveLobbySnapshot())
	if _, err := eng.ApplyMatchIngest(nightBoardIngest("G1", [5]int{10001, 20001, 30000, 40001, 50000})); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ApplyMatchIngest(nightBoardIngest("G2", [5]int{10000, 20000, 30001, 40000, 50001})); err != nil {
		t.Fatal(err)
	}
	board, ok, _ := eng.NightBoard()
	if !ok {
		t.Fatal("expected board")
	}
	lbAvg := map[string]int{}
	for _, e := range eng.Snapshot().Leaderboard.Entries {
		lbAvg[e.Name] = e.AvgRawDamage
	}
	for _, p := range board.People {
		if want, exists := lbAvg[p.Name]; !exists || p.AvgDamage != want {
			t.Fatalf("%s: NightBoard AvgDamage=%d, Leaderboard AvgRawDamage=%d (must match rounding)", p.Name, p.AvgDamage, want)
		}
	}
}
