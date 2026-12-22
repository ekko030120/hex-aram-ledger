package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/hud"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/liveclient"
	"hex-aram-assistant/internal/protocol"
	"hex-aram-assistant/internal/registry"
	"hex-aram-assistant/internal/updater"
)

// AppVersion is the semantic version of this binary (overridable via -ldflags -X).
var AppVersion = "2.6.0"

// SavedConfig persists non-sensitive assistant settings under %LOCALAPPDATA%\HexAramAssistant.
type SavedConfig struct {
	ServerURL                 string `json:"serverUrl"`
	RoomCode                  string `json:"roomCode"`
	Pin                       string `json:"pin,omitempty"`
	IncludeAllTeams           bool   `json:"includeAllTeams,omitempty"`
	AutoOpenHUD               bool   `json:"autoOpenHud,omitempty"`
	AutoRecordSolo            bool   `json:"autoRecordSolo,omitempty"`
	AutoCheckUpdate           *bool  `json:"autoCheckUpdate,omitempty"`
	AutoInstallUpdate         bool   `json:"autoInstallUpdate,omitempty"`
	SkippedUpdateVersion      string `json:"skippedUpdateVersion,omitempty"`
	AcceptedDisclaimerVersion string `json:"acceptedDisclaimerVersion,omitempty"`
	// NightSource is a random id made once per installation. The cloud room uses it to tell two
	// computers apart, so they never overwrite each other's result.
	NightSource string `json:"nightSource,omitempty"`
	// SeparateAccountLedgers gives every logged-in LOL account its own ledger. Off by default: one
	// ledger for every account on this computer, because who played is read from the room, not from
	// which account happens to be logged in here.
	SeparateAccountLedgers bool `json:"separateAccountLedgers,omitempty"`
}

// LogEntry records an assistant status event for display in the local UI.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"` // info, ok, warn, error
	Message string `json:"message"`
}

// Snapshot is returned by GET /api/status to power the local Obsidian & Gold control panel.
type Snapshot struct {
	Version            string                      `json:"version"`
	PID                int                         `json:"pid"`
	ServerURL          string                      `json:"serverUrl"`
	RoomCode           string                      `json:"roomCode"`
	RoomName           string                      `json:"roomName"`
	HasPin             bool                        `json:"hasPin"`
	PinSet             bool                        `json:"pinSet"`
	CloudStatus        string                      `json:"cloudStatus"` // unbound, connected, error
	CloudError         string                      `json:"cloudError,omitempty"`
	CloudProblem       string                      `json:"cloudProblem,omitempty"` // unreachable, gone, refused
	IncludeAllTeams    bool                        `json:"includeAllTeams"`
	LCUStatus          lcu.DiscoveryStatus         `json:"lcuStatus"`
	LCUPort            int                         `json:"lcuPort,omitempty"`
	LCUSource          string                      `json:"lcuSource,omitempty"`
	IsElevated         bool                        `json:"isElevated"`
	ProcessFound       bool                        `json:"processFound"`
	ProcessPID         int                         `json:"processPid,omitempty"`
	Phase              string                      `json:"phase"`
	WSConnected        bool                        `json:"wsConnected"`
	LiveClientActive   bool                        `json:"liveClientActive"`
	ProtocolRegistered bool                        `json:"protocolRegistered"`
	HUDVisible         bool                        `json:"hudVisible"`
	Floors             []lcu.FloorEntry            `json:"floors"`
	LiveTelemetry      *cloud.LiveTelemetryPayload `json:"liveTelemetry,omitempty"`
	LastIngest         *cloud.MatchIngestPayload   `json:"lastIngest,omitempty"`
	LastIngestAt       string                      `json:"lastIngestAt,omitempty"`
	LastIngestPushed   bool                        `json:"lastIngestPushed"`
	PushedCount        int                         `json:"pushedCount"`
	Logs               []LogEntry                  `json:"logs"`

	// StatusSeq increases on every status change; Summoner is the account logged into the client;
	// SetupSync reports whether the current mode / groups are mirrored to the cloud room.
	StatusSeq uint64         `json:"statusSeq"`
	Summoner  *LocalSummoner `json:"summoner,omitempty"`
	Account   AccountContext `json:"account"`
	SetupSync string         `json:"setupSync,omitempty"`
	// NightSync reports what the web page of the bound room currently shows of tonight's result.
	NightSync *NightSyncStatus `json:"nightSync,omitempty"`
	// ModeNotice explains that the running game / current lobby is not ARAM and is ignored.
	ModeNotice string `json:"modeNotice,omitempty"`
	// Update exposes current version check / self-update progress and preferences.
	Update                    updater.UpdateSnapshot `json:"update"`
	AcceptedDisclaimerVersion string                 `json:"acceptedDisclaimerVersion,omitempty"`

	// Smart crew detection & solo-queue guard status
	AutoRecordSolo                bool                     `json:"autoRecordSolo"`
	SeparateAccountLedgers        bool                     `json:"separateAccountLedgers"`
	LiveTelemetryCloudPaused      bool                     `json:"liveTelemetryCloudPaused,omitempty"`
	LiveTelemetryCloudPauseReason string                   `json:"liveTelemetryCloudPauseReason,omitempty"`
	PendingCrewConfirm            *PendingCrewConfirmation `json:"pendingCrewConfirm,omitempty"`
	LastSoloSkipNotice            string                   `json:"lastSoloSkipNotice,omitempty"`
	LastSoloSkipGameID            string                   `json:"lastSoloSkipGameId,omitempty"`
	CrewStats                     *CrewCacheSummary        `json:"crewStats,omitempty"`
}

// LocalSummoner is the account currently logged into the League client on this PC.
type LocalSummoner struct {
	PUUID         string `json:"puuid,omitempty"`
	Name          string `json:"name"`
	TagLine       string `json:"tagLine,omitempty"`
	ProfileIconID int    `json:"profileIconId,omitempty"`
	Level         int    `json:"level,omitempty"`
}

// RecentMatchSummary describes one counted ARAM / Hextech ARAM game from the local client's match history.
type RecentMatchSummary struct {
	GameID          string   `json:"gameId"`
	QueueID         int      `json:"queueId"`
	QueueName       string   `json:"queueName"`
	Hextech         bool     `json:"hextech"`
	ChampionID      int      `json:"championId,omitempty"`
	ChampionName    string   `json:"championName,omitempty"`
	Win             bool     `json:"win"`
	Kills           int      `json:"kills"`
	Deaths          int      `json:"deaths"`
	Assists         int      `json:"assists"`
	Damage          int      `json:"damage"`
	DurationSec     int      `json:"durationSec"`
	CreatedAt       string   `json:"createdAt,omitempty"`
	CreatedAtMs     int64    `json:"createdAtMs,omitempty"`
	EndAt           string   `json:"endAt,omitempty"`
	IsRemake        bool     `json:"isRemake,omitempty"`
	AbortedSolo     bool     `json:"abortedSolo,omitempty"`
	EndOfGameResult string   `json:"endOfGameResult,omitempty"`
	AlreadyImported bool     `json:"alreadyImported"`
	ImportedRoundID string   `json:"importedRoundId,omitempty"`
	ArchivedDate    string   `json:"archivedDate,omitempty"`
	TableID         string   `json:"tableId,omitempty"`
	CrewLabel       string   `json:"crewLabel,omitempty"`
	CrewBadgeKind   string   `json:"crewBadgeKind,omitempty"`
	CrewSize        int      `json:"crewSize,omitempty"`
	CrewNames       []string `json:"crewNames,omitempty"`
}

// RecentMatchesResult is returned by GET /api/recent-matches.
type RecentMatchesResult struct {
	Summoner            *LocalSummoner       `json:"summoner,omitempty"`
	Matches             []RecentMatchSummary `json:"matches"`
	Tables              []RecentTableSummary `json:"tables"`
	ConfirmedTableCount int                  `json:"confirmedTableCount"`
	SoloMatches         []string             `json:"soloMatches,omitempty"`
	AbortedMatches      []string             `json:"abortedMatches,omitempty"`
	PendingMatches      []string             `json:"pendingMatches,omitempty"`
	SkippedOtherCount   int                  `json:"skippedOtherCount"`
	SkippedSummary      string               `json:"skippedSummary,omitempty"`
}

type cachedAsset struct {
	data        []byte
	contentType string
	fetchedAt   time.Time
}

type cachedProfile struct {
	profile   lcu.SummonerProfile
	negative  bool
	expiresAt time.Time
}

type Engine struct {
	mu                         sync.RWMutex
	cfg                        SavedConfig
	configPath                 string
	damage                     *damage.Engine
	cloudClient                *cloud.Client
	liveClient                 *liveclient.Client
	champs                     *lcu.ChampionLookup
	items                      *lcu.ItemPriceLookup
	hudCtrl                    *hud.Controller
	discoverOpts               lcu.DiscoverOptions
	roomName                   string
	hasPin                     bool
	cloudStatus                string
	cloudError                 string
	cloudProblem               string // why cloudStatus is "error": roomUnreachable, roomGone, roomRefused
	telemetryPausedReason      string
	lcuStatus                  lcu.DiscoveryStatus
	lcuPort                    int
	lcuSource                  string
	isElevated                 bool
	processFound               bool
	processPID                 int
	phase                      string
	wsConnected                bool
	liveActive                 bool
	liveSkipLabel              string // running game is not ARAM / Hextech ARAM (e.g. 召唤师峡谷): nothing shown or pushed
	lobbySkipLabel             string // current lobby is not ARAM / Hextech ARAM: roster left alone
	sessionSkipLabel           string // queue of the client's current game session is not ARAM / Hextech ARAM
	sessionModeKnown           bool   // sessionSkipLabel comes from a real gameflow session
	sessionModeGID             string // game id that session belonged to ("" while still in the lobby)
	sessionFetchTried          string // champ select whose session was already read once (no retry storm)
	cloudTelemetryActive       bool
	livePushMu                 sync.Mutex
	liveTelemetrySeq           uint64
	cancelChampPush            context.CancelFunc
	protoRegistered            bool
	floors                     *lcu.FloorSnapshot
	floorsGameID               string
	floorHistory               map[string]floorHistoryEntry
	lastChampSelectSig         string
	lastChampSelectPush        time.Time
	lastLobbyPoll              time.Time
	summonerProfileCache       map[string]cachedProfile
	assetCache                 map[string]cachedAsset
	lastActiveGameID           string
	lastActiveGIDReachedInGame bool
	gameIDQueriedForMatch      bool
	postGameInFlight           bool
	postGameSettled            bool
	inFlightEog                map[string]bool
	championsHydrated          bool
	itemsHydrated              bool
	seenSeeded                 bool
	liveTelemetry              *cloud.LiveTelemetryPayload
	lastIngest                 *cloud.MatchIngestPayload
	lastIngestAt               string
	lastIngestPushed           bool
	pushedCount                int
	seenGameIDs                map[string]bool
	capturedGameIDs            map[string]bool
	logs                       []LogEntry
	lcuClient                  *lcu.Client
	localPUUID                 string
	localSummonerID            int64
	localGameName              string
	localTagLine               string
	localProfileIconID         int
	localLevel                 int

	// Per-PUUID account isolation & three-state workspace context
	accountMu          sync.Mutex
	migrationMu        sync.Mutex
	accountMode        string
	activeAccountID    string
	accountPUUID       string
	accountName        string
	accountTagLine     string
	lastSummonerCheck  time.Time
	pendingSessionBind *AccountCloudBinding

	ui         uiHub
	statusSeq  uint64
	setup      setupSyncState
	night      nightSyncState
	crew       crewState
	fanoutStop chan struct{}
	closeOnce  sync.Once

	upd               *updater.Manager
	dataDir           string
	disableAutoUpdate bool

	// Tunable retry/cache intervals (defaults set in New, overridable in tests)
	negCacheTTL        time.Duration
	eogRetryDelay      time.Duration
	eogMaxAttempts     int
	directGameBackoffs []time.Duration
	mhRetryDelay       time.Duration
	backfillRetryDelay time.Duration
	livePollInterval   time.Duration
	coplayTailDelay    time.Duration
}

type Options struct {
	ConfigDir         string
	CloudClient       *cloud.Client
	LiveClient        *liveclient.Client
	HUDController     *hud.Controller
	DiscoverOpts      lcu.DiscoverOptions
	InitialServer     string
	InitialRoom       string
	InitialPin        string
	UpdateServerURL   string
	DisableAutoUpdate bool
	MinUpdateSize     int64
}

func DefaultDataDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "HexAramAssistant")
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".hex-aram-assistant")
	}
	return "."
}

func New(opts Options) *Engine {
	cfgDir := opts.ConfigDir
	if cfgDir == "" {
		cfgDir = DefaultDataDir()
	}
	cfgPath := filepath.Join(cfgDir, "config.json")

	cfg := SavedConfig{
		ServerURL: protocol.DefaultCloudServer,
	}
	legacySrv := ""
	legacyRoom := ""
	legacyPin := ""
	if raw, err := os.ReadFile(cfgPath); err == nil {
		var loaded SavedConfig
		if json.Unmarshal(raw, &loaded) == nil {
			if loaded.ServerURL != "" {
				cfg.ServerURL = protocol.NormalizeServerURL(loaded.ServerURL)
				legacySrv = cfg.ServerURL
			}
			legacyRoom = protocol.NormalizeRoomCode(loaded.RoomCode)
			legacyPin = strings.TrimSpace(loaded.Pin)
			cfg.IncludeAllTeams = loaded.IncludeAllTeams
			cfg.AutoOpenHUD = loaded.AutoOpenHUD
			cfg.AutoRecordSolo = loaded.AutoRecordSolo
			cfg.SeparateAccountLedgers = loaded.SeparateAccountLedgers
			cfg.AutoCheckUpdate = loaded.AutoCheckUpdate
			cfg.AutoInstallUpdate = loaded.AutoInstallUpdate
			cfg.SkippedUpdateVersion = strings.TrimSpace(loaded.SkippedUpdateVersion)
			cfg.AcceptedDisclaimerVersion = strings.TrimSpace(loaded.AcceptedDisclaimerVersion)
			cfg.NightSource = strings.TrimSpace(loaded.NightSource)
		}
	}

	autoCheck := true
	if cfg.AutoCheckUpdate != nil {
		autoCheck = *cfg.AutoCheckUpdate
	}

	cc := opts.CloudClient
	if cc == nil {
		cc = cloud.NewClient()
	}
	cc.SetAppVersion(AppVersion)
	lc := opts.LiveClient
	if lc == nil {
		lc = liveclient.NewClient("")
	}
	hc := opts.HUDController
	if hc == nil {
		hc = hud.NewController()
	}

	protoReg, _ := registry.IsHexAramProtocolRegistered()

	e := &Engine{
		cfg:                  cfg,
		configPath:           cfgPath,
		dataDir:              cfgDir,
		disableAutoUpdate:    opts.DisableAutoUpdate,
		cloudClient:          cc,
		liveClient:           lc,
		champs:               lcu.NewChampionLookup(),
		items:                lcu.NewItemPriceLookup(),
		hudCtrl:              hc,
		discoverOpts:         opts.DiscoverOpts,
		cloudStatus:          "unbound",
		lcuStatus:            lcu.StatusClientNotRunning,
		isElevated:           lcu.IsCurrentProcessElevated(),
		phase:                "None",
		protoRegistered:      protoReg,
		accountMode:          AccountModeManual,
		activeAccountID:      ManualAccountID,
		seenGameIDs:          make(map[string]bool),
		capturedGameIDs:      make(map[string]bool),
		inFlightEog:          make(map[string]bool),
		summonerProfileCache: make(map[string]cachedProfile),
		assetCache:           make(map[string]cachedAsset),
		floorHistory:         make(map[string]floorHistoryEntry),
		logs:                 make([]LogEntry, 0, 48),
		fanoutStop:           make(chan struct{}),
		negCacheTTL:          10 * time.Second,
		eogRetryDelay:        1 * time.Second,
		eogMaxAttempts:       8,
		directGameBackoffs:   []time.Duration{500 * time.Millisecond, 1 * time.Second, 2 * time.Second, 3 * time.Second},
		mhRetryDelay:         2 * time.Second,
		backfillRetryDelay:   350 * time.Millisecond,
		coplayTailDelay:      80 * time.Millisecond,
	}
	startMergeLog := e.prepareLegacyStorageOnStart(legacySrv, legacyRoom, legacyPin)
	e.loadFloorHistory()
	e.damage = damage.NewEngineWithOptions(damage.EngineOptions{
		StoragePath:     e.accountSessionPath(ManualAccountID),
		RemarksPath:     e.remarksFilePath(),
		AccountID:       ManualAccountID,
		LCUEmptyDefault: false,
	})
	if strings.TrimSpace(opts.InitialServer) != "" {
		e.cfg.ServerURL = protocol.NormalizeServerURL(opts.InitialServer)
	}
	if code := protocol.NormalizeRoomCode(opts.InitialRoom); code != "" {
		e.cfg.RoomCode = code
		e.cfg.Pin = strings.TrimSpace(opts.InitialPin)
		if e.cfg.Pin == "" {
			if mb, ok := e.readAccountCloudBinding(ManualAccountID); ok && mb.RoomCode == code && mb.Pin != "" {
				e.cfg.Pin = mb.Pin
			}
		}
		// Explicit CLI --room / --uri launch carries a one-shot handoff intent so the first real LOL
		// account that connects inherits this room without polluting _manual/cloud_binding.json.
		e.pendingSessionBind = &AccountCloudBinding{
			ServerURL: e.cfg.ServerURL,
			RoomCode:  code,
			Pin:       e.cfg.Pin,
			Force:     true,
		}
	} else if mb, ok := e.readAccountCloudBinding(ManualAccountID); ok && mb.RoomCode != "" {
		e.cfg.RoomCode = mb.RoomCode
		e.cfg.Pin = mb.Pin
		if mb.ServerURL != "" {
			e.cfg.ServerURL = mb.ServerURL
		}
	}
	if strings.TrimSpace(opts.InitialPin) != "" && e.cfg.Pin == "" {
		e.cfg.Pin = strings.TrimSpace(opts.InitialPin)
	}
	e.upd = updater.New(updater.Options{
		CurrentVersion:  AppVersion,
		DataDir:         cfgDir,
		CustomServerURL: opts.UpdateServerURL,
		AutoCheck:       autoCheck,
		AutoInstall:     cfg.AutoInstallUpdate,
		SkippedVersion:  cfg.SkippedUpdateVersion,
		MinBinarySize:   opts.MinUpdateSize,
		OnChange:        e.notifyUI,
		OnLog:           e.addLog,
		OnPrefsChanged: func(ac, ai bool, skipped string) {
			e.mu.Lock()
			v := ac
			e.cfg.AutoCheckUpdate = &v
			e.cfg.AutoInstallUpdate = ai
			e.cfg.SkippedUpdateVersion = skipped
			e.saveConfigLocked()
			e.mu.Unlock()
		},
		CanAutoInstall: e.IsSafeToAutoInstall,
	})
	e.addLog("info", "海克斯大乱斗桌面助手已启动（本地只读接口模式，零侵入、纯净零干扰）")
	if startMergeLog != "" {
		e.addLog("ok", startMergeLog)
	}
	go e.runDamageFanout()
	return e
}

// Updater returns the built-in self-update manager.
func (e *Engine) Updater() *updater.Manager {
	return e.upd
}

// IsSafeToAutoInstall reports whether it is safe to auto-restart for an update (not in match / champ select / active vote / demo).
func (e *Engine) IsSafeToAutoInstall() bool {
	ds := e.damage.Snapshot()
	if ds.IsDemo || ds.ActiveVote != nil {
		return false
	}
	e.mu.RLock()
	phase := e.phase
	liveActive := e.liveActive
	e.mu.RUnlock()
	if liveActive {
		return false
	}
	switch phase {
	case "", "None", "Lobby", "EndOfGame":
		return true
	default:
		return false
	}
}

