package damage

import (
	"fmt"
	"sort"
	"strings"
)

// LedgerRule turns every settled game into point deltas. Games are accumulated automatically and
// cleared in minimum steps at the end of the night. Amounts are in hundredths of a unit (100 = 1 分).
// The desktop app keeps neutral wording (分 / 主局 / 清分); the table may rename the unit (e.g. 鸡).
type LedgerRule struct {
	Unit         string `json:"unit"`         // display unit, 「分」 by default
	MainStake    int    `json:"mainStake"`    // 主局: 抓1 lowest records this for each other player; team games per two-person member
	HookStake    int    `json:"hookStake"`    // 单挑: per pair per game, the lower records this to the higher
	AllPairsHook bool   `json:"allPairsHook"` // 全员互挂: with 3+ players, every pair of them also has a 1v1 单挑
}

const (
	maxLedgerStake = 100000 * 100 // 100,000 units per game is far beyond any table
	ledgerKindMain = "main"
	ledgerKindHook = "hook"
)

// DefaultLedgerRule: 主局 1 分, 单挑 1 分, no automatic all-pairs hooks.
func DefaultLedgerRule() LedgerRule {
	return LedgerRule{Unit: "分", MainStake: 100, HookStake: 100}
}

func normalizeLedgerRule(r LedgerRule) LedgerRule {
	unit := strings.TrimSpace(r.Unit)
	if rs := []rune(unit); len(rs) > 4 {
		unit = string(rs[:4])
	}
	if unit == "" {
		unit = "分"
	}
	r.Unit = unit
	r.MainStake = clampLedgerStake(r.MainStake)
	r.HookStake = clampLedgerStake(r.HookStake)
	return r
}

func clampLedgerStake(v int) int {
	if v < 0 {
		return 0
	}
	if v > maxLedgerStake {
		return maxLedgerStake
	}
	return v
}

// LedgerLine is one recorded payment of one game: From owes To Amount.
type LedgerLine struct {
	Kind     string `json:"kind"` // main | hook
	FromKey  string `json:"fromKey"`
	FromName string `json:"fromName"`
	ToKey    string `json:"toKey"`
	ToName   string `json:"toName"`
	Amount   int    `json:"amount"` // hundredths of a unit
	Note     string `json:"note,omitempty"`
}

// LedgerBalance is one person's result over the night (+ receives, - pays).
type LedgerBalance struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Games int    `json:"games"`
	Net   int    `json:"net"`
}

// LedgerTransfer is one step of the end-of-night minimum-step clearance (清分).
type LedgerTransfer struct {
	FromKey  string `json:"fromKey"`
	FromName string `json:"fromName"`
	ToKey    string `json:"toKey"`
	ToName   string `json:"toName"`
	Amount   int    `json:"amount"`
}

// NightLedger is tonight's view: every person's net result and the few payments that settle it.
type NightLedger struct {
	Rule      LedgerRule       `json:"rule"`
	Rounds    int              `json:"rounds"`
	Balances  []LedgerBalance  `json:"balances"`
	Transfers []LedgerTransfer `json:"transfers"`
	Text      string           `json:"text"`
}

// personKey identifies the person behind a settled player. A remark (备注) wins: every account
// carrying the same remark is the same person, so switching accounts never splits a ledger.
func personKey(sp SettledPlayer) string {
	return personKeyWithRemarks(sp, nil, nil)
}

func personKeyWithRemarks(sp SettledPlayer, remarkedNames, blockedNames map[string]bool) string {
	name := strings.TrimSpace(sp.Name)
	game := strings.TrimSpace(sp.GameName)
	nk := normName(name)
	if name != "" && game != "" && !strings.EqualFold(name, game) {
		return "name:" + nk
	}
	if nk != "" && remarkedNames[nk] && !blockedNames[nk] {
		return "name:" + nk
	}
	if pu := strings.TrimSpace(sp.PUUID); pu != "" {
		return "puuid:" + pu
	}
	id := strings.TrimSpace(sp.PlayerID)
	if id != "" && !isLocalOnlyPlayerID(id) {
		return "id:" + id
	}
	if nk != "" {
		return "name:" + nk
	}
	return "id:" + id
}

