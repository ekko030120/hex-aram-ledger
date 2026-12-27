package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func TestBuildCloudRoomPayloadRespectsSoloAnd3pPayoutModes(t *testing.T) {
	now := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	makePlayers := func(names ...string) []damage.Player {
		out := make([]damage.Player, 0, len(names))
		for i, n := range names {
			out = append(out, damage.Player{
				ID:     n,
				Name:   n,
				Factor: damage.DefaultFactor,
				IsHost: i == 0,
			})
		}
		return out
	}

	cases := []struct {
		name        string
		players     []damage.Player
		rule        damage.LedgerRule
		wantMode    string
		wantVariant string
	}{
		{
			name:    "3p_head_tail_via_solo3Mode",
			players: makePlayers("阿乐", "小陈", "大飞"),
			rule: damage.LedgerRule{
				Unit:      "鸡",
				MainStake: 100,
				HookStake: 100,
				SoloMode:  damage.SoloPayoutGrab1,
				Solo3Mode: damage.SoloPayoutHeadTail,
			},
			wantMode:    "grab_2",
			wantVariant: "head_tail",
		},
		{
			name:    "3p_winner_all_via_solo3Mode",
			players: makePlayers("阿乐", "小陈", "大飞"),
			rule: damage.LedgerRule{
				Unit:      "分",
				MainStake: 100,
				HookStake: 100,
				SoloMode:  damage.SoloPayoutGrab1,
				Solo3Mode: damage.SoloPayoutWinnerTakesAll,
			},
			wantMode:    "grab_2",
			wantVariant: "winner_takes_all",
		},
		{
			name:    "3p_keep_mid_canonicalizes_to_head_tail",
			players: makePlayers("阿乐", "小陈", "大飞"),
			rule: damage.LedgerRule{
				Unit:      "分",
				MainStake: 100,
				HookStake: 100,
				SoloMode:  damage.SoloPayoutKeepMid,
			},
			wantMode:    "grab_2",
			wantVariant: "head_tail",
		},
		{
			name:    "5p_keep_mid_via_soloMode",
			players: makePlayers("阿乐", "小陈", "大飞", "老王", "小周"),
			rule: damage.LedgerRule{
				Unit:      "分",
				MainStake: 100,
				HookStake: 100,
				SoloMode:  damage.SoloPayoutKeepMid,
			},
			wantMode:    "grab_2",
			wantVariant: "keep3_paired",
		},
		{
			name:    "5p_grab_1_default",
			players: makePlayers("阿乐", "小陈", "大飞", "老王", "小周"),
			rule: damage.LedgerRule{
				Unit:      "分",
				MainStake: 100,
				HookStake: 100,
				SoloMode:  damage.SoloPayoutGrab1,
			},
			wantMode:    "grab_1",
			wantVariant: "keep3_paired",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := damage.StateSnapshot{
				Mode:          damage.ModeSolo,
				EffectiveMode: damage.ModeSolo,
				Players:       tc.players,
				LedgerRule:    tc.rule,
				NightLedger:   damage.NightLedger{Rule: tc.rule},
			}
			roomObj, _ := buildCloudRoomPayload(ds, "测试桌", "阿乐", now)
			dr := roomObj["defaultRules"].(map[string]any)
			mainRule := dr["main"].(map[string]any)
			if got := mainRule["mode"]; got != tc.wantMode {
				t.Fatalf("mode = %v, want %s", got, tc.wantMode)
			}
			if got := mainRule["grab2Variant"]; got != tc.wantVariant {
				t.Fatalf("grab2Variant = %v, want %s", got, tc.wantVariant)
			}
		})
	}
}

