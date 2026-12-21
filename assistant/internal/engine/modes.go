package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/liveclient"
)

// Only 极地大乱斗 and 海克斯大乱斗 count. These helpers keep every other mode
// (Summoner's Rift incl. custom 5v5, Arena, URF, bots, ARAM 1v1, TFT ...) out of
// settlement, the web room, the HUD and the roster.

// skipNonCountedGame marks a finished game that does not count as handled, so nothing
// retries or settles it, and tells the host why (once per game).
func (e *Engine) skipNonCountedGame(gameID string, v lcu.GameVerdict) {
	e.mu.Lock()
	first := !e.capturedGameIDs[gameID]
	e.capturedGameIDs[gameID] = true
	e.postGameSettled = true
	e.mu.Unlock()
	if first {
		e.addLog("info", fmt.Sprintf("刚结束的这局是%s，不是大乱斗：不计入结算，也不推送到网页", v.Label))
	}
}

// liveGameVerdict judges the running game from the in-game live data (127.0.0.1:2999).
func liveGameVerdict(data *liveclient.AllGameData) lcu.GameVerdict {
	v := lcu.ClassifyGameMode(data.GameData.GameMode, data.GameData.MapNumber)
	if v.Counted {
		for _, p := range data.AllPlayers {
			if p.IsBot {
				return lcu.GameVerdict{Known: true, Label: "极地大乱斗人机"}
			}
		}
	}
	return v
}

// noteSkippedLiveGame drops the live data of a game that does not count.
// It reports true the first time for that game.
func (e *Engine) noteSkippedLiveGame(label string) bool {
	e.mu.Lock()
	first := e.liveSkipLabel != label
	e.liveSkipLabel = label
	e.liveTelemetry = nil
	e.mu.Unlock()
	if first {
		e.syncHUD()
	}
	return first
}

// clearSkippedLiveGame forgets the skipped game once the live data endpoint closes.
func (e *Engine) clearSkippedLiveGame() {
	e.mu.Lock()
	had := e.liveSkipLabel != ""
	e.liveSkipLabel = ""
	e.mu.Unlock()
	if had {
		e.syncHUD()
	}
}

// lobbyCounts reports whether a lobby is for ARAM / Hextech ARAM. For other lobbies
// (Summoner's Rift, Arena, TFT, ARAM bots, ARAM 1v1 ...) the roster and mode are left alone and the host is told once.
func (e *Engine) lobbyCounts(snap *lcu.LobbySnapshot) bool {
	v := lcu.ClassifyGame(map[string]any{
		"queueId":  snap.QueueID,
		"gameMode": snap.GameMode,
		"mapId":    snap.MapID,
	})
	label := ""
	if v.Known && !v.Counted {
		label = v.Label
	}
	e.mu.Lock()
	changed := e.lobbySkipLabel != label
	e.lobbySkipLabel = label
	if label == "" && v.Known && v.Counted && e.sessionSkipLabel != "" {
		// Entering a confirmed ARAM / Hextech ARAM lobby clears any stale non-ARAM session notice.
		e.sessionSkipLabel = ""
		e.sessionModeKnown = false
		changed = true
	}
	e.mu.Unlock()
	if changed {
		if label != "" {
			e.addLog("info", fmt.Sprintf("当前大厅是%s，不是大乱斗：名单暂不跟随，切到大乱斗后自动同步", label))
		} else {
			e.syncHUD()
		}
	}
	return label == ""
}

// sessionGameVerdict classifies the queue of a gameflow session (/lol-gameflow/v1/session),
// which the client fills in from the lobby on, through champ select and the game itself.
func sessionGameVerdict(sess map[string]any) lcu.GameVerdict {
	gd, _ := sess["gameData"].(map[string]any)
	q, _ := gd["queue"].(map[string]any)
	mp, _ := sess["map"].(map[string]any)
	mode, _ := q["gameMode"].(string)
	if strings.TrimSpace(mode) == "" {
		mode, _ = mp["gameMode"].(string)
	}
	mapID := lcu.SafeInt64(q["mapId"])
	if mapID <= 0 {
		mapID = lcu.SafeInt64(mp["id"])
	}
	game := map[string]any{"queueId": q["id"], "gameMode": mode, "mapId": mapID, "queueType": q["type"]}
	if custom, _ := gd["isCustomGame"].(bool); custom {
		game["gameType"] = "CUSTOM_GAME"
	}
	return lcu.ClassifyGame(game)
}