// roundRemarkCollisions finds any remarked display name that appears on two distinct participants
// inside the same round (e.g. a remarked friend alongside an unrelated stranger sharing that raw name),
// preventing unremarked folding from merging two different people in the same match.
func roundRemarkCollisions(rr RoundResult, remarkedNames map[string]bool) map[string]bool {
	if len(remarkedNames) == 0 {
		return nil
	}
	counts := make(map[string]int)
	seenPID := make(map[string]bool)
	visit := func(sp SettledPlayer) {
		if sp.PlayerID != "" && seenPID[sp.PlayerID] {
			return
		}
		if sp.PlayerID != "" {
			seenPID[sp.PlayerID] = true
		}
		if nk := normName(sp.Name); nk != "" && remarkedNames[nk] {
			counts[nk]++
		}
	}
	for _, g := range rr.Groups {
		for _, p := range g.Players {
			visit(p)
		}
	}
	for _, p := range rr.OutsidePlayers {
		visit(p)
	}
	var blocked map[string]bool
	for nk, c := range counts {
		if c > 1 {
			if blocked == nil {
				blocked = make(map[string]bool)
			}
			blocked[nk] = true
		}
	}
	return blocked
}

// remarkedNamesLocked collects every active user remark (备注) across aliasMemory, live roster,
// and tonight's history so an unremarked account whose raw GameName matches the remark (e.g. main
// account "大飞" + alt remarked "大飞") folds into the same personKey.
func (e *Engine) remarkedNamesLocked() map[string]bool {
	out := make(map[string]bool)
	for _, v := range e.aliasMemory {
		if nk := normName(v); nk != "" {
			out[nk] = true
		}
	}
	for _, p := range e.players {
		if cn := strings.TrimSpace(p.CustomName); cn != "" && strings.TrimSpace(p.GameName) != "" && !strings.EqualFold(cn, p.GameName) {
			if nk := normName(cn); nk != "" {
				out[nk] = true
			}
		}
	}
	for _, r := range e.history {
		for _, g := range r.Groups {
			for _, sp := range g.Players {
				if sp.Name != "" && sp.GameName != "" && !strings.EqualFold(sp.Name, sp.GameName) {
					if nk := normName(sp.Name); nk != "" {
						out[nk] = true
					}
				}
			}
		}
		for _, sp := range r.OutsidePlayers {
			if sp.Name != "" && sp.GameName != "" && !strings.EqualFold(sp.Name, sp.GameName) {
				if nk := normName(sp.Name); nk != "" {
					out[nk] = true
				}
			}
		}
	}
	return out
}

// isLocalOnlyPlayerID marks ids invented for seats, offline rosters and unnamed imports: they do not
// identify a person beyond tonight, so the name does.
func isLocalOnlyPlayerID(id string) bool {
	return strings.HasPrefix(id, "slot_") ||
		strings.HasPrefix(id, "manual_") ||
		strings.HasPrefix(id, "lcu_") ||
		strings.HasPrefix(id, "ing_") ||
		strings.HasPrefix(id, "custom_")
}

// computeRoundLedger records score deltas for one settled game. note explains a voided 主局.
//
//   - 各自为战 (抓1): the lowest gives every other player one 主局 unit.
//   - Team games (212 / 2+2 / 十人): the lowest group gives to the highest group, the groups in
//     between stay neutral. Both sides move the same total: a two-person group gives or gets
//     one stake per member, 212's lone 3楼 player gives or gets two (the doubled seat).
//   - A tie at the deciding place voids the 主局 (单挑 still count).
//   - 单挑: each 把挂 / 单局单挑 result moves one 单挑 unit; with 全员互挂 every other pair of
//     the game (3+ players) compares raw damage the same way.
func computeRoundLedger(rr RoundResult, rule LedgerRule) (lines []LedgerLine, note string) {
	return computeRoundLedgerWithRemarks(rr, rule, nil)
}