// PendingForcedCloudBind returns any unpersisted forced cloud handoff (from hexaram:// or CLI --room)
// so elevated/update relaunches preserve it (including its PIN) without ever overwriting persisted
// per-account cloud_binding.json files.
func (e *Engine) PendingForcedCloudBind() (AccountCloudBinding, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.pendingSessionBind == nil || !e.pendingSessionBind.Force || e.pendingSessionBind.RoomCode == "" {
		return AccountCloudBinding{}, false
	}
	return *e.pendingSessionBind, true
}

// Damage returns the authoritative damage-match rules engine.
func (e *Engine) Damage() *damage.Engine {
	return e.damage
}

func (e *Engine) addLog(level, msg string) {
	e.mu.Lock()
	entry := LogEntry{
		Time:    time.Now().Format("15:04:05"),
		Level:   level,
		Message: msg,
	}
	e.logs = append(e.logs, entry)
	if len(e.logs) > 50 {
		e.logs = e.logs[len(e.logs)-50:]
	}
	e.mu.Unlock()
	e.notifyUI()
}

func (e *Engine) saveConfigLocked() {
	if e.configPath == "" {
		return
	}
	// Per-account cloud room bindings live in accounts/<accountId>/cloud_binding.json;
	// root config.json persists only machine-wide preferences.
	globalCfg := e.cfg
	globalCfg.RoomCode = ""
	globalCfg.Pin = ""
	raw, err := json.MarshalIndent(globalCfg, "", "  ")
	if err != nil {
		return
	}
	_ = damage.AtomicWriteFile(e.configPath, raw, 0o600)
}

// RefreshHUD triggers an immediate native HUD redraw after damage-engine updates.
func (e *Engine) RefreshHUD() {
	e.syncHUD()
}

func (e *Engine) syncHUD() {
	dsnap := e.damage.Snapshot()
	winnerSummary := ""
	bannedAlert := ""
	var soloRows []hud.HUDSoloRow
	if ar := dsnap.ActiveRound; ar != nil {
		if ar.IsRemake {
			winnerSummary = "本局判定提前重开 · 自动作废（个人系数保留）"
		} else if len(ar.WinnerLabels) > 0 {
			topScore := int64(0)
			if len(ar.Groups) > 0 {
				topScore = ar.Groups[0].ScoredDamage
			}
			if ar.Mode == damage.ModeSolo {
				winnerSummary = fmt.Sprintf("🏆 个人第1：%s · 计分 %d", strings.Join(ar.WinnerLabels, " / "), topScore)
				if len(ar.SoloRanking) > 0 {
					soloRows = make([]hud.HUDSoloRow, 0, len(ar.SoloRanking))
					for _, sr := range ar.SoloRanking {
						soloRows = append(soloRows, hud.HUDSoloRow{
							Rank:         sr.Rank,
							Name:         sr.Player.Name,
							ChampionName: sr.Player.ChampionName,
							Kills:        sr.Player.Kills,
							Deaths:       sr.Player.Deaths,
							Assists:      sr.Player.Assists,
							RawDamage:    sr.Player.RawDamage,
							ScoredDamage: sr.Player.ScoredDamage,
							IsWinner:     sr.IsWinner,
						})
					}
				}
			} else {
				winnerSummary = fmt.Sprintf("🏆 胜出：%s · 计分 %d", strings.Join(ar.WinnerLabels, " / "), topScore)
			}
			if len(ar.HookResults) > 0 {
				hk := ar.HookResults[0]
				hkWin := hk.WinnerName
				if hk.WinnerID != "" && hk.WinnerID != "draw" {
					hkWin += "胜"
				}
				hkKind := "把挂"
				if hk.SingleRound {
					hkKind = "单局单挑"
				}
				winnerSummary += fmt.Sprintf(" | %s(%s) %s", hkKind, hk.RatioLabel, hkWin)
			}
		}
		if len(ar.BannedAugments) > 0 {
			parts := make([]string, 0, len(ar.BannedAugments))
			for _, ba := range ar.BannedAugments {
				parts = append(parts, fmt.Sprintf("%s(%s)", ba.SummonerName, ba.CNName))
			}
			bannedAlert = "⚠ 禁选海克斯：" + strings.Join(parts, "、")
		}
	}

	_, _, liveCloudPaused, _ := e.getCrewStatusFlags()

	e.mu.RLock()
	if bannedAlert == "" && e.lastIngest != nil && len(e.lastIngest.BannedAugmentsDetected) > 0 {
		parts := make([]string, 0, len(e.lastIngest.BannedAugmentsDetected))
		for _, ba := range e.lastIngest.BannedAugmentsDetected {
			parts = append(parts, fmt.Sprintf("%s(%s)", ba.SummonerName, ba.CNName))
		}
		bannedAlert = "⚠ 禁选海克斯：" + strings.Join(parts, "、")
	}
	var hudIngest *cloud.MatchIngestPayload
	if e.lastIngest != nil {
		cp := *e.lastIngest
		if len(e.lastIngest.Players) > 0 {
			hasMultiRoster := !e.damage.IsUntouchedDefaultRoster() && len(dsnap.Players) >= 2
			roundExcludedPUUID := make(map[string]bool)
			roundExcludedPUUIDlessName := make(map[string]bool)
			roundExcludedAnyName := make(map[string]bool)
			if dsnap.ActiveRound != nil && dsnap.ActiveRound.GameID != "" && dsnap.ActiveRound.GameID == e.lastIngest.GameID {
				for _, ep := range dsnap.ActiveRound.ExcludedPlayers {
					epu := lcu.CleanPUUID(ep.PUUID)
					if epu != "" {
						roundExcludedPUUID[epu] = true
					}
					if nk := normCrewName(ep.Name); nk != "" {
						roundExcludedAnyName[nk] = true
						if epu == "" {
							roundExcludedPUUIDlessName[nk] = true
						}
					}
					if nk := normCrewName(ep.GameName); nk != "" {
						roundExcludedAnyName[nk] = true
						if epu == "" {
							roundExcludedPUUIDlessName[nk] = true
						}
					}
				}
			}
			resolveIn := make([]damage.TeamResolveInput, len(e.lastIngest.Players))
			for i, ip := range e.lastIngest.Players {
				resolveIn[i] = damage.TeamResolveInput{
					PUUID:        ip.PUUID,
					SummonerName: ip.SummonerName,
					Floor:        ip.Floor,
					ChampionName: ip.ChampionName,
				}
			}
			resolved := e.damage.ResolveTeamDisplayNames(resolveIn)
			cp.Players = make([]cloud.MatchIngestPlayer, 0, len(e.lastIngest.Players))
			for i, ip := range e.lastIngest.Players {
				res := resolved[i]
				if res.Excluded {
					continue
				}
				pu := lcu.CleanPUUID(ip.PUUID)
				nk := normCrewName(ip.SummonerName)
				if pu != "" {
					if roundExcludedPUUID[pu] || (nk != "" && roundExcludedPUUIDlessName[nk]) {
						continue
					}
				} else if nk != "" && roundExcludedAnyName[nk] {
					continue
				}
				// Filter out unmatched random stranger ONLY when Tab 0 holds a >=2-player live premade roster
				// (so a 1-person solo lobby never strips teammates from an imported historical round on HUD).
				if !res.Matched && hasMultiRoster && len(dsnap.Players) < len(e.lastIngest.Players) && len(e.lastIngest.Players) <= 5 {
					continue
				}
				if res.Matched && res.DisplayName != "" {
					ip.SummonerName = res.DisplayName
				}
				cp.Players = append(cp.Players, ip)
			}
		}
		hudIngest = &cp
	}
	hudMode := string(playedMode(dsnap))
	if ar := dsnap.ActiveRound; ar != nil && ar.Mode != "" {
		hudMode = string(ar.Mode)
	}
	st := hud.HUDState{
		RoomCode:        e.cfg.RoomCode,
		LCUStatus:       string(e.lcuStatus),
		Phase:           e.phase,
		MatchMode:       hudMode,
		LiveCloudPaused: liveCloudPaused,
		WinnerSummary:   winnerSummary,
		BannedAlert:     bannedAlert,
		Live:            e.liveTelemetry,
		LastIngest:      hudIngest,
		SoloRows:        soloRows,
	}
	if e.accountMode == AccountModeOfflineCheckout {
		// On LOL disconnect, immediately clear in-game HUD while main window keeps read-only checkout view.
		st.RoomCode = ""
		st.OfflineCheckout = true
		st.WinnerSummary = ""
		st.BannedAlert = ""
		st.Live = nil
		st.LastIngest = nil
		st.SoloRows = nil
		st.SetupTitle = "离线清分 · 仅主面板只读展示"
		st.SetupGroups = "重新登录客户端后将自动切换对应账号数据"
		st.StatusDetail = "英雄联盟客户端已关闭（离线清分）"
	} else {
		st.SetupTitle, st.SetupGroups = hudSetupLines(dsnap)
		if label := e.gameSkipLabelLocked(); label != "" {
			st.SetupTitle = "本局是" + label + " · 不是大乱斗"
			st.SetupGroups = "不计入结算，也不推送到网页"
		}
		if e.lcuStatus == lcu.StatusConnected {
			st.StatusDetail = fmt.Sprintf("已连上本机 LOL 客户端 (端口 %d)", e.lcuPort)
		}
	}
	e.mu.RUnlock()
	e.hudCtrl.Update(st)
	e.notifyUI()
}

// ClearLastIngestForGame clears e.lastIngest when gameID is empty (ResetTonight) or matches the deleted round
// so deleted/cleared rounds do not linger on the native HUD.
func (e *Engine) ClearLastIngestForGame(gameID string) {
	gid := strings.TrimSpace(gameID)
	e.mu.Lock()
	if e.lastIngest != nil && (gid == "" || e.lastIngest.GameID == gid) {
		e.lastIngest = nil
		e.lastIngestAt = ""
		e.lastIngestPushed = false
	}
	e.mu.Unlock()
	e.syncHUD()
}

// Snapshot returns a thread-safe copy of engine status for the local UI.
func (e *Engine) Snapshot() Snapshot {
	setupView := e.setupSyncSnapshot()
	nightView := e.nightSyncSnapshot()
	seq := e.StatusSeq()
	pendingCrew := e.getPendingCrewConfirm()
	lastSoloSkip, lastSoloSkipGID, liveCloudPaused, livePauseReason := e.getCrewStatusFlags()
	crewStats := e.crewCacheSummary()
	e.mu.RLock()
	defer e.mu.RUnlock()
	cloudProblem := ""
	if e.cloudStatus == "error" {
		cloudProblem = e.cloudProblem
	}
	var summoner *LocalSummoner
	if e.lcuStatus == lcu.StatusConnected && strings.TrimSpace(e.localGameName) != "" {
		summoner = &LocalSummoner{
			PUUID:         e.localPUUID,
			Name:          e.localGameName,
			TagLine:       e.localTagLine,
			ProfileIconID: e.localProfileIconID,
			Level:         e.localLevel,
		}
	}
	var floors []lcu.FloorEntry
	if e.floors != nil {
		floors = append([]lcu.FloorEntry(nil), e.floors.Entries...)
	}
	logsCopy := append([]LogEntry(nil), e.logs...)
	return Snapshot{
		Version:                       AppVersion,
		PID:                           os.Getpid(),
		ServerURL:                     e.cfg.ServerURL,
		RoomCode:                      e.cfg.RoomCode,
		RoomName:                      e.roomName,
		HasPin:                        e.hasPin,
		PinSet:                        strings.TrimSpace(e.cfg.Pin) != "",
		CloudStatus:                   e.cloudStatus,
		CloudError:                    e.cloudError,
		CloudProblem:                  cloudProblem,
		IncludeAllTeams:               e.cfg.IncludeAllTeams,
		LCUStatus:                     e.lcuStatus,
		LCUPort:                       e.lcuPort,
		LCUSource:                     e.lcuSource,
		IsElevated:                    e.isElevated,
		ProcessFound:                  e.processFound,
		ProcessPID:                    e.processPID,
		Phase:                         e.phase,
		WSConnected:                   e.wsConnected,
		LiveClientActive:              e.liveActive,
		ProtocolRegistered:            e.protoRegistered,
		HUDVisible:                    e.hudCtrl.IsVisible(),
		Floors:                        floors,
		LiveTelemetry:                 e.liveTelemetry,
		LastIngest:                    e.lastIngest,
		LastIngestAt:                  e.lastIngestAt,
		LastIngestPushed:              e.lastIngestPushed,
		PushedCount:                   e.pushedCount,
		Logs:                          logsCopy,
		StatusSeq:                     seq,
		Summoner:                      summoner,
		Account:                       e.accountContextLocked(),
		SetupSync:                     setupSyncLabel(setupView, e.cfg.RoomCode, e.cloudStatus == "connected"),
		NightSync:                     nightView.statusFor(e.cfg.ServerURL, e.cfg.RoomCode, e.cloudStatus == "connected"),
		ModeNotice:                    e.modeNoticeLocked(),
		Update:                        e.upd.Snapshot(),
		AcceptedDisclaimerVersion:     e.cfg.AcceptedDisclaimerVersion,
		AutoRecordSolo:                e.cfg.AutoRecordSolo,
		SeparateAccountLedgers:        e.cfg.SeparateAccountLedgers,
		LiveTelemetryCloudPaused:      liveCloudPaused,
		LiveTelemetryCloudPauseReason: livePauseReason,
		PendingCrewConfirm:            pendingCrew,
		LastSoloSkipNotice:            lastSoloSkip,
		LastSoloSkipGameID:            lastSoloSkipGID,
		CrewStats:                     crewStats,
	}
}

func (e *Engine) SetProtocolRegistered(ok bool) {
	e.mu.Lock()
	e.protoRegistered = ok
	e.mu.Unlock()
}

// AcceptDisclaimer records the disclaimer version confirmed by the user so the first-run modal only appears once per policy version.
func (e *Engine) AcceptDisclaimer(version string) {
	v := strings.TrimSpace(version)
	if v == "" {
		v = "2026-04-v1"
	}
	e.mu.Lock()
	if e.cfg.AcceptedDisclaimerVersion != v {
		e.cfg.AcceptedDisclaimerVersion = v
		e.saveConfigLocked()
	}
	e.mu.Unlock()
	e.notifyUI()
}

func (e *Engine) ToggleHUD() bool {
	vis := e.hudCtrl.Toggle()
	e.syncHUD()
	return vis
}

func (e *Engine) ShowHUD() {
	e.hudCtrl.Show()
	e.syncHUD()
}

func (e *Engine) HideHUD() {
	e.hudCtrl.Hide()
}

// BindRoom updates target server/room/pin and immediately verifies against the cloud API.
func (e *Engine) BindRoom(ctx context.Context, serverURL, roomInput, pin string, includeAllTeams *bool) error {
	extracted := protocol.ExtractJoinInput(roomInput)
	code := extracted.RoomCode
	srv := strings.TrimSpace(serverURL)
	if srv == "" && extracted.Server != "" {
		srv = extracted.Server
	}
	if strings.TrimSpace(pin) == "" && extracted.Pin != "" {
		pin = extracted.Pin
	}

	e.mu.Lock()
	prevSrv := e.cfg.ServerURL
	prevCode := e.cfg.RoomCode
	prevPin := e.cfg.Pin
	prevConnected := e.cloudStatus == "connected" && protocol.IsValidRoomCode(prevCode)
	var cancelPrevChamp context.CancelFunc
	if srv != "" {
		e.cfg.ServerURL = protocol.NormalizeServerURL(srv)
	}
	if code != "" {
		e.cfg.RoomCode = code
	} else if strings.TrimSpace(roomInput) == "" {
		e.cfg.RoomCode = ""
	}
	if prevCode != "" && e.cfg.RoomCode != prevCode {
		e.cloudTelemetryActive = false
		e.liveTelemetrySeq++
		cancelPrevChamp = e.cancelChampPush
		e.cancelChampPush = nil
	}
	trimmedPin := strings.TrimSpace(pin)
	if trimmedPin != "" {
		e.cfg.Pin = trimmedPin
	} else if e.cfg.RoomCode == "" || e.cfg.RoomCode != prevCode {
		// Switching rooms or unbinding clears stale PIN from a previous room;
		// re-binding the SAME room with an empty input preserves the saved PIN.
		e.cfg.Pin = ""
	}
	if includeAllTeams != nil {
		e.cfg.IncludeAllTeams = *includeAllTeams
	}
	e.telemetryPausedReason = ""
	curSrv := e.cfg.ServerURL
	curCode := e.cfg.RoomCode
	curPin := e.cfg.Pin
	targetAccountID := e.activeAccountID
	if targetAccountID == "" {
		targetAccountID = ManualAccountID
	}
	e.saveConfigLocked()
	e.mu.Unlock()

	if cancelPrevChamp != nil {
		cancelPrevChamp()
	}
	if prevConnected && prevCode != curCode {
		e.resetSetupSyncForRebind()
		go e.notifyAssistantDisconnected(prevSrv, prevCode, prevPin)
	}

	e.saveAccountCloudBinding(targetAccountID, AccountCloudBinding{
		ServerURL: curSrv,
		RoomCode:  curCode,
		Pin:       curPin,
	})
	if targetAccountID == ManualAccountID {
		e.mu.Lock()
		if curCode != "" {
			e.pendingSessionBind = &AccountCloudBinding{
				ServerURL: curSrv,
				RoomCode:  curCode,
				Pin:       curPin,
				Force:     false,
			}
		} else {
			e.pendingSessionBind = nil
		}
		e.mu.Unlock()
	}

	if curCode == "" {
		e.resetSetupSyncForRebind()
		e.mu.Lock()
		if e.activeAccountID == targetAccountID || (e.activeAccountID == "" && targetAccountID == ManualAccountID) {
			e.cloudStatus = "unbound"
			e.cloudError = ""
			e.cloudProblem = ""
			e.roomName = ""
			e.hasPin = false
			e.cloudTelemetryActive = false
			e.liveTelemetrySeq++
			cancelChamp := e.cancelChampPush
			e.cancelChampPush = nil
			e.mu.Unlock()
			if cancelChamp != nil {
				cancelChamp()
			}
		} else {
			e.mu.Unlock()
		}
		e.syncHUD()
		return nil
	}

	summary, err := e.cloudClient.VerifyRoom(ctx, curSrv, curCode, curPin)
	if err != nil {
		e.mu.Lock()
		if e.activeAccountID == targetAccountID || (e.activeAccountID == "" && targetAccountID == ManualAccountID) {
			e.setRoomErrorLocked(err)
		}
		e.mu.Unlock()
		e.addLog("error", fmt.Sprintf("绑定房间 %s 失败: %v", curCode, err))
		e.syncHUD()
		return err
	}

	e.mu.Lock()
	stillSameAccount := e.activeAccountID == targetAccountID || (e.activeAccountID == "" && targetAccountID == ManualAccountID)
	clearedPin := false
	if stillSameAccount {
		e.cloudStatus = "connected"
		e.cloudError = ""
		e.cloudProblem = ""
		e.telemetryPausedReason = ""
		e.roomName = summary.Room.Name
		e.hasPin = summary.HasPin
		if !summary.HasPin && e.cfg.Pin != "" {
			e.cfg.Pin = ""
			if e.pendingSessionBind != nil && strings.EqualFold(e.pendingSessionBind.RoomCode, curCode) {
				e.pendingSessionBind.Pin = ""
			}
			clearedPin = true
		}
	}
	e.mu.Unlock()
	if clearedPin {
		e.saveAccountCloudBinding(targetAccountID, AccountCloudBinding{
			ServerURL: curSrv,
			RoomCode:  curCode,
			Pin:       "",
		})
	}
	if !stillSameAccount {
		return nil
	}
	e.addLog("ok", fmt.Sprintf("已绑定云端房间 %s「%s」(%s)", curCode, summary.Room.Name, curSrv))
	e.syncHUD()
	e.startRoomSync(curSrv, curCode, summary.Status)
	return nil
}