// noteSessionMode remembers whether the client's current game session counts.
func (e *Engine) noteSessionMode(sess map[string]any) {
	v := sessionGameVerdict(sess)
	label := ""
	if v.Known && !v.Counted {
		label = v.Label
	}
	gd, _ := sess["gameData"].(map[string]any)
	gid := lcu.AsIDString(gd["gameId"])
	if gid == "0" {
		gid = ""
	}
	e.mu.Lock()
	changed := e.sessionSkipLabel != label
	e.sessionSkipLabel = label
	e.sessionModeKnown = true
	e.sessionModeGID = gid
	e.mu.Unlock()
	if changed {
		e.syncHUD()
	}
}

// champSelectSkipped reports whether this champ select is for a queue that does not count.
// If the session of this game has not been seen yet (assistant started mid champ select),
// it is read once from the client first.
func (e *Engine) champSelectSkipped(ctx context.Context, client *lcu.Client, session map[string]any) bool {
	csGID := lcu.AsIDString(session["gameId"])
	if csGID == "0" {
		csGID = ""
	}
	e.mu.Lock()
	stale := !e.sessionModeKnown || (csGID != "" && e.sessionModeGID != csGID)
	tryKey := "cs:" + csGID
	if stale && e.sessionFetchTried == tryKey {
		stale = false // read once for this champ select already; never block the event loop again
	}
	if stale {
		e.sessionFetchTried = tryKey
	}
	e.mu.Unlock()
	if stale && client != nil {
		qCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		var sess map[string]any
		if err := client.GetJSON(qCtx, "/lol-gameflow/v1/session", &sess); err == nil && sess != nil {
			e.captureGameIDFromSession(sess)
		}
		cancel()
	}
	e.mu.Lock()
	label := e.sessionSkipLabel
	if label != "" {
		e.floors = nil
		e.floorsGameID = ""
	}
	e.mu.Unlock()
	return label != ""
}

// liveSkipLabelFor names the running game when it does not count: from the live data itself
// (mode, bots) or, for queues the live data cannot tell apart (ARAM 1v1), from the client's session.
func (e *Engine) liveSkipLabelFor(data *liveclient.AllGameData) string {
	if v := liveGameVerdict(data); v.Known && !v.Counted {
		return v.Label
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if inGamePhase(e.phase) {
		return e.sessionSkipLabel
	}
	return ""
}

func inGamePhase(phase string) bool {
	switch phase {
	case "ChampSelect", "GameStart", "InProgress", "Reconnect", "WaitingForStats", "PreEndOfGame", "EndOfGame":
		return true
	}
	return false
}

// gameSkipLabelLocked names the current game when it does not count ("" otherwise).
func (e *Engine) gameSkipLabelLocked() string {
	if e.liveSkipLabel != "" {
		return e.liveSkipLabel
	}
	if inGamePhase(e.phase) {
		return e.sessionSkipLabel
	}
	return ""
}

// modeNoticeLocked is the one-line notice for the assistant window (empty when there is nothing to say).
func (e *Engine) modeNoticeLocked() string {
	if label := e.gameSkipLabelLocked(); label != "" {
		return fmt.Sprintf("这局是%s，不是大乱斗：不计入结算，也不推送到网页", label)
	}
	if e.phase == "Lobby" {
		label := e.lobbySkipLabel
		if label == "" {
			label = e.sessionSkipLabel
		}
		if label != "" {
			return fmt.Sprintf("当前大厅是%s，不是大乱斗：名单暂不跟随，切到大乱斗后自动同步", label)
		}
	}
	return ""
}
