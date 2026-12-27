package damage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// WorkspaceSource is one ledger workspace on disk: tonight's session file and its 「按日期」 archive.
type WorkspaceSource struct {
	SessionPath string
	ArchivePath string
}

// AbsorbResult tells what folding workspaces into one ledger did.
type AbsorbResult struct {
	TonightRounds  int      // games added to the current night
	ArchivedRounds int      // games of other nights saved into 「按日期」
	Nights         int      // archived nights copied over
	Skipped        int      // games or nights that were already there
	Keys           []string // every source game/night looked at; pass them back as `absorbed` next time
}

// Changed reports whether anything new reached the destination.
func (r AbsorbResult) Changed() bool {
	return r.TonightRounds+r.ArchivedRounds+r.Nights > 0
}

// AbsorbWorkspaces folds other ledger workspaces into the one stored at dstSessionPath (its archive
// sits next to it) while no running engine has that ledger loaded. See (*Engine).AbsorbWorkspaces.
func AbsorbWorkspaces(dstSessionPath, remarksPath string, sources []WorkspaceSource, absorbed map[string]bool, now time.Time) (AbsorbResult, error) {
	if strings.TrimSpace(dstSessionPath) == "" {
		return AbsorbResult{}, fmt.Errorf("没有目标存档")
	}
	dst := NewEngineWithOptions(EngineOptions{StoragePath: dstSessionPath, RemarksPath: remarksPath})
	if !now.IsZero() {
		dst.nowFn = func() time.Time { return now }
	}
	dst.mu.Lock()
	defer dst.mu.Unlock()
	return dst.absorbWorkspacesLocked(sources, absorbed)
}

// AbsorbWorkspaces folds other ledger workspaces into this engine's ledger, so every account on this
// computer ends up in one ledger. Nothing is lost and nothing counts twice:
//   - a source game or night whose key is in absorbed was merged before and is left alone, so a game
//     deleted afterwards never comes back;
//   - a game already present (same client game id, or same round id for hand-entered games) is skipped;
//   - games of the current night join it, in play order;
//   - games of other nights are saved into 「按日期」 as their own night (same-date tables merge as usual);
//   - archived nights are copied unless the same night, or one of its games, is already there;
//   - factors, nicknames and crew memories are added where this ledger has none.
//
// The source files are never modified. If this ledger's archive cannot be read nothing changes.
func (e *Engine) AbsorbWorkspaces(sources []WorkspaceSource, absorbed map[string]bool) (AbsorbResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.isDemo {
		return AbsorbResult{}, fmt.Errorf("示例模式下不能合并记录，请先退出示例")
	}
	return e.absorbWorkspacesLocked(sources, absorbed)
}

