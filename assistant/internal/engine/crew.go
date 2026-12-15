package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/protocol"
)

// CrewVerdictKind categorizes whether a match is a confirmed premade crew, suspected duo,
// custom 10p match, or pure solo random queue.
type CrewVerdictKind string

const (
	CrewVerdictConfirmed CrewVerdictKind = "confirmed"
	CrewVerdictSuspected CrewVerdictKind = "suspected"
	CrewVerdictSolo      CrewVerdictKind = "solo"
	CrewVerdictCustom    CrewVerdictKind = "custom"
)

type suspectedMemberRef struct {
	PUUID string
	Name  string
}

// CrewEvaluation is the fused L1-L4 crew-detection verdict for one match.
type CrewEvaluation struct {
	Kind           CrewVerdictKind
	Source         string          // L1_custom, L1_lobby, L1_solo_lobby, L2_session, L3_friends, L4_coplay, L4_suspected, solo
	BadgeLabel     string          // e.g. "4人车队 · 含3好友", "疑似车友 · 连同2场", "单排(全路人)"
	BadgeKind      string          // crew, suspected, solo, custom
	CrewSize       int             // including self
	CrewPUUIDs     map[string]bool // confirmed crew PUUIDs (including self)
	CrewNames      map[string]bool // confirmed crew normalized names (including self)
	CrewDisplay    []string        // display names of crewmates (excluding self)
	SuspectedNames []string
	SuspectedRefs  []suspectedMemberRef
	Reason         string
}

// PendingCrewConfirmation represents a finished match with 1 non-friend teammate met 2 games in a row
// within 2 hours ("疑似车友 (连同2场)"), waiting for a non-blocking user click before entering the ledger.
type PendingCrewConfirmation struct {
	GameID         string                   `json:"gameId"`
	QueueName      string                   `json:"queueName"`
	SuspectedNames []string                 `json:"suspectedNames"`
	Reason         string                   `json:"reason"`
	CreatedAt      string                   `json:"createdAt"`
	PlayerCount    int                      `json:"playerCount"`
	payload        cloud.MatchIngestPayload `json:"-"`
	crewEval       CrewEvaluation           `json:"-"`
}

// CrewCacheSummary reports L3/L4 cache status for the diagnostics drawer.
type CrewCacheSummary struct {
	FriendsCount     int  `json:"friendsCount"`
	CoplayGamesCount int  `json:"coplayGamesCount"`
	Warming          bool `json:"warming"`
}

// LobbyHandoffSnapshot latches `/lol-lobby/v2/lobby` partyId & members when entering queue/match
// and binds to the resulting gameId so L1 provides both positive (>=2/custom) and negative (1p solo) proof.
type LobbyHandoffSnapshot struct {
	PartyID       string
	GameID        string
	QueueID       int
	IsCustom      bool
	ObservedAt    time.Time
	Members       []lcu.LobbyMember
	MemberPUUIDs  map[string]bool
	MemberNames   map[string]bool
	SoloConfirmed bool
}

type crewState struct {
	mu                   sync.Mutex
	generation           uint64
	latestLobby          *LobbyHandoffSnapshot
	activeMatchLobby     *LobbyHandoffSnapshot
	handoffByGameID      map[string]*LobbyHandoffSnapshot
	handoffOrder         []string
	sessionPartyByGameID map[string]*lcu.SessionPartySnapshot
	sessionPartyOrder    []string
	activeSessionParty   *lcu.SessionPartySnapshot

	friendsByPUUID    map[string]lcu.FriendInfo
	friendsByNormName map[string]lcu.FriendInfo
	friendsCount      int
	friendsFetchedAt  time.Time

	coplayByGameID  map[string]*lcu.MatchCoplayRecord
	coplayCacheOrd  []string
	recentGameOrder []string
	coplayWarmedAt  time.Time
	warming         bool
	warmDoneCh      chan struct{}
	warmCancel      context.CancelFunc
	pendingWarmIDs  []string

	pendingConfirm    *PendingCrewConfirmation
	lastSoloSkip      string
	liveCloudPaused   bool
	livePauseReason   string
	soloLiveLoggedKey string
}

func (c *crewState) initLocked() {
	if c.handoffByGameID == nil {
		c.handoffByGameID = make(map[string]*LobbyHandoffSnapshot)
	}
	if c.sessionPartyByGameID == nil {
		c.sessionPartyByGameID = make(map[string]*lcu.SessionPartySnapshot)
	}
	if c.friendsByPUUID == nil {
		c.friendsByPUUID = make(map[string]lcu.FriendInfo)
	}
	if c.friendsByNormName == nil {
		c.friendsByNormName = make(map[string]lcu.FriendInfo)
	}
	if c.coplayByGameID == nil {
		c.coplayByGameID = make(map[string]*lcu.MatchCoplayRecord)
	}
}

func stripStrangerTag(name string) string {
	s := strings.TrimSpace(name)
	for _, suf := range []string{"(路人不算)", "（路人不算）", "(路人)", "（路人）"} {
		if strings.HasSuffix(s, suf) {
			s = strings.TrimSpace(strings.TrimSuffix(s, suf))
		}
	}
	return s
}

