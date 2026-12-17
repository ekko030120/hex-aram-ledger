package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

func sharedTestCloud(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/rooms/") && r.Method == http.MethodGet {
			code := strings.TrimPrefix(r.URL.Path, "/api/rooms/")
			_ = json.NewEncoder(w).Encode(map[string]any{"roomCode": code, "hasPin": false, "room": map[string]any{"name": "房-" + code}})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sharedTestLogin(e *Engine, puuid, name string) {
	e.mu.Lock()
	e.lcuStatus = lcu.StatusConnected
	e.mu.Unlock()
	e.handleCurrentSummonerEvent(context.Background(), nil, json.RawMessage(`{"puuid":"`+puuid+`","summonerId":7,"gameName":"`+name+`","tagLine":"0001"}`))
}

func sharedTestGame(t *testing.T, d *damage.Engine, gameID, me string) {
	t.Helper()
	if _, err := d.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: gameID, QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: me, SummonerName: me, Damage: 52000},
			{PUUID: "puuid-friend", SummonerName: "老铁", Damage: 41000},
		},
	}); err != nil {
		t.Fatalf("ingest %s: %v", gameID, err)
	}
}

func gameIDs(d *damage.Engine) []string {
	var out []string
	for _, r := range d.Snapshot().History {
		out = append(out, r.GameID)
	}
	return out
}

func waitConnected(t *testing.T, e *Engine) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if e.Snapshot().CloudStatus == "connected" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("cloud room never reconnected, status %q", e.Snapshot().CloudStatus)
}

// Friends swap accounts all night: by default every account writes into one ledger and the cloud
// room stays bound, through account switches, closing the client and restarting the assistant.
func TestSharedLedger_AccountSwitchAndClientCloseKeepOneLedgerAndRoom(t *testing.T) {
	cloudSrv := sharedTestCloud(t)
	cfgDir := t.TempDir()
	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	ctx := context.Background()

	sharedTestLogin(eng, "puuid-a", "大号A")
	acc := eng.Snapshot().Account
	if acc.Mode != AccountModeAccount || acc.AccountID != ManualAccountID || acc.PUUID != "puuid-a" || acc.ReadOnly {
		t.Fatalf("login must keep the shared ledger, got %+v", acc)
	}
	if err := eng.BindRoom(ctx, cloudSrv.URL, "ROOM01", "", nil); err != nil {
		t.Fatal(err)
	}
	sharedTestGame(t, eng.Damage(), "G1", "puuid-a")

	// Switch to another account: tonight's game and the room stay.
	sharedTestLogin(eng, "puuid-b", "小号B")
	snap := eng.Snapshot()
	if snap.Account.PUUID != "puuid-b" || snap.Account.AccountID != ManualAccountID {
		t.Fatalf("expected login B on the shared ledger, got %+v", snap.Account)
	}
	if snap.RoomCode != "ROOM01" || snap.CloudStatus != "connected" {
		t.Fatalf("account switch must keep the room connected, got room=%q status=%q", snap.RoomCode, snap.CloudStatus)
	}
	sharedTestGame(t, eng.Damage(), "G2", "puuid-b")
	if got := gameIDs(eng.Damage()); len(got) != 2 {
		t.Fatalf("both accounts' games must be in one ledger, got %v", got)
	}
	foundLog := false
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "继续记在同一个算分板里") {
			foundLog = true
		}
	}
	if !foundLog {
		t.Fatal("expected a log line telling the account switch kept the ledger")
	}

	// Close the client: nothing becomes read-only, nothing is split off.
	eng.resetLCUSessionState()
	snap = eng.Snapshot()
	if snap.Account.Mode != AccountModeManual || snap.Account.ReadOnly || snap.Account.PUUID != "" || eng.Damage().IsReadOnly() {
		t.Fatalf("closing the client must leave a writable shared ledger, got %+v", snap.Account)
	}
	if got := gameIDs(eng.Damage()); len(got) != 2 || snap.RoomCode != "ROOM01" {
		t.Fatalf("closing the client must keep games and room, got %v room=%q", got, snap.RoomCode)
	}

	// Log back in with the first account, then restart the assistant: still one ledger, same room.
	sharedTestLogin(eng, "puuid-a", "大号A")
	if got := gameIDs(eng.Damage()); len(got) != 2 {
		t.Fatalf("re-login must see both games, got %v", got)
	}
	eng2 := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	if got := gameIDs(eng2.Damage()); len(got) != 2 || eng2.Snapshot().RoomCode != "ROOM01" {
		t.Fatalf("restart must keep the shared ledger and room, got %v room=%q", got, eng2.Snapshot().RoomCode)
	}
}

