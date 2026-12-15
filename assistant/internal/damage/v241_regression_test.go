package damage

import (
	"path/filepath"
	"strings"
	"testing"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

func TestDuplicateNamePUUIDStrictIsolationAcrossMemorySettlementAndSeating(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_session.json"))
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "party-dup",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "puuid-me", SummonerID: 1001, GameName: "眼泪成诗", TagLine: "45213", DisplayName: "眼泪成诗", IsLeader: true},
			{PUUID: "puuid-mate", SummonerID: 1002, GameName: "真队友", TagLine: "1111", DisplayName: "真队友"},
		},
	})

	snap := eng.Snapshot()
	var meID string
	for _, p := range snap.Players {
		if p.PUUID == "puuid-me" {
			meID = p.ID
		}
	}
	if meID == "" {
		t.Fatal("missing puuid-me in lobby roster")
	}
	if err := eng.RenamePlayer(meID, "我本人别名"); err != nil {
		t.Fatalf("RenamePlayer failed: %v", err)
	}
	if _, err := eng.StartFactorVote(meID, 200); err != nil {
		t.Fatalf("StartFactorVote failed: %v", err)
	}
	for _, p := range eng.Snapshot().Players {
		if p.ID != meID {
			_, _ = eng.CastVote(p.ID, true)
		}
	}
	eng.AddKnownCrew("puuid-me", "眼泪成诗#45213", "manual")

	// Different PUUID with identical bare gameName "眼泪成诗" (#96365) MUST NOT match acquaintance / alias / factor!
	if isAcq, _ := eng.IsLocalAcquaintance("puuid-stranger", "眼泪成诗#96365"); isAcq {
		t.Fatal("duplicate-name stranger with distinct PUUID MUST NOT match IsLocalAcquaintance")
	}
	if isAcq, _ := eng.IsLocalAcquaintance("", "眼泪成诗#96365"); isAcq {
		t.Fatal("duplicate-name stranger with conflicting tagLine MUST NOT match IsLocalAcquaintance")
	}
	if isAcq, _ := eng.IsLocalAcquaintance("puuid-me", "眼泪成诗#45213"); !isAcq {
		t.Fatal("same PUUID must match IsLocalAcquaintance")
	}

	// ResolvePlayerDisplayName & ResolveTeamDisplayNames MUST isolate puuid-stranger from puuid-me
	if got, _, matched := eng.ResolvePlayerDisplayName("puuid-stranger", 0, "眼泪成诗#96365", 2, ""); matched || got == "我本人别名" {
		t.Fatalf("ResolvePlayerDisplayName leaked alias to duplicate-name stranger: got=%q matched=%v", got, matched)
	}
	resolved := eng.ResolveTeamDisplayNames([]TeamResolveInput{
		{PUUID: "puuid-me", SummonerName: "眼泪成诗#45213", Floor: 1},
		{PUUID: "puuid-stranger", SummonerName: "眼泪成诗#96365", Floor: 2},
		{PUUID: "puuid-mate", SummonerName: "真队友#1111", Floor: 3},
	})
	if !resolved[0].Matched || resolved[0].DisplayName != "我本人别名" {
		t.Fatalf("expected puuid-me matched with alias, got %+v", resolved[0])
	}
	if resolved[1].Matched || resolved[1].DisplayName == "我本人别名" {
		t.Fatalf("duplicate-name stranger puuid-stranger MUST NOT match puuid-me or inherit alias, got %+v", resolved[1])
	}
	if !resolved[2].Matched {
		t.Fatalf("expected puuid-mate matched, got %+v", resolved[2])
	}

	// ChampSelect seating must assign puuid-me Floor 3 and puuid-mate Floor 2 (never fooled by puuid-stranger at Floor 1!)
	eng.ApplyChampSelectFloors([]FloorSeat{
		{Floor: 1, PUUID: "puuid-stranger", Name: "眼泪成诗", TagLine: "96365"},
		{Floor: 2, PUUID: "puuid-mate", Name: "真队友", TagLine: "1111"},
		{Floor: 3, PUUID: "puuid-me", Name: "眼泪成诗", TagLine: "45213"},
	})
	seated := eng.Snapshot()
	floorsByPUUID := make(map[string]int)
	for _, p := range seated.Players {
		floorsByPUUID[p.PUUID] = p.Floor
	}
	if floorsByPUUID["puuid-me"] != 3 || floorsByPUUID["puuid-mate"] != 2 {
		t.Fatalf("expected puuid-me=3F and puuid-mate=2F (ignoring duplicate-name stranger at 1F), got %+v", floorsByPUUID)
	}
	if len(seated.Groups) != 2 || seated.Groups[0].PlayerIDs[0] != "puuid-mate" || seated.Groups[1].PlayerIDs[0] != "puuid-me" {
		t.Fatalf("expected groups ordered top-to-bottom by floor [puuid-mate (2F), puuid-me (3F)], got %+v", seated.Groups)
	}

	// Settlement with both puuid-me and puuid-stranger on same team: banned augment on stranger MUST NOT attribute to puuid-me
	ingest := cloud.MatchIngestPayload{
		GameID:    "G_DUP_SETTLE",
		QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-me", SummonerName: "眼泪成诗#45213", ChampionName: "阿狸", Damage: 35000, Floor: 3},
			{PUUID: "puuid-mate", SummonerName: "真队友#1111", ChampionName: "盖伦", Damage: 30000, Floor: 2},
			{PUUID: "puuid-stranger", SummonerName: "眼泪成诗#96365", ChampionName: "亚索", Damage: 28000, Floor: 1},
		},
		BannedAugmentsDetected: []cloud.BannedAugmentHit{
			{PUUID: "puuid-stranger", SummonerName: "眼泪成诗#96365", AugmentID: 1025, CNName: "恶魔契约"},
		},
	}
	rr, err := eng.ApplyMatchIngestWithOptions(ingest, IngestOptions{
		CrewPUUIDs: map[string]bool{"puuid-me": true, "puuid-mate": true},
		CrewNames:  map[string]bool{"眼泪成诗": true, "真队友": true},
	})
	if err != nil || rr == nil {
		t.Fatalf("ApplyMatchIngestWithOptions failed: rr=%+v err=%v", rr, err)
	}
	if len(rr.ExcludedPlayers) != 1 || rr.ExcludedPlayers[0].PUUID != "puuid-stranger" {
		t.Fatalf("expected duplicate-name stranger stripped to ExcludedPlayers, got %+v", rr.ExcludedPlayers)
	}
	for _, g := range rr.Groups {
		for _, p := range g.Players {
			if p.PUUID == "puuid-me" && len(p.BannedAugments) != 0 {
				t.Fatalf("stranger's banned augment leaked onto puuid-me: %+v", p.BannedAugments)
			}
		}
	}
	for _, p := range rr.OutsidePlayers {
		if p.PUUID == "puuid-me" && len(p.BannedAugments) != 0 {
			t.Fatalf("stranger's banned augment leaked onto puuid-me: %+v", p.BannedAugments)
		}
	}
}

