package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hex-aram-assistant/internal/protocol"
)

const defaultUserAgent = "HexAramAssistant/2.6.2 (OfficialReadOnly)"

// HTTPError represents a non-2xx response from the cloud sync server.
type HTTPError struct {
	StatusCode int
	Message    string
}

func (e *HTTPError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

// MatchIngestPlayer mirrors /api/rooms/:code/ingest player schema.
type MatchIngestPlayer struct {
	SummonerName  string `json:"summonerName"`
	PUUID         string `json:"puuid,omitempty"`
	ProfileIconID int    `json:"profileIconId,omitempty"`
	ChampionID    int    `json:"championId,omitempty"`
	ChampionName  string `json:"championName,omitempty"`
	Floor         int    `json:"floor,omitempty"`
	Team10p       string `json:"team10p,omitempty"`
	Damage        int    `json:"damage"`
	DamageTaken   int    `json:"damageTaken"`
	Gold          int    `json:"gold"`
	Kills         int    `json:"kills"`
	Deaths        int    `json:"deaths"`
	Assists       int    `json:"assists"`
	Healing       int    `json:"healing"`
	Pentakills    int    `json:"pentakills"`
	Augments      []int  `json:"augments"`

	// Desktop-assistant grouping at game end so the web ledger settles exactly what the host clicked.
	DisplayName     string `json:"displayName,omitempty"`     // custom streamer/friend nickname
	Group           string `json:"group,omitempty"`           // A / B / C / OUT / BLUE / RED ("" = 个人赛)
	GroupMultiplier int    `json:"groupMultiplier,omitempty"` // 2 for C组单人双倍
	FactorPct       int    `json:"factorPct,omitempty"`       // personal factor in hundredths (115 = 1.15x)
	Excluded        bool   `json:"excluded,omitempty"`        // 路人 / not counted
}

// BannedAugmentHit records a detected banned Hextech augment.
type BannedAugmentHit struct {
	SummonerName string `json:"summonerName"`
	PUUID        string `json:"puuid,omitempty"`
	AugmentID    int    `json:"augmentId"`
	CNName       string `json:"cnName"`
}

// MatchIngestPayload is posted to POST /api/rooms/:code/ingest at EndOfGame.
type MatchIngestPayload struct {
	Source                 string              `json:"source"`
	GameID                 string              `json:"gameId"`
	QueueName              string              `json:"queueName"`
	GameDurationSec        int                 `json:"gameDurationSec"`
	MatchOutcome           string              `json:"matchOutcome"`
	Players                []MatchIngestPlayer `json:"players"`
	BannedAugmentsDetected []BannedAugmentHit  `json:"bannedAugmentsDetected"`

	// Optional desktop-assistant verdict (mode + winners) attached when the match was settled locally.
	AssistantMode       string   `json:"assistantMode,omitempty"`       // 2+2+1 / 2+2 / solo / custom10
	AssistantModeLabel  string   `json:"assistantModeLabel,omitempty"`  // 2+2+1 / 2+2 / 个人赛 / 十人自定义
	AssistantSoloPayout string   `json:"assistantSoloPayout,omitempty"` // grab_1 / head_tail / winner_all / keep_mid when AssistantMode == solo
	WinnerLabels        []string `json:"winnerLabels,omitempty"`
	ForceRepush         bool     `json:"forceRepush,omitempty"` // explicit user re-push / manual pull updates an existing cloud ingest
	AssistantVersion    string   `json:"assistantVersion,omitempty"`
}

// AssistantSetupPlayer describes one roster member exactly as the desktop assistant currently groups them.
type AssistantSetupPlayer struct {
	Name          string `json:"name"`
	GameName      string `json:"gameName,omitempty"`
	TagLine       string `json:"tagLine,omitempty"`
	ProfileIconID int    `json:"profileIconId,omitempty"`
	Group         string `json:"group,omitempty"` // A / B / C / OUT / BLUE / RED ("" = 个人赛)
	GroupLabel    string `json:"groupLabel,omitempty"`
	Floor         int    `json:"floor,omitempty"` // 1..5 champ-select floor when known
	Multiplier    int    `json:"multiplier"`      // group multiplier (3楼单人双倍 = 2)
	FactorPct     int    `json:"factorPct"`       // personal factor in hundredths (115 = 1.15x)
	IsHost        bool   `json:"isHost,omitempty"`
	Excluded      bool   `json:"excluded,omitempty"`
}

// AssistantSetupHook mirrors one independent 1v1 side hook ("把挂" or "单局单挑").
type AssistantSetupHook struct {
	PlayerA           string `json:"playerA"`
	PlayerB           string `json:"playerB"`
	RatioA            int    `json:"ratioA"`
	RatioB            int    `json:"ratioB"`
	RatioLabel        string `json:"ratioLabel"`
	UsePersonalFactor bool   `json:"usePersonalFactor,omitempty"`
	SingleRound       bool   `json:"singleRound,omitempty"`
	Active            bool   `json:"active"`
}

// AssistantSetupPayload is posted to POST /api/rooms/:code/assistant-setup whenever the host changes
// the mode, draws/swaps groups, renames, excludes or votes, so web viewers see the same setup instantly.
type AssistantSetupPayload struct {
	Active           bool                   `json:"active"`
	Disconnect       bool                   `json:"disconnect,omitempty"`
	Mode             string                 `json:"mode"`
	ModeLabel        string                 `json:"modeLabel"`
	RuleLabel        string                 `json:"ruleLabel,omitempty"`
	SoloPayout       string                 `json:"soloPayout,omitempty"`
	Formula          string                 `json:"formula,omitempty"`
	GroupsLocked     bool                   `json:"groupsLocked"`
	FloorOrdered     bool                   `json:"floorOrdered,omitempty"`
	RosterSource     string                 `json:"rosterSource,omitempty"`
	Players          []AssistantSetupPlayer `json:"players"`
	Hooks            []AssistantSetupHook   `json:"hooks,omitempty"`
	AutoScore        bool                   `json:"autoScore,omitempty"` // finished games arrive as a total, nobody fills them in
	Rev              uint64                 `json:"rev"`
	SenderName       string                 `json:"senderName,omitempty"`
	UpdatedAt        string                 `json:"updatedAt,omitempty"`
	AssistantVersion string                 `json:"assistantVersion,omitempty"`
}

// NightBoardPerson is one person's total over the night. Points are in hundredths of a unit.
type NightBoardPerson struct {
	Name      string `json:"name"`
	Games     int    `json:"games"`
	Wins      int    `json:"wins"`
	Lasts     int    `json:"lasts"`
	Net       int    `json:"net"` // + receives, - gives
	AvgDamage int    `json:"avgDamage,omitempty"`
	MaxDamage int    `json:"maxDamage,omitempty"`
}

// NightBoardTransfer is one step of the end-of-night clearance.
type NightBoardTransfer struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Amount int    `json:"amount"`
}

