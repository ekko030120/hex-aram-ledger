package damage

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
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
	Mode22       Mode = "2+2"
	ModeSolo     Mode = "solo"
	ModeCustom10 Mode = "custom10"
)

const (
	MinHookRatio     = 10   // 0.10
	DefaultHookRatio = 100  // 1.00
	MaxHookRatio     = 1000 // 10.00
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
	Name          string `json:"name"`                 // Effective display name (CustomName if set, else GameName)
	GameName      string `json:"gameName,omitempty"`   // Original LCU/Riot name preserved for matching & restore
	CustomName    string `json:"customName,omitempty"` // User-customized display nickname (e.g. streamer name)
	TagLine       string `json:"tagLine,omitempty"`
	ProfileIconID int    `json:"profileIconId,omitempty"`
	ChampionID    int    `json:"championId,omitempty"`
	ChampionName  string `json:"championName,omitempty"`
	IsHost        bool   `json:"isHost"`
	Excluded      bool   `json:"excluded,omitempty"` // true = 路人/不计入分组、结算与总榜
	TeamID        int    `json:"teamId,omitempty"`   // 100 blue, 200 red for custom10
	Floor         int    `json:"floor,omitempty"`    // champ-select floor 1..5 (1F = top), 0 = unknown
	Factor        Factor `json:"factor"`             // 100..500 hundredths
	AvatarColor   string `json:"avatarColor"`
}

// Group defines one competing group (or outside side-hook bench in 2+2) in the active match setup.
type Group struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Subtitle    string   `json:"subtitle,omitempty"`
	Multiplier  int      `json:"multiplier"` // 2 for C-group solo double in 2+2+1, else 1
	Accent      bool     `json:"accent"`     // true for C-group solo double highlight
	OutsideMain bool     `json:"outsideMain,omitempty"`
	PlayerIDs   []string `json:"playerIds"`
}

// SideHook defines an independent 1v1 damage challenge ("把挂") between any two active players,
// completely decoupled from main team groupings.
// RatioA and RatioB are stored in integer hundredths [10, 1000] (0.10 .. 10.00).
// e.g. RatioA=100, RatioB=150 means "1 : 1.5" -> A*1.00 vs B*1.50 (A must exceed B's 1.50x damage to win).
type SideHook struct {
	ID                string `json:"id"`
	PlayerAID         string `json:"playerAId"`
	PlayerBID         string `json:"playerBId"`
	RatioA            int    `json:"ratioA"`
	RatioB            int    `json:"ratioB"`
	UsePersonalFactor bool   `json:"usePersonalFactor,omitempty"`
	SingleRound       bool   `json:"singleRound,omitempty"` // true = 单局单挑/临挂（本局结算后自动停用），false = 持续把挂
	Active            bool   `json:"active"`
	Note              string `json:"note,omitempty"`
}

// SettledHook records one round's transparent 1v1 side-hook settlement with explicit ratio formula.
type SettledHook struct {
	HookID            string `json:"hookId"`
	PlayerAID         string `json:"playerAId"`
	PlayerAName       string `json:"playerAName"`
	PlayerBID         string `json:"playerBId"`
	PlayerBName       string `json:"playerBName"`
	RatioA            int    `json:"ratioA"`
	RatioB            int    `json:"ratioB"`
	RatioLabel        string `json:"ratioLabel"`
	UsePersonalFactor bool   `json:"usePersonalFactor,omitempty"`
	SingleRound       bool   `json:"singleRound,omitempty"`
	RawA              int    `json:"rawA"`
	RawB              int    `json:"rawB"`
	FactorA           Factor `json:"factorA"`
	FactorB           Factor `json:"factorB"`
	ScoreA            int64  `json:"scoreA"`
	ScoreB            int64  `json:"scoreB"`
	WinnerID          string `json:"winnerId"` // playerAId, playerBId, or "draw"
	WinnerName        string `json:"winnerName"`
	FormulaText       string `json:"formulaText"`
	RuleSummary       string `json:"ruleSummary"`
	Note              string `json:"note,omitempty"`
}

// SettledSoloPlayer holds one individual's direct ranked result in ModeSolo (个人赛).
type SettledSoloPlayer struct {
	Rank           int           `json:"rank"`
	IsWinner       bool          `json:"isWinner"`
	IsLast         bool          `json:"isLast"`
	RawSharePct    float64       `json:"rawSharePct"`
	ScoredSharePct float64       `json:"scoredSharePct"`
	RawBarPct      float64       `json:"rawBarPct"`
	ScoredBarPct   float64       `json:"scoredBarPct"`
	GapToFirst     int64         `json:"gapToFirst"`
	Player         SettledPlayer `json:"player"`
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
	PUUID           string                   `json:"puuid,omitempty"`
	Name            string                   `json:"name"`
	GameName        string                   `json:"gameName,omitempty"`
	ProfileIconID   int                      `json:"profileIconId,omitempty"`
	AvatarColor     string                   `json:"avatarColor"`
	TeamID          int                      `json:"teamId,omitempty"`
	Floor           int                      `json:"floor,omitempty"`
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
	ID               string                        `json:"id"`
	RoundNumber      int                           `json:"roundNumber"`
	GameID           string                        `json:"gameId,omitempty"`
	QueueName        string                        `json:"queueName"`
	Mode             Mode                          `json:"mode"`                 // style actually played (by head count)
	PickedMode       Mode                          `json:"pickedMode,omitempty"` // style the host had picked
	FormulaSummary   string                        `json:"formulaSummary,omitempty"`
	DurationSec      int                           `json:"durationSec"`
	CreatedAt        string                        `json:"createdAt"`
	PlayedAtMs       int64                         `json:"playedAtMs,omitempty"`
	SessionDate      string                        `json:"sessionDate,omitempty"`
	IsRemake         bool                          `json:"isRemake"`
	RemakeReason     string                        `json:"remakeReason,omitempty"`
	ScaleMaxPct      float64                       `json:"scaleMaxPct"`
	TotalRawDamage   int64                         `json:"totalRawDamage"`
	TotalScored      int64                         `json:"totalScored"`
	WinnerLabels     []string                      `json:"winnerLabels"`
	Groups           []SettledGroup                `json:"groups"`
	SoloRanking      []SettledSoloPlayer           `json:"soloRanking,omitempty"`
	OutsidePlayers   []SettledPlayer               `json:"outsidePlayers,omitempty"`
	HookResults      []SettledHook                 `json:"hookResults,omitempty"`
	ExcludedNames    []string                      `json:"excludedNames,omitempty"`
	ExcludedPlayers  []SettledPlayer               `json:"excludedPlayers,omitempty"`
	CrewSummary      string                        `json:"crewSummary,omitempty"`
	CrewSource       string                        `json:"crewSource,omitempty"`
	BannedAugments   []cloud.BannedAugmentHit      `json:"bannedAugments,omitempty"`
	RawInputs        map[string]ManualSettlePlayer `json:"rawInputs,omitempty"`
	ReportText       string                        `json:"reportText"`
	Ledger           []LedgerLine                  `json:"ledger,omitempty"`     // who owes whom for this game (recorded, not transferred)
	LedgerNote       string                        `json:"ledgerNote,omitempty"` // e.g. why the main pot was voided
	LedgerUnit       string                        `json:"ledgerUnit,omitempty"`
	FloorsKnown      bool                          `json:"floorsKnown,omitempty"`      // true when all counted players had captured ChampSelect 1F-5F floors
	GroupsCustomized bool                          `json:"groupsCustomized,omitempty"` // true when host manually picked/adjusted this round's teams
	// LayoutsBeforeExclude keeps, per excluded player, the groups the game had before that player was
	// excluded, so restoring them brings back the exact layout (e.g. a hand-swapped 212).
	LayoutsBeforeExclude map[string][]Group `json:"layoutsBeforeExclude,omitempty"`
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

// HookLeaderboardEntry summarizes tonight's cumulative head-to-head record for one side hook ("把挂" / "单局单挑").
type HookLeaderboardEntry struct {
	HookID      string `json:"hookId"`
	PlayerAID   string `json:"playerAId"`
	PlayerAName string `json:"playerAName"`
	PlayerBID   string `json:"playerBId"`
	PlayerBName string `json:"playerBName"`
	RatioLabel  string `json:"ratioLabel"`
	SingleRound bool   `json:"singleRound,omitempty"`
	Active      bool   `json:"active"`
	Rounds      int    `json:"rounds"`
	WinsA       int    `json:"winsA"`
	WinsB       int    `json:"winsB"`
	Draws       int    `json:"draws"`
	ScoreLabel  string `json:"scoreLabel"` // e.g. "2 : 1"
	LeaderText  string `json:"leaderText"` // e.g. "主播阿乐 领先 1 局"
	Note        string `json:"note,omitempty"`
}

// LeaderboardSummary aggregates KPIs and ranked rows for Tab 3 (总榜).
type LeaderboardSummary struct {
	ValidRounds     int                    `json:"validRounds"`
	RemakeRounds    int                    `json:"remakeRounds"`
	TopWinnerName   string                 `json:"topWinnerName,omitempty"`
	TopWinnerWins   int                    `json:"topWinnerWins"`
	TopWinnerRate   float64                `json:"topWinnerRate"`
	HighestSingle   *HighestDamageRecord   `json:"highestSingle,omitempty"`
	Entries         []LeaderboardEntry     `json:"entries"`
	HookEntries     []HookLeaderboardEntry `json:"hookEntries,omitempty"`
	LeaderboardText string                 `json:"leaderboardText"`
}

// StateSnapshot is returned by GET /api/damage/state to drive the 3-tab desktop UI.
type StateSnapshot struct {
	Rev             uint64               `json:"rev"`                 // monotonic state revision (drop older snapshots)
	Instance        string               `json:"instance"`            // process-run nonce (rev restarts after relaunch)
	AccountID       string               `json:"accountId,omitempty"` // active account directory key ("_manual" or sanitized puuid)
	ReadOnly        bool                 `json:"readOnly,omitempty"`  // true in offline_checkout read-only settlement view
	Mode            Mode                 `json:"mode"`                // the style the host picked
	EffectiveMode   Mode                 `json:"effectiveMode"`       // the style actually played with tonight's head count
	FloorOrdered    bool                 `json:"floorOrdered"`        // roster is in champ-select floor order (1F first)
	ModeFormula     string               `json:"modeFormula"`
	RosterSource    string               `json:"rosterSource"` // lcu, manual, demo
	IsDemo          bool                 `json:"isDemo"`
	DemoPreset      string               `json:"demoPreset,omitempty"`
	Placeholder     bool                 `json:"placeholder"` // untouched "1号玩家..5号玩家" waiting slots (not real players yet)
	GroupsLocked    bool                 `json:"groupsLocked"`
	CurrentStep     int                  `json:"currentStep"` // 1..4 breadcrumb
	Players         []Player             `json:"players"`
	Groups          []Group              `json:"groups"`
	Hooks           []SideHook           `json:"hooks"`
	ActiveVote      *FactorVote          `json:"activeVote,omitempty"`
	ActiveRoundID   string               `json:"activeRoundId,omitempty"`
	ActiveRound     *RoundResult         `json:"activeRound,omitempty"`
	History         []RoundResult        `json:"history"`
	Leaderboard     LeaderboardSummary   `json:"leaderboard"`
	OvernightLedger *OvernightLedgerInfo `json:"overnightLedger,omitempty"`
	TableSwitch     *TableSwitchInfo     `json:"tableSwitch,omitempty"`
	LedgerRule      LedgerRule           `json:"ledgerRule"`
	NightLedger     NightLedger          `json:"nightLedger"`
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
	Mode        Mode                 `json:"mode,omitempty"`
	Players     []ManualSettlePlayer `json:"players,omitempty"`
}

type persistedSession struct {
	Mode                    Mode                      `json:"mode"`
	RosterSource            string                    `json:"rosterSource"`
	GroupsLocked            bool                      `json:"groupsLocked"`
	Players                 []Player                  `json:"players"`
	Groups                  []Group                   `json:"groups"`
	Hooks                   []SideHook                `json:"hooks,omitempty"`
	FactorMemory            map[string]Factor         `json:"factorMemory,omitempty"`
	AliasMemory             map[string]string         `json:"aliasMemory,omitempty"`
	ExcludedMemory          map[string]bool           `json:"excludedMemory,omitempty"`
	KnownCrew               map[string]KnownCrewEntry `json:"knownCrew,omitempty"`
	History                 []RoundResult             `json:"history"`
	LobbySig                string                    `json:"lobbySig,omitempty"`
	SessionDate             string                    `json:"sessionDate,omitempty"`
	LastRoundAt             string                    `json:"lastRoundAt,omitempty"`
	OvernightDismissedDate  string                    `json:"overnightDismissedDate,omitempty"`
	TableSwitchDismissedSig string                    `json:"tableSwitchDismissedSig,omitempty"`
	LedgerRule              *LedgerRule               `json:"ledgerRule,omitempty"`
}

type realSessionStash struct {
	mode                    Mode
	rosterSource            string
	groupsLocked            bool
	players                 []Player
	groups                  []Group
	hooks                   []SideHook
	history                 []RoundResult
	nightEmptied            bool
	activeRoundID           string
	factorMemory            map[string]Factor
	aliasMemory             map[string]string
	excludedMemory          map[string]bool
	knownCrew               map[string]KnownCrewEntry
	sessionDate             string
	lastRoundAt             string
	overnightDismissedDate  string
	tableSwitchDismissedSig string
	ledgerRule              LedgerRule
}

// Engine owns authoritative damage-match state (roster, factors, votes, groups, hooks, settlement, tonight's leaderboard).
type Engine struct {
	mu                      sync.RWMutex
	storagePath             string
	remarksPath             string
	accountID               string
	readOnly                bool
	sharedRemarksLoaded     bool
	remarksDirty            bool
	mode                    Mode
	rosterSource            string
	isDemo                  bool
	demoPreset              string
	groupsLocked            bool
	groupsSwapped           bool
	players                 []Player
	groups                  []Group
	hooks                   []SideHook
	activeVote              *FactorVote
	history                 []RoundResult
	nightEmptied            bool // tonight's last game was deleted by hand (a night that was archived does not count)
	activeRoundID           string
	factorMemory            map[string]Factor         // keyed by normalized identity (puuid / sid / gameName / name)
	aliasMemory             map[string]string         // preserves streamer custom nicknames across LCU syncs
	excludedMemory          map[string]bool           // preserves "路人不算" flags across LCU syncs
	knownCrew               map[string]KnownCrewEntry // persistent local acquaintance book (multiplayer lobby / manual confirm / restored)
	realStash               *realSessionStash         // preserves real tonight's session while previewing demo presets
	lobbySig                string                    // who was in the client lobby the last time it was read (join / leave / team swap changes it)
	lcuRosterUnconfirmed    bool                      // true when an LCU roster was loaded from disk and not yet freshly confirmed by live LCU
	sessionDate             string                    // local YYYY-MM-DD when history was last recorded
	lastRoundAt             string                    // HH:MM of last recorded round
	overnightDismissedDate  string                    // YYYY-MM-DD when user chose "继续沿用"
	tableSwitchDismissedSig string                    // signature dismissed by "继续算同一桌"
	ledgerRule              LedgerRule                // how settled games turn into recorded payments
	nowFn                   func() time.Time
	rng                     *rand.Rand
	seq                     uint64

	// rev increases on every state change so UIs can drop stale poll responses, and
	// changeCh (buffered 1) wakes listeners (HUD / local UI push / cloud setup sync).
	rev      uint64
	instance string
	changeCh chan struct{}
}

// bumpLocked marks the authoritative state as changed. Caller must hold e.mu.
func (e *Engine) bumpLocked() {
	e.rev++
	if e.changeCh == nil {
		return
	}
	select {
	case e.changeCh <- struct{}{}:
	default:
	}
}

// Changes returns a channel that receives a (coalesced) signal after every state change.
func (e *Engine) Changes() <-chan struct{} {
	return e.changeCh
}

// Rev returns the current state revision (monotonic within one process run).
func (e *Engine) Rev() uint64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.rev
}

// Instance identifies this process run; together with Rev it lets UIs drop stale snapshots.
func (e *Engine) Instance() string {
	return e.instance
}

func (e *Engine) nextIDLocked(prefix string) string {
	e.seq++
	return fmt.Sprintf("%s_%d_%d", prefix, time.Now().UnixNano(), e.seq)
}

// IsLCURosterUnconfirmed reports whether the current LCU roster came from disk on startup
// and has not yet been confirmed by a live LCU lobby read in this process run.
func (e *Engine) IsLCURosterUnconfirmed() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.rosterSource == "lcu" && e.lcuRosterUnconfirmed
}

// Mode returns the currently active match mode (2+2+1, 2+2, solo, custom10).
func (e *Engine) Mode() Mode {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.mode
}

// EngineOptions configures a damage-match rules engine with optional account-isolated session
// storage and a machine-local shared remarks file (remarks.json).
type EngineOptions struct {
	AccountID       string
	StoragePath     string
	RemarksPath     string
	LCUEmptyDefault bool
}

// NewEngine creates a damage-match rules engine with optional JSON persistence.
func NewEngine(storagePath string) *Engine {
	return NewEngineWithOptions(EngineOptions{
		StoragePath: storagePath,
	})
}

// NewEngineWithOptions creates a damage-match rules engine with explicit account and shared-remarks paths.
func NewEngineWithOptions(opts EngineOptions) *Engine {
	e := &Engine{
		storagePath:    opts.StoragePath,
		remarksPath:    opts.RemarksPath,
		accountID:      strings.TrimSpace(opts.AccountID),
		mode:           Mode221,
		rosterSource:   "manual",
		factorMemory:   make(map[string]Factor),
		aliasMemory:    make(map[string]string),
		excludedMemory: make(map[string]bool),
		knownCrew:      make(map[string]KnownCrewEntry),
		rng:            rand.New(rand.NewSource(time.Now().UnixNano())),
		instance:       fmt.Sprintf("%x", time.Now().UnixNano()),
		changeCh:       make(chan struct{}, 1),
		rev:            1,
		ledgerRule:     DefaultLedgerRule(),
	}
	if opts.LCUEmptyDefault {
		e.rosterSource = "lcu"
	}
	e.loadSharedRemarksLocked()
	if opts.StoragePath != "" {
		e.loadFromDisk()
	}
	if len(e.players) == 0 && e.rosterSource != "lcu" {
		e.seedDefaultWaitingRosterLocked()
	}
	return e
}

// SwitchAccountStorage atomically switches this engine in-place to a different account's storage
// directory while preserving the shared machine-local remarks.json and keeping the SSE change
// channel and monotonic Rev intact.
func (e *Engine) SwitchAccountStorage(accountID, storagePath, remarksPath string, lcuEmptyDefault bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Preserve an active demo showcase (e.g. CLI --demo while LOL client connects in background):
	// load the new real account's storage cleanly into realStash so clicking "退出示例" restores it.
	wasDemo := e.isDemo
	var demoMode Mode
	var demoPreset, demoRosterSource, demoActiveRoundID string
	var demoGroupsLocked bool
	var demoPlayers []Player
	var demoGroups []Group
	var demoHooks []SideHook
	var demoHistory []RoundResult
	var demoActiveVote *FactorVote
	var demoLedgerRule LedgerRule
	if wasDemo {
		demoMode = e.mode
		demoPreset = e.demoPreset
		demoRosterSource = e.rosterSource
		demoGroupsLocked = e.groupsLocked
		demoPlayers = append([]Player(nil), e.players...)
		demoGroups = cloneGroupsSlice(e.groups)
		demoHooks = append([]SideHook(nil), e.hooks...)
		demoHistory = append([]RoundResult(nil), e.history...)
		demoActiveRoundID = e.activeRoundID
		demoActiveVote = e.activeVote
		demoLedgerRule = e.ledgerRule
	}

	e.accountID = strings.TrimSpace(accountID)
	e.storagePath = storagePath
	if remarksPath != "" {
		e.remarksPath = remarksPath
	}
	e.readOnly = false
	e.isDemo = false
	e.demoPreset = ""
	e.realStash = nil
	e.activeVote = nil
	e.mode = Mode221
	if lcuEmptyDefault {
		e.rosterSource = "lcu"
	} else {
		e.rosterSource = "manual"
	}
	e.groupsLocked = false
	e.players = nil
	e.groups = nil
	e.hooks = nil
	e.history = nil
	e.nightEmptied = false
	e.activeRoundID = ""
	e.factorMemory = make(map[string]Factor)
	e.aliasMemory = make(map[string]string)
	e.excludedMemory = make(map[string]bool)
	e.knownCrew = make(map[string]KnownCrewEntry)
	e.lobbySig = ""
	e.lcuRosterUnconfirmed = false
	e.sessionDate = ""
	e.lastRoundAt = ""
	e.overnightDismissedDate = ""
	e.tableSwitchDismissedSig = ""
	e.ledgerRule = DefaultLedgerRule()
	e.sharedRemarksLoaded = false
	e.remarksDirty = false

	e.loadSharedRemarksLocked()
	if e.storagePath != "" {
		e.loadFromDisk()
	}
	if len(e.players) == 0 && e.rosterSource != "lcu" {
		e.seedDefaultWaitingRosterLocked()
	}
	if wasDemo {
		e.stashRealSessionLocked()
		e.isDemo = true
		e.demoPreset = demoPreset
		e.mode = demoMode
		e.rosterSource = demoRosterSource
		e.groupsLocked = demoGroupsLocked
		e.players = demoPlayers
		e.groups = demoGroups
		e.hooks = demoHooks
		e.history = demoHistory
		e.activeRoundID = demoActiveRoundID
		e.activeVote = demoActiveVote
		e.ledgerRule = demoLedgerRule
	}
	e.bumpLocked()
}

// SetReadOnly toggles read-only offline-checkout mode (UI & API guard).
func (e *Engine) SetReadOnly(ro bool) {
	e.mu.Lock()
	if e.readOnly != ro {
		e.readOnly = ro
		e.bumpLocked()
	}
	e.mu.Unlock()
}

// IsReadOnly reports whether the engine is currently in read-only offline-checkout mode.
func (e *Engine) IsReadOnly() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.readOnly
}

// AccountID returns the active account directory identifier ("_manual" or sanitized puuid).
func (e *Engine) AccountID() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.accountID
}

// StoragePath returns the currently loaded session storage file path.
func (e *Engine) StoragePath() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.storagePath
}