func TestApplyAliasesToLiveTelemetryNeverTagsLocalPlayerStrangerOnStaleRoster(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_session.json"))
	// Stale 3-player roster from an earlier session that has ZERO overlap with current solo match
	eng.SyncLobbyMembers(&lcu.LobbySnapshot{
		PartyID: "old-party",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "old-1", GameName: "旧队友一", DisplayName: "旧队友一"},
			{PUUID: "old-2", GameName: "旧队友二", DisplayName: "旧队友二"},
			{PUUID: "old-3", GameName: "旧队友三", DisplayName: "旧队友三"},
		},
	})

	tel := cloud.LiveTelemetryPayload{
		Active:           true,
		Phase:            "InProgress",
		ActivePlayerName: "眼泪成诗#45213",
		Players: []cloud.LiveTelemetryPlayer{
			{SummonerName: "眼泪成诗#45213", ChampionName: "阿狸", Team10p: "blue", Floor: 1},
			{SummonerName: "随机玩家A#111", ChampionName: "盖伦", Team10p: "blue", Floor: 2},
			{SummonerName: "随机玩家B#222", ChampionName: "拉克丝", Team10p: "blue", Floor: 3},
			{SummonerName: "随机玩家C#333", ChampionName: "锤石", Team10p: "blue", Floor: 4},
			{SummonerName: "随机玩家D#444", ChampionName: "伊泽瑞尔", Team10p: "blue", Floor: 5},
		},
	}
	eng.ApplyAliasesToLiveTelemetry(&tel)
	for _, p := range tel.Players {
		if strings.Contains(p.SummonerName, "路人") {
			t.Fatalf("stale 3-player roster with 0 overlap MUST NOT tag any player (especially local player) as (路人): %+v", tel.Players)
		}
	}
}

