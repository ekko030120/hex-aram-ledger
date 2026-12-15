package liveclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/lcu"
)

const DefaultLiveClientURL = "https://127.0.0.1:2999/liveclientdata/allgamedata"

type ActivePlayer struct {
	RiotIDGameName string         `json:"riotIdGameName"`
	RiotIDTagLine  string         `json:"riotIdTagLine"`
	RiotID         string         `json:"riotId"`
	SummonerName   string         `json:"summonerName"`
	Level          int            `json:"level"`
	CurrentGold    float64        `json:"currentGold"`
	ChampionStats  map[string]any `json:"championStats"`
}

type LiveItem struct {
	ItemID      int    `json:"itemID"`
	DisplayName string `json:"displayName"`
	Count       int    `json:"count"`
	Price       int    `json:"price"`
}

type LiveScores struct {
	Kills                       int      `json:"kills"`
	Deaths                      int      `json:"deaths"`
	Assists                     int      `json:"assists"`
	CreepScore                  int      `json:"creepScore"`
	WardScore                   float64  `json:"wardScore"`
	DamageDealtToChampions      *float64 `json:"damageDealtToChampions,omitempty"`
	TotalDamageDealtToChampions *float64 `json:"totalDamageDealtToChampions,omitempty"`
}

type LivePlayer struct {
	ChampionName   string     `json:"championName"`
	IsBot          bool       `json:"isBot"`
	IsDead         bool       `json:"isDead"`
	Items          []LiveItem `json:"items"`
	Level          int        `json:"level"`
	Position       string     `json:"position"`
	RespawnTimer   float64    `json:"respawnTimer"`
	RiotID         string     `json:"riotId"`
	RiotIDGameName string     `json:"riotIdGameName"`
	RiotIDTagLine  string     `json:"riotIdTagLine"`
	Scores         LiveScores `json:"scores"`
	SummonerName   string     `json:"summonerName"`
	Team           string     `json:"team"` // ORDER (blue) or CHAOS (red)
}

type LiveEvent struct {
	EventID    int      `json:"EventID"`
	EventName  string   `json:"EventName"`
	EventTime  float64  `json:"EventTime"`
	Recipient  string   `json:"Recipient"`
	KillerName string   `json:"KillerName"`
	VictimName string   `json:"VictimName"`
	KillStreak int      `json:"KillStreak"`
	Acer       string   `json:"Acer"`
	AcingTeam  string   `json:"AcingTeam"`
	Assisters  []string `json:"Assisters"`
}

type LiveEventsWrapper struct {
	Events []LiveEvent `json:"Events"`
}

type LiveGameData struct {
	GameMode   string  `json:"gameMode"`
	GameTime   float64 `json:"gameTime"`
	MapName    string  `json:"mapName"`
	MapNumber  int     `json:"mapNumber"`
	MapTerrain string  `json:"mapTerrain"`
}

type AllGameData struct {
	ActivePlayer ActivePlayer      `json:"activePlayer"`
	AllPlayers   []LivePlayer      `json:"allPlayers"`
	Events       LiveEventsWrapper `json:"events"`
	GameData     LiveGameData      `json:"gameData"`
}

// Client queries Riot's official read-only Live Client Data API (127.0.0.1:2999).
type Client struct {
	endpoint   string
	httpClient *http.Client
}

func NewClient(endpoint string) *Client {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = DefaultLiveClientURL
	}
	return &Client{
		endpoint: endpoint,
		httpClient: &http.Client{
			Timeout:   2 * time.Second,
			Transport: lcu.NewLoopbackTransport(), // STRICT Proxy: nil
		},
	}
}