// RepushLastIngest pushes the most recently captured post-game stats to the currently bound room.
func (e *Engine) RepushLastIngest(ctx context.Context) error {
	if e.IsOfflineCheckoutReadOnly() {
		return fmt.Errorf("当前处于「离线清分」只读模式，不能同步到网页房间")
	}
	e.mu.RLock()
	ing := e.lastIngest
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	status := e.cloudStatus
	e.mu.RUnlock()

	if ing == nil || len(ing.Players) == 0 {
		return fmt.Errorf("还没有打完的对局可以同步")
	}
	if ing.MatchOutcome == "remake" {
		return fmt.Errorf("最近一局是重开局，不用同步到网页")
	}
	if !protocol.IsValidRoomCode(code) || status != "connected" {
		return fmt.Errorf("请先绑定网页房间，再同步")
	}
	payloadToPush := *ing
	payloadToPush.Players = append([]cloud.MatchIngestPlayer(nil), ing.Players...)
	if rr := e.damage.RoundByGameID(payloadToPush.GameID); rr != nil && !rr.IsRemake {
		annotateIngestWithRoundAndRoster(&payloadToPush, rr, e.damage.Snapshot().Players)
	}
	payloadToPush.ForceRepush = true
	pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := e.cloudClient.PushMatchIngest(pCtx, srv, code, pin, payloadToPush)
	if err != nil {
		e.addLog("error", fmt.Sprintf("重新发送最近一局失败: %v", err))
		return err
	}
	e.mu.Lock()
	stored := payloadToPush
	stored.ForceRepush = false
	e.lastIngest = &stored
	if payloadToPush.GameID != "" {
		e.seenGameIDs[payloadToPush.GameID] = true
	}
	e.lastIngestPushed = true
	if !resp.Duplicate {
		e.pushedCount++
	}
	e.mu.Unlock()
	e.addLog("ok", fmt.Sprintf("已重新发送最近一局到房间 %s（%d人）", code, len(payloadToPush.Players)))
	return nil
}

// ListRecentMatches reads the currently logged-in account's last 40 match-history games (read-only LCU)
// and returns every counted ARAM / Hextech ARAM game so the user can inspect and import any recent match.
func (e *Engine) ListRecentMatches(ctx context.Context) (*RecentMatchesResult, error) {
	e.mu.RLock()
	client := e.lcuClient
	needHydrate := e.localPUUID == "" || !e.championsHydrated
	e.mu.RUnlock()
	if client == nil {
		return nil, fmt.Errorf("未检测到运行中的英雄联盟客户端，请先启动并登录游戏客户端")
	}
	if needHydrate {
		hCtx, hCancel := context.WithTimeout(ctx, 3*time.Second)
		e.ensureSummonerHydrated(hCtx, client, false)
		hCancel()
	}

	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	var hist map[string]any
	err := client.GetJSON(qCtx, "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=39", &hist)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("读取客户端近期战绩失败: %v", err)
	}

	// Track which gameIds are already in tonight's ledger (with exact roundId so "查看本局" selects directly)
	dsnap := e.damage.Snapshot()
	importedRoundID := make(map[string]string, len(dsnap.History))
	for _, r := range dsnap.History {
		if r.GameID != "" {
			importedRoundID[r.GameID] = r.ID
		}
	}

	rawGames := extractHistoryGames(hist)
	countedGameIDs := make([]string, 0, len(rawGames))
	for _, rawG := range rawGames {
		if gm, ok := rawG.(map[string]any); ok {
			if !lcu.ClassifyGame(gm).Counted {
				continue
			}
			if gid := lcu.AsIDString(gm["gameId"]); gid != "" && gid != "0" {
				countedGameIDs = append(countedGameIDs, gid)
			}
		}
	}
	// Warm L3 friends + L4 own counted ARAM co-play cache (priority newest 20, then progressive tail up to 40)
	// with bounded non-blocking wait so initial tables render immediately without hammering Tencent servers.
	e.warmCoplayCache(ctx, client, countedGameIDs, 3500*time.Millisecond)

	e.mu.RLock()
	localPUUID := e.localPUUID
	localName := e.localGameName
	e.mu.RUnlock()

	matches := make([]RecentMatchSummary, 0, len(rawGames))
	tableCands := make([]tableCandidate, 0, len(rawGames))
	pendingIDs := make([]string, 0)
	skippedOther := 0
	skippedByLabel := make(map[string]int)

	for _, rawG := range rawGames {
		gm, ok := rawG.(map[string]any)
		if !ok {
			continue
		}
		v := lcu.ClassifyGame(gm)
		if !v.Counted {
			skippedOther++
			lbl := v.Label
			if lbl == "" {
				lbl = "其他模式"
			}
			if strings.EqualFold(lcu.AsIDString(gm["gameType"]), "CUSTOM_GAME") {
				lbl += "自定义"
			}
			skippedByLabel[lbl]++
			continue
		}
		gid := lcu.AsIDString(gm["gameId"])
		if gid == "" || gid == "0" {
			continue
		}
		var champID, kills, deaths, assists, dmg int
		var win bool
		if parts, ok := gm["participants"].([]any); ok && len(parts) > 0 {
			if p0, ok := parts[0].(map[string]any); ok {
				champID = int(lcu.SafeInt64(p0["championId"]))
				if st, ok := p0["stats"].(map[string]any); ok {
					win, _ = st["win"].(bool)
					kills = int(lcu.SafeInt64(st["kills"]))
					deaths = int(lcu.SafeInt64(st["deaths"]))
					assists = int(lcu.SafeInt64(st["assists"]))
					dmg = int(lcu.SafeInt64(st["totalDamageDealtToChampions"]))
				}
			}
		}
		champName := ""
		if champID > 0 {
			champName = e.champs.Lookup(champID)
		}
		durSec := int(lcu.SafeInt64(gm["gameDuration"]))
		createdStr := ""
		endStr := ""
		createdAtMs := lcu.ExtractGameCreationMs(gm)
		if createdAtMs > 0 {
			ct := time.UnixMilli(createdAtMs).Local()
			createdStr = ct.Format("01-02 15:04")
			if durSec > 0 {
				endStr = ct.Add(time.Duration(durSec) * time.Second).Format("15:04")
			}
		} else if rawDate, ok := gm["gameCreationDate"].(string); ok && strings.TrimSpace(rawDate) != "" {
			if ts, pErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawDate)); pErr == nil {
				createdAtMs = ts.UnixMilli()
				createdStr = ts.Local().Format("01-02 15:04")
				if durSec > 0 {
					endStr = ts.Local().Add(time.Duration(durSec) * time.Second).Format("15:04")
				}
			} else if ts, pErr := time.Parse(time.RFC3339, strings.TrimSpace(rawDate)); pErr == nil {
				createdAtMs = ts.UnixMilli()
				createdStr = ts.Local().Format("01-02 15:04")
				if durSec > 0 {
					endStr = ts.Local().Add(time.Duration(durSec) * time.Second).Format("15:04")
				}
			}
		}

		// Annotate crew badge & table candidate directly from cached L1-L4 data (0 blocking!)
		var crewLabel, crewKind string
		var crewSize int
		var crewNames []string
		isRemake := lcu.IsRemake(gm)
		abortedSolo := false
		eogResult := ""
		e.crew.mu.Lock()
		rec := e.crew.coplayByGameID[gid]
		e.crew.mu.Unlock()
		impRID := importedRoundID[gid]
		archDate, _ := e.damage.ArchivedGameDate(gid)

		if rec != nil {
			if rec.IsRemake {
				isRemake = true
			}
			if rec.EndOfGameResult != "" {
				eogResult = rec.EndOfGameResult
			}
			if durSec <= 0 && rec.DurationSec > 0 {
				durSec = rec.DurationSec
				if createdAtMs > 0 {
					endStr = time.UnixMilli(createdAtMs).Local().Add(time.Duration(durSec) * time.Second).Format("15:04")
				}
			}
			evalPlayers := make([]cloud.MatchIngestPlayer, 0, len(rec.CoPlayers)+1)
			evalPlayers = append(evalPlayers, cloud.MatchIngestPlayer{
				PUUID:        localPUUID,
				SummonerName: localName,
			})
			for _, cm := range rec.CoPlayers {
				sn := cm.DisplayName
				if cm.TagLine != "" && sn != "" && !strings.Contains(sn, "#") {
					sn = sn + "#" + cm.TagLine
				}
				evalPlayers = append(evalPlayers, cloud.MatchIngestPlayer{
					PUUID:        cm.PUUID,
					SummonerName: sn,
				})
			}
			ev := e.evaluateMatchCrewWithRemake(ctx, nil, gid, createdAtMs, rec.IsCustom, isRemake, evalPlayers, false)
			humanCnt := rec.HumanCount
			if humanCnt <= 0 {
				humanCnt = len(evalPlayers)
			}
			if (isRemake && humanCnt < 2) || ev.Source == "L1_custom_solo" {
				abortedSolo = true
				crewLabel = "单人自定义(未成桌)"
				crewKind = "solo"
				crewSize = humanCnt
			} else {
				crewLabel = ev.BadgeLabel
				crewKind = ev.BadgeKind
				crewSize = ev.CrewSize
				if len(ev.CrewDisplay) > 0 {
					crewNames = ev.CrewDisplay
				} else if len(ev.SuspectedNames) > 0 {
					crewNames = ev.SuspectedNames
				}
			}

			tableCands = append(tableCands, tableCandidate{
				GameID:          gid,
				QueueName:       v.Label,
				CreatedAtMs:     createdAtMs,
				DurationSec:     durSec,
				IsCustom:        rec.IsCustom,
				IsRemake:        isRemake,
				EndOfGameResult: eogResult,
				HumanCount:      humanCnt,
				Eval:            ev,
				CrewMembers:     e.extractEvalTableMembers(ev, rec),
				AlreadyImported: impRID != "",
				ArchivedDate:    archDate,
			})
		} else {
			pendingIDs = append(pendingIDs, gid)
		}

		matches = append(matches, RecentMatchSummary{
			GameID:          gid,
			QueueID:         int(lcu.SafeInt64(gm["queueId"])),
			QueueName:       v.Label,
			Hextech:         v.Hextech,
			ChampionID:      champID,
			ChampionName:    champName,
			Win:             win,
			Kills:           kills,
			Deaths:          deaths,
			Assists:         assists,
			Damage:          dmg,
			DurationSec:     durSec,
			CreatedAt:       createdStr,
			CreatedAtMs:     createdAtMs,
			EndAt:           endStr,
			IsRemake:        isRemake,
			AbortedSolo:     abortedSolo,
			EndOfGameResult: eogResult,
			AlreadyImported: impRID != "",
			ImportedRoundID: impRID,
			ArchivedDate:    archDate,
			CrewLabel:       crewLabel,
			CrewBadgeKind:   crewKind,
			CrewSize:        crewSize,
			CrewNames:       crewNames,
		})
	}

	tables, confirmedTables, soloIDs, abortedIDs, tableIDByGame := clusterRecentMatchesIntoTables(tableCands)
	for i := range matches {
		if tid := tableIDByGame[matches[i].GameID]; tid != "" {
			matches[i].TableID = tid
		}
	}

	skippedSummary := ""
	if len(skippedByLabel) > 0 {
		type kv struct {
			k string
			v int
		}
		parts := make([]kv, 0, len(skippedByLabel))
		for k, v := range skippedByLabel {
			parts = append(parts, kv{k, v})
		}
		sort.SliceStable(parts, func(i, j int) bool {
			if parts[i].v != parts[j].v {
				return parts[i].v > parts[j].v
			}
			return parts[i].k < parts[j].k
		})
		labels := make([]string, 0, len(parts))
		for _, p := range parts {
			labels = append(labels, fmt.Sprintf("%s ×%d", p.k, p.v))
		}
		skippedSummary = strings.Join(labels, "、")
	}

	snap := e.Snapshot()
	return &RecentMatchesResult{
		Summoner:            snap.Summoner,
		Matches:             matches,
		Tables:              tables,
		ConfirmedTableCount: confirmedTables,
		SoloMatches:         soloIDs,
		AbortedMatches:      abortedIDs,
		PendingMatches:      pendingIDs,
		SkippedOtherCount:   skippedOther,
		SkippedSummary:      skippedSummary,
	}, nil
}

// PullMatchByID fetches a specific ARAM / Hextech ARAM game from the local LCU match history,
// settles it locally under the currently selected mode, and pushes it to cloud if bound.
func (e *Engine) PullMatchByID(ctx context.Context, gameID string) (*cloud.MatchIngestPayload, error) {
	return e.pullMatchByIDWithMode(ctx, gameID, "")
}

func (e *Engine) pullMatchByIDWithMode(ctx context.Context, gameID string, modeOverride damage.Mode) (*cloud.MatchIngestPayload, error) {
	gid := strings.TrimSpace(gameID)
	if gid == "" || gid == "0" {
		return e.PullLatestMatch(ctx)
	}
	for _, ch := range gid {
		if ch < '0' || ch > '9' {
			return nil, fmt.Errorf("无效的对局 ID: %s", gid)
		}
	}

	e.mu.RLock()
	client := e.lcuClient
	needHydrate := e.localPUUID == "" || !e.championsHydrated
	e.mu.RUnlock()
	if client == nil {
		return nil, fmt.Errorf("未检测到运行中的英雄联盟客户端，请先启动游戏客户端")
	}
	if needHydrate {
		hCtx, hCancel := context.WithTimeout(ctx, 2*time.Second)
		e.ensureSummonerHydrated(hCtx, client, false)
		hCancel()
	}

	e.mu.RLock()
	puuid := e.localPUUID
	sid := e.localSummonerID
	curPhase := e.phase
	lastGID := e.lastActiveGameID
	e.mu.RUnlock()
	// Only restore floors captured for THIS exact gameId (or unbound live floors if this is the
	// just-finished active match and we haven't entered a new ChampSelect), never contaminating a
	// historical match with another game's live e.floors; never pull 5 random enemies just because
	// Tab 0 is in custom10 (real custom matches are auto-detected via isCustom inside NormalizeMatchDetail).
	isJustFinished := curPhase != "ChampSelect" && lastGID != "" && gid == lastGID
	floors := e.floorsForGame(gid, isJustFinished)
	if floors != nil {
		e.recordGameFloors(gid, floors)
	}
	includeAll := modeOverride == damage.ModeCustom10

	dCtx, dCancel := context.WithTimeout(ctx, 5*time.Second)
	var detail map[string]any
	dErr := client.GetJSON(dCtx, "/lol-match-history/v1/games/"+gid, &detail)
	dCancel()
	if dErr != nil || len(detail) == 0 {
		return nil, fmt.Errorf("读取对局 %s 详情失败: %v", gid, dErr)
	}
	if v := lcu.ClassifyGame(detail); !v.Counted {
		lbl := v.Label
		if lbl == "" {
			lbl = "其他模式"
		}
		return nil, fmt.Errorf("该局是%s，不是极地大乱斗 / 海克斯大乱斗，无法导入", lbl)
	}
	p := lcu.NormalizeMatchDetail(detail, puuid, sid, floors, e.champs, includeAll)
	if len(p.Players) == 0 && p.MatchOutcome != "remake" {
		return nil, fmt.Errorf("对局 %s 中没有可解析的玩家伤害数据", gid)
	}
	if rec := lcu.ExtractCoplayFromMatchDetail(detail, puuid, sid); rec != nil {
		e.storeCoplayRecord(rec)
	}
	if date, ok := e.damage.ArchivedGameDate(p.GameID); ok {
		return nil, fmt.Errorf("这局已经存进「按日期」里 %s 那晚，不会重复计算", date)
	}
	e.addLog("info", fmt.Sprintf("手动导入历史战绩（仅写入本地算分板）：%s (gameId=%s · %d人)", p.QueueName, p.GameID, len(p.Players)))
	useLiveGroups := isJustFinished && modeOverride == ""
	if err := e.deliverMatchIngestFullWithLiveGroups(ctx, client, p, true, lcu.ExtractGameCreationMs(detail), modeOverride, false, useLiveGroups); err != nil {
		return nil, err
	}
	cp := p
	return &cp, nil
}

// PullLatestMatch manually reads the latest ARAM / Hextech ARAM match from the connected LCU client
// (checking active EOG screens first, then recent match history), settles it locally, and syncs to cloud if bound.
// Unlike automatic background polling, an explicit user pull allows importing a match that finished before launch.
func (e *Engine) PullLatestMatch(ctx context.Context) (*cloud.MatchIngestPayload, error) {
	e.mu.RLock()
	client := e.lcuClient
	needHydrate := e.localPUUID == ""
	e.mu.RUnlock()
	if client == nil {
		return nil, fmt.Errorf("未检测到运行中的英雄联盟客户端，请先启动游戏客户端")
	}
	if needHydrate {
		hCtx, hCancel := context.WithTimeout(ctx, 2*time.Second)
		e.ensureSummonerHydrated(hCtx, client, false)
		hCancel()
	}

	e.mu.RLock()
	puuid := e.localPUUID
	sid := e.localSummonerID
	curPhase := e.phase
	lastGID := e.lastActiveGameID
	e.mu.RUnlock()

	var payload *cloud.MatchIngestPayload
	var createdAtMs int64
	fromLiveMatch := false

	// 1. Check live EOG endpoints first (if user is currently on the post-game screen)
	for _, ep := range []string{"/lol-end-of-game/v1/eog-stats-block", "/lol-end-of-game/v1/gameclient-eog-stats-block"} {
		qCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		var raw map[string]any
		err := client.GetJSON(qCtx, ep, &raw)
		cancel()
		if err != nil || len(raw) == 0 {
			continue
		}
		unwrapped := lcu.UnwrapEogPayload(raw)
		if len(unwrapped) == 0 || !lcu.IsAramOrHextechGame(unwrapped) {
			continue
		}
		eogGID := lcu.AsIDString(unwrapped["gameId"])
		if eogGID == "0" {
			eogGID = ""
		}
		isLiveMatchEog := e.canBindUnboundLiveFloors(eogGID)
		floors := e.floorsForGame(eogGID, isLiveMatchEog)
		if eogGID != "" && floors != nil {
			e.recordGameFloors(eogGID, floors)
		}
		p := lcu.NormalizeEogStatsBlockWithLocal(unwrapped, puuid, sid, floors, e.champs, false)
		if len(p.Players) == 0 && p.MatchOutcome != "remake" {
			continue
		}
		if p.MatchOutcome != "remake" && p.GameID != "" && lcu.IsHextechQueueOrMode(unwrapped) && !lcu.HasAnyAugments(p.Players) {
			e.backfillAugments(ctx, client, &p)
		}
		payload = &p
		createdAtMs = time.Now().UnixMilli()
		fromLiveMatch = isLiveMatchEog
		break
	}

	// 2. Fallback to recent match history (last 40 games) for latest ARAM / Hextech ARAM game
	if payload == nil {
		qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var hist map[string]any
		err := client.GetJSON(qCtx, "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=39", &hist)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("读取客户端历史战绩失败: %v", err)
		}
		for _, rawG := range extractHistoryGames(hist) {
			gm, ok := rawG.(map[string]any)
			if !ok || !lcu.IsAramOrHextechGame(gm) {
				continue
			}
			gid := lcu.AsIDString(gm["gameId"])
			if gid == "" || gid == "0" {
				continue
			}
			dCtx, dCancel := context.WithTimeout(ctx, 4*time.Second)
			var detail map[string]any
			dErr := client.GetJSON(dCtx, "/lol-match-history/v1/games/"+gid, &detail)
			dCancel()
			if dErr != nil || len(detail) == 0 {
				continue
			}
			isJustFinished := curPhase != "ChampSelect" && lastGID != "" && gid == lastGID
			floors := e.floorsForGame(gid, isJustFinished)
			if floors != nil {
				e.recordGameFloors(gid, floors)
			}
			p := lcu.NormalizeMatchDetail(detail, puuid, sid, floors, e.champs, false)
			if len(p.Players) == 0 && p.MatchOutcome != "remake" {
				continue
			}
			// Skip 1-person aborted custom rooms (e.g. Abort_TooFewPlayers practice rooms) when pulling latest real game.
			if p.MatchOutcome == "remake" && len(p.Players) < 2 {
				continue
			}
			if rec := lcu.ExtractCoplayFromMatchDetail(detail, puuid, sid); rec != nil {
				e.storeCoplayRecord(rec)
			}
			createdAtMs = lcu.ExtractGameCreationMs(detail)
			payload = &p
			fromLiveMatch = isJustFinished
			break
		}
	}

	if payload == nil {
		return nil, fmt.Errorf("最近 40 局里没有极地大乱斗 / 海克斯大乱斗（召唤师峡谷、斗魂竞技场、人机等其他模式不计入）")
	}

	if date, ok := e.damage.ArchivedGameDate(payload.GameID); ok {
		return nil, fmt.Errorf("最近这局已经存进「按日期」里 %s 那晚（结束今晚时存的），不会重复计算", date)
	}
	e.addLog("info", fmt.Sprintf("手动拉取客户端最近战绩：%s (gameId=%s · %d人)", payload.QueueName, payload.GameID, len(payload.Players)))
	if err := e.deliverMatchIngestFullWithLiveGroups(ctx, client, *payload, true, createdAtMs, "", true, fromLiveMatch); err != nil {
		return nil, err
	}
	cp := *payload
	return &cp, nil
}