func (e *Engine) loadSharedRemarksLocked() {
	if strings.TrimSpace(e.remarksPath) == "" {
		return
	}
	aliases, exists, err := ReadSharedRemarksFile(e.remarksPath)
	if err != nil {
		return
	}
	e.sharedRemarksLoaded = exists
	for k, v := range aliases {
		e.aliasMemory[k] = v
	}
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

func clampHookRatio(r int) int {
	if r <= 0 {
		return DefaultHookRatio
	}
	if r < MinHookRatio {
		return MinHookRatio
	}
	if r > MaxHookRatio {
		return MaxHookRatio
	}
	return r
}

// FormatRatioNum formats integer hundredths cleanly (e.g. 100 -> "1", 150 -> "1.5", 125 -> "1.25").
func FormatRatioNum(hundredths int) string {
	r := clampHookRatio(hundredths)
	if r%100 == 0 {
		return fmt.Sprintf("%d", r/100)
	}
	if r%10 == 0 {
		return fmt.Sprintf("%.1f", float64(r)/100.0)
	}
	return fmt.Sprintf("%.2f", float64(r)/100.0)
}

// FormatHookRatio formats a hook's "几比几" label (e.g. "1 : 1.5").
func FormatHookRatio(ratioA, ratioB int) string {
	return FormatRatioNum(ratioA) + " : " + FormatRatioNum(ratioB)
}

// BuildHookRuleSummary produces a crystal-clear Chinese rule explanation for a hook's "几比几" ratio.
func BuildHookRuleSummary(nameA, nameB string, ratioA, ratioB int, usePersonal bool) string {
	rA := clampHookRatio(ratioA)
	rB := clampHookRatio(ratioB)
	sA := FormatRatioNum(rA)
	sB := FormatRatioNum(rB)
	baseLabel := "原始伤害"
	if usePersonal {
		baseLabel = "个人计分(原始×个人系数)"
	}
	if rA == rB {
		return fmt.Sprintf("1 : 1 平手直比 · 按%s高者胜", baseLabel)
	}
	if rB > rA {
		mult := float64(rB) / float64(rA)
		return fmt.Sprintf("%s(%s×%s) vs %s(%s×%s) · 等价于 %s 需超过 %s 的 %.2f 倍才胜",
			nameA, baseLabel, sA, nameB, baseLabel, sB, nameA, nameB, mult)
	}
	mult := float64(rA) / float64(rB)
	return fmt.Sprintf("%s(%s×%s) vs %s(%s×%s) · 等价于 %s 需超过 %s 的 %.2f 倍才胜",
		nameA, baseLabel, sA, nameB, baseLabel, sB, nameB, nameA, mult)
}

// ComputeHookScore calculates rounded display score for one side of a SideHook.
func ComputeHookScore(rawDamage int, personal Factor, ratio int, usePersonal bool) int64 {
	if rawDamage <= 0 {
		return 0
	}
	r := clampHookRatio(ratio)
	if !usePersonal {
		return (int64(rawDamage)*int64(r) + 50) / 100
	}
	f := clampFactor(personal)
	return (int64(rawDamage)*int64(f)*int64(r) + 5000) / 10000
}

// CompareHookScores compares two sides using exact unrounded integer cross-products (no rounding bias).
func CompareHookScores(rawA int, factorA Factor, ratioA int, rawB int, factorB Factor, ratioB int, usePersonal bool) int {
	if rawA < 0 {
		rawA = 0
	}
	if rawB < 0 {
		rawB = 0
	}
	rA := int64(clampHookRatio(ratioA))
	rB := int64(clampHookRatio(ratioB))
	var exactA, exactB int64
	if !usePersonal {
		exactA = int64(rawA) * rA
		exactB = int64(rawB) * rB
	} else {
		exactA = int64(rawA) * int64(clampFactor(factorA)) * rA
		exactB = int64(rawB) * int64(clampFactor(factorB)) * rB
	}
	if exactA > exactB {
		return 1
	}
	if exactB > exactA {
		return -1
	}
	return 0
}

func normName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.Index(s, "#"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func extractTagLine(raw string) string {
	s := strings.TrimSpace(raw)
	idx := strings.Index(s, "#")
	if idx <= 0 || idx+1 >= len(s) {
		return ""
	}
	return strings.TrimSpace(s[idx+1:])
}

func puuidConflicts(a, b string) bool {
	ca := lcu.CleanPUUID(a)
	cb := lcu.CleanPUUID(b)
	return ca != "" && cb != "" && ca != cb
}

func tagLineConflicts(rawName, otherTag string) bool {
	t1 := extractTagLine(rawName)
	t2 := strings.TrimSpace(otherTag)
	return t1 != "" && t2 != "" && !strings.EqualFold(t1, t2)
}

func fullGameTagKey(baseName, tagLine string) string {
	nk := normName(baseName)
	tl := strings.TrimSpace(tagLine)
	if tl == "" {
		tl = extractTagLine(baseName)
	}
	if nk == "" || tl == "" {
		return ""
	}
	return "gtag:" + nk + "#" + strings.ToLower(tl)
}

func playerStrongFactorKeys(p Player) []string {
	keys := make([]string, 0, 4)
	if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
		keys = append(keys, "puuid:"+pu)
	}
	if p.SummonerID > 0 {
		keys = append(keys, fmt.Sprintf("sid:%d", p.SummonerID))
	}
	base := p.GameName
	if base == "" {
		base = p.Name
	}
	if gtk := fullGameTagKey(base, p.TagLine); gtk != "" {
		keys = append(keys, gtk)
	}
	return keys
}

func playerWeakFactorKeys(p Player) []string {
	keys := make([]string, 0, 2)
	if p.GameName != "" {
		if nk := normName(p.GameName); nk != "" {
			keys = append(keys, "gname:"+nk)
		}
	}
	if nk := normName(p.Name); nk != "" {
		keys = append(keys, "name:"+nk)
	}
	return keys
}

func playerStrongAliasKeys(p Player) []string {
	keys := make([]string, 0, 4)
	if pu := lcu.CleanPUUID(p.PUUID); pu != "" {
		keys = append(keys, "puuid:"+pu)
	}
	if p.SummonerID > 0 {
		keys = append(keys, fmt.Sprintf("sid:%d", p.SummonerID))
	}
	if gtk := fullGameTagKey(p.GameName, p.TagLine); gtk != "" {
		keys = append(keys, gtk)
	}
	if p.ID != "" {
		keys = append(keys, "id:"+p.ID)
	}
	return keys
}

func playerWeakAliasKeys(p Player) []string {
	keys := make([]string, 0, 1)
	if p.GameName != "" {
		if nk := normName(p.GameName); nk != "" {
			keys = append(keys, "gname:"+nk)
		}
	}
	return keys
}

// hasConflictingPUUIDForNameLocked reports whether any known player/acquaintance/history record
// with normalized gameName/name == nk belongs to a DIFFERENT non-empty PUUID than cp.
// Prevents a duplicate-name stranger (e.g. 眼泪成诗#96365) from inheriting memory written for 眼泪成诗#45213.
func (e *Engine) hasConflictingPUUIDForNameLocked(cp, nk string) bool {
	cp = lcu.CleanPUUID(cp)
	if cp == "" || nk == "" {
		return false
	}
	if entry, ok := e.knownCrew["gname:"+nk]; ok {
		if epu := lcu.CleanPUUID(entry.PUUID); epu != "" && epu != cp {
			return true
		}
	}
	for _, entry := range e.knownCrew {
		if epu := lcu.CleanPUUID(entry.PUUID); epu != "" && epu != cp && normName(entry.Name) == nk {
			return true
		}
	}
	for _, pl := range e.players {
		if ppu := lcu.CleanPUUID(pl.PUUID); ppu != "" && ppu != cp {
			if (pl.GameName != "" && normName(pl.GameName) == nk) || normName(pl.Name) == nk {
				return true
			}
		}
	}
	for _, r := range e.history {
		for _, sp := range roundPlayersOf(r) {
			if spu := lcu.CleanPUUID(sp.PUUID); spu != "" && spu != cp {
				if (sp.GameName != "" && normName(sp.GameName) == nk) || normName(sp.Name) == nk {
					return true
				}
			}
		}
		for _, sp := range r.ExcludedPlayers {
			if spu := lcu.CleanPUUID(sp.PUUID); spu != "" && spu != cp {
				if (sp.GameName != "" && normName(sp.GameName) == nk) || normName(sp.Name) == nk {
					return true
				}
			}
		}
	}
	return false
}

// hasConflictingTagLineForNameLocked reports whether any known player or gtag memory entry
// with normalized gameName/name == nk belongs to a DIFFERENT non-empty TagLine than tagLine.
// Prevents a PUUID-less duplicate-name stranger (e.g. LiveClient 眼泪成诗#96365) from matching
// bare-name memory (gname:眼泪成诗) written for 眼泪成诗#45213.
func (e *Engine) hasConflictingTagLineForNameLocked(tagLine, nk string) bool {
	tl := strings.ToLower(strings.TrimSpace(tagLine))
	if tl == "" || nk == "" {
		return false
	}
	wantKey := "gtag:" + nk + "#" + tl
	prefix := "gtag:" + nk + "#"
	for _, pl := range e.players {
		if (pl.GameName != "" && normName(pl.GameName) == nk) || normName(pl.Name) == nk {
			if plTag := strings.ToLower(strings.TrimSpace(pl.TagLine)); plTag != "" && plTag != tl {
				return true
			}
		}
	}
	for k := range e.aliasMemory {
		if strings.HasPrefix(k, prefix) && k != wantKey {
			return true
		}
	}
	for k := range e.factorMemory {
		if strings.HasPrefix(k, prefix) && k != wantKey {
			return true
		}
	}
	for k := range e.excludedMemory {
		if strings.HasPrefix(k, prefix) && k != wantKey {
			return true
		}
	}
	for _, entry := range e.knownCrew {
		if normName(entry.Name) == nk {
			if eTag := strings.ToLower(extractTagLine(entry.Name)); eTag != "" && eTag != tl {
				return true
			}
		}
	}
	return false
}

func (e *Engine) rememberFactorLocked(p Player) {
	f := clampFactor(p.Factor)
	for _, k := range playerStrongFactorKeys(p) {
		e.factorMemory[k] = f
	}
	// Only write bare name keys for PUUID-less (manual) players so PUUID accounts never cross-contaminate duplicate names.
	if lcu.CleanPUUID(p.PUUID) == "" {
		for _, k := range playerWeakFactorKeys(p) {
			e.factorMemory[k] = f
		}
	}
}

func (e *Engine) recallFactorLocked(p Player) Factor {
	for _, k := range playerStrongFactorKeys(p) {
		if f, ok := e.factorMemory[k]; ok {
			return clampFactor(f)
		}
	}
	cp := lcu.CleanPUUID(p.PUUID)
	ptl := strings.TrimSpace(p.TagLine)
	if ptl == "" {
		ptl = extractTagLine(p.GameName)
	}
	for _, k := range playerWeakFactorKeys(p) {
		nk := strings.TrimPrefix(strings.TrimPrefix(k, "gname:"), "name:")
		if (cp != "" && e.hasConflictingPUUIDForNameLocked(cp, nk)) ||
			(ptl != "" && e.hasConflictingTagLineForNameLocked(ptl, nk)) {
			continue
		}
		if f, ok := e.factorMemory[k]; ok {
			return clampFactor(f)
		}
	}
	return DefaultFactor
}

func (e *Engine) rememberAliasLocked(p Player) {
	custom := strings.TrimSpace(p.CustomName)
	cp := lcu.CleanPUUID(p.PUUID)
	for _, k := range playerStrongAliasKeys(p) {
		if custom != "" {
			e.aliasMemory[k] = custom
		} else {
			delete(e.aliasMemory, k)
		}
		if !e.isDemo && IsSharedAliasKey(k) {
			e.remarksDirty = true
		}
	}
	if cp == "" {
		for _, k := range playerWeakAliasKeys(p) {
			if custom != "" {
				e.aliasMemory[k] = custom
			} else {
				delete(e.aliasMemory, k)
			}
		}
	} else if custom == "" {
		// Clean up legacy bare gname entry if it is not owned by a conflicting PUUID
		for _, k := range playerWeakAliasKeys(p) {
			nk := strings.TrimPrefix(k, "gname:")
			if !e.hasConflictingPUUIDForNameLocked(cp, nk) {
				delete(e.aliasMemory, k)
			}
		}
	}
}

func (e *Engine) recallAliasLocked(p Player) string {
	for _, k := range playerStrongAliasKeys(p) {
		if alias, ok := e.aliasMemory[k]; ok && strings.TrimSpace(alias) != "" {
			return strings.TrimSpace(alias)
		}
	}
	cp := lcu.CleanPUUID(p.PUUID)
	ptl := strings.TrimSpace(p.TagLine)
	if ptl == "" {
		ptl = extractTagLine(p.GameName)
	}
	for _, k := range playerWeakAliasKeys(p) {
		nk := strings.TrimPrefix(k, "gname:")
		if (cp != "" && e.hasConflictingPUUIDForNameLocked(cp, nk)) ||
			(ptl != "" && e.hasConflictingTagLineForNameLocked(ptl, nk)) {
			continue
		}
		if alias, ok := e.aliasMemory[k]; ok && strings.TrimSpace(alias) != "" {
			return strings.TrimSpace(alias)
		}
	}
	return ""
}

func (e *Engine) rememberExcludedLocked(p Player) {
	cp := lcu.CleanPUUID(p.PUUID)
	for _, k := range playerStrongAliasKeys(p) {
		if p.Excluded {
			e.excludedMemory[k] = true
		} else {
			delete(e.excludedMemory, k)
		}
	}
	if cp == "" {
		for _, k := range playerWeakAliasKeys(p) {
			if p.Excluded {
				e.excludedMemory[k] = true
			} else {
				delete(e.excludedMemory, k)
			}
		}
	} else if !p.Excluded {
		for _, k := range playerWeakAliasKeys(p) {
			nk := strings.TrimPrefix(k, "gname:")
			if !e.hasConflictingPUUIDForNameLocked(cp, nk) {
				delete(e.excludedMemory, k)
			}
		}
	}
}

func (e *Engine) recallExcludedLocked(p Player) bool {
	for _, k := range playerStrongAliasKeys(p) {
		if ex, ok := e.excludedMemory[k]; ok && ex {
			return true
		}
	}
	cp := lcu.CleanPUUID(p.PUUID)
	ptl := strings.TrimSpace(p.TagLine)
	if ptl == "" {
		ptl = extractTagLine(p.GameName)
	}
	for _, k := range playerWeakAliasKeys(p) {
		nk := strings.TrimPrefix(k, "gname:")
		if (cp != "" && e.hasConflictingPUUIDForNameLocked(cp, nk)) ||
			(ptl != "" && e.hasConflictingTagLineForNameLocked(ptl, nk)) {
			continue
		}
		if ex, ok := e.excludedMemory[k]; ok && ex {
			return true
		}
	}
	return false
}

func (e *Engine) activePlayersLocked() []Player {
	out := make([]Player, 0, len(e.players))
	for _, p := range e.players {
		if !p.Excluded {
			out = append(out, p)
		}
	}
	return out
}

func (e *Engine) modeFormulaLocked() string {
	activeCount := len(e.activePlayersLocked())
	excludedCount := len(e.players) - activeCount
	exNote := ""
	if excludedCount > 0 {
		exNote = fmt.Sprintf("（已排除 %d 位路人不计入）", excludedCount)
	}
	switch effectiveMode(e.mode, activeCount) {
	case ModeSolo:
		return formatSoloFormula(e.mode, activeCount, excludedCount, e.ledgerRule)
	case Mode22:
		if activeCount > 4 {
			return fmt.Sprintf("2+2 对决 · A组(2人求和) vs B组(2人求和) 1:1 计分直比 · 低的组向高的组记分 · 第 5 人起放场外把挂位（不计主局，可单独把挂）%s", exNote)
		}
		return fmt.Sprintf("2+2 对决 · A组(2人求和) vs B组(2人求和) 1:1 计分直比 · 低的组向高的组记分 · 个人计分 = 原始伤害 × 个人系数%s", exNote)
	case ModeCustom10:
		return fmt.Sprintf("十人自定义 · 蓝队求和 vs 红队求和 · 个人计分 = 原始伤害 × 个人系数，按两队计分总和决胜%s", exNote)
	default: // Mode221
		return fmt.Sprintf("212 · A组(1-2楼求和) vs B组(3楼单人×2) vs C组(4-5楼求和) · 最低组向最高组记分、中间组持平 · 个人计分 = 原始伤害 × 个人系数%s", exNote)
	}
}

func (e *Engine) seedDefaultWaitingRosterLocked() {
	names := []string{"1号玩家", "2号玩家", "3号玩家", "4号玩家", "5号玩家"}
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
	if ps.Mode == Mode221 || ps.Mode == Mode22 || ps.Mode == ModeSolo || ps.Mode == ModeCustom10 {
		e.mode = ps.Mode
	}
	if ps.RosterSource != "" {
		e.rosterSource = ps.RosterSource
	}
	e.lobbySig = ps.LobbySig
	e.groupsLocked = ps.GroupsLocked
	e.sessionDate = strings.TrimSpace(ps.SessionDate)
	e.lastRoundAt = strings.TrimSpace(ps.LastRoundAt)
	e.overnightDismissedDate = strings.TrimSpace(ps.OvernightDismissedDate)
	e.tableSwitchDismissedSig = strings.TrimSpace(ps.TableSwitchDismissedSig)
	if ps.LedgerRule != nil {
		e.ledgerRule = normalizeLedgerRule(*ps.LedgerRule)
	}
	for k, v := range ps.FactorMemory {
		if v >= MinFactor && v <= MaxFactor {
			e.factorMemory[k] = clampFactor(v)
		}
	}
	seededSharedFromSession := false
	for k, v := range ps.AliasMemory {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if e.remarksPath != "" && IsSharedAliasKey(k) {
			// Once shared remarks.json exists, it is authoritative for real accounts so deleted
			// remarks never resurrect from an older account's session file.
			if e.sharedRemarksLoaded {
				continue
			}
			if _, exists := e.aliasMemory[k]; !exists {
				e.aliasMemory[k] = trimmed
				seededSharedFromSession = true
			}
			continue
		}
		e.aliasMemory[k] = trimmed
	}
	for k, v := range ps.ExcludedMemory {
		if v {
			e.excludedMemory[k] = true
		}
	}
	for k, v := range ps.KnownCrew {
		e.knownCrew[k] = v
	}
	if len(ps.Players) > 0 {
		e.players = ps.Players
		for i := range e.players {
			e.players[i].Factor = clampFactor(e.players[i].Factor)
			if e.players[i].AvatarColor == "" {
				e.players[i].AvatarColor = avatarPalette[i%len(avatarPalette)]
			}
			e.rememberFactorLocked(e.players[i])
			if e.remarksPath != "" && e.sharedRemarksLoaded && (lcu.CleanPUUID(e.players[i].PUUID) != "" || e.players[i].SummonerID > 0) {
				if alias := e.recallAliasLocked(e.players[i]); alias != "" {
					e.players[i].CustomName = alias
					e.players[i].Name = alias
				} else if e.players[i].GameName != "" {
					e.players[i].CustomName = ""
					e.players[i].Name = e.players[i].GameName
				}
			} else if e.players[i].CustomName != "" {
				e.rememberAliasLocked(e.players[i])
			}
			if e.players[i].Excluded {
				e.rememberExcludedLocked(e.players[i])
			}
		}
		if e.rosterSource == "lcu" {
			e.lcuRosterUnconfirmed = true
		}
	}
	if seededSharedFromSession && e.remarksPath != "" {
		if WriteSharedRemarksFile(e.remarksPath, e.aliasMemory) == nil {
			e.sharedRemarksLoaded = true
		}
	}
	if len(ps.Hooks) > 0 {
		e.hooks = make([]SideHook, 0, len(ps.Hooks))
		for _, h := range ps.Hooks {
			h.RatioA = clampHookRatio(h.RatioA)
			h.RatioB = clampHookRatio(h.RatioB)
			e.hooks = append(e.hooks, h)
		}
	}
	if len(ps.Groups) > 0 && e.groupsValidForLocked(ps.Groups) {
		e.groups = ps.Groups
	} else if len(e.players) > 0 {
		e.groupsLocked = false
		e.buildDefaultGroupsLocked(false)
	}
	if len(ps.History) > 0 {
		e.history = ps.History
		e.activeRoundID = e.history[len(e.history)-1].ID
		if e.sessionDate == "" {
			// Legacy session file without explicit sessionDate: infer from last round or file ModTime
			for i := len(e.history) - 1; i >= 0; i-- {
				if sd := strings.TrimSpace(e.history[i].SessionDate); sd != "" {
					e.sessionDate = sd
					break
				}
			}
			if e.sessionDate == "" {
				if info, sErr := os.Stat(e.storagePath); sErr == nil {
					e.sessionDate = gameNightDate(info.ModTime())
				}
			}
		}
		if e.lastRoundAt == "" {
			e.lastRoundAt = e.history[len(e.history)-1].CreatedAt
		}
		// Sessions saved by older versions: complete who is who, sync authoritative shared remarks,
		// backfill floor provenance, then record their payments.
		e.backfillSettledIdentityLocked()
		for i := range e.history {
			if !e.history[i].FloorsKnown && !e.history[i].IsRemake && roundHasCompleteFloors(e.history[i]) {
				e.history[i].FloorsKnown = true
			}
		}
		e.syncHistoryRemarksLocked()
		e.refreshLedgerLocked()
	}
}

func isLikelyPUUID(id string) bool {
	s := lcu.CleanPUUID(id)
	if len(s) < 30 || !strings.Contains(s, "-") {
		return false
	}
	for _, pref := range []string{"slot_", "manual_", "lcu_", "ing_", "sid_"} {
		if strings.HasPrefix(s, pref) {
			return false
		}
	}
	return true
}

func (e *Engine) persistLocked() {
	e.bumpLocked()
	if e.isDemo {
		return
	}
	if e.remarksPath != "" && e.remarksDirty {
		if WriteSharedRemarksFile(e.remarksPath, e.aliasMemory) == nil {
			e.sharedRemarksLoaded = true
			e.remarksDirty = false
		}
	}
	if e.storagePath == "" {
		return
	}
	sessionAliases := e.aliasMemory
	if e.remarksPath != "" {
		sessionAliases = make(map[string]string)
		for k, v := range e.aliasMemory {
			if !IsSharedAliasKey(k) {
				sessionAliases[k] = v
			}
		}
	}
	ps := persistedSession{
		Mode:                    e.mode,
		RosterSource:            e.rosterSource,
		GroupsLocked:            e.groupsLocked,
		Players:                 e.players,
		Groups:                  e.groups,
		Hooks:                   e.hooks,
		FactorMemory:            e.factorMemory,
		AliasMemory:             sessionAliases,
		ExcludedMemory:          e.excludedMemory,
		KnownCrew:               e.knownCrew,
		History:                 e.history,
		LobbySig:                e.lobbySig,
		SessionDate:             e.sessionDate,
		LastRoundAt:             e.lastRoundAt,
		OvernightDismissedDate:  e.overnightDismissedDate,
		TableSwitchDismissedSig: e.tableSwitchDismissedSig,
	}
	rule := e.ledgerRule
	ps.LedgerRule = &rule
	raw, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return
	}
	_ = AtomicWriteFile(e.storagePath, raw, 0o600)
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

func cloneAliasMemory(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneExcludedMemory(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneSettledPlayer(sp SettledPlayer) SettledPlayer {
	cp := sp
	if len(sp.BannedAugments) > 0 {
		cp.BannedAugments = append([]cloud.BannedAugmentHit(nil), sp.BannedAugments...)
	} else {
		cp.BannedAugments = nil
	}
	return cp
}

func cloneRoundResult(r RoundResult) RoundResult {
	cp := r
	if len(r.WinnerLabels) > 0 {
		cp.WinnerLabels = append([]string(nil), r.WinnerLabels...)
	} else if r.WinnerLabels != nil {
		cp.WinnerLabels = []string{}
	}
	if len(r.Groups) > 0 {
		groups := make([]SettledGroup, len(r.Groups))
		for i, g := range r.Groups {
			gc := g
			if len(g.Players) > 0 {
				pls := make([]SettledPlayer, len(g.Players))
				for j, sp := range g.Players {
					pls[j] = cloneSettledPlayer(sp)
				}
				gc.Players = pls
			} else if g.Players != nil {
				gc.Players = []SettledPlayer{}
			}
			groups[i] = gc
		}
		cp.Groups = groups
	} else if r.Groups != nil {
		cp.Groups = []SettledGroup{}
	}
	if len(r.SoloRanking) > 0 {
		sr := make([]SettledSoloPlayer, len(r.SoloRanking))
		for i, item := range r.SoloRanking {
			ic := item
			ic.Player = cloneSettledPlayer(item.Player)
			sr[i] = ic
		}
		cp.SoloRanking = sr
	} else if r.SoloRanking != nil {
		cp.SoloRanking = []SettledSoloPlayer{}
	}
	if len(r.OutsidePlayers) > 0 {
		op := make([]SettledPlayer, len(r.OutsidePlayers))
		for i, sp := range r.OutsidePlayers {
			op[i] = cloneSettledPlayer(sp)
		}
		cp.OutsidePlayers = op
	} else if r.OutsidePlayers != nil {
		cp.OutsidePlayers = []SettledPlayer{}
	}
	if len(r.HookResults) > 0 {
		cp.HookResults = append([]SettledHook(nil), r.HookResults...)
	} else if r.HookResults != nil {
		cp.HookResults = []SettledHook{}
	}
	if len(r.ExcludedNames) > 0 {
		cp.ExcludedNames = append([]string(nil), r.ExcludedNames...)
	} else if r.ExcludedNames != nil {
		cp.ExcludedNames = []string{}
	}
	if len(r.ExcludedPlayers) > 0 {
		ep := make([]SettledPlayer, len(r.ExcludedPlayers))
		for i, sp := range r.ExcludedPlayers {
			ep[i] = cloneSettledPlayer(sp)
		}
		cp.ExcludedPlayers = ep
	} else if r.ExcludedPlayers != nil {
		cp.ExcludedPlayers = []SettledPlayer{}
	}
	if len(r.BannedAugments) > 0 {
		cp.BannedAugments = append([]cloud.BannedAugmentHit(nil), r.BannedAugments...)
	} else if r.BannedAugments != nil {
		cp.BannedAugments = []cloud.BannedAugmentHit{}
	}
	if r.RawInputs != nil {
		rawInputs := make(map[string]ManualSettlePlayer, len(r.RawInputs))
		for k, v := range r.RawInputs {
			rawInputs[k] = v
		}
		cp.RawInputs = rawInputs
	}
	if len(r.Ledger) > 0 {
		cp.Ledger = append([]LedgerLine(nil), r.Ledger...)
	} else if r.Ledger != nil {
		cp.Ledger = []LedgerLine{}
	}
	if r.LayoutsBeforeExclude != nil {
		layouts := make(map[string][]Group, len(r.LayoutsBeforeExclude))
		for k, v := range r.LayoutsBeforeExclude {
			layouts[k] = cloneGroupsSlice(v)
		}
		cp.LayoutsBeforeExclude = layouts
	}
	return cp
}

func cloneRoundResults(src []RoundResult) []RoundResult {
	if src == nil {
		return nil
	}
	out := make([]RoundResult, len(src))
	for i, r := range src {
		out[i] = cloneRoundResult(r)
	}
	return out
}

// stashRealSessionLocked snapshots the real tonight's session before entering demo mode
// so leaving demo mode NEVER wipes tonight's persisted history or approved factors.
func (e *Engine) stashRealSessionLocked() {
	if e.isDemo || e.realStash != nil {
		return
	}
	for _, p := range e.players {
		e.rememberFactorLocked(p)
		if p.CustomName != "" {
			e.rememberAliasLocked(p)
		}
		if p.Excluded {
			e.rememberExcludedLocked(p)
		}
	}
	e.realStash = &realSessionStash{
		mode:                    e.mode,
		rosterSource:            e.rosterSource,
		groupsLocked:            e.groupsLocked,
		players:                 append([]Player(nil), e.players...),
		groups:                  cloneGroupsSlice(e.groups),
		hooks:                   append([]SideHook(nil), e.hooks...),
		history:                 cloneRoundResults(e.history),
		nightEmptied:            e.nightEmptied,
		activeRoundID:           e.activeRoundID,
		factorMemory:            cloneFactorMemory(e.factorMemory),
		aliasMemory:             cloneAliasMemory(e.aliasMemory),
		excludedMemory:          cloneExcludedMemory(e.excludedMemory),
		knownCrew:               cloneKnownCrew(e.knownCrew),
		sessionDate:             e.sessionDate,
		lastRoundAt:             e.lastRoundAt,
		overnightDismissedDate:  e.overnightDismissedDate,
		tableSwitchDismissedSig: e.tableSwitchDismissedSig,
		ledgerRule:              e.ledgerRule,
	}
}

// exitDemoLocked leaves demo showcase mode and restores tonight's real history, factors, aliases, hooks, and roster.
// ExitDemo leaves demo data (if shown) and brings back tonight's real roster and history.
// It reports whether demo data was showing.
func (e *Engine) ExitDemo() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.isDemo {
		return false
	}
	e.exitDemoLocked()
	e.bumpLocked()
	return true
}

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
		e.hooks = append([]SideHook(nil), st.hooks...)
		e.history = cloneRoundResults(st.history)
		e.nightEmptied = st.nightEmptied
		e.activeRoundID = st.activeRoundID
		e.factorMemory = cloneFactorMemory(st.factorMemory)
		e.aliasMemory = cloneAliasMemory(st.aliasMemory)
		e.excludedMemory = cloneExcludedMemory(st.excludedMemory)
		e.knownCrew = cloneKnownCrew(st.knownCrew)
		e.sessionDate = st.sessionDate
		e.lastRoundAt = st.lastRoundAt
		e.overnightDismissedDate = st.overnightDismissedDate
		e.tableSwitchDismissedSig = st.tableSwitchDismissedSig
		e.ledgerRule = st.ledgerRule
		return
	}

	// Fallback if demo mode was loaded before any stash existed (e.g. direct flag startup)
	e.history = nil
	e.activeRoundID = ""
	e.factorMemory = make(map[string]Factor)
	e.aliasMemory = make(map[string]string)
	e.excludedMemory = make(map[string]bool)
	e.knownCrew = make(map[string]KnownCrewEntry)
	e.sessionDate = ""
	e.lastRoundAt = ""
	e.overnightDismissedDate = ""
	e.players = nil
	e.groups = nil
	e.hooks = nil
	if e.storagePath != "" {
		e.loadFromDisk()
	}
	if len(e.players) == 0 && e.rosterSource != "lcu" {
		e.seedDefaultWaitingRosterLocked()
	}
}