func (c *Client) FetchAllGameData(ctx context.Context) (*AllGameData, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("liveclient HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var data AllGameData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func normalizePlayerKey(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.Index(s, "#"); idx > 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func displayPlayerName(p LivePlayer) string {
	name := strings.TrimSpace(p.RiotIDGameName)
	if name == "" {
		name = strings.TrimSpace(p.SummonerName)
	}
	if name == "" {
		name = strings.TrimSpace(p.RiotID)
	}
	// Never fall back to p.ChampionName (e.g. "卡莎") — leave empty so FloorSnapshot / roster alias resolves the player's true name.
	if name == "" {
		return ""
	}
	if p.RiotIDTagLine != "" && !strings.Contains(name, "#") {
		return name + "#" + strings.TrimSpace(p.RiotIDTagLine)
	}
	return name
}

func activePlayerDisplayName(ap ActivePlayer) string {
	if s := strings.TrimSpace(ap.RiotIDGameName); s != "" {
		return s
	}
	if s := strings.TrimSpace(ap.SummonerName); s != "" {
		return s
	}
	return strings.TrimSpace(ap.RiotID)
}

func mapDisplayName(gd LiveGameData) string {
	upperMode := strings.ToUpper(strings.TrimSpace(gd.GameMode))
	if gd.MapNumber == 12 || upperMode == "ARAM" || strings.Contains(upperMode, "KIWI") {
		if strings.Contains(upperMode, "KIWI") {
			return "嚎哭深渊 · 海克斯大乱斗"
		}
		return "嚎哭深渊 · 极地大乱斗"
	}
	if strings.TrimSpace(gd.MapName) != "" {
		return gd.MapName
	}
	return "英雄联盟对局"
}

func formatEventActor(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "未知"
	}
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "minion_"):
		return "小兵"
	case strings.HasPrefix(lower, "turret_"):
		return "防御塔"
	case strings.HasPrefix(lower, "sru_") || strings.HasPrefix(lower, "ha_"):
		return "中立单位"
	default:
		return s
	}
}

