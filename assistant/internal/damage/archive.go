package damage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The archive keeps every finished night by date, so 「开启今晚新局」 and the automatic start of a new
// night never throw a ledger away. It is small on purpose: per night the per-person totals, the
// transfers and a compact line per game (~1 KB per game).

const archiveFileName = "damage_archive.json"

// ArchivedPerson is one person's totals for one night.
type ArchivedPerson struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Games    int    `json:"games"`
	Wins     int    `json:"wins"`
	Net      int    `json:"net"`
	TotalRaw int64  `json:"totalRaw"`
	MaxRaw   int    `json:"maxRaw"`
}

// ArchivedRoundPlayer is one counted player of an archived game.
type ArchivedRoundPlayer struct {
	Name         string `json:"name"`
	ChampionName string `json:"championName,omitempty"`
	RawDamage    int    `json:"rawDamage"`
	Group        string `json:"group,omitempty"`
}

// ArchivedRound is the compact record of one game.
type ArchivedRound struct {
	RoundNumber int                   `json:"roundNumber"`
	GameID      string                `json:"gameId,omitempty"`
	CreatedAt   string                `json:"createdAt"`
	PlayedAtMs  int64                 `json:"playedAtMs,omitempty"`
	DurationSec int                   `json:"durationSec,omitempty"`
	Mode        Mode                  `json:"mode"`
	QueueName   string                `json:"queueName,omitempty"`
	IsRemake    bool                  `json:"isRemake,omitempty"`
	Winners     []string              `json:"winners,omitempty"`
	Players     []ArchivedRoundPlayer `json:"players,omitempty"`
	Ledger      []LedgerLine          `json:"ledger,omitempty"`
	LedgerNote  string                `json:"ledgerNote,omitempty"`
}

// ArchivedNight is one archived gaming table/session (grouped by date; distinct crews or
// widely separated sessions on the same date stay separate tables so settlements never mix).
type ArchivedNight struct {
	ID         string           `json:"id,omitempty"`         // unique table archive key (e.g. "2026-11-21" or "2026-11-21#2")
	Date       string           `json:"date"`                 // gaming-night date (00:00-05:59 belongs to the evening before)
	TableLabel string           `json:"tableLabel,omitempty"` // e.g. "07:15–08:21" or "16:26–19:10"
	StartTime  string           `json:"startTime,omitempty"`
	EndTime    string           `json:"endTime,omitempty"`
	StartMs    int64            `json:"startMs,omitempty"`
	EndMs      int64            `json:"endMs,omitempty"`
	ArchivedAt string           `json:"archivedAt"`
	Unit       string           `json:"unit"`
	Rounds     int              `json:"rounds"`
	Remakes    int              `json:"remakes"`
	People     []ArchivedPerson `json:"people"`
	Transfers  []LedgerTransfer `json:"transfers"`
	Games      []ArchivedRound  `json:"games,omitempty"`
}

type archiveFile struct {
	Version int             `json:"version"`
	Nights  []ArchivedNight `json:"nights"`
}

// ArchiveTotal is one person's totals over every archived night plus tonight.
type ArchiveTotal struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Nights int    `json:"nights"`
	Games  int    `json:"games"`
	Wins   int    `json:"wins"`
	Net    int    `json:"net"`
}

// ArchiveView is what the 「按日期」 view shows: nights newest first, and all-time totals.
type ArchiveView struct {
	Instance string          `json:"instance,omitempty"`
	Rev      uint64          `json:"rev,omitempty"`
	Unit     string          `json:"unit"`
	Nights   []ArchivedNight `json:"nights"`
	Totals   []ArchiveTotal  `json:"totals"`
}

func (e *Engine) archivePathLocked() string {
	if e.storagePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(e.storagePath), archiveFileName)
}