// ApplyURI handles a `hexaram://connect?server=...&room=...&pin=...` invocation.
func (e *Engine) ApplyURI(ctx context.Context, rawURI string) error {
	params, err := protocol.ParseHexAramURI(rawURI)
	if err != nil {
		e.addLog("warn", fmt.Sprintf("无效的 hexaram:// 链接: %v", err))
		return err
	}
	// If currently holding a disconnected account's read-only checkout view, leave checkout first so
	// clicking hexaram://connect never mutates the disconnected account's cloud binding.
	if e.IsOfflineCheckoutReadOnly() {
		e.ExitOfflineCheckout()
	}
	e.addLog("info", fmt.Sprintf("收到一键协议拉起：房号 %s (%s)", params.RoomCode, params.Server))
	if err := e.BindRoom(ctx, params.Server, params.RoomCode, params.Pin, nil); err != nil {
		return err
	}
	// When invoked via hexaram://connect BEFORE launching LOL, hand off once to the first real account.
	e.mu.Lock()
	if e.activeAccountID == ManualAccountID && e.cfg.RoomCode != "" {
		e.pendingSessionBind = &AccountCloudBinding{
			ServerURL: e.cfg.ServerURL,
			RoomCode:  e.cfg.RoomCode,
			Pin:       e.cfg.Pin,
			Force:     true,
		}
	}
	e.mu.Unlock()
	return nil
}

// RunDemoSimulation executes an end-to-end simulation:
// 1. Pushes simulated mid-game live telemetry (1F-5F floors, KDA, item gold, pentakill event)
// 2. Pushes exact post-game match stats (damage, taken, healing, gold, banned augment 1025)
func (e *Engine) RunDemoSimulation(ctx context.Context, fast bool) (*cloud.MatchIngestPayload, error) {
	e.mu.RLock()
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	e.mu.RUnlock()

	if !protocol.IsValidRoomCode(code) {
		return nil, fmt.Errorf("请先输入或绑定 4~16 位云端房间码再运行演示推送")
	}

	e.addLog("info", fmt.Sprintf("开始全链路演示推送 -> %s / 房号 %s", srv, code))

	// Step 1: Live in-game telemetry tick 0 & tick 1
	for tick := 0; tick < 2; tick++ {
		live := cloud.BuildDemoLiveTelemetry(tick)
		if err := e.cloudClient.PushLiveTelemetry(ctx, srv, code, pin, live); err != nil {
			e.addLog("error", fmt.Sprintf("演示实时遥测推送失败: %v", err))
			return nil, err
		}
		liveCopy := live
		e.mu.Lock()
		e.liveTelemetry = &liveCopy
		e.phase = "InProgress"
		e.mu.Unlock()
		e.syncHUD()

		delay := 1200 * time.Millisecond
		if fast {
			delay = 120 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	e.addLog("ok", "已推送对局中实时遥测（1F-5F 楼层 / KDA / 实时装备经济 / 五杀播报）")

	// Step 2: EndOfGame exact damage ingest
	ingest := cloud.BuildDemoMatchIngest()
	resp, err := e.cloudClient.PushMatchIngest(ctx, srv, code, pin, ingest)
	if err != nil {
		e.addLog("error", fmt.Sprintf("演示局末精准战绩推送失败: %v", err))
		return nil, err
	}

	ingestCopy := ingest
	e.mu.Lock()
	e.liveTelemetry = nil
	e.lastIngest = &ingestCopy
	e.lastIngestAt = time.Now().Format("15:04:05")
	e.lastIngestPushed = true
	e.phase = "EndOfGame"
	if !resp.Duplicate {
		e.pushedCount++
	}
	e.mu.Unlock()
	e.syncHUD()

	e.addLog("ok", fmt.Sprintf("演示赛后精准战绩已送达（%d人，最高伤害 %d，检出禁选海克斯 ×%d）",
		len(ingest.Players), ingest.Players[0].Damage, len(ingest.BannedAugmentsDetected)))
	return &ingest, nil
}

// Run starts background LCU discovery, WebSocket listener, and live-game telemetry loops.
func (e *Engine) Run(ctx context.Context) {
	// Clean up any leftover .old backup files from a recent self-update
	updater.CleanupOldBinariesAsync(updater.ResolveExecutablePath(), e.dataDir)

	if !e.disableAutoUpdate {
		go e.runUpdateLoop(ctx)
	}

	// Initial room verify for cold-start _manual workspace (scoped strictly to ManualAccountID so
	// a concurrent LCU login to a real account is never overwritten by _manual's saved binding).
	e.mu.RLock()
	initCode := e.cfg.RoomCode
	initSrv := e.cfg.ServerURL
	initPin := e.cfg.Pin
	e.mu.RUnlock()
	if initCode != "" {
		go e.verifyBoundRoomForAccount(ManualAccountID, initSrv, initCode, initPin)
	}

	// Start Live Client Data API (127.0.0.1:2999) poller in parallel
	go e.runLiveClientLoop(ctx)

	// Main LCU discovery + WebSocket + phase monitor loop
	for {
		if ctx.Err() != nil {
			return
		}
		opts := e.discoverOpts
		if opts.ProbeFn == nil {
			opts.ProbeFn = lcu.ProbeCredentials
		}
		res := lcu.Discover(opts)

		e.mu.Lock()
		prevStatus := e.lcuStatus
		e.lcuStatus = res.Status
		e.isElevated = res.IsElevated
		e.processFound = res.ProcessFound
		e.processPID = res.ProcessPID
		if res.Creds != nil {
			e.lcuPort = res.Creds.Port
			e.lcuSource = res.Creds.Source
		} else {
			e.lcuPort = 0
			e.lcuSource = ""
		}
		e.mu.Unlock()

		if res.Status != lcu.StatusConnected || res.Creds == nil {
			if prevStatus != res.Status {
				if res.Status == lcu.StatusElevationRequired {
					e.addLog("warn", "检测到英雄联盟以管理员权限运行（常见于 WeGame 启动），请点击「以管理员身份重启助手」读取参数")
				} else if prevStatus == lcu.StatusConnected {
					e.addLog("warn", "英雄联盟客户端已断开，等待重新连接...")
				}
				e.syncHUD()
			}
			waitDur := 3 * time.Second
			if res.Status == lcu.StatusElevationRequired {
				// Avoid repeatedly invoking WMI while waiting for the user to click UAC relaunch
				waitDur = 10 * time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(waitDur):
			}
			continue
		}

		e.addLog("ok", fmt.Sprintf("已连接到本机 LOL 客户端 (127.0.0.1:%d, 来源: %s)", res.Creds.Port, res.Creds.Source))
		e.runConnectedLCUSession(ctx, *res.Creds)

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (e *Engine) runUpdateLoop(ctx context.Context) {
	// Wait briefly so initial UI paint and LCU discovery stay instant.
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Second):
	}

	doCheck := func() {
		if !e.upd.Snapshot().AutoCheck {
			return
		}
		cCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		e.upd.CheckNow(cCtx)
		e.upd.TryAutoInstallIfIdle()
	}

	doCheck()

	checkTicker := time.NewTicker(4 * time.Hour)
	defer checkTicker.Stop()
	idleTicker := time.NewTicker(15 * time.Second)
	defer idleTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-checkTicker.C:
			doCheck()
		case <-idleTicker.C:
			e.upd.TryAutoInstallIfIdle()
		}
	}
}