func formatMMSS(sec float64) string {
	if sec < 0 || math.IsNaN(sec) {
		sec = 0
	}
	total := int(math.Round(sec))
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

func fullRiotIDKey(riotID, gameName, tagLine string) string {
	rid := strings.TrimSpace(riotID)
	if rid != "" && strings.Contains(rid, "#") {
		return strings.ToLower(rid)
	}
	gn := strings.TrimSpace(gameName)
	tl := strings.TrimSpace(tagLine)
	if gn != "" && tl != "" {
		return strings.ToLower(gn + "#" + tl)
	}
	if gn != "" && strings.Contains(gn, "#") {
		return strings.ToLower(gn)
	}
	return ""
}

// BuildTelemetry converts official 127.0.0.1:2999 allgamedata into a cloud LiveTelemetryPayload.
// Optional itemPrices maps Riot itemID -> priceTotal (hydrated from read-only LCU items.json);
// exact hits override LiveClient's recipe-only item.Price (including 0g free items like 220013).
func BuildTelemetry(
	data *AllGameData,
	floors *lcu.FloorSnapshot,
	includeAllTeams bool,
	senderName string,
	itemPrices ...map[int]int,
) cloud.LiveTelemetryPayload {
	if data == nil {
		return cloud.LiveTelemetryPayload{Active: false, Phase: "None", Source: "liveclient"}
	}
	var priceTable map[int]int
	if len(itemPrices) > 0 {
		priceTable = itemPrices[0]
	}

	activeName := activePlayerDisplayName(data.ActivePlayer)
	activeFullID := fullRiotIDKey(data.ActivePlayer.RiotID, data.ActivePlayer.RiotIDGameName, data.ActivePlayer.RiotIDTagLine)
	if activeFullID == "" && strings.Contains(data.ActivePlayer.SummonerName, "#") {
		activeFullID = strings.ToLower(strings.TrimSpace(data.ActivePlayer.SummonerName))
	}
	activeKey := normalizePlayerKey(activeName)

	localTeam := ""
	// Pass 1: exact full Riot ID (gameName#tagLine) match so duplicate gameNames on opposite teams never collide
	if activeFullID != "" {
		for _, p := range data.AllPlayers {
			pFullID := fullRiotIDKey(p.RiotID, p.RiotIDGameName, p.RiotIDTagLine)
			if pFullID == "" && strings.Contains(p.SummonerName, "#") {
				pFullID = strings.ToLower(strings.TrimSpace(p.SummonerName))
			}
			if pFullID != "" && pFullID == activeFullID {
				localTeam = p.Team
				break
			}
		}
	}
	// Pass 2: fallback to stripped gameName / summonerName
	if localTeam == "" && activeKey != "" {
		for _, p := range data.AllPlayers {
			if normalizePlayerKey(p.RiotIDGameName) == activeKey ||
				normalizePlayerKey(p.SummonerName) == activeKey ||
				normalizePlayerKey(p.RiotID) == activeKey {
				localTeam = p.Team
				break
			}
		}
	}

	// Build per-fullID and per-normName team membership maps to disambiguate duplicate gameNames on opposite teams.
	teamsByFullID := make(map[string]map[string]bool, len(data.AllPlayers))
	teamsByNormName := make(map[string]map[string]bool, len(data.AllPlayers))
	for _, p := range data.AllPlayers {
		team := strings.ToUpper(strings.TrimSpace(p.Team))
		if team == "" {
			continue
		}
		if fid := fullRiotIDKey(p.RiotID, p.RiotIDGameName, p.RiotIDTagLine); fid != "" {
			if teamsByFullID[fid] == nil {
				teamsByFullID[fid] = make(map[string]bool)
			}
			teamsByFullID[fid][team] = true
		}
		nk := normalizePlayerKey(displayPlayerName(p))
		if nk == "" {
			nk = normalizePlayerKey(p.SummonerName)
		}
		if nk == "" {
			continue
		}
		if teamsByNormName[nk] == nil {
			teamsByNormName[nk] = make(map[string]bool)
		}
		teamsByNormName[nk][team] = true
	}
	normalizeTeamCode := func(raw string) string {
		switch strings.ToUpper(strings.TrimSpace(raw)) {
		case "ORDER", "BLUE":
			return "ORDER"
		case "CHAOS", "RED":
			return "CHAOS"
		default:
			return ""
		}
	}
	teamSideTag := func(team string) string {
		switch normalizeTeamCode(team) {
		case "ORDER":
			return "蓝方"
		case "CHAOS":
			return "红方"
		default:
			return ""
		}
	}
	uniqueTeamOf := func(raw string) string {
		if fid := fullRiotIDKey(raw, "", ""); fid != "" {
			if set := teamsByFullID[fid]; len(set) == 1 {
				for t := range set {
					return t
				}
			}
		}
		nk := normalizePlayerKey(raw)
		if nk == "" {
			return ""
		}
		set := teamsByNormName[nk]
		if len(set) != 1 {
			return ""
		}
		for t := range set {
			return t
		}
		return ""
	}
	otherTeam := func(team string) string {
		switch team {
		case "ORDER":
			return "CHAOS"
		case "CHAOS":
			return "ORDER"
		default:
			return ""
		}
	}
	resolveKillEventTeam := func(ev LiveEvent) string {
		// Tier 0: killer name itself uniquely maps to one team
		if kt := uniqueTeamOf(ev.KillerName); kt != "" {
			return kt
		}
		// Tier 1: VictimName unique team -> killer is on the opposite team
		if vt := uniqueTeamOf(ev.VictimName); vt != "" {
			if ot := otherTeam(vt); ot != "" {
				return ot
			}
		}
		// Tier 2: Assisters unique team -> killer shares team with assisters
		assistTeam := ""
		for _, a := range ev.Assisters {
			at := uniqueTeamOf(a)
			if at == "" {
				continue
			}
			if assistTeam == "" {
				assistTeam = at
			} else if assistTeam != at {
				return ""
			}
		}
		return assistTeam
	}
	resolveMultikillTeam := func(evIdx int) string {
		ev := data.Events.Events[evIdx]
		if t := resolveKillEventTeam(ev); t != "" {
			return t
		}
		// Tier 3: Scan ChampionKill events within the 30s multikill window for the same killer name
		nk := normalizePlayerKey(ev.KillerName)
		if nk == "" {
			return ""
		}
		votes := make(map[string]int, 2)
		aceTeam := ""
		for j, other := range data.Events.Events {
			if j == evIdx {
				continue
			}
			if other.EventName == "Ace" && normalizePlayerKey(other.Acer) == nk && math.Abs(other.EventTime-ev.EventTime) <= 2.0 {
				if at := normalizeTeamCode(other.AcingTeam); at != "" {
					aceTeam = at
				}
				continue
			}
			if other.EventName != "ChampionKill" {
				continue
			}
			if normalizePlayerKey(other.KillerName) != nk {
				continue
			}
			dt := ev.EventTime - other.EventTime
			if dt < -0.5 || dt > 30.0 {
				continue
			}
			if kt := resolveKillEventTeam(other); kt != "" {
				votes[kt]++
			}
		}
		if votes["ORDER"] > votes["CHAOS"] {
			return "ORDER"
		}
		if votes["CHAOS"] > votes["ORDER"] {
			return "CHAOS"
		}
		// Simultaneous Ace.AcingTeam breaks ties or resolves fully ambiguous killer==victim kills
		return aceTeam
	}

	// Scan events for pentakills (keyed by (team, normGameName)) and notable highlights
	type pentaKey struct {
		team     string
		normName string
	}
	pentasByTeamName := make(map[pentaKey]int)
	pentasByFallbackName := make(map[string]int)
	notable := make([]cloud.LiveTelemetryEvent, 0, 12)
	for idx, ev := range data.Events.Events {
		evSec := int(math.Max(0, math.Round(ev.EventTime)))
		switch ev.EventName {
		case "Multikill":
			nk := normalizePlayerKey(ev.KillerName)
			mkTeam := ""
			if ev.KillStreak >= 3 {
				mkTeam = resolveMultikillTeam(idx)
			}
			killerDisp := ev.KillerName
			if len(teamsByNormName[nk]) > 1 {
				if tag := teamSideTag(mkTeam); tag != "" {
					killerDisp = fmt.Sprintf("%s [%s]", ev.KillerName, tag)
				}
			}
			if ev.KillStreak >= 5 {
				if mkTeam != "" {
					pentasByTeamName[pentaKey{team: mkTeam, normName: nk}]++
				} else {
					pentasByFallbackName[nk]++
				}
				notable = append(notable, cloud.LiveTelemetryEvent{
					EventName:    ev.EventName,
					EventTimeSec: evSec,
					KillerName:   ev.KillerName,
					KillStreak:   ev.KillStreak,
					Summary:      fmt.Sprintf("🔥 五杀！%s (%s)", killerDisp, formatMMSS(ev.EventTime)),
				})
			} else if ev.KillStreak == 4 {
				notable = append(notable, cloud.LiveTelemetryEvent{
					EventName:    ev.EventName,
					EventTimeSec: evSec,
					KillerName:   ev.KillerName,
					KillStreak:   ev.KillStreak,
					Summary:      fmt.Sprintf("四杀！%s (%s)", killerDisp, formatMMSS(ev.EventTime)),
				})
			} else if ev.KillStreak == 3 {
				notable = append(notable, cloud.LiveTelemetryEvent{
					EventName:    ev.EventName,
					EventTimeSec: evSec,
					KillerName:   ev.KillerName,
					KillStreak:   ev.KillStreak,
					Summary:      fmt.Sprintf("三杀 · %s (%s)", killerDisp, formatMMSS(ev.EventTime)),
				})
			}
		case "FirstBlood":
			rawWho := strings.TrimSpace(ev.Recipient)
			if rawWho == "" {
				rawWho = strings.TrimSpace(ev.KillerName)
			}
			if rawWho != "" {
				who := formatEventActor(rawWho)
				notable = append(notable, cloud.LiveTelemetryEvent{
					EventName:    ev.EventName,
					EventTimeSec: evSec,
					KillerName:   who,
					VictimName:   ev.VictimName,
					Summary:      fmt.Sprintf("一血 · %s (%s)", who, formatMMSS(ev.EventTime)),
				})
			}
		case "Ace":
			acer := formatEventActor(ev.Acer)
			acerDisp := acer
			aceTag := teamSideTag(ev.AcingTeam)
			if acerDisp == "" && aceTag != "" {
				acerDisp = aceTag
			} else if aceTag != "" && len(teamsByNormName[normalizePlayerKey(ev.Acer)]) > 1 {
				acerDisp = fmt.Sprintf("%s [%s]", acer, aceTag)
			}
			notable = append(notable, cloud.LiveTelemetryEvent{
				EventName:    ev.EventName,
				EventTimeSec: evSec,
				KillerName:   acer,
				Summary:      fmt.Sprintf("团灭 (Ace) · %s (%s)", acerDisp, formatMMSS(ev.EventTime)),
			})
		case "TurretKilled":
			actor := formatEventActor(ev.KillerName)
			notable = append(notable, cloud.LiveTelemetryEvent{
				EventName:    ev.EventName,
				EventTimeSec: evSec,
				KillerName:   actor,
				Summary:      fmt.Sprintf("推掉防御塔 · %s (%s)", actor, formatMMSS(ev.EventTime)),
			})
		}
	}
	if len(notable) > 6 {
		notable = notable[len(notable)-6:]
	}

	players := make([]cloud.LiveTelemetryPlayer, 0, len(data.AllPlayers))
	damageAvailable := false

	for _, p := range data.AllPlayers {
		if !includeAllTeams && localTeam != "" && p.Team != localTeam {
			continue
		}
		itemGold := 0
		for _, item := range p.Items {
			cnt := item.Count
			if cnt <= 0 {
				cnt = 1
			}
			unitPrice := item.Price
			if priceTable != nil && item.ItemID > 0 {
				if total, ok := priceTable[item.ItemID]; ok {
					unitPrice = total // exact hit wins (including 0g free items like 220013)
				}
			}
			if unitPrice > 0 {
				itemGold += unitPrice * cnt
			}
		}

		dispName := displayPlayerName(p)
		floor := 0
		if localTeam == "" || p.Team == localTeam {
			floor = floors.ResolveFloor("", 0, dispName, 0, p.ChampionName)
			if dispName == "" && floor > 0 && floors != nil {
				for _, fe := range floors.Entries {
					if fe.Floor == floor && strings.TrimSpace(fe.SummonerName) != "" {
						dispName = strings.TrimSpace(fe.SummonerName)
						break
					}
				}
			}
		}

		side := ""
		pTeam := strings.ToUpper(strings.TrimSpace(p.Team))
		switch pTeam {
		case "ORDER":
			side = "blue"
		case "CHAOS":
			side = "red"
		}

		// Optional future-ready passthrough if Riot ever exposes live damage in scores
		var dmgPtr *int
		if p.Scores.DamageDealtToChampions != nil && *p.Scores.DamageDealtToChampions >= 0 {
			v := int(math.Round(*p.Scores.DamageDealtToChampions))
			dmgPtr = &v
			damageAvailable = true
		} else if p.Scores.TotalDamageDealtToChampions != nil && *p.Scores.TotalDamageDealtToChampions >= 0 {
			v := int(math.Round(*p.Scores.TotalDamageDealtToChampions))
			dmgPtr = &v
			damageAvailable = true
		}

		respawn := p.RespawnTimer
		if respawn < 0 || math.IsNaN(respawn) {
			respawn = 0
		}
		respawn = math.Round(respawn*10) / 10

		nk := normalizePlayerKey(dispName)
		pentas := pentasByTeamName[pentaKey{team: pTeam, normName: nk}]
		if pentas == 0 && len(teamsByNormName[nk]) <= 1 {
			pentas = pentasByFallbackName[nk]
		}

		players = append(players, cloud.LiveTelemetryPlayer{
			SummonerName:           dispName,
			ChampionName:           p.ChampionName,
			Team10p:                side,
			Floor:                  floor,
			Level:                  p.Level,
			Kills:                  p.Scores.Kills,
			Deaths:                 p.Scores.Deaths,
			Assists:                p.Scores.Assists,
			CS:                     p.Scores.CreepScore,
			ItemGold:               itemGold,
			IsDead:                 p.IsDead,
			RespawnTimerSec:        respawn,
			Pentakills:             pentas,
			DamageDealtToChampions: dmgPtr,
		})
	}

	// Keep 1F-5F order if captured from ChampSelect
	if len(players) >= 2 && len(players) <= 5 {
		allHaveFloors := true
		for _, pl := range players {
			if pl.Floor <= 0 {
				allHaveFloors = false
				break
			}
		}
		if allHaveFloors {
			sort.SliceStable(players, func(i, j int) bool {
				return players[i].Floor < players[j].Floor
			})
		}
	}

	gameTimeSec := int(math.Max(0, math.Round(data.GameData.GameTime)))
	mode := strings.TrimSpace(data.GameData.GameMode)
	if mode == "" {
		mode = "ARAM"
	}

	return cloud.LiveTelemetryPayload{
		Active:           len(players) > 0,
		Phase:            "InProgress",
		Source:           "liveclient",
		GameMode:         mode,
		MapName:          mapDisplayName(data.GameData),
		GameTimeSec:      gameTimeSec,
		IsDemo:           false,
		DamageAvailable:  damageAvailable,
		ActivePlayerName: activeName,
		SenderName:       senderName,
		UpdatedAt:        time.Now().UTC().Format(time.RFC3339),
		Players:          players,
		RecentEvents:     notable,
	}
}