func computeRoundLedgerWithRemarks(rr RoundResult, rule LedgerRule, remarkedNames map[string]bool) (lines []LedgerLine, note string) {
	if rr.IsRemake {
		return nil, ""
	}
	blocked := roundRemarkCollisions(rr, remarkedNames)
	keyOf := func(sp SettledPlayer) string {
		return personKeyWithRemarks(sp, remarkedNames, blocked)
	}
	add := func(kind string, from, to SettledPlayer, amount int, why string) {
		if amount <= 0 {
			return
		}
		fk, tk := keyOf(from), keyOf(to)
		if fk == tk {
			return
		}
		lines = append(lines, LedgerLine{
			Kind: kind, FromKey: fk, FromName: from.Name, ToKey: tk, ToName: to.Name, Amount: amount, Note: why,
		})
	}

	groups := make([]SettledGroup, 0, len(rr.Groups))
	for _, g := range rr.Groups {
		if len(g.Players) > 0 {
			groups = append(groups, g)
		}
	}
	// rr.Groups is ordered best → worst by scored damage.
	if rule.MainStake > 0 {
		if len(groups) < 2 {
			note = "有效对阵分组不足 2 组，本局主局暂不计分（单挑照常）"
		} else {
			top, bottom := groups[0], groups[len(groups)-1]
			switch {
			case top.ScoredDamage == bottom.ScoredDamage:
				note = "全员计分相同，本局主局作废"
			case rr.Mode == ModeSolo:
				if groups[len(groups)-2].ScoredDamage == bottom.ScoredDamage {
					note = "垫底并列，本局主局作废（单挑照常）"
					break
				}
				loser := bottom.Players[0]
				for _, g := range groups[:len(groups)-1] {
					add(ledgerKindMain, loser, g.Players[0], rule.MainStake, "主局 · 垫底")
				}
			default:
				if groups[1].ScoredDamage == top.ScoredDamage {
					note = "第一名组并列，本局主局作废（单挑照常）"
					break
				}
				if groups[len(groups)-2].ScoredDamage == bottom.ScoredDamage {
					note = "最后一名组并列，本局主局作废（单挑照常）"
					break
				}
				why := fmt.Sprintf("主局 · %s 输给 %s", bottom.Label, top.Label)
				payTeam(bottom.Players, top.Players, rule.MainStake, func(from, to SettledPlayer, amount int) {
					add(ledgerKindMain, from, to, amount, why)
				})
			}
		}
	}

	if rule.HookStake > 0 {
		byID := make(map[string]SettledPlayer, 8)
		counted := make([]SettledPlayer, 0, 8)
		for _, g := range groups {
			for _, p := range g.Players {
				byID[p.PlayerID] = p
				counted = append(counted, p)
			}
		}
		for _, p := range rr.OutsidePlayers {
			byID[p.PlayerID] = p
			counted = append(counted, p)
		}
		covered := make(map[string]bool, len(rr.HookResults))
		for _, h := range rr.HookResults {
			a, okA := byID[h.PlayerAID]
			b, okB := byID[h.PlayerBID]
			if !okA || !okB {
				continue
			}
			covered[pairKey(keyOf(a), keyOf(b))] = true
			switch h.WinnerID {
			case h.PlayerAID:
				add(ledgerKindHook, b, a, rule.HookStake, "单挑")
			case h.PlayerBID:
				add(ledgerKindHook, a, b, rule.HookStake, "单挑")
			}
		}
		if rule.AllPairsHook && len(counted) >= 3 {
			for i := 0; i < len(counted); i++ {
				for j := i + 1; j < len(counted); j++ {
					a, b := counted[i], counted[j]
					pk := pairKey(keyOf(a), keyOf(b))
					if covered[pk] {
						continue
					}
					covered[pk] = true
					switch {
					case a.RawDamage > b.RawDamage:
						add(ledgerKindHook, b, a, rule.HookStake, "全员互挂")
					case b.RawDamage > a.RawDamage:
						add(ledgerKindHook, a, b, rule.HookStake, "全员互挂")
					}
				}
			}
		}
	}
	return lines, note
}