func (e *Engine) runConnectedLCUSession(ctx context.Context, creds lcu.Credentials) {
	client := lcu.NewClient(creds, 4*time.Second)
	e.mu.Lock()
	e.lcuClient = client
	e.summonerProfileCache = make(map[string]cachedProfile)
	e.championsHydrated = false
	e.itemsHydrated = false
	e.seenSeeded = false
	e.mu.Unlock()
	defer func() {
		// Clear cloud live telemetry BEFORE resetLCUSessionState() so crew/cloudTelemetryActive
		// flags remain intact during the retract decision, then clean up and repaint HUD.
		if ctx.Err() == nil {
			clearCtx, cancelClear := context.WithTimeout(ctx, 3*time.Second)
			e.clearCloudLiveTelemetry(clearCtx, true)
			cancelClear()
		}
		client.CloseIdleConnections()
		e.resetLCUSessionState()
		e.syncHUD()
	}()

	// Hydrate current summoner, champion/item dictionaries, and seed existing match IDs.
	initCtx, cancelInit := context.WithTimeout(ctx, 6*time.Second)
	e.ensureSummonerHydrated(initCtx, client, true)
	cancelInit()

	// Query real gameflow phase BEFORE polling lobby so restarting mid-game (InProgress / ChampSelect)
	// never mistakes a 404 /lol-lobby/v2/lobby for an idle "None" phase and clears Tab 0's live roster.
	lastPhase := ""
	if fatal := e.handlePhaseQuery(ctx, client, &lastPhase); fatal {
		return
	}
	if lastPhase == "" || lastPhase == "Matchmaking" || lastPhase == "ReadyCheck" ||
		lastPhase == "ChampSelect" || lastPhase == "GameStart" || lastPhase == "InProgress" || lastPhase == "Reconnect" {
		pollCtx, cancelPoll := context.WithTimeout(ctx, 3*time.Second)
		e.pollLobby(pollCtx, client)
		cancelPoll()
		if lastPhase != "" {
			e.latchLobbyForMatch(true)
		}
		e.applyCurrentFloorsToDamage()
	}

	// Start LCU WebSocket listener in background for zero-delay ChampSelect/EndOfGame events
	wsEvents := make(chan lcu.WSEvent, 32)
	wsCtx, cancelWS := context.WithCancel(ctx)
	defer cancelWS()

	go func() {
		for wsCtx.Err() == nil {
			ws, err := lcu.DialWS(wsCtx, creds)
			if err != nil {
				e.mu.Lock()
				e.wsConnected = false
				e.mu.Unlock()
				select {
				case <-wsCtx.Done():
					return
				case <-time.After(3 * time.Second):
				}
				continue
			}
			e.mu.Lock()
			e.wsConnected = true
			e.mu.Unlock()
			e.addLog("info", "LCU WebSocket 实时事件流已订阅（大厅成员 + 选人楼层 + 赛后结算零延迟同步）")

			_ = ws.Listen(wsCtx, wsEvents)
			_ = ws.Close()
			e.mu.Lock()
			e.wsConnected = false
			e.mu.Unlock()
			select {
			case <-wsCtx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()

	// Fallback phase polling every 2.5s (handles disconnect detection + WS drop resilience)
	ticker := time.NewTicker(2500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-wsEvents:
			e.handleWSEvent(ctx, client, ev, &lastPhase)
		case <-ticker.C:
			if fatal := e.handlePhaseQuery(ctx, client, &lastPhase); fatal {
				return
			}
		}
	}
}

func (e *Engine) resetLCUSessionState() {
	e.accountMu.Lock()
	defer e.accountMu.Unlock()

	e.mu.Lock()
	prevAccountMode := e.accountMode
	prevAccountID := e.activeAccountID
	prevAccountName := e.accountName
	wasConnected := e.lcuStatus == lcu.StatusConnected
	e.lcuClient = nil
	e.lcuStatus = lcu.StatusClientNotRunning
	e.lcuPort = 0
	e.lcuSource = ""
	e.wsConnected = false
	e.localPUUID = ""
	e.localSummonerID = 0
	e.localGameName = ""
	e.localTagLine = ""
	e.localProfileIconID = 0
	e.localLevel = 0
	e.lastSummonerCheck = time.Time{}
	e.lobbySkipLabel = ""
	e.sessionSkipLabel = ""
	e.sessionModeKnown = false
	e.sessionModeGID = ""
	e.sessionFetchTried = ""
	e.summonerProfileCache = make(map[string]cachedProfile)
	e.assetCache = make(map[string]cachedAsset)
	e.floors = nil
	e.floorsGameID = ""
	e.phase = "None"
	e.lastChampSelectSig = ""
	e.liveTelemetry = nil
	e.lastIngest = nil
	e.lastIngestAt = ""
	e.lastIngestPushed = false
	e.seenGameIDs = make(map[string]bool)
	e.capturedGameIDs = make(map[string]bool)
	e.lastActiveGameID = ""
	e.lastActiveGIDReachedInGame = false
	e.gameIDQueriedForMatch = false
	e.postGameSettled = false
	e.inFlightEog = make(map[string]bool)
	e.championsHydrated = false
	e.itemsHydrated = false
	e.seenSeeded = false
	e.liveTelemetrySeq++
	cancelChamp := e.cancelChampPush
	e.cancelChampPush = nil
	e.mu.Unlock()
	if cancelChamp != nil {
		cancelChamp()
	}
	e.resetCrewState()
	e.damage.ClearLiveLobby()

	if prevAccountMode == AccountModeAccount && (prevAccountID == "" || prevAccountID == ManualAccountID) {
		// One ledger for every account: closing the client changes nothing about tonight's games.
		e.mu.Lock()
		e.accountMode = AccountModeManual
		e.activeAccountID = ManualAccountID
		e.accountPUUID = ""
		e.accountName = ""
		e.accountTagLine = ""
		e.mu.Unlock()
		e.syncHUD()
		if wasConnected {
			e.addLog("warn", "英雄联盟客户端已断开，今晚的记录都还在；重新打开客户端（换号也行）会接着记在同一个算分板里")
		}
	} else if prevAccountMode == AccountModeAccount && prevAccountID != "" && prevAccountID != ManualAccountID {
		dsnap := e.damage.Snapshot()
		if !dsnap.IsDemo && len(dsnap.History) > 0 {
			e.mu.Lock()
			e.accountMode = AccountModeOfflineCheckout
			e.cloudStatus = "unbound"
			e.cloudError = ""
			e.telemetryPausedReason = ""
			e.cloudTelemetryActive = false
			e.mu.Unlock()
			e.damage.SetReadOnly(true)
			disp := prevAccountName
			if disp == "" {
				disp = prevAccountID
			}
			e.addLog("info", fmt.Sprintf("客户端已关闭：保留「%s」今晚 %d 局只读离线清分视图，重新登录新号后将自动切换", disp, len(dsnap.History)))
		} else {
			e.switchToManualWorkspaceLocked()
			if wasConnected {
				e.addLog("warn", "英雄联盟客户端已断开，等待重新连接...")
			}
		}
	} else if wasConnected {
		e.addLog("warn", "英雄联盟客户端已断开，等待重新连接...")
	}
}

func (e *Engine) ensureSummonerHydrated(ctx context.Context, client *lcu.Client, seedHistory bool) {
	if client == nil {
		return
	}
	e.mu.RLock()
	hasPUUID := e.localPUUID != ""
	e.mu.RUnlock()

	acquiredNow := false
	if !hasPUUID {
		var cur struct {
			PUUID         string      `json:"puuid"`
			SummonerID    json.Number `json:"summonerId"`
			GameName      string      `json:"gameName"`
			DisplayName   string      `json:"displayName"`
			TagLine       string      `json:"tagLine"`
			ProfileIconID json.Number `json:"profileIconId"`
			SummonerLevel json.Number `json:"summonerLevel"`
		}
		if err := client.GetJSON(ctx, "/lol-summoner/v1/current-summoner", &cur); err == nil {
			name := strings.TrimSpace(cur.GameName)
			if name == "" {
				name = strings.TrimSpace(cur.DisplayName)
			}
			switched, firstAcq := e.applyCurrentSummoner(ctx, client, summonerInfo{
				PUUID:         cur.PUUID,
				SummonerID:    lcu.SafeInt64(cur.SummonerID),
				Name:          name,
				TagLine:       strings.TrimSpace(cur.TagLine),
				ProfileIconID: int(lcu.SafeInt64(cur.ProfileIconID)),
				Level:         int(lcu.SafeInt64(cur.SummonerLevel)),
			})
			acquiredNow = switched || firstAcq
		}
	}

	e.hydrateDictionariesAndHistory(ctx, client, seedHistory, acquiredNow)
}

func (e *Engine) hydrateDictionariesAndHistory(ctx context.Context, client *lcu.Client, seedHistory bool, forceReseed bool) {
	if client == nil {
		return
	}
	e.mu.RLock()
	champsDone := e.championsHydrated
	itemsDone := e.itemsHydrated
	seededDone := e.seenSeeded
	e.mu.RUnlock()

	if !champsDone || forceReseed {
		if count := e.champs.HydrateFromLCU(ctx, client); count > 0 {
			e.mu.Lock()
			firstChamps := !e.championsHydrated
			e.championsHydrated = true
			e.mu.Unlock()
			if firstChamps {
				e.addLog("info", fmt.Sprintf("已加载客户端本地英雄名映射 (%d 名英雄)", count))
			}
		}
	}

	if !itemsDone || forceReseed {
		if count := e.items.HydrateFromLCU(ctx, client); count > 0 {
			e.mu.Lock()
			e.itemsHydrated = true
			e.mu.Unlock()
		}
	}

	if seedHistory && (!seededDone || forceReseed) {
		if e.seedSeenMatches(ctx, client) {
			e.mu.Lock()
			e.seenSeeded = true
			e.mu.Unlock()
		}
	}
}

func (e *Engine) handleCurrentSummonerEvent(ctx context.Context, client *lcu.Client, raw json.RawMessage) {
	var cur struct {
		PUUID         string      `json:"puuid"`
		SummonerID    json.Number `json:"summonerId"`
		GameName      string      `json:"gameName"`
		DisplayName   string      `json:"displayName"`
		TagLine       string      `json:"tagLine"`
		ProfileIconID json.Number `json:"profileIconId"`
		SummonerLevel json.Number `json:"summonerLevel"`
	}
	if err := lcu.DecodeJSONUseNumber(raw, &cur); err != nil {
		return
	}
	puuid := lcu.CleanPUUID(cur.PUUID)
	sid := lcu.SafeInt64(cur.SummonerID)
	if puuid == "" && sid == 0 {
		return
	}
	name := strings.TrimSpace(cur.GameName)
	if name == "" {
		name = strings.TrimSpace(cur.DisplayName)
	}

	accountSwitched, firstAcquire := e.applyCurrentSummoner(ctx, client, summonerInfo{
		PUUID:         puuid,
		SummonerID:    sid,
		Name:          name,
		TagLine:       strings.TrimSpace(cur.TagLine),
		ProfileIconID: int(lcu.SafeInt64(cur.ProfileIconID)),
		Level:         int(lcu.SafeInt64(cur.SummonerLevel)),
	})

	if firstAcquire || accountSwitched {
		e.mu.RLock()
		curPhase := e.phase
		e.mu.RUnlock()
		if client != nil {
			seedHist := !isPostGamePhase(curPhase)
			hCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			e.hydrateDictionariesAndHistory(hCtx, client, seedHist, true)
			e.pollLobby(hCtx, client)
		}
	}
}

func isPostGamePhase(phase string) bool {
	return phase == "WaitingForStats" || phase == "PreEndOfGame" || phase == "EndOfGame"
}

// hasPendingPostGameLocked reports whether an async post-game settlement is still pending or in flight,
// including when the user already clicked "Play Again" into Lobby / left to None before EOG finished.
func (e *Engine) hasPendingPostGameLocked(curPhase string) bool {
	if e.postGameInFlight || len(e.inFlightEog) > 0 {
		return true
	}
	return isPostGamePhase(curPhase) && !e.postGameSettled
}

// reconcileAfterPostGameDrain applies any deferred Lobby poll or None cleanup once all in-flight EOG
// goroutines finish, ensuring quick post-game Play Again / Leave Lobby transitions stay accurate
// without wiping Tab 0's locked manual teams mid-settlement.
func (e *Engine) reconcileAfterPostGameDrain(ctx context.Context, client *lcu.Client) {
	e.mu.RLock()
	stillBusy := e.postGameInFlight || len(e.inFlightEog) > 0
	curPhase := e.phase
	if client == nil {
		client = e.lcuClient
	}
	e.mu.RUnlock()
	if stillBusy || (ctx != nil && ctx.Err() != nil) {
		return
	}
	switch curPhase {
	case "Lobby":
		if client != nil {
			go e.pollLobby(ctx, client)
		}
	case "None":
		e.clearLatestLobbyHandoff()
		crewChanged := e.clearActiveMatchCrewContext()
		lobbyCleared := e.damage.ClearLiveLobby()
		if lobbyCleared {
			e.addLog("info", "客户端当前不在游戏房间内，已清空实时大厅名单")
		}
		if crewChanged || lobbyCleared {
			e.syncHUD()
		}
	}
}

func extractHistoryGames(hist map[string]any) []any {
	if hist == nil {
		return nil
	}
	if gamesObj, ok := hist["games"].(map[string]any); ok {
		if list, ok := gamesObj["games"].([]any); ok {
			return list
		}
	}
	if list, ok := hist["games"].([]any); ok {
		return list
	}
	return nil
}

func (e *Engine) seedSeenMatches(ctx context.Context, client *lcu.Client) bool {
	// Always request begIndex=0&endIndex=39 (40 games) on the first query: Riot LCU caches
	// match-history by PUUID ignoring later begIndex/endIndex, so requesting endIndex=19 would
	// truncate 22-31 game marathons for the entire client session.
	var hist map[string]any
	if err := client.GetJSON(ctx, "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=39", &hist); err != nil {
		return false
	}
	rawGames := extractHistoryGames(hist)
	countedIDs := make([]string, 0, len(rawGames))
	e.mu.Lock()
	activeGID := e.lastActiveGameID
	for _, g := range rawGames {
		gm, ok := g.(map[string]any)
		if !ok {
			continue
		}
		if id := lcu.AsIDString(gm["gameId"]); id != "" && id != "0" {
			if lcu.ClassifyGame(gm).Counted {
				countedIDs = append(countedIDs, id)
			}
			if id != activeGID {
				e.seenGameIDs[id] = true
			}
		}
	}
	e.mu.Unlock()
	// Record full up-to-40 counted game order in recentGameOrder, while only proactively pre-warming
	// the newest 20 games on startup (avoids triggering Tencent CN 503 rate limits; games 21..40 warm
	// progressively when opening 「导入近期战绩」).
	if len(countedIDs) > maxCoplayWindow {
		countedIDs = countedIDs[:maxCoplayWindow]
	}
	e.crew.mu.Lock()
	e.crew.initLocked()
	if len(countedIDs) > 0 {
		e.crew.recentGameOrder = append([]string(nil), countedIDs...)
	}
	e.crew.mu.Unlock()
	top20 := countedIDs
	if len(top20) > coplayPriorityBatchSize {
		top20 = top20[:coplayPriorityBatchSize]
	}
	e.warmCoplayRecordsOnly(context.Background(), client, top20, 0)
	return true
}

func (e *Engine) handleWSEvent(ctx context.Context, client *lcu.Client, ev lcu.WSEvent, lastPhase *string) {
	uri := lcu.NormalizeEventURI(ev.URI)
	switch {
	case uri == "/lol-lobby/v2/lobby" || strings.HasPrefix(uri, "/lol-lobby/v2/lobby/"):
		e.mu.RLock()
		curPhase := e.phase
		if curPhase == "" && lastPhase != nil {
			curPhase = *lastPhase
		}
		pendingPostGame := e.hasPendingPostGameLocked(curPhase)
		e.mu.RUnlock()
		// While post-game EOG settlement is still pending or in flight, ignore lobby member churn
		// (e.g. a teammate leaving early or clicking Play Again) so Tab 0's roster and locked manual teams stay intact.
		if pendingPostGame {
			return
		}
		if strings.EqualFold(ev.EventType, "Delete") {
			if uri == "/lol-lobby/v2/lobby" {
				if curPhase == "" || curPhase == "None" || curPhase == "Lobby" {
					e.mu.Lock()
					e.lobbySkipLabel = ""
					e.mu.Unlock()
					e.clearLatestLobbyHandoff()
					if e.damage.ClearLiveLobby() {
						e.addLog("info", "已离开客户端游戏房间，名单已同步清空")
					}
					e.syncHUD()
				}
				return
			}
			// Sub-path Delete (e.g. /lol-lobby/v2/lobby/members/...) means a member left: re-read the lobby!
			e.pollLobby(ctx, client)
			return
		}
		if uri == "/lol-lobby/v2/lobby" {
			var lobby map[string]any
			if lcu.DecodeJSONUseNumber(ev.Data, &lobby) == nil && lobby != nil {
				e.captureLobby(ctx, client, lobby)
				return
			}
		}
		e.pollLobby(ctx, client)
	case uri == "/lol-gameflow/v1/gameflow-phase":
		var phase string
		if lcu.DecodeJSONUseNumber(ev.Data, &phase) == nil && phase != "" {
			e.onPhaseTransition(ctx, client, phase, lastPhase)
		}
	case uri == "/lol-gameflow/v1/session":
		if strings.EqualFold(ev.EventType, "Delete") {
			return
		}
		var sess map[string]any
		if lcu.DecodeJSONUseNumber(ev.Data, &sess) == nil && sess != nil {
			e.captureGameIDFromSessionWithClient(ctx, client, sess)
		}
	case uri == "/lol-champ-select/v1/session":
		if strings.EqualFold(ev.EventType, "Delete") {
			return
		}
		var session map[string]any
		if lcu.DecodeJSONUseNumber(ev.Data, &session) == nil && session != nil {
			e.captureChampSelect(ctx, client, session)
		}
	case uri == "/lol-end-of-game/v1/eog-stats-block" || uri == "/lol-end-of-game/v1/gameclient-eog-stats-block":
		if strings.EqualFold(ev.EventType, "Delete") {
			return
		}
		var eog map[string]any
		if lcu.DecodeJSONUseNumber(ev.Data, &eog) == nil && eog != nil {
			expectedGID := e.getFreshExpectedGameID()
			// Dispatch asynchronously so augment backfill / cloud HTTP I/O never stalls WS event handling
			go e.processEogPayload(ctx, client, eog, expectedGID)
		}
	case uri == "/lol-summoner/v1/current-summoner":
		if strings.EqualFold(ev.EventType, "Delete") {
			return
		}
		e.handleCurrentSummonerEvent(ctx, client, ev.Data)
	}
}

func (e *Engine) pollLobby(ctx context.Context, client *lcu.Client) {
	if client == nil {
		return
	}
	e.mu.RLock()
	pendingPostGame := e.hasPendingPostGameLocked(e.phase)
	e.mu.RUnlock()
	if pendingPostGame {
		return
	}
	qCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	var lobby map[string]any
	err := client.GetJSON(qCtx, "/lol-lobby/v2/lobby", &lobby)
	if err != nil {
		var httpErr *lcu.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			e.mu.RLock()
			curPhase := e.phase
			e.mu.RUnlock()
			if curPhase == "None" || curPhase == "Lobby" {
				e.mu.Lock()
				labelCleared := e.lobbySkipLabel != ""
				e.lobbySkipLabel = ""
				e.mu.Unlock()
				e.clearLatestLobbyHandoff()
				lobbyCleared := e.damage.ClearLiveLobby()
				if lobbyCleared {
					e.addLog("info", "当前未在游戏房间内，已清空大厅名单")
				}
				if labelCleared || lobbyCleared {
					e.syncHUD()
				}
			}
		}
		return
	}
	if len(lobby) == 0 {
		return
	}
	e.captureLobby(ctx, client, lobby)
}

func (e *Engine) lookupSummonerProfileCached(ctx context.Context, client *lcu.Client, puuid string, summonerID int64) (lcu.SummonerProfile, bool) {
	puuid = lcu.CleanPUUID(puuid)
	cacheKey := puuid
	if cacheKey == "" && summonerID > 0 {
		cacheKey = fmt.Sprintf("sid:%d", summonerID)
	}
	if cacheKey == "" {
		return lcu.SummonerProfile{}, false
	}

	now := time.Now()
	e.mu.RLock()
	entry, hit := e.summonerProfileCache[cacheKey]
	negTTL := e.negCacheTTL
	e.mu.RUnlock()
	if hit {
		if !entry.negative {
			return entry.profile, true
		}
		// Short negative TTL prevents WS burst spam without permanently poisoning cache
		if now.Before(entry.expiresAt) {
			return lcu.SummonerProfile{}, false
		}
	}
	if client == nil {
		return lcu.SummonerProfile{}, false
	}

	rCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	resolved, ok := lcu.ResolveSummonerProfile(rCtx, client, puuid, summonerID)
	cancel()

	e.mu.Lock()
	if len(e.summonerProfileCache) > 128 {
		e.summonerProfileCache = make(map[string]cachedProfile)
	}
	if ok && (resolved.GameName != "" || resolved.ProfileIconID > 0) {
		e.summonerProfileCache[cacheKey] = cachedProfile{
			profile:  resolved,
			negative: false,
		}
	} else {
		if negTTL <= 0 {
			negTTL = 10 * time.Second
		}
		e.summonerProfileCache[cacheKey] = cachedProfile{
			negative:  true,
			expiresAt: time.Now().Add(negTTL),
		}
	}
	e.mu.Unlock()
	return resolved, ok
}

func (e *Engine) captureLobby(ctx context.Context, client *lcu.Client, lobby map[string]any) {
	snap := lcu.ExtractLobbySnapshot(lobby)
	if snap == nil || len(snap.Members) == 0 {
		return
	}
	if !e.lobbyCounts(snap) {
		return // not an ARAM / Hextech ARAM lobby: leave the roster and mode alone
	}

	// Enrich any member missing Riot ID name (including stale summonerInternalName-only) or profileIconId
	for i := range snap.Members {
		m := &snap.Members[i]
		if !m.NeedsNameLookup && m.DisplayName != "" && m.ProfileIconID > 0 {
			continue
		}
		prof, ok := e.lookupSummonerProfileCached(ctx, client, m.PUUID, m.SummonerID)
		if !ok {
			continue
		}
		if (m.DisplayName == "" || m.NeedsNameLookup) && prof.GameName != "" {
			m.DisplayName = prof.GameName
			m.GameName = prof.GameName
			m.NeedsNameLookup = false
		}
		if m.TagLine == "" && prof.TagLine != "" {
			m.TagLine = prof.TagLine
		}
		if m.ProfileIconID == 0 && prof.ProfileIconID > 0 {
			m.ProfileIconID = prof.ProfileIconID
		}
	}

	e.noteLobbyHandoff(snap)
	if changed := e.damage.SyncLobbyMembers(snap); changed {
		e.addLog("ok", fmt.Sprintf("已同步客户端大厅成员（共 %d 人）", len(snap.Members)))
	}
	e.applyCurrentFloorsToDamage()
}

// FetchLCUBackdrop fetches the current summoner's profile splash art (read-only, per-account cached).
func (e *Engine) FetchLCUBackdrop(ctx context.Context) ([]byte, string, error) {
	e.mu.RLock()
	key := "backdrop"
	if e.localPUUID != "" {
		key = "backdrop:" + e.localPUUID
	}
	e.mu.RUnlock()
	return e.fetchCachedAsset(ctx, key, 5*time.Minute, func(c *lcu.Client) ([]byte, string, error) {
		return c.FetchCurrentBackdrop(ctx)
	})
}

// FetchLCUProfileIcon proxies a summoner profile icon image from local LCU (read-only, cached).
func (e *Engine) FetchLCUProfileIcon(ctx context.Context, iconID int) ([]byte, string, error) {
	if iconID <= 0 {
		return nil, "", fmt.Errorf("invalid icon id")
	}
	return e.fetchCachedAsset(ctx, fmt.Sprintf("picon:%d", iconID), 30*time.Minute, func(c *lcu.Client) ([]byte, string, error) {
		return c.FetchProfileIcon(ctx, iconID)
	})
}

// FetchLCUChampionIcon proxies a champion icon image from local LCU (read-only, cached).
func (e *Engine) FetchLCUChampionIcon(ctx context.Context, champID int) ([]byte, string, error) {
	if champID <= 0 {
		return nil, "", fmt.Errorf("invalid champion id")
	}
	return e.fetchCachedAsset(ctx, fmt.Sprintf("cicon:%d", champID), 30*time.Minute, func(c *lcu.Client) ([]byte, string, error) {
		return c.FetchChampionIcon(ctx, champID)
	})
}

func (e *Engine) fetchCachedAsset(ctx context.Context, key string, ttl time.Duration, loader func(*lcu.Client) ([]byte, string, error)) ([]byte, string, error) {
	e.mu.RLock()
	client := e.lcuClient
	if item, ok := e.assetCache[key]; ok && time.Since(item.fetchedAt) < ttl {
		e.mu.RUnlock()
		return item.data, item.contentType, nil
	}
	e.mu.RUnlock()
	if client == nil {
		return nil, "", fmt.Errorf("LCU not connected")
	}
	data, ct, err := loader(client)
	if err != nil {
		return nil, "", err
	}
	e.mu.Lock()
	if len(e.assetCache) >= 96 {
		e.assetCache = make(map[string]cachedAsset)
	}
	e.assetCache[key] = cachedAsset{
		data:        data,
		contentType: ct,
		fetchedAt:   time.Now(),
	}
	e.mu.Unlock()
	return data, ct, nil
}

func (e *Engine) handlePhaseQuery(ctx context.Context, client *lcu.Client, lastPhase *string) bool {
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var phase string
	if err := client.GetJSON(qCtx, "/lol-gameflow/v1/gameflow-phase", &phase); err != nil {
		return lcu.IsFatalConnectionError(err)
	}
	// Lazily hydrate current summoner if assistant launched before LoL/WeGame login completed,
	// and periodically re-verify on Lobby/None to catch silent account switches even if a WS event dropped.
	e.mu.RLock()
	needHydrate := e.localPUUID == ""
	needRecheck := !needHydrate && (phase == "None" || phase == "Lobby") && time.Since(e.lastSummonerCheck) >= 10*time.Second
	e.mu.RUnlock()
	if needHydrate {
		e.ensureSummonerHydrated(qCtx, client, !isPostGamePhase(phase))
	} else if needRecheck {
		e.verifyCurrentSummoner(qCtx, client, true)
	}
	e.onPhaseTransition(ctx, client, phase, lastPhase)
	return false
}

func (e *Engine) onPhaseTransition(ctx context.Context, client *lcu.Client, phase string, lastPhase *string) {
	if phase == "" {
		return
	}
	prev := *lastPhase
	*lastPhase = phase

	e.mu.Lock()
	e.phase = phase
	e.mu.Unlock()

	if phase != prev {
		switch phase {
		case "ChampSelect", "GameStart", "InProgress", "Reconnect":
			// A real game is starting: never show demo groups in the HUD or settle into them.
			if e.damage.ExitDemo() {
				e.addLog("info", "真实对局开始，已自动退出示例数据")
			}
		}
		if phase == "Reconnect" {
			e.addLog("info", "客户端阶段切换: Reconnect（检测到对局断线重连中，重回战场后将自动恢复实时数据）")
		} else {
			e.addLog("info", fmt.Sprintf("客户端阶段切换: %s", phase))
		}
		e.syncHUD()
	}

	switch phase {
	case "ReadyCheck":
		e.latchLobbyForMatch(prev == "Lobby" || prev == "Matchmaking")
		e.mu.Lock()
		if prev != "ReadyCheck" {
			if !e.lastActiveGIDReachedInGame && isPreGameAbortablePhase(prev) {
				e.lastActiveGameID = ""
				e.lastActiveGIDReachedInGame = false
			}
			e.gameIDQueriedForMatch = false
			e.floors = nil
			e.floorsGameID = ""
			e.lastChampSelectSig = ""
			e.sessionModeKnown = false
			e.sessionModeGID = ""
			e.sessionFetchTried = ""
		}
		e.postGameSettled = false
		e.mu.Unlock()
		if prev != "ReadyCheck" {
			if e.damage.ClearLiveFloors() {
				e.syncHUD()
			}
		}
	case "FailedToLaunch", "TerminatedInError":
		e.mu.Lock()
		if !e.lastActiveGIDReachedInGame {
			e.lastActiveGameID = ""
			e.lastActiveGIDReachedInGame = false
		}
		e.gameIDQueriedForMatch = false
		e.postGameSettled = false
		e.floors = nil
		e.floorsGameID = ""
		e.lastChampSelectSig = ""
		e.sessionModeKnown = false
		e.sessionModeGID = ""
		e.sessionFetchTried = ""
		e.mu.Unlock()
		if e.damage.ClearLiveFloors() {
			e.syncHUD()
		}
	case "ChampSelect":
		if prev != "ChampSelect" {
			e.latchLobbyForMatch(prev == "Lobby" || prev == "Matchmaking" || prev == "ReadyCheck")
			e.mu.Lock()
			e.gameIDQueriedForMatch = false
			e.postGameSettled = false
			e.sessionModeKnown = false
			e.sessionModeGID = ""
			e.sessionFetchTried = ""
			e.mu.Unlock()
		}
		e.mu.RLock()
		floorsIncomplete := e.floors == nil || len(e.floors.Entries) < 2
		if !floorsIncomplete {
			for _, fe := range e.floors.Entries {
				if fe.PUUID == "" && fe.SummonerID == 0 && strings.TrimSpace(fe.SummonerName) == "" {
					floorsIncomplete = true
					break
				}
			}
		}
		needChampPoll := prev != "ChampSelect" || floorsIncomplete || !e.wsConnected
		e.mu.RUnlock()
		if needChampPoll && client != nil {
			csCtx, csCancel := context.WithTimeout(ctx, 2*time.Second)
			var session map[string]any
			if err := client.GetJSON(csCtx, "/lol-champ-select/v1/session", &session); err == nil && session != nil {
				e.captureChampSelect(ctx, client, session)
			}
			csCancel()
		}
	case "GameStart", "InProgress", "Reconnect":
		e.latchLobbyForMatch(false)
		e.mu.Lock()
		if isStartedMatchPhase(phase) && e.lastActiveGameID != "" && e.gameIDQueriedForMatch {
			e.lastActiveGIDReachedInGame = true
		}
		e.postGameSettled = false
		e.mu.Unlock()
		e.captureActiveGameID(ctx, client)
	case "WaitingForStats", "PreEndOfGame", "EndOfGame":
		e.mu.Lock()
		if e.lastActiveGameID != "" && e.gameIDQueriedForMatch {
			e.lastActiveGIDReachedInGame = true
		}
		e.mu.Unlock()
		// Ensure we captured the latest active gameId even if assistant started mid-game
		e.captureActiveGameID(ctx, client)
		// Trigger post-game fetch when entering any end-of-game phase if not already in flight
		// and this match has not yet been settled. A fresh (uncaptured) activeGID always overrides
		// any previous postGameSettled flag.
		e.mu.Lock()
		alreadyBusy := e.postGameInFlight
		freshActiveGID := e.lastActiveGameID
		if freshActiveGID != "" && (e.seenGameIDs[freshActiveGID] || e.capturedGameIDs[freshActiveGID]) {
			freshActiveGID = ""
		}
		alreadyDone := freshActiveGID == "" && e.postGameSettled
		if !alreadyBusy && !alreadyDone {
			e.postGameInFlight = true
		}
		e.mu.Unlock()
		if !alreadyBusy && !alreadyDone {
			go func() {
				defer func() {
					e.mu.Lock()
					e.postGameInFlight = false
					e.mu.Unlock()
					e.reconcileAfterPostGameDrain(ctx, client)
				}()
				e.fetchAndPushPostGame(ctx, client)
			}()
		}
	case "None", "Lobby", "Matchmaking":
		if (phase == "None" || phase == "Lobby") && prev != phase && client != nil {
			e.mu.RLock()
			shouldRecheck := time.Since(e.lastSummonerCheck) >= 2*time.Second
			e.mu.RUnlock()
			if shouldRecheck {
				e.verifyCurrentSummoner(ctx, client, true)
			}
		}
		if phase == "Matchmaking" {
			e.latchLobbyForMatch(prev == "Lobby" || prev != "Matchmaking")
		}
		// Unconditionally clear stale cloud liveTelemetry (covers WaitingForStats -> Lobby too!)
		if prev != phase || e.hasActiveLiveTelemetry() {
			e.clearCloudLiveTelemetry(ctx, prev != phase && prev != "" && prev != "None" && prev != "Lobby" && prev != "Matchmaking")
		}
		e.mu.Lock()
		// NOTE: Do NOT clear e.lastActiveGameID here on normal post-game Lobby return so fast
		// transitions never lose the just-finished match's gameId; DO clear it when returning
		// from a dodged ChampSelect / aborted launch that never reached InProgress.
		if !e.lastActiveGIDReachedInGame && isPreGameAbortablePhase(prev) {
			e.lastActiveGameID = ""
			e.lastActiveGIDReachedInGame = false
		}
		e.gameIDQueriedForMatch = false
		e.postGameSettled = false
		e.floors = nil
		e.floorsGameID = ""
		e.lastChampSelectSig = ""
		e.sessionModeKnown = false
		e.sessionModeGID = ""
		e.sessionFetchTried = ""
		if phase == "None" {
			e.lobbySkipLabel = ""
			e.sessionSkipLabel = ""
		}
		shouldPollLobby := phase == "Lobby" && (prev != "Lobby" || time.Since(e.lastLobbyPoll) >= 5*time.Second)
		if shouldPollLobby {
			e.lastLobbyPoll = time.Now()
		}
		pendingEog := e.postGameInFlight || len(e.inFlightEog) > 0
		e.mu.Unlock()
		if phase == "None" {
			if !pendingEog {
				// Runs on every 2.5 s poll while the client is idle: only redraw when something changed,
				// otherwise every open window would refetch and re-render forever.
				e.clearLatestLobbyHandoff()
				crewChanged := e.clearActiveMatchCrewContext()
				lobbyCleared := e.damage.ClearLiveLobby()
				if lobbyCleared {
					e.addLog("info", "客户端当前不在游戏房间内，已清空实时大厅名单")
				}
				if crewChanged || lobbyCleared {
					e.syncHUD()
				}
			}
		} else if phase == "Lobby" || phase == "Matchmaking" {
			if !pendingEog && (inGamePhase(prev) || prev == "ReadyCheck" || prev == "FailedToLaunch" || prev == "TerminatedInError") {
				if e.damage.ClearLiveFloors() {
					e.syncHUD()
				}
			}
			if phase == "Lobby" {
				e.crew.mu.Lock()
				e.crew.liveCloudPaused = false
				e.crew.livePauseReason = ""
				e.crew.soloLiveLoggedKey = ""
				e.crew.mu.Unlock()
			}
		}
		if shouldPollLobby && !pendingEog {
			e.pollLobby(ctx, client)
		}
	}
}

func (e *Engine) getLastActiveGameID() string {
	e.mu.RLock()
	gid := e.lastActiveGameID
	e.mu.RUnlock()
	return gid
}

// getFreshExpectedGameID returns lastActiveGameID ONLY if it has NOT already been captured/seen,
// ensuring a stale Game 1 gameId can never reject a brand-new Game 2 EOG payload.
func (e *Engine) getFreshExpectedGameID() string {
	e.mu.RLock()
	gid := e.lastActiveGameID
	if gid != "" && (e.seenGameIDs[gid] || e.capturedGameIDs[gid]) {
		gid = ""
	}
	e.mu.RUnlock()
	return gid
}

func (e *Engine) applyCurrentFloorsToDamage() {
	e.mu.RLock()
	snap := e.floors
	e.mu.RUnlock()
	if snap == nil || len(snap.Entries) == 0 {
		return
	}
	seats := make([]damage.FloorSeat, 0, len(snap.Entries))
	for _, entry := range snap.Entries {
		seats = append(seats, damage.FloorSeat{
			Floor:      entry.Floor,
			PUUID:      entry.PUUID,
			SummonerID: entry.SummonerID,
			Name:       entry.SummonerName,
			TagLine:    entry.TagLine,
		})
	}
	if e.damage.ApplyChampSelectFloorsWithBootstrap(seats, e.canBootstrapRosterFromFloors()) {
		e.addLog("ok", "已按选人楼层顺序排好「对局」页（212 即 1-2楼 / 3楼 / 4-5楼）")
	}
}

func isStartedMatchPhase(phase string) bool {
	switch phase {
	case "InProgress", "Reconnect", "WaitingForStats", "PreEndOfGame", "EndOfGame":
		return true
	}
	return false
}

func isPreGameAbortablePhase(phase string) bool {
	switch phase {
	case "ChampSelect", "GameStart", "FailedToLaunch", "TerminatedInError":
		return true
	}
	return false
}

// canBindUnboundLiveFloors reports whether currently unbound live e.floors (floorsGameID=="")
// may safely be bound to gameID. Never steals ChampSelect floors, never binds a mismatched fresh
// match, and never binds a lingering pre-ChampSelect gameID when gameIDQueriedForMatch is false.
func (e *Engine) canBindUnboundLiveFloors(gameID string) bool {
	clean := strings.TrimSpace(gameID)
	if clean == "0" {
		clean = ""
	}
	e.mu.RLock()
	curPhase := e.phase
	queriedForMatch := e.gameIDQueriedForMatch
	freshLastGID := e.lastActiveGameID
	if freshLastGID != "" && (e.seenGameIDs[freshLastGID] || e.capturedGameIDs[freshLastGID]) {
		freshLastGID = ""
	}
	e.mu.RUnlock()
	if curPhase == "ChampSelect" {
		return false
	}
	return clean == "" || freshLastGID == "" || (clean == freshLastGID && queriedForMatch)
}

func champSelectRosterChanged(prev *lcu.FloorSnapshot, session map[string]any) bool {
	if prev == nil || len(prev.Entries) < 2 || session == nil {
		return false
	}
	cur := lcu.ExtractChampSelectFloors(session, nil)
	if cur == nil || len(cur.Entries) < 2 {
		return false
	}
	if len(prev.Entries) != len(cur.Entries) {
		return true
	}
	for i := range prev.Entries {
		a, b := prev.Entries[i], cur.Entries[i]
		if a.PUUID != "" && b.PUUID != "" && a.PUUID != b.PUUID {
			return true
		}
		if a.SummonerID > 0 && b.SummonerID > 0 && a.SummonerID != b.SummonerID {
			return true
		}
	}
	return false
}

func (e *Engine) captureGameIDFromSession(sess map[string]any) {
	e.captureGameIDFromSessionWithClient(context.Background(), nil, sess)
}

func (e *Engine) captureGameIDFromSessionWithClient(ctx context.Context, client *lcu.Client, sess map[string]any) {
	if sess == nil {
		return
	}
	sessPhase, _ := sess["phase"].(string)
	sessPhase = strings.TrimSpace(sessPhase)
	// Non-in-game sessions (Lobby/Matchmaking/ReadyCheck/None/FailedToLaunch/TerminatedInError)
	// frequently retain the dodged or previous match's residual gameData.gameId in LCU;
	// never let them re-poison sessionModeGID, lastActiveGameID, or floorsGameID.
	if sessPhase != "" && !inGamePhase(sessPhase) {
		return
	}
	gd, ok := sess["gameData"].(map[string]any)
	if !ok || gd == nil {
		return
	}
	e.noteSessionMode(sess)
	e.noteSessionParty(sess)
	gid := lcu.AsIDString(gd["gameId"])
	if gid != "" && gid != "0" {
		e.bindHandoffGameID(gid)
		var floorsToSave *lcu.FloorSnapshot
		e.mu.Lock()
		reachedInGame := isStartedMatchPhase(sessPhase) || (sessPhase == "" && isStartedMatchPhase(e.phase))
		if e.lastActiveGameID != gid {
			e.lastActiveGameID = gid
			e.lastActiveGIDReachedInGame = reachedInGame
		} else if reachedInGame {
			e.lastActiveGIDReachedInGame = true
		}
		if !e.seenGameIDs[gid] && !e.capturedGameIDs[gid] {
			e.gameIDQueriedForMatch = true
			e.postGameSettled = false
		}
		if e.floors != nil && (e.floorsGameID == "" || e.floorsGameID == gid) {
			e.floorsGameID = gid
			floorsToSave = e.floors
		}
		e.mu.Unlock()
		if floorsToSave != nil {
			e.recordGameFloors(gid, floorsToSave)
		}
	}

	// Fallback floor recovery when assistant starts mid-game (GameStart / InProgress / Reconnect / post-game)
	// and missed ChampSelect: never overrides true ChampSelect cellId floors and never runs in Lobby/ChampSelect.
	e.mu.RLock()
	curPhase := e.phase
	needFallbackFloors := e.floors == nil || len(e.floors.Entries) == 0
	localPUUID := e.localPUUID
	localSID := e.localSummonerID
	e.mu.RUnlock()
	effectivePhase := sessPhase
	if effectivePhase == "" {
		effectivePhase = curPhase
	}
	isPostChampMatchPhase := effectivePhase == "GameStart" || effectivePhase == "InProgress" ||
		effectivePhase == "Reconnect" || effectivePhase == "WaitingForStats" ||
		effectivePhase == "PreEndOfGame" || effectivePhase == "EndOfGame"
	if isPostChampMatchPhase && needFallbackFloors {
		if v := sessionGameVerdict(sess); !v.Known || v.Counted {
			if fb := lcu.ExtractSessionTeamFloors(sess, localPUUID, localSID, e.champs); fb != nil && len(fb.Entries) >= 2 {
				if client != nil {
					enriched := false
					entries := append([]lcu.FloorEntry(nil), fb.Entries...)
					for i := range entries {
						if entries[i].SummonerName == "" || entries[i].TagLine == "" {
							if prof, ok := e.lookupSummonerProfileCached(ctx, client, entries[i].PUUID, entries[i].SummonerID); ok {
								if entries[i].SummonerName == "" && prof.GameName != "" {
									entries[i].SummonerName = prof.GameName
									enriched = true
								}
								if entries[i].TagLine == "" && prof.TagLine != "" {
									entries[i].TagLine = prof.TagLine
									enriched = true
								}
							}
						}
					}
					if enriched {
						fb = lcu.RebuildFloorSnapshot(entries)
					}
				}
				installed := false
				e.mu.Lock()
				if e.floors == nil || len(e.floors.Entries) == 0 {
					e.floors = fb
					if gid != "" && gid != "0" {
						e.floorsGameID = gid
					}
					installed = true
				}
				e.mu.Unlock()
				if installed {
					if gid != "" && gid != "0" {
						e.recordGameFloors(gid, fb)
					}
					e.addLog("ok", fmt.Sprintf("已从对局会话恢复楼层顺序（共 %d 楼，用于 212 分组与结算匹配）", len(fb.Entries)))
					e.applyCurrentFloorsToDamage()
				}
			}
		}
	}
}

func (e *Engine) captureActiveGameID(ctx context.Context, client *lcu.Client) {
	if client == nil {
		return
	}
	var bindGID string
	var bindFloors *lcu.FloorSnapshot
	e.mu.Lock()
	hasFloors := e.floors != nil && len(e.floors.Entries) >= 2
	freshGID := e.lastActiveGameID != "" && !e.seenGameIDs[e.lastActiveGameID] && !e.capturedGameIDs[e.lastActiveGameID]
	if hasFloors && e.gameIDQueriedForMatch && freshGID && e.floorsGameID == "" {
		e.floorsGameID = e.lastActiveGameID
		bindGID = e.lastActiveGameID
		bindFloors = e.floors
	}
	floorsBound := !hasFloors || (e.floorsGameID != "" && e.floorsGameID == e.lastActiveGameID)
	alreadyFresh := e.gameIDQueriedForMatch && freshGID && hasFloors && floorsBound
	e.mu.Unlock()
	if bindGID != "" && bindFloors != nil {
		e.recordGameFloors(bindGID, bindFloors)
	}
	if alreadyFresh {
		return
	}
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var sess map[string]any
	if err := client.GetJSON(qCtx, "/lol-gameflow/v1/session", &sess); err != nil || sess == nil {
		return
	}
	e.captureGameIDFromSessionWithClient(qCtx, client, sess)
}

func (e *Engine) captureChampSelect(ctx context.Context, client *lcu.Client, session map[string]any) {
	csGIDPre := lcu.AsIDString(session["gameId"])
	if csGIDPre == "0" {
		csGIDPre = ""
	}
	if csGIDPre == "" {
		e.mu.Lock()
		if champSelectRosterChanged(e.floors, session) {
			// Direct ChampSelect -> ChampSelect jump with a different lobby/floor order:
			// invalidate any stale session cache from the previous dodged ChampSelect.
			e.sessionModeKnown = false
			e.sessionModeGID = ""
			e.sessionFetchTried = ""
			e.floorsGameID = ""
			if !e.lastActiveGIDReachedInGame {
				e.lastActiveGameID = ""
				e.lastActiveGIDReachedInGame = false
				e.gameIDQueriedForMatch = false
			}
		}
		e.mu.Unlock()
	}
	if e.champSelectSkipped(ctx, client, session) {
		return // not ARAM / Hextech ARAM: no floors, nothing shown or pushed
	}
	// Enrich missing summoner names AND tagLines preferring puuid -> summonerId with non-poisoning cache
	if rawTeam, ok := session["myTeam"].([]any); ok {
		for _, item := range rawTeam {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			hasName := false
			for _, k := range []string{"gameName", "riotIdGameName", "summonerName"} {
				if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
					hasName = true
					break
				}
			}
			hasTag := false
			for _, k := range []string{"tagLine", "gameTag", "riotIdTagLine", "riotIdTagline"} {
				if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
					hasTag = true
					break
				}
			}
			if !hasName || !hasTag {
				puuid := lcu.CleanPUUID(lcu.AsIDString(m["puuid"]))
				sid := lcu.SafeInt64(m["summonerId"])
				if puuid != "" || sid > 0 {
					if prof, ok := e.lookupSummonerProfileCached(ctx, client, puuid, sid); ok {
						if !hasName && prof.GameName != "" {
							m["gameName"] = prof.GameName
						}
						if !hasTag && prof.TagLine != "" {
							m["tagLine"] = prof.TagLine
						}
					}
				}
			}
		}
	}

	snap := lcu.ExtractChampSelectFloors(session, e.champs)
	if snap == nil {
		return
	}

	var sigBuilder strings.Builder
	for _, entry := range snap.Entries {
		fmt.Fprintf(&sigBuilder, "%d:%s:%d|", entry.Floor, entry.SummonerName, entry.ChampionID)
	}
	sig := sigBuilder.String()

	csGID := lcu.AsIDString(session["gameId"])
	if csGID == "0" {
		csGID = ""
	}
	e.mu.Lock()
	prevCount := 0
	if e.floors != nil {
		prevCount = len(e.floors.Entries)
	}
	e.floors = snap
	effectiveGID := csGID
	if effectiveGID == "" && e.sessionModeKnown && e.sessionModeGID != "" && !e.seenGameIDs[e.sessionModeGID] && !e.capturedGameIDs[e.sessionModeGID] {
		effectiveGID = e.sessionModeGID
	}
	if effectiveGID != "" {
		e.floorsGameID = effectiveGID
	} else if e.floorsGameID != "" {
		// New ChampSelect without gameId yet: never keep a previous game's ID attached to fresh floors.
		e.floorsGameID = ""
	}
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	sender := e.localGameName
	cloudReady := e.cloudStatus == "connected" && e.telemetryPausedReason == ""
	shouldPush := sig != e.lastChampSelectSig || time.Since(e.lastChampSelectPush) >= 4*time.Second
	if shouldPush {
		e.lastChampSelectSig = sig
		e.lastChampSelectPush = time.Now()
	}
	e.mu.Unlock()
	if effectiveGID != "" {
		e.recordGameFloors(effectiveGID, snap)
	}

	if prevCount == 0 {
		e.addLog("ok", fmt.Sprintf("已捕获选人楼层顺序（共 %d 楼，用于分组与楼层精准匹配）", len(snap.Entries)))
	}
	// Seat tonight's roster by floor: 212 reads 1-2楼 / 3楼 / 4-5楼 before the game even starts.
	e.applyCurrentFloorsToDamage()

	if !shouldPush {
		return
	}

	resolveIn := make([]damage.TeamResolveInput, len(snap.Entries))
	for i, entry := range snap.Entries {
		fullName := entry.SummonerName
		if entry.TagLine != "" && fullName != "" && !strings.Contains(fullName, "#") {
			fullName = fullName + "#" + entry.TagLine
		}
		resolveIn[i] = damage.TeamResolveInput{
			PUUID:        entry.PUUID,
			SummonerID:   entry.SummonerID,
			SummonerName: fullName,
			Floor:        entry.Floor,
			ChampionName: entry.ChampionName,
		}
	}
	resolved := e.damage.ResolveTeamDisplayNames(resolveIn)
	matchedCount := 0
	for _, r := range resolved {
		if r.Matched {
			matchedCount++
		}
	}
	dsnap := e.damage.Snapshot()
	hasNonDefaultRoster := !e.damage.IsUntouchedDefaultRoster() && len(dsnap.Players) > 0
	tagUnmatchedStranger := hasNonDefaultRoster && len(dsnap.Players) >= 2 && len(dsnap.Players) < len(snap.Entries) && len(snap.Entries) <= 5 && matchedCount >= 2
	players := make([]cloud.LiveTelemetryPlayer, 0, len(snap.Entries))
	rawCrewPlayers := make([]cloud.LiveTelemetryPlayer, 0, len(snap.Entries))
	for i, entry := range snap.Entries {
		rawCrewPlayers = append(rawCrewPlayers, cloud.LiveTelemetryPlayer{
			SummonerName: resolveIn[i].SummonerName,
			ChampionName: entry.ChampionName,
			Floor:        entry.Floor,
		})
		res := resolved[i]
		name := res.DisplayName
		if name == "" {
			name = fmt.Sprintf("%d楼", entry.Floor)
		} else if res.Matched && res.Excluded && !strings.Contains(name, "路人") {
			name = name + " (路人不算)"
		} else if !res.Matched && tagUnmatchedStranger && !strings.Contains(name, "路人") {
			name = name + " (路人)"
		}
		players = append(players, cloud.LiveTelemetryPlayer{
			SummonerName: name,
			ChampionName: entry.ChampionName,
			Floor:        entry.Floor,
		})
	}
	tel := cloud.LiveTelemetryPayload{
		Active:     true,
		Phase:      "ChampSelect",
		Source:     "lcu",
		GameMode:   "ARAM",
		MapName:    "嚎哭深渊 · 海克斯大乱斗",
		SenderName: sender,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
		Players:    players,
	}
	e.mu.Lock()
	e.liveTelemetry = &tel
	e.liveTelemetrySeq++
	mySeq := e.liveTelemetrySeq
	prevCancel := e.cancelChampPush
	e.cancelChampPush = nil
	var pushCtx context.Context
	var pushCancel context.CancelFunc
	wasCloudActive := e.cloudTelemetryActive
	e.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	suppressed, pauseReason := e.shouldSuppressCloudLiveTelemetry(rawCrewPlayers)
	e.crew.mu.Lock()
	e.crew.liveCloudPaused = suppressed
	e.crew.livePauseReason = pauseReason
	e.crew.mu.Unlock()
	e.syncHUD()

	if suppressed {
		// If we already pushed Active:true OR an async ChampSelect push was in-flight and just cancelled,
		// serialize retraction behind livePushMu so cloud can never remain stuck at Active:true.
		if wasCloudActive || prevCancel != nil {
			go e.retractCloudLiveTelemetryOnly(ctx, mySeq)
		}
		return
	}

	// Push lightweight ChampSelect floor preview asynchronously so WS loop never blocks,
	// guarded by monotonic liveTelemetrySeq + livePushMu so dodges can never race out-of-order.
	if cloudReady && protocol.IsValidRoomCode(code) {
		pushCtx, pushCancel = context.WithTimeout(ctx, 3*time.Second)
		e.mu.Lock()
		if e.liveTelemetrySeq != mySeq {
			e.mu.Unlock()
			pushCancel()
			return
		}
		e.cancelChampPush = pushCancel
		e.mu.Unlock()
		go func(payload cloud.LiveTelemetryPayload, seq uint64, pCtx context.Context, cancel context.CancelFunc) {
			defer cancel()
			e.livePushMu.Lock()
			defer e.livePushMu.Unlock()
			e.mu.RLock()
			stale := e.liveTelemetrySeq != seq
			e.mu.RUnlock()
			if stale || pCtx.Err() != nil {
				return
			}
			if err := e.cloudClient.PushLiveTelemetry(pCtx, srv, code, pin, payload); err != nil {
				if errors.Is(err, context.Canceled) {
					// Request was already dispatched over the wire before a dodge/transition cancelled pCtx;
					// the server may have already applied Active:true before seeing TCP close. Mark
					// cloudTelemetryActive=true ONLY if still bound to the same room so serialized
					// clearCloudLiveTelemetry / retractCloudLiveTelemetryOnly guarantees Active:false
					// without ever poisoning a newly bound room.
					e.mu.Lock()
					if e.cfg.RoomCode == code {
						e.cloudTelemetryActive = true
					}
					e.mu.Unlock()
				} else {
					e.handleTelemetryPushError(srv, code, err)
				}
			} else {
				e.mu.Lock()
				if e.cfg.RoomCode == code {
					e.cloudTelemetryActive = true
				}
				e.mu.Unlock()
			}
		}(tel, mySeq, pushCtx, pushCancel)
	}
}