func normCrewName(name string) string {
	s := strings.ToLower(stripStrangerTag(name))
	if idx := strings.Index(s, "#"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func displayShortName(name string) string {
	s := stripStrangerTag(name)
	if idx := strings.Index(s, "#"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func cloneLobbyHandoff(src *LobbyHandoffSnapshot) *LobbyHandoffSnapshot {
	if src == nil {
		return nil
	}
	cp := *src
	cp.Members = append([]lcu.LobbyMember(nil), src.Members...)
	cp.MemberPUUIDs = make(map[string]bool, len(src.MemberPUUIDs))
	for k, v := range src.MemberPUUIDs {
		cp.MemberPUUIDs[k] = v
	}
	cp.MemberNames = make(map[string]bool, len(src.MemberNames))
	for k, v := range src.MemberNames {
		cp.MemberNames[k] = v
	}
	return &cp
}

func (e *Engine) resetCrewState() {
	e.crew.mu.Lock()
	e.crew.generation++
	cancel := e.crew.warmCancel
	e.crew.warmCancel = nil
	e.crew.warming = false
	e.crew.warmDoneCh = nil
	e.crew.pendingWarmIDs = nil
	e.crew.latestLobby = nil
	e.crew.activeMatchLobby = nil
	e.crew.handoffByGameID = make(map[string]*LobbyHandoffSnapshot)
	e.crew.handoffOrder = nil
	e.crew.sessionPartyByGameID = make(map[string]*lcu.SessionPartySnapshot)
	e.crew.sessionPartyOrder = nil
	e.crew.activeSessionParty = nil
	e.crew.friendsByPUUID = make(map[string]lcu.FriendInfo)
	e.crew.friendsByNormName = make(map[string]lcu.FriendInfo)
	e.crew.friendsCount = 0
	e.crew.friendsFetchedAt = time.Time{}
	e.crew.coplayByGameID = make(map[string]*lcu.MatchCoplayRecord)
	e.crew.coplayCacheOrd = nil
	e.crew.recentGameOrder = nil
	e.crew.coplayWarmedAt = time.Time{}
	e.crew.pendingConfirm = nil
	e.crew.lastSoloSkip = ""
	e.crew.liveCloudPaused = false
	e.crew.livePauseReason = ""
	e.crew.soloLiveLoggedKey = ""
	e.crew.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// noteLobbyHandoff updates the latest live lobby snapshot for L1 handoff.
func (e *Engine) noteLobbyHandoff(snap *lcu.LobbySnapshot) {
	if snap == nil || len(snap.Members) == 0 {
		return
	}
	puuids := make(map[string]bool, len(snap.Members))
	names := make(map[string]bool, len(snap.Members))
	for _, m := range snap.Members {
		if pu := lcu.CleanPUUID(m.PUUID); pu != "" {
			puuids[pu] = true
		}
		if nk := normCrewName(m.GameName); nk != "" {
			names[nk] = true
		}
		if nk := normCrewName(m.DisplayName); nk != "" {
			names[nk] = true
		}
	}
	hs := &LobbyHandoffSnapshot{
		PartyID:       snap.PartyID,
		QueueID:       snap.QueueID,
		IsCustom:      snap.IsCustom,
		ObservedAt:    time.Now(),
		Members:       append([]lcu.LobbyMember(nil), snap.Members...),
		MemberPUUIDs:  puuids,
		MemberNames:   names,
		SoloConfirmed: !snap.IsCustom && len(snap.Members) == 1,
	}
	e.crew.mu.Lock()
	e.crew.initLocked()
	e.crew.latestLobby = hs
	e.crew.mu.Unlock()
}

func (e *Engine) clearLatestLobbyHandoff() {
	e.crew.mu.Lock()
	e.crew.latestLobby = nil
	// Leaving the lobby invalidates any unbound/stale activeMatchLobby from an earlier queue/game
	// (bound games remain safely indexed in handoffByGameID[gid] for delayed post-game lookup).
	if e.crew.activeMatchLobby != nil {
		if e.crew.activeMatchLobby.GameID == "" || e.crew.handoffByGameID[e.crew.activeMatchLobby.GameID] != nil {
			e.crew.activeMatchLobby = nil
		}
	}
	e.crew.mu.Unlock()
}

// latchLobbyForMatch freezes the latest lobby snapshot when entering Matchmaking / ReadyCheck / ChampSelect / GameStart.
func (e *Engine) latchLobbyForMatch(forceRefresh bool) {
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	e.crew.initLocked()
	if e.crew.latestLobby == nil || time.Since(e.crew.latestLobby.ObservedAt) > 15*time.Minute {
		if forceRefresh {
			// Starting a new match without a fresh lobby snapshot must clear any stale previous-game handoff.
			e.crew.activeMatchLobby = nil
			e.crew.activeSessionParty = nil
		}
		return
	}
	if forceRefresh || e.crew.activeMatchLobby == nil {
		cp := cloneLobbyHandoff(e.crew.latestLobby)
		cp.GameID = ""
		e.crew.activeMatchLobby = cp
		if forceRefresh {
			e.crew.activeSessionParty = nil
		}
	}
}

// bindHandoffGameID attaches a live gameId from `/lol-gameflow/v1/session` to the latched L1 lobby snapshot.
func (e *Engine) bindHandoffGameID(gameID string) {
	gid := strings.TrimSpace(gameID)
	if gid == "" || gid == "0" {
		return
	}
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	e.crew.initLocked()
	if e.crew.activeMatchLobby == nil && e.crew.latestLobby != nil && time.Since(e.crew.latestLobby.ObservedAt) <= 15*time.Minute {
		e.crew.activeMatchLobby = cloneLobbyHandoff(e.crew.latestLobby)
	}
	if e.crew.activeMatchLobby != nil && (e.crew.activeMatchLobby.GameID == "" || e.crew.activeMatchLobby.GameID == gid) {
		e.crew.activeMatchLobby.GameID = gid
		if _, exists := e.crew.handoffByGameID[gid]; !exists {
			e.crew.handoffOrder = append(e.crew.handoffOrder, gid)
			if len(e.crew.handoffOrder) > 24 {
				evict := e.crew.handoffOrder[0]
				e.crew.handoffOrder = e.crew.handoffOrder[1:]
				delete(e.crew.handoffByGameID, evict)
			}
		}
		e.crew.handoffByGameID[gid] = cloneLobbyHandoff(e.crew.activeMatchLobby)
	}
}

// noteSessionParty stores L2 `teamParticipantId` party evidence from `/lol-gameflow/v1/session`.
func (e *Engine) noteSessionParty(sess map[string]any) {
	e.mu.RLock()
	localPUUID := e.localPUUID
	localSID := e.localSummonerID
	e.mu.RUnlock()
	snap := lcu.ExtractSessionPartyGroups(sess, localPUUID, localSID)
	if snap == nil {
		return
	}
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	e.crew.initLocked()
	e.crew.activeSessionParty = snap
	if snap.GameID != "" {
		if _, exists := e.crew.sessionPartyByGameID[snap.GameID]; !exists {
			e.crew.sessionPartyOrder = append(e.crew.sessionPartyOrder, snap.GameID)
			if len(e.crew.sessionPartyOrder) > 24 {
				evict := e.crew.sessionPartyOrder[0]
				e.crew.sessionPartyOrder = e.crew.sessionPartyOrder[1:]
				delete(e.crew.sessionPartyByGameID, evict)
			}
		}
		e.crew.sessionPartyByGameID[snap.GameID] = snap
	}
}

// clearActiveMatchCrewContext forgets the finished match; it reports whether anything shown in the UI changed.
func (e *Engine) clearActiveMatchCrewContext() bool {
	e.crew.mu.Lock()
	uiChanged := e.crew.liveCloudPaused || e.crew.livePauseReason != ""
	e.crew.activeMatchLobby = nil
	e.crew.activeSessionParty = nil
	e.crew.liveCloudPaused = false
	e.crew.livePauseReason = ""
	e.crew.soloLiveLoggedKey = ""
	e.crew.mu.Unlock()
	return uiChanged
}

// refreshFriendsIfStale reads GET /lol-chat/v1/friends (including offline friends) with a 2-minute TTL.
func (e *Engine) refreshFriendsIfStale(ctx context.Context, client *lcu.Client) {
	if client == nil {
		return
	}
	e.crew.mu.Lock()
	e.crew.initLocked()
	gen := e.crew.generation
	fresh := !e.crew.friendsFetchedAt.IsZero() && time.Since(e.crew.friendsFetchedAt) < 2*time.Minute
	e.crew.mu.Unlock()
	if fresh {
		return
	}

	fCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	friends, err := lcu.FetchFriends(fCtx, client)
	cancel()
	if err != nil {
		return
	}
	byPUUID := make(map[string]lcu.FriendInfo, len(friends))
	byNorm := make(map[string]lcu.FriendInfo, len(friends))
	for _, fr := range friends {
		if fr.PUUID != "" {
			byPUUID[fr.PUUID] = fr
		}
		if nk := normCrewName(fr.GameName); nk != "" {
			byNorm[nk] = fr
		}
		if nk := normCrewName(fr.Name); nk != "" {
			if _, ok := byNorm[nk]; !ok {
				byNorm[nk] = fr
			}
		}
	}
	e.crew.mu.Lock()
	if e.crew.generation != gen {
		e.crew.mu.Unlock()
		return
	}
	e.crew.friendsByPUUID = byPUUID
	e.crew.friendsByNormName = byNorm
	e.crew.friendsCount = len(friends)
	e.crew.friendsFetchedAt = time.Now()
	e.crew.mu.Unlock()
}

// warmCoplayCache starts (or joins) a low-concurrency (concurrency=2) background fetch of ONLY
// the currently logged-in account's recent 20 match details (`games/{gameId}`) plus L3 friends.
// Background fetching runs on a detached lifecycle context (cancelled on account switch/reset)
// so returning from an HTTP handler after maxWait never aborts the background 20-game warmup.
func (e *Engine) warmCoplayCache(ctx context.Context, client *lcu.Client, gameIDs []string, maxWait time.Duration) {
	if client == nil {
		return
	}
	e.mu.RLock()
	localPUUID := e.localPUUID
	localSID := e.localSummonerID
	e.mu.RUnlock()

	trimmedIDs := make([]string, 0, len(gameIDs))
	seen := make(map[string]bool, len(gameIDs))
	for _, raw := range gameIDs {
		gid := strings.TrimSpace(raw)
		if gid == "" || gid == "0" || seen[gid] {
			continue
		}
		seen[gid] = true
		trimmedIDs = append(trimmedIDs, gid)
		if len(trimmedIDs) >= 20 {
			break
		}
	}

	e.crew.mu.Lock()
	e.crew.initLocked()
	gen := e.crew.generation
	if len(trimmedIDs) > 0 {
		e.crew.recentGameOrder = append([]string(nil), trimmedIDs...)
	} else {
		trimmedIDs = append([]string(nil), e.crew.recentGameOrder...)
	}
	missing := make([]string, 0, len(trimmedIDs))
	for _, gid := range trimmedIDs {
		if _, ok := e.crew.coplayByGameID[gid]; !ok {
			missing = append(missing, gid)
		}
	}
	needFriends := e.crew.friendsFetchedAt.IsZero() || time.Since(e.crew.friendsFetchedAt) >= 2*time.Minute
	if len(missing) == 0 && !needFriends {
		e.crew.mu.Unlock()
		return
	}
	if e.crew.warming {
		// Queue any newly requested uncached IDs so the running worker drains them before finishing.
		if len(missing) > 0 {
			existingPend := make(map[string]bool, len(e.crew.pendingWarmIDs))
			for _, id := range e.crew.pendingWarmIDs {
				existingPend[id] = true
			}
			for _, id := range missing {
				if !existingPend[id] {
					e.crew.pendingWarmIDs = append(e.crew.pendingWarmIDs, id)
					existingPend[id] = true
				}
			}
		}
		ch := e.crew.warmDoneCh
		e.crew.mu.Unlock()
		if maxWait > 0 && ch != nil {
			select {
			case <-ch:
			case <-ctx.Done():
			case <-time.After(maxWait):
			}
		}
		return
	}
	bgCtx, bgCancel := context.WithTimeout(context.Background(), 45*time.Second)
	e.crew.warming = true
	doneCh := make(chan struct{})
	e.crew.warmDoneCh = doneCh
	e.crew.warmCancel = bgCancel
	e.crew.mu.Unlock()

	go func() {
		defer func() {
			bgCancel()
			e.crew.mu.Lock()
			if e.crew.generation == gen {
				e.crew.warming = false
				e.crew.warmCancel = nil
				e.crew.pendingWarmIDs = nil
				e.crew.coplayWarmedAt = time.Now()
			}
			close(doneCh)
			e.crew.mu.Unlock()
			e.notifyUI()
		}()

		// L3: official read-only friends list
		e.refreshFriendsIfStale(bgCtx, client)

		const maxConcurrency = 2
		fetchBatch := func(batch []string) {
			if len(batch) == 0 || bgCtx.Err() != nil {
				return
			}
			// L4: low-concurrency (concurrency=2) fetch of own recent 20 games/{gameId} ONLY
			sem := make(chan struct{}, maxConcurrency)
			var wg sync.WaitGroup
			for _, gid := range batch {
				if bgCtx.Err() != nil {
					break
				}
				wg.Add(1)
				sem <- struct{}{}
				go func(targetGID string) {
					defer wg.Done()
					defer func() { <-sem }()
					if bgCtx.Err() != nil {
						return
					}
					qCtx, cancel := context.WithTimeout(bgCtx, 3*time.Second)
					var detail map[string]any
					err := client.GetJSON(qCtx, "/lol-match-history/v1/games/"+targetGID, &detail)
					cancel()
					if err != nil || len(detail) == 0 {
						return
					}
					rec := lcu.ExtractCoplayFromMatchDetail(detail, localPUUID, localSID)
					if rec == nil {
						return
					}
					e.storeCoplayRecordForGen(rec, gen)
				}(gid)
			}
			wg.Wait()
		}

		fetchBatch(missing)

		// Drain any additional missing gameIDs queued while the first batch was in flight.
		for bgCtx.Err() == nil {
			e.crew.mu.Lock()
			if e.crew.generation != gen || len(e.crew.pendingWarmIDs) == 0 {
				e.crew.mu.Unlock()
				break
			}
			nextBatch := make([]string, 0, len(e.crew.pendingWarmIDs))
			for _, gid := range e.crew.pendingWarmIDs {
				if _, ok := e.crew.coplayByGameID[gid]; !ok {
					nextBatch = append(nextBatch, gid)
				}
			}
			e.crew.pendingWarmIDs = nil
			e.crew.mu.Unlock()
			if len(nextBatch) == 0 {
				break
			}
			fetchBatch(nextBatch)
		}
	}()

	if maxWait > 0 {
		select {
		case <-doneCh:
		case <-ctx.Done():
		case <-time.After(maxWait):
		}
	}
}

func (e *Engine) storeCoplayRecord(rec *lcu.MatchCoplayRecord) {
	if rec == nil || rec.GameID == "" {
		return
	}
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	e.storeCoplayRecordLocked(rec)
}

func (e *Engine) storeCoplayRecordForGen(rec *lcu.MatchCoplayRecord, gen uint64) {
	if rec == nil || rec.GameID == "" {
		return
	}
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	if e.crew.generation != gen {
		return
	}
	e.storeCoplayRecordLocked(rec)
}

func (e *Engine) storeCoplayRecordLocked(rec *lcu.MatchCoplayRecord) {
	e.crew.initLocked()
	if _, exists := e.crew.coplayByGameID[rec.GameID]; !exists {
		e.crew.coplayCacheOrd = append(e.crew.coplayCacheOrd, rec.GameID)
		if len(e.crew.coplayCacheOrd) > 40 {
			evict := e.crew.coplayCacheOrd[0]
			e.crew.coplayCacheOrd = e.crew.coplayCacheOrd[1:]
			delete(e.crew.coplayByGameID, evict)
		}
	}
	e.crew.coplayByGameID[rec.GameID] = rec
}

func (e *Engine) crewCacheSummary() *CrewCacheSummary {
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	return &CrewCacheSummary{
		FriendsCount:     e.crew.friendsCount,
		CoplayGamesCount: len(e.crew.coplayByGameID),
		Warming:          e.crew.warming,
	}
}

func (e *Engine) getPendingCrewConfirm() *PendingCrewConfirmation {
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	if e.crew.pendingConfirm == nil {
		return nil
	}
	cp := *e.crew.pendingConfirm
	cp.SuspectedNames = append([]string(nil), e.crew.pendingConfirm.SuspectedNames...)
	return &cp
}

func (e *Engine) getCrewStatusFlags() (lastSoloSkip string, livePaused bool, pauseReason string) {
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	return e.crew.lastSoloSkip, e.crew.liveCloudPaused, e.crew.livePauseReason
}

// DismissSoloSkipNotice clears the lightweight solo-skip info notice.
func (e *Engine) DismissSoloSkipNotice() {
	e.crew.mu.Lock()
	e.crew.lastSoloSkip = ""
	e.crew.mu.Unlock()
	e.notifyUI()
}

// SetAutoRecordSolo toggles whether pure solo random matches auto-settle and push to cloud (default: false).
func (e *Engine) SetAutoRecordSolo(enabled bool) {
	e.mu.Lock()
	e.cfg.AutoRecordSolo = enabled
	e.saveConfigLocked()
	e.mu.Unlock()
	if enabled {
		e.crew.mu.Lock()
		e.crew.liveCloudPaused = false
		e.crew.livePauseReason = ""
		e.crew.mu.Unlock()
		e.addLog("info", "已开启「单排也自动记账与推送云端」")
	} else {
		e.addLog("info", "已恢复默认单排防污染门禁（纯单排局仅本机 HUD 显示，不自动入账与推云端）")
	}
	e.notifyUI()
}

// evaluateMatchCrew runs the four-level (L1 -> L2 -> L3 -> L4) crew identification algorithm.
func (e *Engine) evaluateMatchCrew(
	ctx context.Context,
	client *lcu.Client,
	gameID string,
	createdAtMs int64,
	isCustom bool,
	players []cloud.MatchIngestPlayer,
	isLivePostGame bool,
) CrewEvaluation {
	e.mu.RLock()
	localPUUID := lcu.CleanPUUID(e.localPUUID)
	localName := normCrewName(e.localGameName)
	e.mu.RUnlock()

	isSelf := func(puuid, name string) bool {
		if localPUUID != "" && lcu.CleanPUUID(puuid) == localPUUID {
			return true
		}
		if localName != "" && normCrewName(name) == localName {
			return true
		}
		return false
	}

	// Custom 10p / custom game -> confirmed crew ONLY when >= 2 human players participated.
	// A 1-person solo custom room (e.g. practice/test room aborted with Abort_TooFewPlayers) is NOT a multiplayer table!
	if isCustom {
		if len(players) < 2 {
			return CrewEvaluation{
				Kind:       CrewVerdictSolo,
				Source:     "L1_custom_solo",
				BadgeLabel: "单人自定义(未成桌)",
				BadgeKind:  "solo",
				CrewSize:   len(players),
				Reason:     "自定义房间仅你 1 人（练习/测试空房），不构成多人内战或坐桌",
			}
		}
		crewPUUIDs := make(map[string]bool, len(players))
		crewNames := make(map[string]bool, len(players))
		crewDisplay := make([]string, 0, len(players))
		for _, p := range players {
			if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
				crewPUUIDs[pu] = true
			}
			if nk := normCrewName(p.SummonerName); nk != "" {
				crewNames[nk] = true
			}
			if !isSelf(p.PUUID, p.SummonerName) {
				if dn := displayShortName(p.SummonerName); dn != "" {
					crewDisplay = append(crewDisplay, dn)
				}
			}
		}
		return CrewEvaluation{
			Kind:        CrewVerdictCustom,
			Source:      "L1_custom",
			BadgeLabel:  fmt.Sprintf("自定义内战 · %d人", len(players)),
			BadgeKind:   "custom",
			CrewSize:    len(players),
			CrewPUUIDs:  crewPUUIDs,
			CrewNames:   crewNames,
			CrewDisplay: crewDisplay,
			Reason:      fmt.Sprintf("自定义内战房间（共 %d 名人类玩家），全体玩家均计入", len(players)),
		}
	}

	// L1: Real-time LobbyHandoffSnapshot (both positive >=2 and negative 1-person solo ironclad proof)
	e.crew.mu.Lock()
	e.crew.initLocked()
	var handoff *LobbyHandoffSnapshot
	if gameID != "" {
		if h, ok := e.crew.handoffByGameID[gameID]; ok {
			handoff = cloneLobbyHandoff(h)
		}
	}
	if handoff == nil && isLivePostGame && e.crew.activeMatchLobby != nil {
		if (e.crew.activeMatchLobby.GameID == "" || e.crew.activeMatchLobby.GameID == gameID) &&
			time.Since(e.crew.activeMatchLobby.ObservedAt) <= 90*time.Minute {
			handoff = cloneLobbyHandoff(e.crew.activeMatchLobby)
		}
	}
	var sessParty *lcu.SessionPartySnapshot
	if gameID != "" {
		if sp, ok := e.crew.sessionPartyByGameID[gameID]; ok {
			sessParty = sp
		}
	}
	if sessParty == nil && isLivePostGame && e.crew.activeSessionParty != nil {
		if e.crew.activeSessionParty.GameID == "" || e.crew.activeSessionParty.GameID == gameID {
			sessParty = e.crew.activeSessionParty
		}
	}
	e.crew.mu.Unlock()

	if handoff != nil {
		if handoff.SoloConfirmed {
			return CrewEvaluation{
				Kind:       CrewVerdictSolo,
				Source:     "L1_solo_lobby",
				BadgeLabel: "单排(大厅1人)",
				BadgeKind:  "solo",
				CrewSize:   1,
				Reason:     "开排前客户端大厅仅你 1 人（实时大厅负向单排铁证）",
			}
		}
		if len(handoff.Members) >= 2 || handoff.IsCustom {
			crewPUUIDs := make(map[string]bool)
			crewNames := make(map[string]bool)
			crewDisplay := make([]string, 0, len(handoff.Members))
			overlapCount := 0
			matchedIdx := make([]bool, len(players))
			claimedNames := make(map[string]bool, len(players))
			// Track which lobby names belong to a member WITHOUT a PUUID (only those may match by name when player has PUUID)
			puuidlessLobbyNames := make(map[string]bool)
			for _, m := range handoff.Members {
				if lcu.CleanPUUID(m.PUUID) == "" {
					if nk := normCrewName(m.GameName); nk != "" {
						puuidlessLobbyNames[nk] = true
					}
					if nk := normCrewName(m.DisplayName); nk != "" {
						puuidlessLobbyNames[nk] = true
					}
				}
			}
			// Pass 1: exact PUUID matches take priority and claim their display name
			for i, p := range players {
				pu := lcu.CleanPUUID(p.PUUID)
				if pu != "" && handoff.MemberPUUIDs[pu] {
					matchedIdx[i] = true
					overlapCount++
					crewPUUIDs[pu] = true
					if nk := normCrewName(p.SummonerName); nk != "" {
						crewNames[nk] = true
						claimedNames[nk] = true
					}
					if !isSelf(pu, p.SummonerName) {
						if dn := displayShortName(p.SummonerName); dn != "" {
							crewDisplay = append(crewDisplay, dn)
						}
					}
				}
			}
			// Pass 2: name fallback only when PUUID is missing on either side and name wasn't claimed
			for i, p := range players {
				if matchedIdx[i] {
					continue
				}
				pu := lcu.CleanPUUID(p.PUUID)
				nk := normCrewName(p.SummonerName)
				if nk != "" && handoff.MemberNames[nk] && !claimedNames[nk] && (pu == "" || puuidlessLobbyNames[nk] || len(handoff.MemberPUUIDs) == 0) {
					matchedIdx[i] = true
					overlapCount++
					if pu != "" {
						crewPUUIDs[pu] = true
					}
					crewNames[nk] = true
					claimedNames[nk] = true
					if !isSelf(pu, p.SummonerName) {
						if dn := displayShortName(p.SummonerName); dn != "" {
							crewDisplay = append(crewDisplay, dn)
						}
					}
				}
			}
			if overlapCount >= 2 {
				return CrewEvaluation{
					Kind:        CrewVerdictConfirmed,
					Source:      "L1_lobby",
					BadgeLabel:  fmt.Sprintf("%d人车队 · 实时大厅", overlapCount),
					BadgeKind:   "crew",
					CrewSize:    overlapCount,
					CrewPUUIDs:  crewPUUIDs,
					CrewNames:   crewNames,
					CrewDisplay: crewDisplay,
					Reason:      fmt.Sprintf("开排前同大厅 %d 人车队铁证，已自动剥离补位路人", overlapCount),
				}
			}
		}
	}

	// L2: Session teamParticipantId (strong auxiliary proof when Riot populates non-zero party IDs)
	if sessParty != nil && sessParty.HasPartyData {
		crewPUUIDs := make(map[string]bool)
		crewNames := make(map[string]bool)
		crewDisplay := make([]string, 0, 5)
		overlapCount := 0
		matchedIdx := make([]bool, len(players))
		claimedNames := make(map[string]bool, len(players))
		for i, p := range players {
			pu := lcu.CleanPUUID(p.PUUID)
			if pu != "" && sessParty.SamePartyPUUIDs[pu] {
				matchedIdx[i] = true
				overlapCount++
				crewPUUIDs[pu] = true
				if nk := normCrewName(p.SummonerName); nk != "" {
					crewNames[nk] = true
					claimedNames[nk] = true
				}
				if !isSelf(pu, p.SummonerName) {
					if dn := displayShortName(p.SummonerName); dn != "" {
						crewDisplay = append(crewDisplay, dn)
					}
				}
			}
		}
		for i, p := range players {
			if matchedIdx[i] {
				continue
			}
			pu := lcu.CleanPUUID(p.PUUID)
			nk := normCrewName(p.SummonerName)
			if nk != "" && sessParty.SamePartyNames[nk] && !claimedNames[nk] && (pu == "" || len(sessParty.SamePartyPUUIDs) == 0) {
				matchedIdx[i] = true
				overlapCount++
				if pu != "" {
					crewPUUIDs[pu] = true
				}
				crewNames[nk] = true
				claimedNames[nk] = true
				if !isSelf(pu, p.SummonerName) {
					if dn := displayShortName(p.SummonerName); dn != "" {
						crewDisplay = append(crewDisplay, dn)
					}
				}
			}
		}
		if overlapCount >= 2 {
			return CrewEvaluation{
				Kind:        CrewVerdictConfirmed,
				Source:      "L2_session",
				BadgeLabel:  fmt.Sprintf("%d人车队 · 同队组排", overlapCount),
				BadgeKind:   "crew",
				CrewSize:    overlapCount,
				CrewPUUIDs:  crewPUUIDs,
				CrewNames:   crewNames,
				CrewDisplay: crewDisplay,
				Reason:      fmt.Sprintf("对局会话 teamParticipantId 确认 %d 人组排", overlapCount),
			}
		}
	}

	// L3 (Official Friends + Local Acquaintance Book) + L4 (Own Recent 20-Game Co-play Cache)
	if client != nil {
		e.refreshFriendsIfStale(ctx, client)
	}

	type coplayAgg struct {
		games map[string]bool
		minTs int64
		maxTs int64
	}
	coplayStats := make(map[string]*coplayAgg)
	recordCoplayHit := func(key, gid string, ts int64) {
		if key == "" || gid == "" {
			return
		}
		agg, ok := coplayStats[key]
		if !ok {
			agg = &coplayAgg{games: make(map[string]bool)}
			coplayStats[key] = agg
		}
		agg.games[gid] = true
		if ts > 0 {
			if agg.minTs == 0 || ts < agg.minTs {
				agg.minTs = ts
			}
			if ts > agg.maxTs {
				agg.maxTs = ts
			}
		}
	}

	e.crew.mu.Lock()
	e.crew.initLocked()
	friendsByPUUID := make(map[string]lcu.FriendInfo, len(e.crew.friendsByPUUID))
	for k, v := range e.crew.friendsByPUUID {
		friendsByPUUID[k] = v
	}
	friendsByNorm := make(map[string]lcu.FriendInfo, len(e.crew.friendsByNormName))
	for k, v := range e.crew.friendsByNormName {
		friendsByNorm[k] = v
	}
	// Gather up to 20 recent cached coplay records
	windowIDs := e.crew.recentGameOrder
	if len(windowIDs) == 0 {
		windowIDs = e.crew.coplayCacheOrd
	}
	seenTargetInWindow := false
	for i, gid := range windowIDs {
		if i >= 20 {
			break
		}
		if gid == gameID && gameID != "" {
			seenTargetInWindow = true
		}
		rec, ok := e.crew.coplayByGameID[gid]
		if !ok || rec == nil || (rec.IsRemake && rec.HumanCount < 2) {
			continue
		}
		for _, cm := range rec.CoPlayers {
			if cm.PUUID != "" {
				recordCoplayHit("puuid:"+cm.PUUID, rec.GameID, rec.CreatedAtMs)
			}
			if cm.NormName != "" {
				recordCoplayHit("name:"+cm.NormName, rec.GameID, rec.CreatedAtMs)
			}
		}
	}
	e.crew.mu.Unlock()

	// Include target match itself in the 20-game co-play counts if not yet cached in recentGameOrder
	targetGID := gameID
	if targetGID == "" {
		targetGID = "__current_match__"
	}
	if !seenTargetInWindow {
		targetTs := createdAtMs
		if targetTs <= 0 && isLivePostGame {
			targetTs = time.Now().UnixMilli()
		}
		for _, p := range players {
			if isSelf(p.PUUID, p.SummonerName) {
				continue
			}
			if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
				recordCoplayHit("puuid:"+pu, targetGID, targetTs)
			}
			if nk := normCrewName(p.SummonerName); nk != "" {
				recordCoplayHit("name:"+nk, targetGID, targetTs)
			}
		}
	}

	lookupCoplayAgg := func(puuid, name string) *coplayAgg {
		var agg *coplayAgg
		if pu := lcu.CleanPUUID(puuid); pu != "" {
			agg = coplayStats["puuid:"+pu]
		}
		if agg == nil {
			if nk := normCrewName(name); nk != "" {
				agg = coplayStats["name:"+nk]
			}
		}
		return agg
	}
	aggCountAndSpan := func(agg *coplayAgg) (int, int64) {
		if agg == nil {
			return 0, 0
		}
		span := int64(0)
		if agg.maxTs > agg.minTs && agg.minTs > 0 {
			span = agg.maxTs - agg.minTs
		}
		return len(agg.games), span
	}

	crewPUUIDs := make(map[string]bool)
	crewNames := make(map[string]bool)
	if localPUUID != "" {
		crewPUUIDs[localPUUID] = true
	}
	if localName != "" {
		crewNames[localName] = true
	}
	crewDisplay := make([]string, 0, len(players))
	suspectedNames := make([]string, 0)
	suspectedRefs := make([]suspectedMemberRef, 0)

	friendCount := 0
	acqCount := 0
	coplayConfirmedCount := 0
	const twoHoursMs = int64(2 * 60 * 60 * 1000)

	type l4Cand struct {
		pu  string
		nk  string
		dn  string
		agg *coplayAgg
		cnt int
		spn int64
	}
	l4Candidates := make([]l4Cand, 0, len(players))

	// First pass: resolve self, L3a (official friends), and L3b (local acquaintance book),
	// keeping strictly non-friend/non-acquaintance players for L4 co-play & 3+ cluster analysis.
	for _, p := range players {
		pu := lcu.CleanPUUID(p.PUUID)
		nk := normCrewName(p.SummonerName)
		dn := displayShortName(p.SummonerName)
		if isSelf(pu, p.SummonerName) {
			if pu != "" {
				crewPUUIDs[pu] = true
			}
			if nk != "" {
				crewNames[nk] = true
			}
			continue
		}

		// L3a: Official read-only LCU friends list (PUUID-strict when both sides have PUUIDs)
		_, isFriendPUUID := friendsByPUUID[pu]
		if pu == "" {
			isFriendPUUID = false
		}
		isFriendName := false
		if !isFriendPUUID && nk != "" {
			if fr, ok := friendsByNorm[nk]; ok {
				if pu == "" || fr.PUUID == "" || fr.PUUID == pu {
					isFriendName = true
				}
			}
		}
		if isFriendPUUID || isFriendName {
			friendCount++
			if pu != "" {
				crewPUUIDs[pu] = true
			}
			if nk != "" {
				crewNames[nk] = true
			}
			if dn != "" {
				crewDisplay = append(crewDisplay, dn)
			}
			continue
		}

		// L3b: Local persistent acquaintance book (aliasMemory / factorMemory > 100 / knownCrew)
		if isAcq, _ := e.damage.IsLocalAcquaintance(pu, dn); isAcq {
			acqCount++
			if pu != "" {
				crewPUUIDs[pu] = true
			}
			if nk != "" {
				crewNames[nk] = true
			}
			if dn != "" {
				crewDisplay = append(crewDisplay, dn)
			}
			continue
		}

		agg := lookupCoplayAgg(pu, p.SummonerName)
		cnt, spanMs := aggCountAndSpan(agg)
		l4Candidates = append(l4Candidates, l4Cand{
			pu:  pu,
			nk:  nk,
			dn:  dn,
			agg: agg,
			cnt: cnt,
			spn: spanMs,
		})
	}

	// Second pass (L4): determine which non-friend candidates belong to a genuine 3+ cluster
	// (at least 2 non-friend repeated teammates who also co-occurred together in a prior recent game).
	priorGameRepeaters := make(map[string]int)
	for _, c := range l4Candidates {
		if c.cnt < 2 || c.agg == nil {
			continue
		}
		for gid := range c.agg.games {
			if gid != "" && gid != targetGID {
				priorGameRepeaters[gid]++
			}
		}
	}
	inNonFriendCluster := func(c l4Cand) bool {
		if c.cnt < 2 || c.agg == nil {
			return false
		}
		for gid := range c.agg.games {
			if gid != "" && gid != targetGID && priorGameRepeaters[gid] >= 2 {
				return true
			}
		}
		return false
	}

	for _, c := range l4Candidates {
		if c.cnt >= 3 || (c.cnt == 2 && (inNonFriendCluster(c) || c.spn > twoHoursMs)) {
			coplayConfirmedCount++
			if c.pu != "" {
				crewPUUIDs[c.pu] = true
			}
			if c.nk != "" {
				crewNames[c.nk] = true
			}
			if c.dn != "" {
				crewDisplay = append(crewDisplay, c.dn)
			}
			continue
		}
		if c.cnt == 2 {
			// Single non-friend met 2 games in a row within <= 2h -> suspected crew (non-blocking confirm!)
			if c.dn != "" {
				suspectedNames = append(suspectedNames, c.dn)
			}
			suspectedRefs = append(suspectedRefs, suspectedMemberRef{PUUID: c.pu, Name: c.dn})
		}
	}

	confirmedMates := friendCount + acqCount + coplayConfirmedCount
	if confirmedMates >= 1 {
		crewSize := 1 + confirmedMates
		label := fmt.Sprintf("%d人车队 · 常玩同队", crewSize)
		src := "L4_coplay"
		if friendCount > 0 {
			label = fmt.Sprintf("%d人车队 · 含%d好友", crewSize, friendCount)
			src = "L3_friends"
		} else if acqCount > 0 {
			label = fmt.Sprintf("%d人车队 · 熟人簿", crewSize)
			src = "L3_friends"
		}
		return CrewEvaluation{
			Kind:           CrewVerdictConfirmed,
			Source:         src,
			BadgeLabel:     label,
			BadgeKind:      "crew",
			CrewSize:       crewSize,
			CrewPUUIDs:     crewPUUIDs,
			CrewNames:      crewNames,
			CrewDisplay:    crewDisplay,
			SuspectedNames: suspectedNames,
			SuspectedRefs:  suspectedRefs,
			Reason:         fmt.Sprintf("已识别 %s，自动剥离补位路人", label),
		}
	}

	if len(suspectedRefs) >= 1 {
		return CrewEvaluation{
			Kind:           CrewVerdictSuspected,
			Source:         "L4_suspected",
			BadgeLabel:     "疑似车友 (连同2场)",
			BadgeKind:      "suspected",
			CrewSize:       1 + len(suspectedRefs),
			SuspectedNames: suspectedNames,
			SuspectedRefs:  suspectedRefs,
			Reason:         fmt.Sprintf("与非好友 %s 在近 20 局内连同 2 场（2 小时内），请确认是否为车友", strings.Join(suspectedNames, "、")),
		}
	}

	return CrewEvaluation{
		Kind:       CrewVerdictSolo,
		Source:     "solo",
		BadgeLabel: "单排(全路人)",
		BadgeKind:  "solo",
		CrewSize:   1,
		Reason:     "未检测到同房车友、好友或常玩队友，判定为单排路人局",
	}
}

// shouldSuppressCloudLiveTelemetry implements Recommendation #3:
// When bound to a shared friend cloud room while playing a pure solo match (and AutoRecordSolo is off),
// pause pushing LiveTelemetry to the cloud webpage so we don't disturb friends' shared room (still shown on local HUD!).
func (e *Engine) shouldSuppressCloudLiveTelemetry(players []cloud.LiveTelemetryPlayer) (bool, string) {
	e.mu.RLock()
	autoSolo := e.cfg.AutoRecordSolo
	localPUUID := lcu.CleanPUUID(e.localPUUID)
	localName := normCrewName(e.localGameName)
	lcuConn := e.lcuStatus == lcu.StatusConnected
	e.mu.RUnlock()

	if autoSolo {
		return false, ""
	}
	ds := e.damage.Snapshot()
	if ds.Mode == damage.ModeCustom10 {
		return false, ""
	}

	curActiveGID := e.getFreshExpectedGameID()
	e.crew.mu.Lock()
	handoff := cloneLobbyHandoff(e.crew.activeMatchLobby)
	sessParty := e.crew.activeSessionParty
	friendsByPUUID := e.crew.friendsByPUUID
	friendsByNorm := e.crew.friendsByNormName
	hasFriends := !e.crew.friendsFetchedAt.IsZero()
	windowIDs := e.crew.recentGameOrder
	if len(windowIDs) == 0 {
		windowIDs = e.crew.coplayCacheOrd
	}
	coplayByName := make(map[string]int)
	coplayByPUUID := make(map[string]int)
	coplayWindowCount := 0
	for i, gid := range windowIDs {
		if i >= 20 {
			break
		}
		rec := e.crew.coplayByGameID[gid]
		if rec == nil {
			continue
		}
		coplayWindowCount++
		for _, cm := range rec.CoPlayers {
			if cm.PUUID != "" {
				coplayByPUUID[cm.PUUID]++
			}
			if cm.NormName != "" {
				coplayByName[cm.NormName]++
			}
		}
	}
	e.crew.mu.Unlock()

	// Drop stale L1 handoff if expired (>90m) or bound to a different game than the current active match
	if handoff != nil {
		if time.Since(handoff.ObservedAt) > 90*time.Minute ||
			(handoff.GameID != "" && curActiveGID != "" && handoff.GameID != curActiveGID) {
			handoff = nil
		}
	}

	// L1 ironclad proof
	if handoff != nil {
		if handoff.SoloConfirmed {
			return true, "单排模式：仅本机 HUD 显示，已暂停推送云端房间"
		}
		if len(handoff.Members) >= 2 || handoff.IsCustom {
			return false, ""
		}
	}

	// If Tab 0 has a real >=2 player roster (either LCU multiplayer lobby or manual friends), allow push
	activeTab0 := 0
	for _, p := range ds.Players {
		if !p.Excluded {
			activeTab0++
		}
	}
	if !ds.Placeholder && activeTab0 >= 2 {
		return false, ""
	}

	// Mid-game launch fallback (no L1 handoff, Tab 0 has <2 real players): check L2 / L3 / L4 overlap on live teammates
	if lcuConn && localPUUID != "" && len(players) >= 2 && (hasFriends || coplayWindowCount > 0 || (sessParty != nil && sessParty.HasPartyData)) {
		if sessParty != nil && sessParty.HasPartyData && (len(sessParty.SamePartyPUUIDs) >= 2 || len(sessParty.SamePartyNames) >= 2) {
			return false, ""
		}
		for _, lp := range players {
			nk := normCrewName(lp.SummonerName)
			if nk == "" || (localName != "" && nk == localName) {
				continue
			}
			if _, ok := friendsByNorm[nk]; ok {
				return false, ""
			}
			if coplayByName[nk] >= 2 {
				return false, ""
			}
			if ok, _ := e.damage.IsLocalAcquaintance("", displayShortName(lp.SummonerName)); ok {
				return false, ""
			}
		}
		// Check floors PUUIDs against friends/acquaintances/L4 regulars
		e.mu.RLock()
		floors := e.floors
		e.mu.RUnlock()
		if floors != nil {
			for _, fe := range floors.Entries {
				pu := lcu.CleanPUUID(fe.PUUID)
				if pu == "" || pu == localPUUID {
					continue
				}
				if _, ok := friendsByPUUID[pu]; ok {
					return false, ""
				}
				if coplayByPUUID[pu] >= 2 {
					return false, ""
				}
				if ok, _ := e.damage.IsLocalAcquaintance(pu, fe.SummonerName); ok {
					return false, ""
				}
			}
		}
		return true, "单排路人局：仅本机 HUD 显示，已暂停推送云端房间"
	}

	return false, ""
}

// ResolvePendingCrewConfirm settles (accept=true) or ignores (accept=false) a suspected-crew match.
func (e *Engine) ResolvePendingCrewConfirm(ctx context.Context, gameID string, accept bool) (*damage.RoundResult, error) {
	e.crew.mu.Lock()
	pending := e.crew.pendingConfirm
	if pending == nil || (strings.TrimSpace(gameID) != "" && pending.GameID != strings.TrimSpace(gameID)) {
		e.crew.mu.Unlock()
		return nil, fmt.Errorf("当前没有待确认的疑似车友对局")
	}
	e.crew.pendingConfirm = nil
	e.crew.mu.Unlock()

	if !accept {
		e.addLog("info", fmt.Sprintf("已按路人忽略本局 (gameId=%s)，未计入今晚总榜", pending.GameID))
		e.notifyUI()
		return nil, nil
	}

	// Record confirmed suspected teammates in persistent local acquaintance book
	crewPUUIDs := make(map[string]bool)
	crewNames := make(map[string]bool)
	e.mu.RLock()
	if pu := lcu.CleanPUUID(e.localPUUID); pu != "" {
		crewPUUIDs[pu] = true
	}
	if nk := normCrewName(e.localGameName); nk != "" {
		crewNames[nk] = true
	}
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	e.mu.RUnlock()

	for _, ref := range pending.crewEval.SuspectedRefs {
		e.damage.AddKnownCrew(ref.PUUID, ref.Name, "confirm_banner")
		if pu := lcu.CleanPUUID(ref.PUUID); pu != "" {
			crewPUUIDs[pu] = true
		}
		if nk := normCrewName(ref.Name); nk != "" {
			crewNames[nk] = true
		}
	}

	opts := damage.IngestOptions{
		KeepLiveRoster: true,
		CrewPUUIDs:     crewPUUIDs,
		CrewNames:      crewNames,
		CrewSummary:    fmt.Sprintf("%d人车队 · 已确认车友", 1+len(pending.crewEval.SuspectedRefs)),
		CrewSource:     "confirm_banner",
	}
	rr, err := e.damage.ApplyMatchIngestWithOptions(pending.payload, opts)
	if err != nil {
		return nil, err
	}

	e.addLog("ok", fmt.Sprintf("已确认车友并入账：第 %d 局胜出 %s", rr.RoundNumber, strings.Join(rr.WinnerLabels, " / ")))

	annotated := pending.payload
	annotated.Players = append([]cloud.MatchIngestPlayer(nil), pending.payload.Players...)
	annotateIngestWithRoundAndRoster(&annotated, rr, e.damage.Snapshot().Players)
	e.mu.Lock()
	stored := annotated
	e.lastIngest = &stored
	e.mu.Unlock()
	e.syncHUD()

	if protocol.IsValidRoomCode(code) && annotated.MatchOutcome != "remake" {
		pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		resp, pushErr := e.cloudClient.PushMatchIngest(pCtx, srv, code, pin, annotated)
		if pushErr != nil {
			e.addLog("error", fmt.Sprintf("云端战绩同步失败（可点「重推最近战绩」重试）: %v", pushErr))
		} else {
			e.mu.Lock()
			if annotated.GameID != "" {
				e.seenGameIDs[annotated.GameID] = true
			}
			e.lastIngestPushed = true
			if resp != nil && !resp.Duplicate {
				e.pushedCount++
			}
			e.mu.Unlock()
			e.addLog("ok", fmt.Sprintf("已同步至云端房间 %s（%s）", code, opts.CrewSummary))
		}
	}
	e.notifyUI()
	return rr, nil
}
