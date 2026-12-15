package damage

import (
	"path/filepath"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

// Two different tables on the SAME calendar day (e.g. morning crew + afternoon crew) must archive
// separately with independent settlements so people who never sat at the same table never transfer to each other.
func TestSameDayDifferentTablesArchiveSeparatelyWithoutCrossTransfers(t *testing.T) {
	dir := t.TempDir()
	eng := NewEngine(filepath.Join(dir, "session.json"))
	morning := time.Date(2026, 11, 21, 7, 30, 0, 0, time.Local)
	afternoon := time.Date(2026, 11, 21, 16, 30, 0, 0, time.Local)

	// Table 1 (Morning): Kirito loses (-2) to Me (+1) and 720 (+1)
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "MRN_G1", QueueName: "海克斯大乱斗", GameDurationSec: 900, MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "眼泪成诗", Damage: 40000},
			{PUUID: "pu-720", SummonerName: "召唤师72050", Damage: 35000},
			{PUUID: "pu-kiri", SummonerName: "Kirito", Damage: 10000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: morning.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}

	// Table 2 (Afternoon, same day 2026-11-21, 9 hours later, different 3rd player 汉堡):
	// Me loses (-2) to 720 (+1) and 汉堡 (+1)
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "AFT_G1", QueueName: "海克斯大乱斗", GameDurationSec: 960, MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "眼泪成诗", Damage: 15000},
			{PUUID: "pu-720", SummonerName: "召唤师72050", Damage: 30000},
			{PUUID: "pu-burg", SummonerName: "最喜欢汉堡了", Damage: 50000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: afternoon.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}

	view, err := eng.ArchiveView()
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Nights) != 2 {
		t.Fatalf("expected 2 independent archived tables on 2026-11-21, got %d: %+v", len(view.Nights), view.Nights)
	}
	// Verify zero cross-table transfers (Kirito must NEVER transfer to 最喜欢汉堡了!)
	for _, n := range view.Nights {
		for _, tr := range n.Transfers {
			if (tr.FromName == "Kirito" && tr.ToName == "最喜欢汉堡了") || (tr.FromName == "最喜欢汉堡了" && tr.ToName == "Kirito") {
				t.Fatalf("cross-table transfer detected between people who never played together: %+v", tr)
			}
		}
	}
	// Verify deleting ONLY the second table leaves the first intact
	delID := view.Nights[0].ID
	if err := eng.DeleteArchivedNight(delID); err != nil {
		t.Fatalf("DeleteArchivedNight(%s) failed: %v", delID, err)
	}
	view2, _ := eng.ArchiveView()
	if len(view2.Nights) != 1 || view2.Nights[0].ID == delID {
		t.Fatalf("expected 1 remaining table after deleting %s, got %+v", delID, view2.Nights)
	}
}

func TestSameDayTableSwitchPromptAndDismiss(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "switch.json"))
	now := time.Date(2026, 11, 21, 8, 20, 0, 0, time.Local)
	eng.SetNowFunc(func() time.Time { return now })

	// Play morning table with {me, 720, lua, kiri, grape}
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", DisplayName: "眼泪成诗", IsLeader: true},
			{PUUID: "pu-720", DisplayName: "召唤师72050"},
			{PUUID: "pu-lua", DisplayName: "LUA"},
			{PUUID: "pu-kiri", DisplayName: "Kirito"},
			{PUUID: "pu-grape", DisplayName: "葡萄小果汁儿丶"},
		},
	})
	if _, err := eng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "SW_1", MatchOutcome: "win", GameDurationSec: 900,
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "眼泪成诗", Damage: 35000},
			{PUUID: "pu-720", SummonerName: "召唤师72050", Damage: 32000},
			{PUUID: "pu-lua", SummonerName: "LUA", Damage: 31000},
			{PUUID: "pu-kiri", SummonerName: "Kirito", Damage: 28000},
			{PUUID: "pu-grape", SummonerName: "葡萄小果汁儿丶", Damage: 25000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Same crew 5 minutes later -> NO table switch prompt
	now = now.Add(5 * time.Minute)
	if ts := eng.Snapshot().TableSwitch; ts != nil {
		t.Fatalf("same crew 5m later must not trigger TableSwitch, got %+v", ts)
	}

	// 1-person sub 5 minutes later (4/5 same, Jaccard=4/6=0.67 >= 0.50) -> NO false table switch prompt
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", DisplayName: "眼泪成诗", IsLeader: true},
			{PUUID: "pu-720", DisplayName: "召唤师72050"},
			{PUUID: "pu-lua", DisplayName: "LUA"},
			{PUUID: "pu-kiri", DisplayName: "Kirito"},
			{PUUID: "pu-sub1", DisplayName: "替补一号"},
		},
	})
	if ts := eng.Snapshot().TableSwitch; ts != nil {
		t.Fatalf("single-player substitute 5m later must not trigger TableSwitch, got %+v", ts)
	}

	// Afternoon crew 8 hours later with 2 swapped teammates -> MUST trigger TableSwitch!
	now = time.Date(2026, 11, 21, 16, 25, 0, 0, time.Local)
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", DisplayName: "眼泪成诗", IsLeader: true},
			{PUUID: "pu-720", DisplayName: "召唤师72050"},
			{PUUID: "pu-lua", DisplayName: "LUA"},
			{PUUID: "pu-burg", DisplayName: "最喜欢汉堡了"},
			{PUUID: "pu-adore", DisplayName: "adore"},
		},
	})
	ts := eng.Snapshot().TableSwitch
	if ts == nil || ts.PrevRounds != 1 {
		t.Fatalf("expected TableSwitch prompt for afternoon crew swap, got %+v", ts)
	}

	// Dismissing clears the prompt for this lobby
	eng.ContinueCurrentTable()
	if eng.Snapshot().TableSwitch != nil {
		t.Fatalf("expected TableSwitch cleared after ContinueCurrentTable")
	}
}

// Two players in the same match sharing the exact same display name (different #tagLine / PUUID):
// PUUID crew match claims the name so the duplicate-name stranger is properly excluded.
func TestDuplicateDisplayNameStrangerNotFalseMatchedIntoCrew(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "dup.json"))
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "DUP_NAME_1", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "眼泪成诗#45213", Damage: 40000},
			{PUUID: "pu-friend-asam", SummonerName: "我就要恰阿萨姆#11111", Damage: 35000},
			{PUUID: "pu-stranger-asam", SummonerName: "我就要恰阿萨姆#22222", Damage: 99999},
		},
	}, IngestOptions{
		Historical:     true,
		KeepLiveRoster: true,
		CrewPUUIDs:     map[string]bool{"pu-me": true, "pu-friend-asam": true},
		CrewNames:      map[string]bool{"眼泪成诗": true, "我就要恰阿萨姆": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rr.ExcludedPlayers) != 1 || rr.ExcludedPlayers[0].PUUID != "pu-stranger-asam" {
		t.Fatalf("expected duplicate-name stranger pu-stranger-asam excluded, got excluded=%+v", rr.ExcludedPlayers)
	}
}
