package damage

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

// Factor stores a player's personal multiplier in integer hundredths [100, 500] (1.00x .. 5.00x).
type Factor int

const (
	MinFactor     Factor = 100 // 1.00x
	DefaultFactor Factor = 100 // 1.00x
	MaxFactor     Factor = 500 // 5.00x
)

type Mode string

const (
	Mode221      Mode = "2+2+1"
	ModeSolo     Mode = "solo"
	ModeCustom10 Mode = "custom10"
)

type VoteChoice string

const (
	ChoicePending VoteChoice = "pending"
	ChoiceYes     VoteChoice = "yes"
	ChoiceNo      VoteChoice = "no"
)

type VoteStatus string

const (
	VotePending  VoteStatus = "pending"
	VoteApproved VoteStatus = "approved"
	VoteRejected VoteStatus = "rejected"
)

var avatarPalette = []string{
	"#D97757", "#5BB98C", "#6B9BD2", "#C99A4E", "#A97BD6",
	"#D46E8A", "#5BAEB7", "#8BB35B", "#CF7F4E", "#7C8EDB",
}

// Player represents a summoner in the current damage-match lobby.
type Player struct {
	ID            string `json:"id"`
	PUUID         string `json:"puuid,omitempty"`
	SummonerID    int64  `json:"summonerId,omitempty"`
	Name          string `json:"name"`
	TagLine       string `json:"tagLine,omitempty"`
	ProfileIconID int    `json:"profileIconId,omitempty"`
	ChampionID    int    `json:"championId,omitempty"`
	ChampionName  string `json:"championName,omitempty"`
	IsHost        bool   `json:"isHost"`
	TeamID        int    `json:"teamId,omitempty"` // 100 blue, 200 red for custom10
	Factor        Factor `json:"factor"`           // 100..500 hundredths
	AvatarColor   string `json:"avatarColor"`
}

// Group defines one competing group in the active match setup.
type Group struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Subtitle   string   `json:"subtitle,omitempty"`
	Multiplier int      `json:"multiplier"` // 2 for C-group solo double in 2+2+1, else 1
	Accent     bool     `json:"accent"`     // true for C-group solo double highlight
	PlayerIDs  []string `json:"playerIds"`
}

// VoterBallot records one eligible voter's choice in an active factor vote.
type VoterBallot struct {
	PlayerID string     `json:"playerId"`
	Name     string     `json:"name"`
	IsHost   bool       `json:"isHost"`
	Choice   VoteChoice `json:"choice"`
}

// FactorVote represents an authoritative >2/3 personal factor proposal vote.
type FactorVote struct {
	ID               string        `json:"id"`
	TargetPlayerID   string        `json:"targetPlayerId"`
	TargetName       string        `json:"targetName"`
	TargetIsHost     bool          `json:"targetIsHost"`
	OldFactor        Factor        `json:"oldFactor"`
	ProposedFactor   Factor        `json:"proposedFactor"`
	ExcludedPlayerID string        `json:"excludedPlayerId,omitempty"`
	ExcludedName     string        `json:"excludedName,omitempty"`
	Voters           []VoterBallot `json:"voters"`
	TotalVoters      int           `json:"totalVoters"`
	Needed           int           `json:"needed"` // strict >2/3: totalVoters*2/3 + 1
	YesCount         int           `json:"yesCount"`
	NoCount          int           `json:"noCount"`
	PendingCount     int           `json:"pendingCount"`
	Status           VoteStatus    `json:"status"`
	Reason           string        `json:"reason,omitempty"`
	CreatedAt        string        `json:"createdAt"`
}

// SettledPlayer holds one player's exact raw & scored damage breakdown for a finished round.
type SettledPlayer struct {
	PlayerID        string                   `json:"playerId"`
	Name            string                   `json:"name"`
	ProfileIconID   int                      `json:"profileIconId,omitempty"`
	AvatarColor     string                   `json:"avatarColor"`
	ChampionID      int                      `json:"championId,omitempty"`
	ChampionName    string                   `json:"championName,omitempty"`
	RawDamage       int                      `json:"rawDamage"`
	PersonalFactor  Factor                   `json:"personalFactor"`
	GroupMultiplier int                      `json:"groupMultiplier"`
	EffectivePct    int                      `json:"effectivePct"` // PersonalFactor * GroupMultiplier
	ScoredDamage    int64                    `json:"scoredDamage"`
	Kills           int                      `json:"kills"`
	Deaths          int                      `json:"deaths"`
	Assists         int                      `json:"assists"`
	BannedAugments  []cloud.BannedAugmentHit `json:"bannedAugments,omitempty"`
}

// SettledGroup holds one group's aggregated damage and same-scale dual-layer bar percentages.
type SettledGroup struct {
	ID             string          `json:"id"`
	Label          string          `json:"label"`
	Subtitle       string          `json:"subtitle,omitempty"`
	Multiplier     int             `json:"multiplier"`
	Accent         bool            `json:"accent"`
	IsWinner       bool            `json:"isWinner"`
	RawDamage      int64           `json:"rawDamage"`
	ScoredDamage   int64           `json:"scoredDamage"`
	RawSharePct    float64         `json:"rawSharePct"`    // 0..100 share of total raw damage
	ScoredSharePct float64         `json:"scoredSharePct"` // 0..100 share of total scored damage
	RawBarPct      float64         `json:"rawBarPct"`      // same-scale visual width 0..100
	ScoredBarPct   float64         `json:"scoredBarPct"`   // same-scale visual width 0..100
	Players        []SettledPlayer `json:"players"`
}

// RoundResult stores a complete settled (or remake-voided) damage match round.
type RoundResult struct {
	ID              string                   `json:"id"`
	RoundNumber     int                      `json:"roundNumber"`
	GameID          string                   `json:"gameId,omitempty"`
	QueueName       string                   `json:"queueName"`
	Mode            Mode                     `json:"mode"`
	DurationSec     int                      `json:"durationSec"`
	CreatedAt       string                   `json:"createdAt"`
	IsRemake        bool                     `json:"isRemake"`
	RemakeReason    string                   `json:"remakeReason,omitempty"`
	ScaleMaxPct     float64                  `json:"scaleMaxPct"`
	TotalRawDamage  int64                    `json:"totalRawDamage"`
	TotalScored     int64                    `json:"totalScored"`
	WinnerLabels    []string                 `json:"winnerLabels"`
	Groups          []SettledGroup           `json:"groups"`
	BannedAugments  []cloud.BannedAugmentHit `json:"bannedAugments,omitempty"`
	ReportText      string                   `json:"reportText"`
}

// LeaderboardEntry summarizes one player's performance across tonight's valid rounds.
type LeaderboardEntry struct {
	Rank           int     `json:"rank"`
	PlayerID       string  `json:"playerId"`
	Name           string  `json:"name"`
	ProfileIconID  int     `json:"profileIconId,omitempty"`
	AvatarColor    string  `json:"avatarColor"`
	Games          int     `json:"games"`
	Wins           int     `json:"wins"`
	WinRatePct     float64 `json:"winRatePct"`
	AvgRawDamage   int     `json:"avgRawDamage"`
	MaxRawDamage   int     `json:"maxRawDamage"`
	TotalRawDamage int64   `json:"totalRawDamage"`
}

// HighestDamageRecord highlights tonight's top single-round raw champion damage.
type HighestDamageRecord struct {
	PlayerName   string `json:"playerName"`
	ChampionName string `json:"championName,omitempty"`
	RawDamage    int    `json:"rawDamage"`
	RoundNumber  int    `json:"roundNumber"`
}

// LeaderboardSummary aggregates KPIs and ranked rows for Tab 3 (总榜).
type LeaderboardSummary struct {
	ValidRounds     int                  `json:"validRounds"`
	RemakeRounds    int                  `json:"remakeRounds"`
	TopWinnerName   string               `json:"topWinnerName,omitempty"`
	TopWinnerWins   int                  `json:"topWinnerWins"`
	TopWinnerRate   float64              `json:"topWinnerRate"`
	HighestSingle   *HighestDamageRecord `json:"highestSingle,omitempty"`
	Entries         []LeaderboardEntry   `json:"entries"`
	LeaderboardText string               `json:"leaderboardText"`
}

// StateSnapshot is returned by GET /api/damage/state to drive the 3-tab desktop UI.
type StateSnapshot struct {
	Mode          Mode               `json:"mode"`
	RosterSource  string             `json:"rosterSource"` // lcu, manual, demo
	IsDemo        bool               `json:"isDemo"`
	DemoPreset    string             `json:"demoPreset,omitempty"`
	GroupsLocked  bool               `json:"groupsLocked"`
	CurrentStep   int                `json:"currentStep"` // 1..4 breadcrumb
	Players       []Player           `json:"players"`
	Groups        []Group            `json:"groups"`
	ActiveVote    *FactorVote        `json:"activeVote,omitempty"`
	ActiveRoundID string             `json:"activeRoundId,omitempty"`
	ActiveRound   *RoundResult       `json:"activeRound,omitempty"`
	History       []RoundResult      `json:"history"`
	Leaderboard   LeaderboardSummary `json:"leaderboard"`
}

// ManualSettlePlayer supplies one player's raw damage when settling manually/offline.
type ManualSettlePlayer struct {
	PlayerID     string `json:"playerId"`
	Name         string `json:"name,omitempty"`
	ChampionID   int    `json:"championId,omitempty"`
	ChampionName string `json:"championName,omitempty"`
	RawDamage    int    `json:"rawDamage"`
	Kills        int    `json:"kills,omitempty"`
	Deaths       int    `json:"deaths,omitempty"`
	Assists      int    `json:"assists,omitempty"`
}

// ManualSettleInput is accepted by POST /api/damage/settle.
type ManualSettleInput struct {
	QueueName   string               `json:"queueName,omitempty"`
	DurationSec int                  `json:"durationSec,omitempty"`
	IsRemake    bool                 `json:"isRemake,omitempty"`
	Players     []ManualSettlePlayer `json:"players,omitempty"`
}

