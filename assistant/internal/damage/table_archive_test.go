package damage

import (
	"path/filepath"
	"strings"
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

func TestHistoricalPlayedAtMsPreservedAcrossRecomputeExcludeRestoreAndRemake(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "hist_ts.json"))
	today := time.Date(2026, 12, 15, 21, 30, 0, 0, time.Local)
	eng.SetNowFunc(func() time.Time { return today })

	histStart := time.Date(2026, 11, 21, 7, 15, 0, 0, time.Local)
	histGame2 := time.Date(2026, 11, 21, 7, 25, 0, 0, time.Local)

	// 1. Historical remake first: MUST stamp SessionDate=2026-11-21 and NOT today (2026-12-15)!
	remakeRR, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "HIST_REMAKE_1", QueueName: "海克斯大乱斗", GameDurationSec: 180, MatchOutcome: "remake",
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: histStart.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if remakeRR.SessionDate != "2026-11-21" || remakeRR.PlayedAtMs != histStart.UnixMilli() {
		t.Fatalf("historical remake lost date/timestamp: date=%s playedAt=%d", remakeRR.SessionDate, remakeRR.PlayedAtMs)
	}
	if eng.Snapshot().OvernightLedger != nil {
		t.Fatalf("historical remake import must not trigger overnight ledger nag")
	}

	// 2. Historical valid match in same table
	rr, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "HIST_G2", QueueName: "海克斯大乱斗", GameDurationSec: 900, MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-a", SummonerName: "甲", Damage: 40000},
			{PUUID: "pu-b", SummonerName: "乙", Damage: 35000},
			{PUUID: "pu-c", SummonerName: "丙", Damage: 25000},
			{PUUID: "pu-d", SummonerName: "丁", Damage: 20000},
			{PUUID: "pu-e", SummonerName: "戊", Damage: 15000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: histGame2.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}

	// RecomputeRound -> PlayedAtMs MUST remain histGame2 (NOT today!)
	r1, err := eng.RecomputeRound(rr.ID, ModeSolo, false, false)
	if err != nil || r1.PlayedAtMs != histGame2.UnixMilli() {
		t.Fatalf("RecomputeRound overwrote PlayedAtMs: got %d want %d (err=%v)", r1.PlayedAtMs, histGame2.UnixMilli(), err)
	}
	// ExcludePlayerFromRound -> PlayedAtMs MUST remain histGame2
	r2, err := eng.ExcludePlayerFromRound(rr.ID, "pu-e")
	if err != nil || r2.PlayedAtMs != histGame2.UnixMilli() {
		t.Fatalf("ExcludePlayerFromRound overwrote PlayedAtMs: got %d want %d (err=%v)", r2.PlayedAtMs, histGame2.UnixMilli(), err)
	}
	// RestorePlayerToRound -> PlayedAtMs MUST remain histGame2
	r3, err := eng.RestorePlayerToRound(rr.ID, "pu-e")
	if err != nil || r3.PlayedAtMs != histGame2.UnixMilli() {
		t.Fatalf("RestorePlayerToRound overwrote PlayedAtMs: got %d want %d (err=%v)", r3.PlayedAtMs, histGame2.UnixMilli(), err)
	}

	// Archive MUST save under 2026-11-21 (NOT 2026-12-15) with clean 07:15–07:40 range!
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}
	view, err := eng.ArchiveView()
	if err != nil || len(view.Nights) != 1 {
		t.Fatalf("expected 1 archived table, got err=%v nights=%+v", err, view.Nights)
	}
	n := view.Nights[0]
	if n.Date != "2026-11-21" || n.TableLabel != "07:15–07:40" {
		t.Fatalf("expected archive 2026-11-21 / 07:15–07:40, got date=%s label=%s", n.Date, n.TableLabel)
	}
}

