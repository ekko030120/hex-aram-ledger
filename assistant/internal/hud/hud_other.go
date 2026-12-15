//go:build !windows

package hud

import "hex-aram-assistant/internal/cloud"

type HUDSoloRow struct {
	Rank         int    `json:"rank"`
	Name         string `json:"name"`
	ChampionName string `json:"championName,omitempty"`
	Kills        int    `json:"kills"`
	Deaths       int    `json:"deaths"`
	Assists      int    `json:"assists"`
	RawDamage    int    `json:"rawDamage"`
	ScoredDamage int64  `json:"scoredDamage"`
	IsWinner     bool   `json:"isWinner,omitempty"`
}

type HUDState struct {
	RoomCode        string                      `json:"roomCode"`
	LCUStatus       string                      `json:"lcuStatus"`
	Phase           string                      `json:"phase"`
	MatchMode       string                      `json:"matchMode,omitempty"`
	OfflineCheckout bool                        `json:"offlineCheckout,omitempty"`
	LiveCloudPaused bool                        `json:"liveCloudPaused,omitempty"`
	WinnerSummary   string                      `json:"winnerSummary,omitempty"`
	BannedAlert     string                      `json:"bannedAlert,omitempty"`
	Live            *cloud.LiveTelemetryPayload `json:"live,omitempty"`
	LastIngest      *cloud.MatchIngestPayload   `json:"lastIngest,omitempty"`
	SoloRows        []HUDSoloRow                `json:"soloRows,omitempty"`
	StatusDetail    string                      `json:"statusDetail"`
	SetupTitle      string                      `json:"setupTitle,omitempty"`  // e.g. "当前模式 2+2 · 已抽签锁定"
	SetupGroups     string                      `json:"setupGroups,omitempty"` // e.g. "A 张三/李四 | B 王五/赵六 | 场外 小七"
}

type Controller struct {
	visible bool
}

func NewController() *Controller { return &Controller{} }
func (c *Controller) Start(initiallyVisible bool) {
	c.visible = initiallyVisible
}
func (c *Controller) IsVisible() bool { return c.visible }
func (c *Controller) Show()           { c.visible = true }
func (c *Controller) Hide()           { c.visible = false }
func (c *Controller) Toggle() bool    { c.visible = !c.visible; return c.visible }
func (c *Controller) Update(HUDState) {}
func (c *Controller) Close()          {}