type persistedSession struct {
	Mode         Mode          `json:"mode"`
	RosterSource string        `json:"rosterSource"`
	GroupsLocked bool          `json:"groupsLocked"`
	Players      []Player      `json:"players"`
	Groups       []Group       `json:"groups"`
	History      []RoundResult `json:"history"`
}

type realSessionStash struct {
	mode          Mode
	rosterSource  string
	groupsLocked  bool
	players       []Player
	groups        []Group
	history       []RoundResult
	activeRoundID string
	factorMemory  map[string]Factor
}

// Engine owns authoritative damage-match state (roster, factors, votes, groups, settlement, tonight's leaderboard).
type Engine struct {
	mu            sync.RWMutex
	storagePath   string
	mode          Mode
	rosterSource  string
	isDemo        bool
	demoPreset    string
	groupsLocked  bool
	players       []Player
	groups        []Group
	activeVote    *FactorVote
	history       []RoundResult
	activeRoundID string
	factorMemory  map[string]Factor // keyed by normalized identity (puuid / sid / name)
	realStash     *realSessionStash // preserves real tonight's session while previewing demo presets
	rng           *rand.Rand
}

// Mode returns the currently active match mode (2+2+1, solo, custom10).
func (e *Engine) Mode() Mode {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.mode
}

// NewEngine creates a damage-match rules engine with optional JSON persistence.
func NewEngine(storagePath string) *Engine {
	e := &Engine{
		storagePath:  storagePath,
		mode:         Mode221,
		rosterSource: "manual",
		factorMemory: make(map[string]Factor),
		rng:          rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	if storagePath != "" {
		e.loadFromDisk()
	}
	if len(e.players) == 0 {
		e.seedDefaultWaitingRosterLocked()
	}
	return e
}

// ComputeScoredDamage calculates exact rounded final damage using integer hundredths math.
func ComputeScoredDamage(rawDamage int, personal Factor, groupMult int) int64 {
	if rawDamage <= 0 {
		return 0
	}
	if personal < MinFactor {
		personal = MinFactor
	}
	if personal > MaxFactor {
		personal = MaxFactor
	}
	if groupMult < 1 {
		groupMult = 1
	}
	return (int64(rawDamage)*int64(personal)*int64(groupMult) + 50) / 100
}

// FormatFactor formats integer hundredths (100..500) cleanly as "1.00" .. "5.00".
func FormatFactor(f Factor) string {
	return fmt.Sprintf("%.2f", float64(f)/100.0)
}

// NeededVotes returns the strict >2/3 threshold for a given number of eligible voters.
func NeededVotes(totalVoters int) int {
	if totalVoters <= 0 {
		return 1
	}
	return (totalVoters*2)/3 + 1
}

func clampFactor(f Factor) Factor {
	if f < MinFactor {
		return MinFactor
	}
	if f > MaxFactor {
		return MaxFactor
	}
	return f
}

func normName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.Index(s, "#"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func playerKeys(p Player) []string {
	keys := make([]string, 0, 3)
	if p.PUUID != "" {
		keys = append(keys, "puuid:"+p.PUUID)
	}
	if p.SummonerID > 0 {
		keys = append(keys, fmt.Sprintf("sid:%d", p.SummonerID))
	}
	if nk := normName(p.Name); nk != "" {
		keys = append(keys, "name:"+nk)
	}
	return keys
}

func (e *Engine) rememberFactorLocked(p Player) {
	f := clampFactor(p.Factor)
	for _, k := range playerKeys(p) {
		e.factorMemory[k] = f
	}
}

func (e *Engine) recallFactorLocked(p Player) Factor {
	for _, k := range playerKeys(p) {
		if f, ok := e.factorMemory[k]; ok {
			return clampFactor(f)
		}
	}
	return DefaultFactor
}

func (e *Engine) seedDefaultWaitingRosterLocked() {
	names := []string{"1楼房主", "2楼队友", "3楼队友", "4楼队友", "5楼队友"}
	e.players = make([]Player, 0, len(names))
	for i, nm := range names {
		e.players = append(e.players, Player{
			ID:          fmt.Sprintf("slot_%d", i+1),
			Name:        nm,
			IsHost:      i == 0,
			Factor:      DefaultFactor,
			AvatarColor: avatarPalette[i%len(avatarPalette)],
		})
	}
	e.mode = Mode221
	e.rosterSource = "manual"
	e.groupsLocked = false
	e.buildDefaultGroupsLocked(false)
}

func (e *Engine) loadFromDisk() {
	raw, err := os.ReadFile(e.storagePath)
	if err != nil {
		return
	}
	var ps persistedSession
	if json.Unmarshal(raw, &ps) != nil {
		return
	}
	if ps.Mode == Mode221 || ps.Mode == ModeSolo || ps.Mode == ModeCustom10 {
		e.mode = ps.Mode
	}
	if ps.RosterSource != "" {
		e.rosterSource = ps.RosterSource
	}
	e.groupsLocked = ps.GroupsLocked
	if len(ps.Players) > 0 {
		e.players = ps.Players
		for i := range e.players {
			e.players[i].Factor = clampFactor(e.players[i].Factor)
			if e.players[i].AvatarColor == "" {
				e.players[i].AvatarColor = avatarPalette[i%len(avatarPalette)]
			}
			e.rememberFactorLocked(e.players[i])
		}
	}
	if len(ps.Groups) > 0 {
		e.groups = ps.Groups
	} else if len(e.players) > 0 {
		e.buildDefaultGroupsLocked(false)
	}
	if len(ps.History) > 0 {
		e.history = ps.History
		e.activeRoundID = e.history[len(e.history)-1].ID
	}
}

func (e *Engine) persistLocked() {
	if e.storagePath == "" || e.isDemo {
		return
	}
	_ = os.MkdirAll(filepath.Dir(e.storagePath), 0o755)
	ps := persistedSession{
		Mode:         e.mode,
		RosterSource: e.rosterSource,
		GroupsLocked: e.groupsLocked,
		Players:      e.players,
		Groups:       e.groups,
		History:      e.history,
	}
	raw, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(e.storagePath, raw, 0o600)
}

// SetSeed makes shuffling deterministic for unit tests.
func (e *Engine) SetSeed(seed int64) {
	e.mu.Lock()
	e.rng = rand.New(rand.NewSource(seed))
	e.mu.Unlock()
}

func cloneGroupsSlice(groups []Group) []Group {
	out := make([]Group, len(groups))
	for i, g := range groups {
		out[i] = g
		out[i].PlayerIDs = append([]string(nil), g.PlayerIDs...)
	}
	return out
}

func cloneFactorMemory(src map[string]Factor) map[string]Factor {
	dst := make(map[string]Factor, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// stashRealSessionLocked snapshots the real tonight's session before entering demo mode
// so leaving demo mode NEVER wipes tonight's persisted history or approved factors.
func (e *Engine) stashRealSessionLocked() {
	if e.isDemo || e.realStash != nil {
		return
	}
	for _, p := range e.players {
		e.rememberFactorLocked(p)
	}
	e.realStash = &realSessionStash{
		mode:          e.mode,
		rosterSource:  e.rosterSource,
		groupsLocked:  e.groupsLocked,
		players:       append([]Player(nil), e.players...),
		groups:        cloneGroupsSlice(e.groups),
		history:       append([]RoundResult(nil), e.history...),
		activeRoundID: e.activeRoundID,
		factorMemory:  cloneFactorMemory(e.factorMemory),
	}
}

// exitDemoLocked leaves demo showcase mode and restores tonight's real history, factors, and roster.
func (e *Engine) exitDemoLocked() {
	if !e.isDemo {
		return
	}
	e.isDemo = false
	e.demoPreset = ""
	e.activeVote = nil

	if e.realStash != nil {
		st := e.realStash
		e.realStash = nil
		e.mode = st.mode
		e.rosterSource = st.rosterSource
		e.groupsLocked = st.groupsLocked
		e.players = append([]Player(nil), st.players...)
		e.groups = cloneGroupsSlice(st.groups)
		e.history = append([]RoundResult(nil), st.history...)
		e.activeRoundID = st.activeRoundID
		e.factorMemory = cloneFactorMemory(st.factorMemory)
		return
	}

	// Fallback if demo mode was loaded before any stash existed (e.g. direct flag startup)
	e.history = nil
	e.activeRoundID = ""
	e.factorMemory = make(map[string]Factor)
	e.players = nil
	e.groups = nil
	if e.storagePath != "" {
		e.loadFromDisk()
	}
	if len(e.players) == 0 {
		e.seedDefaultWaitingRosterLocked()
	}
}

// SyncLobbyMembers updates the roster directly from an LCU `/lol-lobby/v2/lobby` snapshot,
// preserving all previously approved personal factors and existing locked groups when members match.
func (e *Engine) SyncLobbyMembers(snap *lcu.LobbySnapshot) bool {
	if snap == nil || len(snap.Members) == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.isDemo {
		// Leaving demo showcase mode restores tonight's persisted real history & factors
		e.exitDemoLocked()
	}

	// Preserve existing factors in memory
	for _, p := range e.players {
		e.rememberFactorLocked(p)
	}

	nextPlayers := make([]Player, 0, len(snap.Members))
	hasHost := false
	for i, m := range snap.Members {
		puuid := lcu.CleanPUUID(m.PUUID)
		id := puuid
		if id == "" && m.SummonerID > 0 {
			id = fmt.Sprintf("sid_%d", m.SummonerID)
		}
		name := strings.TrimSpace(m.DisplayName)
		if name == "" {
			name = fmt.Sprintf("召唤师%d", i+1)
		}
		if id == "" {
			id = fmt.Sprintf("lcu_%d_%s", i+1, normName(name))
		}
		p := Player{
			ID:            id,
			PUUID:         puuid,
			SummonerID:    m.SummonerID,
			Name:          name,
			TagLine:       m.TagLine,
			ProfileIconID: m.ProfileIconID,
			IsHost:        m.IsLeader,
			TeamID:        m.TeamID,
			AvatarColor:   avatarPalette[i%len(avatarPalette)],
		}
		p.Factor = e.recallFactorLocked(p)
		if p.IsHost {
			hasHost = true
		}
		nextPlayers = append(nextPlayers, p)
	}
	if !hasHost && len(nextPlayers) > 0 {
		nextPlayers[0].IsHost = true
	}

	rosterChanged := !samePlayerIDSet(e.players, nextPlayers)
	isCustomTarget := snap.IsCustom || len(nextPlayers) > 5 || e.mode == ModeCustom10
	if isCustomTarget && !samePlayerTeamAssignments(e.players, nextPlayers) {
		rosterChanged = true
	}
	e.players = nextPlayers
	e.rosterSource = "lcu"

	if snap.IsCustom || len(nextPlayers) > 5 {
		if e.mode != ModeCustom10 {
			e.mode = ModeCustom10
			rosterChanged = true
		}
	} else if !snap.IsCustom && len(nextPlayers) <= 5 && e.mode == ModeCustom10 {
		e.mode = Mode221
		rosterChanged = true
	}

	// Disambiguate duplicate display names in the same LCU lobby using #tagLine when available
	nameCounts := make(map[string]int, len(nextPlayers))
	for _, p := range nextPlayers {
		nameCounts[normName(p.Name)]++
	}
	for i := range nextPlayers {
		if nameCounts[normName(nextPlayers[i].Name)] > 1 && nextPlayers[i].TagLine != "" && !strings.Contains(nextPlayers[i].Name, "#") {
			nextPlayers[i].Name = nextPlayers[i].Name + "#" + nextPlayers[i].TagLine
		}
	}
	e.players = nextPlayers

	if rosterChanged || len(e.groups) == 0 || !e.groupsValidLocked() {
		e.groupsLocked = false
		e.activeVote = nil
		e.buildDefaultGroupsLocked(false)
	}
	e.persistLocked()
	return rosterChanged
}

func samePlayerIDSet(a, b []Player) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, p := range a {
		set[p.ID] = true
	}
	for _, p := range b {
		if !set[p.ID] {
			return false
		}
	}
	return true
}

func samePlayerTeamAssignments(a, b []Player) bool {
	if len(a) != len(b) {
		return false
	}
	teams := make(map[string]int, len(a))
	for _, p := range a {
		teams[p.ID] = p.TeamID
	}
	for _, p := range b {
		prevTeam, ok := teams[p.ID]
		if !ok || prevTeam != p.TeamID {
			return false
		}
	}
	return true
}

func (e *Engine) groupsValidLocked() bool {
	if len(e.groups) == 0 {
		return false
	}
	exists := make(map[string]bool, len(e.players))
	for _, p := range e.players {
		exists[p.ID] = true
	}
	seen := make(map[string]bool, len(e.players))
	for _, g := range e.groups {
		for _, pid := range g.PlayerIDs {
			if !exists[pid] || seen[pid] {
				return false
			}
			seen[pid] = true
		}
	}
	return len(seen) == len(e.players)
}

func (e *Engine) buildDefaultGroupsLocked(shuffle bool) {
	ids := make([]string, 0, len(e.players))
	for _, p := range e.players {
		ids = append(ids, p.ID)
	}
	if shuffle && len(ids) > 1 {
		e.rng.Shuffle(len(ids), func(i, j int) {
			ids[i], ids[j] = ids[j], ids[i]
		})
	}

	switch e.mode {
	case ModeSolo:
		groups := make([]Group, 0, len(ids))
		for i, pid := range ids {
			groups = append(groups, Group{
				ID:         fmt.Sprintf("P%d", i+1),
				Label:      fmt.Sprintf("个人 #%d", i+1),
				Subtitle:   "独立计分",
				Multiplier: 1,
				PlayerIDs:  []string{pid},
			})
		}
		e.groups = groups

	case ModeCustom10:
		var blue, red []string
		if !shuffle {
			for _, p := range e.players {
				if p.TeamID == 100 {
					blue = append(blue, p.ID)
				} else if p.TeamID == 200 {
					red = append(red, p.ID)
				}
			}
		}
		if len(blue) == 0 && len(red) == 0 {
			half := (len(ids) + 1) / 2
			blue = append(blue, ids[:half]...)
			red = append(red, ids[half:]...)
		} else {
			assigned := make(map[string]bool, len(blue)+len(red))
			for _, id := range blue {
				assigned[id] = true
			}
			for _, id := range red {
				assigned[id] = true
			}
			for _, id := range ids {
				if !assigned[id] {
					if len(blue) <= len(red) {
						blue = append(blue, id)
					} else {
						red = append(red, id)
					}
				}
			}
		}
		e.groups = []Group{
			{ID: "BLUE", Label: "蓝队", Subtitle: fmt.Sprintf("%d 人阵营", len(blue)), Multiplier: 1, PlayerIDs: blue},
			{ID: "RED", Label: "红队", Subtitle: fmt.Sprintf("%d 人阵营", len(red)), Multiplier: 1, Accent: true, PlayerIDs: red},
		}

	default: // Mode221
		var gA, gB, gC []string
		switch {
		case len(ids) >= 5:
			gA = append(gA, ids[0], ids[1])
			gB = append(gB, ids[2], ids[3])
			gC = append(gC, ids[4])
			// Any extra players (>5) append round-robin to A/B so none are dropped
			for idx := 5; idx < len(ids); idx++ {
				if idx%2 == 1 {
					gA = append(gA, ids[idx])
				} else {
					gB = append(gB, ids[idx])
				}
			}
		case len(ids) == 4:
			gA = append(gA, ids[0], ids[1])
			gB = append(gB, ids[2])
			gC = append(gC, ids[3])
		case len(ids) == 3:
			gA = append(gA, ids[0])
			gB = append(gB, ids[1])
			gC = append(gC, ids[2])
		case len(ids) == 2:
			gA = append(gA, ids[0])
			gC = append(gC, ids[1])
		case len(ids) == 1:
			gC = append(gC, ids[0])
		}
		e.groups = []Group{
			{ID: "A", Label: "A 组", Subtitle: fmt.Sprintf("%d 人小队", len(gA)), Multiplier: 1, PlayerIDs: gA},
			{ID: "B", Label: "B 组", Subtitle: fmt.Sprintf("%d 人小队", len(gB)), Multiplier: 1, PlayerIDs: gB},
			{ID: "C", Label: "C 组", Subtitle: "单人双倍", Multiplier: 2, Accent: true, PlayerIDs: gC},
		}
	}
}

// SetMode switches between 2+2+1, solo, and custom10 and updates group layout.
func (e *Engine) SetMode(mode Mode) error {
	if mode != Mode221 && mode != ModeSolo && mode != ModeCustom10 {
		return fmt.Errorf("不支持的对局模式: %s", mode)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mode = mode
	e.groupsLocked = false
	if mode == ModeCustom10 && len(e.players) < 6 && e.rosterSource == "manual" {
		// Expand manual waiting slots to 10 when switching to 10p custom manually
		for len(e.players) < 10 {
			idx := len(e.players)
			tid := 100
			if idx >= 5 {
				tid = 200
			}
			e.players = append(e.players, Player{
				ID:          fmt.Sprintf("slot_%d", idx+1),
				Name:        fmt.Sprintf("%d号玩家", idx+1),
				TeamID:      tid,
				Factor:      DefaultFactor,
				AvatarColor: avatarPalette[idx%len(avatarPalette)],
			})
		}
	}
	e.buildDefaultGroupsLocked(false)
	e.persistLocked()
	return nil
}

// ShuffleGroups randomly draws new groups and locks them for the upcoming game.
func (e *Engine) ShuffleGroups() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.players) == 0 {
		return fmt.Errorf("当前名单为空，无法抽签")
	}
	e.buildDefaultGroupsLocked(true)
	e.groupsLocked = true
	e.persistLocked()
	return nil
}

// UnlockGroups unlocks groups so players can re-draw or adjust slots.
func (e *Engine) UnlockGroups() {
	e.mu.Lock()
	e.groupsLocked = false
	e.persistLocked()
	e.mu.Unlock()
}

// SwapPlayers swaps two players' group positions (only when unlocked).
func (e *Engine) SwapPlayers(idA, idB string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.groupsLocked {
		return fmt.Errorf("分组已锁定，请先点击「解除锁定」后再调整位置")
	}
	if idA == "" || idB == "" || idA == idB {
		return fmt.Errorf("请选择两位不同的玩家进行互换")
	}
	giA, piA := -1, -1
	giB, piB := -1, -1
	for gi, g := range e.groups {
		for pi, pid := range g.PlayerIDs {
			if pid == idA {
				giA, piA = gi, pi
			}
			if pid == idB {
				giB, piB = gi, pi
			}
		}
	}
	if giA < 0 || giB < 0 {
		return fmt.Errorf("未找到指定的玩家")
	}
	e.groups[giA].PlayerIDs[piA], e.groups[giB].PlayerIDs[piB] = e.groups[giB].PlayerIDs[piB], e.groups[giA].PlayerIDs[piA]
	e.persistLocked()
	return nil
}

// SetManualRoster replaces the active roster with manual player names while preserving factors by name.
func (e *Engine) SetManualRoster(names []string, hostIndex int) error {
	cleaned := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, raw := range names {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, s)
	}
	if len(cleaned) < 2 || len(cleaned) > 10 {
		return fmt.Errorf("请填写 2~10 位不重名的召唤师昵称")
	}
	if hostIndex < 0 || hostIndex >= len(cleaned) {
		hostIndex = 0
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.isDemo {
		e.exitDemoLocked()
	}
	for _, p := range e.players {
		e.rememberFactorLocked(p)
	}
	e.rosterSource = "manual"
	e.activeVote = nil
	e.groupsLocked = false

	players := make([]Player, 0, len(cleaned))
	for i, nm := range cleaned {
		tid := 0
		if len(cleaned) > 5 {
			if i < len(cleaned)/2 {
				tid = 100
			} else {
				tid = 200
			}
		}
		p := Player{
			ID:          fmt.Sprintf("manual_%d_%s", i+1, normName(nm)),
			Name:        nm,
			IsHost:      i == hostIndex,
			TeamID:      tid,
			AvatarColor: avatarPalette[i%len(avatarPalette)],
		}
		p.Factor = e.recallFactorLocked(p)
		players = append(players, p)
	}
	e.players = players
	if len(players) > 5 {
		e.mode = ModeCustom10
	} else if e.mode == ModeCustom10 {
		e.mode = Mode221
	}
	e.buildDefaultGroupsLocked(false)
	e.persistLocked()
	return nil
}

// StartFactorVote starts a strict >2/3 vote to adjust targetPlayerID's personal factor [100..500].
// Host automatically votes YES; non-host target is excluded from voting.
func (e *Engine) StartFactorVote(targetPlayerID string, proposed Factor) (*FactorVote, error) {
	if proposed < MinFactor || proposed > MaxFactor {
		return nil, fmt.Errorf("个人系数必须在 1.00 ~ 5.00 之间")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	targetIdx := -1
	for i, p := range e.players {
		if p.ID == targetPlayerID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return nil, fmt.Errorf("未找到目标召唤师")
	}
	target := e.players[targetIdx]
	if target.Factor == proposed {
		return nil, fmt.Errorf("目标系数与当前系数一致（%s×），无需发起投票", FormatFactor(proposed))
	}

	voters := make([]VoterBallot, 0, len(e.players))
	excludedID := ""
	excludedName := ""
	for _, p := range e.players {
		if p.ID == target.ID && !target.IsHost {
			excludedID = p.ID
			excludedName = p.Name
			continue
		}
		choice := ChoicePending
		if p.IsHost {
			choice = ChoiceYes // Host auto-yes
		}
		voters = append(voters, VoterBallot{
			PlayerID: p.ID,
			Name:     p.Name,
			IsHost:   p.IsHost,
			Choice:   choice,
		})
	}
	if len(voters) == 0 {
		voters = append(voters, VoterBallot{
			PlayerID: target.ID,
			Name:     target.Name,
			IsHost:   target.IsHost,
			Choice:   ChoiceYes,
		})
	}

	vote := &FactorVote{
		ID:               fmt.Sprintf("vote_%d", time.Now().UnixNano()),
		TargetPlayerID:   target.ID,
		TargetName:       target.Name,
		TargetIsHost:     target.IsHost,
		OldFactor:        target.Factor,
		ProposedFactor:   proposed,
		ExcludedPlayerID: excludedID,
		ExcludedName:     excludedName,
		Voters:           voters,
		TotalVoters:      len(voters),
		Needed:           NeededVotes(len(voters)),
		Status:           VotePending,
		CreatedAt:        time.Now().Format("15:04:05"),
	}
	e.evaluateVoteLocked(vote)
	e.activeVote = vote
	e.persistLocked()
	cp := cloneVote(vote)
	return cp, nil
}

// CastVote records one eligible voter's YES/NO vote with instant approval or early auto-rejection.
func (e *Engine) CastVote(voterID string, approve bool) (*FactorVote, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.activeVote == nil {
		return nil, fmt.Errorf("当前没有进行中的系数投票")
	}
	if e.activeVote.Status != VotePending {
		return cloneVote(e.activeVote), nil
	}
	if e.activeVote.ExcludedPlayerID != "" && voterID == e.activeVote.ExcludedPlayerID {
		return nil, fmt.Errorf("当事非房主需回避本次系数投票")
	}
	found := false
	for i := range e.activeVote.Voters {
		if e.activeVote.Voters[i].PlayerID == voterID {
			if approve {
				e.activeVote.Voters[i].Choice = ChoiceYes
			} else {
				e.activeVote.Voters[i].Choice = ChoiceNo
			}
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("该召唤师不在本次投票名单内")
	}

	e.evaluateVoteLocked(e.activeVote)
	e.persistLocked()
	return cloneVote(e.activeVote), nil
}

// CancelVote dismisses the current factor vote without changing any player's factor.
func (e *Engine) CancelVote() {
	e.mu.Lock()
	e.activeVote = nil
	e.mu.Unlock()
}

func (e *Engine) evaluateVoteLocked(v *FactorVote) {
	yesCount, noCount, pendingCount := 0, 0, 0
	for _, b := range v.Voters {
		switch b.Choice {
		case ChoiceYes:
			yesCount++
		case ChoiceNo:
			noCount++
		default:
			pendingCount++
		}
	}
	v.YesCount = yesCount
	v.NoCount = noCount
	v.PendingCount = pendingCount

	if yesCount >= v.Needed {
		v.Status = VoteApproved
		v.Reason = fmt.Sprintf("赞成 %d/%d 票（已超过 2/3 门槛），%s 系数已生效为 %s×",
			yesCount, v.TotalVoters, v.TargetName, FormatFactor(v.ProposedFactor))
		for i := range e.players {
			if e.players[i].ID == v.TargetPlayerID {
				e.players[i].Factor = v.ProposedFactor
				e.rememberFactorLocked(e.players[i])
				break
			}
		}
		return
	}

	// Early auto-rejection: even if every remaining pending voter votes YES, cannot reach Needed.
	if yesCount+pendingCount < v.Needed {
		v.Status = VoteRejected
		v.Reason = fmt.Sprintf("反对已达 %d 票，剩余票数已无法达到 %d/%d（>2/3）门槛，提前自动否决",
			noCount, v.Needed, v.TotalVoters)
		return
	}

	v.Status = VotePending
	v.Reason = fmt.Sprintf("当前 %d/%d 票赞成，还需 %d 票通过（严格 >2/3 需 %d 票）",
		yesCount, v.TotalVoters, v.Needed-yesCount, v.Needed)
}

func cloneVote(v *FactorVote) *FactorVote {
	if v == nil {
		return nil
	}
	cp := *v
	cp.Voters = append([]VoterBallot(nil), v.Voters...)
	return &cp
}

// ApplyMatchIngest automatically settles an LCU post-game MatchIngestPayload against active groups & factors.
// Remakes are recorded cleanly as void without touching tonight's games/wins or approved factors.
func (e *Engine) ApplyMatchIngest(ing cloud.MatchIngestPayload) (*RoundResult, error) {
	if len(ing.Players) == 0 && ing.MatchOutcome != "remake" {
		return nil, fmt.Errorf("战绩中没有玩家数据")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	// If a real LCU game finishes while the UI is still showing a demo showcase,
	// restore tonight's real persisted history & factors before settling.
	if ing.Source == "lcu" && e.isDemo {
		e.exitDemoLocked()
		// Re-check duplicate gameId against restored real history
		if ing.GameID != "" {
			for i := range e.history {
				if e.history[i].GameID == ing.GameID {
					e.activeRoundID = e.history[i].ID
					cp := e.history[i]
					return &cp, nil
				}
			}
		}
		if len(ing.Players) >= 2 && (isDefaultSlotRoster(e.players) || !rosterOverlapsIngest(e.players, ing.Players)) {
			e.adoptRosterFromIngestLocked(ing)
			e.rosterSource = "lcu"
		}
	} else if !e.isDemo && len(ing.Players) >= 2 && (len(e.players) < 2 || isDefaultSlotRoster(e.players) || (e.rosterSource == "lcu" && !rosterOverlapsIngest(e.players, ing.Players))) {
		e.adoptRosterFromIngestLocked(ing)
		if ing.Source == "lcu" {
			e.rosterSource = "lcu"
		}
	}

	// Avoid duplicating the same gameId
	if ing.GameID != "" {
		for i := range e.history {
			if e.history[i].GameID == ing.GameID {
				e.activeRoundID = e.history[i].ID
				cp := e.history[i]
				return &cp, nil
			}
		}
	}

	// Match each ingest player to a roster player
	matchedByPlayerID := make(map[string]cloud.MatchIngestPlayer, len(ing.Players))
	usedIngestIdx := make(map[int]bool, len(ing.Players))

	// Pass 1: PUUID match
	for _, p := range e.players {
		if p.PUUID == "" {
			continue
		}
		for idx, ip := range ing.Players {
			if usedIngestIdx[idx] {
				continue
			}
			if ip.PUUID != "" && ip.PUUID == p.PUUID {
				matchedByPlayerID[p.ID] = ip
				usedIngestIdx[idx] = true
				break
			}
		}
	}
	// Pass 2: Exact full Riot ID (gameName#tagLine) match before stripped gameName
	for _, p := range e.players {
		if _, ok := matchedByPlayerID[p.ID]; ok {
			continue
		}
		exactP := strings.ToLower(strings.TrimSpace(p.Name))
		exactWithTag := exactP
		if p.TagLine != "" && !strings.Contains(exactP, "#") {
			exactWithTag = strings.ToLower(strings.TrimSpace(p.Name + "#" + p.TagLine))
		}
		if exactP == "" {
			continue
		}
		for idx, ip := range ing.Players {
			if usedIngestIdx[idx] {
				continue
			}
			exactIP := strings.ToLower(strings.TrimSpace(ip.SummonerName))
			if exactIP != "" && (exactIP == exactP || exactIP == exactWithTag) {
				matchedByPlayerID[p.ID] = ip
				usedIngestIdx[idx] = true
				break
			}
		}
	}
	// Pass 3: Normalized summoner name match (stripped #tagLine fallback)
	for _, p := range e.players {
		if _, ok := matchedByPlayerID[p.ID]; ok {
			continue
		}
		nk := normName(p.Name)
		for idx, ip := range ing.Players {
			if usedIngestIdx[idx] {
				continue
			}
			if nk != "" && normName(ip.SummonerName) == nk {
				matchedByPlayerID[p.ID] = ip
				usedIngestIdx[idx] = true
				break
			}
		}
	}
	// Pass 4: Remaining index order fallback
	for _, p := range e.players {
		if _, ok := matchedByPlayerID[p.ID]; ok {
			continue
		}
		for idx, ip := range ing.Players {
			if !usedIngestIdx[idx] {
				matchedByPlayerID[p.ID] = ip
				usedIngestIdx[idx] = true
				break
			}
		}
	}

	// Update latest champion / icon metadata on roster players
	for i := range e.players {
		if ip, ok := matchedByPlayerID[e.players[i].ID]; ok {
			if ip.ChampionID > 0 {
				e.players[i].ChampionID = ip.ChampionID
			}
			if ip.ChampionName != "" {
				e.players[i].ChampionName = ip.ChampionName
			}
			if ip.ProfileIconID > 0 {
				e.players[i].ProfileIconID = ip.ProfileIconID
			}
		}
	}

	queueName := strings.TrimSpace(ing.QueueName)
	if queueName == "" {
		queueName = "海克斯大乱斗"
	}

	if ing.MatchOutcome == "remake" {
		rr := e.recordRemakeLocked(ing.GameID, queueName, ing.GameDurationSec, "客户端判定提前重开，本局作废且不计入场次与胜场，已通过的个人系数保持不变")
		e.persistLocked()
		return &rr, nil
	}

	// Attribute banned augments by exact matched PlayerID / PUUID (never collapsing duplicate gameNames)
	bannedByPlayerID := make(map[string][]cloud.BannedAugmentHit, len(e.players))
	bannedSeenByPID := make(map[string]map[int]bool, len(e.players))
	addBannedForPlayer := func(pid string, hit cloud.BannedAugmentHit) {
		if bannedSeenByPID[pid] == nil {
			bannedSeenByPID[pid] = make(map[int]bool)
		}
		if bannedSeenByPID[pid][hit.AugmentID] {
			return
		}
		bannedSeenByPID[pid][hit.AugmentID] = true
		bannedByPlayerID[pid] = append(bannedByPlayerID[pid], hit)
	}

	// Pass A: derive directly from each matched player's exact Augment IDs
	allBanned := make([]cloud.BannedAugmentHit, 0, len(ing.BannedAugmentsDetected))
	allBannedSeen := make(map[string]bool)
	recordAllBanned := func(pid string, hit cloud.BannedAugmentHit) {
		key := fmt.Sprintf("%s:%d", pid, hit.AugmentID)
		if !allBannedSeen[key] {
			allBannedSeen[key] = true
			allBanned = append(allBanned, hit)
		}
	}
	for _, p := range e.players {
		ip, matched := matchedByPlayerID[p.ID]
		if !matched {
			continue
		}
		for _, aid := range ip.Augments {
			if info, ok := lcu.BannedHextechAugments[aid]; ok {
				hit := cloud.BannedAugmentHit{
					SummonerName: p.Name,
					PUUID:        p.PUUID,
					AugmentID:    aid,
					CNName:       info.CNName,
				}
				addBannedForPlayer(p.ID, hit)
				recordAllBanned(p.ID, hit)
			}
		}
	}

	// Pass B: attribute explicit BannedAugmentsDetected entries by PUUID -> exact full name -> unique normName
	for _, b := range ing.BannedAugmentsDetected {
		targetPID := ""
		bPUUID := lcu.CleanPUUID(b.PUUID)
		if bPUUID != "" {
			for _, p := range e.players {
				if p.PUUID != "" && p.PUUID == bPUUID {
					targetPID = p.ID
					break
				}
			}
		}
		if targetPID == "" {
			bExact := strings.ToLower(strings.TrimSpace(b.SummonerName))
			if bExact != "" {
				for _, p := range e.players {
					ip := matchedByPlayerID[p.ID]
					if strings.ToLower(strings.TrimSpace(ip.SummonerName)) == bExact ||
						strings.ToLower(strings.TrimSpace(p.Name)) == bExact ||
						(p.TagLine != "" && strings.ToLower(strings.TrimSpace(p.Name+"#"+p.TagLine)) == bExact) {
						targetPID = p.ID
						break
					}
				}
			}
		}
		if targetPID == "" {
			bnk := normName(b.SummonerName)
			if bnk != "" {
				var matchedIDs []string
				for _, p := range e.players {
					if normName(p.Name) == bnk {
						matchedIDs = append(matchedIDs, p.ID)
					}
				}
				if len(matchedIDs) == 1 {
					targetPID = matchedIDs[0]
				}
			}
		}
		if targetPID != "" {
			addBannedForPlayer(targetPID, b)
			recordAllBanned(targetPID, b)
		} else {
			recordAllBanned("unmatched:"+b.SummonerName, b)
		}
	}

	inputs := make(map[string]ManualSettlePlayer, len(e.players))
	for _, p := range e.players {
		ip := matchedByPlayerID[p.ID]
		inputs[p.ID] = ManualSettlePlayer{
			PlayerID:     p.ID,
			Name:         p.Name,
			ChampionID:   ip.ChampionID,
			ChampionName: ip.ChampionName,
			RawDamage:    ip.Damage,
			Kills:        ip.Kills,
			Deaths:       ip.Deaths,
			Assists:      ip.Assists,
		}
	}

	rr := e.buildSettledRoundLocked(ing.GameID, queueName, ing.GameDurationSec, inputs, bannedByPlayerID, allBanned)
	e.history = append(e.history, rr)
	e.activeRoundID = rr.ID
	e.persistLocked()
	return &rr, nil
}

func rosterOverlapsIngest(roster []Player, ingPlayers []cloud.MatchIngestPlayer) bool {
	if len(roster) == 0 || len(ingPlayers) == 0 {
		return false
	}
	for _, p := range roster {
		nk := normName(p.Name)
		for _, ip := range ingPlayers {
			if p.PUUID != "" && ip.PUUID != "" && p.PUUID == ip.PUUID {
				return true
			}
			if nk != "" && normName(ip.SummonerName) == nk {
				return true
			}
		}
	}
	return false
}

func isDefaultSlotRoster(players []Player) bool {
	if len(players) == 0 {
		return true
	}
	for _, p := range players {
		if !strings.HasPrefix(p.ID, "slot_") {
			return false
		}
	}
	return true
}

func (e *Engine) adoptRosterFromIngestLocked(ing cloud.MatchIngestPayload) {
	for _, oldP := range e.players {
		e.rememberFactorLocked(oldP)
	}
	players := make([]Player, 0, len(ing.Players))
	for i, ip := range ing.Players {
		name := strings.TrimSpace(ip.SummonerName)
		tagLine := ""
		if idx := strings.Index(name, "#"); idx > 0 {
			tagLine = strings.TrimSpace(name[idx+1:])
			name = strings.TrimSpace(name[:idx])
		}
		if name == "" {
			name = fmt.Sprintf("玩家%d", i+1)
		}
		puuid := lcu.CleanPUUID(ip.PUUID)
		id := puuid
		if id == "" {
			id = fmt.Sprintf("ing_%d_%s", i+1, normName(name))
		}
		tid := 0
		if ip.Team10p == "blue" {
			tid = 100
		} else if ip.Team10p == "red" {
			tid = 200
		}
		p := Player{
			ID:            id,
			PUUID:         puuid,
			Name:          name,
			TagLine:       tagLine,
			ProfileIconID: ip.ProfileIconID,
			ChampionID:    ip.ChampionID,
			ChampionName:  ip.ChampionName,
			IsHost:        i == 0,
			TeamID:        tid,
			AvatarColor:   avatarPalette[i%len(avatarPalette)],
		}
		p.Factor = e.recallFactorLocked(p)
		players = append(players, p)
	}
	// Disambiguate duplicate display names using #tagLine when available
	nameCounts := make(map[string]int, len(players))
	for _, p := range players {
		nameCounts[normName(p.Name)]++
	}
	for i := range players {
		if nameCounts[normName(players[i].Name)] > 1 && players[i].TagLine != "" && !strings.Contains(players[i].Name, "#") {
			players[i].Name = players[i].Name + "#" + players[i].TagLine
		}
	}
	e.players = players
	e.groupsLocked = false
	e.activeVote = nil
	if len(players) > 5 || ing.MatchOutcome == "custom" {
		e.mode = ModeCustom10
	} else if e.mode == ModeCustom10 {
		e.mode = Mode221
	}
	e.buildDefaultGroupsLocked(false)
}

// SettleManual settles a round from manual UI input (or records a manual remake void).
func (e *Engine) SettleManual(in ManualSettleInput) (*RoundResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.players) == 0 {
		return nil, fmt.Errorf("当前名单为空，无法结算")
	}
	queueName := strings.TrimSpace(in.QueueName)
	if queueName == "" {
		queueName = "海克斯大乱斗"
	}
	dur := in.DurationSec
	if dur <= 0 {
		dur = 1080
	}

	if in.IsRemake {
		rr := e.recordRemakeLocked("", queueName, 195, "本局已标记为重开作废，不计入今晚胜场与场次，已通过的个人系数原样保留")
		e.persistLocked()
		return &rr, nil
	}

	inputs := make(map[string]ManualSettlePlayer, len(in.Players))
	for _, mp := range in.Players {
		if mp.PlayerID != "" {
			inputs[mp.PlayerID] = mp
		} else if mp.Name != "" {
			for _, p := range e.players {
				if normName(p.Name) == normName(mp.Name) {
					inputs[p.ID] = mp
					break
				}
			}
		}
	}

	totalCheck := 0
	for _, mp := range inputs {
		if mp.RawDamage > 0 {
			totalCheck += mp.RawDamage
		}
	}
	if totalCheck == 0 {
		return nil, fmt.Errorf("请至少录入一位召唤师的对英雄伤害后再结算")
	}

	rr := e.buildSettledRoundLocked("", queueName, dur, inputs, nil, nil)
	e.history = append(e.history, rr)
	e.activeRoundID = rr.ID
	e.persistLocked()
	return &rr, nil
}

func (e *Engine) recordRemakeLocked(gameID, queueName string, durSec int, reason string) RoundResult {
	roundNum := len(e.history) + 1
	rr := RoundResult{
		ID:           fmt.Sprintf("round_%d_%d", roundNum, time.Now().UnixNano()),
		RoundNumber:  roundNum,
		GameID:       gameID,
		QueueName:    queueName,
		Mode:         e.mode,
		DurationSec:  durSec,
		CreatedAt:    time.Now().Format("15:04"),
		IsRemake:     true,
		RemakeReason: reason,
		ReportText:   fmt.Sprintf("【海克斯大乱斗 · 第 %d 局】重开作废（不计胜场，个人系数保留）", roundNum),
	}
	e.history = append(e.history, rr)
	e.activeRoundID = rr.ID
	return rr
}

func (e *Engine) buildSettledRoundLocked(
	gameID, queueName string,
	durSec int,
	inputs map[string]ManualSettlePlayer,
	bannedByPlayerID map[string][]cloud.BannedAugmentHit,
	allBanned []cloud.BannedAugmentHit,
) RoundResult {
	if !e.groupsValidLocked() {
		e.buildDefaultGroupsLocked(false)
	}
	pMap := make(map[string]Player, len(e.players))
	for _, p := range e.players {
		pMap[p.ID] = p
	}

	settledGroups := make([]SettledGroup, 0, len(e.groups))
	var totalRaw, totalScored int64

	for _, g := range e.groups {
		if len(g.PlayerIDs) == 0 {
			continue
		}
		mult := g.Multiplier
		if mult < 1 {
			mult = 1
		}
		sg := SettledGroup{
			ID:         g.ID,
			Label:      g.Label,
			Subtitle:   g.Subtitle,
			Multiplier: mult,
			Accent:     g.Accent,
			Players:    make([]SettledPlayer, 0, len(g.PlayerIDs)),
		}
		for _, pid := range g.PlayerIDs {
			p, ok := pMap[pid]
			if !ok {
				continue
			}
			in := inputs[pid]
			raw := in.RawDamage
			if raw < 0 {
				raw = 0
			}
			champID := in.ChampionID
			if champID == 0 {
				champID = p.ChampionID
			}
			champName := strings.TrimSpace(in.ChampionName)
			if champName == "" {
				champName = p.ChampionName
			}
			scored := ComputeScoredDamage(raw, p.Factor, mult)
			var pBanned []cloud.BannedAugmentHit
			if bannedByPlayerID != nil {
				pBanned = bannedByPlayerID[p.ID]
			}
			sg.Players = append(sg.Players, SettledPlayer{
				PlayerID:        p.ID,
				Name:            p.Name,
				ProfileIconID:   p.ProfileIconID,
				AvatarColor:     p.AvatarColor,
				ChampionID:      champID,
				ChampionName:    champName,
				RawDamage:       raw,
				PersonalFactor:  p.Factor,
				GroupMultiplier: mult,
				EffectivePct:    int(p.Factor) * mult,
				ScoredDamage:    scored,
				Kills:           in.Kills,
				Deaths:          in.Deaths,
				Assists:         in.Assists,
				BannedAugments:  pBanned,
			})
			sg.RawDamage += int64(raw)
			sg.ScoredDamage += scored
		}
		totalRaw += sg.RawDamage
		totalScored += sg.ScoredDamage
		settledGroups = append(settledGroups, sg)
	}

	// Sort descending by final scored damage, tie-break by raw damage
	sort.SliceStable(settledGroups, func(i, j int) bool {
		if settledGroups[i].ScoredDamage != settledGroups[j].ScoredDamage {
			return settledGroups[i].ScoredDamage > settledGroups[j].ScoredDamage
		}
		return settledGroups[i].RawDamage > settledGroups[j].RawDamage
	})

	// Compute exact raw & scored shares and shared same-scale visual percentages
	maxShare := 0.0
	for i := range settledGroups {
		if totalRaw > 0 {
			settledGroups[i].RawSharePct = round1(float64(settledGroups[i].RawDamage) * 100.0 / float64(totalRaw))
		}
		if totalScored > 0 {
			settledGroups[i].ScoredSharePct = round1(float64(settledGroups[i].ScoredDamage) * 100.0 / float64(totalScored))
		}
		if settledGroups[i].RawSharePct > maxShare {
			maxShare = settledGroups[i].RawSharePct
		}
		if settledGroups[i].ScoredSharePct > maxShare {
			maxShare = settledGroups[i].ScoredSharePct
		}
	}
	scaleMax := math.Ceil(maxShare/5.0) * 5.0
	if scaleMax < 50 {
		scaleMax = 50
	}
	if scaleMax > 100 {
		scaleMax = 100
	}

	var topScored int64
	if len(settledGroups) > 0 {
		topScored = settledGroups[0].ScoredDamage
	}
	winnerLabels := make([]string, 0, 1)
	for i := range settledGroups {
		settledGroups[i].RawBarPct = round1(math.Min(100, settledGroups[i].RawSharePct/scaleMax*100.0))
		settledGroups[i].ScoredBarPct = round1(math.Min(100, settledGroups[i].ScoredSharePct/scaleMax*100.0))
		if topScored > 0 && settledGroups[i].ScoredDamage == topScored {
			settledGroups[i].IsWinner = true
			winnerLabels = append(winnerLabels, settledGroups[i].Label)
		}
	}

	roundNum := len(e.history) + 1
	rr := RoundResult{
		ID:             fmt.Sprintf("round_%d_%d", roundNum, time.Now().UnixNano()),
		RoundNumber:    roundNum,
		GameID:         gameID,
		QueueName:      queueName,
		Mode:           e.mode,
		DurationSec:    durSec,
		CreatedAt:      time.Now().Format("15:04"),
		IsRemake:       false,
		ScaleMaxPct:    scaleMax,
		TotalRawDamage: totalRaw,
		TotalScored:    totalScored,
		WinnerLabels:   winnerLabels,
		Groups:         settledGroups,
		BannedAugments: allBanned,
	}
	rr.ReportText = formatRoundReport(rr)
	return rr
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func formatIntComma(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func formatRoundReport(rr RoundResult) string {
	var b strings.Builder
	modeLabel := string(rr.Mode)
	if rr.Mode == ModeSolo {
		modeLabel = "个人赛"
	} else if rr.Mode == ModeCustom10 {
		modeLabel = "十人自定义"
	}
	fmt.Fprintf(&b, "【%s · 伤害局第 %d 局 (%s)】\n", rr.QueueName, rr.RoundNumber, modeLabel)
	if len(rr.WinnerLabels) > 0 {
		fmt.Fprintf(&b, "本局胜出：%s\n", strings.Join(rr.WinnerLabels, " / "))
	}
	for i, g := range rr.Groups {
		mark := fmt.Sprintf("#%d", i+1)
		if g.IsWinner {
			mark = "🏆"
		}
		multTag := ""
		if g.Multiplier > 1 {
			multTag = fmt.Sprintf(" (×%d双倍)", g.Multiplier)
		}
		fmt.Fprintf(&b, "%s %s%s：计分 %s (%.1f%%) | 原始 %s (%.1f%%)\n",
			mark, g.Label, multTag,
			formatIntComma(g.ScoredDamage), g.ScoredSharePct,
			formatIntComma(g.RawDamage), g.RawSharePct)
		for _, p := range g.Players {
			ch := ""
			if p.ChampionName != "" {
				ch = "[" + p.ChampionName + "]"
			}
			fStr := FormatFactor(p.PersonalFactor)
			fmt.Fprintf(&b, "   - %s%s：原始 %s × %s", p.Name, ch, formatIntComma(int64(p.RawDamage)), fStr)
			if p.GroupMultiplier > 1 {
				fmt.Fprintf(&b, " × %d", p.GroupMultiplier)
			}
			fmt.Fprintf(&b, " = %s\n", formatIntComma(p.ScoredDamage))
		}
	}
	if len(rr.BannedAugments) > 0 {
		names := make([]string, 0, len(rr.BannedAugments))
		for _, ba := range rr.BannedAugments {
			names = append(names, fmt.Sprintf("%s(%s)", ba.SummonerName, ba.CNName))
		}
		fmt.Fprintf(&b, "禁选海克斯提醒：%s\n", strings.Join(names, "、"))
	}
	return strings.TrimSpace(b.String())
}

// SelectRound switches which historical round is inspected on Tab 2 (结算).
func (e *Engine) SelectRound(roundID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.history {
		if r.ID == roundID {
			e.activeRoundID = r.ID
			return nil
		}
	}
	return fmt.Errorf("未找到对应的对局记录")
}

// ResetTonight clears tonight's match history & leaderboard while keeping the current roster and approved factors.
func (e *Engine) ResetTonight() {
	e.mu.Lock()
	e.history = nil
	e.activeRoundID = ""
	e.persistLocked()
	e.mu.Unlock()
}

func leaderboardPlayerKey(p SettledPlayer) string {
	id := strings.TrimSpace(p.PlayerID)
	if id != "" &&
		!strings.HasPrefix(id, "slot_") &&
		!strings.HasPrefix(id, "manual_") &&
		!strings.HasPrefix(id, "lcu_") &&
		!strings.HasPrefix(id, "ing_") {
		return "id:" + id
	}
	if nk := normName(p.Name); nk != "" {
		return "name:" + nk
	}
	return id
}

func (e *Engine) computeLeaderboardLocked() LeaderboardSummary {
	type agg struct {
		playerID      string
		name          string
		profileIconID int
		avatarColor   string
		games         int
		wins          int
		totalRaw      int64
		maxRaw        int
	}
	byKey := make(map[string]*agg)
	validRounds := 0
	remakeRounds := 0
	var highest *HighestDamageRecord

	for _, r := range e.history {
		if r.IsRemake {
			remakeRounds++
			continue
		}
		validRounds++
		for _, g := range r.Groups {
			for _, p := range g.Players {
				k := leaderboardPlayerKey(p)
				a, ok := byKey[k]
				if !ok {
					a = &agg{
						playerID:      p.PlayerID,
						name:          p.Name,
						profileIconID: p.ProfileIconID,
						avatarColor:   p.AvatarColor,
					}
					byKey[k] = a
				}
				if p.ProfileIconID > 0 {
					a.profileIconID = p.ProfileIconID
				}
				a.games++
				if g.IsWinner {
					a.wins++
				}
				a.totalRaw += int64(p.RawDamage)
				if p.RawDamage > a.maxRaw {
					a.maxRaw = p.RawDamage
				}
				if highest == nil || p.RawDamage > highest.RawDamage {
					highest = &HighestDamageRecord{
						PlayerName:   p.Name,
						ChampionName: p.ChampionName,
						RawDamage:    p.RawDamage,
						RoundNumber:  r.RoundNumber,
					}
				}
			}
		}
	}

	entries := make([]LeaderboardEntry, 0, len(byKey))
	for _, a := range byKey {
		wr := 0.0
		avg := 0
		if a.games > 0 {
			wr = round1(float64(a.wins) * 100.0 / float64(a.games))
			avg = int((a.totalRaw + int64(a.games)/2) / int64(a.games))
		}
		entries = append(entries, LeaderboardEntry{
			PlayerID:       a.playerID,
			Name:           a.name,
			ProfileIconID:  a.profileIconID,
			AvatarColor:    a.avatarColor,
			Games:          a.games,
			Wins:           a.wins,
			WinRatePct:     wr,
			AvgRawDamage:   avg,
			MaxRawDamage:   a.maxRaw,
			TotalRawDamage: a.totalRaw,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Wins != entries[j].Wins {
			return entries[i].Wins > entries[j].Wins
		}
		if entries[i].WinRatePct != entries[j].WinRatePct {
			return entries[i].WinRatePct > entries[j].WinRatePct
		}
		if entries[i].AvgRawDamage != entries[j].AvgRawDamage {
			return entries[i].AvgRawDamage > entries[j].AvgRawDamage
		}
		if entries[i].MaxRawDamage != entries[j].MaxRawDamage {
			return entries[i].MaxRawDamage > entries[j].MaxRawDamage
		}
		return entries[i].Name < entries[j].Name
	})
	for i := range entries {
		entries[i].Rank = i + 1
	}

	summary := LeaderboardSummary{
		ValidRounds:   validRounds,
		RemakeRounds:  remakeRounds,
		HighestSingle: highest,
		Entries:       entries,
	}
	if len(entries) > 0 {
		summary.TopWinnerName = entries[0].Name
		summary.TopWinnerWins = entries[0].Wins
		summary.TopWinnerRate = entries[0].WinRatePct
	}
	summary.LeaderboardText = formatLeaderboardText(summary)
	return summary
}

func formatLeaderboardText(lb LeaderboardSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【海克斯大乱斗 · 今晚伤害局总榜（有效 %d 局）】\n", lb.ValidRounds)
	for _, e := range lb.Entries {
		fmt.Fprintf(&b, "%d. %s | %d场 %d胜 (%.0f%%) | 场均 %s | 最高 %s\n",
			e.Rank, e.Name, e.Games, e.Wins, e.WinRatePct,
			formatIntComma(int64(e.AvgRawDamage)), formatIntComma(int64(e.MaxRawDamage)))
	}
	if lb.HighestSingle != nil {
		champ := strings.TrimSpace(lb.HighestSingle.ChampionName)
		if champ != "" {
			fmt.Fprintf(&b, "单局最高实际伤害：%s（%s · %s）",
				lb.HighestSingle.PlayerName, champ, formatIntComma(int64(lb.HighestSingle.RawDamage)))
		} else {
			fmt.Fprintf(&b, "单局最高实际伤害：%s（%s）",
				lb.HighestSingle.PlayerName, formatIntComma(int64(lb.HighestSingle.RawDamage)))
		}
	}
	return strings.TrimSpace(b.String())
}

// Snapshot returns a thread-safe deep copy of the full damage-match UI state.
func (e *Engine) Snapshot() StateSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()

	players := append([]Player(nil), e.players...)
	groups := make([]Group, len(e.groups))
	for i, g := range e.groups {
		groups[i] = g
		groups[i].PlayerIDs = append([]string(nil), g.PlayerIDs...)
	}
	history := make([]RoundResult, len(e.history))
	copy(history, e.history)

	var activeRound *RoundResult
	for i := range history {
		if history[i].ID == e.activeRoundID {
			cp := history[i]
			activeRound = &cp
			break
		}
	}
	if activeRound == nil && len(history) > 0 {
		cp := history[len(history)-1]
		activeRound = &cp
	}

	step := 1
	if len(players) >= 2 {
		step = 2
	}
	if e.groupsLocked {
		step = 3
	}
	if activeRound != nil && !activeRound.IsRemake && len(history) > 0 && e.groupsLocked {
		step = 4
	}

	return StateSnapshot{
		Mode:          e.mode,
		RosterSource:  e.rosterSource,
		IsDemo:        e.isDemo,
		DemoPreset:    e.demoPreset,
		GroupsLocked:  e.groupsLocked,
		CurrentStep:   step,
		Players:       players,
		Groups:        groups,
		ActiveVote:    cloneVote(e.activeVote),
		ActiveRoundID: e.activeRoundID,
		ActiveRound:   activeRound,
		History:       history,
		Leaderboard:   e.computeLeaderboardLocked(),
	}
}

// LoadDemoPreset populates realistic, 100% pure damage-match showcase data for instant preview & promo recording.
// Presets: "5p" (2+2+1), "solo" (个人赛), "10p" (十人自定义), "remake" (append remake void round).
func (e *Engine) LoadDemoPreset(preset string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "", "5p", "2+2+1":
		e.stashRealSessionLocked()
		e.loadDemo5pLocked(Mode221)
	case "solo":
		e.stashRealSessionLocked()
		e.loadDemo5pLocked(ModeSolo)
	case "10p", "custom10":
		e.stashRealSessionLocked()
		e.loadDemo10pLocked()
	case "remake":
		e.stashRealSessionLocked()
		if !e.isDemo || len(e.players) == 0 {
			e.loadDemo5pLocked(Mode221)
		}
		e.recordRemakeLocked("DEMO_REMAKE", "海克斯大乱斗", 192, "开局 3 分钟有队友掉线触发提前重开 · 本局作废，不计入场次与胜场，已通过个人系数保持不变")
	default:
		return fmt.Errorf("未知示例预设: %s", preset)
	}
	return nil
}

// OpenDemoVote opens a live non-blocking >2/3 vote demo (target: non-host 电弧泽丽 -> 1.25x, host auto-yes + 1 yes -> needs 1 more).
func (e *Engine) OpenDemoVote() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.players) < 4 {
		e.stashRealSessionLocked()
		e.loadDemo5pLocked(Mode221)
	}
	target := e.players[1] // non-host 电弧泽丽
	voters := make([]VoterBallot, 0, len(e.players)-1)
	yesAdded := 0
	for _, p := range e.players {
		if p.ID == target.ID {
			continue
		}
		ch := ChoicePending
		if p.IsHost {
			ch = ChoiceYes
		} else if yesAdded == 0 {
			ch = ChoiceYes
			yesAdded++
		}
		voters = append(voters, VoterBallot{
			PlayerID: p.ID,
			Name:     p.Name,
			IsHost:   p.IsHost,
			Choice:   ch,
		})
	}
	v := &FactorVote{
		ID:               "demo_vote_1",
		TargetPlayerID:   target.ID,
		TargetName:       target.Name,
		TargetIsHost:     false,
		OldFactor:        target.Factor,
		ProposedFactor:   125,
		ExcludedPlayerID: target.ID,
		ExcludedName:     target.Name,
		Voters:           voters,
		TotalVoters:      len(voters),
		Needed:           NeededVotes(len(voters)),
		Status:           VotePending,
		CreatedAt:        "21:18:05",
	}
	e.evaluateVoteLocked(v)
	e.activeVote = v
}

func (e *Engine) loadDemo5pLocked(mode Mode) {
	e.isDemo = true
	e.rosterSource = "demo"
	e.mode = mode
	if mode == ModeSolo {
		e.demoPreset = "solo"
	} else {
		e.demoPreset = "5p"
	}
	e.groupsLocked = true
	e.activeVote = nil
	e.history = nil

	e.players = []Player{
		{ID: "dp1", Name: "雾凇剑姬", TagLine: "CN1", ChampionID: 126, ChampionName: "杰斯", IsHost: true, Factor: 115, AvatarColor: "#D97757"},
		{ID: "dp2", Name: "电弧泽丽", TagLine: "2077", ChampionID: 221, ChampionName: "泽丽", IsHost: false, Factor: 100, AvatarColor: "#5BB98C"},
		{ID: "dp3", Name: "星落卡莎", TagLine: "8848", ChampionID: 145, ChampionName: "卡莎", IsHost: false, Factor: 100, AvatarColor: "#6B9BD2"},
		{ID: "dp4", Name: "月影拉克丝", TagLine: "0520", ChampionID: 99, ChampionName: "拉克丝", IsHost: false, Factor: 110, AvatarColor: "#C99A4E"},
		{ID: "dp5", Name: "熔岩吉格斯", TagLine: "6666", ChampionID: 115, ChampionName: "吉格斯", IsHost: false, Factor: 100, AvatarColor: "#A97BD6"},
	}
	for _, p := range e.players {
		e.rememberFactorLocked(p)
	}

	if mode == ModeSolo {
		e.buildDefaultGroupsLocked(false)
		r1 := e.buildSettledRoundLocked("DEMO_S1", "海克斯大乱斗", 980, map[string]ManualSettlePlayer{
			"dp1": {PlayerID: "dp1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 56200, Kills: 15, Deaths: 6, Assists: 18},
			"dp2": {PlayerID: "dp2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 48900, Kills: 13, Deaths: 7, Assists: 14},
			"dp3": {PlayerID: "dp3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 51400, Kills: 14, Deaths: 5, Assists: 16},
			"dp4": {PlayerID: "dp4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 44100, Kills: 10, Deaths: 6, Assists: 25},
			"dp5": {PlayerID: "dp5", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 61800, Kills: 16, Deaths: 5, Assists: 21},
		}, nil, nil)
		r1.CreatedAt = "20:32"
		e.history = append(e.history, r1)

		r2 := e.buildSettledRoundLocked("DEMO_S2", "海克斯大乱斗", 1125, map[string]ManualSettlePlayer{
			"dp1": {PlayerID: "dp1", ChampionID: 81, ChampionName: "伊泽瑞尔", RawDamage: 63400, Kills: 17, Deaths: 5, Assists: 20},
			"dp2": {PlayerID: "dp2", ChampionID: 222, ChampionName: "金克丝", RawDamage: 59800, Kills: 16, Deaths: 7, Assists: 15},
			"dp3": {PlayerID: "dp3", ChampionID: 110, ChampionName: "韦鲁斯", RawDamage: 52700, Kills: 12, Deaths: 6, Assists: 19},
			"dp4": {PlayerID: "dp4", ChampionID: 63, ChampionName: "布兰德", RawDamage: 57100, Kills: 14, Deaths: 9, Assists: 22},
			"dp5": {PlayerID: "dp5", ChampionID: 101, ChampionName: "泽拉斯", RawDamage: 54900, Kills: 13, Deaths: 4, Assists: 24},
		}, nil, nil)
		r2.CreatedAt = "21:05"
		e.history = append(e.history, r2)
		e.activeRoundID = r2.ID
		return
	}

	// 2+2+1 showcase: 3 earlier realistic rounds + Round 4 dramatic C-group ×2 comeback!
	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp1", "dp3"}},
		{ID: "B", Label: "B 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp2", "dp5"}},
		{ID: "C", Label: "C 组", Subtitle: "单人双倍", Multiplier: 2, Accent: true, PlayerIDs: []string{"dp4"}},
	}
	r1 := e.buildSettledRoundLocked("DEMO_221_1", "海克斯大乱斗", 940, map[string]ManualSettlePlayer{
		"dp1": {PlayerID: "dp1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 48600, Kills: 14, Deaths: 6, Assists: 17},
		"dp3": {PlayerID: "dp3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 44200, Kills: 12, Deaths: 5, Assists: 15},
		"dp2": {PlayerID: "dp2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 41300, Kills: 11, Deaths: 7, Assists: 13},
		"dp5": {PlayerID: "dp5", ChampionID: 63, ChampionName: "布兰德", RawDamage: 46900, Kills: 13, Deaths: 8, Assists: 19},
		"dp4": {PlayerID: "dp4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 39200, Kills: 9, Deaths: 4, Assists: 24},
	}, nil, nil)
	r1.CreatedAt = "20:15"
	e.history = append(e.history, r1)

	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp2", "dp4"}},
		{ID: "B", Label: "B 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp1", "dp5"}},
		{ID: "C", Label: "C 组", Subtitle: "单人双倍", Multiplier: 2, Accent: true, PlayerIDs: []string{"dp3"}},
	}
	r2 := e.buildSettledRoundLocked("DEMO_221_2", "海克斯大乱斗", 1045, map[string]ManualSettlePlayer{
		"dp2": {PlayerID: "dp2", ChampionID: 222, ChampionName: "金克丝", RawDamage: 52400, Kills: 15, Deaths: 6, Assists: 16},
		"dp4": {PlayerID: "dp4", ChampionID: 101, ChampionName: "泽拉斯", RawDamage: 47800, Kills: 11, Deaths: 5, Assists: 22},
		"dp1": {PlayerID: "dp1", ChampionID: 81, ChampionName: "伊泽瑞尔", RawDamage: 53900, Kills: 16, Deaths: 7, Assists: 18},
		"dp5": {PlayerID: "dp5", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 49100, Kills: 12, Deaths: 6, Assists: 21},
		"dp3": {PlayerID: "dp3", ChampionID: 110, ChampionName: "韦鲁斯", RawDamage: 54600, Kills: 14, Deaths: 5, Assists: 19},
	}, nil, nil)
	r2.CreatedAt = "20:38"
	e.history = append(e.history, r2)

	// Round 3: Remake void (shows clean remake tracking without affecting leaderboard!)
	r3 := e.recordRemakeLocked("DEMO_221_3", "海克斯大乱斗", 188, "敌方未连入触发 3 分钟提前重开 · 本局作废，不计胜场")
	r3.CreatedAt = "20:54"
	e.history[len(e.history)-1] = r3

	// Round 4 (Active): A(雾凇剑姬 1.15x + 电弧泽丽 1.00x) vs B(星落卡莎 1.00x + 月影拉克丝 1.10x) vs C(熔岩吉格斯 ×2 单人双倍)
	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp1", "dp2"}},
		{ID: "B", Label: "B 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp3", "dp4"}},
		{ID: "C", Label: "C 组", Subtitle: "单人双倍", Multiplier: 2, Accent: true, PlayerIDs: []string{"dp5"}},
	}
	r4 := e.buildSettledRoundLocked("DEMO_221_4", "海克斯大乱斗", 1118, map[string]ManualSettlePlayer{
		"dp1": {PlayerID: "dp1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 45200, Kills: 14, Deaths: 6, Assists: 18},
		"dp2": {PlayerID: "dp2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 36800, Kills: 10, Deaths: 7, Assists: 16},
		"dp3": {PlayerID: "dp3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 39400, Kills: 11, Deaths: 6, Assists: 15},
		"dp4": {PlayerID: "dp4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 33600, Kills: 8, Deaths: 5, Assists: 26},
		"dp5": {PlayerID: "dp5", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 58420, Kills: 17, Deaths: 4, Assists: 21},
	}, nil, nil)
	r4.CreatedAt = "21:16"
	e.history = append(e.history, r4)
	e.activeRoundID = r4.ID
}

func (e *Engine) loadDemo10pLocked() {
	e.isDemo = true
	e.rosterSource = "demo"
	e.mode = ModeCustom10
	e.demoPreset = "10p"
	e.groupsLocked = true
	e.activeVote = nil
	e.history = nil

	e.players = []Player{
		{ID: "b1", Name: "雾凇剑姬", ChampionID: 126, ChampionName: "杰斯", IsHost: true, TeamID: 100, Factor: 110, AvatarColor: "#6B9BD2"},
		{ID: "b2", Name: "电弧泽丽", ChampionID: 221, ChampionName: "泽丽", TeamID: 100, Factor: 100, AvatarColor: "#5BB98C"},
		{ID: "b3", Name: "星落卡莎", ChampionID: 145, ChampionName: "卡莎", TeamID: 100, Factor: 100, AvatarColor: "#5BAEB7"},
		{ID: "b4", Name: "月影拉克丝", ChampionID: 99, ChampionName: "拉克丝", TeamID: 100, Factor: 100, AvatarColor: "#7C8EDB"},
		{ID: "b5", Name: "苍穹布隆", ChampionID: 201, ChampionName: "布隆", TeamID: 100, Factor: 120, AvatarColor: "#8BB35B"},
		{ID: "r1", Name: "熔岩吉格斯", ChampionID: 115, ChampionName: "吉格斯", TeamID: 200, Factor: 100, AvatarColor: "#D97757"},
		{ID: "r2", Name: "绯红莎弥拉", ChampionID: 360, ChampionName: "莎弥拉", TeamID: 200, Factor: 100, AvatarColor: "#D46E8A"},
		{ID: "r3", Name: "寒鸦斯维因", ChampionID: 50, ChampionName: "斯维因", TeamID: 200, Factor: 105, AvatarColor: "#C99A4E"},
		{ID: "r4", Name: "流火火男", ChampionID: 63, ChampionName: "布兰德", TeamID: 200, Factor: 100, AvatarColor: "#CF7F4E"},
		{ID: "r5", Name: "暗裔亚托克斯", ChampionID: 266, ChampionName: "亚托克斯", TeamID: 200, Factor: 100, AvatarColor: "#A97BD6"},
	}
	e.buildDefaultGroupsLocked(false)
	r1 := e.buildSettledRoundLocked("DEMO_10P_1", "十人自定义内战", 1240, map[string]ManualSettlePlayer{
		"b1": {PlayerID: "b1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 46800, Kills: 14, Deaths: 7, Assists: 19},
		"b2": {PlayerID: "b2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 41200, Kills: 11, Deaths: 8, Assists: 17},
		"b3": {PlayerID: "b3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 44900, Kills: 13, Deaths: 6, Assists: 15},
		"b4": {PlayerID: "b4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 38100, Kills: 9, Deaths: 6, Assists: 28},
		"b5": {PlayerID: "b5", ChampionID: 201, ChampionName: "布隆", RawDamage: 21400, Kills: 3, Deaths: 9, Assists: 34},
		"r1": {PlayerID: "r1", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 52300, Kills: 15, Deaths: 6, Assists: 21},
		"r2": {PlayerID: "r2", ChampionID: 360, ChampionName: "莎弥拉", RawDamage: 45100, Kills: 16, Deaths: 9, Assists: 12},
		"r3": {PlayerID: "r3", ChampionID: 50, ChampionName: "斯维因", RawDamage: 39600, Kills: 10, Deaths: 8, Assists: 24},
		"r4": {PlayerID: "r4", ChampionID: 63, ChampionName: "布兰德", RawDamage: 48700, Kills: 12, Deaths: 10, Assists: 23},
		"r5": {PlayerID: "r5", ChampionID: 266, ChampionName: "亚托克斯", RawDamage: 34200, Kills: 9, Deaths: 8, Assists: 16},
	}, nil, nil)
	r1.CreatedAt = "21:20"
	e.history = append(e.history, r1)
	e.activeRoundID = r1.ID
}