func (e *Engine) absorbWorkspacesLocked(sources []WorkspaceSource, absorbed map[string]bool) (AbsorbResult, error) {
	var res AbsorbResult
	af, err := e.readArchiveLocked()
	if err != nil {
		return res, err
	}
	dstSessionPath := e.storagePath
	dstArchivePath := e.archivePathLocked()
	hadData := len(e.history) > 0 || len(af.Nights) > 0
	var dstLastAt int64 // when the latest game already here was played
	for _, r := range e.history {
		if r.PlayedAtMs > dstLastAt {
			dstLastAt = r.PlayedAtMs
		}
	}
	for _, n := range af.Nights {
		if n.EndMs > dstLastAt {
			dstLastAt = n.EndMs
		}
	}

	seenGame := make(map[string]bool)
	seenRound := make(map[string]bool)
	for _, r := range e.history {
		if g := strings.TrimSpace(r.GameID); g != "" {
			seenGame[g] = true
		}
		if r.ID != "" {
			seenRound[r.ID] = true
		}
	}
	seenNight := make(map[string]bool, len(af.Nights))
	for _, n := range af.Nights {
		seenNight[archivedNightKey(n)] = true
		for _, g := range n.Games {
			if id := strings.TrimSpace(g.GameID); id != "" {
				seenGame[id] = true
			}
		}
	}
	keySeen := make(map[string]bool)
	// isNew records a source item's key and reports whether it still needs merging.
	isNew := func(k string) bool {
		if keySeen[k] {
			return false
		}
		keySeen[k] = true
		res.Keys = append(res.Keys, k)
		return !absorbed[k]
	}

	type incoming struct {
		r     RoundResult
		night string
		at    int64
	}
	var rounds []incoming
	var srcNights []ArchivedNight
	var bestRule *LedgerRule
	var bestRuleAt int64
	memoriesChanged := false
	for _, src := range sources {
		if p := strings.TrimSpace(src.SessionPath); p != "" && !samePath(p, dstSessionPath) {
			if raw, rErr := os.ReadFile(p); rErr == nil {
				var ps persistedSession
				if json.Unmarshal(raw, &ps) == nil {
					var lastAt, newestNew int64
					for i, r := range ps.History {
						at := r.PlayedAtMs
						if at <= 0 {
							at = lastAt + int64(i+1) // keep the source order for games without a timestamp
						} else {
							lastAt = at
						}
						if !isNew(roundAbsorbKey(r)) {
							continue
						}
						gid := strings.TrimSpace(r.GameID)
						if (gid != "" && seenGame[gid]) || (r.ID != "" && seenRound[r.ID]) {
							res.Skipped++
							continue
						}
						if gid != "" {
							seenGame[gid] = true
						}
						if r.ID != "" {
							seenRound[r.ID] = true
						}
						if r.PlayedAtMs > newestNew {
							newestNew = r.PlayedAtMs
						}
						rounds = append(rounds, incoming{r: r, night: roundNightOf(r, ps.SessionDate), at: at})
					}
					if e.absorbMemoriesLocked(ps) {
						memoriesChanged = true
					}
					if ps.LedgerRule != nil && newestNew > 0 && newestNew >= bestRuleAt {
						rule := *ps.LedgerRule
						bestRule = &rule
						bestRuleAt = newestNew
					}
				}
			}
		}
		if p := strings.TrimSpace(src.ArchivePath); p != "" && !samePath(p, dstArchivePath) {
			if raw, rErr := os.ReadFile(p); rErr == nil {
				var saf archiveFile
				if json.Unmarshal(raw, &saf) == nil {
					srcNights = append(srcNights, saf.Nights...)
				}
			}
		}
	}

	archiveChanged := false
	for _, n := range srcNights {
		nk := archivedNightKey(n)
		if !isNew(nk) {
			continue
		}
		dup := seenNight[nk]
		for _, g := range n.Games {
			if id := strings.TrimSpace(g.GameID); id != "" && seenGame[id] {
				dup = true
			}
		}
		if dup {
			res.Skipped++
			continue
		}
		seenNight[nk] = true
		for _, g := range n.Games {
			if id := strings.TrimSpace(g.GameID); id != "" {
				seenGame[id] = true
			}
		}
		n.ID = "" // let the archive pick a free id for this date
		e.addNightToArchiveLocked(&af, n)
		res.Nights++
		archiveChanged = true
	}

	// Scoring rule (unit, stakes): the one of the most recently played ledger wins, so a unit picked
	// on an account's own ledger is kept after folding it in.
	ruleChanged := false
	if bestRule != nil && ((!hadData && e.ledgerRule.IsDefault()) || bestRuleAt > dstLastAt) {
		if r := normalizeLedgerRule(*bestRule); r != e.ledgerRule {
			e.ledgerRule = r
			ruleChanged = true
		}
	}

	// The latest night is the current one. If merged games are from a later night than the games
	// already here, those go to 「按日期」 first, as they would at the next game anyway.
	tonight := ""
	if len(e.history) > 0 {
		tonight = strings.TrimSpace(e.sessionDate)
		if tonight == "" {
			tonight = roundNightOf(e.history[len(e.history)-1], "")
		}
	}
	latest := tonight
	for _, in := range rounds {
		if in.night > latest {
			latest = in.night
		}
	}
	keepHistory, keepDate, keepActive, keepLast := e.history, e.sessionDate, e.activeRoundID, e.lastRoundAt
	keepOvernight, keepTableSig, keepRule := e.overnightDismissedDate, e.tableSwitchDismissedSig, e.ledgerRule
	restore := func() {
		e.history, e.sessionDate, e.activeRoundID, e.lastRoundAt = keepHistory, keepDate, keepActive, keepLast
		e.overnightDismissedDate, e.tableSwitchDismissedSig, e.ledgerRule = keepOvernight, keepTableSig, keepRule
	}
	if len(e.history) > 0 && tonight != "" && latest > tonight {
		e.addNightToArchiveLocked(&af, e.buildArchivedNightLocked())
		archiveChanged = true
		e.clearNightLocked()
	}
	tonight = latest
	byNight := make(map[string][]incoming)
	for _, in := range rounds {
		night := in.night
		if night == "" {
			night = tonight
		}
		byNight[night] = append(byNight[night], in)
	}
	sortByTime := func(list []incoming) []RoundResult {
		sort.SliceStable(list, func(i, j int) bool { return list[i].at < list[j].at })
		out := make([]RoundResult, 0, len(list))
		for _, in := range list {
			out = append(out, in.r)
		}
		return out
	}

	dates := make([]string, 0, len(byNight))
	for d := range byNight {
		if d != tonight {
			dates = append(dates, d)
		}
	}
	sort.Strings(dates)
	for _, d := range dates {
		group := sortByTime(byNight[d])
		curHistory, curDate, curActive, curLast := e.history, e.sessionDate, e.activeRoundID, e.lastRoundAt
		e.history, e.sessionDate = group, d
		e.renumberHistoryLocked()
		night := e.buildArchivedNightLocked()
		e.history, e.sessionDate, e.activeRoundID, e.lastRoundAt = curHistory, curDate, curActive, curLast
		e.addNightToArchiveLocked(&af, night)
		res.ArchivedRounds += len(group)
		archiveChanged = true
	}

	if add := byNight[tonight]; len(add) > 0 {
		all := make([]incoming, 0, len(e.history)+len(add))
		var lastAt int64
		for i, r := range e.history {
			at := r.PlayedAtMs
			if at <= 0 {
				at = lastAt + int64(i+1)
			} else {
				lastAt = at
			}
			all = append(all, incoming{r: r, at: at})
		}
		all = append(all, add...)
		e.history = sortByTime(all)
		e.nightEmptied = false
		e.sessionDate = tonight
		last := e.history[len(e.history)-1]
		e.activeRoundID = last.ID
		e.lastRoundAt = last.CreatedAt
		res.TonightRounds += len(add)
	}
	if !res.Changed() && !ruleChanged && !memoriesChanged {
		return res, nil
	}
	if res.Changed() || ruleChanged {
		e.renumberHistoryLocked()
	}

	if archiveChanged {
		if err := e.writeArchiveLocked(af); err != nil {
			restore()
			e.refreshLedgerLocked()
			return AbsorbResult{}, err
		}
	}
	e.persistLocked()
	return res, nil
}

