package damage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
)

func mergeTestGame(t *testing.T, e *Engine, gameID string, a, b int) {
	t.Helper()
	if _, err := e.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:    "lcu",
		GameID:    gameID,
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-me", SummonerName: "我", Damage: a},
			{PUUID: "puuid-mate", SummonerName: "车友", Damage: b},
		},
	}); err != nil {
		t.Fatalf("ingest %s: %v", gameID, err)
	}
}

func atNight(day int) func() time.Time {
	return func() time.Time { return time.Date(2026, 12, day, 21, 0, 0, 0, time.Local) }
}

func TestAbsorbWorkspacesMergesWithoutDuplicatesAndRollsOlderNight(t *testing.T) {
	dir := t.TempDir()
	dstPath := filepath.Join(dir, "shared", "damage_session.json")
	srcPath := filepath.Join(dir, "acct", "damage_session.json")

	// Shared ledger: one game on the 11th, not archived yet.
	dst := NewEngine(dstPath)
	dst.SetNowFunc(atNight(11))
	_ = dst.SetMode(ModeSolo)
	mergeTestGame(t, dst, "G11", 50000, 30000)

	// An account's own ledger: an archived night on the 10th, a copy of G11 (archived when the
	// 12th began) and a game on the 12th that is still its current night.
	src := NewEngine(srcPath)
	_ = src.SetMode(ModeSolo)
	src.SetNowFunc(atNight(10))
	mergeTestGame(t, src, "G10", 40000, 20000)
	src.SetNowFunc(atNight(11))
	mergeTestGame(t, src, "G11", 50000, 30000)
	src.SetNowFunc(atNight(12))
	mergeTestGame(t, src, "G12", 10000, 60000)

	sources := []WorkspaceSource{{SessionPath: srcPath, ArchivePath: filepath.Join(filepath.Dir(srcPath), archiveFileName)}}
	res, err := AbsorbWorkspaces(dstPath, "", sources, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if res.TonightRounds != 1 || res.Nights != 1 || res.ArchivedRounds != 0 {
		t.Fatalf("unexpected merge result %+v", res)
	}

	merged := NewEngine(dstPath)
	snap := merged.Snapshot()
	if len(snap.History) != 1 || snap.History[0].GameID != "G12" || snap.History[0].RoundNumber != 1 {
		t.Fatalf("the latest night (12th) must become the current one with only G12, got %+v", snap.History)
	}
	view, err := merged.ArchiveView()
	if err != nil {
		t.Fatal(err)
	}
	games := map[string]int{}
	for _, n := range view.Nights {
		for _, g := range n.Games {
			games[g.GameID]++
		}
	}
	if len(view.Nights) != 2 || games["G10"] != 1 || games["G11"] != 1 || games["G12"] != 0 {
		t.Fatalf("expected the 10th and 11th archived once each, got %d nights, games %v", len(view.Nights), games)
	}

	// Merging again changes nothing, with or without the remembered keys.
	again, err := AbsorbWorkspaces(dstPath, "", sources, nil, time.Time{})
	if err != nil || again.Changed() {
		t.Fatalf("second merge must be a no-op, got %+v err=%v", again, err)
	}
	absorbed := map[string]bool{}
	for _, k := range res.Keys {
		absorbed[k] = true
	}
	// A game deleted from the shared ledger never comes back once it was merged.
	if _, err := merged.DeleteRound(snap.History[0].ID); err != nil {
		t.Fatal(err)
	}
	third, err := AbsorbWorkspaces(dstPath, "", sources, absorbed, time.Time{})
	if err != nil || third.Changed() {
		t.Fatalf("a deleted game must not be merged back, got %+v err=%v", third, err)
	}
	if n := len(NewEngine(dstPath).Snapshot().History); n != 0 {
		t.Fatalf("expected the deleted game to stay deleted, got %d games", n)
	}
}

func TestAbsorbWorkspacesKeepsTheMostRecentlyUsedScoringRule(t *testing.T) {
	dir := t.TempDir()
	dstPath := filepath.Join(dir, "shared", "damage_session.json")
	srcPath := filepath.Join(dir, "acct", "damage_session.json")
	srcArchive := filepath.Join(filepath.Dir(srcPath), archiveFileName)

	dst := NewEngine(dstPath)
	dst.SetNowFunc(atNight(15))
	_ = dst.SetMode(ModeSolo)
	mergeTestGame(t, dst, "OLD", 30000, 20000)

	// Played later on an account's own ledger, after switching the unit to 鸡.
	src := NewEngine(srcPath)
	src.SetNowFunc(atNight(15))
	_ = src.SetMode(ModeSolo)
	rule := DefaultLedgerRule()
	rule.Unit = "鸡"
	src.SetLedgerRule(rule)
	src.SetNowFunc(func() time.Time { return time.Date(2026, 12, 15, 23, 30, 0, 0, time.Local) })
	mergeTestGame(t, src, "NEW", 20000, 40000)

	if _, err := AbsorbWorkspaces(dstPath, "", []WorkspaceSource{{SessionPath: srcPath, ArchivePath: srcArchive}}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := NewEngine(dstPath).LedgerRule().Unit; got != "鸡" {
		t.Fatalf("the unit used for the latest games must be kept, got %q", got)
	}

	// An older account ledger does not override what the shared one uses now.
	dst2 := NewEngine(dstPath)
	rule.Unit = "羊"
	dst2.SetLedgerRule(rule)
	dst2.SetNowFunc(atNight(16))
	mergeTestGame(t, dst2, "LATEST", 30000, 10000)
	if _, err := AbsorbWorkspaces(dstPath, "", []WorkspaceSource{{SessionPath: srcPath, ArchivePath: srcArchive}}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := NewEngine(dstPath).LedgerRule().Unit; got != "羊" {
		t.Fatalf("an older ledger must not change the current unit, got %q", got)
	}
}

func TestCopyWorkspaceIfAbsentNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "damage_session.json")
	src := NewEngine(srcPath)
	_ = src.SetMode(ModeSolo)
	mergeTestGame(t, src, "OLD1", 30000, 20000)

	dstPath := filepath.Join(dir, "accounts", "_manual", "damage_session.json")
	copied, err := CopyWorkspaceIfAbsent(srcPath, filepath.Join(dir, archiveFileName), dstPath, filepath.Join(filepath.Dir(dstPath), archiveFileName))
	if err != nil || !copied.Copied || copied.Rounds != 1 {
		t.Fatalf("expected the old save with 1 game to be copied, got %+v err=%v", copied, err)
	}
	if h := NewEngine(dstPath).Snapshot().History; len(h) != 1 || h[0].GameID != "OLD1" {
		t.Fatalf("copied ledger must hold OLD1, got %+v", h)
	}
	before, _ := os.ReadFile(dstPath)
	mergeTestGame(t, src, "OLD2", 30000, 20000)
	copied, err = CopyWorkspaceIfAbsent(srcPath, "", dstPath, "")
	if err != nil || copied.Copied {
		t.Fatalf("an existing ledger must never be overwritten, copied=%v err=%v", copied, err)
	}
	after, _ := os.ReadFile(dstPath)
	if string(before) != string(after) {
		t.Fatal("existing ledger file changed")
	}
}