// SyncLobbyMembers updates the roster directly from an LCU `/lol-lobby/v2/lobby` snapshot,
// preserving all previously approved personal factors, custom streamer nicknames, excluded flags,
// and existing locked groups when members match.
func (e *Engine) SyncLobbyMembers(snap *lcu.LobbySnapshot) bool {
	if snap == nil || len(snap.Members) == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	// The client lobby is re-read every few seconds. Only a real change in it (someone joins,
	// leaves or swaps team) may take over the roster; otherwise what the host clicked stays.
	wasUnconfirmed := e.lcuRosterUnconfirmed
	e.lcuRosterUnconfirmed = false
	sig := lobbyMembershipSig(snap)
	sameLobby := e.lobbySig != "" && sig == e.lobbySig
	if e.isDemo {
		if sameLobby {
			return false // the host is looking at demo data on purpose
		}
		// Leaving demo showcase mode restores tonight's persisted real history & factors
		e.exitDemoLocked()
	}
	if e.rosterSource == "manual" && !e.isUntouchedDefaultSlotRosterLocked() {
		if sameLobby {
			return false // hand-edited after this lobby was read: keep the edit
		}
		if len(snap.Members) < 2 && len(e.activePlayersLocked()) >= 2 {
			// Host sitting alone in a lobby never wipes the names they typed in;
			// the roster follows the lobby again as soon as a friend joins.
			e.lobbySig = sig
			return false
		}
	}

	// Preserve existing factors, custom nicknames, and excluded flags in memory
	for _, p := range e.players {
		e.rememberFactorLocked(p)
		if p.CustomName != "" {
			e.rememberAliasLocked(p)
		}
		if p.Excluded {
			e.rememberExcludedLocked(p)
		}
	}

	// When a real multiplayer / custom lobby changes (!sameLobby), every member sitting in the lobby
	// is confirmed crew: automatically lift any historical excludedMemory ban and remember in knownCrew.
	if !sameLobby && (len(snap.Members) >= 2 || snap.IsCustom) {
		for _, m := range snap.Members {
			mName := strings.TrimSpace(m.GameName)
			if mName == "" {
				mName = strings.TrimSpace(m.DisplayName)
			}
			e.clearExcludedForMemberLocked(m.PUUID, m.SummonerID, mName)
			e.rememberKnownCrewLocked(m.PUUID, mName, "lobby")
		}
	}

	nextPlayers := make([]Player, 0, len(snap.Members))
	for i, m := range snap.Members {
		puuid := lcu.CleanPUUID(m.PUUID)
		id := puuid
		if id == "" && m.SummonerID > 0 {
			id = fmt.Sprintf("sid_%d", m.SummonerID)
		}
		rawGameName := strings.TrimSpace(m.DisplayName)
		if rawGameName == "" {
			rawGameName = fmt.Sprintf("%d号玩家", i+1)
		}
		if id == "" {
			id = fmt.Sprintf("lcu_%d_%s", i+1, normName(rawGameName))
		}
		p := Player{
			ID:            id,
			PUUID:         puuid,
			SummonerID:    m.SummonerID,
			Name:          rawGameName,
			GameName:      rawGameName,
			TagLine:       m.TagLine,
			ProfileIconID: m.ProfileIconID,
			IsHost:        m.IsLeader,
			TeamID:        m.TeamID,
			AvatarColor:   avatarPalette[i%len(avatarPalette)],
		}
		p.Factor = e.recallFactorLocked(p)
		if alias := e.recallAliasLocked(p); alias != "" {
			p.CustomName = alias
			p.Name = alias
		}
		p.Excluded = e.recallExcludedLocked(p)
		nextPlayers = append(nextPlayers, p)
	}

	// Ensure at least 2 active players if total >= 2 (never accidentally exclude everyone)
	activeCount := 0
	for _, p := range nextPlayers {
		if !p.Excluded {
			activeCount++
		}
	}
	if len(nextPlayers) >= 2 && activeCount < 2 {
		for i := range nextPlayers {
			nextPlayers[i].Excluded = false
		}
	}

	// Ensure host is assigned to an active player
	hasActiveHost := false
	for i := range nextPlayers {
		if nextPlayers[i].Excluded {
			nextPlayers[i].IsHost = false
		} else if nextPlayers[i].IsHost {
			hasActiveHost = true
		}
	}
	if !hasActiveHost {
		for i := range nextPlayers {
			if !nextPlayers[i].Excluded {
				nextPlayers[i].IsHost = true
				break
			}
		}
	}

	// Disambiguate duplicate display names in the same LCU lobby using #tagLine when not custom-aliased
	nameCounts := make(map[string]int, len(nextPlayers))
	for _, p := range nextPlayers {
		nameCounts[normName(p.Name)]++
	}
	for i := range nextPlayers {
		if nextPlayers[i].CustomName == "" && nameCounts[normName(nextPlayers[i].Name)] > 1 && nextPlayers[i].TagLine != "" && !strings.Contains(nextPlayers[i].Name, "#") {
			nextPlayers[i].Name = nextPlayers[i].Name + "#" + nextPlayers[i].TagLine
			nextPlayers[i].GameName = nextPlayers[i].Name
		}
	}

	keepFloorsForSameLobby(e.players, nextPlayers)

	// If the LCU lobby itself has not changed (sameLobby) and the host explicitly locked manual
	// team assignments on Tab 0 (e.g. clicking 蓝/红 in custom10), keep the host's manual TeamIDs
	// so periodic lobby polling never wipes manual team selection.
	if sameLobby && e.groupsLocked && samePlayerIDSet(e.players, nextPlayers) {
		prevTeam := make(map[string]int, len(e.players))
		for _, p := range e.players {
			if p.TeamID != 0 {
				prevTeam[p.ID] = p.TeamID
			}
		}
		for i := range nextPlayers {
			if tid, ok := prevTeam[nextPlayers[i].ID]; ok {
				nextPlayers[i].TeamID = tid
			}
		}
	}

	nextMode := e.mode
	if snap.IsCustom || len(nextPlayers) > 5 {
		nextMode = ModeCustom10
	} else if e.mode == ModeCustom10 {
		nextMode = Mode221
	}
	if e.rosterSource == "lcu" && nextMode == e.mode && sameRosterDetails(e.players, nextPlayers) && len(e.groups) > 0 && e.groupsValidLocked() {
		// Periodic re-read of an unchanged lobby: no disk write, no window refresh.
		e.lobbySig = sig
		if wasUnconfirmed {
			e.bumpLocked() // first live LCU confirmation of a disk-loaded lobby: allow cloud setup sync
		}
		return false
	}

	rosterChanged := !samePlayerIDSet(e.players, nextPlayers)
	isCustomTarget := snap.IsCustom || len(nextPlayers) > 5 || e.mode == ModeCustom10
	if isCustomTarget && !samePlayerTeamAssignments(e.players, nextPlayers) {
		rosterChanged = true
	}
	e.players = nextPlayers
	e.rosterSource = "lcu"
	e.lobbySig = sig

	if snap.IsCustom || len(nextPlayers) > 5 {
		if e.mode != ModeCustom10 {
			e.mode = ModeCustom10
			rosterChanged = true
		}
	} else if !snap.IsCustom && len(nextPlayers) <= 5 && e.mode == ModeCustom10 {
		e.mode = Mode221
		rosterChanged = true
	}

	if rosterChanged || len(e.groups) == 0 || !e.groupsValidLocked() {
		e.groupsLocked = false
		e.activeVote = nil
		e.buildDefaultGroupsLocked(false)
	}
	e.persistLocked()
	return rosterChanged
}

// lobbyMembershipSig identifies who is in the client lobby (and on which team), ignoring order.
func lobbyMembershipSig(snap *lcu.LobbySnapshot) string {
	parts := make([]string, 0, len(snap.Members)+1)
	for i, m := range snap.Members {
		id := lcu.CleanPUUID(m.PUUID)
		if id == "" && m.SummonerID > 0 {
			id = fmt.Sprintf("sid_%d", m.SummonerID)
		}
		if id == "" {
			id = fmt.Sprintf("n%d_%s", i, normName(m.DisplayName))
		}
		parts = append(parts, fmt.Sprintf("%s@%d", id, m.TeamID))
	}
	sort.Strings(parts)
	if snap.IsCustom {
		parts = append(parts, "custom")
	}
	return strings.Join(parts, "|")
}

// sameRosterDetails reports whether two rosters are identical in order and every visible field.
func sameRosterDetails(a, b []Player) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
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
	return e.groupsValidForLocked(e.groups)
}

func (e *Engine) groupsValidForLocked(groups []Group) bool {
	active := e.activePlayersLocked()
	if len(active) == 0 {
		return len(groups) == 0
	}
	if len(groups) == 0 {
		return false
	}
	exists := make(map[string]bool, len(active))
	for _, p := range active {
		exists[p.ID] = true
	}
	seen := make(map[string]bool, len(active))
	for _, g := range groups {
		for _, pid := range g.PlayerIDs {
			if !exists[pid] || seen[pid] {
				return false
			}
			seen[pid] = true
		}
	}
	return len(seen) == len(active)
}

