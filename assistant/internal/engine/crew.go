package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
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
	friendsByFullID   map[string]lcu.FriendInfo
	friendsByNormName map[string]lcu.FriendInfo
	friendsByNormList map[string][]lcu.FriendInfo
	friendsCount      int
	friendsFetchedAt  time.Time

	coplayByGameID  map[string]*lcu.MatchCoplayRecord
	coplayCacheOrd  []string
	recentGameOrder []string
	coplayWarmedAt  time.Time
	warming         bool
	closed          bool
	warmDoneCh      chan struct{}
	warmCancel      context.CancelFunc
	pendingWarmIDs  []string

	pendingConfirm      *PendingCrewConfirmation
	lastSoloSkip        string
	lastSoloSkipGameID  string
	lastSoloSkipPayload *cloud.MatchIngestPayload
	liveCloudPaused     bool
	livePauseReason     string
	soloLiveLoggedKey   string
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
	if c.friendsByFullID == nil {
		c.friendsByFullID = make(map[string]lcu.FriendInfo)
	}
	if c.friendsByNormName == nil {
		c.friendsByNormName = make(map[string]lcu.FriendInfo)
	}
	if c.friendsByNormList == nil {
		c.friendsByNormList = make(map[string][]lcu.FriendInfo)
	}
	if c.coplayByGameID == nil {
		c.coplayByGameID = make(map[string]*lcu.MatchCoplayRecord)
	}
}

func fullCrewIDKey(gameName, tagLine string) string {
	s := strings.ToLower(stripStrangerTag(gameName))
	if idx := strings.Index(s, "#"); idx > 0 && idx+1 < len(s) {
		gn := strings.TrimSpace(s[:idx])
		tl := strings.TrimSpace(s[idx+1:])
		if gn != "" && tl != "" {
			return gn + "#" + tl
		}
	}
	gn := normCrewName(gameName)
	tl := strings.ToLower(strings.TrimSpace(tagLine))
	if gn != "" && tl != "" {
		return gn + "#" + tl
	}
	return ""
}

func extractCrewTagLine(raw string) string {
	s := stripStrangerTag(raw)
	idx := strings.Index(s, "#")
	if idx <= 0 || idx+1 >= len(s) {
		return ""
	}
	return strings.TrimSpace(s[idx+1:])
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
	e.crew.friendsByFullID = make(map[string]lcu.FriendInfo)
	e.crew.friendsByNormName = make(map[string]lcu.FriendInfo)
	e.crew.friendsByNormList = make(map[string][]lcu.FriendInfo)
	e.crew.friendsCount = 0
	e.crew.friendsFetchedAt = time.Time{}
	e.crew.coplayByGameID = make(map[string]*lcu.MatchCoplayRecord)
	e.crew.coplayCacheOrd = nil
	e.crew.recentGameOrder = nil
	e.crew.coplayWarmedAt = time.Time{}
	e.crew.pendingConfirm = nil
	e.crew.lastSoloSkip = ""
	e.crew.lastSoloSkipGameID = ""
	e.crew.lastSoloSkipPayload = nil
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
	byFullID := make(map[string]lcu.FriendInfo, len(friends))
	byNorm := make(map[string]lcu.FriendInfo, len(friends))
	byNormList := make(map[string][]lcu.FriendInfo, len(friends))
	for _, fr := range friends {
		if fr.PUUID != "" {
			byPUUID[fr.PUUID] = fr
		}
		if fid := fullCrewIDKey(fr.GameName, fr.TagLine); fid != "" {
			byFullID[fid] = fr
		}
		if nk := normCrewName(fr.GameName); nk != "" {
			byNorm[nk] = fr
			byNormList[nk] = append(byNormList[nk], fr)
		}
		if nk := normCrewName(fr.Name); nk != "" {
			if _, ok := byNorm[nk]; !ok {
				byNorm[nk] = fr
			}
			if normCrewName(fr.GameName) != nk {
				byNormList[nk] = append(byNormList[nk], fr)
			}
		}
	}
	e.crew.mu.Lock()
	if e.crew.generation != gen {
		e.crew.mu.Unlock()
		return
	}
	e.crew.friendsByPUUID = byPUUID
	e.crew.friendsByFullID = byFullID
	e.crew.friendsByNormName = byNorm
	e.crew.friendsByNormList = byNormList
	e.crew.friendsCount = len(friends)
	e.crew.friendsFetchedAt = time.Now()
	e.crew.mu.Unlock()
}

const (
	maxCoplayWindow         = 40
	maxCoplayCache          = 80
	coplayPriorityBatchSize = 20
)

// warmCoplayCache starts (or joins) a low-concurrency (concurrency=2) background fetch of ONLY
// the currently logged-in account's recent match details (`games/{gameId}`, up to 40 games) plus L3 friends,
// updating recentGameOrder to the supplied ordered list (priority first 20, progressive tail for 21..40).
func (e *Engine) warmCoplayCache(ctx context.Context, client *lcu.Client, gameIDs []string, maxWait time.Duration) {
	e.warmCoplayCacheWithOptions(ctx, client, gameIDs, maxWait, true)
}

// warmCoplayRecordsOnly fetches missing `coplayByGameID` records and stale L3 friends WITHOUT
// overwriting `e.crew.recentGameOrder`. Used by ImportTable so importing a 1–2 game table never
// collapses the full 20–40 game L4 co-play window.
func (e *Engine) warmCoplayRecordsOnly(ctx context.Context, client *lcu.Client, gameIDs []string, maxWait time.Duration) {
	e.warmCoplayCacheWithOptions(ctx, client, gameIDs, maxWait, false)
}