// payTeam moves the losing group's stake to the winning group. Both sides move the same total
// (stake × the larger group's size): equal-size groups pay seat to seat, a lone player pays or
// receives the whole of it.
func payTeam(losers, winners []SettledPlayer, stake int, pay func(from, to SettledPlayer, amount int)) {
	nl, nw := len(losers), len(winners)
	if nl == 0 || nw == 0 {
		return
	}
	size := nl
	if nw > size {
		size = nw
	}
	total := stake * size
	switch {
	case nl == nw:
		for i := range losers {
			pay(losers[i], winners[i], stake)
		}
	case nl == 1:
		splitAmount(total, nw, func(i, amount int) { pay(losers[0], winners[i], amount) })
	case nw == 1:
		splitAmount(total, nl, func(i, amount int) { pay(losers[i], winners[0], amount) })
	default:
		splitAmount(total, nl*nw, func(k, amount int) { pay(losers[k/nw], winners[k%nw], amount) })
	}
}

// splitAmount divides total into n integer parts that add up exactly (the first ones carry the rest).
func splitAmount(total, n int, part func(i, amount int)) {
	if n <= 0 {
		return
	}
	base, rest := total/n, total%n
	for i := 0; i < n; i++ {
		amount := base
		if i < rest {
			amount++
		}
		part(i, amount)
	}
}

func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

// applyLedgerLocked records one game's payments under the current rule and refreshes its report.
func (e *Engine) applyLedgerLocked(rr *RoundResult) {
	rr.Ledger, rr.LedgerNote = computeRoundLedgerWithRemarks(*rr, e.ledgerRule, e.remarkedNamesLocked())
	rr.LedgerUnit = e.ledgerRule.Unit
	if !rr.IsRemake {
		rr.ReportText = formatRoundReport(*rr)
	}
}

// refreshLedgerLocked recomputes every game of tonight under the current rule and names
// (after a rule change, a remark or a rename). Caller holds e.mu.
func (e *Engine) refreshLedgerLocked() {
	for i := range e.history {
		e.applyLedgerLocked(&e.history[i])
	}
}

// LedgerRule returns the current bookkeeping rule.
func (e *Engine) LedgerRule() LedgerRule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.ledgerRule
}

// SetLedgerRule changes the bookkeeping rule and re-records every game of tonight with it:
// one night, one rule. Earlier nights in the archive keep the amounts they were settled with.
func (e *Engine) SetLedgerRule(rule LedgerRule) LedgerRule {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ledgerRule = normalizeLedgerRule(rule)
	e.refreshLedgerLocked()
	e.persistLocked()
	return e.ledgerRule
}