func (e *Engine) buildDefaultGroupsLocked(shuffle bool) {
	e.groupsSwapped = false
	active := e.activePlayersLocked()
	pByID := make(map[string]Player, len(active))
	ids := make([]string, 0, len(active))
	for _, p := range active {
		pByID[p.ID] = p
		ids = append(ids, p.ID)
	}
	mode := effectiveMode(e.mode, len(ids))
	floorOrdered := false
	if shuffle && len(ids) > 1 && mode != ModeSolo {
		e.rng.Shuffle(len(ids), func(i, j int) {
			ids[i], ids[j] = ids[j], ids[i]
		})
	} else if completeFloors(active) {
		// Champ select fixed who sits where: groups follow the floors top to bottom.
		sort.SliceStable(ids, func(i, j int) bool { return pByID[ids[i]].Floor < pByID[ids[j]].Floor })
		floorOrdered = true
	}

	switch mode {
	case ModeSolo:
		groups := make([]Group, 0, len(ids))
		for i, pid := range ids {
			lbl := pByID[pid].Name
			if lbl == "" {
				lbl = fmt.Sprintf("%d号玩家", i+1)
			}
			groups = append(groups, Group{
				ID:         fmt.Sprintf("P%d", i+1),
				Label:      lbl,
				Subtitle:   "个人排行",
				Multiplier: 1,
				PlayerIDs:  []string{pid},
			})
		}
		e.groups = groups

	case Mode22:
		var gA, gB, gOut []string
		switch {
		case len(ids) >= 4:
			gA = append(gA, ids[0], ids[1])
			gB = append(gB, ids[2], ids[3])
			if len(ids) > 4 {
				gOut = append(gOut, ids[4:]...)
			}
		case len(ids) == 3:
			gA = append(gA, ids[0])
			gB = append(gB, ids[1])
			gOut = append(gOut, ids[2])
		case len(ids) == 2:
			gA = append(gA, ids[0])
			gB = append(gB, ids[1])
		case len(ids) == 1:
			gA = append(gA, ids[0])
		}
		groups := []Group{
			{ID: "A", Label: "A 组", Subtitle: fmt.Sprintf("%d 人小队", len(gA)), Multiplier: 1, PlayerIDs: gA},
			{ID: "B", Label: "B 组", Subtitle: fmt.Sprintf("%d 人小队", len(gB)), Multiplier: 1, PlayerIDs: gB},
		}
		if len(gOut) > 0 {
			groups = append(groups, Group{
				ID:          "OUT",
				Label:       "场外把挂位",
				Subtitle:    "不计 2+2 主局 · 可独立把挂",
				Multiplier:  1,
				OutsideMain: true,
				PlayerIDs:   gOut,
			})
		}
		e.groups = groups

	case ModeCustom10:
		var blue, red []string
		if !shuffle {
			for _, p := range active {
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

	default: // Mode221: five or more counted players (fewer play 各自为战, see effectiveMode)
		if len(ids) < 5 {
			e.groups = nil
			return
		}
		// 212: 1-2楼 together, the lone 3楼 doubled, 4-5楼 together (same letters as the web's 212).
		gA := []string{ids[0], ids[1]}
		gB := []string{ids[2]}
		gC := []string{ids[3], ids[4]}
		for idx := 5; idx < len(ids); idx++ {
			if idx%2 == 1 {
				gA = append(gA, ids[idx])
			} else {
				gC = append(gC, ids[idx])
			}
		}
		subA, subB, subC := fmt.Sprintf("%d 人小队", len(gA)), "单人双倍", fmt.Sprintf("%d 人小队", len(gC))
		if floorOrdered && len(ids) == 5 {
			subA, subB, subC = "1-2楼", "3楼 · 单人双倍", "4-5楼"
		}
		e.groups = []Group{
			{ID: "A", Label: "A 组", Subtitle: subA, Multiplier: 1, PlayerIDs: gA},
			{ID: "B", Label: "B 组", Subtitle: subB, Multiplier: 2, Accent: true, PlayerIDs: gB},
			{ID: "C", Label: "C 组", Subtitle: subC, Multiplier: 1, PlayerIDs: gC},
		}
	}
}

// SetMode switches between 2+2+1, 2+2, solo, and custom10 and updates group layout.
func (e *Engine) applyModeLocked(mode Mode) {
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
}

func (e *Engine) SetMode(mode Mode) error {
	if mode != Mode221 && mode != Mode22 && mode != ModeSolo && mode != ModeCustom10 {
		return fmt.Errorf("不支持的对局模式: %s", mode)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.applyModeLocked(mode)
	e.persistLocked()
	return nil
}

// ShuffleGroups randomly draws new groups and locks them for the upcoming game.
func (e *Engine) ShuffleGroups() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.activePlayersLocked()) == 0 {
		return fmt.Errorf("当前参战名单为空，无法抽签")
	}
	if e.playModeLocked() == ModeSolo {
		e.buildDefaultGroupsLocked(false)
		e.groupsLocked = false
		e.persistLocked()
		return nil
	}
	e.buildDefaultGroupsLocked(true)
	e.groupsLocked = true
	if e.playModeLocked() == ModeCustom10 {
		e.syncPlayerTeamIDsFromGroupsLocked()
	}
	e.persistLocked()
	return nil
}

// UnlockGroups unlocks groups so players can re-draw or adjust slots. When champ select already
// fixed the floors, unlocking also goes back to the floor groups (212: 1-2楼 / 3楼 / 4-5楼).
func (e *Engine) UnlockGroups() {
	e.mu.Lock()
	e.groupsLocked = false
	if completeFloors(e.activePlayersLocked()) {
		e.buildDefaultGroupsLocked(false)
	}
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
	e.groupsSwapped = true
	play := e.playModeLocked()
	if play == ModeCustom10 {
		e.syncPlayerTeamIDsFromGroupsLocked()
	}
	e.groups = normalizeGroupsForMode(e.groups, play, e.activePlayersLocked(), !e.groupsFollowFloorsLocked())
	e.persistLocked()
	return nil
}

// RenamePlayer sets a persistent custom display nickname (e.g. streamer name) on a player
// while preserving their underlying PUUID / SummonerID / GameName for LCU matching.
// Passing an empty name restores the original Riot GameName if one exists.
func (e *Engine) RenamePlayer(playerID, newName string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	idx := -1
	for i := range e.players {
		if e.players[i].ID == playerID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("未找到指定的玩家")
	}

	clean := strings.TrimSpace(newName)
	runes := []rune(clean)
	if len(runes) > 24 {
		clean = string(runes[:24])
	}

	targetPUUID := lcu.CleanPUUID(e.players[idx].PUUID)
	isSameTarget := func(sp SettledPlayer) bool {
		if sp.PlayerID == playerID {
			return true
		}
		if targetPUUID != "" && (lcu.CleanPUUID(sp.PUUID) == targetPUUID || lcu.CleanPUUID(sp.PlayerID) == targetPUUID) {
			return true
		}
		return false
	}

	targetName := clean
	if targetName == "" {
		if e.players[idx].GameName == "" {
			return fmt.Errorf("自定义昵称不能为空")
		}
		targetName = strings.TrimSpace(e.players[idx].GameName)
	}
	for i, p := range e.players {
		if i != idx && strings.EqualFold(strings.TrimSpace(p.Name), targetName) {
			return fmt.Errorf("昵称「%s」已被其他玩家使用，请换一个名称", targetName)
		}
	}
	// Also validate against historical rounds so two distinct participants in the same round
	// never collide into one display name / personKey.
	for _, r := range e.history {
		hasTarget, clash := false, false
		for _, sp := range roundPlayersOf(r) {
			if isSameTarget(sp) {
				hasTarget = true
			} else if strings.EqualFold(strings.TrimSpace(sp.Name), targetName) {
				clash = true
			}
		}
		for _, sp := range r.ExcludedPlayers {
			if isSameTarget(sp) {
				hasTarget = true
			} else if strings.EqualFold(strings.TrimSpace(sp.Name), targetName) {
				clash = true
			}
		}
		if hasTarget && clash {
			return fmt.Errorf("第 %d 局里已经有另一个人叫「%s」：同一局的两个人不能使用相同昵称", r.RoundNumber, targetName)
		}
	}

	if clean == "" {
		e.players[idx].CustomName = ""
		e.players[idx].Name = e.players[idx].GameName
	} else {
		e.players[idx].CustomName = clean
		e.players[idx].Name = clean
	}

	e.rememberAliasLocked(e.players[idx])
	e.rememberFactorLocked(e.players[idx])
	effectiveName := e.players[idx].Name

	// Keep solo group labels, active vote, and tonight's history display names consistent!
	if e.playModeLocked() == ModeSolo {
		for gi := range e.groups {
			if len(e.groups[gi].PlayerIDs) == 1 && e.groups[gi].PlayerIDs[0] == playerID {
				e.groups[gi].Label = effectiveName
			}
		}
	}
	if e.activeVote != nil {
		if e.activeVote.TargetPlayerID == playerID {
			e.activeVote.TargetName = effectiveName
		}
		if e.activeVote.ExcludedPlayerID == playerID {
			e.activeVote.ExcludedName = effectiveName
		}
		for vi := range e.activeVote.Voters {
			if e.activeVote.Voters[vi].PlayerID == playerID {
				e.activeVote.Voters[vi].Name = effectiveName
			}
		}
	}
	for hi := range e.history {
		changed := false
		renamedIDs := make(map[string]bool)
		for gi := range e.history[hi].Groups {
			for pi := range e.history[hi].Groups[gi].Players {
				sp := &e.history[hi].Groups[gi].Players[pi]
				if isSameTarget(*sp) {
					if strings.TrimSpace(sp.GameName) == "" {
						if strings.TrimSpace(e.players[idx].GameName) != "" {
							sp.GameName = e.players[idx].GameName
						} else {
							sp.GameName = sp.Name
						}
					}
					sp.Name = effectiveName
					renamedIDs[sp.PlayerID] = true
					changed = true
					if e.history[hi].Mode == ModeSolo && len(e.history[hi].Groups[gi].Players) == 1 {
						e.history[hi].Groups[gi].Label = effectiveName
					}
				}
			}
		}
		for si := range e.history[hi].SoloRanking {
			sp := &e.history[hi].SoloRanking[si].Player
			if isSameTarget(*sp) {
				if strings.TrimSpace(sp.GameName) == "" {
					if strings.TrimSpace(e.players[idx].GameName) != "" {
						sp.GameName = e.players[idx].GameName
					} else {
						sp.GameName = sp.Name
					}
				}
				sp.Name = effectiveName
				renamedIDs[sp.PlayerID] = true
				changed = true
			}
		}
		for oi := range e.history[hi].OutsidePlayers {
			sp := &e.history[hi].OutsidePlayers[oi]
			if isSameTarget(*sp) {
				if strings.TrimSpace(sp.GameName) == "" {
					if strings.TrimSpace(e.players[idx].GameName) != "" {
						sp.GameName = e.players[idx].GameName
					} else {
						sp.GameName = sp.Name
					}
				}
				sp.Name = effectiveName
				renamedIDs[sp.PlayerID] = true
				changed = true
			}
		}
		for ei := range e.history[hi].ExcludedPlayers {
			ep := &e.history[hi].ExcludedPlayers[ei]
			if isSameTarget(*ep) {
				oldExName := ep.Name
				if strings.TrimSpace(ep.GameName) == "" {
					if strings.TrimSpace(e.players[idx].GameName) != "" {
						ep.GameName = e.players[idx].GameName
					} else {
						ep.GameName = ep.Name
					}
				}
				ep.Name = effectiveName
				renamedIDs[ep.PlayerID] = true
				changed = true
				for eni, en := range e.history[hi].ExcludedNames {
					if strings.EqualFold(strings.TrimSpace(en), strings.TrimSpace(oldExName)) {
						e.history[hi].ExcludedNames[eni] = effectiveName
					}
				}
			}
		}
		for hki := range e.history[hi].HookResults {
			hk := &e.history[hi].HookResults[hki]
			hkChanged := false
			if hk.PlayerAID == playerID || renamedIDs[hk.PlayerAID] {
				hk.PlayerAName = effectiveName
				hkChanged = true
			}
			if hk.PlayerBID == playerID || renamedIDs[hk.PlayerBID] {
				hk.PlayerBName = effectiveName
				hkChanged = true
			}
			if hk.WinnerID == playerID || renamedIDs[hk.WinnerID] {
				hk.WinnerName = effectiveName
				hkChanged = true
			}
			if hkChanged {
				hk.RuleSummary = BuildHookRuleSummary(hk.PlayerAName, hk.PlayerBName, hk.RatioA, hk.RatioB, hk.UsePersonalFactor)
				hk.FormulaText = formatSettledHookFormula(*hk)
				changed = true
			}
		}
		if changed && !e.history[hi].IsRemake {
			if e.history[hi].Mode == ModeSolo {
				winners := make([]string, 0, 1)
				if len(e.history[hi].Groups) >= 2 {
					for _, g := range e.history[hi].Groups {
						if g.IsWinner {
							winners = append(winners, g.Label)
						}
					}
				}
				e.history[hi].WinnerLabels = winners
			}
			e.history[hi].ReportText = formatRoundReport(e.history[hi])
		}
	}
	e.refreshLedgerLocked()

	e.persistLocked()
	return nil
}

// SetPlayerExcluded toggles whether a player is treated as a random stranger ("路人不算")
// excluded from groups, scoring, votes, side hooks, and tonight's leaderboard.
func (e *Engine) SetPlayerExcluded(playerID string, excluded bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	idx := -1
	for i := range e.players {
		if e.players[i].ID == playerID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("未找到指定的玩家")
	}
	if e.players[idx].Excluded == excluded {
		return nil
	}
	if excluded {
		activeCount := len(e.activePlayersLocked())
		if activeCount <= 2 {
			return fmt.Errorf("至少需要保留 2 位参战玩家，无法继续排除")
		}
	}

	e.players[idx].Excluded = excluded
	e.rememberExcludedLocked(e.players[idx])
	if !excluded {
		baseName := e.players[idx].GameName
		if baseName == "" {
			baseName = e.players[idx].Name
		}
		e.rememberKnownCrewLocked(e.players[idx].PUUID, baseName, "manual")
	}

	if excluded && e.players[idx].IsHost {
		e.players[idx].IsHost = false
		for i := range e.players {
			if !e.players[i].Excluded {
				e.players[i].IsHost = true
				break
			}
		}
	}
	if e.activeVote != nil && (e.activeVote.TargetPlayerID == playerID || e.activeVote.ExcludedPlayerID == playerID) {
		e.activeVote = nil
	} else {
		e.syncActiveVoteRosterLocked()
	}
	e.groupsLocked = false
	e.buildDefaultGroupsLocked(false)
	e.persistLocked()
	return nil
}

// AddPlayer appends one custom player slot (up to 10 total players).
func (e *Engine) AddPlayer(name string) (*Player, error) {
	clean := strings.TrimSpace(name)
	runes := []rune(clean)
	if len(runes) > 24 {
		clean = string(runes[:24])
	}
	if clean == "" {
		return nil, fmt.Errorf("请输入玩家昵称")
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.players) >= 10 {
		return nil, fmt.Errorf("单桌最多支持 10 位玩家")
	}
	for _, p := range e.players {
		if strings.EqualFold(strings.TrimSpace(p.Name), clean) {
			return nil, fmt.Errorf("「%s」已在当前名单中", clean)
		}
	}
	idx := len(e.players)
	tid := 0
	if e.mode == ModeCustom10 {
		blueCnt, redCnt := 0, 0
		for _, p := range e.players {
			if !p.Excluded {
				if p.TeamID == 100 {
					blueCnt++
				} else if p.TeamID == 200 {
					redCnt++
				}
			}
		}
		if blueCnt <= redCnt {
			tid = 100
		} else {
			tid = 200
		}
	}
	p := Player{
		ID:          fmt.Sprintf("%s_%s", e.nextIDLocked("custom"), normName(clean)),
		Name:        clean,
		CustomName:  clean,
		IsHost:      len(e.activePlayersLocked()) == 0,
		TeamID:      tid,
		AvatarColor: avatarPalette[idx%len(avatarPalette)],
	}
	p.Factor = e.recallFactorLocked(p)
	e.players = append(e.players, p)
	if !e.isDemo {
		e.rosterSource = "manual" // a hand edit: the lobby re-read keeps it until the lobby changes
	}
	if len(e.activePlayersLocked()) > 5 && e.mode != ModeCustom10 && e.mode != ModeSolo {
		e.mode = ModeCustom10
	}
	e.syncActiveVoteRosterLocked()
	e.groupsLocked = false
	e.buildDefaultGroupsLocked(false)
	e.persistLocked()
	cp := p
	return &cp, nil
}

// RemovePlayer deletes a player from the roster (maintaining at least 2 active players).
func (e *Engine) RemovePlayer(playerID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	idx := -1
	for i := range e.players {
		if e.players[i].ID == playerID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("未找到指定的玩家")
	}
	if !e.players[idx].Excluded && len(e.activePlayersLocked()) <= 2 {
		return fmt.Errorf("至少需要保留 2 位参战玩家")
	}
	wasHost := e.players[idx].IsHost
	e.players = append(e.players[:idx], e.players[idx+1:]...)
	if wasHost {
		for i := range e.players {
			if !e.players[i].Excluded {
				e.players[i].IsHost = true
				break
			}
		}
	}
	// Drop any side hooks referencing the removed player
	keptHooks := make([]SideHook, 0, len(e.hooks))
	for _, h := range e.hooks {
		if h.PlayerAID != playerID && h.PlayerBID != playerID {
			keptHooks = append(keptHooks, h)
		}
	}
	e.hooks = keptHooks
	if e.activeVote != nil && (e.activeVote.TargetPlayerID == playerID || e.activeVote.ExcludedPlayerID == playerID) {
		e.activeVote = nil
	} else {
		e.syncActiveVoteRosterLocked()
	}
	if !e.isDemo {
		e.rosterSource = "manual" // a hand edit: the lobby re-read keeps it until the lobby changes
	}
	e.groupsLocked = false
	e.buildDefaultGroupsLocked(false)
	e.persistLocked()
	return nil
}

// AddHook creates a new persistent 1v1 side challenge ("把挂") between any two active players.
func (e *Engine) AddHook(playerAID, playerBID string, ratioA, ratioB int, usePersonal bool, note string) (*SideHook, error) {
	return e.AddHookWithOptions(playerAID, playerBID, ratioA, ratioB, usePersonal, false, note)
}

// AddHookWithOptions creates a 1v1 side challenge ("把挂" when singleRound=false, "单局单挑" when singleRound=true).
func (e *Engine) AddHookWithOptions(playerAID, playerBID string, ratioA, ratioB int, usePersonal bool, singleRound bool, note string) (*SideHook, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if playerAID == "" || playerBID == "" || playerAID == playerBID {
		return nil, fmt.Errorf("请选择两位不同的参战玩家绑定把挂/单挑")
	}
	var pA, pB *Player
	for i := range e.players {
		if e.players[i].ID == playerAID {
			pA = &e.players[i]
		}
		if e.players[i].ID == playerBID {
			pB = &e.players[i]
		}
	}
	if pA == nil || pB == nil {
		return nil, fmt.Errorf("所选玩家不在当前名单内")
	}
	if pA.Excluded || pB.Excluded {
		return nil, fmt.Errorf("已标记为「路人不算」的玩家无法绑定把挂/单挑")
	}
	for _, h := range e.hooks {
		if h.Active && h.SingleRound == singleRound && ((h.PlayerAID == playerAID && h.PlayerBID == playerBID) || (h.PlayerAID == playerBID && h.PlayerBID == playerAID)) {
			if singleRound {
				return nil, fmt.Errorf("「%s」与「%s」本局已有生效中的单局单挑，可直接修改比例或对调", pA.Name, pB.Name)
			}
			return nil, fmt.Errorf("「%s」与「%s」已有生效中的把挂，可直接修改比例或对调", pA.Name, pB.Name)
		}
	}

	hook := SideHook{
		ID:                e.nextIDLocked("hook"),
		PlayerAID:         playerAID,
		PlayerBID:         playerBID,
		RatioA:            clampHookRatio(ratioA),
		RatioB:            clampHookRatio(ratioB),
		UsePersonalFactor: usePersonal,
		SingleRound:       singleRound,
		Active:            true,
		Note:              strings.TrimSpace(note),
	}
	e.hooks = append(e.hooks, hook)
	e.persistLocked()
	cp := hook
	return &cp, nil
}

// UpdateHook modifies an existing side hook's opponents, ratio, factor mode, active state, or note.
func (e *Engine) UpdateHook(hookID, playerAID, playerBID string, ratioA, ratioB int, usePersonal *bool, active *bool, note *string) (*SideHook, error) {
	return e.UpdateHookWithOptions(hookID, playerAID, playerBID, ratioA, ratioB, usePersonal, nil, active, note)
}

// UpdateHookWithOptions modifies an existing side hook including its SingleRound (单局单挑) flag.
func (e *Engine) UpdateHookWithOptions(hookID, playerAID, playerBID string, ratioA, ratioB int, usePersonal *bool, singleRound *bool, active *bool, note *string) (*SideHook, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	idx := -1
	for i := range e.hooks {
		if e.hooks[i].ID == hookID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("未找到指定的把挂")
	}
	h := e.hooks[idx]
	if playerAID != "" {
		h.PlayerAID = playerAID
	}
	if playerBID != "" {
		h.PlayerBID = playerBID
	}
	if h.PlayerAID == h.PlayerBID {
		return nil, fmt.Errorf("把挂双方不能是同一位玩家")
	}
	hasA, hasB := false, false
	for _, p := range e.players {
		if p.ID == h.PlayerAID && !p.Excluded {
			hasA = true
		}
		if p.ID == h.PlayerBID && !p.Excluded {
			hasB = true
		}
	}
	if !hasA || !hasB {
		return nil, fmt.Errorf("把挂双方必须是有效参战玩家")
	}
	if ratioA > 0 {
		h.RatioA = clampHookRatio(ratioA)
	}
	if ratioB > 0 {
		h.RatioB = clampHookRatio(ratioB)
	}
	if usePersonal != nil {
		h.UsePersonalFactor = *usePersonal
	}
	if singleRound != nil {
		h.SingleRound = *singleRound
	}
	if active != nil {
		h.Active = *active
	}
	if note != nil {
		h.Note = strings.TrimSpace(*note)
	}
	if h.Active {
		for i, other := range e.hooks {
			if i != idx && other.Active && other.SingleRound == h.SingleRound && ((other.PlayerAID == h.PlayerAID && other.PlayerBID == h.PlayerBID) || (other.PlayerAID == h.PlayerBID && other.PlayerBID == h.PlayerAID)) {
				return nil, fmt.Errorf("这两位玩家已存在另一条同类生效把挂/单挑")
			}
		}
	}
	e.hooks[idx] = h
	e.persistLocked()
	cp := h
	return &cp, nil
}

// DeleteHook removes a side hook definition (historical settled hook results remain intact).
func (e *Engine) DeleteHook(hookID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.hooks {
		if e.hooks[i].ID == hookID {
			e.hooks = append(e.hooks[:i], e.hooks[i+1:]...)
			e.persistLocked()
			return nil
		}
	}
	return fmt.Errorf("未找到指定的把挂")
}

// ResolvePlayerDisplayName maps an incoming LCU / LiveClient player identity to the authoritative
// roster display name (preserving custom streamer nicknames and never substituting champion names).
func (e *Engine) ResolvePlayerDisplayName(puuid string, summonerID int64, rawName string, floor int, champName string) (displayName string, excluded bool, matched bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	puuid = lcu.CleanPUUID(puuid)
	rawTrim := strings.TrimSpace(rawName)
	rawLower := strings.ToLower(rawTrim)
	rawNorm := normName(rawTrim)

	// 1. PUUID match
	if puuid != "" {
		for _, p := range e.players {
			if p.PUUID != "" && p.PUUID == puuid {
				return p.Name, p.Excluded, true
			}
		}
	}
	// 2. SummonerID match
	if summonerID > 0 {
		for _, p := range e.players {
			if puuidConflicts(puuid, p.PUUID) {
				continue
			}
			if p.SummonerID > 0 && p.SummonerID == summonerID {
				return p.Name, p.Excluded, true
			}
		}
	}
	// 3. Exact full Riot ID / GameName / CustomName match (PUUID & TagLine strict)
	if rawLower != "" {
		for _, p := range e.players {
			if puuidConflicts(puuid, p.PUUID) || tagLineConflicts(rawTrim, p.TagLine) {
				continue
			}
			candG := strings.ToLower(strings.TrimSpace(p.GameName))
			candGTag := candG
			if p.TagLine != "" && candG != "" && !strings.Contains(candG, "#") {
				candGTag = strings.ToLower(strings.TrimSpace(p.GameName + "#" + p.TagLine))
			}
			candN := strings.ToLower(strings.TrimSpace(p.Name))
			candNTag := candN
			if p.TagLine != "" && candN != "" && !strings.Contains(candN, "#") {
				candNTag = strings.ToLower(strings.TrimSpace(p.Name + "#" + p.TagLine))
			}
			if rawLower == candG || rawLower == candGTag || rawLower == candN || rawLower == candNTag {
				return p.Name, p.Excluded, true
			}
		}
	}
	// 4. Normalized GameName / Name match (PUUID & TagLine strict)
	if rawNorm != "" {
		for _, p := range e.players {
			if puuidConflicts(puuid, p.PUUID) || tagLineConflicts(rawTrim, p.TagLine) {
				continue
			}
			if (p.GameName != "" && normName(p.GameName) == rawNorm) || normName(p.Name) == rawNorm {
				return p.Name, p.Excluded, true
			}
		}
	}
	// 5. Fallback by unique ChampionName ONLY when incoming rawName is empty (e.g. streamer mode)
	if rawTrim == "" && strings.TrimSpace(champName) != "" {
		ck := strings.ToLower(strings.TrimSpace(champName))
		var champMatches []Player
		for _, p := range e.players {
			if strings.ToLower(strings.TrimSpace(p.ChampionName)) == ck {
				champMatches = append(champMatches, p)
			}
		}
		if len(champMatches) == 1 {
			return champMatches[0].Name, champMatches[0].Excluded, true
		}
	}
	// 6. Fallback by floor index ONLY when incoming rawName is empty (e.g. ChampSelect/streamer privacy)
	if rawTrim == "" && floor >= 1 && floor <= len(e.players) {
		p := e.players[floor-1]
		return p.Name, p.Excluded, true
	}
	if rawTrim != "" {
		return rawTrim, false, false
	}
	if floor > 0 {
		return fmt.Sprintf("%d楼", floor), false, false
	}
	return "", false, false
}

// TeamResolveInput represents a single teammate row from ChampSelect, LiveClient, or EOG.
type TeamResolveInput struct {
	PUUID        string
	SummonerID   int64
	SummonerName string
	Floor        int
	ChampionName string
}

// TeamResolveResult is the deduplicated display resolution for one teammate row.
type TeamResolveResult struct {
	DisplayName string
	PlayerID    string
	Excluded    bool
	Matched     bool
}

// ResolveTeamDisplayNames resolves an entire team slice together with a shared used-player
// set so an anonymous stranger (e.g. ChampSelect/streamer privacy mode) can NEVER steal an
// already-matched friend's name via floor or champion fallback.
func (e *Engine) ResolveTeamDisplayNames(entries []TeamResolveInput) []TeamResolveResult {
	e.mu.RLock()
	defer e.mu.RUnlock()

	results := make([]TeamResolveResult, len(entries))
	if len(entries) == 0 {
		return results
	}
	usedPlayerIDs := make(map[string]bool, len(e.players))
	hasNonDefaultRoster := !e.isUntouchedDefaultSlotRosterLocked() && len(e.players) > 0

	assign := func(idx int, p Player) {
		usedPlayerIDs[p.ID] = true
		results[idx] = TeamResolveResult{
			DisplayName: p.Name,
			PlayerID:    p.ID,
			Excluded:    p.Excluded,
			Matched:     true,
		}
	}

	// Pass 1: PUUID match
	for i, in := range entries {
		puuid := lcu.CleanPUUID(in.PUUID)
		if puuid == "" {
			continue
		}
		for _, p := range e.players {
			if usedPlayerIDs[p.ID] {
				continue
			}
			if p.PUUID != "" && p.PUUID == puuid {
				assign(i, p)
				break
			}
		}
	}
	// Pass 2: SummonerID match
	for i, in := range entries {
		if results[i].Matched || in.SummonerID <= 0 {
			continue
		}
		for _, p := range e.players {
			if usedPlayerIDs[p.ID] || puuidConflicts(in.PUUID, p.PUUID) {
				continue
			}
			if p.SummonerID > 0 && p.SummonerID == in.SummonerID {
				assign(i, p)
				break
			}
		}
	}
	// Pass 3: Exact full Riot ID / GameName / CustomName match (PUUID & TagLine strict)
	for i, in := range entries {
		if results[i].Matched {
			continue
		}
		rawLower := strings.ToLower(strings.TrimSpace(in.SummonerName))
		if rawLower == "" {
			continue
		}
		for _, p := range e.players {
			if usedPlayerIDs[p.ID] || puuidConflicts(in.PUUID, p.PUUID) || tagLineConflicts(in.SummonerName, p.TagLine) {
				continue
			}
			candG := strings.ToLower(strings.TrimSpace(p.GameName))
			candGTag := candG
			if p.TagLine != "" && candG != "" && !strings.Contains(candG, "#") {
				candGTag = strings.ToLower(strings.TrimSpace(p.GameName + "#" + p.TagLine))
			}
			candN := strings.ToLower(strings.TrimSpace(p.Name))
			candNTag := candN
			if p.TagLine != "" && candN != "" && !strings.Contains(candN, "#") {
				candNTag = strings.ToLower(strings.TrimSpace(p.Name + "#" + p.TagLine))
			}
			if rawLower == candG || rawLower == candGTag || rawLower == candN || rawLower == candNTag {
				assign(i, p)
				break
			}
		}
	}
	// Pass 4: Normalized GameName / Name match (PUUID & TagLine strict)
	for i, in := range entries {
		if results[i].Matched {
			continue
		}
		rawNorm := normName(in.SummonerName)
		if rawNorm == "" {
			continue
		}
		for _, p := range e.players {
			if usedPlayerIDs[p.ID] || puuidConflicts(in.PUUID, p.PUUID) || tagLineConflicts(in.SummonerName, p.TagLine) {
				continue
			}
			if (p.GameName != "" && normName(p.GameName) == rawNorm) || normName(p.Name) == rawNorm {
				assign(i, p)
				break
			}
		}
	}
	// Pass 5: Unique unused ChampionName fallback ONLY when incoming SummonerName is empty
	for i, in := range entries {
		if results[i].Matched || strings.TrimSpace(in.SummonerName) != "" {
			continue
		}
		ck := strings.ToLower(strings.TrimSpace(in.ChampionName))
		if ck == "" {
			continue
		}
		var champMatches []Player
		for _, p := range e.players {
			if usedPlayerIDs[p.ID] || puuidConflicts(in.PUUID, p.PUUID) {
				continue
			}
			if strings.ToLower(strings.TrimSpace(p.ChampionName)) == ck {
				champMatches = append(champMatches, p)
			}
		}
		if len(champMatches) == 1 {
			assign(i, champMatches[0])
		}
	}
	// Pass 6: Floor index fallback ONLY when incoming SummonerName is empty AND slot player is still unused
	for i, in := range entries {
		if results[i].Matched || strings.TrimSpace(in.SummonerName) != "" {
			continue
		}
		if in.Floor >= 1 && in.Floor <= len(e.players) {
			p := e.players[in.Floor-1]
			if !usedPlayerIDs[p.ID] && !puuidConflicts(in.PUUID, p.PUUID) {
				assign(i, p)
				continue
			}
		}
	}
	// Pass 7: Unmatched entries (e.g. 5th random stranger when 4 friends queued)
	matchedCount := 0
	for _, r := range results {
		if r.Matched {
			matchedCount++
		}
	}
	rosterMatchesGame := hasNonDefaultRoster && len(e.players) >= 2 && len(e.players) < len(entries) && len(entries) <= 5 && matchedCount >= 2
	for i, in := range entries {
		if results[i].Matched {
			continue
		}
		rawTrim := strings.TrimSpace(in.SummonerName)
		if rawTrim != "" {
			if hashIdx := strings.Index(rawTrim, "#"); hashIdx > 0 {
				rawTrim = strings.TrimSpace(rawTrim[:hashIdx])
			}
			results[i].DisplayName = rawTrim
		} else if rosterMatchesGame {
			if in.Floor > 0 {
				results[i].DisplayName = fmt.Sprintf("路人 (%d楼)", in.Floor)
			} else {
				results[i].DisplayName = "路人"
			}
		} else if in.Floor > 0 {
			results[i].DisplayName = fmt.Sprintf("%d楼", in.Floor)
		}
	}
	return results
}

// IsUntouchedDefaultRoster reports whether the engine is still holding the unedited 1号玩家..5号玩家 placeholder slots.
func (e *Engine) IsUntouchedDefaultRoster() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.isUntouchedDefaultSlotRosterLocked()
}