func TestAnnotateIngestWithRoundAndSnapshotStampsSoloPayout(t *testing.T) {
	eng := damage.NewEngine("")
	if err := eng.SetManualRoster([]string{"阿乐", "小陈", "大飞"}, 0); err != nil {
		t.Fatalf("SetManualRoster: %v", err)
	}
	if err := eng.SetMode(damage.ModeSolo); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	eng.SetLedgerRule(damage.LedgerRule{
		Unit:      "分",
		MainStake: 100,
		HookStake: 100,
		SoloMode:  damage.SoloPayoutGrab1,
		Solo3Mode: damage.SoloPayoutWinnerTakesAll,
	})
	ing := cloud.MatchIngestPayload{
		Source:          "lcu",
		GameID:          "G_SOLO_3P",
		QueueName:       "海克斯大乱斗",
		GameDurationSec: 780,
		MatchOutcome:    "win",
		Players: []cloud.MatchIngestPlayer{
			{SummonerName: "阿乐", Damage: 40000},
			{SummonerName: "小陈", Damage: 25000},
			{SummonerName: "大飞", Damage: 15000},
		},
	}
	rr, err := eng.ApplyMatchIngest(ing)
	if err != nil {
		t.Fatalf("ApplyMatchIngest: %v", err)
	}
	stamped := ing
	stamped.Players = append([]cloud.MatchIngestPlayer(nil), ing.Players...)
	annotateIngestWithRoundAndSnapshot(&stamped, rr, eng.Snapshot())
	if stamped.AssistantMode != string(damage.ModeSolo) {
		t.Fatalf("AssistantMode = %q, want solo", stamped.AssistantMode)
	}
	if stamped.AssistantSoloPayout != string(damage.SoloPayoutWinnerTakesAll) {
		t.Fatalf("AssistantSoloPayout = %q, want winner_all", stamped.AssistantSoloPayout)
	}

	// Verify 3-player keep_mid (with empty solo3Mode) canonicalizes to head_tail to match BuildAssistantSetup.
	eng.SetLedgerRule(damage.LedgerRule{
		Unit:      "分",
		MainStake: 100,
		HookStake: 100,
		SoloMode:  damage.SoloPayoutKeepMid,
	})
	stampedKeepMid := ing
	stampedKeepMid.Players = append([]cloud.MatchIngestPlayer(nil), ing.Players...)
	annotateIngestWithRoundAndSnapshot(&stampedKeepMid, rr, eng.Snapshot())
	if stampedKeepMid.AssistantSoloPayout != string(damage.SoloPayoutHeadTail) {
		t.Fatalf("3p keep_mid AssistantSoloPayout = %q, want head_tail", stampedKeepMid.AssistantSoloPayout)
	}
}

func TestCloseCancelsInFlightCoplayWarm(t *testing.T) {
	var hitCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lol-chat/v1/friends" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		hitCount.Add(1)
		// Block until client cancels or timeout
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	eng := New(Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	eng.mu.Lock()
	eng.localPUUID = "puuid-local"
	eng.localSummonerID = 123
	eng.coplayTailDelay = 50 * time.Millisecond
	eng.mu.Unlock()
	client := lcu.NewClientWithBaseURL(srv.URL, lcu.Credentials{Port: 1, Password: "p", Protocol: "http"}, 4*time.Second)
	gameIDs := []string{"1001", "1002", "1003", "1004", "1005", "1006", "1007", "1008"}

	eng.warmCoplayCacheWithOptions(context.Background(), client, gameIDs, 0, true)
	time.Sleep(60 * time.Millisecond)

	eng.crew.mu.Lock()
	doneCh := eng.crew.warmDoneCh
	eng.crew.mu.Unlock()
	if doneCh == nil {
		t.Fatalf("expected warmDoneCh to be initialized")
	}

	eng.Close()

	select {
	case <-doneCh:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("expected Engine.Close() to promptly cancel in-flight coplay warming goroutine")
	}
	if got := hitCount.Load(); got >= int32(len(gameIDs)) {
		t.Fatalf("expected cancellation to stop before fetching all %d games, got %d", len(gameIDs), got)
	}

	// Calling warmCoplayCacheWithOptions AFTER Engine.Close() must be a strict no-op (no post-close goroutine leak).
	hitsBefore := hitCount.Load()
	eng.warmCoplayCacheWithOptions(context.Background(), client, []string{"2001", "2002"}, 50*time.Millisecond, true)
	time.Sleep(80 * time.Millisecond)
	if got := hitCount.Load(); got != hitsBefore {
		t.Fatalf("expected no fetches after Engine.Close(), hits changed %d -> %d", hitsBefore, got)
	}
	eng.crew.mu.Lock()
	warmingAfterClose := eng.crew.warming
	eng.crew.mu.Unlock()
	if warmingAfterClose {
		t.Fatalf("expected warming=false after Engine.Close()")
	}
}
