package damage

import (
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"hex-aram-assistant/internal/cloud"
)

func TestSnapshotAndRoundReturnDeepCopyIsolation(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage.json"))
	if err := eng.SetManualRoster([]string{"阿乐", "小陈", "大飞", "老王", "小周"}, 0); err != nil {
		t.Fatalf("SetManualRoster: %v", err)
	}
	if err := eng.SetMode(Mode221); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	snap0 := eng.Snapshot()
	inputs := make([]ManualSettlePlayer, 0, len(snap0.Players))
	for i, p := range snap0.Players {
		inputs = append(inputs, ManualSettlePlayer{PlayerID: p.ID, RawDamage: 10000 + i*4000})
	}
	rr, err := eng.SettleManual(ManualSettleInput{QueueName: "海克斯大乱斗", DurationSec: 900, Players: inputs})
	if err != nil {
		t.Fatalf("SettleManual: %v", err)
	}
	// Exclude 1 player so LayoutsBeforeExclude map is populated inside e.history[0]
	exRR, err := eng.ExcludePlayerFromRound(rr.ID, snap0.Players[4].ID)
	if err != nil {
		t.Fatalf("ExcludePlayerFromRound: %v", err)
	}
	if len(exRR.LayoutsBeforeExclude) == 0 {
		t.Fatalf("expected LayoutsBeforeExclude to be populated")
	}

	// Mutate returned RoundResult & Snapshot maps/slices aggressively
	exRR.LayoutsBeforeExclude["corrupted"] = []Group{{ID: "X"}}
	exRR.RawInputs["corrupted"] = ManualSettlePlayer{PlayerID: "corrupted", RawDamage: 999999}
	if len(exRR.Groups) > 0 && len(exRR.Groups[0].Players) > 0 {
		exRR.Groups[0].Players[0].Name = "MUTATED_OUTSIDE"
	}

	snap1 := eng.Snapshot()
	snap1.History[0].LayoutsBeforeExclude["corrupted2"] = []Group{{ID: "Y"}}
	snap1.ActiveRound.RawInputs["corrupted2"] = ManualSettlePlayer{PlayerID: "corrupted2", RawDamage: 888888}
	if len(snap1.ActiveRound.Groups) > 0 && len(snap1.ActiveRound.Groups[0].Players) > 0 {
		snap1.ActiveRound.Groups[0].Players[0].Name = "MUTATED_SNAP"
	}

	// Verify engine internal state is completely untouched
	snap2 := eng.Snapshot()
	if _, exists := snap2.History[0].LayoutsBeforeExclude["corrupted"]; exists {
		t.Fatalf("external mutation leaked into History.LayoutsBeforeExclude")
	}
	if _, exists := snap2.History[0].LayoutsBeforeExclude["corrupted2"]; exists {
		t.Fatalf("snapshot mutation leaked into History.LayoutsBeforeExclude")
	}
	if _, exists := snap2.ActiveRound.RawInputs["corrupted"]; exists {
		t.Fatalf("external mutation leaked into ActiveRound.RawInputs")
	}
	if _, exists := snap2.ActiveRound.RawInputs["corrupted2"]; exists {
		t.Fatalf("snapshot mutation leaked into ActiveRound.RawInputs")
	}
	if len(snap2.ActiveRound.Groups) > 0 && len(snap2.ActiveRound.Groups[0].Players) > 0 {
		gotName := snap2.ActiveRound.Groups[0].Players[0].Name
		if gotName == "MUTATED_OUTSIDE" || gotName == "MUTATED_SNAP" {
			t.Fatalf("external mutation leaked into ActiveRound.Groups[0].Players[0].Name: %s", gotName)
		}
	}
}

func TestSnapshotConcurrentMarshalDuringMutations(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage.json"))
	if err := eng.SetManualRoster([]string{"阿乐", "小陈", "大飞", "老王", "小周"}, 0); err != nil {
		t.Fatalf("SetManualRoster: %v", err)
	}
	snap0 := eng.Snapshot()
	inputs := make([]ManualSettlePlayer, 0, len(snap0.Players))
	for i, p := range snap0.Players {
		inputs = append(inputs, ManualSettlePlayer{PlayerID: p.ID, RawDamage: 12000 + i*3500})
	}
	rr, err := eng.SettleManual(ManualSettleInput{QueueName: "海克斯大乱斗", DurationSec: 880, Players: inputs})
	if err != nil {
		t.Fatalf("SettleManual: %v", err)
	}
	p0 := snap0.Players[0].ID
	p1 := snap0.Players[1].ID
	p4 := snap0.Players[4].ID

	// Concurrent snapshot + JSON marshal (which iterates RoundResult maps & slices)
	// while mutating e.history[0] in place — must NEVER trigger fatal concurrent map iteration/write.
	var wg sync.WaitGroup
	stopCh := make(chan struct{})
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopCh:
					return
				default:
					snap := eng.Snapshot()
					if _, err := json.Marshal(snap); err != nil {
						t.Errorf("json.Marshal(Snapshot) failed: %v", err)
						return
					}
				}
			}
		}()
	}

	for iter := 0; iter < 30; iter++ {
		if _, err := eng.ExcludePlayerFromRound(rr.ID, p4); err != nil {
			t.Fatalf("iter %d ExcludePlayerFromRound: %v", iter, err)
		}
		if _, err := eng.RestorePlayerToRound(rr.ID, p4); err != nil {
			t.Fatalf("iter %d RestorePlayerToRound: %v", iter, err)
		}
		hRR, err := eng.AddRoundHook(rr.ID, p0, p1, 100, 150, false, true, "stress")
		if err != nil {
			t.Fatalf("iter %d AddRoundHook: %v", iter, err)
		}
		if len(hRR.HookResults) > 0 {
			if _, err := eng.DeleteRoundHook(rr.ID, hRR.HookResults[0].HookID); err != nil {
				t.Fatalf("iter %d DeleteRoundHook: %v", iter, err)
			}
		}
		rule := DefaultLedgerRule()
		if iter%2 == 0 {
			rule.SoloMode = SoloPayoutHeadTail
		} else {
			rule.SoloMode = SoloPayoutGrab1
		}
		eng.SetLedgerRule(rule)
	}
	close(stopCh)
	wg.Wait()
}