// NightBoardHook is the head-to-head score of one 把挂 pair over the night.
type NightBoardHook struct {
	A     string `json:"a"`
	B     string `json:"b"`
	WinsA int    `json:"winsA"`
	WinsB int    `json:"winsB"`
	Draws int    `json:"draws,omitempty"`
	Ratio string `json:"ratio,omitempty"`
}

// NightBoardGamePlayer is one counted player of one game. Strangers are never listed.
type NightBoardGamePlayer struct {
	Name     string `json:"name"`
	Champion string `json:"champion,omitempty"`
	Group    string `json:"group,omitempty"` // A / B / C / OUT / BLUE / RED ("" in 各自为战)
	Damage   int    `json:"damage"`
	Score    int64  `json:"score,omitempty"` // damage after factor and doubled seat, when it differs
	Net      int    `json:"net"`
	Hook     int    `json:"hook,omitempty"` // the part of Net that comes from 单挑 / 把挂
	Win      bool   `json:"win,omitempty"`
}

// NightBoardGame is one game of the night.
type NightBoardGame struct {
	No          int                    `json:"no"`
	GameID      string                 `json:"gameId,omitempty"`
	Time        string                 `json:"time,omitempty"`
	DurationSec int                    `json:"durationSec,omitempty"`
	Mode        string                 `json:"mode"`
	QueueName   string                 `json:"queueName,omitempty"`
	Remake      bool                   `json:"remake,omitempty"`
	Winners     []string               `json:"winners,omitempty"`
	Note        string                 `json:"note,omitempty"` // e.g. why the main pot was voided
	Players     []NightBoardGamePlayer `json:"players,omitempty"`
}