// computeNightLedgerLocked sums tonight's recorded amounts per person and settles them.
func (e *Engine) computeNightLedgerLocked() NightLedger {
	nl := NightLedger{Rule: e.ledgerRule}
	net := make(map[string]int)
	names := make(map[string]string)
	games := make(map[string]int)
	order := make([]string, 0, 8)
	touch := func(key, name string) {
		if _, ok := names[key]; !ok {
			order = append(order, key)
		}
		if strings.TrimSpace(name) != "" || names[key] == "" {
			names[key] = name
		}
	}
	remarked := e.remarkedNamesLocked()
	for _, r := range e.history {
		if r.IsRemake {
			continue
		}
		nl.Rounds++
		blocked := roundRemarkCollisions(r, remarked)
		keyAlias := make(map[string]string)
		for _, g := range r.Groups {
			for _, p := range g.Players {
				rawK := personKey(p)
				k := personKeyWithRemarks(p, remarked, blocked)
				if rawK != k {
					keyAlias[rawK] = k
				}
				touch(k, p.Name)
				games[k]++
			}
		}
		for _, p := range r.OutsidePlayers {
			rawK := personKey(p)
			k := personKeyWithRemarks(p, remarked, blocked)
			if rawK != k {
				keyAlias[rawK] = k
			}
			touch(k, p.Name)
			games[k]++
		}
		for _, ln := range r.Ledger {
			fk := ln.FromKey
			if mapped, ok := keyAlias[fk]; ok {
				fk = mapped
			}
			tk := ln.ToKey
			if mapped, ok := keyAlias[tk]; ok {
				tk = mapped
			}
			touch(fk, ln.FromName)
			touch(tk, ln.ToName)
			net[fk] -= ln.Amount
			net[tk] += ln.Amount
		}
	}
	nl.Balances = make([]LedgerBalance, 0, len(order))
	for _, k := range order {
		nl.Balances = append(nl.Balances, LedgerBalance{Key: k, Name: names[k], Games: games[k], Net: net[k]})
	}
	sort.SliceStable(nl.Balances, func(i, j int) bool { return nl.Balances[i].Net > nl.Balances[j].Net })
	nl.Transfers = settleBalances(nl.Balances)
	nl.Text = formatNightLedgerText(nl, e.sessionDate)
	return nl
}

// settleBalances turns net results into the minimum number of clearance steps.
// For <= 12 non-zero participants (every standard 5p/10p ARAM table) it uses exact Bitmask DP
// to maximize zero-sum subsets (achieving the global minimum M - k steps, matching the Web app);
// for larger tables it falls back to exact-pair matching + greedy simplification.
func settleBalances(balances []LedgerBalance) []LedgerTransfer {
	nonZero := make([]LedgerBalance, 0, len(balances))
	total := 0
	for _, b := range balances {
		if b.Net != 0 {
			nonZero = append(nonZero, b)
			total += b.Net
		}
	}
	if len(nonZero) < 2 {
		return nil
	}
	if total == 0 && len(nonZero) <= 12 {
		return settleBalancesBitmaskDP(nonZero)
	}
	return settleBalancesGreedy(nonZero)
}

func settleBalancesBitmaskDP(items []LedgerBalance) []LedgerTransfer {
	n := len(items)
	full := (1 << n) - 1
	subsetSum := make([]int, 1<<n)
	for mask := 1; mask <= full; mask++ {
		lsb := mask & -mask
		idx := 0
		for (1 << idx) != lsb {
			idx++
		}
		subsetSum[mask] = subsetSum[mask^lsb] + items[idx].Net
	}
	// dp[mask] = max number of disjoint non-empty zero-sum subsets partitioning mask (0 if impossible).
	dp := make([]int, 1<<n)
	parent := make([]int, 1<<n)
	for mask := 1; mask <= full; mask++ {
		if subsetSum[mask] != 0 {
			continue
		}
		best := 1
		bestSub := mask
		// Enumerate proper non-empty subsets of mask.
		for sub := (mask - 1) & mask; sub > 0; sub = (sub - 1) & mask {
			if dp[sub] > 0 && dp[mask^sub] > 0 {
				cand := dp[sub] + dp[mask^sub]
				if cand > best {
					best = cand
					bestSub = sub
				}
			}
		}
		dp[mask] = best
		parent[mask] = bestSub
	}
	var groups [][]LedgerBalance
	var collect func(mask int)
	collect = func(mask int) {
		if mask == 0 {
			return
		}
		sub := parent[mask]
		if sub == 0 || sub == mask {
			grp := make([]LedgerBalance, 0, n)
			for i := 0; i < n; i++ {
				if (mask & (1 << i)) != 0 {
					grp = append(grp, items[i])
				}
			}
			groups = append(groups, grp)
			return
		}
		collect(sub)
		collect(mask ^ sub)
	}
	collect(full)

	out := make([]LedgerTransfer, 0, n)
	for _, grp := range groups {
		out = append(out, settleBalancesGreedy(grp)...)
	}
	return out
}