func (e *Engine) handleTelemetryPushError(srv, code string, err error) {
	var httpErr *cloud.HTTPError
	if !errors.As(err, &httpErr) {
		return
	}
	archived := httpErr.StatusCode == http.StatusLocked
	switch httpErr.StatusCode {
	case http.StatusLocked:
		e.noteRoomArchived(srv, code, httpErr)
	case http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
		if e.noteRoomLost(srv, code, httpErr) {
			return
		}
	default:
		return
	}
	// Not lost, only refused for now: resumeLivePush ends this pause.
	e.mu.Lock()
	firstPause := e.cfg.ServerURL == srv && e.cfg.RoomCode == code && e.telemetryPausedReason == ""
	if firstPause {
		e.telemetryPausedReason = httpErr.Error()
	}
	e.mu.Unlock()
	if firstPause && !archived {
		e.addLog("warn", fmt.Sprintf("网页暂时收不到实时对局画面（%s），稍后自动重试，总分不受影响", httpErr.Error()))
	}
}

// resumeLivePush lets the live in-game data through again after the server refused it for a while.
// A room that cannot be used at all has cloudStatus "error" and stays paused.
func (e *Engine) resumeLivePush() {
	e.mu.Lock()
	if e.cloudStatus == "connected" {
		e.telemetryPausedReason = ""
	}
	e.mu.Unlock()
}

