//go:build !windows

package hud

import "hex-aram-assistant/internal/cloud"

type HUDState struct {
	RoomCode      string                      `json:"roomCode"`
	LCUStatus     string                      `json:"lcuStatus"`
	Phase         string                      `json:"phase"`
	MatchMode     string                      `json:"matchMode,omitempty"`
	WinnerSummary string                      `json:"winnerSummary,omitempty"`
	BannedAlert   string                      `json:"bannedAlert,omitempty"`
	Live          *cloud.LiveTelemetryPayload `json:"live,omitempty"`
	LastIngest    *cloud.MatchIngestPayload   `json:"lastIngest,omitempty"`
	StatusDetail  string                      `json:"statusDetail"`
}

type Controller struct {
	visible bool
}

func NewController() *Controller { return &Controller{} }
func (c *Controller) Start(initiallyVisible bool) {
	c.visible = initiallyVisible
}
func (c *Controller) IsVisible() bool       { return c.visible }
func (c *Controller) Show()                 { c.visible = true }
func (c *Controller) Hide()                 { c.visible = false }
func (c *Controller) Toggle() bool          { c.visible = !c.visible; return c.visible }
func (c *Controller) Update(HUDState)       {}
func (c *Controller) Close()                {}