func TestTableSwitchWordingAndMultiDayGapFormatting(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "switch_wording.json"))
	day1 := time.Date(2026, 11, 21, 18, 0, 0, 0, time.Local)
	eng.SetNowFunc(func() time.Time { return day1 })

	// Finish a 2-player game
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "W_1", MatchOutcome: "win", GameDurationSec: 900,
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "我", Damage: 30000},
			{PUUID: "pu-a", SummonerName: "甲", Damage: 25000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: day1.UnixMilli()}); err != nil {
		t.Fatal(err)
	}

	// 10 minutes later: 3 newcomers join (departed=0, newcomers=3) -> must say "新进 3 人", NEVER "换下 0 人"!
	eng.SetNowFunc(func() time.Time { return day1.Add(25 * time.Minute) })
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", DisplayName: "我", IsLeader: true},
			{PUUID: "pu-a", DisplayName: "甲"},
			{PUUID: "pu-b", DisplayName: "乙"},
			{PUUID: "pu-c", DisplayName: "丙"},
			{PUUID: "pu-d", DisplayName: "丁"},
		},
	})
	ts := eng.Snapshot().TableSwitch
	if ts == nil || strings.Contains(ts.Reason, "换下 0 人") || !strings.Contains(ts.Reason, "新进 3 人") {
		t.Fatalf("expected clean '新进 3 人' wording without '换下 0 人', got %+v", ts)
	}

	// Importing a 24-day-old historical match while sitting in a live lobby today:
	// OvernightLedger is suppressed for intentional historical import, so TableSwitch fires with "天" formatting (NOT "580 小时")!
	eng2 := NewEngine(filepath.Join(t.TempDir(), "switch_multiday.json"))
	nowToday := day1.Add(24*24*time.Hour + 4*time.Hour)
	eng2.SetNowFunc(func() time.Time { return nowToday })
	eng2.SyncLobbyMembers(&lcu.LobbySnapshot{
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "pu-me", DisplayName: "我", IsLeader: true},
			{PUUID: "pu-a", DisplayName: "甲"},
		},
	})
	if _, err := eng2.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "W_OLD", MatchOutcome: "win", GameDurationSec: 900,
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "我", Damage: 30000},
			{PUUID: "pu-a", SummonerName: "甲", Damage: 25000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: day1.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	ts2 := eng2.Snapshot().TableSwitch
	if ts2 == nil || !strings.Contains(ts2.Reason, "天") || strings.Contains(ts2.Reason, "580 小时") {
		t.Fatalf("expected multi-day gap formatted in 天, got %+v", ts2)
	}
}

func TestArchiveMergesSameTableAfterRemarkAdded(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "remark_merge.json"))
	t0 := time.Date(2026, 12, 10, 20, 0, 0, 0, time.Local)

	// Part 1 archived BEFORE writing remark for pu-wang
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "RM_1", MatchOutcome: "win", GameDurationSec: 900,
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "我", Damage: 35000},
			{PUUID: "pu-li", SummonerName: "小李", Damage: 30000},
			{PUUID: "pu-wang", SummonerName: "提莫大魔王", Damage: 20000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: t0.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}

	// Now user adds remark "老王" to pu-wang, plays Part 2 10m later, and archives
	if _, err := eng.SetAccountRemark("pu-wang", "提莫大魔王", "老王"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "RM_2", MatchOutcome: "win", GameDurationSec: 900,
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "pu-me", SummonerName: "我", Damage: 35000},
			{PUUID: "pu-li", SummonerName: "小李", Damage: 30000},
			{PUUID: "pu-wang", SummonerName: "提莫大魔王", Damage: 40000},
		},
	}, IngestOptions{Historical: true, KeepLiveRoster: true, PlayedAtMs: t0.Add(25 * time.Minute).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResetTonight(); err != nil {
		t.Fatal(err)
	}

	view, err := eng.ArchiveView()
	if err != nil || len(view.Nights) != 1 || view.Nights[0].Rounds != 2 {
		t.Fatalf("same table after adding remark must merge into 1 table of 2 rounds, got err=%v nights=%+v", err, view.Nights)
	}
}