// ApplyAliasesToLiveTelemetry rewrites LiveTelemetryPlayer.SummonerName using the authoritative
// roster & custom nicknames so UI/HUD never flicker between "1楼队友" and champion names like "卡莎".
func (e *Engine) ApplyAliasesToLiveTelemetry(tel *cloud.LiveTelemetryPayload) {
	if tel == nil || len(tel.Players) == 0 {
		return
	}
	e.mu.RLock()
	hasNonDefaultRoster := !e.isUntouchedDefaultSlotRosterLocked() && len(e.players) > 0
	rosterCount := len(e.players)
	e.mu.RUnlock()

	inputs := make([]TeamResolveInput, len(tel.Players))
	for i, pl := range tel.Players {
		floor := pl.Floor
		if floor == 0 && len(tel.Players) <= 5 {
			floor = i + 1
		}
		inputs[i] = TeamResolveInput{
			SummonerName: pl.SummonerName,
			Floor:        floor,
			ChampionName: pl.ChampionName,
		}
	}
	resolved := e.ResolveTeamDisplayNames(inputs)
	matchedCount := 0
	for _, r := range resolved {
		if r.Matched {
			matchedCount++
		}
	}
	// Only tag unmatched teammates as "(路人)" when a 2-4 player Tab 0 roster genuinely overlaps
	// this live match (>=2 matched players); if a stale 2-4 player roster has 0 overlap (or only
	// matches 1 player in a solo game), never mislabel the local player or teammates as "(路人)".
	tagUnmatchedAsStranger := hasNonDefaultRoster && rosterCount >= 2 && rosterCount < len(tel.Players) && len(tel.Players) <= 5 && matchedCount >= 2
	activeNorm := normName(tel.ActivePlayerName)
	for i := range tel.Players {
		pl := &tel.Players[i]
		res := resolved[i]
		floor := inputs[i].Floor
		if res.Matched {
			pl.SummonerName = res.DisplayName
			if res.Excluded && !strings.Contains(pl.SummonerName, "路人") {
				pl.SummonerName = res.DisplayName + " (路人不算)"
			}
		} else if res.DisplayName != "" {
			isActiveLocal := activeNorm != "" && normName(inputs[i].SummonerName) == activeNorm && !tagLineConflicts(inputs[i].SummonerName, extractTagLine(tel.ActivePlayerName))
			if tagUnmatchedAsStranger && !isActiveLocal && !strings.Contains(res.DisplayName, "路人") {
				pl.SummonerName = res.DisplayName + " (路人)"
			} else {
				pl.SummonerName = res.DisplayName
			}
		} else if floor > 0 {
			pl.SummonerName = fmt.Sprintf("%d楼", floor)
		}
	}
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
			CustomName:  nm,
			IsHost:      i == hostIndex,
			TeamID:      tid,
			AvatarColor: avatarPalette[i%len(avatarPalette)],
		}
		p.Factor = e.recallFactorLocked(p)
		players = append(players, p)
	}
	e.players = players
	e.hooks = nil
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
	if target.Excluded {
		return nil, fmt.Errorf("已标记为「路人不算」的玩家不参与系数投票")
	}
	if target.Factor == proposed {
		return nil, fmt.Errorf("目标系数与当前系数一致（%s×），无需发起投票", FormatFactor(proposed))
	}

	voters := make([]VoterBallot, 0, len(e.players))
	excludedID := ""
	excludedName := ""
	for _, p := range e.players {
		if p.Excluded {
			continue
		}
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
		ID:               e.nextIDLocked("vote"),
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
	e.bumpLocked()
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

// syncActiveVoteRosterLocked reconciles a pending factor vote's voters, thresholds, and host
// eligibility whenever AddPlayer / RemovePlayer / SetPlayerExcluded changes the active roster.
func (e *Engine) syncActiveVoteRosterLocked() {
	v := e.activeVote
	if v == nil || v.Status != VotePending {
		return
	}
	var target *Player
	for i := range e.players {
		if e.players[i].ID == v.TargetPlayerID && !e.players[i].Excluded {
			target = &e.players[i]
			break
		}
	}
	if target == nil {
		e.activeVote = nil
		return
	}
	prevChoice := make(map[string]VoteChoice, len(v.Voters))
	for _, b := range v.Voters {
		prevChoice[b.PlayerID] = b.Choice
	}
	voters := make([]VoterBallot, 0, len(e.players))
	excludedID := ""
	excludedName := ""
	for _, p := range e.players {
		if p.Excluded {
			continue
		}
		if p.ID == target.ID && !target.IsHost {
			excludedID = p.ID
			excludedName = p.Name
			continue
		}
		choice, existed := prevChoice[p.ID]
		if !existed || choice == "" {
			if p.IsHost {
				choice = ChoiceYes
			} else {
				choice = ChoicePending
			}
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
	v.TargetName = target.Name
	v.TargetIsHost = target.IsHost
	v.ExcludedPlayerID = excludedID
	v.ExcludedName = excludedName
	v.Voters = voters
	v.TotalVoters = len(voters)
	v.Needed = NeededVotes(len(voters))
	e.evaluateVoteLocked(v)
}

func cloneVote(v *FactorVote) *FactorVote {
	if v == nil {
		return nil
	}
	cp := *v
	cp.Voters = append([]VoterBallot(nil), v.Voters...)
	return &cp
}

// ApplyMatchIngest settles an LCU post-game MatchIngestPayload without ever overwriting Tab 0's live lobby roster.
// Remakes are recorded cleanly as void without touching tonight's games/wins or approved factors.
func (e *Engine) ApplyMatchIngest(ing cloud.MatchIngestPayload) (*RoundResult, error) {
	return e.ApplyMatchIngestWithOptions(ing, IngestOptions{})
}

// ApplyMatchIngestWithOptions settles a post-game or historical MatchIngestPayload with full crew/stranger
// isolation and complete decoupling from Tab 0's live lobby roster.
func (e *Engine) ApplyMatchIngestWithOptions(ing cloud.MatchIngestPayload, opts IngestOptions) (*RoundResult, error) {
	if len(ing.Players) == 0 && ing.MatchOutcome != "remake" {
		return nil, fmt.Errorf("战绩中没有玩家数据")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	// If a real LCU game finishes while the UI is still showing a demo showcase,
	// restore tonight's real persisted history & factors before settling.
	if ing.Source == "lcu" && e.isDemo {
		e.exitDemoLocked()
	}

	// Avoid duplicating the same gameId; simply select the existing round without touching Tab 0 live lobby.
	if !e.isDemo && ing.GameID != "" {
		for i := range e.history {
			if e.history[i].GameID == ing.GameID {
				e.activeRoundID = e.history[i].ID
				e.bumpLocked()
				cp := cloneRoundResult(e.history[i])
				return &cp, nil
			}
		}
	}

	if date, ok := e.archivedGameDateLocked(ing.GameID); ok {
		return nil, fmt.Errorf("这局已经存进「按日期」里 %s 那晚，不会重复计算", date)
	}

	queueName := strings.TrimSpace(ing.QueueName)
	if queueName == "" {
		queueName = "海克斯大乱斗"
	}
	if !opts.Historical {
		e.rollNightIfNeededLocked()
	}

	if ing.MatchOutcome == "remake" {
		wasEmpty := len(e.history) == 0
		rr := e.recordRemakeLocked(ing.GameID, queueName, ing.GameDurationSec, "客户端判定提前重开，本局作废且不计入场次与胜场，已通过的个人系数保持不变")
		e.stampRoundPlayedAtLocked(&rr, opts.PlayedAtMs, opts.Historical)
		e.history[len(e.history)-1] = rr
		e.syncSessionTimestampsLocked()
		if opts.Historical && wasEmpty && rr.SessionDate < e.todayDateStr() {
			e.overnightDismissedDate = e.todayDateStr()
		}
		e.persistLocked()
		cp := cloneRoundResult(rr)
		return &cp, nil
	}

	// Remember live factors/aliases so self-contained rounds recall them accurately.
	for _, p := range e.players {
		e.rememberFactorLocked(p)
		if p.CustomName != "" {
			e.rememberAliasLocked(p)
		}
	}

	// Determine whether we can match against Tab 0's live roster (preserving locked groups, custom swaps,
	// manual offline nicknames, and live hooks) OR settle self-contained directly from ing.Players.
	// Historical imports and LCU live lobbies that do not match the ingest NEVER use Pass 4 index fallback
	// and NEVER overwrite Tab 0!
	useLiveRoster := false
	isManualNonPlaceholder := e.rosterSource == "manual" && !e.isUntouchedDefaultSlotRosterLocked() && len(e.activePlayersLocked()) >= 2
	if !opts.Historical && !opts.KeepLiveRoster && !opts.PreserveLiveSetup && len(e.activePlayersLocked()) >= 2 && !e.isUntouchedDefaultSlotRosterLocked() {
		if isManualNonPlaceholder {
			useLiveRoster = true
		} else if e.rosterSource == "lcu" && liveActiveRosterMatchesIngest(e.players, ing.Players) && !liveRosterMissingConfirmedCrew(e.players, ing.Players, opts) {
			useLiveRoster = true
		}
	}

	if !useLiveRoster {
		return e.settleDecoupledIngestLocked(ing, queueName, opts)
	}

	// Live-roster settlement path: match ingest players to live Tab 0 e.players.
	// Pass 4 index fallback is strictly restricted to manual offline rosters (never LCU rosters).
	matchedByPlayerID, usedIngestIdx := matchRosterToIngest(e.players, ing.Players, isManualNonPlaceholder)

	// Build full ExcludedPlayers for both live-excluded roster slots and unmatched random strangers
	// (e.g. 5th random matched teammate when 4 friends queued together).
	excludedPlayers := make([]SettledPlayer, 0)
	excludedNames := make([]string, 0)
	excludedSeenPID := make(map[string]bool)
	appendExcludedSP := func(sp SettledPlayer) {
		key := sp.PlayerID
		if key == "" {
			key = "name:" + normName(sp.Name)
		}
		if excludedSeenPID[key] {
			return
		}
		excludedSeenPID[key] = true
		excludedPlayers = append(excludedPlayers, sp)
		if sp.Name != "" {
			excludedNames = append(excludedNames, sp.Name)
		}
	}

	for idx, ip := range ing.Players {
		if usedIngestIdx[idx] {
			continue
		}
		sp := buildExcludedSettledPlayerFromIngest(ip, idx)
		appendExcludedSP(sp)
	}

	// Update latest champion / icon / floor metadata on matched live roster players (never overwriting CustomName)
	activeFloorSeen := make(map[int]bool, len(e.players))
	completeIngestFloors := true
	activeMatchedCount := 0
	for _, p := range e.players {
		if p.Excluded {
			continue
		}
		ip, ok := matchedByPlayerID[p.ID]
		if !ok || ip.Floor <= 0 || activeFloorSeen[ip.Floor] {
			completeIngestFloors = false
			break
		}
		activeFloorSeen[ip.Floor] = true
		activeMatchedCount++
	}
	if activeMatchedCount == 0 {
		completeIngestFloors = false
	}
	floorsUpdated := false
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
			if completeIngestFloors && ip.Floor > 0 && e.players[i].Floor != ip.Floor {
				e.players[i].Floor = ip.Floor
				floorsUpdated = true
			}
		}
	}
	if completeIngestFloors && !e.groupsLocked && (floorsUpdated || !e.groupsFollowFloorsLocked()) {
		e.buildDefaultGroupsLocked(false)
	}

	bannedByPlayerID, allBanned := attributeIngestBannedAugments(e.players, matchedByPlayerID, ing.BannedAugmentsDetected)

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
		if p.Excluded {
			if _, ok := matchedByPlayerID[p.ID]; ok {
				appendExcludedSP(SettledPlayer{
					PlayerID:        p.ID,
					PUUID:           p.PUUID,
					Name:            p.Name,
					GameName:        p.GameName,
					ProfileIconID:   firstPositiveIntLocal(ip.ProfileIconID, p.ProfileIconID),
					AvatarColor:     p.AvatarColor,
					Floor:           firstPositiveIntLocal(ip.Floor, p.Floor),
					ChampionID:      firstPositiveIntLocal(ip.ChampionID, p.ChampionID),
					ChampionName:    firstNonEmptyLocal(ip.ChampionName, p.ChampionName),
					RawDamage:       ip.Damage,
					PersonalFactor:  p.Factor,
					GroupMultiplier: 1,
					EffectivePct:    int(p.Factor),
					ScoredDamage:    ComputeScoredDamage(ip.Damage, p.Factor, 1),
					Kills:           ip.Kills,
					Deaths:          ip.Deaths,
					Assists:         ip.Assists,
				})
			}
		}
	}

	savedMode := e.mode
	savedGroups := cloneGroupsSlice(e.groups)
	savedSwapped := e.groupsSwapped
	modeOverridden := opts.ModeOverride != "" && opts.ModeOverride != e.mode
	if modeOverridden {
		e.mode = opts.ModeOverride
	}
	rr := e.buildSettledRoundLocked(ing.GameID, queueName, ing.GameDurationSec, inputs, bannedByPlayerID, allBanned, excludedNames)
	if modeOverridden {
		e.mode = savedMode
		e.groups = savedGroups
		e.groupsSwapped = savedSwapped
	}
	if !modeOverridden && e.groupsLocked && !e.groupsFollowFloorsLocked() && rr.Mode != ModeSolo {
		rr.GroupsCustomized = true
	}
	rr.ExcludedPlayers = excludedPlayers
	rr.CrewSummary = strings.TrimSpace(opts.CrewSummary)
	rr.CrewSource = strings.TrimSpace(opts.CrewSource)
	e.stampRoundPlayedAtLocked(&rr, opts.PlayedAtMs, opts.Historical)
	rr.ReportText = formatRoundReport(rr)

	e.completeSingleRoundHooksLocked(rr.HookResults)
	if !opts.Historical {
		// Clear finished game's champ-select floors and 212 shuffle lock so the next game's
		// ChampSelect always auto-seats fresh 1-2F / 3F / 4-5F floors without carrying stale locks.
		for i := range e.players {
			e.players[i].Floor = 0
		}
		if e.mode == Mode221 && e.groupsLocked {
			e.groupsLocked = false
		}
		e.groups = normalizeGroupsForMode(e.groups, e.playModeLocked(), e.activePlayersLocked(), e.groupsLocked)
	}
	wasEmpty := len(e.history) == 0
	e.history = append(e.history, rr)
	e.nightEmptied = false
	e.activeRoundID = rr.ID
	e.syncSessionTimestampsLocked()
	if opts.Historical && wasEmpty && rr.SessionDate < e.todayDateStr() {
		e.overnightDismissedDate = e.todayDateStr()
	}
	e.persistLocked()
	cp := cloneRoundResult(rr)
	return &cp, nil
}

func (e *Engine) settleDecoupledIngestLocked(ing cloud.MatchIngestPayload, queueName string, opts IngestOptions) (*RoundResult, error) {
	players := make([]Player, 0, len(ing.Players))
	matchedByPlayerID := make(map[string]cloud.MatchIngestPlayer, len(ing.Players))

	hasCrewFilter := len(opts.CrewPUUIDs) > 0 || len(opts.CrewNames) > 0
	crewMatchCount := 0
	inCrew := make([]bool, len(ing.Players))
	if hasCrewFilter {
		// First pass: exact PUUID matches take priority and claim their normalized gameName so a
		// stranger who shares the exact same display name (#tagLine differs) is never false-matched.
		puuidClaimedNames := make(map[string]bool, len(ing.Players))
		for i, ip := range ing.Players {
			pu := lcu.CleanPUUID(ip.PUUID)
			if pu != "" && opts.CrewPUUIDs[pu] {
				inCrew[i] = true
				crewMatchCount++
				if nk := normName(ip.SummonerName); nk != "" {
					puuidClaimedNames[nk] = true
				}
			}
		}
		// Second pass: name fallback strictly for entries without PUUID or PUUID-less crew filters.
		for i, ip := range ing.Players {
			if inCrew[i] {
				continue
			}
			pu := lcu.CleanPUUID(ip.PUUID)
			if pu != "" && len(opts.CrewPUUIDs) > 0 {
				continue
			}
			nk := normName(ip.SummonerName)
			if nk != "" && opts.CrewNames[nk] && !puuidClaimedNames[nk] {
				inCrew[i] = true
				crewMatchCount++
			}
		}
	}
	applyCrewFilter := hasCrewFilter && crewMatchCount >= 2

	for i, ip := range ing.Players {
		name := strings.TrimSpace(ip.SummonerName)
		tagLine := ""
		if idx := strings.Index(name, "#"); idx > 0 {
			tagLine = strings.TrimSpace(name[idx+1:])
			name = strings.TrimSpace(name[:idx])
		}
		if name == "" {
			name = fmt.Sprintf("%d号玩家", i+1)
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
			GameName:      name,
			TagLine:       tagLine,
			ProfileIconID: ip.ProfileIconID,
			ChampionID:    ip.ChampionID,
			ChampionName:  ip.ChampionName,
			IsHost:        i == 0,
			TeamID:        tid,
			Floor:         ip.Floor,
			AvatarColor:   avatarPalette[i%len(avatarPalette)],
		}
		if alias := e.recallAliasLocked(p); alias != "" {
			p.CustomName = alias
			p.Name = alias
		}
		p.Factor = e.recallFactorLocked(p)
		if applyCrewFilter {
			p.Excluded = !inCrew[i] || (!opts.Historical && e.recallExcludedLocked(p))
		} else if !opts.Historical {
			p.Excluded = e.recallExcludedLocked(p)
		}
		players = append(players, p)
		matchedByPlayerID[p.ID] = ip
	}

	// Ensure at least 2 active players if excluded flags would drop below 2
	activeCnt := 0
	for _, p := range players {
		if !p.Excluded {
			activeCnt++
		}
	}
	if activeCnt < 2 && len(players) >= 2 {
		for i := range players {
			players[i].Excluded = false
		}
		activeCnt = len(players)
	}

	// Disambiguate duplicate display names using #tagLine when available
	nameCounts := make(map[string]int, len(players))
	for _, p := range players {
		nameCounts[normName(p.Name)]++
	}
	for i := range players {
		if nameCounts[normName(players[i].Name)] > 1 && players[i].CustomName == "" && players[i].TagLine != "" && !strings.Contains(players[i].Name, "#") {
			players[i].Name = players[i].Name + "#" + players[i].TagLine
			players[i].GameName = players[i].Name
		}
	}

	// Collect full SettledPlayer records for excluded teammates so one-click RestorePlayerToRound works losslessly
	excludedPlayers := make([]SettledPlayer, 0)
	excludedNames := make([]string, 0)
	for _, p := range players {
		if !p.Excluded {
			continue
		}
		ip := matchedByPlayerID[p.ID]
		var exBanned []cloud.BannedAugmentHit
		for _, aid := range ip.Augments {
			if info, ok := lcu.BannedHextechAugments[aid]; ok {
				exBanned = append(exBanned, cloud.BannedAugmentHit{
					SummonerName: p.Name,
					PUUID:        p.PUUID,
					AugmentID:    aid,
					CNName:       info.CNName,
				})
			}
		}
		excludedPlayers = append(excludedPlayers, SettledPlayer{
			PlayerID:        p.ID,
			PUUID:           p.PUUID,
			Name:            p.Name,
			GameName:        p.GameName,
			ProfileIconID:   p.ProfileIconID,
			AvatarColor:     p.AvatarColor,
			TeamID:          p.TeamID,
			Floor:           p.Floor,
			ChampionID:      ip.ChampionID,
			ChampionName:    ip.ChampionName,
			RawDamage:       ip.Damage,
			PersonalFactor:  p.Factor,
			GroupMultiplier: 1,
			EffectivePct:    int(p.Factor),
			ScoredDamage:    ComputeScoredDamage(ip.Damage, p.Factor, 1),
			Kills:           ip.Kills,
			Deaths:          ip.Deaths,
			Assists:         ip.Assists,
			BannedAugments:  exBanned,
		})
		excludedNames = append(excludedNames, p.Name)
	}

	bannedByPlayerID, allBanned := attributeIngestBannedAugments(players, matchedByPlayerID, ing.BannedAugmentsDetected)

	inputs := make(map[string]ManualSettlePlayer, len(players))
	for _, p := range players {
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

	targetMode := opts.ModeOverride
	if targetMode == "" {
		targetMode = e.mode
	}
	hasBlue, hasRed := false, false
	for _, ip := range ing.Players {
		if ip.Team10p == "blue" {
			hasBlue = true
		} else if ip.Team10p == "red" {
			hasRed = true
		}
	}
	if activeCnt > 5 || (ing.MatchOutcome == "custom" && hasBlue && hasRed) {
		targetMode = ModeCustom10
	} else if targetMode == ModeCustom10 {
		targetMode = Mode221
	}

	// Collect active Tab 0 hooks whose BOTH players exist in this round's active players.
	// Single-round packages ("只算下一局") are never applied to historical backfills; persistent hooks
	// between returning friends still evaluate cleanly when pulling recent matches.
	roundHooks := make([]SideHook, 0)
	activeRoundByID := make(map[string]bool, len(players))
	for _, p := range players {
		if !p.Excluded {
			activeRoundByID[p.ID] = true
		}
	}
	for _, h := range e.hooks {
		if !h.Active {
			continue
		}
		if (opts.Historical || opts.PreserveLiveSetup) && h.SingleRound {
			continue
		}
		if activeRoundByID[h.PlayerAID] && activeRoundByID[h.PlayerBID] {
			roundHooks = append(roundHooks, h)
		}
	}

	// Save Tab 0 live state, compute round cleanly, then restore Tab 0 live state completely untouched!
	savedMode := e.mode
	savedPlayers := append([]Player(nil), e.players...)
	savedGroups := cloneGroupsSlice(e.groups)
	savedHooks := append([]SideHook(nil), e.hooks...)
	savedLocked := e.groupsLocked
	savedSwapped := e.groupsSwapped

	e.mode = targetMode
	e.players = players
	e.hooks = roundHooks
	usedLiveManualGroups := false
	if opts.UseLiveGroupsIfMatching && savedLocked && savedMode == targetMode {
		playTarget := effectiveMode(targetMode, activeCnt)
		if projected, ok := projectLiveGroupsToRoundPlayers(savedGroups, savedPlayers, players, playTarget); ok && e.groupsValidForLocked(projected) {
			e.groups = projected
			usedLiveManualGroups = true
		}
	}
	if !usedLiveManualGroups {
		e.buildDefaultGroupsLocked(false)
	}

	rr := e.buildSettledRoundLocked(ing.GameID, queueName, ing.GameDurationSec, inputs, bannedByPlayerID, allBanned, excludedNames)
	if usedLiveManualGroups {
		rr.GroupsCustomized = true
	}
	rr.ExcludedPlayers = excludedPlayers
	rr.CrewSummary = strings.TrimSpace(opts.CrewSummary)
	rr.CrewSource = strings.TrimSpace(opts.CrewSource)
	e.stampRoundPlayedAtLocked(&rr, opts.PlayedAtMs, opts.Historical)
	rr.ReportText = formatRoundReport(rr)

	e.mode = savedMode
	e.players = savedPlayers
	e.groups = savedGroups
	e.hooks = savedHooks
	e.groupsLocked = savedLocked
	e.groupsSwapped = savedSwapped

	if !opts.Historical {
		e.completeSingleRoundHooksLocked(rr.HookResults)
		if !rr.IsRemake && !opts.PreserveLiveSetup && decoupledRoundMatchesLiveTab0(e.players, ing.Players) {
			for i := range e.players {
				e.players[i].Floor = 0
			}
			if e.mode == Mode221 && e.groupsLocked {
				e.groupsLocked = false
			}
			e.groups = normalizeGroupsForMode(e.groups, e.playModeLocked(), e.activePlayersLocked(), e.groupsLocked)
		}
	}
	wasEmpty := len(e.history) == 0
	e.history = append(e.history, rr)
	e.nightEmptied = false
	e.activeRoundID = rr.ID
	e.syncSessionTimestampsLocked()
	if opts.Historical && wasEmpty && rr.SessionDate < e.todayDateStr() {
		// User intentionally imported a past match/table: don't immediately nag with "昨日遗留记录".
		e.overnightDismissedDate = e.todayDateStr()
	}
	e.persistLocked()
	cp := cloneRoundResult(rr)
	return &cp, nil
}

func firstPositiveIntLocal(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func firstNonEmptyLocal(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func buildExcludedSettledPlayerFromIngest(ip cloud.MatchIngestPlayer, idx int) SettledPlayer {
	name := strings.TrimSpace(ip.SummonerName)
	if hashIdx := strings.Index(name, "#"); hashIdx > 0 {
		name = strings.TrimSpace(name[:hashIdx])
	}
	if name == "" {
		if champ := strings.TrimSpace(ip.ChampionName); champ != "" {
			name = fmt.Sprintf("路人(%s)", champ)
		} else {
			name = fmt.Sprintf("路人%d", idx+1)
		}
	}
	puuid := lcu.CleanPUUID(ip.PUUID)
	id := puuid
	if id == "" {
		id = fmt.Sprintf("ing_%d_%s", idx+1, normName(name))
	}
	var exBanned []cloud.BannedAugmentHit
	for _, aid := range ip.Augments {
		if info, ok := lcu.BannedHextechAugments[aid]; ok {
			exBanned = append(exBanned, cloud.BannedAugmentHit{
				SummonerName: name,
				PUUID:        puuid,
				AugmentID:    aid,
				CNName:       info.CNName,
			})
		}
	}
	tid := 0
	if ip.Team10p == "blue" {
		tid = 100
	} else if ip.Team10p == "red" {
		tid = 200
	}
	return SettledPlayer{
		PlayerID:        id,
		PUUID:           puuid,
		Name:            name,
		GameName:        name,
		ProfileIconID:   ip.ProfileIconID,
		AvatarColor:     avatarPalette[idx%len(avatarPalette)],
		TeamID:          tid,
		Floor:           ip.Floor,
		ChampionID:      ip.ChampionID,
		ChampionName:    ip.ChampionName,
		RawDamage:       ip.Damage,
		PersonalFactor:  DefaultFactor,
		GroupMultiplier: 1,
		EffectivePct:    int(DefaultFactor),
		ScoredDamage:    ComputeScoredDamage(ip.Damage, DefaultFactor, 1),
		Kills:           ip.Kills,
		Deaths:          ip.Deaths,
		Assists:         ip.Assists,
		BannedAugments:  exBanned,
	}
}

// matchRosterToIngest maps roster players onto ingPlayers by PUUID -> Exact Riot ID -> Normalized Name.
// Pass 4 index fallback is ONLY enabled when allowIndexFallback is true (manual offline rosters).
func matchRosterToIngest(roster []Player, ingPlayers []cloud.MatchIngestPlayer, allowIndexFallback bool) (map[string]cloud.MatchIngestPlayer, map[int]bool) {
	matchedByPlayerID := make(map[string]cloud.MatchIngestPlayer, len(ingPlayers))
	usedIngestIdx := make(map[int]bool, len(ingPlayers))

	// Pass 1: PUUID match
	for _, p := range roster {
		if p.PUUID == "" {
			continue
		}
		for idx, ip := range ingPlayers {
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
	// Pass 2: Exact full Riot ID (gameName#tagLine) match against GameName or Name before stripped gameName
	for _, p := range roster {
		if _, ok := matchedByPlayerID[p.ID]; ok {
			continue
		}
		candidates := make([]string, 0, 4)
		addCand := func(base string) {
			b := strings.ToLower(strings.TrimSpace(base))
			if b == "" {
				return
			}
			candidates = append(candidates, b)
			if p.TagLine != "" && !strings.Contains(b, "#") {
				candidates = append(candidates, strings.ToLower(strings.TrimSpace(base+"#"+p.TagLine)))
			}
		}
		addCand(p.GameName)
		addCand(p.Name)
		if len(candidates) == 0 {
			continue
		}
		for idx, ip := range ingPlayers {
			if usedIngestIdx[idx] || puuidConflicts(p.PUUID, ip.PUUID) || tagLineConflicts(ip.SummonerName, p.TagLine) {
				continue
			}
			exactIP := strings.ToLower(strings.TrimSpace(ip.SummonerName))
			if exactIP == "" {
				continue
			}
			hit := false
			for _, c := range candidates {
				if exactIP == c {
					hit = true
					break
				}
			}
			if hit {
				matchedByPlayerID[p.ID] = ip
				usedIngestIdx[idx] = true
				break
			}
		}
	}
	// Pass 3: Normalized summoner name match (GameName preferred, then Name; PUUID & TagLine strict)
	for _, p := range roster {
		if _, ok := matchedByPlayerID[p.ID]; ok {
			continue
		}
		nkGame := normName(p.GameName)
		nkName := normName(p.Name)
		for idx, ip := range ingPlayers {
			if usedIngestIdx[idx] || puuidConflicts(p.PUUID, ip.PUUID) || tagLineConflicts(ip.SummonerName, p.TagLine) {
				continue
			}
			ipNorm := normName(ip.SummonerName)
			if ipNorm != "" && ((nkGame != "" && ipNorm == nkGame) || (nkName != "" && ipNorm == nkName)) {
				matchedByPlayerID[p.ID] = ip
				usedIngestIdx[idx] = true
				break
			}
		}
	}
	// Pass 4: Index order fallback STRICTLY for manual offline rosters (never LCU / historical)
	if allowIndexFallback {
		for _, p := range roster {
			if p.Excluded {
				continue
			}
			if _, ok := matchedByPlayerID[p.ID]; ok {
				continue
			}
			for idx, ip := range ingPlayers {
				if !usedIngestIdx[idx] {
					matchedByPlayerID[p.ID] = ip
					usedIngestIdx[idx] = true
					break
				}
			}
		}
	}
	return matchedByPlayerID, usedIngestIdx
}

// liveActiveRosterMatchesIngest verifies that every active player in the live LCU lobby
// actually appears in ingPlayers by PUUID/Name (no Pass 4 guessing).
func liveActiveRosterMatchesIngest(roster []Player, ingPlayers []cloud.MatchIngestPlayer) bool {
	matched, _ := matchRosterToIngest(roster, ingPlayers, false)
	activeCnt := 0
	for _, p := range roster {
		if p.Excluded {
			continue
		}
		activeCnt++
		if _, ok := matched[p.ID]; !ok {
			return false
		}
	}
	return activeCnt >= 2
}

// decoupledRoundMatchesLiveTab0 reports whether a decoupled non-historical settlement actually
// belongs to Tab 0's current active roster and floor layout (so stale floors & 212 shuffle locks
// can be cleared), rather than a delayed earlier match settling after Tab 0 moved to another crew
// or a newer ChampSelect floor arrangement.
func decoupledRoundMatchesLiveTab0(roster []Player, ingPlayers []cloud.MatchIngestPlayer) bool {
	matched, _ := matchRosterToIngest(roster, ingPlayers, false)
	activeCnt := 0
	liveFloorCnt := 0
	ingestFloorCnt := 0
	for _, p := range roster {
		if p.Excluded {
			continue
		}
		activeCnt++
		ip, ok := matched[p.ID]
		if !ok {
			return false
		}
		if p.Floor > 0 {
			liveFloorCnt++
		}
		if ip.Floor > 0 {
			ingestFloorCnt++
		}
		if p.Floor > 0 && ip.Floor > 0 && p.Floor != ip.Floor {
			return false
		}
	}
	// If Tab 0 already has live ChampSelect floors (>=2 active players) while the settling ingest
	// carries no floor info at all (e.g. delayed match launched mid-game), treat Tab 0 as belonging
	// to a newer ChampSelect rather than wiping its live floors and manual group lock.
	if liveFloorCnt >= 2 && ingestFloorCnt == 0 {
		return false
	}
	return activeCnt >= 2
}

// liveRosterMissingConfirmedCrew reports whether any confirmed teammate in opts.CrewPUUIDs / opts.CrewNames
// who played in ingPlayers is absent from the live LCU roster (for example, a 5th friend left the post-game
// lobby before EOG finished, shrinking Tab 0 from 5 players to 4). Players explicitly present in roster
// with Excluded=true are already matched by matchRosterToIngest and are NOT treated as missing.
func liveRosterMissingConfirmedCrew(roster []Player, ingPlayers []cloud.MatchIngestPlayer, opts IngestOptions) bool {
	if len(opts.CrewPUUIDs) == 0 && len(opts.CrewNames) == 0 {
		return false
	}
	_, usedIngestIdx := matchRosterToIngest(roster, ingPlayers, false)
	puuidClaimedNames := make(map[string]bool, len(ingPlayers))
	for _, ip := range ingPlayers {
		pu := lcu.CleanPUUID(ip.PUUID)
		if pu != "" && opts.CrewPUUIDs[pu] {
			if nk := normName(ip.SummonerName); nk != "" {
				puuidClaimedNames[nk] = true
			}
		}
	}
	for idx, ip := range ingPlayers {
		if usedIngestIdx[idx] {
			continue
		}
		pu := lcu.CleanPUUID(ip.PUUID)
		if pu != "" && opts.CrewPUUIDs[pu] {
			return true
		}
		if pu == "" || len(opts.CrewPUUIDs) == 0 {
			if nk := normName(ip.SummonerName); nk != "" && opts.CrewNames[nk] && !puuidClaimedNames[nk] {
				return true
			}
		}
	}
	return false
}

func attributeIngestBannedAugments(
	players []Player,
	matchedByPlayerID map[string]cloud.MatchIngestPlayer,
	detected []cloud.BannedAugmentHit,
) (map[string][]cloud.BannedAugmentHit, []cloud.BannedAugmentHit) {
	bannedByPlayerID := make(map[string][]cloud.BannedAugmentHit, len(players))
	bannedSeenByPID := make(map[string]map[int]bool, len(players))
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

	allBanned := make([]cloud.BannedAugmentHit, 0, len(detected))
	allBannedSeen := make(map[string]bool)
	recordAllBanned := func(pid string, hit cloud.BannedAugmentHit) {
		key := fmt.Sprintf("%s:%d", pid, hit.AugmentID)
		if !allBannedSeen[key] {
			allBannedSeen[key] = true
			allBanned = append(allBanned, hit)
		}
	}
	for _, p := range players {
		if p.Excluded {
			continue
		}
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

	for _, b := range detected {
		targetPID := ""
		targetExcluded := false
		bPUUID := lcu.CleanPUUID(b.PUUID)
		if bPUUID != "" {
			for _, p := range players {
				if p.PUUID != "" && p.PUUID == bPUUID {
					targetPID = p.ID
					targetExcluded = p.Excluded
					break
				}
			}
		}
		if targetPID == "" {
			bExact := strings.ToLower(strings.TrimSpace(b.SummonerName))
			if bExact != "" {
				for _, p := range players {
					if puuidConflicts(bPUUID, p.PUUID) || tagLineConflicts(b.SummonerName, p.TagLine) {
						continue
					}
					ip := matchedByPlayerID[p.ID]
					if strings.ToLower(strings.TrimSpace(ip.SummonerName)) == bExact ||
						strings.ToLower(strings.TrimSpace(p.GameName)) == bExact ||
						strings.ToLower(strings.TrimSpace(p.Name)) == bExact ||
						(p.TagLine != "" && (strings.ToLower(strings.TrimSpace(p.GameName+"#"+p.TagLine)) == bExact || strings.ToLower(strings.TrimSpace(p.Name+"#"+p.TagLine)) == bExact)) {
						targetPID = p.ID
						targetExcluded = p.Excluded
						break
					}
				}
			}
		}
		if targetPID == "" {
			bnk := normName(b.SummonerName)
			if bnk != "" {
				var matchedPlayers []Player
				for _, p := range players {
					if puuidConflicts(bPUUID, p.PUUID) || tagLineConflicts(b.SummonerName, p.TagLine) {
						continue
					}
					if (p.GameName != "" && normName(p.GameName) == bnk) || normName(p.Name) == bnk {
						matchedPlayers = append(matchedPlayers, p)
					}
				}
				if len(matchedPlayers) == 1 {
					targetPID = matchedPlayers[0].ID
					targetExcluded = matchedPlayers[0].Excluded
				}
			}
		}
		if targetExcluded {
			continue
		}
		if targetPID != "" {
			hitCopy := b
			for _, p := range players {
				if p.ID == targetPID {
					hitCopy.SummonerName = p.Name
					break
				}
			}
			addBannedForPlayer(targetPID, hitCopy)
			recordAllBanned(targetPID, hitCopy)
		} else {
			recordAllBanned("unmatched:"+b.SummonerName, b)
		}
	}
	return bannedByPlayerID, allBanned
}

func (e *Engine) completeSingleRoundHooksLocked(settled []SettledHook) {
	if len(settled) == 0 || len(e.hooks) == 0 {
		return
	}
	doneIDs := make(map[string]bool)
	for _, sh := range settled {
		if sh.SingleRound && sh.HookID != "" {
			doneIDs[sh.HookID] = true
		}
	}
	if len(doneIDs) == 0 {
		return
	}
	for i := range e.hooks {
		if e.hooks[i].SingleRound && doneIDs[e.hooks[i].ID] {
			e.hooks[i].Active = false
		}
	}
}

func (e *Engine) isUntouchedDefaultSlotRosterLocked() bool {
	if e.rosterSource != "manual" || e.groupsLocked || len(e.hooks) > 0 {
		return false
	}
	if len(e.players) == 0 {
		return true
	}
	for i, p := range e.players {
		if !strings.HasPrefix(p.ID, "slot_") {
			return false
		}
		if p.CustomName != "" || p.Excluded || p.Factor != DefaultFactor {
			return false
		}
		if strings.TrimSpace(p.Name) != fmt.Sprintf("%d号玩家", i+1) {
			return false
		}
	}
	return true
}

// SettleManual settles a round from manual UI input (or records a manual remake void).
func (e *Engine) SettleManual(in ManualSettleInput) (*RoundResult, error) {
	if in.Mode != "" && in.Mode != Mode221 && in.Mode != Mode22 && in.Mode != ModeSolo && in.Mode != ModeCustom10 {
		return nil, fmt.Errorf("不支持的对局模式: %s", in.Mode)
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.activePlayersLocked()) == 0 {
		return nil, fmt.Errorf("当前参战名单为空，无法结算")
	}

	matchManualInputs := func() (map[string]ManualSettlePlayer, int) {
		m := make(map[string]ManualSettlePlayer, len(in.Players))
		for _, mp := range in.Players {
			if mp.PlayerID != "" {
				m[mp.PlayerID] = mp
			} else if mp.Name != "" {
				for _, p := range e.players {
					if normName(p.Name) == normName(mp.Name) || (p.GameName != "" && normName(p.GameName) == normName(mp.Name)) {
						m[p.ID] = mp
						break
					}
				}
			}
		}
		total := 0
		for _, p := range e.activePlayersLocked() {
			if mp, ok := m[p.ID]; ok && mp.RawDamage > 0 {
				total += mp.RawDamage
			}
		}
		return m, total
	}

	var inputs map[string]ManualSettlePlayer
	if !in.IsRemake {
		var totalCheck int
		inputs, totalCheck = matchManualInputs()
		if totalCheck == 0 && in.Mode == ModeCustom10 && len(e.players) < 6 && e.rosterSource == "manual" {
			// Allow damage targeting ONLY the exact prospective slot_{len+1}..slot_10 entries
			// that applyModeLocked(ModeCustom10) will create, rejecting bogus IDs like slot_999.
			prospectiveIDs := make(map[string]bool, 10-len(e.players))
			prospectiveNames := make(map[string]bool, 10-len(e.players))
			for idx := len(e.players); idx < 10; idx++ {
				prospectiveIDs[fmt.Sprintf("slot_%d", idx+1)] = true
				prospectiveNames[normName(fmt.Sprintf("%d号玩家", idx+1))] = true
			}
			for _, mp := range in.Players {
				if mp.RawDamage <= 0 {
					continue
				}
				if mp.PlayerID != "" {
					if prospectiveIDs[mp.PlayerID] {
						totalCheck += mp.RawDamage
					}
				} else if mp.Name != "" && prospectiveNames[normName(mp.Name)] {
					totalCheck += mp.RawDamage
				}
			}
		}
		if totalCheck == 0 {
			return nil, fmt.Errorf("请至少录入一位参战召唤师的对英雄伤害后再结算")
		}
	}

	e.rollNightIfNeededLocked()
	if in.Mode != "" && in.Mode != e.mode {
		e.applyModeLocked(in.Mode)
		if !in.IsRemake {
			var postTotal int
			inputs, postTotal = matchManualInputs()
			if postTotal == 0 {
				return nil, fmt.Errorf("请至少录入一位参战召唤师的对英雄伤害后再结算")
			}
		}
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
		cp := cloneRoundResult(rr)
		return &cp, nil
	}

	rr := e.buildSettledRoundLocked("", queueName, dur, inputs, nil, nil, nil)
	if e.groupsLocked && !e.groupsFollowFloorsLocked() && rr.Mode != ModeSolo {
		rr.GroupsCustomized = true
	}
	e.completeSingleRoundHooksLocked(rr.HookResults)
	e.history = append(e.history, rr)
	e.nightEmptied = false
	e.activeRoundID = rr.ID
	e.sessionDate = e.todayDateStr()
	e.lastRoundAt = rr.CreatedAt
	e.persistLocked()
	cp := cloneRoundResult(rr)
	return &cp, nil
}

// RecomputeRound recalculates an already-settled round under a chosen mode (2+2+1 / 2+2 / solo / custom10)
// while preserving its exact raw damages, champions, KDA, banned augments, and historical factors.
// When syncLiveMode is true, the engine's active mode on Tab 0 also updates to match.
// When syncCurrentHooks is true, active side hooks ("把挂/单挑") currently configured on Tab 0 are applied.
func (e *Engine) RecomputeRound(roundID string, mode Mode, syncLiveMode bool, syncCurrentHooks bool) (*RoundResult, error) {
	if mode != Mode221 && mode != Mode22 && mode != ModeSolo && mode != ModeCustom10 {
		return nil, fmt.Errorf("不支持的对局模式: %s", mode)
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	targetID := strings.TrimSpace(roundID)
	if targetID == "" {
		targetID = e.activeRoundID
	}
	rIdx := -1
	for i := range e.history {
		if e.history[i].ID == targetID {
			rIdx = i
			break
		}
	}
	if rIdx < 0 && len(e.history) > 0 {
		rIdx = len(e.history) - 1
	}
	if rIdx < 0 {
		return nil, fmt.Errorf("当前没有可重新结算的对局")
	}

	orig := e.history[rIdx]
	origLiveMode := e.mode
	origLiveGroups := cloneGroupsSlice(e.groups)
	origLiveLocked := e.groupsLocked
	origLiveSwapped := e.groupsSwapped
	if syncLiveMode && e.mode != mode {
		e.mode = mode
		e.groupsLocked = false
		e.buildDefaultGroupsLocked(false)
	}
	if orig.IsRemake {
		orig.Mode = mode
		e.history[rIdx] = orig
		e.persistLocked()
		cp := cloneRoundResult(orig)
		return &cp, nil
	}

	// Collect all round participants, raw inputs, historical factors, and banned augments
	inputs := make(map[string]ManualSettlePlayer, len(orig.RawInputs)+10)
	for k, v := range orig.RawInputs {
		inputs[k] = v
	}
	roundPlayers := make([]Player, 0, 10)
	seenPID := make(map[string]bool, 10)
	liveByID := make(map[string]Player, len(e.players))
	for _, p := range e.players {
		liveByID[p.ID] = p
	}
	bannedByPID := make(map[string][]cloud.BannedAugmentHit)
	allBanned := make([]cloud.BannedAugmentHit, 0, len(orig.BannedAugments))
	bannedSeen := make(map[string]bool)

	collectPlayer := func(sp SettledPlayer, teamID int) {
		if seenPID[sp.PlayerID] {
			return
		}
		seenPID[sp.PlayerID] = true
		if _, exists := inputs[sp.PlayerID]; !exists {
			inputs[sp.PlayerID] = ManualSettlePlayer{
				PlayerID:     sp.PlayerID,
				Name:         sp.Name,
				ChampionID:   sp.ChampionID,
				ChampionName: sp.ChampionName,
				RawDamage:    sp.RawDamage,
				Kills:        sp.Kills,
				Deaths:       sp.Deaths,
				Assists:      sp.Assists,
			}
		}
		if len(sp.BannedAugments) > 0 {
			bannedByPID[sp.PlayerID] = append([]cloud.BannedAugmentHit(nil), sp.BannedAugments...)
			for _, b := range sp.BannedAugments {
				k := fmt.Sprintf("%s:%d", sp.PlayerID, b.AugmentID)
				if !bannedSeen[k] {
					bannedSeen[k] = true
					allBanned = append(allBanned, b)
				}
			}
		}
		if lp, ok := liveByID[sp.PlayerID]; ok && !lp.Excluded {
			cp := lp
			cp.Floor = sp.Floor
			if sp.PersonalFactor > 0 {
				cp.Factor = clampFactor(sp.PersonalFactor)
			}
			if teamID != 0 {
				cp.TeamID = teamID
			}
			roundPlayers = append(roundPlayers, cp)
		} else {
			f := sp.PersonalFactor
			if f <= 0 {
				f = DefaultFactor
			}
			spPUUID := lcu.CleanPUUID(sp.PUUID)
			if spPUUID == "" && isLikelyPUUID(sp.PlayerID) {
				spPUUID = lcu.CleanPUUID(sp.PlayerID)
			}
			gName := sp.GameName
			if gName == "" {
				gName = sp.Name
			}
			roundPlayers = append(roundPlayers, Player{
				ID:            sp.PlayerID,
				PUUID:         spPUUID,
				Name:          sp.Name,
				GameName:      gName,
				ProfileIconID: sp.ProfileIconID,
				ChampionID:    sp.ChampionID,
				ChampionName:  sp.ChampionName,
				TeamID:        teamID,
				Floor:         sp.Floor,
				Factor:        clampFactor(f),
				AvatarColor:   sp.AvatarColor,
			})
		}
	}
	for _, g := range orig.Groups {
		baseTID := 0
		if g.ID == "BLUE" {
			baseTID = 100
		} else if g.ID == "RED" {
			baseTID = 200
		}
		for _, sp := range g.Players {
			pTID := baseTID
			if pTID == 0 {
				pTID = sp.TeamID
			}
			collectPlayer(sp, pTID)
		}
	}
	for _, sp := range orig.OutsidePlayers {
		collectPlayer(sp, sp.TeamID)
	}
	if len(roundPlayers) == 0 {
		return nil, fmt.Errorf("本局没有可重新结算的玩家数据")
	}

	// Determine hooks to evaluate
	var evalHooks []SideHook
	if syncCurrentHooks {
		evalHooks = append([]SideHook(nil), e.hooks...)
		// Keep any already-settled single-round hook for this round if still present in e.hooks as inactive
		settledSingle := make(map[string]bool)
		for _, hk := range orig.HookResults {
			if hk.SingleRound && hk.HookID != "" {
				settledSingle[hk.HookID] = true
			}
		}
		for i := range evalHooks {
			if settledSingle[evalHooks[i].ID] {
				evalHooks[i].Active = true
			}
		}
	} else {
		evalHooks = make([]SideHook, 0, len(orig.HookResults))
		for _, hk := range orig.HookResults {
			if !seenPID[hk.PlayerAID] || !seenPID[hk.PlayerBID] {
				continue
			}
			evalHooks = append(evalHooks, SideHook{
				ID:                hk.HookID,
				PlayerAID:         hk.PlayerAID,
				PlayerBID:         hk.PlayerBID,
				RatioA:            hk.RatioA,
				RatioB:            hk.RatioB,
				UsePersonalFactor: hk.UsePersonalFactor,
				SingleRound:       hk.SingleRound,
				Active:            true,
				Note:              hk.Note,
			})
		}
	}

	// Save live engine state, compute recomputed round cleanly, then restore live engine state
	savedMode := e.mode
	savedPlayers := append([]Player(nil), e.players...)
	savedGroups := cloneGroupsSlice(e.groups)
	savedHooks := append([]SideHook(nil), e.hooks...)
	savedSwapped := e.groupsSwapped

	e.mode = mode
	e.players = roundPlayers
	e.hooks = evalHooks
	// If live groups were intentionally customized (locked or manually swapped on a floorless lobby),
	// match the target mode, and cover the round's active players (exact or clean projection), reuse
	// and normalize them so host's custom draw/swap on Tab 0 is applied without ever leaking an
	// unrelated unlocked ChampSelect seating or stale floor subtitles onto an older floorless round.
	activeSaved := make([]Player, 0, len(savedPlayers))
	for _, sp := range savedPlayers {
		if !sp.Excluded {
			activeSaved = append(activeSaved, sp)
		}
	}
	playTarget := effectiveMode(mode, len(roundPlayers))
	rebuiltCustomized := false
	hasOwnFloors := completeFloors(roundPlayers)
	hasOwnBlue, hasOwnRed := false, false
	for _, rp := range roundPlayers {
		if rp.TeamID == 100 {
			hasOwnBlue = true
		} else if rp.TeamID == 200 {
			hasOwnRed = true
		}
	}
	hasOwnTeams := hasOwnBlue && hasOwnRed
	origSameModeLayout := layoutOfRound(orig)
	origLiveCanBorrow := (origLiveLocked || (!completeFloors(activeSaved) && origLiveSwapped)) && origLiveMode == mode && mode != ModeSolo
	if mode == orig.Mode && mode != ModeSolo && len(origSameModeLayout) > 0 && e.groupsValidForLocked(origSameModeLayout) && groupsFitMode(origSameModeLayout, playTarget) {
		// Staying in the same mode (e.g. reapplying hooks or re-clicking current mode):
		// always preserve this round's own layout (customized or floor-ordered) instead of
		// overwriting it with Tab 0's unrelated live lobby groups.
		e.groups = normalizeGroupsForMode(origSameModeLayout, playTarget, roundPlayers, orig.GroupsCustomized)
		rebuiltCustomized = orig.GroupsCustomized
	} else if hasOwnFloors && (playTarget == Mode221 || playTarget == Mode22) {
		// Switching modes on a round that carries its own captured 1F-5F ChampSelect floors:
		// seat it faithfully from THIS round's captured floors rather than Tab 0's lobby order.
		e.buildDefaultGroupsLocked(false)
		rebuiltCustomized = false
	} else if hasOwnTeams && playTarget == ModeCustom10 {
		// Switching back to custom10 on a round that carries its own historical Blue/Red teams:
		// restore THIS round's Blue/Red sides rather than borrowing Tab 0's unrelated live custom teams.
		e.buildDefaultGroupsLocked(false)
		rebuiltCustomized = false
	} else if origLiveCanBorrow && samePlayerIDSet(activeSaved, roundPlayers) && e.groupsValidForLocked(origLiveGroups) && groupsFitMode(origLiveGroups, playTarget) {
		rebuiltCustomized = !groupsFollowFloorsSlice(origLiveGroups, roundPlayers) && mode != ModeSolo
		e.groups = normalizeGroupsForMode(origLiveGroups, playTarget, roundPlayers, rebuiltCustomized)
	} else if origLiveCanBorrow && len(origLiveGroups) > 0 {
		projected := projectGroupsToPlayers(origLiveGroups, roundPlayers, playTarget)
		if len(projected) > 0 && e.groupsValidForLocked(projected) && groupsFitMode(projected, playTarget) {
			rebuiltCustomized = !groupsFollowFloorsSlice(projected, roundPlayers) && mode != ModeSolo
			e.groups = normalizeGroupsForMode(projected, playTarget, roundPlayers, rebuiltCustomized)
		} else {
			e.buildDefaultGroupsLocked(false)
		}
	} else {
		e.buildDefaultGroupsLocked(false)
	}

	rebuilt := e.buildSettledRoundLocked(orig.GameID, orig.QueueName, orig.DurationSec, inputs, bannedByPID, allBanned, orig.ExcludedNames)
	rebuilt.ID = orig.ID
	rebuilt.RoundNumber = orig.RoundNumber
	rebuilt.CreatedAt = orig.CreatedAt
	rebuilt.PlayedAtMs = orig.PlayedAtMs
	rebuilt.SessionDate = orig.SessionDate
	rebuilt.FloorsKnown = hasOwnFloors
	rebuilt.GroupsCustomized = rebuiltCustomized
	rebuilt.ExcludedPlayers = append([]SettledPlayer(nil), orig.ExcludedPlayers...)
	origPicked := orig.PickedMode
	if origPicked == "" {
		origPicked = orig.Mode
	}
	if mode == origPicked {
		rebuilt.LayoutsBeforeExclude = cloneLayouts(orig.LayoutsBeforeExclude)
	}
	rebuilt.CrewSummary = orig.CrewSummary
	rebuilt.CrewSource = orig.CrewSource
	rebuilt.ReportText = formatRoundReport(rebuilt)
	e.history[rIdx] = rebuilt
	e.activeRoundID = rebuilt.ID

	e.mode = savedMode
	e.players = savedPlayers
	e.groups = savedGroups
	e.hooks = savedHooks
	e.groupsSwapped = savedSwapped
	if syncCurrentHooks {
		e.completeSingleRoundHooksLocked(rebuilt.HookResults)
	}

	e.persistLocked()
	cp := cloneRoundResult(rebuilt)
	return &cp, nil
}

// RoundByGameID returns a copy of the settled round with matching gameID (if any).
func (e *Engine) RoundByGameID(gameID string) *RoundResult {
	if strings.TrimSpace(gameID) == "" {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for i := len(e.history) - 1; i >= 0; i-- {
		if e.history[i].GameID == gameID {
			cp := cloneRoundResult(e.history[i])
			return &cp
		}
	}
	return nil
}

// ExcludePlayerFromRound marks a player in the specified (or active) settled round as a random
// stranger ("路人不算") and immediately recomputes that round without the player, faithfully
// preserving the round's historical roster, group assignments, personal factors, and hooks.
// Completely decoupled from Tab 0: NEVER mutates Tab 0's live lobby, locked groups, or active vote,
// and is never blocked by Tab 0's live player count.
func (e *Engine) ExcludePlayerFromRound(roundID, playerID string) (*RoundResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Find target round to recompute (explicit roundID must match; empty defaults to activeRoundID or latest)
	explicitID := strings.TrimSpace(roundID)
	targetID := explicitID
	if targetID == "" {
		targetID = e.activeRoundID
	}
	rIdx := -1
	for i := range e.history {
		if e.history[i].ID == targetID {
			rIdx = i
			break
		}
	}
	if rIdx < 0 && explicitID == "" && len(e.history) > 0 {
		rIdx = len(e.history) - 1
	}
	if rIdx < 0 {
		return nil, fmt.Errorf("未找到对应的对局记录")
	}

	orig := e.history[rIdx]
	if orig.IsRemake {
		return nil, fmt.Errorf("重开作废局无需排除玩家")
	}

	var foundInOrig *SettledPlayer
	origDistinctCount := 0
	seen := make(map[string]bool, 10)
	scan := func(sp SettledPlayer) {
		if seen[sp.PlayerID] {
			return
		}
		seen[sp.PlayerID] = true
		origDistinctCount++
		if sp.PlayerID == playerID || (sp.PUUID != "" && sp.PUUID == playerID) {
			cp := sp
			foundInOrig = &cp
		}
	}
	for _, g := range orig.Groups {
		for _, sp := range g.Players {
			scan(sp)
		}
	}
	for _, sp := range orig.OutsidePlayers {
		scan(sp)
	}

	if foundInOrig == nil {
		return nil, fmt.Errorf("该玩家不在本局参战名单中")
	}
	if origDistinctCount-1 < 2 {
		return nil, fmt.Errorf("至少需要保留 2 位参战玩家，无法继续排除")
	}
	excludedPID := foundInOrig.PlayerID

	excludedDisplayName := foundInOrig.Name
	puuid := lcu.CleanPUUID(foundInOrig.PUUID)
	if puuid == "" && isLikelyPUUID(foundInOrig.PlayerID) {
		puuid = lcu.CleanPUUID(foundInOrig.PlayerID)
	}
	gName := foundInOrig.GameName
	if gName == "" {
		gName = foundInOrig.Name
	}
	e.rememberExcludedLocked(Player{
		ID:       foundInOrig.PlayerID,
		PUUID:    puuid,
		Name:     foundInOrig.Name,
		GameName: gName,
		Excluded: true,
	})

	// Reconstruct remaining participants, raw inputs, historical factors, and banned augments directly from orig
	// so excluding a player works cleanly for BOTH the live roster and any historical round with different teammates.
	inputs := make(map[string]ManualSettlePlayer, len(orig.RawInputs)+10)
	for k, v := range orig.RawInputs {
		inputs[k] = v
	}
	liveByID := make(map[string]Player, len(e.players))
	for _, p := range e.players {
		liveByID[p.ID] = p
	}
	roundPlayers := make([]Player, 0, origDistinctCount)
	remainingIDs := make(map[string]bool, origDistinctCount)
	bannedByPID := make(map[string][]cloud.BannedAugmentHit)
	allBanned := make([]cloud.BannedAugmentHit, 0, len(orig.BannedAugments))
	bannedSeen := make(map[string]bool)

	collectRemaining := func(sp SettledPlayer, teamID int) {
		if sp.PlayerID == excludedPID || remainingIDs[sp.PlayerID] {
			return
		}
		remainingIDs[sp.PlayerID] = true
		if _, exists := inputs[sp.PlayerID]; !exists {
			inputs[sp.PlayerID] = ManualSettlePlayer{
				PlayerID:     sp.PlayerID,
				Name:         sp.Name,
				ChampionID:   sp.ChampionID,
				ChampionName: sp.ChampionName,
				RawDamage:    sp.RawDamage,
				Kills:        sp.Kills,
				Deaths:       sp.Deaths,
				Assists:      sp.Assists,
			}
		}
		if len(sp.BannedAugments) > 0 {
			bannedByPID[sp.PlayerID] = append([]cloud.BannedAugmentHit(nil), sp.BannedAugments...)
			for _, b := range sp.BannedAugments {
				k := fmt.Sprintf("%s:%d", sp.PlayerID, b.AugmentID)
				if !bannedSeen[k] {
					bannedSeen[k] = true
					allBanned = append(allBanned, b)
				}
			}
		}
		if lp, ok := liveByID[sp.PlayerID]; ok {
			cp := lp
			cp.Excluded = false
			cp.Floor = sp.Floor
			if sp.PersonalFactor > 0 {
				cp.Factor = clampFactor(sp.PersonalFactor)
			}
			if teamID != 0 {
				cp.TeamID = teamID
			}
			roundPlayers = append(roundPlayers, cp)
		} else {
			f := sp.PersonalFactor
			if f <= 0 {
				f = DefaultFactor
			}
			puuid := lcu.CleanPUUID(sp.PUUID)
			if puuid == "" && isLikelyPUUID(sp.PlayerID) {
				puuid = lcu.CleanPUUID(sp.PlayerID)
			}
			gName := sp.GameName
			if gName == "" {
				gName = sp.Name
			}
			roundPlayers = append(roundPlayers, Player{
				ID:            sp.PlayerID,
				PUUID:         puuid,
				Name:          sp.Name,
				GameName:      gName,
				ProfileIconID: sp.ProfileIconID,
				ChampionID:    sp.ChampionID,
				ChampionName:  sp.ChampionName,
				TeamID:        teamID,
				Floor:         sp.Floor,
				Factor:        clampFactor(f),
				AvatarColor:   sp.AvatarColor,
			})
		}
	}
	for _, g := range orig.Groups {
		baseTID := 0
		if g.ID == "BLUE" {
			baseTID = 100
		} else if g.ID == "RED" {
			baseTID = 200
		}
		for _, sp := range g.Players {
			pTID := baseTID
			if pTID == 0 {
				pTID = sp.TeamID
			}
			collectRemaining(sp, pTID)
		}
	}
	for _, sp := range orig.OutsidePlayers {
		collectRemaining(sp, sp.TeamID)
	}

	// Reconstruct the round's historical groups minus the excluded player
	histMode := orig.PickedMode
	if histMode == "" {
		histMode = orig.Mode
	}
	if histMode == "" {
		histMode = e.mode
	}
	origGroups := make([]Group, 0, len(orig.Groups)+1)
	for _, sg := range orig.Groups {
		pids := make([]string, 0, len(sg.Players))
		for _, sp := range sg.Players {
			if remainingIDs[sp.PlayerID] {
				pids = append(pids, sp.PlayerID)
			}
		}
		if len(pids) > 0 {
			origGroups = append(origGroups, Group{
				ID:         sg.ID,
				Label:      sg.Label,
				Subtitle:   sg.Subtitle,
				Multiplier: sg.Multiplier,
				Accent:     sg.Accent,
				PlayerIDs:  pids,
			})
		}
	}
	if len(orig.OutsidePlayers) > 0 {
		outIDs := make([]string, 0, len(orig.OutsidePlayers))
		for _, sp := range orig.OutsidePlayers {
			if remainingIDs[sp.PlayerID] {
				outIDs = append(outIDs, sp.PlayerID)
			}
		}
		if len(outIDs) > 0 {
			origGroups = append(origGroups, Group{
				ID:          "OUT",
				Label:       "场外把挂位",
				Subtitle:    "不计 2+2 主局 · 可独立把挂",
				Multiplier:  1,
				OutsideMain: true,
				PlayerIDs:   outIDs,
			})
		}
	}
	histGroups := normalizeGroupMultipliersAfterRemoval(origGroups, histMode)

	// Reconstruct historical hooks from orig.HookResults (excluding any hook referencing excluded players)
	histHooks := make([]SideHook, 0, len(orig.HookResults))
	for _, hk := range orig.HookResults {
		if !remainingIDs[hk.PlayerAID] || !remainingIDs[hk.PlayerBID] {
			continue
		}
		histHooks = append(histHooks, SideHook{
			ID:                hk.HookID,
			PlayerAID:         hk.PlayerAID,
			PlayerBID:         hk.PlayerBID,
			RatioA:            hk.RatioA,
			RatioB:            hk.RatioB,
			UsePersonalFactor: hk.UsePersonalFactor,
			SingleRound:       hk.SingleRound,
			Active:            true,
			Note:              hk.Note,
		})
	}

	extraExcluded := append([]string(nil), orig.ExcludedNames...)
	if excludedDisplayName != "" {
		extraExcluded = append(extraExcluded, excludedDisplayName)
	}

	// Temporarily apply historical mode, players, groups, and hooks to recompute faithfully
	savedMode := e.mode
	savedPlayers := append([]Player(nil), e.players...)
	savedGroups := cloneGroupsSlice(e.groups)
	savedHooks := append([]SideHook(nil), e.hooks...)
	savedSwapped := e.groupsSwapped

	e.mode = histMode
	e.players = roundPlayers
	if e.groupsValidForLocked(histGroups) {
		e.groups = histGroups
	} else {
		e.buildDefaultGroupsLocked(false)
	}
	e.hooks = histHooks

	rebuilt := e.buildSettledRoundLocked(orig.GameID, orig.QueueName, orig.DurationSec, inputs, bannedByPID, allBanned, extraExcluded)
	rebuilt.ID = orig.ID
	rebuilt.RoundNumber = orig.RoundNumber
	rebuilt.CreatedAt = orig.CreatedAt
	rebuilt.PlayedAtMs = orig.PlayedAtMs
	rebuilt.SessionDate = orig.SessionDate
	rebuilt.CrewSummary = orig.CrewSummary
	rebuilt.CrewSource = orig.CrewSource
	rebuilt.FloorsKnown = completeFloors(roundPlayers)
	rebuilt.GroupsCustomized = orig.GroupsCustomized
	// Preserve previously excluded players + add the newly excluded player with full stats for lossless restore
	nextExcludedPlayers := append([]SettledPlayer(nil), orig.ExcludedPlayers...)
	if foundInOrig != nil {
		alreadyInEx := false
		for _, ep := range nextExcludedPlayers {
			if ep.PlayerID == foundInOrig.PlayerID {
				alreadyInEx = true
				break
			}
		}
		if !alreadyInEx {
			cpEx := *foundInOrig
			if cpEx.PUUID == "" && isLikelyPUUID(cpEx.PlayerID) {
				cpEx.PUUID = lcu.CleanPUUID(cpEx.PlayerID)
			}
			if cpEx.GameName == "" {
				cpEx.GameName = cpEx.Name
			}
			nextExcludedPlayers = append(nextExcludedPlayers, cpEx)
		}
	}
	rebuilt.ExcludedPlayers = nextExcludedPlayers
	rebuilt.LayoutsBeforeExclude = cloneLayouts(orig.LayoutsBeforeExclude)
	if foundInOrig != nil {
		if rebuilt.LayoutsBeforeExclude == nil {
			rebuilt.LayoutsBeforeExclude = make(map[string][]Group, 1)
		}
		rebuilt.LayoutsBeforeExclude[foundInOrig.PlayerID] = layoutOfRound(orig)
	}
	rebuilt.ReportText = formatRoundReport(rebuilt)
	e.history[rIdx] = rebuilt
	e.activeRoundID = rebuilt.ID

	// Restore live engine state
	e.mode = savedMode
	e.players = savedPlayers
	e.groups = savedGroups
	e.hooks = savedHooks
	e.groupsSwapped = savedSwapped

	e.persistLocked()
	cp := cloneRoundResult(rebuilt)
	return &cp, nil
}

func projectGroupsToPlayers(groups []Group, roundPlayers []Player, playMode Mode) []Group {
	keep := make(map[string]bool, len(roundPlayers))
	for _, p := range roundPlayers {
		keep[p.ID] = true
	}
	out := make([]Group, 0, len(groups))
	for _, g := range groups {
		pids := make([]string, 0, len(g.PlayerIDs))
		for _, pid := range g.PlayerIDs {
			if keep[pid] {
				pids = append(pids, pid)
			}
		}
		if len(pids) == 0 {
			continue
		}
		cp := g
		cp.PlayerIDs = pids
		out = append(out, cp)
	}
	return normalizeGroupMultipliersAfterRemoval(out, playMode)
}

func stripPlayerFromGroups(groups []Group, playerID string, mode Mode) []Group {
	out := make([]Group, 0, len(groups))
	for _, g := range groups {
		pids := make([]string, 0, len(g.PlayerIDs))
		for _, pid := range g.PlayerIDs {
			if pid != playerID {
				pids = append(pids, pid)
			}
		}
		if len(pids) == 0 {
			continue
		}
		cp := g
		cp.PlayerIDs = pids
		out = append(out, cp)
	}
	return normalizeGroupMultipliersAfterRemoval(out, mode)
}

func normalizeGroupMultipliersAfterRemoval(groups []Group, mode Mode) []Group {
	if mode != Mode221 || len(groups) == 0 {
		return groups
	}
	maxSize := 0
	for _, g := range groups {
		if g.OutsideMain {
			continue
		}
		if len(g.PlayerIDs) > maxSize {
			maxSize = len(g.PlayerIDs)
		}
	}
	out := make([]Group, len(groups))
	for i, g := range groups {
		cp := g
		if !cp.OutsideMain {
			if maxSize >= 2 && len(cp.PlayerIDs) == 1 {
				cp.Multiplier = 2
				cp.Accent = true
				cp.Subtitle = "单人双倍"
			} else {
				cp.Multiplier = 1
				cp.Accent = false
				if len(cp.PlayerIDs) >= 2 {
					cp.Subtitle = fmt.Sprintf("%d 人小队", len(cp.PlayerIDs))
				} else {
					cp.Subtitle = "1 人小队"
				}
			}
		}
		out[i] = cp
	}
	return out
}

func (e *Engine) recordRemakeLocked(gameID, queueName string, durSec int, reason string) RoundResult {
	roundNum := len(e.history) + 1
	now := e.now().Local()
	rr := RoundResult{
		ID:           e.nextIDLocked(fmt.Sprintf("round_%d", roundNum)),
		RoundNumber:  roundNum,
		GameID:       gameID,
		QueueName:    queueName,
		Mode:         e.playModeLocked(),
		PickedMode:   e.mode,
		DurationSec:  durSec,
		CreatedAt:    now.Format("15:04"),
		PlayedAtMs:   now.UnixMilli(),
		SessionDate:  gameNightDate(now),
		IsRemake:     true,
		RemakeReason: reason,
		ReportText:   fmt.Sprintf("【海克斯大乱斗 · 第 %d 局】重开作废（不计胜场，个人系数保留）", roundNum),
	}
	e.history = append(e.history, rr)
	e.nightEmptied = false
	e.activeRoundID = rr.ID
	e.sessionDate = rr.SessionDate
	e.lastRoundAt = rr.CreatedAt
	return rr
}

func (e *Engine) buildSettledRoundLocked(
	gameID, queueName string,
	durSec int,
	inputs map[string]ManualSettlePlayer,
	bannedByPlayerID map[string][]cloud.BannedAugmentHit,
	allBanned []cloud.BannedAugmentHit,
	extraExcludedNames []string,
) RoundResult {
	mode := e.playModeLocked()
	if !e.groupsValidLocked() || !groupsFitMode(e.groups, mode) {
		e.buildDefaultGroupsLocked(false)
	}
	pMap := make(map[string]Player, len(e.players))
	activeMap := make(map[string]Player, len(e.players))
	excludedSeen := make(map[string]bool)
	excludedNames := make([]string, 0)
	addExcludedName := func(name string) {
		clean := strings.TrimSpace(name)
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if !excludedSeen[key] {
			excludedSeen[key] = true
			excludedNames = append(excludedNames, clean)
		}
	}
	for _, p := range e.players {
		pMap[p.ID] = p
		if p.Excluded {
			addExcludedName(p.Name)
		} else {
			activeMap[p.ID] = p
		}
	}
	for _, n := range extraExcludedNames {
		addExcludedName(n)
	}

	buildSP := func(p Player, mult int) SettledPlayer {
		in := inputs[p.ID]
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
		return SettledPlayer{
			PlayerID:        p.ID,
			PUUID:           p.PUUID,
			Name:            p.Name,
			GameName:        p.GameName,
			ProfileIconID:   p.ProfileIconID,
			AvatarColor:     p.AvatarColor,
			TeamID:          p.TeamID,
			Floor:           p.Floor,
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
		}
	}

	settledGroups := make([]SettledGroup, 0, len(e.groups))
	outsidePlayers := make([]SettledPlayer, 0)
	settledByPID := make(map[string]SettledPlayer, len(activeMap))
	var totalRaw, totalScored int64

	for _, g := range e.groups {
		if len(g.PlayerIDs) == 0 {
			continue
		}
		if g.OutsideMain {
			for _, pid := range g.PlayerIDs {
				p, ok := activeMap[pid]
				if !ok {
					continue
				}
				sp := buildSP(p, 1)
				outsidePlayers = append(outsidePlayers, sp)
				settledByPID[p.ID] = sp
			}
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
			p, ok := activeMap[pid]
			if !ok {
				continue
			}
			sp := buildSP(p, mult)
			sg.Players = append(sg.Players, sp)
			settledByPID[p.ID] = sp
			sg.RawDamage += int64(sp.RawDamage)
			sg.ScoredDamage += sp.ScoredDamage
		}
		if len(sg.Players) == 0 {
			continue
		}
		if mode == ModeSolo && len(sg.Players) == 1 {
			sg.Label = sg.Players[0].Name
			sg.Subtitle = "各自为战"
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

	var topScored, minScored int64
	if len(settledGroups) > 0 {
		topScored = settledGroups[0].ScoredDamage
		minScored = settledGroups[len(settledGroups)-1].ScoredDamage
	}
	winnerLabels := make([]string, 0, 1)
	for i := range settledGroups {
		settledGroups[i].RawBarPct = round1(math.Min(100, settledGroups[i].RawSharePct/scaleMax*100.0))
		settledGroups[i].ScoredBarPct = round1(math.Min(100, settledGroups[i].ScoredSharePct/scaleMax*100.0))
		if len(settledGroups) >= 2 && topScored > 0 && settledGroups[i].ScoredDamage == topScored {
			settledGroups[i].IsWinner = true
			winnerLabels = append(winnerLabels, settledGroups[i].Label)
		}
	}

	// Direct individual ranking table for ModeSolo (个人赛不按分组结算，直接按个人 #1..#N 排行)
	var soloRanking []SettledSoloPlayer
	if mode == ModeSolo && len(settledGroups) > 0 {
		soloRanking = make([]SettledSoloPlayer, 0, len(settledGroups))
		rank := 1
		for i, sg := range settledGroups {
			if len(sg.Players) == 0 {
				continue
			}
			if i > 0 {
				prev := settledGroups[i-1]
				if sg.ScoredDamage != prev.ScoredDamage || sg.RawDamage != prev.RawDamage {
					rank = i + 1
				}
			}
			soloRanking = append(soloRanking, SettledSoloPlayer{
				Rank:           rank,
				IsWinner:       sg.IsWinner,
				IsLast:         len(settledGroups) > 1 && sg.ScoredDamage == minScored && topScored > minScored,
				RawSharePct:    sg.RawSharePct,
				ScoredSharePct: sg.ScoredSharePct,
				RawBarPct:      sg.RawBarPct,
				ScoredBarPct:   sg.ScoredBarPct,
				GapToFirst:     topScored - sg.ScoredDamage,
				Player:         sg.Players[0],
			})
		}
	}

	// Settle all active independent 1v1 side hooks ("把挂") across active players (including outside bench!)
	hookResults := make([]SettledHook, 0, len(e.hooks))
	for _, h := range e.hooks {
		if !h.Active {
			continue
		}
		pA, okA := activeMap[h.PlayerAID]
		pB, okB := activeMap[h.PlayerBID]
		if !okA || !okB {
			continue
		}
		spA, hasA := settledByPID[pA.ID]
		if !hasA {
			spA = buildSP(pA, 1)
		}
		spB, hasB := settledByPID[pB.ID]
		if !hasB {
			spB = buildSP(pB, 1)
		}
		rA := clampHookRatio(h.RatioA)
		rB := clampHookRatio(h.RatioB)
		scoreA := ComputeHookScore(spA.RawDamage, pA.Factor, rA, h.UsePersonalFactor)
		scoreB := ComputeHookScore(spB.RawDamage, pB.Factor, rB, h.UsePersonalFactor)
		cmp := CompareHookScores(spA.RawDamage, pA.Factor, rA, spB.RawDamage, pB.Factor, rB, h.UsePersonalFactor)
		winnerID := "draw"
		winnerName := "平局"
		if cmp > 0 {
			winnerID = pA.ID
			winnerName = pA.Name
		} else if cmp < 0 {
			winnerID = pB.ID
			winnerName = pB.Name
		}
		sh := SettledHook{
			HookID:            h.ID,
			PlayerAID:         pA.ID,
			PlayerAName:       pA.Name,
			PlayerBID:         pB.ID,
			PlayerBName:       pB.Name,
			RatioA:            rA,
			RatioB:            rB,
			RatioLabel:        FormatHookRatio(rA, rB),
			UsePersonalFactor: h.UsePersonalFactor,
			SingleRound:       h.SingleRound,
			RawA:              spA.RawDamage,
			RawB:              spB.RawDamage,
			FactorA:           pA.Factor,
			FactorB:           pB.Factor,
			ScoreA:            scoreA,
			ScoreB:            scoreB,
			WinnerID:          winnerID,
			WinnerName:        winnerName,
			RuleSummary:       BuildHookRuleSummary(pA.Name, pB.Name, rA, rB, h.UsePersonalFactor),
			Note:              h.Note,
		}
		sh.FormulaText = formatSettledHookFormula(sh)
		hookResults = append(hookResults, sh)
	}

	rawInputsCopy := make(map[string]ManualSettlePlayer, len(inputs))
	for k, v := range inputs {
		rawInputsCopy[k] = v
	}

	roundNum := len(e.history) + 1
	now := e.now().Local()
	rr := RoundResult{
		ID:             e.nextIDLocked(fmt.Sprintf("round_%d", roundNum)),
		RoundNumber:    roundNum,
		GameID:         gameID,
		QueueName:      queueName,
		Mode:           mode,
		PickedMode:     e.mode,
		FormulaSummary: e.modeFormulaLocked(),
		DurationSec:    durSec,
		CreatedAt:      now.Format("15:04"),
		PlayedAtMs:     now.UnixMilli(),
		SessionDate:    gameNightDate(now),
		IsRemake:       false,
		ScaleMaxPct:    scaleMax,
		TotalRawDamage: totalRaw,
		TotalScored:    totalScored,
		WinnerLabels:   winnerLabels,
		Groups:         settledGroups,
		SoloRanking:    soloRanking,
		OutsidePlayers: outsidePlayers,
		HookResults:    hookResults,
		ExcludedNames:  excludedNames,
		BannedAugments: allBanned,
		RawInputs:      rawInputsCopy,
		FloorsKnown:    completeFloors(e.activePlayersLocked()),
	}
	e.applyLedgerLocked(&rr)
	return rr
}

func formatSettledHookFormula(hk SettledHook) string {
	sA := FormatRatioNum(hk.RatioA)
	sB := FormatRatioNum(hk.RatioB)
	var left, right string
	if hk.UsePersonalFactor {
		left = fmt.Sprintf("%s %s × %s × %s = %s",
			hk.PlayerAName, formatIntComma(int64(hk.RawA)), FormatFactor(hk.FactorA), sA, formatIntComma(hk.ScoreA))
		right = fmt.Sprintf("%s %s × %s × %s = %s",
			hk.PlayerBName, formatIntComma(int64(hk.RawB)), FormatFactor(hk.FactorB), sB, formatIntComma(hk.ScoreB))
	} else {
		left = fmt.Sprintf("%s %s × %s = %s",
			hk.PlayerAName, formatIntComma(int64(hk.RawA)), sA, formatIntComma(hk.ScoreA))
		right = fmt.Sprintf("%s %s × %s = %s",
			hk.PlayerBName, formatIntComma(int64(hk.RawB)), sB, formatIntComma(hk.ScoreB))
	}
	outcome := "平局"
	if hk.WinnerID != "" && hk.WinnerID != "draw" {
		outcome = hk.WinnerName + " 胜"
	}
	return fmt.Sprintf("%s vs %s → %s", left, right, outcome)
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
	modeLabel := ModeDisplayName(rr.Mode)
	fmt.Fprintf(&b, "【%s · 伤害局第 %d 局 (%s)】\n", rr.QueueName, rr.RoundNumber, modeLabel)
	if rr.FormulaSummary != "" {
		fmt.Fprintf(&b, "计分口径：%s\n", rr.FormulaSummary)
	}
	if rr.Mode == ModeSolo && len(rr.SoloRanking) > 0 {
		if len(rr.WinnerLabels) > 0 {
			fmt.Fprintf(&b, "本局第一：%s（各自为战共 %d 人）\n", strings.Join(rr.WinnerLabels, " / "), len(rr.SoloRanking))
		}
		for _, sr := range rr.SoloRanking {
			p := sr.Player
			mark := fmt.Sprintf("#%d", sr.Rank)
			if sr.IsWinner {
				mark = "🏆 #1"
			}
			ch := ""
			if p.ChampionName != "" {
				ch = "[" + p.ChampionName + "]"
			}
			gap := ""
			if sr.GapToFirst > 0 {
				gap = fmt.Sprintf(" · 距第1差 %s", formatIntComma(sr.GapToFirst))
			}
			fmt.Fprintf(&b, "%s %s%s：原始 %s × %s = %s (%.1f%%%s)\n",
				mark, p.Name, ch, formatIntComma(int64(p.RawDamage)), FormatFactor(p.PersonalFactor),
				formatIntComma(p.ScoredDamage), sr.ScoredSharePct, gap)
		}
	} else {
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
		if len(rr.OutsidePlayers) > 0 {
			parts := make([]string, 0, len(rr.OutsidePlayers))
			for _, op := range rr.OutsidePlayers {
				ch := ""
				if op.ChampionName != "" {
					ch = "[" + op.ChampionName + "]"
				}
				parts = append(parts, fmt.Sprintf("%s%s 原始 %s", op.Name, ch, formatIntComma(int64(op.RawDamage))))
			}
			fmt.Fprintf(&b, "场外把挂位（不计主局）：%s\n", strings.Join(parts, "、"))
		}
	}
	if len(rr.HookResults) > 0 {
		b.WriteString("【本局独立把挂 / 单挑结算】\n")
		for _, hk := range rr.HookResults {
			kindTag := "把挂"
			if hk.SingleRound {
				kindTag = "单局单挑"
			}
			notePart := ""
			if hk.Note != "" {
				notePart = " · " + hk.Note
			}
			fmt.Fprintf(&b, "· [%s] %s vs %s（%s%s）：%s\n", kindTag, hk.PlayerAName, hk.PlayerBName, hk.RatioLabel, notePart, hk.FormulaText)
		}
	}
	if len(rr.Ledger) > 0 || rr.LedgerNote != "" {
		unit := rr.LedgerUnit
		if unit == "" {
			unit = "分"
		}
		b.WriteString("【本局算分 · 自动累计，散场统一清分】\n")
		for _, ln := range rr.Ledger {
			fmt.Fprintf(&b, "· %s → %s %s%s（%s）\n", ln.FromName, ln.ToName, FormatLedgerAmount(ln.Amount), unit, ln.Note)
		}
		if rr.LedgerNote != "" {
			fmt.Fprintf(&b, "· %s\n", rr.LedgerNote)
		}
	}
	if len(rr.ExcludedNames) > 0 {
		fmt.Fprintf(&b, "已排除路人（未计入本局）：%s\n", strings.Join(rr.ExcludedNames, "、"))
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
			e.bumpLocked()
			return nil
		}
	}
	return fmt.Errorf("未找到对应的对局记录")
}

// ResetTonight clears tonight's match history & leaderboard while keeping the current roster, custom names, hooks, and approved factors.
// ResetTonight starts a new night: tonight's games are saved to the archive by date first, then
// the ledger is emptied. If the archive cannot be written, nothing is cleared.
func (e *Engine) ResetTonight() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.archiveNightLocked(); err != nil {
		return fmt.Errorf("保存到「按日期」记录失败，今晚的记录没有清空：%w", err)
	}
	e.clearNightLocked()
	e.persistLocked()
	return nil
}

func leaderboardPlayerKey(p SettledPlayer) string {
	return personKey(p)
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

	type hookAgg struct {
		hookID      string
		playerAID   string
		playerAName string
		playerBID   string
		playerBName string
		ratioLabel  string
		singleRound bool
		active      bool
		rounds      int
		winsA       int
		winsB       int
		draws       int
		note        string
	}
	hookByKey := make(map[string]*hookAgg)
	hookOrder := make([]string, 0)
	currentHooksByID := make(map[string]SideHook, len(e.hooks))
	for _, h := range e.hooks {
		currentHooksByID[h.ID] = h
	}
	playerNameByID := make(map[string]string, len(e.players))
	for _, r := range e.history {
		for _, g := range r.Groups {
			for _, p := range g.Players {
				if p.PlayerID != "" && p.Name != "" {
					playerNameByID[p.PlayerID] = p.Name
				}
			}
		}
		for _, op := range r.OutsidePlayers {
			if op.PlayerID != "" && op.Name != "" {
				playerNameByID[op.PlayerID] = op.Name
			}
		}
	}
	for _, p := range e.players {
		playerNameByID[p.ID] = p.Name
	}

	remarked := e.remarkedNamesLocked()
	for _, r := range e.history {
		if r.IsRemake {
			remakeRounds++
			continue
		}
		validRounds++
		blocked := roundRemarkCollisions(r, remarked)
		for _, g := range r.Groups {
			for _, p := range g.Players {
				k := personKeyWithRemarks(p, remarked, blocked)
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
				if currName, exists := playerNameByID[p.PlayerID]; exists && currName != "" {
					a.name = currName
				} else {
					a.name = p.Name
				}
				if p.ProfileIconID > 0 {
					a.profileIconID = p.ProfileIconID
				}
				a.games++
				if len(r.Groups) >= 2 && g.IsWinner {
					a.wins++
				}
				a.totalRaw += int64(p.RawDamage)
				if p.RawDamage > a.maxRaw {
					a.maxRaw = p.RawDamage
				}
				if highest == nil || p.RawDamage > highest.RawDamage {
					highest = &HighestDamageRecord{
						PlayerName:   a.name,
						ChampionName: p.ChampionName,
						RawDamage:    p.RawDamage,
						RoundNumber:  r.RoundNumber,
					}
				}
			}
		}
		for _, op := range r.OutsidePlayers {
			if highest == nil || op.RawDamage > highest.RawDamage {
				dispName := op.Name
				if currName, exists := playerNameByID[op.PlayerID]; exists && currName != "" {
					dispName = currName
				}
				highest = &HighestDamageRecord{
					PlayerName:   dispName,
					ChampionName: op.ChampionName,
					RawDamage:    op.RawDamage,
					RoundNumber:  r.RoundNumber,
				}
			}
		}
		for _, hk := range r.HookResults {
			pairA, pairB := hk.PlayerAID, hk.PlayerBID
			if pairA > pairB {
				pairA, pairB = pairB, pairA
			}
			key := fmt.Sprintf("%s::%s::%t", pairA, pairB, hk.SingleRound)
			ha, ok := hookByKey[key]
			if !ok {
				pAID, pBID := hk.PlayerAID, hk.PlayerBID
				pAName, pBName := hk.PlayerAName, hk.PlayerBName
				ratioLabel := hk.RatioLabel
				active := false
				note := hk.Note
				hookID := hk.HookID
				// Only inherit current hook's orientation/status if it still represents the SAME pair AND kind!
				var matchedCur *SideHook
				if cur, hasCur := currentHooksByID[hk.HookID]; hasCur && cur.SingleRound == hk.SingleRound {
					cA, cB := cur.PlayerAID, cur.PlayerBID
					if cA > cB {
						cA, cB = cB, cA
					}
					if cA == pairA && cB == pairB {
						matchedCur = &cur
					}
				}
				if matchedCur == nil {
					for i := range e.hooks {
						cur := e.hooks[i]
						if cur.SingleRound != hk.SingleRound {
							continue
						}
						cA, cB := cur.PlayerAID, cur.PlayerBID
						if cA > cB {
							cA, cB = cB, cA
						}
						if cA == pairA && cB == pairB {
							matchedCur = &cur
							break
						}
					}
				}
				if matchedCur != nil {
					swapped := matchedCur.PlayerAID == hk.PlayerBID && matchedCur.PlayerBID == hk.PlayerAID
					hookID = matchedCur.ID
					pAID, pBID = matchedCur.PlayerAID, matchedCur.PlayerBID
					if swapped {
						pAName, pBName = pBName, pAName
					}
					ratioLabel = FormatHookRatio(matchedCur.RatioA, matchedCur.RatioB)
					active = matchedCur.Active
					note = matchedCur.Note
				}
				if n, hasN := playerNameByID[pAID]; hasN && n != "" {
					pAName = n
				}
				if n, hasN := playerNameByID[pBID]; hasN && n != "" {
					pBName = n
				}
				ha = &hookAgg{
					hookID:      hookID,
					playerAID:   pAID,
					playerAName: pAName,
					playerBID:   pBID,
					playerBName: pBName,
					ratioLabel:  ratioLabel,
					singleRound: hk.SingleRound,
					active:      active,
					note:        note,
				}
				hookByKey[key] = ha
				hookOrder = append(hookOrder, key)
			}
			ha.rounds++
			switch hk.WinnerID {
			case ha.playerAID:
				ha.winsA++
			case ha.playerBID:
				ha.winsB++
			default:
				ha.draws++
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

	hookEntries := make([]HookLeaderboardEntry, 0, len(hookOrder))
	for _, k := range hookOrder {
		ha := hookByKey[k]
		scoreLabel := fmt.Sprintf("%d : %d", ha.winsA, ha.winsB)
		if ha.draws > 0 {
			scoreLabel = fmt.Sprintf("%d : %d（平%d）", ha.winsA, ha.winsB, ha.draws)
		}
		leaderText := "双方战平"
		if ha.winsA > ha.winsB {
			leaderText = fmt.Sprintf("%s 领先 %d 局", ha.playerAName, ha.winsA-ha.winsB)
		} else if ha.winsB > ha.winsA {
			leaderText = fmt.Sprintf("%s 领先 %d 局", ha.playerBName, ha.winsB-ha.winsA)
		}
		hookEntries = append(hookEntries, HookLeaderboardEntry{
			HookID:      ha.hookID,
			PlayerAID:   ha.playerAID,
			PlayerAName: ha.playerAName,
			PlayerBID:   ha.playerBID,
			PlayerBName: ha.playerBName,
			RatioLabel:  ha.ratioLabel,
			SingleRound: ha.singleRound,
			Active:      ha.active,
			Rounds:      ha.rounds,
			WinsA:       ha.winsA,
			WinsB:       ha.winsB,
			Draws:       ha.draws,
			ScoreLabel:  scoreLabel,
			LeaderText:  leaderText,
			Note:        ha.note,
		})
	}

	summary := LeaderboardSummary{
		ValidRounds:   validRounds,
		RemakeRounds:  remakeRounds,
		HighestSingle: highest,
		Entries:       entries,
		HookEntries:   hookEntries,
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
	if len(lb.HookEntries) > 0 {
		b.WriteString("【今晚独立把挂战绩】\n")
		for _, he := range lb.HookEntries {
			kindPrefix := ""
			if he.SingleRound {
				kindPrefix = "[单局单挑] "
			}
			fmt.Fprintf(&b, "· %s%s vs %s（比例 %s）：%s（%s）\n",
				kindPrefix, he.PlayerAName, he.PlayerBName, he.RatioLabel, he.ScoreLabel, he.LeaderText)
		}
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

	players := make([]Player, len(e.players))
	copy(players, e.players)
	groups := make([]Group, len(e.groups))
	for i, g := range e.groups {
		groups[i] = g
		idsCopy := make([]string, len(g.PlayerIDs))
		copy(idsCopy, g.PlayerIDs)
		groups[i].PlayerIDs = idsCopy
	}
	hooks := make([]SideHook, len(e.hooks))
	copy(hooks, e.hooks)
	history := make([]RoundResult, len(e.history))
	for i, r := range e.history {
		history[i] = cloneRoundResult(r)
	}

	var activeRound *RoundResult
	for i := range history {
		if history[i].ID == e.activeRoundID {
			cp := cloneRoundResult(history[i])
			activeRound = &cp
			break
		}
	}
	if activeRound == nil && len(history) > 0 {
		cp := cloneRoundResult(history[len(history)-1])
		activeRound = &cp
	}

	activeCount := len(e.activePlayersLocked())
	step := 1
	if activeCount >= 2 {
		step = 2
	}
	play := effectiveMode(e.mode, activeCount)
	if e.groupsLocked || (play == ModeSolo && activeCount >= 2) {
		step = 3
	}
	if activeRound != nil && !activeRound.IsRemake && len(history) > 0 && (e.groupsLocked || play == ModeSolo) {
		step = 4
	}

	return StateSnapshot{
		Rev:             e.rev,
		Instance:        e.instance,
		AccountID:       e.accountID,
		ReadOnly:        e.readOnly,
		Mode:            e.mode,
		EffectiveMode:   play,
		FloorOrdered:    e.groupsFollowFloorsLocked(),
		ModeFormula:     e.modeFormulaLocked(),
		RosterSource:    e.rosterSource,
		IsDemo:          e.isDemo,
		DemoPreset:      e.demoPreset,
		Placeholder:     !e.isDemo && e.isUntouchedDefaultSlotRosterLocked(),
		GroupsLocked:    e.groupsLocked,
		CurrentStep:     step,
		Players:         players,
		Groups:          groups,
		Hooks:           hooks,
		ActiveVote:      cloneVote(e.activeVote),
		ActiveRoundID:   e.activeRoundID,
		ActiveRound:     activeRound,
		History:         history,
		Leaderboard:     e.computeLeaderboardLocked(),
		OvernightLedger: e.computeOvernightLedgerLocked(),
		TableSwitch:     e.computeTableSwitchLocked(),
		LedgerRule:      e.ledgerRule,
		NightLedger:     e.computeNightLedgerLocked(),
	}
}

// LoadDemoPreset populates realistic, 100% pure damage-match showcase data for instant preview & promo recording.
// Presets: "5p" (2+2+1), "2+2" (2+2 + 场外把挂), "solo" (4人个人赛 + 1路人排除), "10p" (十人自定义), "remake" (重开作废).
func (e *Engine) LoadDemoPreset(preset string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.bumpLocked()

	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "exit", "off", "real":
		// Leave demo showcase mode and restore tonight's real roster / history.
		e.exitDemoLocked()
		return nil
	case "", "5p", "2+2+1":
		e.stashRealSessionLocked()
		e.loadDemo5pLocked(Mode221)
	case "2+2", "22", "hook":
		e.stashRealSessionLocked()
		e.loadDemo22Locked()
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

// OpenDemoVote opens a live non-blocking >2/3 vote demo (target: non-host 老陈 -> 1.25x, host auto-yes + 1 yes -> needs 1 more).
func (e *Engine) OpenDemoVote() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.activePlayersLocked()) < 4 {
		e.stashRealSessionLocked()
		e.loadDemo5pLocked(Mode221)
	}
	active := e.activePlayersLocked()
	target := active[1]
	for _, p := range active {
		if !p.IsHost {
			target = p
			break
		}
	}
	voters := make([]VoterBallot, 0, len(active)-1)
	yesAdded := 0
	for _, p := range active {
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
	e.bumpLocked()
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
	e.groupsLocked = mode != ModeSolo
	e.activeVote = nil
	e.hooks = nil
	e.history = nil

	e.players = []Player{
		{ID: "dp1", Name: "主播阿乐", GameName: "ALe_CN1", CustomName: "主播阿乐", TagLine: "CN1", ChampionID: 126, ChampionName: "杰斯", IsHost: true, Factor: 115, AvatarColor: "#D97757"},
		{ID: "dp2", Name: "老陈", GameName: "LaoChen", CustomName: "老陈", TagLine: "2077", ChampionID: 221, ChampionName: "泽丽", IsHost: false, Factor: 100, AvatarColor: "#5BB98C"},
		{ID: "dp3", Name: "阿伟", GameName: "AWei_8848", CustomName: "阿伟", TagLine: "8848", ChampionID: 145, ChampionName: "卡莎", IsHost: false, Factor: 100, AvatarColor: "#6B9BD2"},
		{ID: "dp4", Name: "小胖", GameName: "XiaoPang", CustomName: "小胖", TagLine: "0520", ChampionID: 99, ChampionName: "拉克丝", IsHost: false, Factor: 110, AvatarColor: "#C99A4E"},
		{ID: "dp5", Name: "小林", GameName: "XiaoLin", CustomName: "小林", TagLine: "6666", ChampionID: 115, ChampionName: "吉格斯", IsHost: false, Factor: 100, AvatarColor: "#A97BD6"},
	}
	if mode == ModeSolo {
		// Showcase 4-person solo match + 1 matched stranger ("路人甲") excluded cleanly!
		e.players[4] = Player{
			ID: "dp5", Name: "路人甲", GameName: "路人甲", TagLine: "9999",
			ChampionID: 115, ChampionName: "吉格斯", IsHost: false, Excluded: true, Factor: 100, AvatarColor: "#A97BD6",
		}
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
		}, nil, nil, nil)
		r1.CreatedAt = "20:32"
		e.history = append(e.history, r1)

		r2 := e.buildSettledRoundLocked("DEMO_S2", "海克斯大乱斗", 1125, map[string]ManualSettlePlayer{
			"dp1": {PlayerID: "dp1", ChampionID: 81, ChampionName: "伊泽瑞尔", RawDamage: 63400, Kills: 17, Deaths: 5, Assists: 20},
			"dp2": {PlayerID: "dp2", ChampionID: 222, ChampionName: "金克丝", RawDamage: 59800, Kills: 16, Deaths: 7, Assists: 15},
			"dp3": {PlayerID: "dp3", ChampionID: 110, ChampionName: "韦鲁斯", RawDamage: 52700, Kills: 12, Deaths: 6, Assists: 19},
			"dp4": {PlayerID: "dp4", ChampionID: 63, ChampionName: "布兰德", RawDamage: 57100, Kills: 14, Deaths: 9, Assists: 22},
			"dp5": {PlayerID: "dp5", ChampionID: 101, ChampionName: "泽拉斯", RawDamage: 54900, Kills: 13, Deaths: 4, Assists: 24},
		}, nil, nil, nil)
		r2.CreatedAt = "21:05"
		e.history = append(e.history, r2)
		e.activeRoundID = r2.ID
		return
	}

	// 212 showcase: 3 earlier realistic rounds + Round 4 dramatic comeback of the lone 3楼 seat (B ×2)!
	setDemoFloors := func(order []string) {
		fl := make(map[string]int, len(order))
		for i, id := range order {
			fl[id] = i + 1
		}
		for i := range e.players {
			e.players[i].Floor = fl[e.players[i].ID]
		}
	}
	setDemoFloors([]string{"dp1", "dp3", "dp4", "dp2", "dp5"})
	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "1-2楼", Multiplier: 1, PlayerIDs: []string{"dp1", "dp3"}},
		{ID: "B", Label: "B 组", Subtitle: "3楼 · 单人双倍", Multiplier: 2, Accent: true, PlayerIDs: []string{"dp4"}},
		{ID: "C", Label: "C 组", Subtitle: "4-5楼", Multiplier: 1, PlayerIDs: []string{"dp2", "dp5"}},
	}
	r1 := e.buildSettledRoundLocked("DEMO_221_1", "海克斯大乱斗", 940, map[string]ManualSettlePlayer{
		"dp1": {PlayerID: "dp1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 48600, Kills: 14, Deaths: 6, Assists: 17},
		"dp3": {PlayerID: "dp3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 44200, Kills: 12, Deaths: 5, Assists: 15},
		"dp2": {PlayerID: "dp2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 41300, Kills: 11, Deaths: 7, Assists: 13},
		"dp5": {PlayerID: "dp5", ChampionID: 63, ChampionName: "布兰德", RawDamage: 46900, Kills: 13, Deaths: 8, Assists: 19},
		"dp4": {PlayerID: "dp4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 39200, Kills: 9, Deaths: 4, Assists: 24},
	}, nil, nil, nil)
	r1.CreatedAt = "20:15"
	e.history = append(e.history, r1)

	setDemoFloors([]string{"dp2", "dp4", "dp3", "dp1", "dp5"})
	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "1-2楼", Multiplier: 1, PlayerIDs: []string{"dp2", "dp4"}},
		{ID: "B", Label: "B 组", Subtitle: "3楼 · 单人双倍", Multiplier: 2, Accent: true, PlayerIDs: []string{"dp3"}},
		{ID: "C", Label: "C 组", Subtitle: "4-5楼", Multiplier: 1, PlayerIDs: []string{"dp1", "dp5"}},
	}
	r2 := e.buildSettledRoundLocked("DEMO_221_2", "海克斯大乱斗", 1045, map[string]ManualSettlePlayer{
		"dp2": {PlayerID: "dp2", ChampionID: 222, ChampionName: "金克丝", RawDamage: 52400, Kills: 15, Deaths: 6, Assists: 16},
		"dp4": {PlayerID: "dp4", ChampionID: 101, ChampionName: "泽拉斯", RawDamage: 47800, Kills: 11, Deaths: 5, Assists: 22},
		"dp1": {PlayerID: "dp1", ChampionID: 81, ChampionName: "伊泽瑞尔", RawDamage: 53900, Kills: 16, Deaths: 7, Assists: 18},
		"dp5": {PlayerID: "dp5", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 49100, Kills: 12, Deaths: 6, Assists: 21},
		"dp3": {PlayerID: "dp3", ChampionID: 110, ChampionName: "韦鲁斯", RawDamage: 54600, Kills: 14, Deaths: 5, Assists: 19},
	}, nil, nil, nil)
	r2.CreatedAt = "20:38"
	e.history = append(e.history, r2)

	// Round 3: Remake void (shows clean remake tracking without affecting leaderboard!)
	r3 := e.recordRemakeLocked("DEMO_221_3", "海克斯大乱斗", 188, "敌方未连入触发 3 分钟提前重开 · 本局作废，不计胜场")
	r3.CreatedAt = "20:54"
	e.history[len(e.history)-1] = r3

	// Round 4 (Active): A(主播阿乐 1.15x + 老陈 1.00x) vs B(小林 ×2 单人双倍) vs C(阿伟 1.00x + 小胖 1.10x)
	setDemoFloors([]string{"dp1", "dp2", "dp5", "dp3", "dp4"})
	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "1-2楼", Multiplier: 1, PlayerIDs: []string{"dp1", "dp2"}},
		{ID: "B", Label: "B 组", Subtitle: "3楼 · 单人双倍", Multiplier: 2, Accent: true, PlayerIDs: []string{"dp5"}},
		{ID: "C", Label: "C 组", Subtitle: "4-5楼", Multiplier: 1, PlayerIDs: []string{"dp3", "dp4"}},
	}
	r4 := e.buildSettledRoundLocked("DEMO_221_4", "海克斯大乱斗", 1118, map[string]ManualSettlePlayer{
		"dp1": {PlayerID: "dp1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 45200, Kills: 14, Deaths: 6, Assists: 18},
		"dp2": {PlayerID: "dp2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 36800, Kills: 10, Deaths: 7, Assists: 16},
		"dp3": {PlayerID: "dp3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 39400, Kills: 11, Deaths: 6, Assists: 15},
		"dp4": {PlayerID: "dp4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 33600, Kills: 8, Deaths: 5, Assists: 26},
		"dp5": {PlayerID: "dp5", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 58420, Kills: 17, Deaths: 4, Assists: 21},
	}, nil, nil, nil)
	r4.CreatedAt = "21:16"
	e.history = append(e.history, r4)
	e.activeRoundID = r4.ID
}

func (e *Engine) loadDemo22Locked() {
	e.isDemo = true
	e.rosterSource = "demo"
	e.mode = Mode22
	e.demoPreset = "2+2"
	e.groupsLocked = true
	e.activeVote = nil
	e.history = nil

	e.players = []Player{
		{ID: "dp1", Name: "主播阿乐", GameName: "ALe_CN1", CustomName: "主播阿乐", TagLine: "CN1", ChampionID: 126, ChampionName: "杰斯", IsHost: true, Factor: 110, AvatarColor: "#D97757"},
		{ID: "dp2", Name: "老陈", GameName: "LaoChen", CustomName: "老陈", TagLine: "2077", ChampionID: 221, ChampionName: "泽丽", IsHost: false, Factor: 100, AvatarColor: "#5BB98C"},
		{ID: "dp3", Name: "阿伟", GameName: "AWei_8848", CustomName: "阿伟", TagLine: "8848", ChampionID: 145, ChampionName: "卡莎", IsHost: false, Factor: 100, AvatarColor: "#6B9BD2"},
		{ID: "dp4", Name: "小胖", GameName: "XiaoPang", CustomName: "小胖", TagLine: "0520", ChampionID: 99, ChampionName: "拉克丝", IsHost: false, Factor: 100, AvatarColor: "#C99A4E"},
		{ID: "dp5", Name: "小林", GameName: "XiaoLin", CustomName: "小林", TagLine: "6666", ChampionID: 115, ChampionName: "吉格斯", IsHost: false, Factor: 100, AvatarColor: "#A97BD6"},
	}
	for _, p := range e.players {
		e.rememberFactorLocked(p)
	}
	e.groups = []Group{
		{ID: "A", Label: "A 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp1", "dp2"}},
		{ID: "B", Label: "B 组", Subtitle: "2 人小队", Multiplier: 1, PlayerIDs: []string{"dp3", "dp4"}},
		{ID: "OUT", Label: "场外把挂位", Subtitle: "不计 2+2 主局 · 可自由绑定把挂", Multiplier: 1, OutsideMain: true, PlayerIDs: []string{"dp5"}},
	}
	e.hooks = []SideHook{
		{ID: "demo_hk1", PlayerAID: "dp5", PlayerBID: "dp1", RatioA: 100, RatioB: 150, UsePersonalFactor: false, Active: true, Note: "场外把挂 · 小林让1:1.5"},
		{ID: "demo_hk2", PlayerAID: "dp2", PlayerBID: "dp3", RatioA: 100, RatioB: 100, UsePersonalFactor: false, Active: true, Note: "跨组平手单挑"},
	}

	r1 := e.buildSettledRoundLocked("DEMO_22_1", "海克斯大乱斗", 965, map[string]ManualSettlePlayer{
		"dp1": {PlayerID: "dp1", ChampionID: 81, ChampionName: "伊泽瑞尔", RawDamage: 38200, Kills: 12, Deaths: 6, Assists: 15},
		"dp2": {PlayerID: "dp2", ChampionID: 222, ChampionName: "金克丝", RawDamage: 46500, Kills: 14, Deaths: 5, Assists: 16},
		"dp3": {PlayerID: "dp3", ChampionID: 110, ChampionName: "韦鲁斯", RawDamage: 43100, Kills: 11, Deaths: 6, Assists: 19},
		"dp4": {PlayerID: "dp4", ChampionID: 63, ChampionName: "布兰德", RawDamage: 49200, Kills: 13, Deaths: 7, Assists: 21},
		"dp5": {PlayerID: "dp5", ChampionID: 115, ChampionName: "吉格斯", RawDamage: 61500, Kills: 16, Deaths: 4, Assists: 20},
	}, nil, nil, nil)
	r1.CreatedAt = "20:42"
	r1.GroupsCustomized = true
	e.history = append(e.history, r1)

	r2 := e.buildSettledRoundLocked("DEMO_22_2", "海克斯大乱斗", 1090, map[string]ManualSettlePlayer{
		"dp1": {PlayerID: "dp1", ChampionID: 126, ChampionName: "杰斯", RawDamage: 44800, Kills: 14, Deaths: 5, Assists: 18},
		"dp2": {PlayerID: "dp2", ChampionID: 221, ChampionName: "泽丽", RawDamage: 41200, Kills: 11, Deaths: 6, Assists: 15},
		"dp3": {PlayerID: "dp3", ChampionID: 145, ChampionName: "卡莎", RawDamage: 47600, Kills: 13, Deaths: 5, Assists: 17},
		"dp4": {PlayerID: "dp4", ChampionID: 99, ChampionName: "拉克丝", RawDamage: 39400, Kills: 9, Deaths: 4, Assists: 24},
		"dp5": {PlayerID: "dp5", ChampionID: 101, ChampionName: "泽拉斯", RawDamage: 59200, Kills: 15, Deaths: 3, Assists: 22},
	}, nil, nil, nil)
	r2.CreatedAt = "21:12"
	r2.GroupsCustomized = true
	e.history = append(e.history, r2)
	e.activeRoundID = r2.ID
}

func (e *Engine) loadDemo10pLocked() {
	e.isDemo = true
	e.rosterSource = "demo"
	e.mode = ModeCustom10
	e.demoPreset = "10p"
	e.groupsLocked = true
	e.activeVote = nil
	e.hooks = nil
	e.history = nil

	e.players = []Player{
		{ID: "b1", Name: "主播阿乐", GameName: "ALe_CN1", CustomName: "主播阿乐", ChampionID: 126, ChampionName: "杰斯", IsHost: true, TeamID: 100, Factor: 110, AvatarColor: "#6B9BD2"},
		{ID: "b2", Name: "老陈", GameName: "LaoChen", CustomName: "老陈", ChampionID: 221, ChampionName: "泽丽", TeamID: 100, Factor: 100, AvatarColor: "#5BB98C"},
		{ID: "b3", Name: "阿伟", GameName: "AWei_8848", CustomName: "阿伟", ChampionID: 145, ChampionName: "卡莎", TeamID: 100, Factor: 100, AvatarColor: "#5BAEB7"},
		{ID: "b4", Name: "小胖", GameName: "XiaoPang", CustomName: "小胖", ChampionID: 99, ChampionName: "拉克丝", TeamID: 100, Factor: 100, AvatarColor: "#7C8EDB"},
		{ID: "b5", Name: "小林", GameName: "XiaoLin", CustomName: "小林", ChampionID: 201, ChampionName: "布隆", TeamID: 100, Factor: 120, AvatarColor: "#8BB35B"},
		{ID: "r1", Name: "大头", GameName: "DaTou", CustomName: "大头", ChampionID: 115, ChampionName: "吉格斯", TeamID: 200, Factor: 100, AvatarColor: "#D97757"},
		{ID: "r2", Name: "老周", GameName: "LaoZhou", CustomName: "老周", ChampionID: 360, ChampionName: "莎弥拉", TeamID: 200, Factor: 100, AvatarColor: "#D46E8A"},
		{ID: "r3", Name: "小雨", GameName: "XiaoYu", CustomName: "小雨", ChampionID: 50, ChampionName: "斯维因", TeamID: 200, Factor: 105, AvatarColor: "#C99A4E"},
		{ID: "r4", Name: "阿凯", GameName: "AKai", CustomName: "阿凯", ChampionID: 63, ChampionName: "布兰德", TeamID: 200, Factor: 100, AvatarColor: "#CF7F4E"},
		{ID: "r5", Name: "七七", GameName: "QiQi", CustomName: "七七", ChampionID: 266, ChampionName: "亚托克斯", TeamID: 200, Factor: 100, AvatarColor: "#A97BD6"},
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
	}, nil, nil, nil)
	r1.CreatedAt = "21:20"
	e.history = append(e.history, r1)
	e.activeRoundID = r1.ID
}