// NightBoardPayload is posted to POST /api/rooms/:code/night-board: tonight's result exactly as this
// assistant settled it, so the web only has to show it.
type NightBoardPayload struct {
	Source           string               `json:"source"`             // random id of this installation: two PCs never overwrite each other
	TakeOver         bool                 `json:"takeOver,omitempty"` // the user asked for this computer's result
	Cleared          bool                 `json:"cleared,omitempty"`  // the last game was deleted: the page must not show it any more
	Date             string               `json:"date"`
	Unit             string               `json:"unit"`
	RuleLabel        string               `json:"ruleLabel,omitempty"`
	Rounds           int                  `json:"rounds"`
	Remakes          int                  `json:"remakes,omitempty"`
	LastGameAtMs     int64                `json:"lastGameAtMs,omitempty"`
	People           []NightBoardPerson   `json:"people"`
	Transfers        []NightBoardTransfer `json:"transfers"`
	Hooks            []NightBoardHook     `json:"hooks,omitempty"`
	Games            []NightBoardGame     `json:"games"`
	Text             string               `json:"text,omitempty"` // ready-to-paste report
	SenderName       string               `json:"senderName,omitempty"`
	AssistantVersion string               `json:"assistantVersion,omitempty"`
}

// LiveTelemetryPlayer mirrors /api/rooms/:code/live-telemetry player schema.
type LiveTelemetryPlayer struct {
	SummonerName           string  `json:"summonerName"`
	ChampionName           string  `json:"championName,omitempty"`
	Team10p                string  `json:"team10p,omitempty"`
	Floor                  int     `json:"floor,omitempty"`
	Level                  int     `json:"level"`
	Kills                  int     `json:"kills"`
	Deaths                 int     `json:"deaths"`
	Assists                int     `json:"assists"`
	CS                     int     `json:"cs"`
	ItemGold               int     `json:"itemGold"`
	IsDead                 bool    `json:"isDead"`
	RespawnTimerSec        float64 `json:"respawnTimerSec"`
	Pentakills             int     `json:"pentakills"`
	DamageDealtToChampions *int    `json:"damageDealtToChampions,omitempty"`
}

// LiveTelemetryEvent mirrors notable in-game events (Multikills, Ace, FirstBlood, etc.).
type LiveTelemetryEvent struct {
	EventName    string `json:"eventName"`
	EventTimeSec int    `json:"eventTimeSec"`
	KillerName   string `json:"killerName,omitempty"`
	VictimName   string `json:"victimName,omitempty"`
	KillStreak   int    `json:"killStreak,omitempty"`
	Summary      string `json:"summary"`
}

// LiveTelemetryPayload is posted to POST /api/rooms/:code/live-telemetry during live matches.
type LiveTelemetryPayload struct {
	Active           bool                  `json:"active"`
	Phase            string                `json:"phase"`
	Source           string                `json:"source"`
	GameMode         string                `json:"gameMode"`
	MapName          string                `json:"mapName"`
	GameTimeSec      int                   `json:"gameTimeSec"`
	IsDemo           bool                  `json:"isDemo,omitempty"`
	DamageAvailable  bool                  `json:"damageAvailable"`
	ActivePlayerName string                `json:"activePlayerName,omitempty"`
	SenderName       string                `json:"senderName,omitempty"`
	UpdatedAt        string                `json:"updatedAt,omitempty"`
	AssistantVersion string                `json:"assistantVersion,omitempty"`
	Players          []LiveTelemetryPlayer `json:"players"`
	RecentEvents     []LiveTelemetryEvent  `json:"recentEvents"`
}

// IngestResponse represents the JSON returned by /api/rooms/:code/ingest.
type IngestResponse struct {
	Duplicate bool `json:"duplicate"`
	Ingest    struct {
		ID string `json:"id"`
	} `json:"ingest"`
}