func (e *Engine) applyLiveClientData(ctx context.Context, data *liveclient.AllGameData) {
	e.mu.RLock()
	floors := e.floors
	// Restrict live in-game telemetry strictly to friendly team unless in 10p custom mode.
	includeAll := e.damage.Mode() == damage.ModeCustom10
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	sender := e.localGameName
	cloudReady := e.cloudStatus == "connected" && e.telemetryPausedReason == ""
	e.mu.RUnlock()

	tel := liveclient.BuildTelemetry(data, floors, includeAll, sender, e.items.Snapshot())
	rawCrewPlayers := append([]cloud.LiveTelemetryPlayer(nil), tel.Players...)
	e.damage.ApplyAliasesToLiveTelemetry(&tel)
	telCopy := tel
	e.mu.Lock()
	e.liveActive = true
	// Never overwrite LCU post-game phases back to InProgress while port 2999 lingers
	if !isPostGamePhase(e.phase) {
		e.phase = "InProgress"
	}
	e.liveTelemetry = &telCopy
	e.liveTelemetrySeq++
	mySeq := e.liveTelemetrySeq
	prevCancel := e.cancelChampPush
	e.cancelChampPush = nil
	wasCloudActive := e.cloudTelemetryActive
	e.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	suppressed, pauseReason := e.shouldSuppressCloudLiveTelemetry(rawCrewPlayers)
	logSoloPause := false
	e.crew.mu.Lock()
	e.crew.liveCloudPaused = suppressed
	e.crew.livePauseReason = pauseReason
	if suppressed && cloudReady && protocol.IsValidRoomCode(code) {
		key := fmt.Sprintf("%s:%d", e.getLastActiveGameID(), len(tel.Players))
		if e.crew.soloLiveLoggedKey != key {
			e.crew.soloLiveLoggedKey = key
			logSoloPause = true
		}
	}
	e.crew.mu.Unlock()
	if logSoloPause {
		e.addLog("info", "检测到当前为纯单排路人局：已暂停向云端房间推送局内状态（仅本机 HUD 显示）")
	}
	e.syncHUD()

	if suppressed {
		// If suppressed flipped false -> true after we already pushed Active: true OR while an async
		// ChampSelect push was in-flight and just cancelled, retract once from cloud while keeping
		// local e.liveTelemetry intact for the local Win32 HUD.
		if wasCloudActive || prevCancel != nil {
			e.retractCloudLiveTelemetryOnly(ctx, mySeq)
		}
		return
	}

	if cloudReady && protocol.IsValidRoomCode(code) {
		e.livePushMu.Lock()
		defer e.livePushMu.Unlock()
		e.mu.RLock()
		stale := e.liveTelemetrySeq != mySeq
		e.mu.RUnlock()
		if stale {
			return
		}
		pCtx, pCancel := context.WithTimeout(ctx, 3*time.Second)
		if err := e.cloudClient.PushLiveTelemetry(pCtx, srv, code, pin, tel); err != nil {
			e.handleTelemetryPushError(srv, code, err)
		} else {
			e.mu.Lock()
			// Always record cloudTelemetryActive=true when PushLiveTelemetry succeeded on the
			// currently bound room (even if clearCloudLiveTelemetry already incremented seq and
			// is waiting on livePushMu!) so the serialized clear sends Active:false.
			if e.cfg.RoomCode == code {
				e.cloudTelemetryActive = true
			}
			e.mu.Unlock()
		}
		pCancel()
	}
}

func (e *Engine) runLiveClientLoop(ctx context.Context) {
	e.mu.RLock()
	interval := e.livePollInterval
	e.mu.RUnlock()
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	wasActive := false
	idleTicks := 0
	loggedDecodeErr := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Reduce polling frequency when idle outside an active game
			if !wasActive {
				e.mu.RLock()
				lcuConn := e.lcuStatus == lcu.StatusConnected
				curPhase := e.phase
				e.mu.RUnlock()
				inGameLikely := curPhase == "GameStart" || curPhase == "InProgress" || curPhase == "Reconnect"
				if !inGameLikely {
					idleTicks++
					mod := 2 // 4s when LCU disconnected
					if lcuConn {
						mod = 3 // 6s when LCU connected in Lobby/None/ChampSelect/EndOfGame
					}
					if idleTicks%mod != 0 {
						continue
					}
				} else {
					idleTicks = 0
				}
			}

			qCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
			data, err := e.liveClient.FetchAllGameData(qCtx)
			cancel()

			if err != nil || data == nil || len(data.AllPlayers) == 0 {
				e.clearSkippedLiveGame()
				if err != nil && !loggedDecodeErr {
					var syntaxErr *json.SyntaxError
					var typeErr *json.UnmarshalTypeError
					if errors.As(err, &syntaxErr) || errors.As(err, &typeErr) {
						loggedDecodeErr = true
						e.addLog("warn", fmt.Sprintf("对局实时接口 (2999) JSON 解析异常: %v", err))
					}
				}
				if wasActive {
					wasActive = false
					idleTicks = 0
					loggedDecodeErr = false
					e.mu.Lock()
					e.liveActive = false
					lcuConn := e.lcuStatus == lcu.StatusConnected
					curPhase := e.phase
					if !lcuConn && e.phase == "InProgress" {
						e.phase = "None"
					}
					e.mu.Unlock()
					if curPhase == "Reconnect" {
						e.addLog("info", "对局实时接口 (127.0.0.1:2999) 暂断（客户端重连中），重回对局后自动恢复同步...")
					} else {
						e.addLog("info", "对局实时接口 (127.0.0.1:2999) 已结束，等待结算精准数据...")
					}
					e.clearCloudLiveTelemetry(ctx, true)
				}
				continue
			}

			loggedDecodeErr = false
			if label := e.liveSkipLabelFor(data); label != "" {
				// Not ARAM / Hextech ARAM: no live overlay and nothing pushed to the web room.
				if e.noteSkippedLiveGame(label) {
					e.addLog("info", fmt.Sprintf("当前对局是%s，不是大乱斗：不显示实时数据、不推送到网页，赛后也不计入", label))
				}
				continue
			}
			if !wasActive {
				wasActive = true
				idleTicks = 0
				e.addLog("ok", fmt.Sprintf("已接入对局实时接口 (127.0.0.1:2999 · %s)，开始实时同步 KDA/装备经济/五杀", data.GameData.GameMode))
			}

			e.applyLiveClientData(ctx, data)
		}
	}
}

func (e *Engine) hasActiveLiveTelemetry() bool {
	e.mu.RLock()
	active := e.liveTelemetry != nil || e.cloudTelemetryActive
	e.mu.RUnlock()
	return active
}

// retractCloudLiveTelemetryOnly withdraws Active: false from the cloud room when solo-guard
// flips suppressed from false -> true, while preserving local e.liveTelemetry for the local HUD.
func (e *Engine) retractCloudLiveTelemetryOnly(ctx context.Context, expectedSeq uint64) {
	e.livePushMu.Lock()
	defer e.livePushMu.Unlock()
	e.mu.Lock()
	if expectedSeq != 0 && e.liveTelemetrySeq != expectedSeq {
		e.mu.Unlock()
		return
	}
	wasCloudActive := e.cloudTelemetryActive
	e.cloudTelemetryActive = false
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	cloudReady := e.cloudStatus == "connected" && e.telemetryPausedReason == ""
	e.mu.Unlock()

	if wasCloudActive && cloudReady && protocol.IsValidRoomCode(code) {
		cCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = e.cloudClient.PushLiveTelemetry(cCtx, srv, code, pin, cloud.LiveTelemetryPayload{
			Active: false,
			Phase:  "None",
			Source: "lcu",
		})
		cancel()
	}
}

func (e *Engine) clearCloudLiveTelemetry(ctx context.Context, _ bool) {
	e.mu.Lock()
	e.liveTelemetry = nil
	e.liveTelemetrySeq++
	cancelChamp := e.cancelChampPush
	e.cancelChampPush = nil
	e.mu.Unlock()
	if cancelChamp != nil {
		cancelChamp()
	}

	e.syncHUD()

	// Serialize against any in-flight ChampSelect / LiveClient push and ONLY send Active: false
	// when THIS machine actually pushed Active: true (wasCloudActive == true).
	// Seals all 3 shared-room banner-wipe leaks: solo exit, idle client close, and non-ARAM finish!
	e.livePushMu.Lock()
	defer e.livePushMu.Unlock()
	e.mu.Lock()
	wasCloudActive := e.cloudTelemetryActive
	e.cloudTelemetryActive = false
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	cloudReady := e.cloudStatus == "connected" && e.telemetryPausedReason == ""
	e.mu.Unlock()

	if wasCloudActive && cloudReady && protocol.IsValidRoomCode(code) {
		cCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = e.cloudClient.PushLiveTelemetry(cCtx, srv, code, pin, cloud.LiveTelemetryPayload{
			Active: false,
			Phase:  "None",
			Source: "lcu",
		})
		cancel()
	}
}

func (e *Engine) fetchAndPushPostGame(ctx context.Context, client *lcu.Client) {
	e.mu.RLock()
	eogAttempts := e.eogMaxAttempts
	eogDelay := e.eogRetryDelay
	directBackoffs := append([]time.Duration(nil), e.directGameBackoffs...)
	mhDelay := e.mhRetryDelay
	e.mu.RUnlock()
	if eogAttempts <= 0 {
		eogAttempts = 8
	}
	if eogDelay <= 0 {
		eogDelay = 1 * time.Second
	}
	if len(directBackoffs) == 0 {
		directBackoffs = []time.Duration{500 * time.Millisecond, 1 * time.Second, 2 * time.Second}
	}
	if mhDelay <= 0 {
		mhDelay = 2 * time.Second
	}

	// Step 1: Try both EOG endpoints (eog-stats-block & gameclient-eog-stats-block)
	for attempt := 0; attempt < eogAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		expectedGID := e.getFreshExpectedGameID()
		if expectedGID == "" {
			e.mu.RLock()
			settledNow := e.postGameSettled
			e.mu.RUnlock()
			if settledNow {
				return
			}
		}
		qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var eog map[string]any
		err := client.GetJSON(qCtx, "/lol-end-of-game/v1/eog-stats-block", &eog)
		cancel()
		if err == nil && len(eog) > 0 {
			if e.processEogPayload(ctx, client, eog, expectedGID) {
				return
			}
		}

		qCtx2, cancel2 := context.WithTimeout(ctx, 3*time.Second)
		var gcEog map[string]any
		err2 := client.GetJSON(qCtx2, "/lol-end-of-game/v1/gameclient-eog-stats-block", &gcEog)
		cancel2()
		if err2 == nil && len(gcEog) > 0 {
			if e.processEogPayload(ctx, client, gcEog, expectedGID) {
				return
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(eogDelay):
		}
	}

	// Step 2: Direct GET /lol-match-history/v1/games/{lastActiveGameID} with backoff retries
	expectedGID := e.getFreshExpectedGameID()
	if expectedGID != "" {
		for attempt := 0; attempt < len(directBackoffs); attempt++ {
			if ctx.Err() != nil {
				return
			}
			if e.isGameSeen(expectedGID) || e.isGameCaptured(expectedGID) {
				return
			}
			qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			var detail map[string]any
			dErr := client.GetJSON(qCtx, "/lol-match-history/v1/games/"+expectedGID, &detail)
			cancel()
			if dErr == nil && len(detail) > 0 {
				if v := lcu.ClassifyGame(detail); !v.Counted {
					if v.Label == "" {
						v.Label = "未知模式"
					}
					e.skipNonCountedGame(expectedGID, v)
					return
				}
				e.deliverNormalizedMatchDetail(ctx, client, detail)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(directBackoffs[attempt]):
			}
		}
	}

	// Step 3: Final fallback to match-history/v1/products/lol/current-summoner/matches (up to 3 attempts)
	for mhAttempt := 0; mhAttempt < 3; mhAttempt++ {
		if ctx.Err() != nil {
			return
		}
		expectedGID := e.getFreshExpectedGameID()
		if expectedGID == "" {
			e.mu.RLock()
			settledNow := e.postGameSettled
			e.mu.RUnlock()
			if settledNow {
				return
			}
		}
		qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var hist map[string]any
		err := client.GetJSON(qCtx, "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=39", &hist)
		if err == nil {
			expectedGID = e.getFreshExpectedGameID()
			rawGames := extractHistoryGames(hist)
			for _, rawG := range rawGames {
				gm, ok := rawG.(map[string]any)
				if !ok || !lcu.IsAramOrHextechGame(gm) {
					continue
				}
				gid := lcu.AsIDString(gm["gameId"])
				if gid == "" || gid == "0" {
					continue
				}
				if expectedGID != "" && gid != expectedGID {
					continue
				}
				if e.isGameSeen(gid) || e.isGameCaptured(gid) {
					continue
				}
				var detail map[string]any
				if dErr := client.GetJSON(qCtx, "/lol-match-history/v1/games/"+gid, &detail); dErr != nil || len(detail) == 0 {
					continue
				}
				cancel()
				e.deliverNormalizedMatchDetail(ctx, client, detail)
				return
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(mhDelay):
		}
	}
}

func (e *Engine) deliverNormalizedMatchDetail(ctx context.Context, client *lcu.Client, detail map[string]any) {
	e.mu.RLock()
	needHydrate := e.localPUUID == ""
	e.mu.RUnlock()
	if needHydrate && client != nil {
		hCtx, hCancel := context.WithTimeout(ctx, 2*time.Second)
		e.ensureSummonerHydrated(hCtx, client, false)
		hCancel()
	}

	detailGID := lcu.AsIDString(detail["gameId"])
	if detailGID == "0" {
		detailGID = ""
	}
	e.mu.RLock()
	puuid := e.localPUUID
	sid := e.localSummonerID
	e.mu.RUnlock()
	allowUnboundLive := e.canBindUnboundLiveFloors(detailGID)
	floors := e.floorsForGame(detailGID, allowUnboundLive)
	if detailGID != "" && floors != nil {
		e.recordGameFloors(detailGID, floors)
	}

	if rec := lcu.ExtractCoplayFromMatchDetail(detail, puuid, sid); rec != nil {
		if rec.CreatedAtMs <= 0 {
			rec.CreatedAtMs = time.Now().UnixMilli()
		}
		e.recordCoplayRecord(rec)
	}
	// Never pass includeAll=true just because Tab 0 is in custom10: real custom matches are
	// auto-detected via gameType=="CUSTOM_GAME" inside NormalizeMatchDetail.
	payload := lcu.NormalizeMatchDetail(detail, puuid, sid, floors, e.champs, false)
	e.deliverMatchIngestFull(ctx, client, payload, false, lcu.ExtractGameCreationMs(detail))
}

func (e *Engine) backfillAugments(ctx context.Context, client *lcu.Client, payload *cloud.MatchIngestPayload) {
	if client == nil || payload == nil || payload.GameID == "" {
		return
	}
	// Fast path: gameclient-eog-stats-block already holds augmentPlatformIds in memory at EOG
	{
		gcCtx, gcCancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		var gcEog map[string]any
		err := client.GetJSON(gcCtx, "/lol-end-of-game/v1/gameclient-eog-stats-block", &gcEog)
		gcCancel()
		if err == nil && len(gcEog) > 0 {
			if lcu.BackfillAugmentsFromEog(payload, gcEog, e.champs) {
				e.addLog("info", fmt.Sprintf("已从客户端实时结算块回填海克斯强化（检出禁选海克斯 ×%d）", len(payload.BannedAugmentsDetected)))
				return
			}
		}
	}

	e.mu.RLock()
	delay := e.backfillRetryDelay
	e.mu.RUnlock()
	if delay <= 0 {
		delay = 500 * time.Millisecond
	}
	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return
		}
		qCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
		var detail map[string]any
		err := client.GetJSON(qCtx, "/lol-match-history/v1/games/"+payload.GameID, &detail)
		cancel()
		if err == nil && len(detail) > 0 {
			if lcu.BackfillAugmentsFromMatchDetail(payload, detail, e.champs) {
				e.addLog("info", fmt.Sprintf("已从对局详情回填海克斯强化（检出禁选海克斯 ×%d）", len(payload.BannedAugmentsDetected)))
				return
			}
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay * time.Duration(attempt+1)):
			}
		}
	}
}