func TestDiskLoadedLCURosterStartsUnconfirmedUntilLiveSync(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "damage_session.json")
	lobby := &lcu.LobbySnapshot{
		PartyID: "party-persist",
		QueueID: 2400,
		Members: []lcu.LobbyMember{
			{PUUID: "p-1", GameName: "甲", DisplayName: "甲", IsLeader: true},
			{PUUID: "p-2", GameName: "乙", DisplayName: "乙"},
		},
	}

	eng1 := NewEngine(storePath)
	eng1.SyncLobbyMembers(lobby)
	if eng1.IsLCURosterUnconfirmed() {
		t.Fatal("freshly live-synced LCU roster must be confirmed")
	}

	// Reload from disk (simulates restarting assistant while stale LCU roster is persisted)
	eng2 := NewEngine(storePath)
	if !eng2.IsLCURosterUnconfirmed() {
		t.Fatal("disk-loaded rosterSource=='lcu' MUST start unconfirmed until first live LCU sync")
	}
	revBefore := eng2.Snapshot().Rev

	// Live sync with IDENTICAL signature MUST clear unconfirmed flag AND bump revision
	eng2.SyncLobbyMembers(lobby)
	if eng2.IsLCURosterUnconfirmed() {
		t.Fatal("SyncLobbyMembers must confirm disk-loaded LCU roster even when signature is unchanged")
	}
	if eng2.Snapshot().Rev == revBefore {
		t.Fatal("confirming previously unconfirmed disk LCU roster must bump Rev so cloud push triggers")
	}
}

func TestIsLocalAcquaintanceAndRecallRespectGtagTagLineConflicts(t *testing.T) {
	eng := NewEngine(filepath.Join(t.TempDir(), "damage_gtag.json"))
	eng.mu.Lock()
	// Simulate legacy bare gname memory + newer gtag memory belonging to 眼泪成诗#45213,
	// while current e.players does NOT hold 眼泪成诗#45213 (e.g. next day empty/different lobby).
	eng.aliasMemory["gtag:眼泪成诗#45213"] = "本尊小诗"
	eng.aliasMemory["gname:眼泪成诗"] = "本尊小诗"
	eng.factorMemory["gtag:眼泪成诗#45213"] = Factor(150)
	eng.factorMemory["gname:眼泪成诗"] = Factor(150)
	eng.excludedMemory["gtag:眼泪成诗#45213"] = true
	eng.excludedMemory["gname:眼泪成诗"] = true
	eng.mu.Unlock()

	// Exact matching #45213 -> recognized as acquaintance
	if ok, _ := eng.IsLocalAcquaintance("", "眼泪成诗#45213"); !ok {
		t.Fatal("expected exact #45213 to be recognized as local acquaintance")
	}
	// Different #96365 (PUUID-less LiveClient string) MUST NOT fall through to gname:眼泪成诗!
	if ok, reason := eng.IsLocalAcquaintance("", "眼泪成诗#96365"); ok {
		t.Fatalf("different #TagLine stranger 眼泪成诗#96365 MUST NOT match #45213 acquaintance memory (reason=%q)", reason)
	}

	eng.mu.Lock()
	stranger := Player{GameName: "眼泪成诗", TagLine: "96365"}
	if got := eng.recallAliasLocked(stranger); got != "" {
		eng.mu.Unlock()
		t.Fatalf("expected empty alias for conflicting tagLine #96365, got %q", got)
	}
	if got := eng.recallFactorLocked(stranger); got != DefaultFactor {
		eng.mu.Unlock()
		t.Fatalf("expected default factor for conflicting tagLine #96365, got %d", got)
	}
	if got := eng.recallExcludedLocked(stranger); got {
		eng.mu.Unlock()
		t.Fatalf("expected excluded=false for conflicting tagLine #96365")
	}
	eng.mu.Unlock()
}
