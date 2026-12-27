package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/engine"
	"hex-aram-assistant/internal/hud"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/protocol"
	"hex-aram-assistant/internal/registry"
	"hex-aram-assistant/internal/tray"
	"hex-aram-assistant/internal/ui"
	"hex-aram-assistant/internal/updater"
)

type runtimeMeta struct {
	Port int `json:"port"`
	PID  int `json:"pid"`
}

func runtimeMetaPath(dataDir string) string {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		dir = engine.DefaultDataDir()
	}
	return filepath.Join(dir, "runtime.json")
}

func removeRuntimeMetaIfOwned(dataDir string) {
	p := runtimeMetaPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var meta runtimeMeta
	if json.Unmarshal(raw, &meta) == nil && meta.PID == os.Getpid() {
		_ = os.Remove(p)
	}
}

func isAllowedLocalHost(hostHeader string, actualPort int) bool {
	h := strings.ToLower(strings.TrimSpace(hostHeader))
	return h == fmt.Sprintf("127.0.0.1:%d", actualPort) || h == fmt.Sprintf("localhost:%d", actualPort)
}

func isAllowedLocalOrigin(originHeader string, actualPort int) bool {
	o := strings.ToLower(strings.TrimSpace(originHeader))
	if o == "" {
		return true
	}
	return o == fmt.Sprintf("http://127.0.0.1:%d", actualPort) || o == fmt.Sprintf("http://localhost:%d", actualPort)
}

func withLocalSecurityGuard(next http.Handler, actualPort int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "" && !isAllowedLocalHost(r.Host, actualPort) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden host"})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" && !isAllowedLocalOrigin(origin, actualPort) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin request blocked"})
				return
			}
		}
		// On Windows, closing a Connection: close socket with unread request bytes in Winsock's
		// receive buffer triggers a TCP RST (WinError 10054 / ERR_CONNECTION_RESET) that discards
		// the HTTP 200 response on clients. Drain a bounded unread body cleanly for authorized requests.
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			defer func() {
				_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 64<<10))
			}()
		}
		next.ServeHTTP(w, r)
	})
}

func isMatchingAssistantPing(statusCode int, ok bool, app, version string) bool {
	return statusCode == http.StatusOK && ok && app == "HexAramAssistant" && strings.TrimSpace(version) != ""
}