func (e *Engine) processEogPayload(ctx context.Context, client *lcu.Client, eog map[string]any, expectedGID string) bool {
	eog = lcu.UnwrapEogPayload(eog)
	if len(eog) == 0 {
		return false
	}

	gid := lcu.AsIDString(eog["gameId"])
	if gid == "" || gid == "0" {
		return false
	}

	// Only enforce expectedGID mismatch rejection when expectedGID itself is an uncaptured new game;
	// if expectedGID was ALREADY captured from Game 1 (e.g. session poll lagged in Game 2), never reject a brand-new unseen Game 2!
	effectiveExpected := expectedGID
	if effectiveExpected != "" && (e.isGameSeen(effectiveExpected) || e.isGameCaptured(effectiveExpected)) {
		effectiveExpected = ""
	}
	if effectiveExpected != "" && gid != effectiveExpected {
		return false
	}

	if v := lcu.ClassifyGame(eog); !v.Counted {
		// The game that just ended is known not to be ARAM / Hextech ARAM (Summoner's Rift, Arena,
		// bots, ARAM 1v1 ...): never settle it and stop retrying. An EOG that does not say which
		// mode it was keeps waiting for the match-history detail instead.
		if v.Known && effectiveExpected != "" && gid == effectiveExpected {
			e.skipNonCountedGame(gid, v)
			return true
		}
		return false
	}

	if e.isGameSeen(gid) || e.isGameCaptured(gid) {
		// If this already-handled game matches the current match, stop retrying;
		// otherwise it is stale previous-game EOG cache — return false to keep waiting!
		e.mu.RLock()
		settled := e.postGameSettled
		e.mu.RUnlock()
		return settled || (effectiveExpected != "" && gid == effectiveExpected)
	}

	// Deduplicate concurrent WS EOG + fetchAndPushPostGame processing for the same gameId
	e.mu.Lock()
	if e.inFlightEog[gid] {
		e.mu.Unlock()
		return false
	}
	e.inFlightEog[gid] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.inFlightEog, gid)
		e.mu.Unlock()
		e.reconcileAfterPostGameDrain(ctx, client)
	}()

	e.mu.RLock()
	needHydrate := e.localPUUID == ""
	e.mu.RUnlock()
	if needHydrate && client != nil {
		hCtx, hCancel := context.WithTimeout(ctx, 2*time.Second)
		e.ensureSummonerHydrated(hCtx, client, false)
		hCancel()
	}

	e.mu.RLock()
	puuid := e.localPUUID
	sid := e.localSummonerID
	e.mu.RUnlock()
	allowUnboundLive := e.canBindUnboundLiveFloors(gid)
	floors := e.floorsForGame(gid, allowUnboundLive)
	if gid != "" && gid != "0" && floors != nil {
		e.recordGameFloors(gid, floors)
	}

	// Extract full coplay record (allies + enemies + remake metadata) directly from EOG teams
	// with zero extra HTTP requests so live high-ELO enemy negative signals & remake lockstep work.
	if rec := lcu.ExtractCoplayFromEog(eog, puuid, sid); rec != nil {
		if rec.CreatedAtMs <= 0 {
			rec.CreatedAtMs = time.Now().UnixMilli()
		}
		e.recordCoplayRecord(rec)
	}

	// Never pass includeAll=true just because Tab 0 is in custom10: real custom matches are
	// auto-detected via gameType/queueType=="CUSTOM_GAME" inside NormalizeEogStatsBlockWithLocal.
	payload := lcu.NormalizeEogStatsBlockWithLocal(eog, puuid, sid, floors, e.champs, false)
	if len(payload.Players) == 0 && payload.MatchOutcome != "remake" {
		return false
	}

	// If Hextech ARAM EOG arrived without augments populated yet, do a bounded backfill
	if client != nil && payload.MatchOutcome != "remake" && payload.GameID != "" &&
		lcu.IsHextechQueueOrMode(eog) && !lcu.HasAnyAugments(payload.Players) {
		e.backfillAugments(ctx, client, &payload)
	}

	e.deliverMatchIngestFull(ctx, client, payload, false, time.Now().UnixMilli())
	return true
}

func (e *Engine) isGameSeen(gameID string) bool {
	if gameID == "" {
		return false
	}
	e.mu.RLock()
	seen := e.seenGameIDs[gameID]
	e.mu.RUnlock()
	return seen
}

func (e *Engine) isGameCaptured(gameID string) bool {
	if gameID == "" {
		return false
	}
	e.mu.RLock()
	captured := e.capturedGameIDs[gameID]
	e.mu.RUnlock()
	return captured
}

func (e *Engine) deliverMatchIngest(ctx context.Context, payload cloud.MatchIngestPayload) {
	e.deliverMatchIngestFull(ctx, nil, payload, false, time.Now().UnixMilli())
}

func (e *Engine) deliverMatchIngestWithForce(ctx context.Context, payload cloud.MatchIngestPayload, allowAlreadySeen bool) {
	e.deliverMatchIngestFull(ctx, nil, payload, allowAlreadySeen, time.Now().UnixMilli())
}

func (e *Engine) recordCoplayFromIngest(payload cloud.MatchIngestPayload, createdAtMs int64) {
	if payload.GameID == "" || len(payload.Players) < 2 {
		return
	}
	e.mu.RLock()
	localPUUID := lcu.CleanPUUID(e.localPUUID)
	localRawName := strings.TrimSpace(e.localGameName)
	localName := normCrewName(localRawName)
	localTagLine := strings.TrimSpace(e.localTagLine)
	e.mu.RUnlock()
	if localPUUID == "" && localName == "" {
		return
	}
	if createdAtMs <= 0 {
		createdAtMs = time.Now().UnixMilli()
	}
	coPlayers := make([]lcu.CoplayMember, 0, len(payload.Players))
	for _, p := range payload.Players {
		pu := lcu.CleanPUUID(p.PUUID)
		dn := displayShortName(p.SummonerName)
		nk := normCrewName(p.SummonerName)
		tl := extractCrewTagLine(p.SummonerName)
		// Strictly compare PUUID when both sides have non-empty PUUIDs so a duplicate-name
		// stranger (e.g. 眼泪成诗#96365 vs 眼泪成诗#45213) is never discarded as self.
		isLocal := false
		if localPUUID != "" && pu != "" {
			isLocal = pu == localPUUID
		} else if localName != "" && nk == localName {
			if localTagLine != "" && tl != "" && !strings.EqualFold(tl, localTagLine) {
				isLocal = false
			} else {
				isLocal = true
			}
		}
		if isLocal {
			continue
		}
		if pu == "" && nk == "" {
			continue
		}
		coPlayers = append(coPlayers, lcu.CoplayMember{
			PUUID:       pu,
			DisplayName: dn,
			TagLine:     tl,
			NormName:    nk,
		})
	}
	rec := &lcu.MatchCoplayRecord{
		GameID:      payload.GameID,
		IsCustom:    payload.MatchOutcome == "custom",
		CreatedAtMs: createdAtMs,
		CoPlayers:   coPlayers,
	}
	e.storeCoplayRecord(rec)
	e.crew.mu.Lock()
	e.crew.initLocked()
	alreadyInOrd := false
	for _, gid := range e.crew.recentGameOrder {
		if gid == payload.GameID {
			alreadyInOrd = true
			break
		}
	}
	if !alreadyInOrd {
		e.crew.recentGameOrder = append([]string{payload.GameID}, e.crew.recentGameOrder...)
		if len(e.crew.recentGameOrder) > maxCoplayWindow {
			e.crew.recentGameOrder = e.crew.recentGameOrder[:maxCoplayWindow]
		}
	}
	e.crew.mu.Unlock()
}

func (e *Engine) deliverMatchIngestFull(ctx context.Context, client *lcu.Client, payload cloud.MatchIngestPayload, allowAlreadySeen bool, createdAtMs int64) {
	_ = e.deliverMatchIngestFullWithLiveGroups(ctx, client, payload, allowAlreadySeen, createdAtMs, "", true, !allowAlreadySeen)
}

func (e *Engine) deliverMatchIngestFullWithMode(ctx context.Context, client *lcu.Client, payload cloud.MatchIngestPayload, allowAlreadySeen bool, createdAtMs int64, modeOverride damage.Mode) {
	_ = e.deliverMatchIngestFullWithLiveGroups(ctx, client, payload, allowAlreadySeen, createdAtMs, modeOverride, true, false)
}

func (e *Engine) deliverMatchIngestFullWithOptions(ctx context.Context, client *lcu.Client, payload cloud.MatchIngestPayload, allowAlreadySeen bool, createdAtMs int64, modeOverride damage.Mode, pushToCloud bool) error {
	return e.deliverMatchIngestFullWithLiveGroups(ctx, client, payload, allowAlreadySeen, createdAtMs, modeOverride, pushToCloud, false)
}

func (e *Engine) deliverMatchIngestFullWithLiveGroups(ctx context.Context, client *lcu.Client, payload cloud.MatchIngestPayload, allowAlreadySeen bool, createdAtMs int64, modeOverride damage.Mode, pushToCloud bool, useLiveGroupsIfMatching bool) error {
	if len(payload.Players) == 0 && payload.MatchOutcome != "remake" {
		return fmt.Errorf("战绩中没有玩家数据")
	}
	if payload.GameID != "" {
		e.mu.Lock()
		if !allowAlreadySeen && (e.seenGameIDs[payload.GameID] || e.capturedGameIDs[payload.GameID]) {
			e.mu.Unlock()
			return nil
		}
		e.capturedGameIDs[payload.GameID] = true
		e.mu.Unlock()
	}

	payloadCopy := payload
	isManualImport := allowAlreadySeen
	e.mu.Lock()
	curPhase := e.phase
	curActiveGID := e.lastActiveGameID
	liveInNewerMatch := !isManualImport && (curPhase == "ChampSelect" ||
		((curPhase == "GameStart" || curPhase == "InProgress" || curPhase == "Reconnect") &&
			curActiveGID != "" && payloadCopy.GameID != "" && curActiveGID != payloadCopy.GameID))
	var cancelChamp context.CancelFunc
	if !liveInNewerMatch {
		e.liveTelemetry = nil
		e.liveTelemetrySeq++
		cancelChamp = e.cancelChampPush
		e.cancelChampPush = nil
		e.postGameSettled = true
	}
	srv := e.cfg.ServerURL
	code := e.cfg.RoomCode
	pin := e.cfg.Pin
	autoSolo := e.cfg.AutoRecordSolo
	localPUUID := lcu.CleanPUUID(e.localPUUID)
	if client == nil {
		client = e.lcuClient
	}
	e.mu.Unlock()
	if cancelChamp != nil {
		cancelChamp()
	}
	e.syncHUD()

	// Remember finished game in L4 co-play cache so back-to-back games immediately see each other
	if payloadCopy.MatchOutcome != "remake" && !allowAlreadySeen {
		e.recordCoplayFromIngest(payloadCopy, createdAtMs)
	}

	var ingestOpts damage.IngestOptions
	ingestOpts.PlayedAtMs = createdAtMs
	ingestOpts.ModeOverride = modeOverride
	ingestOpts.UseLiveGroupsIfMatching = useLiveGroupsIfMatching && !liveInNewerMatch
	if liveInNewerMatch {
		ingestOpts.KeepLiveRoster = true
		ingestOpts.PreserveLiveSetup = true
	}
	if isManualImport {
		ingestOpts.Historical = true
		ingestOpts.KeepLiveRoster = true
	}

	// Never pollute tonight's multiplayer ledger with a live 1-person aborted custom practice room
	// OR a live solo 5v5 remake! Non-manual 5v5 remakes also pass through evaluateMatchCrew.
	if !isManualImport && payloadCopy.MatchOutcome == "remake" && localPUUID != "" {
		if len(payloadCopy.Players) < 2 {
			e.addLog("info", fmt.Sprintf("检测到单人自定义中止局 (gameId=%s)，未计入今晚总榜", payloadCopy.GameID))
			return nil
		}
		ds := e.damage.Snapshot()
		isManualRoster := ds.RosterSource == "manual" && !ds.Placeholder && len(ds.Players) >= 2
		isCustomRemake := strings.Contains(payloadCopy.QueueName, "自定义") || len(payloadCopy.Players) > 5
		eval := e.evaluateMatchCrewWithRemake(ctx, client, payloadCopy.GameID, createdAtMs, isCustomRemake, true, payloadCopy.Players, true)
		if eval.Kind == CrewVerdictSolo || eval.Kind == CrewVerdictSuspected {
			isL1Solo := eval.Source == "L1_solo_lobby"
			if !autoSolo && (isL1Solo || !isManualRoster) {
				e.crew.mu.Lock()
				e.crew.lastSoloSkip = fmt.Sprintf("刚才的%s重开局判定为%s，已自动拦截未计入今晚总榜", payloadCopy.QueueName, eval.BadgeLabel)
				e.crew.lastSoloSkipGameID = ""
				e.crew.lastSoloSkipPayload = nil
				e.crew.mu.Unlock()
				e.addLog("info", fmt.Sprintf("单排防污染门禁已拦截单排重开局 (%s · %s)：不写入车队历史与最近战绩", payloadCopy.GameID, eval.Reason))
				e.syncHUD()
				return nil
			}
		} else if eval.Kind == CrewVerdictConfirmed || eval.Kind == CrewVerdictCustom {
			if !isManualRoster {
				ingestOpts.CrewPUUIDs = eval.CrewPUUIDs
				ingestOpts.CrewNames = eval.CrewNames
			}
			ingestOpts.CrewSummary = eval.BadgeLabel
			ingestOpts.CrewSource = eval.Source
		}
	}

	// Run 4-level crew detection whenever we know the logged-in local account and this isn't a remake
	if payloadCopy.MatchOutcome != "remake" && localPUUID != "" {
		ds := e.damage.Snapshot()
		isManualRoster := ds.RosterSource == "manual" && !ds.Placeholder && len(ds.Players) >= 2
		eval := e.evaluateMatchCrew(ctx, client, payloadCopy.GameID, createdAtMs, payloadCopy.MatchOutcome == "custom", payloadCopy.Players, !isManualImport)

		if isManualImport {
			// Manual import from "导入近期战绩" / "拉取最近战绩": 0 blocking!
			// If confirmed crew >= 2, strip random strangers into ExcludedPlayers (1-click restorable);
			// if solo/suspected, keep all players active so user can inspect/replay the imported match freely.
			ingestOpts.CrewSummary = eval.BadgeLabel
			ingestOpts.CrewSource = eval.Source
			if eval.Kind == CrewVerdictConfirmed || eval.Kind == CrewVerdictCustom {
				ingestOpts.CrewPUUIDs = eval.CrewPUUIDs
				ingestOpts.CrewNames = eval.CrewNames
			}
		} else {
			switch eval.Kind {
			case CrewVerdictSolo:
				isL1Solo := eval.Source == "L1_solo_lobby"
				if !autoSolo && (isL1Solo || !isManualRoster) {
					// Pure solo random queue: intercept local ledger settlement AND cloud push,
					// while retaining the payload for 1-click manual override ("这局是开黑 · 立刻计入")
					// in case a non-friend voice-chat premade launched mid-game without L1/L2 proof.
					savedSoloPayload := payloadCopy
					savedSoloPayload.Players = append([]cloud.MatchIngestPlayer(nil), payloadCopy.Players...)
					e.crew.mu.Lock()
					e.crew.lastSoloSkip = fmt.Sprintf("刚才的%s判定为%s，已自动拦截未计入今晚总榜与云端房间（若实际为开黑可点右侧「立刻计入」）", payloadCopy.QueueName, eval.BadgeLabel)
					e.crew.lastSoloSkipGameID = payloadCopy.GameID
					e.crew.lastSoloSkipPayload = &savedSoloPayload
					e.crew.mu.Unlock()
					e.addLog("info", fmt.Sprintf("单排防污染门禁已拦截本局 (%s · %s)：不计入总榜也不推云端", payloadCopy.GameID, eval.Reason))
					e.syncHUD()
					return nil
				}
				if autoSolo {
					ingestOpts.KeepLiveRoster = true
					ingestOpts.CrewSummary = "单排(已开启自动算分)"
					ingestOpts.CrewSource = "solo_override"
				}
			case CrewVerdictSuspected:
				if !autoSolo && !isManualRoster {
					// Single non-friend met 2 games in a row within <= 2h: non-blocking top confirm bar!
					e.crew.mu.Lock()
					e.crew.pendingConfirm = &PendingCrewConfirmation{
						GameID:         payloadCopy.GameID,
						QueueName:      payloadCopy.QueueName,
						SuspectedNames: append([]string(nil), eval.SuspectedNames...),
						Reason:         eval.Reason,
						CreatedAt:      time.Now().Format("15:04"),
						PlayerCount:    len(payloadCopy.Players),
						payload:        payloadCopy,
						crewEval:       eval,
					}
					e.crew.mu.Unlock()
					e.addLog("warn", fmt.Sprintf("检测到疑似车友（%s · 连同 2 场）：等待顶部确认条确认后再计入", strings.Join(eval.SuspectedNames, "、")))
					e.syncHUD()
					return nil
				}
			case CrewVerdictConfirmed, CrewVerdictCustom:
				if !isManualRoster {
					ingestOpts.CrewPUUIDs = eval.CrewPUUIDs
					ingestOpts.CrewNames = eval.CrewNames
				}
				ingestOpts.CrewSummary = eval.BadgeLabel
				ingestOpts.CrewSource = eval.Source
				e.crew.mu.Lock()
				e.crew.lastSoloSkip = ""
				e.crew.lastSoloSkipGameID = ""
				e.crew.lastSoloSkipPayload = nil
				e.crew.mu.Unlock()
			}
		}
	}

	// Settle into the local authoritative damage-match engine FIRST (including Remake void handling).
	// Any local settlement error MUST abort immediately so invalid/archived matches never overwrite
	// lastIngest or push to the bound cloud room.
	rr, dErr := e.damage.ApplyMatchIngestWithOptions(payloadCopy, ingestOpts)
	if dErr != nil {
		e.addLog("warn", fmt.Sprintf("本局没有记进今晚：%v", dErr))
		e.syncHUD()
		return dErr
	}

	e.mu.Lock()
	e.lastIngest = &payloadCopy
	e.lastIngestAt = time.Now().Format("15:04:05")
	e.lastIngestPushed = false
	e.mu.Unlock()

	if rr != nil {
		if rr.IsRemake {
			e.addLog("warn", "检测到客户端提前重开，已自动作废本局（不计场次与胜场，个人系数原样保留）")
		} else {
			e.addLog("ok", fmt.Sprintf("赛后伤害已自动结算：第 %d 局胜出 %s", rr.RoundNumber, strings.Join(rr.WinnerLabels, " / ")))
			// Stamp the cloud push with the exact groups / nicknames / factors used for this settlement,
			// so the web ledger records the same mode and the same groups the host clicked.
			annotated := payload
			annotated.Players = append([]cloud.MatchIngestPlayer(nil), payload.Players...)
			annotateIngestWithRoundAndRoster(&annotated, rr, e.damage.Snapshot().Players)
			payload = annotated
			e.mu.Lock()
			stored := annotated
			e.lastIngest = &stored
			e.mu.Unlock()
		}
	}
	// Refresh HUD AFTER damage settlement so 2+2+1 winner & banned augment alerts appear immediately
	e.syncHUD()

	if payload.MatchOutcome == "remake" {
		return nil
	}

	if !pushToCloud {
		e.addLog("info", fmt.Sprintf("已把历史战绩记进今晚（%s · %d人）", payload.QueueName, len(payload.Players)))
		return nil
	}

	if !protocol.IsValidRoomCode(code) {
		e.addLog("info", fmt.Sprintf("本局精准伤害（%d人）已自动录入本地结算台", len(payload.Players)))
		return nil
	}

	if err := e.showTotalsFirst(ctx); e.skipPostGameIngest(err) {
		return nil
	}
	pushPayload := payload
	pushPayload.ForceRepush = allowAlreadySeen
	pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := e.cloudClient.PushMatchIngest(pCtx, srv, code, pin, pushPayload)
	if err != nil {
		e.addLog("error", fmt.Sprintf("这一局的战绩没有推到网页（可点「重新同步到网页」重试）: %v", err))
		return nil
	}

	e.mu.Lock()
	if payload.GameID != "" {
		e.seenGameIDs[payload.GameID] = true
	}
	e.lastIngestPushed = true
	if !resp.Duplicate {
		e.pushedCount++
	}
	e.mu.Unlock()
	e.addLog("ok", fmt.Sprintf("赛后精准战绩已同步至云端房间 %s（%s · %d人 · 禁选海克斯检出 %d 条）",
		code, payload.QueueName, len(payload.Players), len(payload.BannedAugmentsDetected)))
	return nil
}