// RoomSummary holds minimal metadata from GET /api/rooms/:code.
type RoomSummary struct {
	RoomCode string `json:"roomCode"`
	HasPin   bool   `json:"hasPin"`
	Status   string `json:"status"`
	Room     struct {
		Name string `json:"name"`
	} `json:"room"`
}

// CreateRoomResponse holds the created room metadata returned by POST /api/rooms.
type CreateRoomResponse struct {
	RoomCode  string `json:"roomCode"`
	HostToken string `json:"hostToken,omitempty"`
	HasPin    bool   `json:"hasPin"`
	Room      struct {
		Name string `json:"name"`
	} `json:"room"`
}

// Client pushes live telemetry and exact post-game match stats to the sync server.
type Client struct {
	remoteHTTP   *http.Client
	directHTTP   *http.Client
	loopbackHTTP *http.Client
	appVersion   string
}

// SetAppVersion stamps outgoing cloud sync headers with the running assistant's semantic version.
func (c *Client) SetAppVersion(v string) {
	if c == nil {
		return
	}
	c.appVersion = strings.TrimSpace(v)
}

func (c *Client) effectiveUserAgent() string {
	if c != nil && c.appVersion != "" {
		return fmt.Sprintf("HexAramAssistant/%s (OfficialReadOnly)", c.appVersion)
	}
	return defaultUserAgent
}

