package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

const maxFloorHistoryGames = 100

type floorHistoryEntry struct {
	GameID    string           `json:"gameId"`
	SavedAtMs int64            `json:"savedAtMs"`
	Entries   []lcu.FloorEntry `json:"entries"`
}

type floorHistoryFile struct {
	Version int                          `json:"version"`
	Games   map[string]floorHistoryEntry `json:"games"`
}

func floorHistoryPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "floor_history.json")
}

func (e *Engine) loadFloorHistory() {
	path := floorHistoryPath(e.dataDir)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var fh floorHistoryFile
	if json.Unmarshal(raw, &fh) != nil || len(fh.Games) == 0 {
		return
	}
	e.mu.Lock()
	if e.floorHistory == nil {
		e.floorHistory = make(map[string]floorHistoryEntry, len(fh.Games))
	}
	for gid, entry := range fh.Games {
		cleanGID := strings.TrimSpace(gid)
		if cleanGID == "" || cleanGID == "0" || len(entry.Entries) < 2 {
			continue
		}
		entry.GameID = cleanGID
		e.floorHistory[cleanGID] = entry
	}
	e.mu.Unlock()
}

func sameFloorEntries(a, b []lcu.FloorEntry) bool {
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

// recordGameFloors remembers the captured 1F-5F ChampSelect / session floors for a specific gameId
// (in memory and atomically persisted to floor_history.json) so importing or re-importing that match
// later recovers its exact 1F-5F floor seating without ever cross-contaminating other games.
func (e *Engine) recordGameFloors(gameID string, snap *lcu.FloorSnapshot) {
	gid := strings.TrimSpace(gameID)
	if gid == "" || gid == "0" || snap == nil || len(snap.Entries) < 2 {
		return
	}
	entries := append([]lcu.FloorEntry(nil), snap.Entries...)
	nowMs := time.Now().UnixMilli()

	e.mu.Lock()
	if e.floorHistory == nil {
		e.floorHistory = make(map[string]floorHistoryEntry, 16)
	}
	if prev, ok := e.floorHistory[gid]; ok && sameFloorEntries(prev.Entries, entries) {
		e.mu.Unlock()
		return
	}
	e.floorHistory[gid] = floorHistoryEntry{
		GameID:    gid,
		SavedAtMs: nowMs,
		Entries:   entries,
	}
	if len(e.floorHistory) > maxFloorHistoryGames {
		all := make([]floorHistoryEntry, 0, len(e.floorHistory))
		for _, v := range e.floorHistory {
			all = append(all, v)
		}
		sort.Slice(all, func(i, j int) bool {
			return all[i].SavedAtMs > all[j].SavedAtMs
		})
		trimmed := make(map[string]floorHistoryEntry, maxFloorHistoryGames)
		for _, v := range all[:maxFloorHistoryGames] {
			trimmed[v.GameID] = v
		}
		e.floorHistory = trimmed
	}
	snapshot := make(map[string]floorHistoryEntry, len(e.floorHistory))
	for k, v := range e.floorHistory {
		snapshot[k] = v
	}
	path := floorHistoryPath(e.dataDir)
	e.mu.Unlock()

	if path == "" {
		return
	}
	if raw, err := json.MarshalIndent(floorHistoryFile{Version: 1, Games: snapshot}, "", "  "); err == nil {
		_ = damage.AtomicWriteFile(path, raw, 0o600)
	}
}

// floorsForGame returns the exact FloorSnapshot belonging to gameID.
// When allowUnboundLive is false (historical imports), another game's live e.floors is NEVER returned,
// preventing stale-floor cross-contamination when importing previous matches.
func (e *Engine) floorsForGame(gameID string, allowUnboundLive bool) *lcu.FloorSnapshot {
	gid := strings.TrimSpace(gameID)
	if gid == "0" {
		gid = ""
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if gid != "" {
		if e.floors != nil && e.floorsGameID == gid {
			return e.floors
		}
		if rec, ok := e.floorHistory[gid]; ok && len(rec.Entries) >= 2 {
			return lcu.RebuildFloorSnapshot(rec.Entries)
		}
		if allowUnboundLive && e.floors != nil && e.floorsGameID == "" {
			return e.floors
		}
		return nil
	}
	if allowUnboundLive {
		return e.floors
	}
	return nil
}