func TestDeleteArchivedNightBumpsRevAndChangeChannel(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage.json"))
	if err := eng.SetManualRoster([]string{"阿乐", "小陈", "大飞"}, 0); err != nil {
		t.Fatalf("SetManualRoster: %v", err)
	}
	snap := eng.Snapshot()
	if _, err := eng.SettleManual(ManualSettleInput{
		QueueName:   "海克斯大乱斗",
		DurationSec: 800,
		Players: []ManualSettlePlayer{
			{PlayerID: snap.Players[0].ID, RawDamage: 30000},
			{PlayerID: snap.Players[1].ID, RawDamage: 20000},
			{PlayerID: snap.Players[2].ID, RawDamage: 10000},
		},
	}); err != nil {
		t.Fatalf("SettleManual: %v", err)
	}
	eng.ResetTonight()

	view, err := eng.ArchiveView()
	if err != nil || len(view.Nights) != 1 {
		t.Fatalf("expected 1 archived night, got %d (err=%v)", len(view.Nights), err)
	}
	// Drain any pending change notification
	select {
	case <-eng.Changes():
	default:
	}
	revBefore := eng.Rev()
	key := view.Nights[0].ID
	if key == "" {
		key = view.Nights[0].Date
	}
	if err := eng.DeleteArchivedNight(key); err != nil {
		t.Fatalf("DeleteArchivedNight: %v", err)
	}
	if eng.Rev() <= revBefore {
		t.Fatalf("expected DeleteArchivedNight to bump Rev (before=%d after=%d)", revBefore, eng.Rev())
	}
	select {
	case <-eng.Changes():
	default:
		t.Fatalf("expected DeleteArchivedNight to notify Changes() channel")
	}
}

func TestNightEmptiedResetsWhenNewRoundAdded(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage.json"))
	if err := eng.SetManualRoster([]string{"阿乐", "小陈", "大飞"}, 0); err != nil {
		t.Fatalf("SetManualRoster: %v", err)
	}
	snap := eng.Snapshot()
	r1, err := eng.SettleManual(ManualSettleInput{
		QueueName:   "海克斯大乱斗",
		DurationSec: 800,
		Players: []ManualSettlePlayer{
			{PlayerID: snap.Players[0].ID, RawDamage: 30000},
			{PlayerID: snap.Players[1].ID, RawDamage: 20000},
			{PlayerID: snap.Players[2].ID, RawDamage: 10000},
		},
	})
	if err != nil {
		t.Fatalf("SettleManual r1: %v", err)
	}
	if _, err := eng.DeleteRound(r1.ID); err != nil {
		t.Fatalf("DeleteRound: %v", err)
	}
	board, hasGames, cleared := eng.NightBoard()
	if hasGames || !cleared || !board.Cleared {
		t.Fatalf("expected cleared night board after deleting last round, got hasGames=%v cleared=%v", hasGames, cleared)
	}

	// Add a new round via ApplyMatchIngest and verify nightEmptied is cleared cleanly
	_, err = eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_NEW_AFTER_EMPTY",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 850,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "阿乐", Damage: 32000},
			{SummonerName: "小陈", Damage: 22000},
			{SummonerName: "大飞", Damage: 12000},
		},
	})
	if err != nil {
		t.Fatalf("ApplyMatchIngest: %v", err)
	}
	board2, hasGames2, cleared2 := eng.NightBoard()
	if !hasGames2 || cleared2 || board2.Cleared {
		t.Fatalf("expected active non-cleared night board after new round, got hasGames=%v cleared=%v board.Cleared=%v", hasGames2, cleared2, board2.Cleared)
	}
	if eng.nightEmptied {
		t.Fatalf("expected eng.nightEmptied to be false after adding a new round")
	}
}