// CopyResult tells what CopyWorkspaceIfAbsent copied.
type CopyResult struct {
	Rounds int // games of the copied current night
	Nights int // nights of the copied 「按日期」 archive
	Copied bool
}

// CopyWorkspaceIfAbsent copies a whole ledger workspace (tonight's session with its room roster,
// groups, side games and settings, plus its archive) to a destination that does not exist yet.
// Files that cannot be parsed are not copied. The source files are never modified.
func CopyWorkspaceIfAbsent(srcSessionPath, srcArchivePath, dstSessionPath, dstArchivePath string) (CopyResult, error) {
	var res CopyResult
	copyOne := func(src, dst string, into any) error {
		if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
			return nil
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			return nil
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			return nil
		}
		if json.Unmarshal(raw, into) != nil {
			return nil
		}
		if err := AtomicWriteFile(dst, raw, 0o600); err != nil {
			return err
		}
		res.Copied = true
		return nil
	}
	var ps persistedSession
	if err := copyOne(srcSessionPath, dstSessionPath, &ps); err != nil {
		return res, err
	}
	var af archiveFile
	if err := copyOne(srcArchivePath, dstArchivePath, &af); err != nil {
		return res, err
	}
	res.Rounds, res.Nights = len(ps.History), len(af.Nights)
	return res, nil
}