func (e *Engine) readArchiveLocked() (archiveFile, error) {
	af := archiveFile{Version: 1}
	path := e.archivePathLocked()
	if path == "" {
		return af, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return af, nil
	}
	if err != nil {
		return af, err
	}
	if err := json.Unmarshal(raw, &af); err != nil {
		return af, fmt.Errorf("按日期记录文件已损坏：%w", err)
	}
	return af, nil
}

// archivedGameDateLocked tells whether a client game is already saved in 「按日期」 (the night was
// ended, then the same game was read again) and on which night, so it is never counted twice.
func (e *Engine) archivedGameDateLocked(gameID string) (string, bool) {
	gameID = strings.TrimSpace(gameID)
	if gameID == "" || e.isDemo {
		return "", false
	}
	af, err := e.readArchiveLocked()
	if err != nil {
		return "", false // a broken archive file must never stop a game from being recorded
	}
	for _, n := range af.Nights {
		for _, g := range n.Games {
			if g.GameID == gameID {
				return n.Date, true
			}
		}
	}
	return "", false
}

// ArchivedGameDate reports the night a client game was saved to in 「按日期」, if it was.
func (e *Engine) ArchivedGameDate(gameID string) (string, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.archivedGameDateLocked(gameID)
}

func (e *Engine) writeArchiveLocked(af archiveFile) error {
	path := e.archivePathLocked()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	sort.SliceStable(af.Nights, func(i, j int) bool {
		if af.Nights[i].Date != af.Nights[j].Date {
			return af.Nights[i].Date > af.Nights[j].Date
		}
		if af.Nights[i].EndMs != af.Nights[j].EndMs {
			return af.Nights[i].EndMs > af.Nights[j].EndMs
		}
		return af.Nights[i].ArchivedAt > af.Nights[j].ArchivedAt
	})
	raw, err := json.MarshalIndent(af, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(path, raw, 0o600)
}

// buildArchivedNightLocked summarizes tonight's games for the archive.
func (e *Engine) buildArchivedNightLocked() ArchivedNight {
	date := e.sessionDate
	if date == "" {
		for i := len(e.history) - 1; i >= 0 && date == ""; i-- {
			date = strings.TrimSpace(e.history[i].SessionDate)
		}
	}
	if date == "" {
		date = e.todayDateStr()
	}
	nl := e.computeNightLedgerLocked()
	var minStartMs, maxEndMs int64
	for _, r := range e.history {
		if r.PlayedAtMs > 0 {
			if minStartMs == 0 || r.PlayedAtMs < minStartMs {
				minStartMs = r.PlayedAtMs
			}
			endMs := r.PlayedAtMs + int64(r.DurationSec)*1000
			if endMs > maxEndMs {
				maxEndMs = endMs
			}
		}
	}
	startTime, endTime, tableLabel := "", "", ""
	if minStartMs > 0 && maxEndMs > 0 {
		startTime = time.UnixMilli(minStartMs).Local().Format("15:04")
		endTime = time.UnixMilli(maxEndMs).Local().Format("15:04")
		if startTime == endTime {
			tableLabel = startTime
		} else {
			tableLabel = startTime + "–" + endTime
		}
	} else if len(e.history) > 0 {
		firstAt := strings.TrimSpace(e.history[0].CreatedAt)
		lastAt := strings.TrimSpace(e.history[len(e.history)-1].CreatedAt)
		startTime, endTime = firstAt, lastAt
		if firstAt != "" && lastAt != "" && firstAt != lastAt {
			tableLabel = firstAt + "–" + lastAt
		} else {
			tableLabel = lastAt
		}
	}
	night := ArchivedNight{
		ID:         date,
		Date:       date,
		TableLabel: tableLabel,
		StartTime:  startTime,
		EndTime:    endTime,
		StartMs:    minStartMs,
		EndMs:      maxEndMs,
		ArchivedAt: e.now().Format(time.RFC3339),
		Unit:       e.ledgerRule.Unit,
		Transfers:  nl.Transfers,
	}
	remarked := e.remarkedNamesLocked()
	people := make(map[string]*ArchivedPerson)
	order := make([]string, 0, 8)
	person := func(sp SettledPlayer, blocked map[string]bool) *ArchivedPerson {
		k := personKeyWithRemarks(sp, remarked, blocked)
		p, ok := people[k]
		if !ok {
			p = &ArchivedPerson{Key: k}
			people[k] = p
			order = append(order, k)
		}
		p.Name = sp.Name
		return p
	}
	for _, r := range e.history {
		ar := ArchivedRound{
			RoundNumber: r.RoundNumber,
			GameID:      r.GameID,
			CreatedAt:   r.CreatedAt,
			PlayedAtMs:  r.PlayedAtMs,
			DurationSec: r.DurationSec,
			Mode:        r.Mode,
			QueueName:   r.QueueName,
			IsRemake:    r.IsRemake,
			Winners:     r.WinnerLabels,
			Ledger:      r.Ledger,
			LedgerNote:  r.LedgerNote,
		}
		if r.IsRemake {
			night.Remakes++
			night.Games = append(night.Games, ar)
			continue
		}
		night.Rounds++
		blocked := roundRemarkCollisions(r, remarked)
		for _, g := range r.Groups {
			for _, sp := range g.Players {
				p := person(sp, blocked)
				p.Games++
				if len(r.Groups) >= 2 && g.IsWinner {
					p.Wins++
				}
				p.TotalRaw += int64(sp.RawDamage)
				if sp.RawDamage > p.MaxRaw {
					p.MaxRaw = sp.RawDamage
				}
				ar.Players = append(ar.Players, ArchivedRoundPlayer{
					Name: sp.Name, ChampionName: sp.ChampionName, RawDamage: sp.RawDamage, Group: g.Label,
				})
			}
		}
		for _, sp := range r.OutsidePlayers {
			p := person(sp, blocked)
			p.Games++
			p.TotalRaw += int64(sp.RawDamage)
			if sp.RawDamage > p.MaxRaw {
				p.MaxRaw = sp.RawDamage
			}
			ar.Players = append(ar.Players, ArchivedRoundPlayer{
				Name: sp.Name, ChampionName: sp.ChampionName, RawDamage: sp.RawDamage, Group: "场外",
			})
		}
		night.Games = append(night.Games, ar)
	}
	for _, b := range nl.Balances {
		p, ok := people[b.Key]
		if !ok {
			p = &ArchivedPerson{Key: b.Key, Name: b.Name}
			people[b.Key] = p
			order = append(order, b.Key)
		}
		p.Net = b.Net
	}
	for _, k := range order {
		night.People = append(night.People, *people[k])
	}
	sortArchivedPeople(night.People)
	return night
}

func sortArchivedPeople(people []ArchivedPerson) {
	sort.SliceStable(people, func(i, j int) bool {
		if people[i].Net != people[j].Net {
			return people[i].Net > people[j].Net
		}
		return people[i].Wins > people[j].Wins
	})
}

// mergeNights folds a second save of the same table (e.g. cleared twice with the same crew shortly after)
// into the first one.
func mergeNights(a, b ArchivedNight) ArchivedNight {
	out := a
	out.ArchivedAt = b.ArchivedAt
	if b.Unit != "" {
		out.Unit = b.Unit
	}
	if b.StartMs > 0 && (out.StartMs == 0 || b.StartMs < out.StartMs) {
		out.StartMs = b.StartMs
		out.StartTime = b.StartTime
	}
	if b.EndMs > out.EndMs {
		out.EndMs = b.EndMs
		out.EndTime = b.EndTime
	}
	if out.StartTime != "" && out.EndTime != "" {
		if out.StartTime == out.EndTime {
			out.TableLabel = out.StartTime
		} else {
			out.TableLabel = out.StartTime + "–" + out.EndTime
		}
	}
	out.Rounds += b.Rounds
	out.Remakes += b.Remakes
	offset := len(out.Games)
	for _, g := range b.Games {
		g.RoundNumber += offset
		out.Games = append(out.Games, g)
	}
	byKey := make(map[string]int, len(out.People))
	people := append([]ArchivedPerson(nil), out.People...)
	for i, p := range people {
		byKey[p.Key] = i
	}
	for _, p := range b.People {
		if i, ok := byKey[p.Key]; ok {
			q := &people[i]
			q.Name = p.Name
			q.Games += p.Games
			q.Wins += p.Wins
			q.Net += p.Net
			q.TotalRaw += p.TotalRaw
			if p.MaxRaw > q.MaxRaw {
				q.MaxRaw = p.MaxRaw
			}
			continue
		}
		byKey[p.Key] = len(people)
		people = append(people, p)
	}
	sortArchivedPeople(people)
	out.People = people
	balances := make([]LedgerBalance, 0, len(people))
	for _, p := range people {
		balances = append(balances, LedgerBalance{Key: p.Key, Name: p.Name, Games: p.Games, Net: p.Net})
	}
	out.Transfers = settleBalances(balances)
	return out
}

// sameTableForArchive decides whether two same-date saves belong to the SAME table (so they merge,
// e.g. same crew continuing 90 minutes later) or are TWO DISTINCT tables on the same day (e.g. a
// morning crew and an afternoon crew with different people or >2.5h gap, kept separate so transfers
// never cross between people who never played together).
func sameTableForArchive(a, b ArchivedNight) bool {
	if a.Date != b.Date {
		return false
	}
	// Check roster overlap by personKey
	setA := make(map[string]bool, len(a.People))
	for _, p := range a.People {
		if p.Key != "" {
			setA[p.Key] = true
		}
	}
	setB := make(map[string]bool, len(b.People))
	shared := 0
	for _, p := range b.People {
		if p.Key != "" {
			setB[p.Key] = true
			if setA[p.Key] {
				shared++
			}
		}
	}
	union := len(setA) + len(setB) - shared
	if union > 0 {
		jaccard := float64(shared) / float64(union)
		if jaccard < 0.70 {
			return false
		}
	}
	// Check chronological gap if timestamps exist (allow up to 150 minutes for same-crew continuation)
	const maxSameTableGapMs = int64(150 * 60 * 1000)
	if a.EndMs > 0 && b.StartMs > 0 {
		gap := b.StartMs - a.EndMs
		if gap < 0 && b.EndMs > 0 && a.StartMs > 0 {
			gap = a.StartMs - b.EndMs
		}
		if gap > maxSameTableGapMs {
			return false
		}
	}
	return true
}

// archiveNightLocked saves tonight into the archive. If an earlier save on the same gaming date is
// the same table (same crew within 2.5h), they merge; if it is a different table (different crew or
// >2.5h gap), it is saved as an independent table entry so settlements never mix across tables.
// Nothing is written for an empty night or a demo.
func (e *Engine) archiveNightLocked() error {
	if e.isDemo || len(e.history) == 0 {
		return nil
	}
	af, err := e.readArchiveLocked()
	if err != nil {
		return err
	}
	e.addNightToArchiveLocked(&af, e.buildArchivedNightLocked())
	return e.writeArchiveLocked(af)
}

// addNightToArchiveLocked files one night into the archive: an earlier save on the same date by the
// same table (same crew within 2.5h) merges with it, a different table gets its own entry.
func (e *Engine) addNightToArchiveLocked(af *archiveFile, night ArchivedNight) {
	merged := false
	sameDateCount := 0
	usedIDs := make(map[string]bool, len(af.Nights))
	for i := range af.Nights {
		if af.Nights[i].ID == "" {
			af.Nights[i].ID = af.Nights[i].Date
		}
		usedIDs[af.Nights[i].ID] = true
		if af.Nights[i].Date == night.Date {
			sameDateCount++
			if !merged && sameTableForArchive(e.withCurrentRemarksLocked(af.Nights[i]), e.withCurrentRemarksLocked(night)) {
				af.Nights[i] = mergeNights(e.withCurrentRemarksLocked(af.Nights[i]), night)
				merged = true
			}
		}
	}
	if !merged {
		if sameDateCount > 0 || usedIDs[night.ID] {
			for seq := 2; ; seq++ {
				cand := fmt.Sprintf("%s#%d", night.Date, seq)
				if !usedIDs[cand] {
					night.ID = cand
					break
				}
			}
		}
		af.Nights = append(af.Nights, night)
	}
}

// clearNightLocked empties tonight's games (roster, hooks, factors and remarks stay).
func (e *Engine) clearNightLocked() {
	e.history = nil
	e.nightEmptied = false
	e.activeRoundID = ""
	e.sessionDate = ""
	e.lastRoundAt = ""
	e.overnightDismissedDate = ""
	e.tableSwitchDismissedSig = ""
}

// stampRoundPlayedAtLocked records the match's real Unix ms timestamp and formats historical CreatedAt/SessionDate.
func (e *Engine) stampRoundPlayedAtLocked(rr *RoundResult, playedAtMs int64, historical bool) {
	if playedAtMs <= 0 {
		if rr.PlayedAtMs == 0 {
			rr.PlayedAtMs = e.now().UnixMilli()
		}
		return
	}
	rr.PlayedAtMs = playedAtMs
	ts := time.UnixMilli(playedAtMs).Local()
	rr.SessionDate = gameNightDate(ts)
	if historical {
		if rr.SessionDate == e.todayDateStr() {
			rr.CreatedAt = ts.Format("15:04")
		} else {
			rr.CreatedAt = ts.Format("01-02 15:04")
		}
	}
}

// rollNightIfNeededLocked starts a new night when a game settles on a later gaming night than the
// ledger it would join and nobody chose 「继续沿用」 today: the earlier night goes to the archive
// instead of two nights silently mixing. If the archive cannot be written nothing is cleared.
func (e *Engine) rollNightIfNeededLocked() {
	if e.isDemo || len(e.history) == 0 || e.sessionDate == "" {
		return
	}
	today := e.todayDateStr()
	if e.sessionDate >= today || e.overnightDismissedDate == today {
		return
	}
	if err := e.archiveNightLocked(); err != nil {
		return
	}
	e.clearNightLocked()
}

// ArchiveView returns every archived night (newest first) and per-person totals over all of them
// plus tonight's games.
func (e *Engine) ArchiveView() (ArchiveView, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	view := ArchiveView{
		Instance: e.instance,
		Rev:      e.rev,
		Unit:     e.ledgerRule.Unit,
	}
	af, err := e.readArchiveLocked()
	if err != nil {
		return view, err
	}
	nights := make([]ArchivedNight, 0, len(af.Nights))
	for _, n := range af.Nights {
		if n.ID == "" {
			n.ID = n.Date
		}
		nights = append(nights, e.withCurrentRemarksLocked(n))
	}
	sort.SliceStable(nights, func(i, j int) bool {
		if nights[i].Date != nights[j].Date {
			return nights[i].Date > nights[j].Date
		}
		if nights[i].EndMs != nights[j].EndMs {
			return nights[i].EndMs > nights[j].EndMs
		}
		return nights[i].ArchivedAt > nights[j].ArchivedAt
	})
	view.Nights = nights

	totals := make(map[string]*ArchiveTotal)
	order := make([]string, 0, 16)
	nightSeen := make(map[string]bool) // date|person: a night counts once per person
	add := func(date string, p ArchivedPerson) {
		t, ok := totals[p.Key]
		if !ok {
			t = &ArchiveTotal{Key: p.Key}
			totals[p.Key] = t
			order = append(order, p.Key)
		}
		if t.Name == "" {
			t.Name = p.Name
		}
		if k := date + "|" + p.Key; !nightSeen[k] {
			nightSeen[k] = true
			t.Nights++
		}
		t.Games += p.Games
		t.Wins += p.Wins
		t.Net += p.Net
	}
	// Tonight first so the newest name of a person wins.
	if !e.isDemo && len(e.history) > 0 {
		tonight := e.buildArchivedNightLocked()
		for _, p := range tonight.People {
			add(tonight.Date, p)
		}
	}
	for _, n := range nights {
		for _, p := range n.People {
			add(n.Date, p)
		}
	}
	for _, k := range order {
		view.Totals = append(view.Totals, *totals[k])
	}
	sort.SliceStable(view.Totals, func(i, j int) bool {
		if view.Totals[i].Net != view.Totals[j].Net {
			return view.Totals[i].Net > view.Totals[j].Net
		}
		return view.Totals[i].Games > view.Totals[j].Games
	})
	return view, nil
}

// withCurrentRemarksLocked shows an archived night with today's remarks: an account remarked after
// that night (or two accounts given the same remark) gets the remark's name and counts as that
// person, also in earlier nights. The file itself is not changed.
func (e *Engine) withCurrentRemarksLocked(n ArchivedNight) ArchivedNight {
	remarked := e.remarkedNamesLocked()
	rekey := func(key, name string) (string, string) {
		if strings.HasPrefix(key, "puuid:") || strings.HasPrefix(key, "id:") {
			if alias := strings.TrimSpace(e.aliasMemory[key]); alias != "" {
				return "name:" + normName(alias), alias
			}
			if nk := normName(name); nk != "" && remarked[nk] {
				return "name:" + nk, strings.TrimSpace(name)
			}
		}
		return key, name
	}
	changed := false
	people := make([]ArchivedPerson, 0, len(n.People))
	byKey := make(map[string]int, len(n.People))
	for _, p := range n.People {
		k, name := rekey(p.Key, p.Name)
		if k != p.Key || name != p.Name {
			changed = true
		}
		p.Key, p.Name = k, name
		if i, ok := byKey[k]; ok {
			q := &people[i]
			q.Games += p.Games
			q.Wins += p.Wins
			q.Net += p.Net
			q.TotalRaw += p.TotalRaw
			if p.MaxRaw > q.MaxRaw {
				q.MaxRaw = p.MaxRaw
			}
			continue
		}
		byKey[k] = len(people)
		people = append(people, p)
	}
	if !changed {
		return n
	}
	sortArchivedPeople(people)
	out := n
	out.People = people
	balances := make([]LedgerBalance, 0, len(people))
	for _, p := range people {
		balances = append(balances, LedgerBalance{Key: p.Key, Name: p.Name, Games: p.Games, Net: p.Net})
	}
	out.Transfers = settleBalances(balances)
	return out
}

// DeleteArchivedNight removes one archived night/table by ID (e.g. "2026-11-21#2") or Date ("2026-11-21").
func (e *Engine) DeleteArchivedNight(key string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	key = strings.TrimSpace(key)
	af, err := e.readArchiveLocked()
	if err != nil {
		return err
	}
	kept := make([]ArchivedNight, 0, len(af.Nights))
	found := false
	// First try exact ID match so deleting one table on a multi-table day never deletes another table.
	for _, n := range af.Nights {
		nid := n.ID
		if nid == "" {
			nid = n.Date
		}
		if !found && nid == key {
			found = true
			continue
		}
		kept = append(kept, n)
	}
	// Fallback: match by Date if key wasn't an exact ID.
	if !found {
		kept = kept[:0]
		for _, n := range af.Nights {
			if !found && n.Date == key {
				found = true
				continue
			}
			kept = append(kept, n)
		}
	}
	if !found {
		return fmt.Errorf("没有 %s 这场存档记录", key)
	}
	af.Nights = kept
	if err := e.writeArchiveLocked(af); err != nil {
		return err
	}
	e.bumpLocked()
	return nil
}