func settleBalancesGreedy(balances []LedgerBalance) []LedgerTransfer {
	type acct struct {
		key, name string
		amt       int
	}
	var debtors, creditors []*acct
	for _, b := range balances {
		switch {
		case b.Net < 0:
			debtors = append(debtors, &acct{b.Key, b.Name, -b.Net})
		case b.Net > 0:
			creditors = append(creditors, &acct{b.Key, b.Name, b.Net})
		}
	}
	out := make([]LedgerTransfer, 0, len(debtors)+len(creditors))
	pay := func(d, c *acct, amt int) {
		out = append(out, LedgerTransfer{FromKey: d.key, FromName: d.name, ToKey: c.key, ToName: c.name, Amount: amt})
		d.amt -= amt
		c.amt -= amt
	}
	for _, d := range debtors {
		for _, c := range creditors {
			if d.amt > 0 && d.amt == c.amt {
				pay(d, c, d.amt)
				break
			}
		}
	}
	byAmount := func(list []*acct) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].amt != list[j].amt {
				return list[i].amt > list[j].amt
			}
			return list[i].key < list[j].key
		})
	}
	for {
		byAmount(debtors)
		byAmount(creditors)
		if len(debtors) == 0 || len(creditors) == 0 || debtors[0].amt <= 0 || creditors[0].amt <= 0 {
			break
		}
		amt := debtors[0].amt
		if creditors[0].amt < amt {
			amt = creditors[0].amt
		}
		pay(debtors[0], creditors[0], amt)
	}
	return out
}

// FormatLedgerAmount renders hundredths of a unit: 300 → "3", 250 → "2.5", 5 → "0.05".
func FormatLedgerAmount(v int) string {
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	whole, frac := v/100, v%100
	switch {
	case frac == 0:
		return fmt.Sprintf("%s%d", sign, whole)
	case frac%10 == 0:
		return fmt.Sprintf("%s%d.%d", sign, whole, frac/10)
	default:
		return fmt.Sprintf("%s%d.%02d", sign, whole, frac)
	}
}

func formatSignedLedgerAmount(v int) string {
	if v > 0 {
		return "+" + FormatLedgerAmount(v)
	}
	return FormatLedgerAmount(v)
}

func formatNightLedgerText(nl NightLedger, sessionDate string) string {
	if nl.Rounds == 0 {
		return ""
	}
	unit := nl.Rule.Unit
	var b strings.Builder
	dateLabel := ""
	if len(sessionDate) == len("2006-01-02") {
		dateLabel = " · " + sessionDate[5:]
	}
	fmt.Fprintf(&b, "【今晚算分%s · 共 %d 局 · 单位：%s】\n", dateLabel, nl.Rounds, unit)
	parts := make([]string, 0, len(nl.Balances))
	for _, bal := range nl.Balances {
		parts = append(parts, fmt.Sprintf("%s %s", bal.Name, formatSignedLedgerAmount(bal.Net)))
	}
	b.WriteString("今晚净分：" + strings.Join(parts, "、") + "\n")
	if len(nl.Transfers) == 0 {
		b.WriteString("散场清分：大家持平，无需清分")
		return b.String()
	}
	tparts := make([]string, 0, len(nl.Transfers))
	for _, t := range nl.Transfers {
		tparts = append(tparts, fmt.Sprintf("%s → %s %s%s", t.FromName, t.ToName, FormatLedgerAmount(t.Amount), unit))
	}
	b.WriteString(fmt.Sprintf("散场清分（%d 步）：", len(nl.Transfers)) + strings.Join(tparts, "；"))
	return b.String()
}
