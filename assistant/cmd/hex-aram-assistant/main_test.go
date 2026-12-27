package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/engine"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/ui"
)

func TestLocalSecurityGuardBlocksCrossOriginCSRFAndBadHost(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	handler := withLocalSecurityGuard(inner, 24680)

	// 1. Same-origin POST from 127.0.0.1:24680 allowed
	req1 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/bind", strings.NewReader(`{}`))
	req1.Host = "127.0.0.1:24680"
	req1.Header.Set("Origin", "http://127.0.0.1:24680")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 for same-origin POST, got %d", rec1.Code)
	}

	// 2. Native Go handoff POST without Origin allowed
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/connect-uri", strings.NewReader(`{}`))
	req2.Host = "127.0.0.1:24680"
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for headerless native loopback POST, got %d", rec2.Code)
	}

	// 3. Cross-origin CSRF POST from malicious website blocked with 403
	req3 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/elevate", strings.NewReader(`{}`))
	req3.Host = "127.0.0.1:24680"
	req3.Header.Set("Origin", "https://evil.example")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin CSRF POST, got %d", rec3.Code)
	}

	// 4. DNS rebinding Host header blocked with 403
	req4 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:24680/api/status", nil)
	req4.Host = "evil.rebind.example:24680"
	rec4 := httptest.NewRecorder()
	handler.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for DNS-rebinding Host, got %d", rec4.Code)
	}
}

func TestDamageHTTPWorkflowAndAssetProxyEndpoints(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := buildHandler(ctx, eng, 24680, cancel)

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Load 5p demo
	rec := doReq(http.MethodPost, "/api/damage/demo", `{"preset":"5p","openVote":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/demo failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap damage.StateSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Players) != 5 || snap.ActiveVote == nil || snap.ActiveRound == nil {
		t.Fatalf("unexpected demo state: players=%d vote=%v round=%v", len(snap.Players), snap.ActiveVote != nil, snap.ActiveRound != nil)
	}

	// 2. Cast final YES vote to approve active demo vote
	var pendingVoter string
	for _, v := range snap.ActiveVote.Voters {
		if v.Choice == damage.ChoicePending {
			pendingVoter = v.PlayerID
			break
		}
	}
	recVote := doReq(http.MethodPost, "/api/damage/vote/cast", `{"voterId":"`+pendingVoter+`","approve":true}`)
	if recVote.Code != http.StatusOK {
		t.Fatalf("vote cast failed: %d %s", recVote.Code, recVote.Body.String())
	}
	var afterVote damage.StateSnapshot
	_ = json.Unmarshal(recVote.Body.Bytes(), &afterVote)
	if afterVote.ActiveVote == nil || afterVote.ActiveVote.Status != damage.VoteApproved {
		t.Fatalf("expected approved vote, got %+v", afterVote.ActiveVote)
	}

	// 3. Favicon served cleanly; offline backdrop returns 204; bad icon ID returns 400
	if r := doReq(http.MethodGet, "/favicon.png", ""); r.Code != http.StatusOK || r.Body.Len() == 0 {
		t.Fatalf("expected embedded favicon.png 200, got %d len=%d", r.Code, r.Body.Len())
	}
	if r := doReq(http.MethodGet, "/api/lcu-asset/backdrop", ""); r.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for offline backdrop, got %d", r.Code)
	}
	if r := doReq(http.MethodGet, "/api/lcu-asset/profile-icon/abc", ""); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-numeric profile icon id, got %d", r.Code)
	}
	if r := doReq(http.MethodGet, "/api/ping", ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"app":"HexAramAssistant"`) {
		t.Fatalf("expected ping with app identity, got %d %s", r.Code, r.Body.String())
	}
}

func TestComputeAdaptiveWindowSizeAcrossDisplays(t *testing.T) {
	// 1920x1080 @ 100% -> default 1120x740
	if w, h := computeAdaptiveWindowSize(1920, 1040, 96); w != 1120 || h != 740 {
		t.Fatalf("1080p@100%% got %dx%d, want 1120x740", w, h)
	}
	// 1366x768 @ 100% (work area ~1366x728) -> height clamped below taskbar
	if w, h := computeAdaptiveWindowSize(1366, 728, 96); w != 1120 || h != 688 {
		t.Fatalf("1366x768@100%% got %dx%d, want 1120x688", w, h)
	}
	// 1920x1080 @ 150% (work area ~1920x1020 physical = 1280x680 logical) -> fits comfortably
	if w, h := computeAdaptiveWindowSize(1920, 1020, 144); w != 1120 || h != 640 {
		t.Fatalf("1080p@150%% got %dx%d, want 1120x640", w, h)
	}
	// 1366x768 @ 125% (work area ~1366x718 physical = 1092x574 logical) -> both W and H adapt
	if w, h := computeAdaptiveWindowSize(1366, 718, 120); w != 1056 || h != 534 {
		t.Fatalf("1366x768@125%% got %dx%d, want 1056x534", w, h)
	}
	// 1280x720 @ 150% (work area ~1280x660 physical = 853x440 logical) -> stays inside work area height
	if w, h := computeAdaptiveWindowSize(1280, 660, 144); w != 817 || h != 424 {
		t.Fatalf("1280x720@150%% got %dx%d, want 817x424", w, h)
	}
	// Tiny virtual/RDP screen stays within work area while respecting safe minimum floor
	if w, h := computeAdaptiveWindowSize(600, 400, 96); w != 584 || h != 384 {
		t.Fatalf("tiny display got %dx%d, want 584x384", w, h)
	}
}

func TestIsMatchingAssistantPingRequiresStrictIdentity(t *testing.T) {
	if !isMatchingAssistantPing(http.StatusOK, true, "HexAramAssistant", "2.0.0") {
		t.Fatal("expected valid HexAramAssistant ping to match")
	}
	if isMatchingAssistantPing(http.StatusOK, true, "", "1.0.0") {
		t.Fatal("unrelated local service without app field must NOT match handoff")
	}
	if isMatchingAssistantPing(http.StatusOK, true, "OtherApp", "2.0.0") {
		t.Fatal("other app identity must NOT match handoff")
	}
}