func (e *Engine) warmCoplayCacheWithOptions(ctx context.Context, client *lcu.Client, gameIDs []string, maxWait time.Duration, updateWindowOrder bool) {
	if client == nil {
		return
	}
	e.mu.RLock()
	localPUUID := e.localPUUID
	localSID := e.localSummonerID
	tailDelay := e.coplayTailDelay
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
		if len(trimmedIDs) >= maxCoplayWindow {
			break
		}
	}

	e.crew.mu.Lock()
	if e.crew.closed {
		e.crew.mu.Unlock()
		return
	}
	e.crew.initLocked()
	gen := e.crew.generation
	if updateWindowOrder && len(trimmedIDs) > 0 {
		e.crew.recentGameOrder = append([]string(nil), trimmedIDs...)
	} else if len(trimmedIDs) == 0 {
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
	bgCtx, bgCancel := context.WithTimeout(context.Background(), 75*time.Second)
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
		fetchBatch := func(batch []string, stepDelay time.Duration) {
			if len(batch) == 0 || bgCtx.Err() != nil {
				return
			}
			// L4: low-concurrency (concurrency=2) fetch of own recent games/{gameId} ONLY.
			// Track consecutive 503/429 responses so CN server rate-limiting backs off cleanly.
			sem := make(chan struct{}, maxConcurrency)
			var wg sync.WaitGroup
			var errMu sync.Mutex
			consecRateErr := 0
			abortedByRate := false
		fetchLoop:
			for _, gid := range batch {
				if bgCtx.Err() != nil {
					break fetchLoop
				}
				errMu.Lock()
				stop := abortedByRate
				errMu.Unlock()
				if stop {
					break fetchLoop
				}
				if stepDelay > 0 {
					select {
					case <-bgCtx.Done():
						break fetchLoop
					case <-time.After(stepDelay):
					}
				}
				select {
				case sem <- struct{}{}:
				case <-bgCtx.Done():
					break fetchLoop
				}
				wg.Add(1)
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
					if err != nil {
						var httpErr *lcu.HTTPError
						if errors.As(err, &httpErr) && (httpErr.StatusCode == 503 || httpErr.StatusCode == 429) {
							errMu.Lock()
							consecRateErr++
							if consecRateErr >= 3 {
								abortedByRate = true
							}
							errMu.Unlock()
						}
						return
					}
					if len(detail) == 0 {
						return
					}
					errMu.Lock()
					consecRateErr = 0
					errMu.Unlock()
					rec := lcu.ExtractCoplayFromMatchDetail(detail, localPUUID, localSID)
					if rec == nil {
						return
					}
					e.storeCoplayRecordForGen(rec, gen)
				}(gid)
			}
			wg.Wait()
		}

		// Prioritize newest 20 games first, publish UI refresh, then progressively warm remaining tail games.
		if len(missing) <= coplayPriorityBatchSize {
			fetchBatch(missing, 0)
		} else {
			fetchBatch(missing[:coplayPriorityBatchSize], 0)
			e.notifyUI()
			fetchBatch(missing[coplayPriorityBatchSize:], tailDelay)
		}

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
			fetchBatch(nextBatch, tailDelay)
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

// recordCoplayRecord stores a full MatchCoplayRecord (from EOG or match detail) and ensures its
// GameID is registered at the front of recentGameOrder so consecutive live games see full ally+enemy data.
func (e *Engine) recordCoplayRecord(rec *lcu.MatchCoplayRecord) {
	if rec == nil || rec.GameID == "" {
		return
	}
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	e.storeCoplayRecordLocked(rec)
	e.prependRecentGameOrderLocked(rec.GameID)
}