// NewClient constructs a cloud sync HTTP client.
// Remote HTTPS targets honor env proxy + Windows WinINET system proxy (with fast dial/TLS
// timeouts and direct fallback), while loopback targets strictly force Proxy: nil.
func NewClient() *Client {
	return &Client{
		remoteHTTP: &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				Proxy: resolveRemoteProxy,
				DialContext: (&net.Dialer{
					Timeout:   3 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout:   4 * time.Second,
				ResponseHeaderTimeout: 6 * time.Second,
			},
		},
		directHTTP: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: (&net.Dialer{
					Timeout:   4 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout:   6 * time.Second,
				ResponseHeaderTimeout: 8 * time.Second,
			},
		},
		loopbackHTTP: &http.Client{
			Timeout: 6 * time.Second,
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
	}
}

func (c *Client) doRequest(ctx context.Context, serverURL, method, endpoint string, bodyBytes []byte, pin string) (*http.Response, error) {
	makeReq := func() (*http.Request, error) {
		var rdr io.Reader
		if bodyBytes != nil {
			rdr = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, rdr)
		if err != nil {
			return nil, err
		}
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json; charset=utf-8")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.effectiveUserAgent())
		if c != nil && c.appVersion != "" {
			req.Header.Set("X-Assistant-Version", c.appVersion)
		}
		if strings.TrimSpace(pin) != "" {
			req.Header.Set("X-Room-Pin", strings.TrimSpace(pin))
		}
		return req, nil
	}

	req, err := makeReq()
	if err != nil {
		return nil, err
	}
	if protocol.IsLoopbackURL(serverURL) {
		return c.loopbackHTTP.Do(req)
	}
	resp, err := c.remoteHTTP.Do(req)
	if err != nil && ctx.Err() == nil {
		// If a stale/blackholed Windows system proxy caused a transport failure, retry once directly
		if directReq, rErr := makeReq(); rErr == nil {
			directClient := c.directHTTP
			if directClient == nil {
				directClient = c.loopbackHTTP
			}
			if directResp, dErr := directClient.Do(directReq); dErr == nil {
				return directResp, nil
			}
		}
	}
	return resp, err
}

// CreateRoom creates a new private hosted cloud room via POST /api/rooms.
func (c *Client) CreateRoom(ctx context.Context, serverURL string, payload map[string]any) (*CreateRoomResponse, error) {
	base := protocol.NormalizeServerURL(serverURL)
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/api/rooms", base)
	resp, err := c.doRequest(ctx, base, http.MethodPost, endpoint, bodyBytes, "")
	if err != nil {
		return nil, fmt.Errorf("连接云端服务器失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{StatusCode: resp.StatusCode, Message: extractErrText(raw)}
	}
	var out CreateRoomResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("解析开房响应失败: %w", err)
	}
	if !protocol.IsValidRoomCode(out.RoomCode) {
		return nil, fmt.Errorf("云端返回了无效的房号: %q", out.RoomCode)
	}
	out.RoomCode = protocol.NormalizeRoomCode(out.RoomCode)
	return &out, nil
}

// VerifyRoom checks that the room exists (and verifies PIN if provided).
func (c *Client) VerifyRoom(ctx context.Context, serverURL, roomCode, pin string) (*RoomSummary, error) {
	base := protocol.NormalizeServerURL(serverURL)
	code := protocol.NormalizeRoomCode(roomCode)
	if !protocol.IsValidRoomCode(code) {
		return nil, fmt.Errorf("房间码格式无效: %q", roomCode)
	}

	endpoint := fmt.Sprintf("%s/api/rooms/%s", base, url.PathEscape(code))
	resp, err := c.doRequest(ctx, base, http.MethodGet, endpoint, nil, "")
	if err != nil {
		return nil, fmt.Errorf("连接云端服务器失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("房间校验失败: %w", &HTTPError{StatusCode: resp.StatusCode, Message: extractErrText(raw)})
	}

	var summary RoomSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		return nil, fmt.Errorf("解析房间信息失败: %w", err)
	}

	if summary.HasPin {
		if strings.TrimSpace(pin) == "" {
			return nil, &HTTPError{
				StatusCode: http.StatusForbidden,
				Message:    "该房间已设置编辑口令 PIN，请填写口令后再绑定",
			}
		}
		verifyURL := fmt.Sprintf("%s/api/rooms/%s/verify-pin", base, url.PathEscape(code))
		pResp, err := c.doRequest(ctx, base, http.MethodPost, verifyURL, []byte(`{}`), pin)
		if err != nil {
			return nil, fmt.Errorf("校验房间口令失败: %w", err)
		}
		defer pResp.Body.Close()
		pRaw, _ := io.ReadAll(io.LimitReader(pResp.Body, 64<<10))
		if pResp.StatusCode != http.StatusOK {
			return nil, &HTTPError{
				StatusCode: pResp.StatusCode,
				Message:    "口令校验未通过: " + extractErrText(pRaw),
			}
		}
	}

	return &summary, nil
}

// PushLiveTelemetry posts ephemeral mid-game telemetry to /api/rooms/:code/live-telemetry.
func (c *Client) PushLiveTelemetry(
	ctx context.Context,
	serverURL, roomCode, pin string,
	payload LiveTelemetryPayload,
) error {
	base := protocol.NormalizeServerURL(serverURL)
	code := protocol.NormalizeRoomCode(roomCode)
	if !protocol.IsValidRoomCode(code) {
		return fmt.Errorf("无效房间码: %q", roomCode)
	}

	if c != nil && c.appVersion != "" && payload.AssistantVersion == "" {
		payload.AssistantVersion = c.appVersion
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/api/rooms/%s/live-telemetry", base, url.PathEscape(code))
	resp, err := c.doRequest(ctx, base, http.MethodPost, endpoint, bodyBytes, pin)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &HTTPError{StatusCode: resp.StatusCode, Message: extractErrText(raw)}
	}
	return nil
}

// PushAssistantSetup posts the desktop assistant's current mode / groups / factors to
// /api/rooms/:code/assistant-setup (ephemeral on the server, re-pushed on every change).
func (c *Client) PushAssistantSetup(
	ctx context.Context,
	serverURL, roomCode, pin string,
	payload AssistantSetupPayload,
) error {
	base := protocol.NormalizeServerURL(serverURL)
	code := protocol.NormalizeRoomCode(roomCode)
	if !protocol.IsValidRoomCode(code) {
		return fmt.Errorf("无效房间码: %q", roomCode)
	}
	if c != nil && c.appVersion != "" && payload.AssistantVersion == "" {
		payload.AssistantVersion = c.appVersion
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/api/rooms/%s/assistant-setup", base, url.PathEscape(code))
	resp, err := c.doRequest(ctx, base, http.MethodPost, endpoint, bodyBytes, pin)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &HTTPError{StatusCode: resp.StatusCode, Message: extractErrText(raw)}
	}
	return nil
}

// PushNightBoard posts tonight's result to /api/rooms/:code/night-board. The server stores it with the
// room, so friends still see it after this computer is switched off.
func (c *Client) PushNightBoard(
	ctx context.Context,
	serverURL, roomCode, pin string,
	payload NightBoardPayload,
) error {
	base := protocol.NormalizeServerURL(serverURL)
	code := protocol.NormalizeRoomCode(roomCode)
	if !protocol.IsValidRoomCode(code) {
		return fmt.Errorf("无效房间码: %q", roomCode)
	}
	if c != nil && c.appVersion != "" && payload.AssistantVersion == "" {
		payload.AssistantVersion = c.appVersion
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/api/rooms/%s/night-board", base, url.PathEscape(code))
	resp, err := c.doRequest(ctx, base, http.MethodPost, endpoint, bodyBytes, pin)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &HTTPError{StatusCode: resp.StatusCode, Message: extractErrText(raw)}
	}
	return nil
}

// PushMatchIngest posts exact post-game match stats to /api/rooms/:code/ingest.
func (c *Client) PushMatchIngest(
	ctx context.Context,
	serverURL, roomCode, pin string,
	payload MatchIngestPayload,
) (*IngestResponse, error) {
	base := protocol.NormalizeServerURL(serverURL)
	code := protocol.NormalizeRoomCode(roomCode)
	if !protocol.IsValidRoomCode(code) {
		return nil, fmt.Errorf("无效房间码: %q", roomCode)
	}

	if c != nil && c.appVersion != "" && payload.AssistantVersion == "" {
		payload.AssistantVersion = c.appVersion
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/api/rooms/%s/ingest", base, url.PathEscape(code))
	resp, err := c.doRequest(ctx, base, http.MethodPost, endpoint, bodyBytes, pin)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{StatusCode: resp.StatusCode, Message: extractErrText(raw)}
	}
	var out IngestResponse
	_ = json.Unmarshal(raw, &out)
	return &out, nil
}

func extractErrText(raw []byte) string {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		if msg, ok := m["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return msg
		}
		if msg, ok := m["error"].(string); ok && strings.TrimSpace(msg) != "" {
			return msg
		}
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > 160 {
		return text[:160]
	}
	return text
}

// BuildDemoLiveTelemetry constructs a realistic simulated mid-game telemetry packet
// matching official 127.0.0.1:2999 read-only fields (without fabricating fake mid-game damage).
func BuildDemoLiveTelemetry(tick int) LiveTelemetryPayload {
	if tick < 0 {
		tick = 0
	}
	gameTime := 760 + tick*45
	return LiveTelemetryPayload{
		Active:           true,
		Phase:            "InProgress",
		Source:           "demo",
		GameMode:         "KIWI",
		MapName:          "嚎哭深渊 · 海克斯大乱斗 (演示模拟)",
		GameTimeSec:      gameTime,
		IsDemo:           true,
		DamageAvailable:  false,
		ActivePlayerName: "炫神",
		SenderName:       "HexAramAssistant(演示)",
		UpdatedAt:        time.Now().UTC().Format(time.RFC3339),
		Players: []LiveTelemetryPlayer{
			{
				SummonerName:    "炫神",
				ChampionName:    "杰斯",
				Team10p:         "blue",
				Floor:           1,
				Level:           16,
				Kills:           12 + tick,
				Deaths:          5,
				Assists:         14 + tick,
				CS:              54 + tick*4,
				ItemGold:        12800 + tick*900,
				IsDead:          false,
				RespawnTimerSec: 0,
				Pentakills:      0,
			},
			{
				SummonerName:    "龙神",
				ChampionName:    "卡莎",
				Team10p:         "blue",
				Floor:           2,
				Level:           16,
				Kills:           10 + tick,
				Deaths:          6,
				Assists:         13,
				CS:              49 + tick*3,
				ItemGold:        12100 + tick*750,
				IsDead:          false,
				RespawnTimerSec: 0,
				Pentakills:      1,
			},
			{
				SummonerName:    "阿伟",
				ChampionName:    "拉克丝",
				Team10p:         "blue",
				Floor:           3,
				Level:           15,
				Kills:           8,
				Deaths:          6,
				Assists:         20 + tick,
				CS:              36,
				ItemGold:        10900 + tick*600,
				IsDead:          tick%2 == 1,
				RespawnTimerSec: float64((tick % 2) * 14),
				Pentakills:      0,
			},
			{
				SummonerName:    "老陈",
				ChampionName:    "墨菲特",
				Team10p:         "blue",
				Floor:           4,
				Level:           15,
				Kills:           6,
				Deaths:          9,
				Assists:         18,
				CS:              31,
				ItemGold:        10300 + tick*500,
				IsDead:          false,
				RespawnTimerSec: 0,
				Pentakills:      0,
			},
			{
				SummonerName:    "小胖",
				ChampionName:    "布隆",
				Team10p:         "blue",
				Floor:           5,
				Level:           14,
				Kills:           2,
				Deaths:          8,
				Assists:         26 + tick,
				CS:              22,
				ItemGold:        9400 + tick*400,
				IsDead:          true,
				RespawnTimerSec: 18.5,
				Pentakills:      0,
			},
		},
		RecentEvents: []LiveTelemetryEvent{
			{
				EventName:    "Multikill",
				EventTimeSec: gameTime - 18,
				KillerName:   "龙神",
				KillStreak:   5,
				Summary:      "🔥 五杀！龙神 (卡莎)",
			},
			{
				EventName:    "TurretKilled",
				EventTimeSec: gameTime - 6,
				KillerName:   "炫神",
				Summary:      "推掉敌方外塔 · 炫神",
			},
		},
	}
}

// BuildDemoMatchIngest builds a deterministic realistic post-game exact damage payload
// including 1F-5F floors and banned Hextech augment detection (1025 俯冲轰炸).
func BuildDemoMatchIngest() MatchIngestPayload {
	return MatchIngestPayload{
		Source:          "lcu",
		GameID:          fmt.Sprintf("demo_exe_%d", time.Now().Unix()),
		QueueName:       "海克斯大乱斗 (桌面助手演示推送)",
		GameDurationSec: 1125,
		MatchOutcome:    "win",
		Players: []MatchIngestPlayer{
			{
				SummonerName: "炫神",
				ChampionID:   126,
				ChampionName: "杰斯",
				Floor:        1,
				Team10p:      "blue",
				Damage:       58420,
				DamageTaken:  24100,
				Gold:         16200,
				Kills:        16,
				Deaths:       6,
				Assists:      19,
				Healing:      1800,
				Pentakills:   0,
				Augments:     []int{1001, 1020},
			},
			{
				SummonerName: "龙神",
				ChampionID:   145,
				ChampionName: "卡莎",
				Floor:        2,
				Team10p:      "blue",
				Damage:       51300,
				DamageTaken:  21500,
				Gold:         15400,
				Kills:        14,
				Deaths:       7,
				Assists:      17,
				Healing:      1200,
				Pentakills:   1,
				Augments:     []int{1008},
			},
			{
				SummonerName: "阿伟",
				ChampionID:   99,
				ChampionName: "拉克丝",
				Floor:        3,
				Team10p:      "blue",
				Damage:       43210,
				DamageTaken:  19800,
				Gold:         14100,
				Kills:        10,
				Deaths:       7,
				Assists:      24,
				Healing:      5400,
				Pentakills:   0,
				Augments:     []int{1012},
			},
			{
				SummonerName: "老陈",
				ChampionID:   54,
				ChampionName: "墨菲特",
				Floor:        4,
				Team10p:      "blue",
				Damage:       39800,
				DamageTaken:  48900,
				Gold:         13600,
				Kills:        8,
				Deaths:       11,
				Assists:      22,
				Healing:      2600,
				Pentakills:   0,
				Augments:     []int{1025},
			},
			{
				SummonerName: "小胖",
				ChampionID:   201,
				ChampionName: "布隆",
				Floor:        5,
				Team10p:      "blue",
				Damage:       19450,
				DamageTaken:  52400,
				Gold:         12400,
				Kills:        3,
				Deaths:       10,
				Assists:      31,
				Healing:      6100,
				Pentakills:   0,
				Augments:     []int{1004},
			},
		},
		BannedAugmentsDetected: []BannedAugmentHit{
			{
				SummonerName: "老陈",
				AugmentID:    1025,
				CNName:       "俯冲轰炸",
			},
		},
	}
}