func TestDamagePlayerAndSideHookHTTPAPIs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	h := buildHandler(ctx, eng, 24680, cancel)

	post := func(path, body string) (*httptest.ResponseRecorder, damage.StateSnapshot) {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Origin", "http://127.0.0.1:24680")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var snap damage.StateSnapshot
		_ = json.Unmarshal(rec.Body.Bytes(), &snap)
		return rec, snap
	}

	// 1. Rename slot_1 -> 主播测试
	rec, snap := post("/api/damage/player/rename", `{"playerId":"slot_1","name":"主播测试"}`)
	if rec.Code != http.StatusOK || snap.Players[0].Name != "主播测试" {
		t.Fatalf("rename failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Switch to 2+2 mode -> A(2), B(2), OUT(1)
	rec, snap = post("/api/damage/mode", `{"mode":"2+2"}`)
	if rec.Code != http.StatusOK || snap.Mode != damage.Mode22 || len(snap.Groups) != 3 || !snap.Groups[2].OutsideMain {
		t.Fatalf("2+2 mode failed: code=%d snap=%+v", rec.Code, snap.Groups)
	}

	// 3. Add side hook between slot_5 (OUT) and slot_1 (A) with ratio 1 : 1.5
	rec, snap = post("/api/damage/hook/add", `{"playerAId":"slot_5","playerBId":"slot_1","ratioA":100,"ratioB":150,"usePersonalFactor":false,"note":"外场单挑"}`)
	if rec.Code != http.StatusOK || len(snap.Hooks) != 1 || snap.Hooks[0].RatioB != 150 {
		t.Fatalf("hook add failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	hookID := snap.Hooks[0].ID

	// 4. Settle manual round and verify 2+2 + hook result
	rec, snap = post("/api/damage/settle", `{"players":[{"playerId":"slot_1","rawDamage":40000},{"playerId":"slot_2","rawDamage":35000},{"playerId":"slot_3","rawDamage":36000},{"playerId":"slot_4","rawDamage":37000},{"playerId":"slot_5","rawDamage":62000}]}`)
	if rec.Code != http.StatusOK || snap.ActiveRound == nil || len(snap.ActiveRound.HookResults) != 1 || snap.ActiveRound.HookResults[0].WinnerID != "slot_5" {
		t.Fatalf("settle with hook failed: code=%d activeRound=%+v", rec.Code, snap.ActiveRound)
	}

	// 5. Update & delete hook
	rec, snap = post("/api/damage/hook/update", fmt.Sprintf(`{"hookId":%q,"ratioA":100,"ratioB":200}`, hookID))
	if rec.Code != http.StatusOK || snap.Hooks[0].RatioB != 200 {
		t.Fatalf("hook update failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec, snap = post("/api/damage/hook/delete", fmt.Sprintf(`{"hookId":%q}`, hookID))
	if rec.Code != http.StatusOK || len(snap.Hooks) != 0 {
		t.Fatalf("hook delete failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Switch to solo, settle 5p, then exclude slot_5 with recomputeRoundId
	_, _ = post("/api/damage/mode", `{"mode":"solo"}`)
	rec, snap = post("/api/damage/settle", `{"players":[{"playerId":"slot_1","rawDamage":50000},{"playerId":"slot_2","rawDamage":45000},{"playerId":"slot_3","rawDamage":42000},{"playerId":"slot_4","rawDamage":41000},{"playerId":"slot_5","rawDamage":95000}]}`)
	if rec.Code != http.StatusOK || len(snap.ActiveRound.SoloRanking) != 5 {
		t.Fatalf("solo settle failed: code=%d", rec.Code)
	}
	roundID := snap.ActiveRound.ID
	rec, snap = post("/api/damage/player/exclude", fmt.Sprintf(`{"playerId":"slot_5","excluded":true,"recomputeRoundId":%q}`, roundID))
	if rec.Code != http.StatusOK || len(snap.ActiveRound.SoloRanking) != 4 || snap.ActiveRound.SoloRanking[0].Player.Name != "主播测试" {
		t.Fatalf("exclude+recompute failed: code=%d solo=%+v", rec.Code, snap.ActiveRound.SoloRanking)
	}

	// 7. Add and remove a custom player
	rec, snap = post("/api/damage/player/add", `{"name":"临时观众"}`)
	if rec.Code != http.StatusOK || len(snap.Players) != 6 {
		t.Fatalf("add player failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	addedID := snap.Players[5].ID
	rec, snap = post("/api/damage/player/remove", fmt.Sprintf(`{"playerId":%q}`, addedID))
	if rec.Code != http.StatusOK || len(snap.Players) != 5 {
		t.Fatalf("remove player failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

// A click in one window must reach every other open window (and the standalone HUD) at once.
func TestEventsStreamPushesEveryClickToAllWindows(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := httptest.NewUnstartedServer(nil)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	srv.Config.Handler = buildHandler(ctx, eng, port, cancel)
	srv.Start()
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("unexpected content type %q", ct)
	}
	reader := bufio.NewReader(resp.Body)
	type change struct {
		Rev      uint64 `json:"rev"`
		Instance string `json:"instance"`
	}
	nextChange := func() change {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("stream ended: %v", err)
			}
			if strings.HasPrefix(line, "data: ") {
				var c change
				if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data: "))), &c); err != nil {
					t.Fatalf("bad event %q: %v", line, err)
				}
				return c
			}
		}
		t.Fatal("no change event received")
		return change{}
	}

	first := nextChange()
	if first.Instance == "" {
		t.Fatal("first event must carry the engine instance")
	}

	post, err := http.Post(srv.URL+"/api/damage/mode", "application/json", strings.NewReader(`{"mode":"2+2"}`))
	if err != nil {
		t.Fatal(err)
	}
	var snap damage.StateSnapshot
	_ = json.NewDecoder(post.Body).Decode(&snap)
	post.Body.Close()
	if snap.Mode != damage.Mode22 || snap.Rev <= first.Rev {
		t.Fatalf("mode click response mode=%s rev=%d (before %d)", snap.Mode, snap.Rev, first.Rev)
	}

	for {
		c := nextChange()
		if c.Rev >= snap.Rev {
			if c.Instance != first.Instance {
				t.Fatalf("instance changed mid-run: %q vs %q", c.Instance, first.Instance)
			}
			break
		}
	}
}

func TestRoundRecomputeAndSingleRoundPackageHookHTTPAPI(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := buildHandler(ctx, eng, 24680, cancel)

	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Add a single-round package hook ("单局挂包") via HTTP API
	rec := post("/api/damage/hook/add", `{"playerAId":"slot_1","playerBId":"slot_2","ratioA":100,"ratioB":150,"singleRound":true,"note":"本局挂包"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("hook/add singleRound failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap damage.StateSnapshot
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.Hooks) != 1 || !snap.Hooks[0].SingleRound {
		t.Fatalf("expected SingleRound=true hook, got %+v", snap.Hooks)
	}

	// 2. Manual settle under mode=2+2+1 -> recompute into mode=solo via HTTP API
	rec = post("/api/damage/settle", `{"mode":"2+2+1","players":[{"playerId":"slot_1","rawDamage":50000},{"playerId":"slot_2","rawDamage":30000},{"playerId":"slot_3","rawDamage":20000},{"playerId":"slot_4","rawDamage":15000},{"playerId":"slot_5","rawDamage":35000}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("settle failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = post("/api/damage/round/recompute", `{"mode":"solo","syncLiveMode":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("round/recompute failed: %d %s", rec.Code, rec.Body.String())
	}
	snap = damage.StateSnapshot{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if snap.Mode != damage.ModeSolo || snap.ActiveRound == nil || snap.ActiveRound.Mode != damage.ModeSolo || snap.ActiveRound.SoloRanking[0].Player.PlayerID != "slot_1" {
		t.Fatalf("recompute into solo failed: mode=%s round=%+v", snap.Mode, snap.ActiveRound)
	}
}

func TestUpdateHTTPAPIsAndCSRFProtection(t *testing.T) {
	fakeSHA := strings.Repeat("a", 64)
	var releaseSrv *httptest.Server
	releaseSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/release" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"desktop": map[string]any{
					"available":   true,
					"version":     "9.9.9",
					"size":        102400,
					"sha256":      fakeSHA,
					"highlights":  "测试新版本",
					"notes":       []string{"测试自动更新条目"},
					"downloadUrl": releaseSrv.URL + "/downloads/HexAramAssistant.exe",
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer releaseSrv.Close()

	eng := engine.New(engine.Options{
		ConfigDir:         t.TempDir(),
		UpdateServerURL:   releaseSrv.URL,
		DisableAutoUpdate: true,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := buildHandler(ctx, eng, 24680, cancel)

	// 1. Cross-origin CSRF POST to /api/update/apply MUST be blocked with 403
	csrfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/update/apply", strings.NewReader(`{}`))
	csrfReq.Host = "127.0.0.1:24680"
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfRec := httptest.NewRecorder()
	handler.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin /api/update/apply, got %d", csrfRec.Code)
	}

	// 2. Same-origin POST /api/update/check discovers v9.9.9 cleanly
	chkReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/update/check", strings.NewReader(`{}`))
	chkReq.Host = "127.0.0.1:24680"
	chkReq.Header.Set("Origin", "http://127.0.0.1:24680")
	chkRec := httptest.NewRecorder()
	handler.ServeHTTP(chkRec, chkReq)
	if chkRec.Code != http.StatusOK {
		t.Fatalf("POST /api/update/check failed: %d %s", chkRec.Code, chkRec.Body.String())
	}
	var uSnap struct {
		UpdateAvailable bool   `json:"updateAvailable"`
		LatestVersion   string `json:"latestVersion"`
		Phase           string `json:"phase"`
	}
	if err := json.Unmarshal(chkRec.Body.Bytes(), &uSnap); err != nil {
		t.Fatal(err)
	}
	if !uSnap.UpdateAvailable || uSnap.LatestVersion != "9.9.9" || uSnap.Phase != "available" {
		t.Fatalf("unexpected update check response: %+v", uSnap)
	}

	// 3. POST /api/update/prefs updates autoCheck/autoInstall/skippedVersion and persists in /api/status
	prefReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/update/prefs", strings.NewReader(`{"autoCheck":false,"autoInstall":true,"skippedVersion":"9.9.9"}`))
	prefReq.Host = "127.0.0.1:24680"
	prefReq.Header.Set("Origin", "http://127.0.0.1:24680")
	prefRec := httptest.NewRecorder()
	handler.ServeHTTP(prefRec, prefReq)
	if prefRec.Code != http.StatusOK {
		t.Fatalf("POST /api/update/prefs failed: %d %s", prefRec.Code, prefRec.Body.String())
	}
	stReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:24680/api/status", nil)
	stReq.Host = "127.0.0.1:24680"
	stRec := httptest.NewRecorder()
	handler.ServeHTTP(stRec, stReq)
	if !strings.Contains(stRec.Body.String(), `"skippedVersion":"9.9.9"`) || !strings.Contains(stRec.Body.String(), `"autoInstall":true`) {
		t.Fatalf("expected updated prefs reflected in /api/status, got: %s", stRec.Body.String())
	}
}

func TestAppendQueryParamAndActiveUISubscriberTracking(t *testing.T) {
	if got := appendQueryParam("http://127.0.0.1:24680/", "update", "1"); got != "http://127.0.0.1:24680/?update=1" {
		t.Fatalf("unexpected url without query: %q", got)
	}
	if got := appendQueryParam("http://127.0.0.1:24680/?theme=light", "update", "1"); !strings.Contains(got, "theme=light") || !strings.Contains(got, "update=1") {
		t.Fatalf("unexpected url with existing query: %q", got)
	}

	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	if eng.HasActiveUI() {
		t.Fatal("expected HasActiveUI false before any /api/events subscriber")
	}
	_, unsub := eng.SubscribeUI()
	if !eng.HasActiveUI() {
		t.Fatal("expected HasActiveUI true while subscriber is connected")
	}
	unsub()
	if eng.HasActiveUI() {
		t.Fatal("expected HasActiveUI false after subscriber disconnects")
	}
}

func TestTab1RoundOpsOvernightAndCrewGuardHTTPAPIs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	eng := engine.New(engine.Options{ConfigDir: dir})
	h := buildHandler(ctx, eng, 24680, cancel)

	post := func(path, body string, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. CSRF check on new endpoints
	if rec := post("/api/prefs/solo-guard", `{"autoRecordSolo":true}`, "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-origin on /api/prefs/solo-guard, got %d", rec.Code)
	}
	if rec := post("/api/damage/round/delete", `{"roundId":"r1"}`, "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-origin on /api/damage/round/delete, got %d", rec.Code)
	}

	// 2. Toggle solo-guard preference
	rec := post("/api/prefs/solo-guard", `{"autoRecordSolo":true}`, "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"autoRecordSolo":true`) {
		t.Fatalf("solo-guard toggle failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = post("/api/prefs/solo-guard", `{"autoRecordSolo":false}`, "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"autoRecordSolo":false`) {
		t.Fatalf("solo-guard revert failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Seed a round, add in-place Tab 1 hook, delete hook, exclude & restore player, then delete round
	rec = post("/api/damage/settle", `{"mode":"solo","players":[{"playerId":"slot_1","rawDamage":50000},{"playerId":"slot_2","rawDamage":42000},{"playerId":"slot_3","rawDamage":30000},{"playerId":"slot_4","rawDamage":25000},{"playerId":"slot_5","rawDamage":88000}]}`, "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK {
		t.Fatalf("settle failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap damage.StateSnapshot
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	roundID := snap.ActiveRound.ID

	// Add in-place round hook
	rec = post("/api/damage/round/hook/add", fmt.Sprintf(`{"roundId":%q,"playerAId":"slot_1","playerBId":"slot_2","ratioA":100,"ratioB":150,"usePersonalFactor":false,"singleRound":true,"note":"补挂单挑"}`, roundID), "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK {
		t.Fatalf("round/hook/add failed: %d %s", rec.Code, rec.Body.String())
	}
	snap = damage.StateSnapshot{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.ActiveRound.HookResults) != 1 || snap.ActiveRound.HookResults[0].WinnerID != "slot_2" {
		t.Fatalf("unexpected in-place hook result: %+v", snap.ActiveRound.HookResults)
	}
	rHookID := snap.ActiveRound.HookResults[0].HookID

	// Delete in-place round hook
	rec = post("/api/damage/round/hook/delete", fmt.Sprintf(`{"roundId":%q,"hookId":%q}`, roundID, rHookID), "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK {
		t.Fatalf("round/hook/delete failed: %d %s", rec.Code, rec.Body.String())
	}
	snap = damage.StateSnapshot{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.ActiveRound.HookResults) != 0 {
		t.Fatalf("expected hook deleted, got %+v", snap.ActiveRound.HookResults)
	}

	// Exclude slot_5 from round -> verify ExcludedPlayers -> restore via /api/damage/round/restore-player
	rec = post("/api/damage/player/exclude", fmt.Sprintf(`{"playerId":"slot_5","excluded":true,"recomputeRoundId":%q}`, roundID), "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK {
		t.Fatalf("exclude failed: %d %s", rec.Code, rec.Body.String())
	}
	snap = damage.StateSnapshot{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.ActiveRound.ExcludedPlayers) != 1 || snap.ActiveRound.ExcludedPlayers[0].RawDamage != 88000 {
		t.Fatalf("expected slot_5 in ExcludedPlayers with 88000 dmg, got %+v", snap.ActiveRound.ExcludedPlayers)
	}
	rec = post("/api/damage/round/restore-player", fmt.Sprintf(`{"roundId":%q,"playerId":"slot_5"}`, roundID), "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore-player failed: %d %s", rec.Code, rec.Body.String())
	}
	snap = damage.StateSnapshot{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.ActiveRound.ExcludedPlayers) != 0 || len(snap.ActiveRound.SoloRanking) != 5 || snap.ActiveRound.SoloRanking[0].Player.RawDamage != 88000 {
		t.Fatalf("expected slot_5 restored to round, got excluded=%d solo=%+v", len(snap.ActiveRound.ExcludedPlayers), snap.ActiveRound.SoloRanking)
	}

	// Overnight continue & crew confirm error handling & dismiss solo notice
	if rec := post("/api/damage/overnight/continue", `{}`, "http://127.0.0.1:24680"); rec.Code != http.StatusOK {
		t.Fatalf("overnight/continue failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/api/crew/confirm", `{"gameId":"G1","action":"bad"}`, "http://127.0.0.1:24680"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid crew confirm action, got %d", rec.Code)
	}
	if rec := post("/api/crew/confirm", `{"gameId":"G1","action":"accept"}`, "http://127.0.0.1:24680"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when no pending confirm exists, got %d", rec.Code)
	}
	if rec := post("/api/crew/dismiss-solo-notice", `{}`, "http://127.0.0.1:24680"); rec.Code != http.StatusOK {
		t.Fatalf("dismiss-solo-notice failed: %d %s", rec.Code, rec.Body.String())
	}

	// Delete the round cleanly
	rec = post("/api/damage/round/delete", fmt.Sprintf(`{"roundId":%q}`, roundID), "http://127.0.0.1:24680")
	if rec.Code != http.StatusOK {
		t.Fatalf("round/delete failed: %d %s", rec.Code, rec.Body.String())
	}
	snap = damage.StateSnapshot{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.History) != 0 || snap.ActiveRound != nil {
		t.Fatalf("expected history cleared after deleting sole round, got hist=%d", len(snap.History))
	}
}

func TestV250_HTTPExitOfflineCheckoutAndRoundHookLedger(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := buildHandler(ctx, eng, 24680, cancel)

	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Origin", "http://127.0.0.1:24680")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Settle 2 rounds and verify /api/damage/select-round switches activeRound cleanly
	if rec := post("/api/damage/mode", `{"mode":"solo"}`); rec.Code != http.StatusOK {
		t.Fatalf("set solo failed: %d", rec.Code)
	}
	if rec := post("/api/damage/ledger-rule", `{"unit":"分","mainStake":100,"hookStake":300,"allPairsHook":false}`); rec.Code != http.StatusOK {
		t.Fatalf("ledger-rule failed: %d", rec.Code)
	}
	r1Rec := post("/api/damage/settle", `{"mode":"solo","players":[{"playerId":"slot_1","rawDamage":50000},{"playerId":"slot_2","rawDamage":30000},{"playerId":"slot_3","rawDamage":20000}]}`)
	if r1Rec.Code != http.StatusOK {
		t.Fatalf("settle r1 failed: %d %s", r1Rec.Code, r1Rec.Body.String())
	}
	var snap1 damage.StateSnapshot
	_ = json.Unmarshal(r1Rec.Body.Bytes(), &snap1)
	r1ID := snap1.ActiveRound.ID

	r2Rec := post("/api/damage/settle", `{"mode":"solo","players":[{"playerId":"slot_1","rawDamage":20000},{"playerId":"slot_2","rawDamage":45000},{"playerId":"slot_3","rawDamage":35000}]}`)
	if r2Rec.Code != http.StatusOK {
		t.Fatalf("settle r2 failed: %d %s", r2Rec.Code, r2Rec.Body.String())
	}
	var snap2 damage.StateSnapshot
	_ = json.Unmarshal(r2Rec.Body.Bytes(), &snap2)
	r2ID := snap2.ActiveRound.ID

	// Add round hook on r2 via HTTP API -> NightLedger updates immediately
	addHookRec := post("/api/damage/round/hook/add", fmt.Sprintf(`{"roundId":%q,"playerAId":"slot_2","playerBId":"slot_3","ratioA":100,"ratioB":100,"singleRound":true}`, r2ID))
	if addHookRec.Code != http.StatusOK {
		t.Fatalf("round/hook/add failed: %d %s", addHookRec.Code, addHookRec.Body.String())
	}
	var snapHook damage.StateSnapshot
	_ = json.Unmarshal(addHookRec.Body.Bytes(), &snapHook)
	if len(snapHook.ActiveRound.HookResults) != 1 {
		t.Fatalf("expected 1 hook result, got %d", len(snapHook.ActiveRound.HookResults))
	}
	hasHookLine := false
	for _, ln := range snapHook.ActiveRound.Ledger {
		if ln.Kind == "hook" && ln.Amount == 300 {
			hasHookLine = true
		}
	}
	if !hasHookLine {
		t.Fatalf("expected hook ledger entry amount=300 via HTTP API, got %+v", snapHook.ActiveRound.Ledger)
	}

	// Switch back to r1 via /api/damage/select-round
	selRec := post("/api/damage/select-round", fmt.Sprintf(`{"roundId":%q}`, r1ID))
	if selRec.Code != http.StatusOK {
		t.Fatalf("select-round failed: %d %s", selRec.Code, selRec.Body.String())
	}
	var snapSel damage.StateSnapshot
	_ = json.Unmarshal(selRec.Body.Bytes(), &snapSel)
	if snapSel.ActiveRound == nil || snapSel.ActiveRound.ID != r1ID {
		t.Fatalf("expected activeRound=%s after select-round, got %+v", r1ID, snapSel.ActiveRound)
	}

	// 2. Exit offline checkout endpoint returns 200 cleanly when not in offline checkout
	exitRec := post("/api/account/exit-offline-checkout", `{}`)
	if exitRec.Code != http.StatusOK {
		t.Fatalf("exit-offline-checkout failed: %d %s", exitRec.Code, exitRec.Body.String())
	}
}

func TestV250_OfflineCheckoutReadOnlyGuardsAllMutatingEndpoints(t *testing.T) {
	cfgDir := t.TempDir()
	// The read-only offline view only exists with 「每个登录账号各用各的算分板」 switched on.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"separateAccountLedgers":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed 2 unarchived rounds for puuid-ro-test inside its isolated account directory
	accSess := filepath.Join(cfgDir, "accounts", "puuid-ro-test", "damage_session.json")
	seedEng := damage.NewEngineWithOptions(damage.EngineOptions{
		AccountID:       "puuid-ro-test",
		StoragePath:     accSess,
		RemarksPath:     filepath.Join(cfgDir, "remarks.json"),
		LCUEmptyDefault: true,
	})
	_ = seedEng.SetMode(damage.ModeSolo)
	r1, err := seedEng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "RO_G1", QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-ro-test", SummonerName: "结账测试号", Damage: 50000},
			{PUUID: "puuid-mate", SummonerName: "车友甲", Damage: 35000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := seedEng.ApplyMatchIngest(cloud.MatchIngestPayload{
		Source: "lcu", GameID: "RO_G2", QueueName: "海克斯大乱斗",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "puuid-ro-test", SummonerName: "结账测试号", Damage: 32000},
			{PUUID: "puuid-mate", SummonerName: "车友甲", Damage: 46000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var lcuUp int32 = 1
	lcuSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"puuid-ro-test","summonerId":99,"gameName":"结账测试号","tagLine":"1234"}`))
		case "/lol-gameflow/v1/gameflow-phase":
			_, _ = w.Write([]byte(`"None"`))
		case "/lol-game-data/assets/v1/champion-summary.json":
			_, _ = w.Write([]byte(`[]`))
		case "/lol-game-data/assets/v1/items.json":
			_, _ = w.Write([]byte(`[]`))
		case "/lol-match-history/v1/products/lol/current-summoner/matches":
			_, _ = w.Write([]byte(`{"games":{"games":[]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lcuSrv.Close()

	lcuPort := lcuSrv.Listener.Addr().(*net.TCPAddr).Port
	lockfilePath := filepath.Join(cfgDir, "lockfile")
	if err := os.WriteFile(lockfilePath, []byte(fmt.Sprintf("LeagueClient:12345:%d:testpass:https", lcuPort)), 0o600); err != nil {
		t.Fatal(err)
	}

	eng := engine.New(engine.Options{
		ConfigDir:         cfgDir,
		DisableAutoUpdate: true,
		DiscoverOpts: lcu.DiscoverOptions{
			ExplicitLockfile: lockfilePath,
			FindProcess: func() lcu.ProcessInfo {
				if atomic.LoadInt32(&lcuUp) == 1 {
					return lcu.ProcessInfo{Found: true, PID: 12345, Name: "LeagueClientUx.exe"}
				}
				return lcu.ProcessInfo{}
			},
			ProbeFn: func(creds *lcu.Credentials) bool {
				return atomic.LoadInt32(&lcuUp) == 1
			},
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go eng.Run(ctx)

	// Wait for LCU connection & Account A hydration
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := eng.Snapshot()
		if snap.Account.Mode == engine.AccountModeAccount && snap.Account.AccountID == "puuid-ro-test" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if snap := eng.Snapshot(); snap.Account.Mode != engine.AccountModeAccount {
		t.Fatalf("expected AccountModeAccount after mock LCU connect, got %+v", snap.Account)
	}

	// Simulate LOL exit -> close TLS server & mark process gone -> must transition cleanly into offline_checkout!
	atomic.StoreInt32(&lcuUp, 0)
	_ = os.Remove(lockfilePath)
	lcuSrv.Close()

	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if eng.IsOfflineCheckoutReadOnly() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !eng.IsOfflineCheckoutReadOnly() {
		t.Fatalf("expected offline_checkout after LOL exit with 2 unarchived rounds, got %+v", eng.Snapshot().Account)
	}

	handler := buildHandler(ctx, eng, 24680, cancel)
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Origin", "http://127.0.0.1:24680")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Every mutating endpoint MUST return 409 Conflict during read-only offline_checkout!
	blockedEndpoints := []struct {
		path string
		body string
	}{
		{"/api/damage/mode", `{"mode":"2+2"}`},
		{"/api/damage/shuffle", `{}`},
		{"/api/damage/lock", `{}`},
		{"/api/damage/group/assign", `{"playerId":"puuid-ro-test","groupId":"B"}`},
		{"/api/damage/round/assign-group", fmt.Sprintf(`{"roundId":%q,"playerId":"puuid-ro-test","groupId":"B"}`, r2.ID)},
		{"/api/damage/round/swap", fmt.Sprintf(`{"roundId":%q,"playerA":"puuid-ro-test","playerB":"puuid-mate"}`, r2.ID)},
		{"/api/damage/round/reset-floors", fmt.Sprintf(`{"roundId":%q}`, r2.ID)},
		{"/api/damage/round/confirm-groups", fmt.Sprintf(`{"roundId":%q}`, r2.ID)},
		{"/api/damage/overnight/continue", `{}`},
		{"/api/damage/table-switch/continue", `{}`},
		{"/api/damage/ledger-rule", `{"unit":"鸡","mainStake":100,"hookStake":100}`},
		{"/api/damage/remark", `{"puuid":"puuid-mate","gameName":"车友甲","remark":"铁子"}`},
		{"/api/damage/round/hook/add", fmt.Sprintf(`{"roundId":%q,"playerAId":"puuid-ro-test","playerBId":"puuid-mate","ratioA":100,"ratioB":100}`, r2.ID)},
		{"/api/damage/round/delete", fmt.Sprintf(`{"roundId":%q}`, r2.ID)},
		{"/api/damage/archive/delete", `{"date":"2026-12-15"}`},
		{"/api/damage/demo", `{"preset":"5p"}`},
		{"/api/bind", `{"roomInput":"ROOM99"}`},
		{"/api/cloud/create-room", `{}`},
		{"/api/demo", `{}`},
		{"/api/import-table", `{"gameIds":["123"]}`},
		{"/api/pull-latest", `{"gameId":"123"}`},
		{"/api/repush-last", `{}`},
		{"/api/crew/confirm", `{"gameId":"123","action":"accept"}`},
	}
	for _, tc := range blockedEndpoints {
		rec := post(tc.path, tc.body)
		if rec.Code != http.StatusConflict {
			t.Errorf("expected 409 Conflict for %s in offline_checkout, got %d (%s)", tc.path, rec.Code, rec.Body.String())
		}
	}

	// Read-only round switching (/api/damage/select-round) MUST remain 200 OK during offline_checkout!
	selRec := post("/api/damage/select-round", fmt.Sprintf(`{"roundId":%q}`, r1.ID))
	if selRec.Code != http.StatusOK {
		t.Fatalf("expected /api/damage/select-round allowed in offline_checkout, got %d %s", selRec.Code, selRec.Body.String())
	}
	var selSnap damage.StateSnapshot
	_ = json.Unmarshal(selRec.Body.Bytes(), &selSnap)
	if selSnap.ActiveRound == nil || selSnap.ActiveRound.ID != r1.ID || !selSnap.ReadOnly {
		t.Fatalf("unexpected select-round snapshot in offline_checkout: active=%+v ro=%v", selSnap.ActiveRound, selSnap.ReadOnly)
	}

	// Archive-and-exit via /api/damage/reset-tonight MUST succeed (200 OK), archive Account A, and switch to _manual!
	archRec := post("/api/damage/reset-tonight", `{}`)
	if archRec.Code != http.StatusOK {
		t.Fatalf("expected /api/damage/reset-tonight archive-and-exit 200 OK, got %d %s", archRec.Code, archRec.Body.String())
	}
	if eng.IsOfflineCheckoutReadOnly() || eng.Snapshot().Account.Mode != engine.AccountModeManual {
		t.Fatalf("expected manual workspace after offline checkout archive, got %+v", eng.Snapshot().Account)
	}
}

func TestV254_OpenExternalURLRejectsUnsafeSchemesAndCreateRoomEndpoint(t *testing.T) {
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/rooms" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"roomCode":"EXE254","hostToken":"ht","hasPin":false,"room":{"name":"自动开房"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer cloudSrv.Close()

	cfgDir := t.TempDir()
	eng := engine.New(engine.Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := buildHandler(ctx, eng, 24681, cancel)
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24681"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24681"
		req.Header.Set("Origin", "http://127.0.0.1:24681")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for _, bad := range []string{`javascript:alert(1)`, `file:///C:/Windows/win.ini`, `cmd.exe`, ``} {
		rec := post("/api/open-url", fmt.Sprintf(`{"url":%q}`, bad))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for unsafe url %q, got %d", bad, rec.Code)
		}
	}

	rec := post("/api/cloud/create-room", fmt.Sprintf(`{"serverUrl":%q}`, cloudSrv.URL))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/cloud/create-room, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["roomCode"] != "EXE254" || !strings.Contains(fmt.Sprint(resp["viewUrl"]), "join=EXE254&mode=view") {
		t.Fatalf("unexpected create-room response: %+v", resp)
	}
}

func TestV256_ManualTeamSelectionAndRoundTeamHTTPAPI(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := buildHandler(ctx, eng, 24682, cancel)

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:24682"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24682"
		req.Header.Set("Origin", "http://127.0.0.1:24682")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Seed 5p demo (includes an active settled round)
	rec := doReq(http.MethodPost, "/api/damage/demo", `{"preset":"5p","openVote":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("demo init failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap damage.StateSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Players) != 5 || snap.ActiveRound == nil {
		t.Fatalf("expected 5 demo players and active round, got players=%d round=%v", len(snap.Players), snap.ActiveRound != nil)
	}
	p0 := snap.Players[0].ID
	p4 := snap.Players[4].ID
	roundID := snap.ActiveRound.ID

	// 1. GET on new POST-only endpoints must return 405
	for _, ep := range []string{
		"/api/damage/lock",
		"/api/damage/group/assign",
		"/api/damage/round/assign-group",
		"/api/damage/round/swap",
		"/api/damage/round/reset-floors",
		"/api/damage/round/confirm-groups",
	} {
		if r := doReq(http.MethodGet, ep, ""); r.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected 405 for GET %s, got %d", ep, r.Code)
		}
	}

	// Malformed JSON on reset-floors / confirm-groups must return 400
	if r := doReq(http.MethodPost, "/api/damage/round/reset-floors", `{bad`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed reset-floors body, got %d", r.Code)
	}
	if r := doReq(http.MethodPost, "/api/damage/round/confirm-groups", `{bad`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed confirm-groups body, got %d", r.Code)
	}

	// 2. POST /api/damage/lock locks Tab 0
	recLock := doReq(http.MethodPost, "/api/damage/lock", `{}`)
	if recLock.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/lock failed: %d %s", recLock.Code, recLock.Body.String())
	}
	var lockedSnap damage.StateSnapshot
	_ = json.Unmarshal(recLock.Body.Bytes(), &lockedSnap)
	if !lockedSnap.GroupsLocked {
		t.Fatalf("expected GroupsLocked=true after /api/damage/lock")
	}

	// 3. POST /api/damage/group/assign moves p0 into B (smart swap) and keeps locked
	recAssign := doReq(http.MethodPost, "/api/damage/group/assign", fmt.Sprintf(`{"playerId":%q,"groupId":"B"}`, p0))
	if recAssign.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/group/assign failed: %d %s", recAssign.Code, recAssign.Body.String())
	}
	var assignedSnap damage.StateSnapshot
	_ = json.Unmarshal(recAssign.Body.Bytes(), &assignedSnap)
	if !assignedSnap.GroupsLocked {
		t.Fatalf("expected GroupsLocked=true after /api/damage/group/assign")
	}
	foundB := false
	for _, g := range assignedSnap.Groups {
		if g.ID == "B" && len(g.PlayerIDs) == 1 && g.PlayerIDs[0] == p0 {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("expected %s assigned to B solo, got %+v", p0, assignedSnap.Groups)
	}

	// 4. POST /api/damage/swap with lock:true works EVEN while already locked
	recSwap := doReq(http.MethodPost, "/api/damage/swap", fmt.Sprintf(`{"playerA":%q,"playerB":%q,"lock":true}`, p0, p4))
	if recSwap.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/swap (lock=true) failed: %d %s", recSwap.Code, recSwap.Body.String())
	}

	// 5. POST /api/damage/round/assign-group edits Tab 1 settled round directly
	recRA := doReq(http.MethodPost, "/api/damage/round/assign-group", fmt.Sprintf(`{"roundId":%q,"playerId":%q,"groupId":"B"}`, roundID, p4))
	if recRA.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/round/assign-group failed: %d %s", recRA.Code, recRA.Body.String())
	}
	var roundSnap damage.StateSnapshot
	_ = json.Unmarshal(recRA.Body.Bytes(), &roundSnap)
	if roundSnap.ActiveRound == nil || !roundSnap.ActiveRound.GroupsCustomized {
		t.Fatalf("expected ActiveRound.GroupsCustomized=true after /api/damage/round/assign-group")
	}

	// 6. POST /api/damage/round/swap swaps two settled players
	recRS := doReq(http.MethodPost, "/api/damage/round/swap", fmt.Sprintf(`{"roundId":%q,"playerA":%q,"playerB":%q}`, roundID, p0, p4))
	if recRS.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/round/swap failed: %d %s", recRS.Code, recRS.Body.String())
	}

	// 7. POST /api/damage/round/reset-floors succeeds on the floored 5p demo round and restores 3F dp5 to B
	recReset := doReq(http.MethodPost, "/api/damage/round/reset-floors", fmt.Sprintf(`{"roundId":%q}`, roundID))
	if recReset.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/damage/round/reset-floors on floored demo round, got %d %s", recReset.Code, recReset.Body.String())
	}
	var resetSnap damage.StateSnapshot
	_ = json.Unmarshal(recReset.Body.Bytes(), &resetSnap)
	if resetSnap.ActiveRound == nil || resetSnap.ActiveRound.GroupsCustomized || !resetSnap.ActiveRound.FloorsKnown {
		t.Fatalf("expected FloorsKnown=true GroupsCustomized=false after reset-floors, got %+v", resetSnap.ActiveRound)
	}

	// 8. On a real floorless imported round: reset-floors returns 400 cleanly, confirm-groups returns 200 and sets GroupsCustomized=true
	eng.Damage().ExitDemo()
	floorless, err := eng.Damage().ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID:       "api-floorless-confirm",
		QueueName:    "极地大乱斗",
		MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "af1", SummonerName: "甲", Damage: 15000},
			{PUUID: "af2", SummonerName: "乙", Damage: 16000},
			{PUUID: "af3", SummonerName: "丙", Damage: 24000},
			{PUUID: "af4", SummonerName: "丁", Damage: 14000},
			{PUUID: "af5", SummonerName: "戊", Damage: 13000},
		},
	}, damage.IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}
	if recBadReset := doReq(http.MethodPost, "/api/damage/round/reset-floors", fmt.Sprintf(`{"roundId":%q}`, floorless.ID)); recBadReset.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for /api/damage/round/reset-floors on floorless round, got %d %s", recBadReset.Code, recBadReset.Body.String())
	}
	recConfirm := doReq(http.MethodPost, "/api/damage/round/confirm-groups", fmt.Sprintf(`{"roundId":%q}`, floorless.ID))
	if recConfirm.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/damage/round/confirm-groups, got %d %s", recConfirm.Code, recConfirm.Body.String())
	}
	var confirmSnap damage.StateSnapshot
	_ = json.Unmarshal(recConfirm.Body.Bytes(), &confirmSnap)
	if confirmSnap.ActiveRound == nil || !confirmSnap.ActiveRound.GroupsCustomized {
		t.Fatalf("expected GroupsCustomized=true after /api/damage/round/confirm-groups, got %+v", confirmSnap.ActiveRound)
	}
}

// HIGH-2 & LOW-2 regression: Switching a round's mode on Tab 1 MUST NOT overwrite Tab 0's mode or wipe
// Tab 0's locked manual 212 teams, and index.html MUST NOT interpolate esc() inside inline JS onclick strings.
func TestV257_RecomputeModePreservesTab0LockedTeamsAndUISafety(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := buildHandler(ctx, eng, 24680, cancel)

	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Origin", "http://127.0.0.1:24680")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if err := eng.Damage().SetManualRoster([]string{"甲", "乙", "丙", "丁", "戊"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	s0 := eng.Damage().Snapshot()
	// Host locks custom 212 teams on Tab 0: pick slot_5 as B (x2)
	if err := eng.Damage().AssignPlayerToGroup(s0.Players[4].ID, "B"); err != nil {
		t.Fatal(err)
	}
	// Settle a historical round in Mode221
	rHist, err := eng.Damage().ApplyMatchIngestWithOptions(cloud.MatchIngestPayload{
		GameID: "HIST-HIGH2", QueueName: "海克斯大乱斗", MatchOutcome: "win",
		Players: []cloud.MatchIngestPlayer{
			{PUUID: "h1", SummonerName: "甲", Damage: 25000},
			{PUUID: "h2", SummonerName: "乙", Damage: 22000},
			{PUUID: "h3", SummonerName: "丙", Damage: 20000},
			{PUUID: "h4", SummonerName: "丁", Damage: 18000},
			{PUUID: "h5", SummonerName: "戊", Damage: 30000},
		},
	}, damage.IngestOptions{Historical: true, KeepLiveRoster: true})
	if err != nil {
		t.Fatal(err)
	}

	// Switch the round to solo on Tab 1 (omitting syncLiveMode AND explicitly passing syncLiveMode:false)
	rec := post("/api/damage/round/recompute", fmt.Sprintf(`{"roundId":%q,"mode":"solo","syncLiveMode":false}`, rHist.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("round/recompute failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap damage.StateSnapshot
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if snap.ActiveRound == nil || snap.ActiveRound.Mode != damage.ModeSolo {
		t.Fatalf("expected activeRound recomputed to solo, got %+v", snap.ActiveRound)
	}
	if snap.Mode != damage.Mode221 || !snap.GroupsLocked {
		t.Fatalf("Tab 1 recompute wiped Tab 0 mode/lock! mode=%s locked=%v", snap.Mode, snap.GroupsLocked)
	}
	// Verify Tab 0's locked B=[slot_5] stayed intact
	foundB := false
	for _, g := range snap.Groups {
		if g.ID == "B" && len(g.PlayerIDs) == 1 && g.PlayerIDs[0] == s0.Players[4].ID {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("Tab 1 recompute wiped Tab 0 locked B=[%s], got groups=%+v", s0.Players[4].ID, snap.Groups)
	}

	// Also verify default (omitted syncLiveMode) does NOT mutate Tab 0
	recDefault := post("/api/damage/round/recompute", fmt.Sprintf(`{"roundId":%q,"mode":"2+2"}`, rHist.ID))
	if recDefault.Code != http.StatusOK {
		t.Fatalf("round/recompute default failed: %d %s", recDefault.Code, recDefault.Body.String())
	}
	if cur := eng.Damage().Snapshot(); cur.Mode != damage.Mode221 || !cur.GroupsLocked {
		t.Fatalf("default omitted syncLiveMode mutated Tab 0! mode=%s locked=%v", cur.Mode, cur.GroupsLocked)
	}

	// Static UI checks: LOW-2 (no inline onclick esc() interpolation) & HIGH-2 (syncLiveMode: false)
	rawHTML, err := ui.Files.ReadFile("index.html")
	if err != nil {
		t.Fatalf("failed reading embedded index.html: %v", err)
	}
	html := string(rawHTML)
	if strings.Contains(html, `onclick="openHookFormForPlayer('`) {
		t.Fatalf("index.html still contains unsafe inline onclick interpolation for openHookFormForPlayer")
	}
	if strings.Contains(html, `syncLiveMode: activeLiveCount >= 2`) {
		t.Fatalf("index.html still sends syncLiveMode: activeLiveCount >= 2 in recomputeActiveRound")
	}
	if strings.Contains(html, `recomputeActiveRound(r.id, state.damage?.mode || r.mode, true)`) {
		t.Fatalf("index.html reapplyHooksToActiveRound / saveHookForm still overwrites round mode with Tab 0 mode")
	}
	if !strings.Contains(html, `有效对阵分组不足 2 组`) {
		t.Fatalf("index.html missing degenerate 1-team no-winner hero guard")
	}
}

func TestV258_BUG1_RelaunchArgsAndRuntimeMetaAndUIHardening(t *testing.T) {
	// 1. Persisted binding (via BindRoom with PIN) MUST NOT emit --room on relaunch (neither elevate nor updater),
	//    AND MUST preserve --data-dir, --headless, --update-url, --no-auto-update!
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/rooms/SAVED1" {
			_, _ = w.Write([]byte(`{"roomCode":"SAVED1","hasPin":true,"room":{"name":"带口令测试桌"}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/rooms/SAVED1/verify-pin" && r.Header.Get("X-Room-Pin") == "7788" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	customDir := t.TempDir()
	eng := engine.New(engine.Options{ConfigDir: customDir, DisableAutoUpdate: true})
	if err := eng.BindRoom(context.Background(), srv.URL, "SAVED1", "7788", nil); err != nil {
		t.Fatal(err)
	}
	cfg := relaunchOptions{
		Headless:     true,
		DataDir:      customDir,
		UpdateURL:    "https://update.example.com",
		NoAutoUpdate: true,
	}
	for _, isUpdater := range []bool{false, true} {
		args := buildRelaunchArgs(eng, 24680, cfg, true, isUpdater)
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "--room") {
			t.Fatalf("isUpdater=%v: persisted binding must NOT pass --room (would wipe PIN / cross-contaminate), got %v", isUpdater, args)
		}
		for _, want := range []string{"--relaunch", "--port 24680", "--headless", "--data-dir " + customDir, "--update-url https://update.example.com", "--no-auto-update"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("isUpdater=%v: expected %q in relaunch args, got %v", isUpdater, want, args)
			}
		}
	}

	// 2. Unpersisted forced handoff (hexaram:// / CLI --room --pin) MUST forward BOTH --room AND --pin!
	engForced := engine.New(engine.Options{
		ConfigDir:         t.TempDir(),
		InitialServer:     srv.URL,
		InitialRoom:       "HAND01",
		InitialPin:        "9900",
		DisableAutoUpdate: true,
	})
	forcedArgs := buildRelaunchArgs(engForced, 24681, cfg, true, false)
	forcedJoined := strings.Join(forcedArgs, " ")
	if !strings.Contains(forcedJoined, "--room HAND01") || !strings.Contains(forcedJoined, "--pin 9900") {
		t.Fatalf("forced handoff must preserve both --room and --pin, got %v", forcedArgs)
	}

	// 3. runtimeMetaPath MUST respect --data-dir instead of hardcoding DefaultDataDir
	metaP := runtimeMetaPath(customDir)
	if metaP != filepath.Join(customDir, "runtime.json") {
		t.Fatalf("expected runtimeMetaPath inside customDir, got %q", metaP)
	}

	// 4. Static UI hardening checks: UPG-LOW-6, BUG-6, NEW-7 (appliedSysSeq + hud.html)
	rawIndex, err := ui.Files.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	indexHTML := string(rawIndex)
	if strings.Contains(indexHTML, `onkeydown="onRenameInputKey(event, '`) {
		t.Fatal("UPG-LOW-6 regression: index.html still interpolates player id inside inline onkeydown handler")
	}
	if !strings.Contains(indexHTML, `data-action="rename-input"`) {
		t.Fatal("UPG-LOW-6: index.html missing delegated data-action=\"rename-input\"")
	}
	if !strings.Contains(indexHTML, `+ (r.outsidePlayers || []).length`) {
		t.Fatal("BUG-6: totalSettledPlayers must include outsidePlayers.length")
	}
	if !strings.Contains(indexHTML, `remarkBtnHtml(op)`) || !strings.Contains(indexHTML, `outKickBtnHtml`) {
		t.Fatal("BUG-6: outsidePlayers pills must include remark and exclude-round-player controls")
	}
	if !strings.Contains(indexHTML, `function applyDirectSysSnapshot(nextSys)`) {
		t.Fatal("NEW-7: index.html missing applyDirectSysSnapshot helper")
	}

	rawHUD, err := ui.Files.ReadFile("hud.html")
	if err != nil {
		t.Fatal(err)
	}
	hudHTML := string(rawHUD)
	if !strings.Contains(hudHTML, `名玩家可在主面板查看`) {
		t.Fatal("NEW-7: hud.html missing >5 player truncation hint for 10p live list")
	}
	if !strings.Contains(hudHTML, `isLobbyPrep && setupHtml`) {
		t.Fatal("NEW-7: hud.html must prioritize live lobby setup over stale previous round when back in lobby")
	}
}

func TestV259_UnreadPostBodyCloseDoesNotResetConnection(t *testing.T) {
	eng := engine.New(engine.Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Spin up a real TCP loopback HTTP server so Winsock / net.Conn behavior is exercised for real
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: buildHandler(ctx, eng, port, cancel)}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	// Use DisableKeepAlives: true (forces Connection: close) and send a non-empty JSON body to
	// endpoints that ignore r.Body (/api/demo and /api/quit). Without body draining in
	// withLocalSecurityGuard, Windows Winsock sends TCP RST (WinError 10054) and drops the 200 OK.
	client := &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			Proxy:             nil,
		},
		Timeout: 3 * time.Second,
	}

	// 1. /api/crew/dismiss-solo-notice ignores r.Body and returns 200 OK
	reqDismiss, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/crew/dismiss-solo-notice", port), strings.NewReader(`{"ignored":"payload"}`))
	if err != nil {
		t.Fatal(err)
	}
	reqDismiss.Header.Set("Content-Type", "application/json")
	respDismiss, err := client.Do(reqDismiss)
	if err != nil {
		t.Fatalf("POST /api/crew/dismiss-solo-notice with Connection: close failed (possible TCP RST): %v", err)
	}
	var dismissBody map[string]any
	decodeErr := json.NewDecoder(respDismiss.Body).Decode(&dismissBody)
	_ = respDismiss.Body.Close()
	if respDismiss.StatusCode != http.StatusOK || decodeErr != nil {
		t.Fatalf("expected 200 JSON from /api/crew/dismiss-solo-notice, got status=%d err=%v body=%v", respDismiss.StatusCode, decodeErr, dismissBody)
	}

	// 2. /api/demo ignores r.Body and returns 400 JSON cleanly when unbound (still zero TCP RST!)
	reqDemo, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/demo", port), strings.NewReader(`{"ignored":"payload"}`))
	if err != nil {
		t.Fatal(err)
	}
	reqDemo.Header.Set("Content-Type", "application/json")
	respDemo, err := client.Do(reqDemo)
	if err != nil {
		t.Fatalf("POST /api/demo with Connection: close failed (possible TCP RST): %v", err)
	}
	var demoBody map[string]any
	demoDecodeErr := json.NewDecoder(respDemo.Body).Decode(&demoBody)
	_ = respDemo.Body.Close()
	if respDemo.StatusCode != http.StatusBadRequest || demoDecodeErr != nil || demoBody["error"] == "" {
		t.Fatalf("expected 400 error JSON from unbound /api/demo, got status=%d err=%v body=%v", respDemo.StatusCode, demoDecodeErr, demoBody)
	}

	reqQuit, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/quit", port), strings.NewReader(`{"source":"test"}`))
	if err != nil {
		t.Fatal(err)
	}
	reqQuit.Header.Set("Content-Type", "application/json")
	respQuit, err := client.Do(reqQuit)
	if err != nil {
		t.Fatalf("POST /api/quit with Connection: close failed (possible TCP RST): %v", err)
	}
	var quitBody map[string]any
	quitDecodeErr := json.NewDecoder(respQuit.Body).Decode(&quitBody)
	_ = respQuit.Body.Close()
	if respQuit.StatusCode != http.StatusOK || quitDecodeErr != nil || quitBody["ok"] != true {
		t.Fatalf("expected 200 ok JSON from /api/quit, got status=%d err=%v body=%v", respQuit.StatusCode, quitDecodeErr, quitBody)
	}
}

func TestV259_FailedManualSettleDoesNotMutateLiveModeAndAppProfileDirIsolated(t *testing.T) {
	customDir := t.TempDir()
	eng := engine.New(engine.Options{ConfigDir: customDir, DisableAutoUpdate: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := eng.Damage().SetMode(damage.Mode221); err != nil {
		t.Fatal(err)
	}
	h := buildHandler(ctx, eng, 24680, cancel)

	doPost := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Failing /api/damage/settle (zero damage) MUST NOT mutate live mode from 2+2+1 to solo
	recFail := doPost("/api/damage/settle", `{"mode":"solo","players":[]}`)
	if recFail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty manual settle, got %d %s", recFail.Code, recFail.Body.String())
	}
	if gotMode := eng.Damage().Mode(); gotMode != damage.Mode221 {
		t.Fatalf("failed /api/damage/settle mutated live mode! want %q, got %q", damage.Mode221, gotMode)
	}

	// 2. Invalid mode in /api/damage/settle MUST fail cleanly without mutating live mode
	recBadMode := doPost("/api/damage/settle", `{"mode":"invalid_mode","players":[{"playerId":"slot_1","rawDamage":30000}]}`)
	if recBadMode.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mode, got %d", recBadMode.Code)
	}
	if gotMode := eng.Damage().Mode(); gotMode != damage.Mode221 {
		t.Fatalf("invalid mode mutated live mode! want %q, got %q", damage.Mode221, gotMode)
	}

	// 2b. Bogus prospective custom10 slot IDs/names (e.g. slot_999 / 99号玩家) MUST NOT bypass validation,
	// mutate mode/players, or settle a 0-damage round!
	for _, bogusBody := range []string{
		`{"mode":"custom10","players":[{"playerId":"slot_999","rawDamage":50000}]}`,
		`{"mode":"custom10","players":[{"name":"99号玩家","rawDamage":50000}]}`,
	} {
		recBogus := doPost("/api/damage/settle", bogusBody)
		if recBogus.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bogus custom10 settle %s, got %d %s", bogusBody, recBogus.Code, recBogus.Body.String())
		}
		curSnap := eng.Damage().Snapshot()
		if curSnap.Mode != damage.Mode221 || len(curSnap.Players) != 5 || len(curSnap.History) != 0 {
			t.Fatalf("bogus custom10 settle mutated state! mode=%q players=%d history=%d", curSnap.Mode, len(curSnap.Players), len(curSnap.History))
		}
	}

	// 2c. Valid prospective slot_7 atomic expansion to custom10 succeeds on a fresh engine
	eng10 := engine.New(engine.Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	defer eng10.Close()
	h10 := buildHandler(ctx, eng10, 24680, cancel)
	req10 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/damage/settle", strings.NewReader(`{"mode":"custom10","players":[{"playerId":"slot_7","rawDamage":50000}]}`))
	req10.Host = "127.0.0.1:24680"
	req10.Header.Set("Content-Type", "application/json")
	rec10 := httptest.NewRecorder()
	h10.ServeHTTP(rec10, req10)
	if rec10.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid prospective slot_7 custom10 settle, got %d %s", rec10.Code, rec10.Body.String())
	}
	var snap10 damage.StateSnapshot
	if err := json.Unmarshal(rec10.Body.Bytes(), &snap10); err != nil {
		t.Fatal(err)
	}
	if snap10.Mode != damage.ModeCustom10 || len(snap10.Players) != 10 || snap10.ActiveRound == nil {
		t.Fatalf("expected atomic custom10 expansion + round settled, got mode=%q players=%d round=%v", snap10.Mode, len(snap10.Players), snap10.ActiveRound)
	}
	foundSlot7 := false
	for _, grp := range snap10.ActiveRound.Groups {
		for _, sp := range grp.Players {
			if sp.PlayerID == "slot_7" && sp.RawDamage == 50000 {
				foundSlot7 = true
			}
		}
	}
	if !foundSlot7 || snap10.ActiveRound.TotalRawDamage != 50000 {
		t.Fatalf("expected slot_7 to carry 50000 rawDamage in settled custom10 round, total=%d", snap10.ActiveRound.TotalRawDamage)
	}

	// 2d. Security guard rejects bad Origin/Host BEFORE reading request body
	badBody := &panicOnReadBody{}
	reqBadOrigin := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680/api/demo", badBody)
	reqBadOrigin.Host = "127.0.0.1:24680"
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	recBadOrigin := httptest.NewRecorder()
	h.ServeHTTP(recBadOrigin, reqBadOrigin)
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", recBadOrigin.Code)
	}
	if badBody.readCalled {
		t.Fatal("withLocalSecurityGuard must NOT drain body on rejected cross-origin 403 request")
	}

	// 3. Valid /api/damage/settle with mode="solo" switches atomically and settles round 1 in solo mode
	recOK := doPost("/api/damage/settle", `{"mode":"solo","players":[{"playerId":"slot_1","rawDamage":42000},{"playerId":"slot_2","rawDamage":31000}]}`)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid manual settle, got %d %s", recOK.Code, recOK.Body.String())
	}
	var snap damage.StateSnapshot
	if err := json.Unmarshal(recOK.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Mode != damage.ModeSolo || snap.ActiveRound == nil || snap.ActiveRound.Mode != damage.ModeSolo {
		t.Fatalf("expected solo mode settled atomically, got mode=%q round=%+v", snap.Mode, snap.ActiveRound)
	}

	// 4. appProfileDir MUST respect custom --data-dir instead of hardcoding DefaultDataDir
	if got := appProfileDir(customDir); got != filepath.Join(customDir, "app-profile") {
		t.Fatalf("expected appProfileDir inside customDir, got %q", got)
	}
	eng.Close()
}

type panicOnReadBody struct {
	readCalled bool
}

func (p *panicOnReadBody) Read(_ []byte) (int, error) {
	p.readCalled = true
	return 0, io.EOF
}

func (p *panicOnReadBody) Close() error { return nil }

func TestV261_SoloScoringRuleHTTPAPIAndUIElements(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := engine.New(engine.Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	defer eng.Close()
	if err := eng.Damage().SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	h := buildHandler(ctx, eng, 24680, cancel)
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:24680"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:24680"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Settle a 3-player round
	recSettle := post("/api/damage/settle", `{"mode":"solo","players":[{"name":"甲","rawDamage":45000},{"name":"乙","rawDamage":30000},{"name":"丙","rawDamage":15000}]}`)
	if recSettle.Code != http.StatusOK {
		t.Fatalf("settle failed: %d %s", recSettle.Code, recSettle.Body.String())
	}

	// Switch to 1收2跑3出 via solo3Mode
	recHT := post("/api/damage/ledger-rule", `{"unit":"鸡","mainStake":100,"hookStake":100,"soloMode":"grab_1","solo3Mode":"head_tail","allPairsHook":false}`)
	if recHT.Code != http.StatusOK {
		t.Fatalf("ledger-rule head_tail failed: %d %s", recHT.Code, recHT.Body.String())
	}
	var snapHT damage.StateSnapshot
	if err := json.Unmarshal(recHT.Body.Bytes(), &snapHT); err != nil {
		t.Fatal(err)
	}
	if snapHT.LedgerRule.Solo3Mode != damage.SoloPayoutHeadTail || !strings.Contains(snapHT.ModeFormula, "1收2跑3出") {
		t.Fatalf("unexpected head_tail snapshot: rule=%+v formula=%q", snapHT.LedgerRule, snapHT.ModeFormula)
	}
	netMap := func(s damage.StateSnapshot) map[string]int {
		m := map[string]int{}
		for _, b := range s.NightLedger.Balances {
			m[b.Name] = b.Net
		}
		return m
	}
	gotHT := netMap(snapHT)
	if gotHT["甲"] != 100 || gotHT["乙"] != 0 || gotHT["丙"] != -100 {
		t.Fatalf("expected 1收2跑3出 (+100/0/-100), got %v", gotHT)
	}

	// Switch to 三人场 2、3给1 via solo3Mode=winner_all
	recWTA := post("/api/damage/ledger-rule", `{"unit":"鸡","mainStake":100,"hookStake":100,"soloMode":"grab_1","solo3Mode":"winner_all","allPairsHook":false}`)
	if recWTA.Code != http.StatusOK {
		t.Fatalf("ledger-rule winner_all failed: %d %s", recWTA.Code, recWTA.Body.String())
	}
	var snapWTA damage.StateSnapshot
	if err := json.Unmarshal(recWTA.Body.Bytes(), &snapWTA); err != nil {
		t.Fatal(err)
	}
	gotWTA := netMap(snapWTA)
	if gotWTA["甲"] != 200 || gotWTA["乙"] != -100 || gotWTA["丙"] != -100 {
		t.Fatalf("expected 三人场 2、3给1 (+200/-100/-100), got %v", gotWTA)
	}
	if snapWTA.ActiveRound == nil || !strings.Contains(snapWTA.ActiveRound.FormulaSummary, "2、3给1") {
		t.Fatalf("expected ActiveRound FormulaSummary updated to 2、3给1, got %+v", snapWTA.ActiveRound)
	}

	// Verify embedded index.html exposes the new solo rule quick switcher and form controls
	reqIdx := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:24680/", nil)
	reqIdx.Host = "127.0.0.1:24680"
	recIdx := httptest.NewRecorder()
	h.ServeHTTP(recIdx, reqIdx)
	html := recIdx.Body.String()
	for _, needle := range []string{
		`id="soloRuleQuickBar"`,
		`id="ledgerSoloModeInput"`,
		`id="ledgerSolo3ModeInput"`,
		`quickSetSoloRule`,
		`1收2跑3出`,
		`2、3 给 1`,
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("expected desktop index.html to contain %s", needle)
		}
	}
}

func TestV262_ArchiveScrollWrapperAndSequenceGuard(t *testing.T) {
	raw, err := ui.Files.ReadFile("index.html")
	if err != nil {
		t.Fatalf("failed to read embedded index.html: %v", err)
	}
	html := string(raw)

	sliceBetween := func(startMarker, endMarker string) string {
		t.Helper()
		i := strings.Index(html, startMarker)
		if i < 0 {
			t.Fatalf("missing marker %q in index.html", startMarker)
		}
		j := strings.Index(html[i:], endMarker)
		if j < 0 {
			t.Fatalf("missing end marker %q after %q in index.html", endMarker, startMarker)
		}
		return html[i : i+j]
	}

	// 1. renderArchive() must wrap its totals <table> in .table-scroll to prevent narrow viewport overflow.
	renderArchiveFn := sliceBetween("function renderArchive()", "async function deleteArchivedNight(")
	scrollIdx := strings.Index(renderArchiveFn, `<div class="table-scroll">`)
	tableIdx := strings.Index(renderArchiveFn, `<table>`)
	if scrollIdx < 0 || tableIdx < 0 || scrollIdx > tableIdx {
		t.Fatalf("renderArchive() must wrap totals <table> inside <div class=\"table-scroll\">")
	}

	// 2. loadArchive() must guard both success and error paths with monotonic state.archiveReqSeq.
	loadArchiveFn := sliceBetween("async function loadArchive(", "function renderArchive()")
	if !strings.Contains(loadArchiveFn, "const seq = ++state.archiveReqSeq;") {
		t.Fatalf("loadArchive() must allocate monotonic seq from state.archiveReqSeq")
	}
	if strings.Count(loadArchiveFn, "if (seq !== state.archiveReqSeq) return;") < 2 {
		t.Fatalf("loadArchive() must guard both try and catch branches with seq !== state.archiveReqSeq")
	}

	// 3. quickSetSoloRule() and saveLedgerRule() must trigger loadArchive(false) before renderAll()
	//    so Tab 2 does not dispatch two parallel /api/damage/archive requests.
	for _, tc := range []struct {
		name, start, end string
	}{
		{"quickSetSoloRule", "async function quickSetSoloRule(", "function openLedgerRulePanel()"},
		{"saveLedgerRule", "async function saveLedgerRule()", "async function copyNightLedger()"},
	} {
		fn := sliceBetween(tc.start, tc.end)
		la := strings.Index(fn, "loadArchive(false)")
		ra := strings.Index(fn, "renderAll()")
		if la < 0 || ra < 0 || la >= ra {
			t.Errorf("%s must call loadArchive(false) before renderAll() (loadArchive=%d, renderAll=%d)", tc.name, la, ra)
		}
	}

	// 4. Trailing refresh + atomic archiveViewKey + in-flight delete guard prevent permanently stale
	//    archive totals on SSE updates within the debounce window and prevent post-delete spurious fetches.
	for _, needle := range []string{
		"function isDamageStampNewer(",
		"function archiveViewKey(",
		"function scheduleArchiveRefresh(",
		"state.archiveDeletePending",
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("expected embedded index.html to contain %q", needle)
		}
	}
}

func TestV262_ArchiveAPIReturnsAtomicInstanceAndRev(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := engine.New(engine.Options{ConfigDir: t.TempDir(), DisableAutoUpdate: true})
	defer eng.Close()
	if err := eng.Damage().SetManualRoster([]string{"甲", "乙", "丙"}, 0); err != nil {
		t.Fatal(err)
	}
	h := buildHandler(ctx, eng, 24680, cancel)
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:24680"+path, r)
		req.Host = "127.0.0.1:24680"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := doReq(http.MethodPost, "/api/damage/settle", `{"mode":"solo","players":[{"name":"甲","rawDamage":45000},{"name":"乙","rawDamage":30000},{"name":"丙","rawDamage":15000}]}`); rec.Code != http.StatusOK {
		t.Fatalf("settle failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/damage/reset-tonight", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("reset-tonight failed: %d %s", rec.Code, rec.Body.String())
	}

	recGet := doReq(http.MethodGet, "/api/damage/archive", "")
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/damage/archive failed: %d %s", recGet.Code, recGet.Body.String())
	}
	var view damage.ArchiveView
	if err := json.Unmarshal(recGet.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Instance == "" || view.Instance != eng.Damage().Instance() {
		t.Fatalf("expected ArchiveView.Instance=%q, got %q", eng.Damage().Instance(), view.Instance)
	}
	if view.Rev != eng.Damage().Rev() {
		t.Fatalf("expected ArchiveView.Rev=%d, got %d", eng.Damage().Rev(), view.Rev)
	}
	if len(view.Nights) != 1 {
		t.Fatalf("expected 1 archived night, got %d", len(view.Nights))
	}

	revBeforeDelete := view.Rev
	nightKey := view.Nights[0].ID
	if nightKey == "" {
		nightKey = view.Nights[0].Date
	}
	recDel := doReq(http.MethodPost, "/api/damage/archive/delete", `{"date":"`+nightKey+`"}`)
	if recDel.Code != http.StatusOK {
		t.Fatalf("POST /api/damage/archive/delete failed: %d %s", recDel.Code, recDel.Body.String())
	}
	var afterDel damage.ArchiveView
	if err := json.Unmarshal(recDel.Body.Bytes(), &afterDel); err != nil {
		t.Fatal(err)
	}
	if afterDel.Instance != eng.Damage().Instance() {
		t.Fatalf("expected post-delete Instance=%q, got %q", eng.Damage().Instance(), afterDel.Instance)
	}
	if afterDel.Rev != eng.Damage().Rev() || afterDel.Rev <= revBeforeDelete {
		t.Fatalf("expected post-delete Rev=%d (> %d), got %d", eng.Damage().Rev(), revBeforeDelete, afterDel.Rev)
	}
	if len(afterDel.Nights) != 0 {
		t.Fatalf("expected 0 archived nights after delete, got %d", len(afterDel.Nights))
	}
}
