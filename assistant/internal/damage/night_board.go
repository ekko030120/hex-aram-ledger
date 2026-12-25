package damage

import (
	"strings"

	"hex-aram-assistant/internal/cloud"
)

// maxNightBoardGames caps the per-game cards sent to the web. Totals always cover the whole night.
const maxNightBoardGames = 100

// NightBoard returns tonight's finished result the way the web shows it: everyone's net total, the
// least-step clearance and one card per game. ok is false when nothing may leave this computer: demo
// data, the read-only checkout view, or a night without games.
//
// emptied reports that the last game was deleted by hand, so a page still showing it must be cleared.
// Ending a night does not set it: friends keep seeing that night until the next game is recorded.
func (e *Engine) NightBoard() (board cloud.NightBoardPayload, ok bool, emptied bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.isDemo || e.readOnly {
		return board, false, false
	}
	if len(e.history) == 0 {
		board.Cleared = e.nightEmptied
		return board, false, e.nightEmptied
	}

	nl := e.computeNightLedgerLocked()
	board.Unit = nl.Rule.Unit
	board.Rounds = nl.Rounds
	board.Text = nl.Text
	// Populate RuleLabel when tonight has solo rounds so web viewers see the exact scoring rule.
	board.RuleLabel = nightSoloRuleLabel(e.history, nl.Rule, false)
	board.Date = strings.TrimSpace(e.sessionDate)
	for i := len(e.history) - 1; i >= 0 && board.Date == ""; i-- {
		board.Date = strings.TrimSpace(e.history[i].SessionDate)
	}
	if board.Date == "" {
		board.Date = e.todayDateStr()
	}

	type stats struct {
		games, wins, lasts, maxRaw int
		totalRaw                   int64
	}
	byKey := make(map[string]*stats, len(nl.Balances))
	names := make(map[string]string, len(nl.Balances)) // the name the totals use, so every game shows the same one
	for _, b := range nl.Balances {
		names[b.Key] = b.Name
	}
	remarked := e.remarkedNamesLocked()
	board.Games = make([]cloud.NightBoardGame, 0, len(e.history))
	for _, r := range e.history {
		if at := r.PlayedAtMs + int64(r.DurationSec)*1000; r.PlayedAtMs > 0 && at > board.LastGameAtMs {
			board.LastGameAtMs = at
		}
		g := cloud.NightBoardGame{
			No:          r.RoundNumber,
			GameID:      r.GameID,
			Time:        r.CreatedAt,
			DurationSec: r.DurationSec,
			Mode:        string(r.Mode),
			QueueName:   r.QueueName,
			Remake:      r.IsRemake,
		}
		if r.IsRemake {
			board.Remakes++
			board.Games = append(board.Games, g)
			continue
		}
		g.Winners = append([]string(nil), r.WinnerLabels...)
		g.Note = r.LedgerNote

		blocked := roundRemarkCollisions(r, remarked)
		slot := make(map[string]int, 10) // person key (as recorded, and as it resolves now) -> row
		addPlayer := func(sp SettledPlayer, group string, won, last bool) {
			key := personKeyWithRemarks(sp, remarked, blocked)
			st, seen := byKey[key]
			if !seen {
				st = &stats{}
				byKey[key] = st
			}
			st.games++
			if won {
				st.wins++
			}
			if last {
				st.lasts++
			}
			st.totalRaw += int64(sp.RawDamage)
			if sp.RawDamage > st.maxRaw {
				st.maxRaw = sp.RawDamage
			}
			slot[key] = len(g.Players)
			if raw := personKey(sp); raw != key {
				if _, taken := slot[raw]; !taken {
					slot[raw] = len(g.Players)
				}
			}
			name := names[key]
			if name == "" {
				name = sp.Name
			}
			row := cloud.NightBoardGamePlayer{
				Name:     name,
				Champion: sp.ChampionName,
				Group:    group,
				Damage:   sp.RawDamage,
				Win:      won,
			}
			if sp.ScoredDamage != int64(sp.RawDamage) {
				row.Score = sp.ScoredDamage
			}
			g.Players = append(g.Players, row)
		}
		// r.Groups is ordered best to worst by scored damage; a tie at the bottom has no single loser.
		n := len(r.Groups)
		for gi, grp := range r.Groups {
			label := grp.ID
			if r.Mode == ModeSolo {
				label = ""
			}
			won := n >= 2 && grp.IsWinner
			last := n >= 2 && gi == n-1 && grp.ScoredDamage != r.Groups[n-2].ScoredDamage
			for _, sp := range grp.Players {
				addPlayer(sp, label, won, last)
			}
		}
		for _, sp := range r.OutsidePlayers {
			addPlayer(sp, "OUT", false, false)
		}
		for _, ln := range r.Ledger {
			move := func(key string, amount int) {
				i, found := slot[key]
				if !found {
					return
				}
				g.Players[i].Net += amount
				if ln.Kind == ledgerKindHook {
					g.Players[i].Hook += amount
				}
			}
			move(ln.FromKey, -ln.Amount)
			move(ln.ToKey, ln.Amount)
		}
		board.Games = append(board.Games, g)
	}
	if extra := len(board.Games) - maxNightBoardGames; extra > 0 {
		board.Games = board.Games[extra:]
	}

	board.People = make([]cloud.NightBoardPerson, 0, len(nl.Balances))
	for _, b := range nl.Balances {
		p := cloud.NightBoardPerson{Name: b.Name, Games: b.Games, Net: b.Net}
		if st := byKey[b.Key]; st != nil {
			p.Wins, p.Lasts, p.MaxDamage = st.wins, st.lasts, st.maxRaw
			if st.games > 0 {
				p.AvgDamage = int((st.totalRaw + int64(st.games)/2) / int64(st.games))
			}
		}
		board.People = append(board.People, p)
	}
	board.Transfers = make([]cloud.NightBoardTransfer, 0, len(nl.Transfers))
	for _, t := range nl.Transfers {
		board.Transfers = append(board.Transfers, cloud.NightBoardTransfer{From: t.FromName, To: t.ToName, Amount: t.Amount})
	}
	for _, h := range e.computeLeaderboardLocked().HookEntries {
		if h.Rounds == 0 {
			continue
		}
		board.Hooks = append(board.Hooks, cloud.NightBoardHook{
			A: h.PlayerAName, B: h.PlayerBName, WinsA: h.WinsA, WinsB: h.WinsB, Draws: h.Draws, Ratio: h.RatioLabel,
		})
	}
	return board, true, false
}