func tryHandoffToRunningInstance(dataDir, rawURI, server, room, pin string, showHUD bool, querySuffix string) bool {
	raw, err := os.ReadFile(runtimeMetaPath(dataDir))
	if err != nil {
		return false
	}
	var meta runtimeMeta
	if json.Unmarshal(raw, &meta) != nil || meta.Port <= 0 {
		return false
	}

	loopbackTransport := &http.Transport{
		Proxy: nil, // Never proxy loopback handoff
	}
	pingClient := &http.Client{
		Timeout:   1200 * time.Millisecond,
		Transport: loopbackTransport,
	}

	pingURL := fmt.Sprintf("http://127.0.0.1:%d/api/ping", meta.Port)
	resp, err := pingClient.Get(pingURL)
	if err != nil {
		return false
	}
	var pingBody struct {
		OK      bool   `json:"ok"`
		App     string `json:"app"`
		Version string `json:"version"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&pingBody)
	_ = resp.Body.Close()
	if !isMatchingAssistantPing(resp.StatusCode, pingBody.OK, pingBody.App, pingBody.Version) {
		return false
	}

	if rawURI != "" || room != "" {
		handoffClient := &http.Client{
			Timeout:   6 * time.Second,
			Transport: loopbackTransport,
		}
		payload := map[string]any{
			"uri":       rawURI,
			"serverUrl": server,
			"roomInput": room,
			"pin":       pin,
			"showHud":   showHUD,
		}
		b, _ := json.Marshal(payload)
		hResp, err := handoffClient.Post(
			fmt.Sprintf("http://127.0.0.1:%d/api/connect-uri", meta.Port),
			"application/json",
			bytes.NewReader(b),
		)
		if err == nil {
			_ = hResp.Body.Close()
		}
	}
	openAppWindow(fmt.Sprintf("http://127.0.0.1:%d/%s", meta.Port, querySuffix), dataDir)
	return true
}

func appProfileDir(dataDir string) string {
	base := strings.TrimSpace(dataDir)
	if base == "" {
		base = engine.DefaultDataDir()
	}
	return filepath.Join(base, "app-profile")
}

// computeAdaptiveWindowSize picks a crisp logical DIP window size that stays comfortably
// inside the primary monitor's work area across 1366x768, 1080p@150%, 2K, and 4K displays.
func computeAdaptiveWindowSize(physWorkW, physWorkH, dpi int) (int, int) {
	if dpi < 96 || dpi > 384 {
		dpi = 96
	}
	if physWorkW <= 0 || physWorkH <= 0 {
		return 1120, 740
	}
	logicalW := physWorkW * 96 / dpi
	logicalH := physWorkH * 96 / dpi

	targetW := 1120
	if maxW := logicalW - 36; maxW < targetW {
		targetW = maxW
	}
	if targetW < 640 {
		targetW = 640
	}
	if logicalW > 0 && targetW > logicalW-16 {
		targetW = logicalW - 16
		if targetW < 360 {
			targetW = 360
		}
	}

	targetH := 740
	if maxH := logicalH - 40; maxH < targetH {
		targetH = maxH
	}
	if targetH < 480 {
		targetH = 480
	}
	if logicalH > 0 && targetH > logicalH-16 {
		targetH = logicalH - 16
		if targetH < 320 {
			targetH = 320
		}
	}
	return targetW, targetH
}

func openAppWindow(targetURL string, dataDir string) {
	if runtime.GOOS != "windows" {
		return
	}
	profileDir := appProfileDir(dataDir)
	_ = os.MkdirAll(profileDir, 0o755)

	workW, workH, dpi := queryPrimaryWorkAreaAndDPI()
	winW, winH := computeAdaptiveWindowSize(workW, workH, dpi)

	for _, bin := range discoverChromiumCandidates() {
		if _, err := os.Stat(bin); err == nil {
			args := []string{
				"--app=" + targetURL,
				"--user-data-dir=" + profileDir,
				fmt.Sprintf("--window-size=%d,%d", winW, winH),
				"--no-proxy-server",
				"--no-first-run",
				"--no-default-browser-check",
			}
			cmd := exec.Command(bin, args...)
			if err := cmd.Start(); err == nil {
				go func() { _ = cmd.Wait() }()
				return
			}
		}
	}
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}

func openExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("无效的网址")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("仅支持打开 http/https 链接")
	}
	if runtime.GOOS != "windows" {
		return nil
	}
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", parsed.String())
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func buildUIQuery(light bool, tab int, backdropMode int) string {
	q := url.Values{}
	if light {
		q.Set("theme", "light")
	}
	if tab >= 0 && tab <= 2 {
		q.Set("tab", strconv.Itoa(tab))
	}
	if backdropMode >= 0 && backdropMode <= 2 {
		q.Set("backdrop", strconv.Itoa(backdropMode))
	}
	encoded := q.Encode()
	if encoded == "" {
		return ""
	}
	return "?" + encoded
}

func appendQueryParam(rawURL, key, value string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		if strings.Contains(rawURL, "?") {
			return rawURL + "&" + url.QueryEscape(key) + "=" + url.QueryEscape(value)
		}
		return rawURL + "?" + url.QueryEscape(key) + "=" + url.QueryEscape(value)
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

type relaunchOptions struct {
	Headless     bool
	DataDir      string
	UpdateURL    string
	NoAutoUpdate bool
}

// buildRelaunchArgs constructs CLI flags for /api/elevate and updater OnRelaunch.
// It preserves all runtime flags (--data-dir, --headless, --update-url, --no-auto-update, --hud)
// and ONLY passes --room/--pin when there is an unpersisted forced handoff (hexaram:// or CLI --room),
// so persisted bindings in cloud_binding.json keep their PIN and per-account isolation intact.
func buildRelaunchArgs(eng *engine.Engine, actualPort int, cfg relaunchOptions, reopenWindow bool, isUpdater bool) []string {
	snap := eng.Snapshot()
	args := []string{"--relaunch", "--port", strconv.Itoa(actualPort)}
	if isUpdater && !reopenWindow && !cfg.Headless {
		if !eng.HasActiveUI() {
			args = append(args, "--silent-relaunch")
		} else {
			args = append(args, "--wait-ui-reconnect")
		}
	}
	if cfg.Headless {
		args = append(args, "--headless")
	}
	if dir := strings.TrimSpace(cfg.DataDir); dir != "" {
		args = append(args, "--data-dir", dir)
	}
	if updURL := strings.TrimSpace(cfg.UpdateURL); updURL != "" {
		args = append(args, "--update-url", updURL)
	}
	if cfg.NoAutoUpdate {
		args = append(args, "--no-auto-update")
	}
	if pending, ok := eng.PendingForcedCloudBind(); ok {
		srvURL := strings.TrimSpace(pending.ServerURL)
		if srvURL == "" {
			srvURL = snap.ServerURL
		}
		if srvURL != "" {
			args = append(args, "--server", srvURL)
		}
		args = append(args, "--room", pending.RoomCode)
		if strings.TrimSpace(pending.Pin) != "" {
			args = append(args, "--pin", strings.TrimSpace(pending.Pin))
		}
	} else if snap.ServerURL != "" {
		args = append(args, "--server", snap.ServerURL)
	}
	if snap.HUDVisible {
		args = append(args, "--hud")
	}
	return args
}

func buildHandler(ctx context.Context, eng *engine.Engine, actualPort int, cancel context.CancelFunc) http.Handler {
	return buildHandlerWithOptions(ctx, eng, actualPort, cancel, nil, relaunchOptions{}, nil)
}

func buildHandlerWithUIHook(ctx context.Context, eng *engine.Engine, actualPort int, cancel context.CancelFunc, onUIConnect func()) http.Handler {
	return buildHandlerWithOptions(ctx, eng, actualPort, cancel, onUIConnect, relaunchOptions{}, nil)
}

func buildHandlerWithOptions(
	ctx context.Context,
	eng *engine.Engine,
	actualPort int,
	cancel context.CancelFunc,
	onUIConnect func(),
	relaunchCfg relaunchOptions,
	onBeforeRelaunch func(),
) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if onUIConnect != nil {
			onUIConnect()
		}
		data, _ := ui.Files.ReadFile("index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/favicon.png", func(w http.ResponseWriter, r *http.Request) {
		data, _ := ui.Files.ReadFile("favicon.png")
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/hud", func(w http.ResponseWriter, r *http.Request) {
		data, _ := ui.Files.ReadFile("hud.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "app": "HexAramAssistant", "pid": os.Getpid(), "version": engine.AppVersion})
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		if onUIConnect != nil {
			onUIConnect()
		}
		writeJSON(w, http.StatusOK, eng.Snapshot())
	})
	// Server-sent change notifications: every click, lobby update or client status change wakes all
	// open windows at once, so they never show a stale mode / grouping.
	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		if onUIConnect != nil {
			onUIConnect()
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "streaming unsupported"})
			return
		}
		ch, unsubscribe := eng.SubscribeUI()
		defer unsubscribe()
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		send := func() bool {
			_, err := fmt.Fprintf(w, "event: change\ndata: {\"rev\":%d,\"instance\":%q,\"statusSeq\":%d}\n\n",
				eng.Damage().Rev(), eng.Damage().Instance(), eng.StatusSeq())
			if err != nil {
				return false
			}
			flusher.Flush()
			return true
		}
		if _, err := fmt.Fprint(w, "retry: 1500\n\n"); err != nil {
			return
		}
		if !send() {
			return
		}
		keepAlive := time.NewTicker(20 * time.Second)
		defer keepAlive.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ctx.Done():
				return
			case <-ch:
				// Coalesce a burst (click → HUD → log) into one notification.
				timer := time.NewTimer(30 * time.Millisecond)
				select {
				case <-timer.C:
				case <-r.Context().Done():
					timer.Stop()
					return
				case <-ctx.Done():
					timer.Stop()
					return
				}
				select {
				case <-ch:
				default:
				}
				if !send() {
					return
				}
			case <-keepAlive.C:
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})

	// --- Authoritative Damage-Match Rules Engine APIs ---
	rejectIfOfflineReadOnly := func(w http.ResponseWriter) bool {
		if eng.IsOfflineCheckoutReadOnly() {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "当前处于「离线清分」只读模式，如需修改请先重新打开客户端或退出离线清分",
			})
			return true
		}
		return false
	}
	mux.HandleFunc("/api/account/exit-offline-checkout", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		exited := eng.ExitOfflineCheckout()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"exited": exited,
			"status": eng.Snapshot(),
			"damage": eng.Damage().Snapshot(),
		})
	})
	mux.HandleFunc("/api/damage/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().SetMode(damage.Mode(body.Mode)); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/shuffle", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		if err := eng.Damage().ShuffleGroups(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/lock", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		if err := eng.Damage().LockGroups(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/unlock", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		eng.Damage().UnlockGroups()
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/group/assign", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PlayerID string `json:"playerId"`
			GroupID  string `json:"groupId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().AssignPlayerToGroup(body.PlayerID, body.GroupID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/swap", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PlayerA string `json:"playerA"`
			PlayerB string `json:"playerB"`
			Lock    bool   `json:"lock"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		var err error
		if body.Lock {
			err = eng.Damage().SwapPlayersLocked(body.PlayerA, body.PlayerB)
		} else {
			err = eng.Damage().SwapPlayers(body.PlayerA, body.PlayerB)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/roster", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			Names     []string `json:"names"`
			HostIndex int      `json:"hostIndex"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().SetManualRoster(body.Names, body.HostIndex); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/player/rename", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PlayerID string `json:"playerId"`
			Name     string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().RenamePlayer(body.PlayerID, body.Name); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/player/exclude", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PlayerID         string `json:"playerId"`
			Excluded         bool   `json:"excluded"`
			RecomputeRoundID string `json:"recomputeRoundId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if body.Excluded && strings.TrimSpace(body.RecomputeRoundID) != "" {
			if _, err := eng.Damage().ExcludePlayerFromRound(body.RecomputeRoundID, body.PlayerID); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		} else {
			if err := eng.Damage().SetPlayerExcluded(body.PlayerID, body.Excluded); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/player/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().AddPlayer(body.Name); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/player/remove", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PlayerID string `json:"playerId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().RemovePlayer(body.PlayerID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/hook/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PlayerAID         string `json:"playerAId"`
			PlayerBID         string `json:"playerBId"`
			RatioA            int    `json:"ratioA"`
			RatioB            int    `json:"ratioB"`
			UsePersonalFactor bool   `json:"usePersonalFactor"`
			SingleRound       bool   `json:"singleRound"`
			Note              string `json:"note"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().AddHookWithOptions(body.PlayerAID, body.PlayerBID, body.RatioA, body.RatioB, body.UsePersonalFactor, body.SingleRound, body.Note); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/hook/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			HookID            string  `json:"hookId"`
			PlayerAID         string  `json:"playerAId"`
			PlayerBID         string  `json:"playerBId"`
			RatioA            int     `json:"ratioA"`
			RatioB            int     `json:"ratioB"`
			UsePersonalFactor *bool   `json:"usePersonalFactor"`
			SingleRound       *bool   `json:"singleRound"`
			Active            *bool   `json:"active"`
			Note              *string `json:"note"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().UpdateHookWithOptions(body.HookID, body.PlayerAID, body.PlayerBID, body.RatioA, body.RatioB, body.UsePersonalFactor, body.SingleRound, body.Active, body.Note); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/hook/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			HookID string `json:"hookId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().DeleteHook(body.HookID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/vote/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			TargetPlayerID string        `json:"targetPlayerId"`
			ProposedFactor damage.Factor `json:"proposedFactor"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().StartFactorVote(body.TargetPlayerID, body.ProposedFactor); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/vote/cast", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			VoterID string `json:"voterId"`
			Approve bool   `json:"approve"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().CastVote(body.VoterID, body.Approve); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/vote/cancel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		eng.Damage().CancelVote()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/settle", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body damage.ManualSettleInput
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().SettleManual(body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/recompute", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID          string      `json:"roundId"`
			Mode             damage.Mode `json:"mode"`
			SyncLiveMode     *bool       `json:"syncLiveMode"`
			SyncCurrentHooks bool        `json:"syncCurrentHooks"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		targetMode := body.Mode
		if targetMode == "" {
			targetMode = eng.Damage().Mode()
		}
		syncLive := false
		if body.SyncLiveMode != nil {
			syncLive = *body.SyncLiveMode
		}
		if _, err := eng.Damage().RecomputeRound(body.RoundID, targetMode, syncLive, body.SyncCurrentHooks); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/assign-group", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID  string `json:"roundId"`
			PlayerID string `json:"playerId"`
			GroupID  string `json:"groupId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().AssignRoundPlayerGroup(body.RoundID, body.PlayerID, body.GroupID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/swap", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID string `json:"roundId"`
			PlayerA string `json:"playerA"`
			PlayerB string `json:"playerB"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().SwapRoundPlayers(body.RoundID, body.PlayerA, body.PlayerB); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/reset-floors", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID string `json:"roundId"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
				return
			}
		}
		if _, err := eng.Damage().ResetRoundGroupsToFloors(body.RoundID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/confirm-groups", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID string `json:"roundId"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
				return
			}
		}
		if _, err := eng.Damage().ConfirmRoundGroups(body.RoundID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID string `json:"roundId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		deletedGID, err := eng.Damage().DeleteRound(body.RoundID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if deletedGID != "" {
			eng.ClearLastIngestForGame(deletedGID)
		} else {
			eng.RefreshHUD()
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/restore-player", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID  string `json:"roundId"`
			PlayerID string `json:"playerId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().RestorePlayerToRound(body.RoundID, body.PlayerID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/hook/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID           string `json:"roundId"`
			PlayerAID         string `json:"playerAId"`
			PlayerBID         string `json:"playerBId"`
			RatioA            int    `json:"ratioA"`
			RatioB            int    `json:"ratioB"`
			UsePersonalFactor bool   `json:"usePersonalFactor"`
			SingleRound       bool   `json:"singleRound"`
			Note              string `json:"note"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().AddRoundHook(body.RoundID, body.PlayerAID, body.PlayerBID, body.RatioA, body.RatioB, body.UsePersonalFactor, body.SingleRound, body.Note); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/round/hook/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			RoundID string `json:"roundId"`
			HookID  string `json:"hookId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().DeleteRoundHook(body.RoundID, body.HookID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/overnight/continue", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		eng.Damage().ContinueOvernightLedger()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/table-switch/continue", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		eng.Damage().ContinueCurrentTable()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/select-round", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			RoundID string `json:"roundId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().SelectRound(body.RoundID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	mux.HandleFunc("/api/damage/reset-tonight", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if eng.IsOfflineCheckoutReadOnly() {
			if err := eng.CompleteOfflineCheckoutArchive(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
			return
		}
		if err := eng.Damage().ResetTonight(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		eng.ClearLastIngestForGame("")
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	// 算分规则：主局 / 单挑 (hundredths of a unit), unit name, 全员互挂. Re-records tonight's games.
	mux.HandleFunc("/api/damage/ledger-rule", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body damage.LedgerRule
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		eng.Damage().SetLedgerRule(body)
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	// 备注：give one game account a remark; every account with the same remark is one person.
	mux.HandleFunc("/api/damage/remark", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			PUUID    string `json:"puuid"`
			GameName string `json:"gameName"`
			Remark   string `json:"remark"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if _, err := eng.Damage().SetAccountRemark(body.PUUID, body.GameName, body.Remark); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		eng.RefreshHUD()
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})
	// 按日期：every finished night plus all-time totals per person.
	mux.HandleFunc("/api/damage/archive", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		view, err := eng.Damage().ArchiveView()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, view)
	})
	mux.HandleFunc("/api/damage/archive/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			Date string `json:"date"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := eng.Damage().DeleteArchivedNight(body.Date); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		view, err := eng.Damage().ArchiveView()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, view)
	})
	mux.HandleFunc("/api/damage/demo", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			Preset   string `json:"preset"`
			OpenVote bool   `json:"openVote"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body)
		if err := eng.Damage().LoadDemoPreset(body.Preset); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if body.OpenVote {
			eng.Damage().OpenDemoVote()
		}
		writeJSON(w, http.StatusOK, eng.Damage().Snapshot())
	})

	// --- Read-Only Local LCU Asset Proxy ---
	mux.HandleFunc("/api/lcu-asset/backdrop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		aCtx, aCancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer aCancel()
		data, ct, err := eng.FetchLCUBackdrop(aCtx)
		if err != nil || len(data) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "private, no-store, no-cache")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/api/lcu-asset/profile-icon/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		idStr := strings.TrimPrefix(r.URL.Path, "/api/lcu-asset/profile-icon/")
		id, err := strconv.Atoi(strings.TrimSpace(idStr))
		if err != nil || id <= 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		aCtx, aCancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer aCancel()
		data, ct, err := eng.FetchLCUProfileIcon(aCtx, id)
		if err != nil || len(data) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "public, max-age=1800")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/api/lcu-asset/champion-icon/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		idStr := strings.TrimPrefix(r.URL.Path, "/api/lcu-asset/champion-icon/")
		id, err := strconv.Atoi(strings.TrimSpace(idStr))
		if err != nil || id <= 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		aCtx, aCancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer aCancel()
		data, ct, err := eng.FetchLCUChampionIcon(aCtx, id)
		if err != nil || len(data) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "public, max-age=1800")
		_, _ = w.Write(data)
	})

	// --- Existing Cloud Sync, HUD, Protocol, and UAC Management APIs ---
	mux.HandleFunc("/api/bind", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			ServerURL       string `json:"serverUrl"`
			RoomInput       string `json:"roomInput"`
			Pin             string `json:"pin"`
			IncludeAllTeams *bool  `json:"includeAllTeams"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		bCtx, bCancel := context.WithTimeout(ctx, 8*time.Second)
		defer bCancel()
		if err := eng.BindRoom(bCtx, body.ServerURL, body.RoomInput, body.Pin, body.IncludeAllTeams); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		snap := eng.Snapshot()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roomCode": snap.RoomCode, "roomName": snap.RoomName})
	})
	mux.HandleFunc("/api/cloud/create-room", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			ServerURL string `json:"serverUrl"`
			RoomName  string `json:"roomName"`
			Pin       string `json:"pin"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		cCtx, cCancel := context.WithTimeout(ctx, 10*time.Second)
		defer cCancel()
		created, err := eng.CreateAndBindCloudRoom(cCtx, body.ServerURL, body.RoomName, body.Pin)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		snap := eng.Snapshot()
		srv := protocol.NormalizeServerURL(snap.ServerURL)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"roomCode":  created.RoomCode,
			"roomName":  created.Room.Name,
			"serverUrl": srv,
			"shareUrl":  fmt.Sprintf("%s/?join=%s", srv, url.QueryEscape(created.RoomCode)),
			"viewUrl":   fmt.Sprintf("%s/?join=%s&mode=view", srv, url.QueryEscape(created.RoomCode)),
		})
	})
	mux.HandleFunc("/api/open-url", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		if err := openExternalURL(body.URL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/connect-uri", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			URI       string `json:"uri"`
			ServerURL string `json:"serverUrl"`
			RoomInput string `json:"roomInput"`
			Pin       string `json:"pin"`
			ShowHUD   bool   `json:"showHud"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body)
		bCtx, bCancel := context.WithTimeout(ctx, 8*time.Second)
		defer bCancel()
		var err error
		if strings.TrimSpace(body.URI) != "" {
			err = eng.ApplyURI(bCtx, body.URI)
		} else if strings.TrimSpace(body.RoomInput) != "" {
			if rejectIfOfflineReadOnly(w) {
				return
			}
			err = eng.BindRoom(bCtx, body.ServerURL, body.RoomInput, body.Pin, nil)
		}
		if body.ShowHUD {
			eng.ShowHUD()
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/demo", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		dCtx, dCancel := context.WithTimeout(ctx, 20*time.Second)
		defer dCancel()
		ing, err := eng.RunDemoSimulation(dCtx, false)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gameId": ing.GameID})
	})
	mux.HandleFunc("/api/hud/toggle", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		vis := eng.ToggleHUD()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "visible": vis})
	})
	mux.HandleFunc("/api/register-protocol", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if err := registry.RegisterHexAramProtocol(""); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		eng.SetProtocolRegistered(true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/repush-last", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		rCtx, rCancel := context.WithTimeout(ctx, 14*time.Second)
		defer rCancel()
		if err := eng.SyncRoomNow(rCtx); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/recent-matches", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		rCtx, rCancel := context.WithTimeout(ctx, 10*time.Second)
		defer rCancel()
		res, err := eng.ListRecentMatches(rCtx)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("/api/import-table", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			GameIDs             []string    `json:"gameIds"`
			ArchiveCurrentFirst bool        `json:"archiveCurrentFirst"`
			Mode                damage.Mode `json:"mode"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		rCtx, rCancel := context.WithTimeout(ctx, 35*time.Second)
		defer rCancel()
		res, err := eng.ImportTable(rCtx, body.GameIDs, body.ArchiveCurrentFirst, body.Mode)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("/api/pull-latest", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			GameID string `json:"gameId"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body)
		}
		rCtx, rCancel := context.WithTimeout(ctx, 12*time.Second)
		defer rCancel()
		var (
			ing *cloud.MatchIngestPayload
			err error
		)
		if strings.TrimSpace(body.GameID) != "" {
			ing, err = eng.PullMatchByID(rCtx, body.GameID)
		} else {
			ing, err = eng.PullLatestMatch(rCtx)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"gameId":       ing.GameID,
			"queueName":    ing.QueueName,
			"playerCount":  len(ing.Players),
			"matchOutcome": ing.MatchOutcome,
			"damage":       eng.Damage().Snapshot(),
		})
	})
	mux.HandleFunc("/api/elevate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		args := buildRelaunchArgs(eng, actualPort, relaunchCfg, true, false)
		if err := lcu.RelaunchElevated(args); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if onBeforeRelaunch != nil {
			onBeforeRelaunch()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		go func() {
			time.Sleep(120 * time.Millisecond)
			cancel()
		}()
	})
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		go func() {
			time.Sleep(200 * time.Millisecond)
			cancel()
		}()
	})

	// --- Built-in Self-Update APIs (protected by local host + same-origin CSRF guard) ---
	mux.HandleFunc("/api/update/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, eng.Updater().Snapshot())
	})
	mux.HandleFunc("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		uCtx, uCancel := context.WithTimeout(ctx, 25*time.Second)
		defer uCancel()
		snap := eng.Updater().CheckNow(uCtx)
		writeJSON(w, http.StatusOK, snap)
	})
	mux.HandleFunc("/api/update/apply", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			ReopenWindow bool `json:"reopenWindow"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&body)
		}
		snap, err := eng.Updater().StartApply(body.ReopenWindow)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "update": snap})
			return
		}
		writeJSON(w, http.StatusOK, snap)
	})
	mux.HandleFunc("/api/update/prefs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			AutoCheck      *bool   `json:"autoCheck"`
			AutoInstall    *bool   `json:"autoInstall"`
			SkippedVersion *string `json:"skippedVersion"`
			AckJustUpdated bool    `json:"ackJustUpdated"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		snap := eng.Updater().SetPrefs(body.AutoCheck, body.AutoInstall, body.SkippedVersion)
		if body.AckJustUpdated {
			snap = eng.Updater().AckJustUpdated()
		}
		if body.AutoInstall != nil && *body.AutoInstall {
			go eng.Updater().TryAutoInstallIfIdle()
		}
		writeJSON(w, http.StatusOK, snap)
	})

	// --- First-run disclaimer confirmation ---
	mux.HandleFunc("/api/disclaimer/accept", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			Version string `json:"version"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
		}
		eng.AcceptDisclaimer(body.Version)
		writeJSON(w, http.StatusOK, eng.Snapshot())
	})

	// --- Smart Crew Detection & Solo-Queue Guard APIs ---
	mux.HandleFunc("/api/prefs/solo-guard", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			AutoRecordSolo bool `json:"autoRecordSolo"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		eng.SetAutoRecordSolo(body.AutoRecordSolo)
		writeJSON(w, http.StatusOK, eng.Snapshot())
	})
	mux.HandleFunc("/api/prefs/account-ledgers", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var body struct {
			SeparateAccountLedgers bool `json:"separateAccountLedgers"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		eng.SetSeparateAccountLedgers(r.Context(), body.SeparateAccountLedgers)
		writeJSON(w, http.StatusOK, eng.Snapshot())
	})
	mux.HandleFunc("/api/crew/confirm", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			GameID string `json:"gameId"`
			Action string `json:"action"` // "accept" or "ignore"
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的请求体"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(body.Action))
		if act != "accept" && act != "ignore" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "action 必须为 accept 或 ignore"})
			return
		}
		cCtx, cCancel := context.WithTimeout(ctx, 10*time.Second)
		defer cCancel()
		if _, err := eng.ResolvePendingCrewConfirm(cCtx, body.GameID, act == "accept"); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"status": eng.Snapshot(),
			"damage": eng.Damage().Snapshot(),
		})
	})
	mux.HandleFunc("/api/crew/dismiss-solo-notice", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		eng.DismissSoloSkipNotice()
		writeJSON(w, http.StatusOK, eng.Snapshot())
	})
	mux.HandleFunc("/api/crew/accept-solo", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if rejectIfOfflineReadOnly(w) {
			return
		}
		var body struct {
			GameID string `json:"gameId"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body)
		}
		aCtx, aCancel := context.WithTimeout(ctx, 10*time.Second)
		defer aCancel()
		if _, err := eng.AcceptLastSoloSkip(aCtx, body.GameID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"status": eng.Snapshot(),
			"damage": eng.Damage().Snapshot(),
		})
	})

	return withLocalSecurityGuard(mux, actualPort)
}