// renumberHistoryLocked numbers tonight's games 1..n in order and refreshes their entries and texts.
func (e *Engine) renumberHistoryLocked() {
	for i := range e.history {
		e.history[i].RoundNumber = i + 1
		if e.history[i].IsRemake {
			e.history[i].ReportText = fmt.Sprintf("【海克斯大乱斗 · 第 %d 局】重开作废（不计胜场，个人系数保留）", i+1)
		}
	}
	e.refreshLedgerLocked()
}

// absorbMemoriesLocked adds another workspace's factors, nicknames and crew memories where this one
// has none, so people keep their factor and name after their account's ledger is folded in.
// Reports whether any memory map changed.
func (e *Engine) absorbMemoriesLocked(ps persistedSession) bool {
	changed := false
	for k, v := range ps.FactorMemory {
		if _, ok := e.factorMemory[k]; !ok {
			e.factorMemory[k] = v
			changed = true
		}
	}
	for k, v := range ps.AliasMemory {
		if _, ok := e.aliasMemory[k]; !ok && strings.TrimSpace(v) != "" {
			e.aliasMemory[k] = v
			changed = true
			if e.remarksPath != "" && IsSharedAliasKey(k) {
				e.remarksDirty = true // shared nicknames live in remarks.json
			}
		}
	}
	for k, v := range ps.ExcludedMemory {
		if v {
			if _, ok := e.excludedMemory[k]; !ok {
				e.excludedMemory[k] = true
				changed = true
			}
		}
	}
	for k, v := range ps.KnownCrew {
		if _, ok := e.knownCrew[k]; !ok {
			e.knownCrew[k] = v
			changed = true
		}
	}
	return changed
}

// roundNightOf is the gaming night a settled game belongs to.
func roundNightOf(r RoundResult, fallback string) string {
	if d := strings.TrimSpace(r.SessionDate); d != "" {
		return d
	}
	if r.PlayedAtMs > 0 {
		return gameNightDate(time.UnixMilli(r.PlayedAtMs))
	}
	return strings.TrimSpace(fallback)
}

// roundAbsorbKey identifies a settled game across workspaces: the client game id, else its round id.
func roundAbsorbKey(r RoundResult) string {
	if g := strings.TrimSpace(r.GameID); g != "" {
		return "g:" + g
	}
	if r.ID != "" {
		return "r:" + r.ID
	}
	return "h:" + shortHash(fmt.Sprintf("%s|%s|%d|%s", r.SessionDate, r.CreatedAt, r.RoundNumber, r.ReportText))
}

// archivedNightKey identifies a saved night independent of its archive id, so a copy of the same
// night (e.g. claimed into an account folder) is recognised.
func archivedNightKey(n ArchivedNight) string {
	people := make([]string, 0, len(n.People))
	for _, p := range n.People {
		people = append(people, fmt.Sprintf("%s=%d/%d", p.Key, p.Games, p.Net))
	}
	sort.Strings(people)
	games := make([]string, 0, len(n.Games))
	for _, g := range n.Games {
		games = append(games, fmt.Sprintf("%s@%s", g.GameID, g.CreatedAt))
	}
	return "n:" + shortHash(fmt.Sprintf("%s|%d|%d|%s|%s", n.Date, n.Rounds, n.Remakes, strings.Join(people, ","), strings.Join(games, ",")))
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