// Upgrading from 2.5.x (one folder per account) or from before 2.5 (one save in the data folder):
// everything ends up in the shared ledger once, without duplicates, and deleted games stay deleted.
func TestSharedLedger_StartupFoldsOldSavesOnceWithoutDuplicates(t *testing.T) {
	cfgDir := t.TempDir()

	// Save of a version before 2.5: room roster and one game.
	legacy := damage.NewEngine(filepath.Join(cfgDir, "damage_session.json"))
	legacy.SyncLobbyMembers(&lcu.LobbySnapshot{QueueID: 2400, Members: []lcu.LobbyMember{
		{PUUID: "puuid-a", GameName: "大号A", DisplayName: "大号A", IsLeader: true},
		{PUUID: "puuid-friend", GameName: "老铁", DisplayName: "老铁"},
	}})
	sharedTestGame(t, legacy, "L1", "puuid-a")

	// 2.5.x folders: account A already claimed L1; account B has its own game.
	acctA := damage.NewEngineWithOptions(damage.EngineOptions{StoragePath: filepath.Join(cfgDir, "accounts", "puuid-a", "damage_session.json"), LCUEmptyDefault: true})
	sharedTestGame(t, acctA, "L1", "puuid-a")
	acctB := damage.NewEngineWithOptions(damage.EngineOptions{StoragePath: filepath.Join(cfgDir, "accounts", "puuid-b", "damage_session.json"), LCUEmptyDefault: true})
	sharedTestGame(t, acctB, "B1", "puuid-b")
	if err := damage.AtomicWriteFile(filepath.Join(cfgDir, "accounts", "puuid-b", "cloud_binding.json"), []byte(`{"roomCode":"ROOMB2","updatedAt":"2026-12-16T10:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	got := gameIDs(eng.Damage())
	if len(got) != 2 || got[0] != "L1" || got[1] != "B1" {
		t.Fatalf("expected L1 and B1 once each in the shared ledger, got %v", got)
	}
	if n := len(eng.Damage().Snapshot().Players); n != 2 {
		t.Fatalf("the old save's room roster must carry over, got %d players", n)
	}
	if eng.Snapshot().RoomCode != "ROOMB2" {
		t.Fatalf("the shared ledger must take over the room bound on an account, got %q", eng.Snapshot().RoomCode)
	}
	merged := false
	for _, l := range eng.Snapshot().Logs {
		if strings.Contains(l.Message, "合到同一个算分板") {
			merged = true
		}
	}
	if !merged {
		t.Fatal("expected a log line about the merge")
	}

	// Delete B1, restart twice: it never comes back and nothing doubles.
	var b1 string
	for _, r := range eng.Damage().Snapshot().History {
		if r.GameID == "B1" {
			b1 = r.ID
		}
	}
	if _, err := eng.Damage().DeleteRound(b1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		again := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
		if got := gameIDs(again.Damage()); len(got) != 1 || got[0] != "L1" {
			t.Fatalf("restart %d: expected only L1, got %v", i+1, got)
		}
	}
}

// The per-account option still works, and switching it off folds the account ledgers back in.
func TestSharedLedger_ToggleSeparateLedgersAndBack(t *testing.T) {
	cfgDir := t.TempDir()
	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	ctx := context.Background()
	if eng.Snapshot().SeparateAccountLedgers {
		t.Fatal("one shared ledger must be the default")
	}
	sharedTestLogin(eng, "puuid-a", "大号A")
	sharedTestGame(t, eng.Damage(), "S1", "puuid-a")

	eng.SetSeparateAccountLedgers(ctx, true)
	snap := eng.Snapshot()
	if !snap.SeparateAccountLedgers || snap.Account.AccountID != "puuid-a" || snap.Account.Mode != AccountModeAccount {
		t.Fatalf("switching on must move to the account's own ledger, got %+v", snap.Account)
	}
	if got := gameIDs(eng.Damage()); len(got) != 0 {
		t.Fatalf("the account's own ledger starts empty, got %v", got)
	}
	sharedTestGame(t, eng.Damage(), "A1", "puuid-a")

	eng.SetSeparateAccountLedgers(ctx, false)
	snap = eng.Snapshot()
	if snap.SeparateAccountLedgers || snap.Account.AccountID != ManualAccountID || snap.Account.PUUID != "puuid-a" || snap.Account.Mode != AccountModeAccount {
		t.Fatalf("switching off must return to the shared ledger, still logged in, got %+v", snap.Account)
	}
	if got := gameIDs(eng.Damage()); len(got) != 2 {
		t.Fatalf("switching off must fold A1 into the shared ledger next to S1, got %v", got)
	}

	// Round trip again: still no duplicates; the setting survives a restart.
	eng.SetSeparateAccountLedgers(ctx, true)
	eng.SetSeparateAccountLedgers(ctx, false)
	if got := gameIDs(eng.Damage()); len(got) != 2 {
		t.Fatalf("toggling again must not duplicate games, got %v", got)
	}
	eng.SetSeparateAccountLedgers(ctx, true)
	if !New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()}).Snapshot().SeparateAccountLedgers {
		t.Fatal("the setting must be saved")
	}
}

// A room bound before LOL is opened (hexaram:// link) stays with the shared ledger after login.
func TestSharedLedger_RoomBoundBeforeLoginStays(t *testing.T) {
	cloudSrv := sharedTestCloud(t)
	cfgDir := t.TempDir()
	eng := New(Options{ConfigDir: cfgDir, CloudClient: cloud.NewClient()})
	if err := eng.BindRoom(context.Background(), cloudSrv.URL, "ROOM77", "", nil); err != nil {
		t.Fatal(err)
	}
	sharedTestLogin(eng, "puuid-a", "大号A")
	if eng.Snapshot().RoomCode != "ROOM77" {
		t.Fatalf("login must keep the room, got %q", eng.Snapshot().RoomCode)
	}
	waitConnected(t, eng)
	sharedTestLogin(eng, "puuid-b", "小号B")
	if eng.Snapshot().RoomCode != "ROOM77" || eng.Snapshot().CloudStatus != "connected" {
		t.Fatalf("account switch must keep the room, got %q/%q", eng.Snapshot().RoomCode, eng.Snapshot().CloudStatus)
	}
}