func main() {
	var (
		flagURI          = flag.String("uri", "", "hexaram://connect?server=...&room=...&pin=... URI")
		flagServer       = flag.String("server", "", "Cloud sync server URL (default https://hd.thewzy.com)")
		flagRoom         = flag.String("room", "", "Cloud room code")
		flagPin          = flag.String("pin", "", "Optional room PIN")
		flagDemo         = flag.Bool("demo", false, "Launch with built-in 5-player 2+2+1 showcase data")
		flagDemo22       = flag.Bool("demo-22", false, "Launch with built-in 2+2 + independent side-hook showcase data")
		flagDemoSolo     = flag.Bool("demo-solo", false, "Launch with built-in 4-player solo (+1 excluded stranger) showcase data")
		flagDemo10       = flag.Bool("demo-10", false, "Launch with built-in 10-player custom match showcase data")
		flagVoteDemo     = flag.Bool("vote-demo", false, "Pre-open an active >2/3 multiplier vote in the bottom drawer")
		flagLight        = flag.Bool("light", false, "Start UI in warm parchment Light theme")
		flagTab          = flag.Int("tab", -1, "Initial UI tab (0=对局, 1=结算, 2=总榜)")
		flagBackdropMode = flag.Int("backdrop-mode", -1, "Initial backdrop mode (0=柔和氛围, 1=清晰原画, 2=纯色极简)")
		flagDemoPush     = flag.Bool("demo-push", false, "Run end-to-end cloud demo push and exit")
		flagHeadless     = flag.Bool("headless", false, "Run without launching UI window or HUD")
		flagHUD          = flag.Bool("hud", false, "Show native always-on-top HUD overlay on startup")
		flagRelaunch     = flag.Bool("relaunch", false, "Internal flag: skip single-instance handoff when relaunching elevated or updated")
		flagWaitUIRec    = flag.Bool("wait-ui-reconnect", false, "Internal flag: wait briefly for an existing UI window to reload before opening a new window")
		flagSilentRel    = flag.Bool("silent-relaunch", false, "Internal flag: stay quietly in system tray after background idle auto-update")
		flagUpdateURL    = flag.String("update-url", "", "Advanced: override update server origin (origin-pinned)")
		flagNoAutoUpdate = flag.Bool("no-auto-update", false, "Disable automatic background update checks")
		flagRegProto     = flag.Bool("register-protocol", false, "Register hexaram:// protocol in HKCU and exit")
		flagPort         = flag.Int("port", 24680, "Preferred local control panel loopback port")
		flagDataDir      = flag.String("data-dir", "", "Advanced: keep settings and tonight's session in this folder instead of %LOCALAPPDATA%\\HexAramAssistant")
		flagVersion      = flag.Bool("version", false, "Print version and exit")
	)
	flag.Parse()

	if *flagVersion {
		fmt.Printf("HexAramAssistant v%s (%s/%s)\n", engine.AppVersion, runtime.GOOS, runtime.GOARCH)
		return
	}

	rawURI := strings.TrimSpace(*flagURI)
	if rawURI == "" && flag.NArg() > 0 {
		firstArg := strings.TrimSpace(flag.Arg(0))
		if strings.HasPrefix(strings.ToLower(firstArg), "hexaram://") {
			rawURI = firstArg
		}
	}

	if *flagRegProto {
		if err := registry.RegisterHexAramProtocol(""); err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 注册 hexaram:// 协议失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("[OK] 已成功注册 hexaram:// 自定义协议（无需管理员权限）")
		return
	}

	// Parse initial connection info from URI or CLI flags
	initServer := strings.TrimSpace(*flagServer)
	initRoom := strings.TrimSpace(*flagRoom)
	initPin := strings.TrimSpace(*flagPin)
	if rawURI != "" {
		if params, err := protocol.ParseHexAramURI(rawURI); err == nil {
			if params.Server != "" {
				initServer = params.Server
			}
			if params.RoomCode != "" {
				initRoom = params.RoomCode
			}
			if params.Pin != "" {
				initPin = params.Pin
			}
		}
	}

	// CLI demo-push mode (headless E2E test & verification)
	if *flagDemoPush {
		eng := engine.New(engine.Options{
			ConfigDir:     strings.TrimSpace(*flagDataDir),
			InitialServer: initServer,
			InitialRoom:   initRoom,
			InitialPin:    initPin,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := eng.BindRoom(ctx, initServer, initRoom, initPin, nil); err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 校验房间失败: %v\n", err)
			os.Exit(1)
		}
		ing, err := eng.RunDemoSimulation(ctx, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 全链路演示推送失败: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(map[string]any{
			"ok":          true,
			"roomCode":    eng.Snapshot().RoomCode,
			"serverUrl":   eng.Snapshot().ServerURL,
			"gameId":      ing.GameID,
			"playerCount": len(ing.Players),
			"topDamage":   ing.Players[0].Damage,
			"bannedCount": len(ing.BannedAugmentsDetected),
		}, "", "  ")
		fmt.Println(string(out))
		return
	}

	querySuffix := buildUIQuery(*flagLight, *flagTab, *flagBackdropMode)
	isDemoLaunch := *flagDemo || *flagDemo22 || *flagDemoSolo || *flagDemo10

	// Single-instance handoff when user clicks hexaram:// link or reopens app normally
	if !*flagHeadless && !*flagRelaunch && !isDemoLaunch && tryHandoffToRunningInstance(strings.TrimSpace(*flagDataDir), rawURI, initServer, initRoom, initPin, *flagHUD, querySuffix) {
		return
	}

	// Silently register hexaram:// URI protocol under HKCU on Windows startup
	// (not for --headless runs, which must leave no trace on the system).
	protoOK := false
	if !*flagHeadless {
		if err := registry.RegisterHexAramProtocol(""); err == nil {
			protoOK = true
		}
	}

	hudCtrl := hud.NewController()
	if !*flagHeadless {
		hudCtrl.Start(*flagHUD)
		defer hudCtrl.Close()
	}

	disableAutoUpd := *flagNoAutoUpdate || isDemoLaunch || (*flagHeadless && strings.TrimSpace(*flagUpdateURL) == "")
	eng := engine.New(engine.Options{
		HUDController:     hudCtrl,
		ConfigDir:         strings.TrimSpace(*flagDataDir),
		InitialServer:     initServer,
		InitialRoom:       initRoom,
		InitialPin:        initPin,
		UpdateServerURL:   strings.TrimSpace(*flagUpdateURL),
		DisableAutoUpdate: disableAutoUpd,
	})
	defer eng.Close()
	if protoOK {
		eng.SetProtocolRegistered(true)
	}

	if *flagDemo10 {
		_ = eng.Damage().LoadDemoPreset("10p")
	} else if *flagDemo22 {
		_ = eng.Damage().LoadDemoPreset("2+2")
	} else if *flagDemoSolo {
		_ = eng.Damage().LoadDemoPreset("solo")
	} else if *flagDemo {
		_ = eng.Damage().LoadDemoPreset("5p")
	}
	if *flagVoteDemo {
		eng.Damage().OpenDemoVote()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Bind local control HTTP server strictly on 127.0.0.1
	var ln net.Listener
	var err error
	maxBindTries := 1
	if *flagRelaunch {
		maxBindTries = 60
	}
	for i := 0; i < maxBindTries; i++ {
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *flagPort))
		if err == nil {
			break
		}
		if i < maxBindTries-1 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 无法监听本机控制端口: %v\n", err)
			os.Exit(1)
		}
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port

	if !*flagHeadless {
		metaBytes, _ := json.Marshal(runtimeMeta{Port: actualPort, PID: os.Getpid()})
		_ = damage.AtomicWriteFile(runtimeMetaPath(strings.TrimSpace(*flagDataDir)), metaBytes, 0o600)
		defer removeRuntimeMetaIfOwned(strings.TrimSpace(*flagDataDir))
	}

	relaunchCfg := relaunchOptions{
		Headless:     *flagHeadless,
		DataDir:      strings.TrimSpace(*flagDataDir),
		UpdateURL:    strings.TrimSpace(*flagUpdateURL),
		NoAutoUpdate: *flagNoAutoUpdate,
	}
	var relaunching atomic.Bool
	var uiConnected atomic.Bool
	srv := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
		Handler: buildHandlerWithOptions(
			ctx,
			eng,
			actualPort,
			cancel,
			func() { uiConnected.Store(true) },
			relaunchCfg,
			func() { relaunching.Store(true) },
		),
	}
	go func() {
		_ = srv.Serve(ln)
	}()

	uiURL := fmt.Sprintf("http://127.0.0.1:%d/%s", actualPort, querySuffix)
	fmt.Printf("HexAramAssistant v%s running at %s\n", engine.AppVersion, uiURL)

	var tr *tray.Tray
	if !*flagHeadless {
		trimmedDataDir := strings.TrimSpace(*flagDataDir)
		tr = tray.Start(tray.Callbacks{
			OnOpenUI: func() { openAppWindow(uiURL, trimmedDataDir) },
			OnBalloonClick: func() {
				if eng.Updater().Snapshot().UpdateAvailable {
					openAppWindow(appendQueryParam(uiURL, "update", "1"), trimmedDataDir)
					return
				}
				openAppWindow(uiURL, trimmedDataDir)
			},
			OnToggleHUD: func() { eng.ToggleHUD() },
			OnCheckUpdate: func() {
				go func() {
					cCtx, cCancel := context.WithTimeout(ctx, 25*time.Second)
					defer cCancel()
					snap := eng.Updater().CheckNow(cCtx)
					if snap.UpdateAvailable && snap.LatestVersion != "" {
						openAppWindow(appendQueryParam(uiURL, "update", "1"), trimmedDataDir)
					} else if snap.Phase == updater.PhaseError {
						if tr != nil {
							msg := snap.Error
							if msg == "" {
								msg = "请检查网络连接后重试。"
							}
							tr.ShowBalloon("检查更新失败", msg)
						}
					} else if tr != nil {
						tr.ShowBalloon(
							fmt.Sprintf("当前已是最新版本 v%s", snap.CurrentVersion),
							"后续发布新版本会自动提醒并支持一键热更新。",
						)
					}
				}()
			},
			OnQuit: func() { cancel() },
		})
		defer tr.Close()
		if *flagSilentRel {
			if justFrom := eng.Updater().Snapshot().JustUpdatedFrom; justFrom != "" && tr != nil {
				tr.ShowBalloon(
					fmt.Sprintf("海克斯助手已自动更新至 v%s", engine.AppVersion),
					fmt.Sprintf("已从 v%s 完成校验并静默重启，左键托盘图标随时打开控制台。", justFrom),
				)
			}
		} else if *flagWaitUIRec {
			go func() {
				deadline := time.Now().Add(4000 * time.Millisecond)
				for time.Now().Before(deadline) {
					if uiConnected.Load() {
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(100 * time.Millisecond):
					}
				}
				if !uiConnected.Load() && ctx.Err() == nil {
					openAppWindow(uiURL, trimmedDataDir)
				}
			}()
		} else {
			openAppWindow(uiURL, trimmedDataDir)
		}
	}

	// Wire updater lifecycle hooks now that actualPort and tray are ready, then start background loops.
	eng.Updater().SetLifecycleHooks(
		func(newExePath string, reopenWindow bool) error {
			args := buildRelaunchArgs(eng, actualPort, relaunchCfg, reopenWindow, true)
			return updater.LaunchNewInstance(newExePath, args)
		},
		func() {
			relaunching.Store(true)
			cancel()
		},
		func(snap updater.UpdateSnapshot) {
			if tr != nil && snap.UpdateAvailable && snap.LatestVersion != "" {
				msg := snap.Highlights
				if msg == "" {
					msg = "点击此通知打开控制台，一键自动更新并重启。"
				}
				tr.ShowBalloon(fmt.Sprintf("海克斯助手新版本 v%s 已发布", snap.LatestVersion), msg)
			}
		},
		nil,
	)

	go eng.Run(ctx)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sigCh:
	case <-ctx.Done():
	}

	cancel() // ends open /api/events streams so Shutdown does not wait on them
	if !relaunching.Load() {
		eng.NotifyShutdownDisconnect()
	}
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutCancel()
	_ = srv.Shutdown(shutCtx)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