func (e *Engine) prependRecentGameOrderLocked(gid string) {
	if gid == "" {
		return
	}
	for _, existing := range e.crew.recentGameOrder {
		if existing == gid {
			return
		}
	}
	e.crew.recentGameOrder = append([]string{gid}, e.crew.recentGameOrder...)
	if len(e.crew.recentGameOrder) > maxCoplayWindow {
		e.crew.recentGameOrder = e.crew.recentGameOrder[:maxCoplayWindow]
	}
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
	if existing, exists := e.crew.coplayByGameID[rec.GameID]; exists && existing != nil {
		// Never let a stripped ingest-only record (no EnemyCoPlayers, no HumanCount) clobber a
		// complete detail/EOG record that already captured enemy negative signals and remake metadata.
		existingRich := len(existing.EnemyCoPlayers) > 0 || existing.HumanCount > 0
		incomingPartial := len(rec.EnemyCoPlayers) == 0 && rec.HumanCount == 0
		if existingRich && incomingPartial {
			return
		}
	} else {
		e.crew.coplayCacheOrd = append(e.crew.coplayCacheOrd, rec.GameID)
		if len(e.crew.coplayCacheOrd) > maxCoplayCache {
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

func (e *Engine) getCrewStatusFlags() (lastSoloSkip string, lastSoloSkipGameID string, livePaused bool, pauseReason string) {
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	return e.crew.lastSoloSkip, e.crew.lastSoloSkipGameID, e.crew.liveCloudPaused, e.crew.livePauseReason
}

// DismissSoloSkipNotice clears the lightweight solo-skip info notice.
func (e *Engine) DismissSoloSkipNotice() {
	e.crew.mu.Lock()
	e.crew.lastSoloSkip = ""
	e.crew.lastSoloSkipGameID = ""
	e.crew.lastSoloSkipPayload = nil
	e.crew.mu.Unlock()
	e.notifyUI()
}

// canBootstrapRosterFromFloors reports whether it is safe to populate an empty Tab 0 roster
// from ChampSelect / session team floors (e.g. assistant launched mid-ChampSelect or mid-game
// while /lol-lobby/v2/lobby returned 404). Never bootstraps when L1 or L2 already proved solo.
func (e *Engine) canBootstrapRosterFromFloors() bool {
	e.mu.RLock()
	autoSolo := e.cfg.AutoRecordSolo
	e.mu.RUnlock()
	if autoSolo {
		return true
	}
	e.crew.mu.Lock()
	defer e.crew.mu.Unlock()
	if e.crew.activeMatchLobby != nil && e.crew.activeMatchLobby.SoloConfirmed {
		return false
	}
	if e.crew.latestLobby != nil && e.crew.latestLobby.SoloConfirmed && time.Since(e.crew.latestLobby.ObservedAt) <= 15*time.Minute {
		return false
	}
	if e.crew.activeSessionParty != nil && e.crew.activeSessionParty.HasPartyData {
		if len(e.crew.activeSessionParty.SamePartyPUUIDs) < 2 && len(e.crew.activeSessionParty.SamePartyNames) < 2 {
			return false
		}
	}
	return true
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
		e.addLog("info", "已开启「单排也自动算分与推送云端」")
	} else {
		e.addLog("info", "已恢复默认单排防污染门禁（纯单排局仅本机 HUD 显示，不自动计入与推云端）")
	}
	e.notifyUI()
}

// selectCoplayWindow extracts a bounded local window (size <= maxLen) from an ordered list
// of recent game IDs (newest -> oldest), centered around targetGID when present so both recent
// games (0..19) and older games (20..39, e.g. 22-31 game marathons) get accurate 20-game L4 stats
// without doubling the false-positive collision horizon.
func selectCoplayWindow(ids []string, targetGID string, maxLen int) []string {
	if maxLen <= 0 || len(ids) <= maxLen {
		return ids
	}
	if targetGID != "" {
		for idx, gid := range ids {
			if gid == targetGID {
				start := idx - maxLen/2
				if start < 0 {
					start = 0
				}
				end := start + maxLen
				if end > len(ids) {
					end = len(ids)
					start = end - maxLen
					if start < 0 {
						start = 0
					}
				}
				return ids[start:end]
			}
		}
	}
	return ids[:maxLen]
}

func coplayMemberIdentityKey(cm lcu.CoplayMember) string {
	if pu := lcu.CleanPUUID(cm.PUUID); pu != "" {
		return "puuid:" + pu
	}
	if cm.NormName != "" {
		return "name:" + cm.NormName
	}
	return ""
}

// isExemptLockstepRemake reports whether a standard (non-custom) 5-man multiplayer remake should
// be exempted from the default "skip remakes in L4 ally frequency" rule.
// Exemption requires ALL of:
//  1. 4/4 exact teammate lockstep with an immediately adjacent non-remake standard game (within 30m), AND
//  2. 0 enemy overlap with that adjacent game (completely fresh enemy lobby, never a high-ELO 7/10 requeue collision).
func isExemptLockstepRemake(rec *lcu.MatchCoplayRecord, windowRecs []*lcu.MatchCoplayRecord) bool {
	if rec == nil || !rec.IsRemake || rec.IsCustom || len(rec.CoPlayers) != 4 {
		return false
	}
	allySet := make(map[string]bool, 4)
	for _, cm := range rec.CoPlayers {
		if k := coplayMemberIdentityKey(cm); k != "" {
			allySet[k] = true
		}
	}
	if len(allySet) != 4 {
		return false
	}
	enemySet := make(map[string]bool, len(rec.EnemyCoPlayers))
	for _, em := range rec.EnemyCoPlayers {
		if k := coplayMemberIdentityKey(em); k != "" {
			enemySet[k] = true
		}
	}

	// Order non-custom games chronologically (oldest -> newest) so we inspect immediate neighbors.
	ordered := make([]*lcu.MatchCoplayRecord, 0, len(windowRecs))
	for _, r := range windowRecs {
		if r == nil || r.IsCustom || (r.IsRemake && r.HumanCount < 2) {
			continue
		}
		ordered = append(ordered, r)
	}
	hasTimestamps := rec.CreatedAtMs > 0
	if hasTimestamps {
		sort.SliceStable(ordered, func(i, j int) bool {
			if ordered[i].CreatedAtMs != ordered[j].CreatedAtMs {
				return ordered[i].CreatedAtMs < ordered[j].CreatedAtMs
			}
			return ordered[i].GameID < ordered[j].GameID
		})
	}
	recIdx := -1
	for i, r := range ordered {
		if r.GameID == rec.GameID {
			recIdx = i
			break
		}
	}
	if recIdx < 0 {
		return false
	}

	// Find immediate preceding and following non-remake standard games
	var neighbors []*lcu.MatchCoplayRecord
	for i := recIdx - 1; i >= 0; i-- {
		if !ordered[i].IsRemake {
			neighbors = append(neighbors, ordered[i])
			break
		}
	}
	for i := recIdx + 1; i < len(ordered); i++ {
		if !ordered[i].IsRemake {
			neighbors = append(neighbors, ordered[i])
			break
		}
	}

	const maxLockstepGapMs = int64(30 * 60 * 1000)
	for _, adj := range neighbors {
		if adj == nil || adj.IsRemake || adj.IsCustom || len(adj.CoPlayers) != 4 {
			continue
		}
		if rec.CreatedAtMs > 0 && adj.CreatedAtMs > 0 {
			var gapMs int64
			if adj.CreatedAtMs >= rec.CreatedAtMs {
				recDur := rec.DurationSec
				if recDur <= 0 {
					recDur = 240
				}
				gapMs = adj.CreatedAtMs - (rec.CreatedAtMs + int64(recDur)*1000)
			} else {
				adjDur := adj.DurationSec
				if adjDur <= 0 {
					adjDur = 900
				}
				gapMs = rec.CreatedAtMs - (adj.CreatedAtMs + int64(adjDur)*1000)
			}
			if gapMs < 0 {
				gapMs = 0
			}
			if gapMs > maxLockstepGapMs {
				continue
			}
		}

		adjAllies := make(map[string]bool, 4)
		for _, cm := range adj.CoPlayers {
			if k := coplayMemberIdentityKey(cm); k != "" {
				adjAllies[k] = true
			}
		}
		if len(adjAllies) != 4 {
			continue
		}
		allMatch := true
		for k := range allySet {
			if !adjAllies[k] {
				allMatch = false
				break
			}
		}
		if !allMatch {
			continue
		}

		// Require 0 enemy overlap (prevents 7/10 high-ELO remake instant-requeue collision)
		enemyOverlap := false
		for _, em := range adj.EnemyCoPlayers {
			if k := coplayMemberIdentityKey(em); k != "" && enemySet[k] {
				enemyOverlap = true
				break
			}
		}
		if !enemyOverlap {
			for k := range adjAllies {
				if enemySet[k] {
					enemyOverlap = true
					break
				}
			}
		}
		if !enemyOverlap {
			return true
		}
	}
	return false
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
	return e.evaluateMatchCrewWithRemake(ctx, client, gameID, createdAtMs, isCustom, false, players, isLivePostGame)
}

func (e *Engine) evaluateMatchCrewWithRemake(
	ctx context.Context,
	client *lcu.Client,
	gameID string,
	createdAtMs int64,
	isCustom bool,
	isRemake bool,
	players []cloud.MatchIngestPlayer,
	isLivePostGame bool,
) CrewEvaluation {
	e.mu.RLock()
	localPUUID := lcu.CleanPUUID(e.localPUUID)
	localRawName := strings.TrimSpace(e.localGameName)
	localName := normCrewName(localRawName)
	localTagLine := strings.TrimSpace(e.localTagLine)
	e.mu.RUnlock()

	isSelf := func(puuid, name string) bool {
		cp := lcu.CleanPUUID(puuid)
		// When BOTH sides carry non-empty PUUIDs, strictly compare PUUID so a duplicate-name
		// stranger (e.g. 眼泪成诗#96365 vs 眼泪成诗#45213) is NEVER mistaken for self.
		if localPUUID != "" && cp != "" {
			return cp == localPUUID
		}
		if localName != "" && normCrewName(name) == localName {
			if localTagLine != "" {
				if tag := extractCrewTagLine(name); tag != "" && !strings.EqualFold(tag, localTagLine) {
					return false
				}
			}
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
	coplayByPUUID := make(map[string]*coplayAgg)
	coplayByNameOnly := make(map[string]*coplayAgg)
	coplayByAnyName := make(map[string]*coplayAgg)
	enemyByPUUID := make(map[string]map[string]bool)
	enemyByNameOnly := make(map[string]map[string]bool)
	enemyByAnyName := make(map[string]map[string]bool)

	recordAggHit := func(m map[string]*coplayAgg, key, gid string, ts int64) {
		if key == "" || gid == "" {
			return
		}
		agg, ok := m[key]
		if !ok {
			agg = &coplayAgg{games: make(map[string]bool)}
			m[key] = agg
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
	recordEnemyHit := func(m map[string]map[string]bool, key, gid string) {
		if key == "" || gid == "" {
			return
		}
		if m[key] == nil {
			m[key] = make(map[string]bool)
		}
		m[key][gid] = true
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
	windowIDs := e.crew.recentGameOrder
	if len(windowIDs) == 0 {
		windowIDs = e.crew.coplayCacheOrd
	}
	selectedIDs := selectCoplayWindow(windowIDs, gameID, 20)
	windowRecs := make([]*lcu.MatchCoplayRecord, 0, len(selectedIDs))
	seenTargetInWindow := false
	for _, gid := range selectedIDs {
		if rec, ok := e.crew.coplayByGameID[gid]; ok && rec != nil {
			windowRecs = append(windowRecs, rec)
			if gid == gameID && gameID != "" {
				seenTargetInWindow = true
				if rec.IsRemake {
					isRemake = true
				}
			}
		}
	}
	e.crew.mu.Unlock()

	for _, rec := range windowRecs {
		if rec.IsRemake && rec.HumanCount < 2 {
			continue
		}
		// Standard non-custom opponents provide negative same-pool collision evidence (including standard remakes).
		if !rec.IsCustom {
			for _, em := range rec.EnemyCoPlayers {
				epu := lcu.CleanPUUID(em.PUUID)
				if epu != "" {
					recordEnemyHit(enemyByPUUID, epu, rec.GameID)
				} else if em.NormName != "" {
					recordEnemyHit(enemyByNameOnly, em.NormName, rec.GameID)
				}
				if em.NormName != "" {
					recordEnemyHit(enemyByAnyName, em.NormName, rec.GameID)
				}
			}
		}
		// Align L4 remake accounting with live path: skip remakes by default; exempt ONLY 4/4 lockstep
		// 5-man remakes with 0 enemy overlap against an immediately adjacent real game.
		if rec.IsRemake && !isExemptLockstepRemake(rec, windowRecs) {
			continue
		}
		for _, cm := range rec.CoPlayers {
			cpu := lcu.CleanPUUID(cm.PUUID)
			if cpu != "" {
				recordAggHit(coplayByPUUID, cpu, rec.GameID, rec.CreatedAtMs)
			} else if cm.NormName != "" {
				recordAggHit(coplayByNameOnly, cm.NormName, rec.GameID, rec.CreatedAtMs)
			}
			if cm.NormName != "" {
				recordAggHit(coplayByAnyName, cm.NormName, rec.GameID, rec.CreatedAtMs)
			}
		}
	}

	// Include target match itself in the 20-game co-play counts if not yet cached in window
	// (non-exempt remakes never self-inflate L4 ally counts).
	targetGID := gameID
	if targetGID == "" {
		targetGID = "__current_match__"
	}
	if !seenTargetInWindow && !isRemake {
		targetTs := createdAtMs
		if targetTs <= 0 && isLivePostGame {
			targetTs = time.Now().UnixMilli()
		}
		for _, p := range players {
			if isSelf(p.PUUID, p.SummonerName) {
				continue
			}
			pu := lcu.CleanPUUID(p.PUUID)
			nk := normCrewName(p.SummonerName)
			if pu != "" {
				recordAggHit(coplayByPUUID, pu, targetGID, targetTs)
			} else if nk != "" {
				recordAggHit(coplayByNameOnly, nk, targetGID, targetTs)
			}
			if nk != "" {
				recordAggHit(coplayByAnyName, nk, targetGID, targetTs)
			}
		}
	}

	mergeAggs := func(a, b *coplayAgg) *coplayAgg {
		if a == nil {
			return b
		}
		if b == nil {
			return a
		}
		merged := &coplayAgg{
			games: make(map[string]bool, len(a.games)+len(b.games)),
			minTs: a.minTs,
			maxTs: a.maxTs,
		}
		for gid := range a.games {
			merged.games[gid] = true
		}
		for gid := range b.games {
			merged.games[gid] = true
		}
		if b.minTs > 0 && (merged.minTs == 0 || b.minTs < merged.minTs) {
			merged.minTs = b.minTs
		}
		if b.maxTs > merged.maxTs {
			merged.maxTs = b.maxTs
		}
		return merged
	}
	lookupCoplayAgg := func(puuid, name string) *coplayAgg {
		pu := lcu.CleanPUUID(puuid)
		nk := normCrewName(name)
		if pu != "" {
			return mergeAggs(coplayByPUUID[pu], coplayByNameOnly[nk])
		}
		if nk != "" {
			return coplayByAnyName[nk]
		}
		return nil
	}
	lookupEnemyCount := func(puuid, name string) int {
		pu := lcu.CleanPUUID(puuid)
		nk := normCrewName(name)
		if pu != "" {
			a := enemyByPUUID[pu]
			b := enemyByNameOnly[nk]
			if len(b) == 0 {
				return len(a)
			}
			if len(a) == 0 {
				return len(b)
			}
			seen := make(map[string]bool, len(a)+len(b))
			for g := range a {
				seen[g] = true
			}
			for g := range b {
				seen[g] = true
			}
			return len(seen)
		}
		if nk != "" {
			return len(enemyByAnyName[nk])
		}
		return 0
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
		pu       string
		nk       string
		dn       string
		agg      *coplayAgg
		cnt      int
		spn      int64
		enemyCnt int
	}
	l4Candidates := make([]l4Cand, 0, len(players))

	// First pass: resolve self, L3a (official friends), and L3b (local acquaintance book),
	// keeping strictly non-friend/non-acquaintance players for L4 co-play & cluster analysis.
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
					if fr.TagLine == "" || extractCrewTagLine(p.SummonerName) == "" || strings.EqualFold(fr.TagLine, extractCrewTagLine(p.SummonerName)) {
						isFriendName = true
					}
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
		if isAcq, _ := e.damage.IsLocalAcquaintance(pu, p.SummonerName); isAcq {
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
		enemyCnt := lookupEnemyCount(pu, p.SummonerName)
		l4Candidates = append(l4Candidates, l4Cand{
			pu:       pu,
			nk:       nk,
			dn:       dn,
			agg:      agg,
			cnt:      cnt,
			spn:      spanMs,
			enemyCnt: enemyCnt,
		})
	}

	// Second pass (L4): strict lockstep cluster detection for pure cnt == 2 candidates.
	// - NEVER triggers when the match already has a confirmed core teammate (L3 friend / acquaintance / cnt>=3 core),
	//   preventing a 2-man or 3-man stranger premade filling the remaining team slots for 2 consecutive games
	//   (e.g. 眼泪成诗#45213 + 一拍兩散 matching a 3-man stranger squad twice on 10-12) from hijacking/splitting the table.
	// - NEVER counts candidates who also appeared as enemies in the window (enemyCnt > 0).
	// - Requires >= 3 pure cnt == 2 teammates co-occurring in the same prior game (4+ person non-friend squad).
	core3Count := 0
	for _, c := range l4Candidates {
		if c.cnt >= 3 && c.enemyCnt < c.cnt {
			core3Count++
		}
	}
	hasConfirmedCore := (friendCount + acqCount + core3Count) > 0

	pure2PriorGameCount := make(map[string]int)
	if !hasConfirmedCore {
		for _, c := range l4Candidates {
			if c.cnt != 2 || c.enemyCnt > 0 || c.agg == nil {
				continue
			}
			for gid := range c.agg.games {
				if gid != "" && gid != targetGID {
					pure2PriorGameCount[gid]++
				}
			}
		}
	}
	inNonFriendCluster := func(c l4Cand) bool {
		if hasConfirmedCore || c.cnt != 2 || c.enemyCnt > 0 || c.agg == nil {
			return false
		}
		for gid := range c.agg.games {
			if gid != "" && gid != targetGID && pure2PriorGameCount[gid] >= 3 {
				return true
			}
		}
		return false
	}

	maxSusSpan := int64(0)
	hasPoolConflictSus := false
	for _, c := range l4Candidates {
		// Confirmed:
		// - >= 3 co-play games in 20-game window (unless enemyCnt >= cnt, i.e. high-ELO 50/50 pool regular)
		// - cnt == 2 with enemyCnt == 0 inside a strict 4+ person pure lockstep cluster
		// Note: cnt == 2 with span > 2h (even enemyCnt == 0, e.g. high-ELO afternoon+evening pool collision)
		// is downgraded to Suspected instead of auto-Confirming fake 1-game tables.
		if (c.cnt >= 3 && c.enemyCnt < c.cnt) || (c.cnt == 2 && c.enemyCnt == 0 && inNonFriendCluster(c)) {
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
		if (c.cnt == 2 && c.enemyCnt == 0) || (c.cnt >= 3 && c.enemyCnt >= c.cnt) {
			if c.cnt >= 3 && c.enemyCnt >= c.cnt {
				hasPoolConflictSus = true
			}
			if c.spn > maxSusSpan {
				maxSusSpan = c.spn
			}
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
		badge := "疑似车友 (同队2场)"
		spanNote := "2 小时内"
		if maxSusSpan > twoHoursMs {
			spanNote = "跨时段"
		}
		reason := fmt.Sprintf("与非好友 %s 在近 20 局内同队 2 场（%s），请确认是否为车友", strings.Join(suspectedNames, "、"), spanNote)
		if hasPoolConflictSus {
			badge = "疑似同池撞车"
			reason = fmt.Sprintf("与非好友 %s 同队与对位次数相近（疑似高分段同池撞车），请确认是否为车友", strings.Join(suspectedNames, "、"))
		}
		return CrewEvaluation{
			Kind:           CrewVerdictSuspected,
			Source:         "L4_suspected",
			BadgeLabel:     badge,
			BadgeKind:      "suspected",
			CrewSize:       1 + len(suspectedRefs),
			SuspectedNames: suspectedNames,
			SuspectedRefs:  suspectedRefs,
			Reason:         reason,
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

// shouldSuppressCloudLiveTelemetry implements the solo-queue cloud live-telemetry guard:
// When bound to a shared friend cloud room while playing a pure solo match (or during cold-start
// before crew evidence is available) with AutoRecordSolo off, pause pushing LiveTelemetry to the
// cloud webpage so friends' shared room is never disturbed (still rendered on local Win32 HUD!).
func (e *Engine) shouldSuppressCloudLiveTelemetry(players []cloud.LiveTelemetryPlayer) (bool, string) {
	e.mu.RLock()
	autoSolo := e.cfg.AutoRecordSolo
	roomCode := e.cfg.RoomCode
	localPUUID := lcu.CleanPUUID(e.localPUUID)
	localRawName := strings.TrimSpace(e.localGameName)
	localName := normCrewName(localRawName)
	localTagLine := strings.TrimSpace(e.localTagLine)
	lcuConn := e.lcuStatus == lcu.StatusConnected
	floors := e.floors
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
	friendsByPUUID := make(map[string]lcu.FriendInfo, len(e.crew.friendsByPUUID))
	for k, v := range e.crew.friendsByPUUID {
		friendsByPUUID[k] = v
	}
	friendsByFullID := make(map[string]lcu.FriendInfo, len(e.crew.friendsByFullID))
	for k, v := range e.crew.friendsByFullID {
		friendsByFullID[k] = v
	}
	friendsByNormList := make(map[string][]lcu.FriendInfo, len(e.crew.friendsByNormList))
	for k, list := range e.crew.friendsByNormList {
		friendsByNormList[k] = append([]lcu.FriendInfo(nil), list...)
	}
	// Back-compat for unit tests that directly populate friendsByNormName without friendsByNormList
	for k, fr := range e.crew.friendsByNormName {
		if len(friendsByNormList[k]) == 0 {
			friendsByNormList[k] = []lcu.FriendInfo{fr}
		}
		if fid := fullCrewIDKey(fr.GameName, fr.TagLine); fid != "" {
			if _, exists := friendsByFullID[fid]; !exists {
				friendsByFullID[fid] = fr
			}
		}
	}
	hasFriends := !e.crew.friendsFetchedAt.IsZero()
	windowIDs := e.crew.recentGameOrder
	if len(windowIDs) == 0 {
		windowIDs = e.crew.coplayCacheOrd
	}
	selectedIDs := selectCoplayWindow(windowIDs, curActiveGID, 20)
	coplayByPUUID := make(map[string]int)
	coplayByFullID := make(map[string]int)
	enemyByPUUID := make(map[string]int)
	enemyByFullID := make(map[string]int)
	// Per-normName count is tracked as the MAX count of any SINGLE PUUID (never summed across distinct PUUIDs!)
	coplayPerNormPUUID := make(map[string]map[string]int)
	enemyPerNormPUUID := make(map[string]map[string]int)
	coplayWindowCount := 0
	for _, gid := range selectedIDs {
		rec := e.crew.coplayByGameID[gid]
		if rec == nil {
			continue
		}
		if !rec.IsCustom {
			for _, em := range rec.EnemyCoPlayers {
				epu := lcu.CleanPUUID(em.PUUID)
				if epu != "" {
					enemyByPUUID[epu]++
				}
				if fid := fullCrewIDKey(em.DisplayName, em.TagLine); fid != "" {
					enemyByFullID[fid]++
				}
				if em.NormName != "" {
					idKey := epu
					if idKey == "" {
						idKey = "puuidless:" + em.NormName
					}
					if enemyPerNormPUUID[em.NormName] == nil {
						enemyPerNormPUUID[em.NormName] = make(map[string]int)
					}
					enemyPerNormPUUID[em.NormName][idKey]++
				}
			}
		}
		if rec.IsRemake {
			continue
		}
		coplayWindowCount++
		for _, cm := range rec.CoPlayers {
			cpu := lcu.CleanPUUID(cm.PUUID)
			if cpu != "" {
				coplayByPUUID[cpu]++
			}
			if fid := fullCrewIDKey(cm.DisplayName, cm.TagLine); fid != "" {
				coplayByFullID[fid]++
			}
			if cm.NormName != "" {
				idKey := cpu
				if idKey == "" {
					idKey = "puuidless:" + cm.NormName
				}
				if coplayPerNormPUUID[cm.NormName] == nil {
					coplayPerNormPUUID[cm.NormName] = make(map[string]int)
				}
				coplayPerNormPUUID[cm.NormName][idKey]++
			}
		}
	}
	e.crew.mu.Unlock()

	coplayConfirmedByNorm := func(nk string) bool {
		for idKey, cnt := range coplayPerNormPUUID[nk] {
			if cnt >= 2 && enemyPerNormPUUID[nk][idKey] < cnt+1 {
				return true
			}
		}
		return false
	}

	// Build floors PUUID resolution maps FIRST so both Tab 0 overlap checks and L3/L4 checks
	// strictly respect ChampSelect PUUIDs (preventing a duplicate-name stranger in LiveClient
	// from matching a PUUID-known Tab 0 friend whose TagLine is blank!).
	floorPUUIDByFull := make(map[string]string)
	floorPUUIDByChamp := make(map[string]string)
	floorPUUIDByFloor := make(map[int]string)
	floorPUUIDByNorm := make(map[string]string)
	floorNormCounts := make(map[string]int)
	if floors != nil {
		for _, fe := range floors.Entries {
			if nk := normCrewName(fe.SummonerName); nk != "" {
				floorNormCounts[nk]++
			}
		}
		for _, fe := range floors.Entries {
			pu := lcu.CleanPUUID(fe.PUUID)
			if pu == "" {
				continue
			}
			if fe.Floor > 0 {
				floorPUUIDByFloor[fe.Floor] = pu
			}
			if fid := fullCrewIDKey(fe.SummonerName, fe.TagLine); fid != "" {
				floorPUUIDByFull[fid] = pu
			}
			if ck := strings.ToLower(strings.TrimSpace(fe.ChampionName)); ck != "" {
				floorPUUIDByChamp[ck] = pu
			}
			if nk := normCrewName(fe.SummonerName); nk != "" && floorNormCounts[nk] == 1 {
				floorPUUIDByNorm[nk] = pu
			}
		}
	}
	resolveFloorPUUID := func(lp cloud.LiveTelemetryPlayer) string {
		if fid := fullCrewIDKey(lp.SummonerName, ""); fid != "" {
			if pu := floorPUUIDByFull[fid]; pu != "" {
				return pu
			}
		}
		if lp.Floor > 0 {
			if pu := floorPUUIDByFloor[lp.Floor]; pu != "" {
				return pu
			}
		}
		if lp.ChampionName != "" {
			if pu := floorPUUIDByChamp[strings.ToLower(strings.TrimSpace(lp.ChampionName))]; pu != "" {
				return pu
			}
		}
		if nk := normCrewName(lp.SummonerName); nk != "" {
			if pu := floorPUUIDByNorm[nk]; pu != "" {
				return pu
			}
		}
		return ""
	}

	isSelfLivePlayer := func(lp cloud.LiveTelemetryPlayer, resolvedPU string) bool {
		if localPUUID != "" && resolvedPU != "" {
			return resolvedPU == localPUUID
		}
		nk := normCrewName(lp.SummonerName)
		if nk == "" || localName == "" || nk != localName {
			return false
		}
		if localTagLine != "" {
			if tag := extractCrewTagLine(lp.SummonerName); tag != "" && !strings.EqualFold(tag, localTagLine) {
				return false
			}
		}
		return true
	}

	isSelfTab0Player := func(p damage.Player) bool {
		ppu := lcu.CleanPUUID(p.PUUID)
		if localPUUID != "" && ppu != "" {
			return ppu == localPUUID
		}
		if localName != "" && ((p.GameName != "" && normCrewName(p.GameName) == localName) || normCrewName(p.Name) == localName) {
			if localTagLine != "" && p.TagLine != "" && !strings.EqualFold(p.TagLine, localTagLine) {
				return false
			}
			return true
		}
		return false
	}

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

	// Tab 0 >=2 active roster allows cloud push ONLY if at least 1 non-self, non-excluded Tab 0
	// teammate accurately overlaps with the current match's floors or LiveClient teammates!
	var activeTab0Teammates []damage.Player
	activeTab0 := 0
	for _, p := range ds.Players {
		if p.Excluded {
			continue
		}
		activeTab0++
		if !isSelfTab0Player(p) {
			activeTab0Teammates = append(activeTab0Teammates, p)
		}
	}
	if !ds.Placeholder && activeTab0 >= 2 && len(activeTab0Teammates) > 0 {
		// Check floors PUUIDs / full Riot IDs / names against non-self Tab 0 players first
		if floors != nil {
			for _, fe := range floors.Entries {
				fpu := lcu.CleanPUUID(fe.PUUID)
				if localPUUID != "" && fpu != "" && fpu == localPUUID {
					continue
				}
				fFull := fullCrewIDKey(fe.SummonerName, fe.TagLine)
				fNorm := normCrewName(fe.SummonerName)
				for _, tp := range activeTab0Teammates {
					tpu := lcu.CleanPUUID(tp.PUUID)
					if fpu != "" && tpu != "" {
						if fpu == tpu {
							return false, ""
						}
						continue
					}
					if fFull != "" && tp.TagLine != "" {
						if fullCrewIDKey(tp.GameName, tp.TagLine) == fFull || fullCrewIDKey(tp.Name, tp.TagLine) == fFull {
							return false, ""
						}
						continue
					}
					if fNorm != "" && ((tp.GameName != "" && normCrewName(tp.GameName) == fNorm) || normCrewName(tp.Name) == fNorm) {
						return false, ""
					}
				}
			}
		}
		// Check LiveClient players against non-self Tab 0 players (skip players whose exact PUUID
		// was already authoritatively resolved & checked via floors above!)
		for _, lp := range players {
			resolvedPU := resolveFloorPUUID(lp)
			if isSelfLivePlayer(lp, resolvedPU) || resolvedPU != "" {
				continue
			}
			lpFull := fullCrewIDKey(lp.SummonerName, "")
			lpNorm := normCrewName(lp.SummonerName)
			lpTag := extractCrewTagLine(lp.SummonerName)
			for _, tp := range activeTab0Teammates {
				if lpFull != "" && tp.TagLine != "" {
					if fullCrewIDKey(tp.GameName, tp.TagLine) == lpFull || fullCrewIDKey(tp.Name, tp.TagLine) == lpFull {
						return false, ""
					}
					continue
				}
				if lpTag != "" && tp.TagLine != "" && !strings.EqualFold(lpTag, tp.TagLine) {
					continue
				}
				if lpNorm != "" && ((tp.GameName != "" && normCrewName(tp.GameName) == lpNorm) || normCrewName(tp.Name) == lpNorm) {
					return false, ""
				}
			}
		}
	}

	// L2 session party proof
	if sessParty != nil && sessParty.HasPartyData && (len(sessParty.SamePartyPUUIDs) >= 2 || len(sessParty.SamePartyNames) >= 2) {
		return false, ""
	}

	// L3 / L4 check: inspect floors.Entries exact PUUID FIRST (highest fidelity against duplicate names!)
	if floors != nil {
		for _, fe := range floors.Entries {
			pu := lcu.CleanPUUID(fe.PUUID)
			if pu == "" {
				continue
			}
			if localPUUID != "" && pu == localPUUID {
				continue
			}
			if _, ok := friendsByPUUID[pu]; ok {
				return false, ""
			}
			if coplayByPUUID[pu] >= 2 && enemyByPUUID[pu] < coplayByPUUID[pu]+1 {
				return false, ""
			}
			fullDisplay := fe.SummonerName
			if fe.TagLine != "" && fullDisplay != "" && !strings.Contains(fullDisplay, "#") {
				fullDisplay = fullDisplay + "#" + fe.TagLine
			}
			if ok, _ := e.damage.IsLocalAcquaintance(pu, fullDisplay); ok {
				return false, ""
			}
		}
	}

	// LiveClient teammates check (full gameName#tagLine priority; skip bare-name fallback if floors already resolved an exact PUUID!)
	matchFriendByLiveName := func(raw string) bool {
		fid := fullCrewIDKey(raw, "")
		if fid != "" {
			if _, ok := friendsByFullID[fid]; ok {
				return true
			}
		}
		nk := normCrewName(raw)
		if nk == "" {
			return false
		}
		lpTag := extractCrewTagLine(raw)
		for _, fr := range friendsByNormList[nk] {
			if lpTag != "" && fr.TagLine != "" && !strings.EqualFold(lpTag, fr.TagLine) {
				continue
			}
			return true
		}
		return false
	}

	for _, lp := range players {
		resolvedFloorPU := resolveFloorPUUID(lp)
		if isSelfLivePlayer(lp, resolvedFloorPU) || resolvedFloorPU != "" {
			continue
		}
		// Local acquaintance book (disk-backed) works consistently even before LCU friends/coplay finish warming
		if ok, _ := e.damage.IsLocalAcquaintance("", lp.SummonerName); ok {
			return false, ""
		}
		if !(hasFriends || coplayWindowCount > 0) {
			continue
		}
		if matchFriendByLiveName(lp.SummonerName) {
			return false, ""
		}
		if fid := fullCrewIDKey(lp.SummonerName, ""); fid != "" {
			if coplayByFullID[fid] >= 2 && enemyByFullID[fid] < coplayByFullID[fid]+1 {
				return false, ""
			}
			// Only fall back to single-PUUID normName count if we have NO tagLine-indexed entries for this name
			nk := normCrewName(lp.SummonerName)
			hasOtherTagForName := false
			for k := range coplayByFullID {
				if strings.HasPrefix(k, nk+"#") && k != fid {
					hasOtherTagForName = true
					break
				}
			}
			if !hasOtherTagForName && coplayConfirmedByNorm(nk) {
				return false, ""
			}
		} else if nk := normCrewName(lp.SummonerName); nk != "" && coplayConfirmedByNorm(nk) {
			return false, ""
		}
	}

	if lcuConn && localPUUID != "" && (hasFriends || coplayWindowCount > 0 || (sessParty != nil && sessParty.HasPartyData)) {
		return true, "单排路人局：仅本机 HUD 显示，已暂停推送云端房间"
	}

	// Cold-start Fail-Closed when bound to a shared cloud room with AutoRecordSolo=false:
	// hold cloud push until LCU / friends / co-play / Tab 0 overlap confirms a crew match
	// (prevents leaking the first frame of a solo match into friends' shared room!).
	if protocol.IsValidRoomCode(roomCode) {
		return true, "正在识别车队：暂仅本机 HUD 显示，确认车队后自动同步云端"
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
	curPhase := e.phase
	curActiveGID := e.lastActiveGameID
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

	inNewMatch := curPhase == "ChampSelect" ||
		((curPhase == "GameStart" || curPhase == "InProgress" || curPhase == "Reconnect") &&
			(curActiveGID == "" || curActiveGID != pending.payload.GameID))
	opts := damage.IngestOptions{
		KeepLiveRoster:          true,
		UseLiveGroupsIfMatching: !inNewMatch,
		PreserveLiveSetup:       inNewMatch,
		CrewPUUIDs:              crewPUUIDs,
		CrewNames:               crewNames,
		CrewSummary:             fmt.Sprintf("%d人车队 · 已确认车友", 1+len(pending.crewEval.SuspectedRefs)),
		CrewSource:              "confirm_banner",
	}
	rr, err := e.damage.ApplyMatchIngestWithOptions(pending.payload, opts)
	if err != nil {
		return nil, err
	}

	e.addLog("ok", fmt.Sprintf("已确认车友并计入：第 %d 局胜出 %s", rr.RoundNumber, strings.Join(rr.WinnerLabels, " / ")))

	annotated := pending.payload
	annotated.Players = append([]cloud.MatchIngestPlayer(nil), pending.payload.Players...)
	annotateIngestWithRoundAndSnapshot(&annotated, rr, e.damage.Snapshot())
	e.mu.Lock()
	stored := annotated
	e.lastIngest = &stored
	e.mu.Unlock()
	e.syncHUD()

	if protocol.IsValidRoomCode(code) && annotated.MatchOutcome != "remake" {
		if err := e.showTotalsFirst(ctx); !e.skipPostGameIngest(err) {
			pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			resp, pushErr := e.cloudClient.PushMatchIngest(pCtx, srv, code, pin, annotated)
			if pushErr != nil {
				e.addLog("error", fmt.Sprintf("这一局的战绩没有推到网页（可点「重新同步到网页」重试）: %v", pushErr))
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
	}
	e.notifyUI()
	return rr, nil
}

// AcceptLastSoloSkip lets the host override a solo-guard interception in 1 click ("这局是开黑 · 立刻计入"),
// settling the stored post-game payload directly into tonight's ledger and pushing to the bound cloud room.
func (e *Engine) AcceptLastSoloSkip(ctx context.Context, gameID string) (*damage.RoundResult, error) {
	e.crew.mu.Lock()
	stored := e.crew.lastSoloSkipPayload
	storedGID := e.crew.lastSoloSkipGameID
	if stored == nil || (strings.TrimSpace(gameID) != "" && storedGID != strings.TrimSpace(gameID)) {
		e.crew.mu.Unlock()
		return nil, fmt.Errorf("当前没有待补记的被拦截对局，请点击「导入近期战绩」手动选取")
	}
	payload := *stored
	payload.Players = append([]cloud.MatchIngestPlayer(nil), stored.Players...)
	e.crew.lastSoloSkip = ""
	e.crew.lastSoloSkipGameID = ""
	e.crew.lastSoloSkipPayload = nil
	e.crew.mu.Unlock()

	e.mu.RLock()
	curPhase := e.phase
	curActiveGID := e.lastActiveGameID
	e.mu.RUnlock()
	inNewMatch := curPhase == "ChampSelect" ||
		((curPhase == "GameStart" || curPhase == "InProgress" || curPhase == "Reconnect") &&
			(curActiveGID == "" || curActiveGID != payload.GameID))
	opts := damage.IngestOptions{
		KeepLiveRoster:          true,
		UseLiveGroupsIfMatching: !inNewMatch,
		PreserveLiveSetup:       inNewMatch,
		CrewSummary:             "手动确认开黑",
		CrewSource:              "solo_accept",
	}
	rr, err := e.damage.ApplyMatchIngestWithOptions(payload, opts)
	if err != nil {
		return nil, err
	}

	e.addLog("ok", fmt.Sprintf("已补记该局至今晚算分板：第 %d 局胜出 %s", rr.RoundNumber, strings.Join(rr.WinnerLabels, " / ")))

	annotated := payload
	annotated.Players = append([]cloud.MatchIngestPlayer(nil), payload.Players...)
	annotateIngestWithRoundAndSnapshot(&annotated, rr, e.damage.Snapshot())
	e.mu.Lock()
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	cp := annotated
	e.lastIngest = &cp
	e.lastIngestAt = time.Now().Format("15:04:05")
	e.lastIngestPushed = false
	e.mu.Unlock()
	e.syncHUD()

	if protocol.IsValidRoomCode(code) && annotated.MatchOutcome != "remake" {
		if err := e.showTotalsFirst(ctx); !e.skipPostGameIngest(err) {
			pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			resp, pushErr := e.cloudClient.PushMatchIngest(pCtx, srv, code, pin, annotated)
			if pushErr != nil {
				e.addLog("error", fmt.Sprintf("这一局的战绩没有推到网页（可点「重新同步到网页」重试）: %v", pushErr))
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
				e.addLog("ok", fmt.Sprintf("已同步该局战绩至云端房间 %s", code))
			}
		}
	}
	e.notifyUI()
	return rr, nil
}
