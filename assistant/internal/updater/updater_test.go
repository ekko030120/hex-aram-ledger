package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeFakePE(tag string, padBytes int) ([]byte, string) {
	buf := bytes.NewBuffer(nil)
	buf.WriteString("MZ") // Windows PE magic bytes
	buf.WriteString("HEX_TEST_PE_" + tag + "_")
	if padBytes > buf.Len() {
		buf.Write(bytes.Repeat([]byte("A"), padBytes-buf.Len()))
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestSemverCompareAndNormalize(t *testing.T) {
	cases := []struct {
		latest, current string
		wantNewer       bool
	}{
		{"2.2.1", "2.2.0", true},
		{"v2.10.0", "2.2.0", true},
		{"3.0.0", "2.9.9", true},
		{"2.2.0", "2.2.0-rc.1", true},
		{"2.2.0-rc.2", "2.2.0-rc.1", true},
		{"2.2.0", "2.2.0", false},
		{"2.1.9", "2.2.0", false},
		{"2.2.0-beta.1", "2.2.0", false},
		{"invalid", "2.2.0", false},
		{"", "2.2.0", false},
	}
	for _, tc := range cases {
		if got := IsNewerVersion(tc.latest, tc.current); got != tc.wantNewer {
			t.Fatalf("IsNewerVersion(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.wantNewer)
		}
	}
	if got := NormalizeVersion(" v2.3.4+build.9 "); got != "2.3.4" {
		t.Fatalf("NormalizeVersion got %q, want 2.3.4", got)
	}
}

func TestRejectsCorruptSHA256NonPEAndUntrustedRedirect(t *testing.T) {
	workDir := t.TempDir()
	exePath := filepath.Join(workDir, "HexAramAssistant.exe")
	origBytes, _ := makeFakePE("v2.2.0", 2048)
	if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	// Case 1: SHA-256 mismatch
	goodBytes, goodSHA := makeFakePE("v2.3.0", 2048)
	corruptBytes, _ := makeFakePE("v2.3.0-corrupt", 2048)

	mode := "corrupt_sha"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/release":
			w.Header().Set("Content-Type", "application/json")
			switch mode {
			case "corrupt_sha":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"desktop": map[string]any{
						"available":   true,
						"version":     "2.3.0",
						"size":        len(goodBytes),
						"sha256":      goodSHA,
						"downloadUrl": srv.URL + "/downloads/HexAramAssistant.exe",
					},
				})
			case "html_502":
				htmlBody := bytes.Repeat([]byte("<html>502 Bad Gateway</html>"), 100)
				sum := sha256.Sum256(htmlBody)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"desktop": map[string]any{
						"available":   true,
						"version":     "2.3.0",
						"size":        len(htmlBody),
						"sha256":      hex.EncodeToString(sum[:]),
						"downloadUrl": srv.URL + "/downloads/html",
					},
				})
			case "untrusted_host":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"desktop": map[string]any{
						"available":   true,
						"version":     "2.3.0",
						"size":        len(goodBytes),
						"sha256":      goodSHA,
						"downloadUrl": "https://evil.attacker.example/HexAramAssistant.exe",
					},
				})
			case "untrusted_redirect":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"desktop": map[string]any{
						"available":   true,
						"version":     "2.3.0",
						"size":        len(goodBytes),
						"sha256":      goodSHA,
						"downloadUrl": srv.URL + "/downloads/redir",
					},
				})
			}
		case "/downloads/HexAramAssistant.exe":
			_, _ = w.Write(corruptBytes)
		case "/downloads/html":
			_, _ = w.Write(bytes.Repeat([]byte("<html>502 Bad Gateway</html>"), 100))
		case "/downloads/redir":
			http.Redirect(w, r, "https://evil.attacker.example/payload.exe", http.StatusFound)
		}
	}))
	defer srv.Close()

	newMgr := func() *Manager {
		return New(Options{
			CurrentVersion:  "2.2.0",
			ExePath:         exePath,
			DataDir:         t.TempDir(),
			CustomServerURL: srv.URL,
			MinBinarySize:   512,
		})
	}

	// 1. Corrupt SHA-256 rejected
	m1 := newMgr()
	if snap := m1.CheckNow(context.Background()); !snap.UpdateAvailable {
		t.Fatalf("expected update available, got %+v", snap)
	}
	if _, err := m1.ApplySync(context.Background(), false); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 verification error, got %v", err)
	}
	if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, origBytes) {
		t.Fatal("original executable was modified after SHA-256 failure")
	}

	// 2. Non-PE HTML content rejected even when SHA-256 matches
	mode = "html_502"
	m2 := newMgr()
	m2.CheckNow(context.Background())
	if _, err := m2.ApplySync(context.Background(), false); err == nil || !strings.Contains(err.Error(), "MZ") {
		t.Fatalf("expected MZ PE header error, got %v", err)
	}

	// 3. Untrusted third-party download URL rejected during check
	mode = "untrusted_host"
	m3 := newMgr()
	if snap := m3.CheckNow(context.Background()); snap.UpdateAvailable || snap.Phase != PhaseError {
		t.Fatalf("expected untrusted host to fail check, got %+v", snap)
	}

	// 4. Untrusted redirect blocked during download
	mode = "untrusted_redirect"
	m4 := newMgr()
	m4.CheckNow(context.Background())
	if _, err := m4.ApplySync(context.Background(), false); err == nil || !strings.Contains(err.Error(), "不受信任") {
		t.Fatalf("expected untrusted redirect rejection, got %v", err)
	}
}

func TestFallbackMirrorSwapChineseSpacePathAndSafeCleanup(t *testing.T) {
	// Include Chinese characters, spaces, and parentheses in the executable path!
	cnDir := filepath.Join(t.TempDir(), "海克斯 测试 (桌面 助手)")
	if err := os.MkdirAll(cnDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(cnDir, "HexAramAssistant.exe")
	unrelatedFile := filepath.Join(cnDir, "用户笔记.txt")
	dataDir := filepath.Join(t.TempDir(), "数据 目录")

	origBytes, _ := makeFakePE("v2.2.0", 2048)
	newBytes, newSHA := makeFakePE("v2.3.0", 4096)
	if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unrelatedFile, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	var primaryHits, mirrorHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/release":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"desktop": map[string]any{
					"available":   true,
					"version":     "2.3.0",
					"size":        len(newBytes),
					"sha256":      newSHA,
					"highlights":  "支持更快的更新通道",
					"notes":       []string{"新增自动更新", "修复路径兼容"},
					"downloadUrl": srv.URL + "/downloads/primary.exe",
					"mirrors":     []string{srv.URL + "/downloads/mirror.exe"},
				},
			})
		case "/downloads/primary.exe":
			primaryHits.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
		case "/downloads/mirror.exe":
			mirrorHits.Add(1)
			_, _ = w.Write(newBytes)
		}
	}))
	defer srv.Close()

	var relaunchedPath string
	var shutdownCalled bool
	mgr := New(Options{
		CurrentVersion:  "2.2.0",
		ExePath:         exePath,
		DataDir:         dataDir,
		CustomServerURL: srv.URL,
		AutoCheck:       true,
		MinBinarySize:   512,
		OnRelaunch: func(p string, reopen bool) error {
			relaunchedPath = p
			return nil
		},
		OnShutdown: func() {
			shutdownCalled = true
		},
	})

	checkSnap := mgr.CheckNow(context.Background())
	if !checkSnap.UpdateAvailable || checkSnap.LatestVersion != "2.3.0" {
		t.Fatalf("unexpected check snapshot: %+v", checkSnap)
	}

	applySnap, err := mgr.ApplySync(context.Background(), false)
	if err != nil {
		t.Fatalf("ApplySync failed: %v", err)
	}
	if applySnap.Phase != PhaseRestarting || relaunchedPath != exePath || !shutdownCalled {
		t.Fatalf("unexpected apply outcome: phase=%s relaunch=%q shutdown=%v", applySnap.Phase, relaunchedPath, shutdownCalled)
	}
	if primaryHits.Load() != 1 || mirrorHits.Load() != 1 {
		t.Fatalf("expected 1 primary + 1 mirror hit, got %d / %d", primaryHits.Load(), mirrorHits.Load())
	}

	// Verify new binary bytes on disk
	gotBytes, err := os.ReadFile(exePath)
	if err != nil || !bytes.Equal(gotBytes, newBytes) {
		t.Fatalf("replaced binary mismatch (err=%v len=%d want=%d)", err, len(gotBytes), len(newBytes))
	}

	// Simulate next startup of v2.3.0: loads post-update marker & cleans up .old backup safely
	nextMgr := New(Options{
		CurrentVersion:  "2.3.0",
		ExePath:         exePath,
		DataDir:         dataDir,
		CustomServerURL: srv.URL,
		MinBinarySize:   512,
	})
	nextSnap := nextMgr.Snapshot()
	if nextSnap.JustUpdatedFrom != "2.2.0" || len(nextSnap.JustUpdatedNotes) != 2 {
		t.Fatalf("expected post-update confirmation from 2.2.0, got %+v", nextSnap)
	}
	if rem := CleanupOldBinaries(exePath, dataDir); rem != 0 {
		t.Fatalf("expected 0 remaining old backups, got %d", rem)
	}
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected .old backup removed, got err=%v", err)
	}
	if content, err := os.ReadFile(unrelatedFile); err != nil || string(content) != "keep me" {
		t.Fatalf("unrelated user file must never be touched: err=%v content=%q", err, string(content))
	}

	// Acknowledging post-update banner clears marker cleanly
	acked := nextMgr.AckJustUpdated()
	if acked.JustUpdatedFrom != "" || LoadAppliedMarker(dataDir) != nil {
		t.Fatalf("expected marker cleared after AckJustUpdated, got %+v", acked)
	}
}

func TestRollbackOnRelaunchFailure(t *testing.T) {
	dir := t.TempDir()
	dataDir := t.TempDir()
	exePath := filepath.Join(dir, "HexAramAssistant.exe")
	origBytes, _ := makeFakePE("v2.2.0", 2048)
	newBytes, newSHA := makeFakePE("v2.3.0", 3072)
	if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/release" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"desktop": map[string]any{
					"available":   true,
					"version":     "2.3.0",
					"size":        len(newBytes),
					"sha256":      newSHA,
					"downloadUrl": srv.URL + "/downloads/HexAramAssistant.exe",
				},
			})
			return
		}
		_, _ = w.Write(newBytes)
	}))
	defer srv.Close()

	shutdownCalled := false
	mgr := New(Options{
		CurrentVersion:  "2.2.0",
		ExePath:         exePath,
		DataDir:         dataDir,
		CustomServerURL: srv.URL,
		MinBinarySize:   512,
		OnRelaunch: func(string, bool) error {
			return errors.New("simulated AV block on CreateProcess")
		},
		OnShutdown: func() {
			shutdownCalled = true
		},
	})

	mgr.CheckNow(context.Background())
	snap, err := mgr.ApplySync(context.Background(), false)
	if err == nil || snap.Phase != PhaseError || shutdownCalled {
		t.Fatalf("expected error + rollback without shutdown, got err=%v phase=%s shutdown=%v", err, snap.Phase, shutdownCalled)
	}
	if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, origBytes) {
		t.Fatal("executable was NOT rolled back to original bytes after relaunch failure")
	}
	if LoadAppliedMarker(dataDir) != nil {
		t.Fatal("applied marker must be cleared on rollback")
	}
}

func TestAutoInstallDefersInGameAndTriggersWhenIdle(t *testing.T) {
	dir := t.TempDir()
	dataDir := t.TempDir()
	exePath := filepath.Join(dir, "HexAramAssistant.exe")
	origBytes, _ := makeFakePE("v2.2.0", 2048)
	newBytes, newSHA := makeFakePE("v2.3.0", 3072)
	if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/release" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"desktop": map[string]any{
					"available":   true,
					"version":     "2.3.0",
					"size":        len(newBytes),
					"sha256":      newSHA,
					"downloadUrl": srv.URL + "/downloads/HexAramAssistant.exe",
				},
			})
			return
		}
		_, _ = w.Write(newBytes)
	}))
	defer srv.Close()

	var isIdle atomic.Bool
	relaunchDone := make(chan struct{}, 1)
	mgr := New(Options{
		CurrentVersion:  "2.2.0",
		ExePath:         exePath,
		DataDir:         dataDir,
		CustomServerURL: srv.URL,
		AutoCheck:       true,
		AutoInstall:     true,
		MinBinarySize:   512,
		CanAutoInstall:  func() bool { return isIdle.Load() },
		OnRelaunch: func(string, bool) error {
			relaunchDone <- struct{}{}
			return nil
		},
	})

	mgr.CheckNow(context.Background())

	// While in-game (not idle), TryAutoInstallIfIdle MUST defer and leave binary untouched
	mgr.TryAutoInstallIfIdle()
	if snap := mgr.Snapshot(); snap.Phase != PhaseDeferred {
		t.Fatalf("expected deferred phase while in-game, got %q", snap.Phase)
	}
	if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, origBytes) {
		t.Fatal("binary should not be replaced while in-game")
	}

	// Once match ends (idle), TryAutoInstallIfIdle automatically updates!
	isIdle.Store(true)
	mgr.TryAutoInstallIfIdle()
	select {
	case <-relaunchDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for idle auto-install; state=%+v", mgr.Snapshot())
	}
	if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, newBytes) {
		t.Fatal("expected binary updated once idle")
	}
}

func TestGitHubFallbackWithDeadFirstMirrorAndShaVerification(t *testing.T) {
	dir := t.TempDir()
	dataDir := t.TempDir()
	exePath := filepath.Join(dir, "HexAramAssistant.exe")
	origBytes, _ := makeFakePE("v2.2.0", 2048)
	newBytes, newSHA := makeFakePE("v2.3.0", 3072)
	if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	// Official server returns 503 (down) -> must fall back to GitHub Releases API
	officialSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer officialSrv.Close()

	var deadHits, goodShaHits, mirrorShaHits, goodBinHits atomic.Int32
	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/ekko030120/hex-aram-ledger/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v2.3.0",
				"name":         "v2.3.0 自动更新测试",
				"body":         "- 新增线路容错\n- 修复镜像超时",
				"html_url":     "https://github.com/ekko030120/hex-aram-ledger/releases/tag/v2.3.0",
				"published_at": "2026-12-15T12:00:00Z",
				"assets": []map[string]any{
					{
						"name":                 "HexAramAssistant.exe",
						"size":                 len(newBytes),
						"browser_download_url": "/asset/HexAramAssistant.exe",
					},
					{
						"name":                 "HexAramAssistant.exe.sha256",
						"size":                 87,
						"browser_download_url": ghSrv.URL + "/asset/HexAramAssistant.exe.sha256", // direct GitHub URL
					},
				},
			})
		case "/dead/asset/HexAramAssistant.exe":
			deadHits.Add(1)
			w.WriteHeader(http.StatusBadGateway)
		case "/asset/HexAramAssistant.exe.sha256":
			goodShaHits.Add(1)
			_, _ = w.Write([]byte(newSHA + "  HexAramAssistant.exe\n"))
		case "/dead/asset/HexAramAssistant.exe.sha256", "/good/asset/HexAramAssistant.exe.sha256":
			mirrorShaHits.Add(1) // the checksum must never be taken from a mirror
			w.WriteHeader(http.StatusTeapot)
		case "/good/asset/HexAramAssistant.exe":
			goodBinHits.Add(1)
			_, _ = w.Write(newBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghSrv.Close()

	mgr := New(Options{
		CurrentVersion: "2.2.0",
		ExePath:        exePath,
		DataDir:        dataDir,
		MinBinarySize:  512,
		OnRelaunch:     func(string, bool) error { return nil },
	})
	mgr.officialBaseURL = officialSrv.URL
	mgr.githubAPIBase = ghSrv.URL
	mgr.githubMirrorPrefixes = []string{ghSrv.URL + "/dead", ghSrv.URL + "/good"}
	mgr.extraTrustedHosts = map[string]bool{
		strings.ToLower(strings.TrimPrefix(ghSrv.URL, "http://")): true,
	}

	snap := mgr.CheckNow(context.Background())
	if !snap.UpdateAvailable || snap.LatestVersion != "2.3.0" || snap.Source != "github" || snap.SHA256 != newSHA {
		t.Fatalf("expected GitHub fallback candidate v2.3.0, got %+v", snap)
	}
	if len(snap.Notes) != 2 {
		t.Fatalf("expected 2 bullet notes parsed from GitHub body, got %v", snap.Notes)
	}

	applySnap, err := mgr.ApplySync(context.Background(), false)
	if err != nil || applySnap.Phase != PhaseRestarting {
		t.Fatalf("ApplySync via GitHub fallback failed: err=%v snap=%+v", err, applySnap)
	}
	if deadHits.Load() < 1 || goodShaHits.Load() != 1 || goodBinHits.Load() != 1 || mirrorShaHits.Load() != 0 {
		t.Fatalf("expected direct checksum + dead mirror failover to good mirror, got dead=%d sha=%d mirrorSha=%d bin=%d",
			deadHits.Load(), goodShaHits.Load(), mirrorShaHits.Load(), goodBinHits.Load())
	}
	if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, newBytes) {
		t.Fatal("expected binary swapped from GitHub fallback")
	}
}

func TestAutoInstallCooldownRetriesAfterTransientError(t *testing.T) {
	dir := t.TempDir()
	dataDir := t.TempDir()
	exePath := filepath.Join(dir, "HexAramAssistant.exe")
	origBytes, _ := makeFakePE("v2.2.0", 2048)
	newBytes, newSHA := makeFakePE("v2.3.0", 3072)
	if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	var failFirst atomic.Bool
	failFirst.Store(true)
	var dlHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/release" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"desktop": map[string]any{
					"available":   true,
					"version":     "2.3.0",
					"size":        len(newBytes),
					"sha256":      newSHA,
					"downloadUrl": srv.URL + "/downloads/HexAramAssistant.exe",
				},
			})
			return
		}
		dlHits.Add(1)
		if failFirst.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(newBytes)
	}))
	defer srv.Close()

	relaunchDone := make(chan struct{}, 1)
	mgr := New(Options{
		CurrentVersion:  "2.2.0",
		ExePath:         exePath,
		DataDir:         dataDir,
		CustomServerURL: srv.URL,
		AutoCheck:       true,
		AutoInstall:     true,
		MinBinarySize:   512,
		CanAutoInstall:  func() bool { return true },
		OnRelaunch: func(string, bool) error {
			relaunchDone <- struct{}{}
			return nil
		},
	})
	mgr.autoRetryCooldown = 80 * time.Millisecond

	mgr.CheckNow(context.Background())

	// First attempt hits transient HTTP 500 -> enters PhaseError
	mgr.TryAutoInstallIfIdle()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Snapshot().Phase == PhaseError {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.Snapshot().Phase != PhaseError || dlHits.Load() != 1 {
		t.Fatalf("expected first auto-install to fail once, phase=%s hits=%d", mgr.Snapshot().Phase, dlHits.Load())
	}

	// Immediate retry within cooldown MUST be suppressed (no retry storm)
	mgr.TryAutoInstallIfIdle()
	time.Sleep(20 * time.Millisecond)
	if dlHits.Load() != 1 {
		t.Fatalf("expected cooldown to prevent immediate retry, hits=%d", dlHits.Load())
	}

	// After cooldown expires and network recovers, TryAutoInstallIfIdle succeeds!
	failFirst.Store(false)
	time.Sleep(90 * time.Millisecond)
	mgr.TryAutoInstallIfIdle()
	select {
	case <-relaunchDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected auto-install to retry and succeed after cooldown, snap=%+v", mgr.Snapshot())
	}
	if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, newBytes) {
		t.Fatal("expected binary updated on retry after cooldown")
	}
}

func TestOfficialMirrorURLsDoNotGetMutatedWithQueryParams(t *testing.T) {
	_, goodSHA := makeFakePE("v2.3.0", 2048)
	mirrorURL := "https://gh-proxy.com/https://github.com/ekko030120/hex-aram-ledger/releases/download/v2.3.0/HexAramAssistant.exe"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"desktop": map[string]any{
				"available": true,
				"version":   "2.3.0",
				"size":      2048,
				"sha256":    goodSHA,
				"url":       "/downloads/HexAramAssistant.exe",
				"mirrors":   []string{mirrorURL},
			},
		})
	}))
	defer srv.Close()

	mgr := New(Options{
		CurrentVersion: "2.2.0",
		ExePath:        filepath.Join(t.TempDir(), "HexAramAssistant.exe"),
		DataDir:        t.TempDir(),
	})
	mgr.officialBaseURL = srv.URL
	mgr.extraTrustedHosts = map[string]bool{
		strings.ToLower(strings.TrimPrefix(srv.URL, "http://")): true,
	}

	cand, err := mgr.fetchOfficialRelease(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(cand.downloadURLs) != 2 {
		t.Fatalf("expected 2 download URLs, got %v", cand.downloadURLs)
	}
	if !strings.Contains(cand.downloadURLs[0], "?v="+goodSHA[:12]) {
		t.Fatalf("expected same-origin URL to be cache-busted, got %q", cand.downloadURLs[0])
	}
	if cand.downloadURLs[1] != mirrorURL {
		t.Fatalf("external mirror URL must NOT be mutated with ?v=, got %q", cand.downloadURLs[1])
	}
}

// A third-party mirror that serves a forged binary together with a matching forged checksum must
// never be installed: the checksum is only trusted from GitHub itself (API digest or direct asset).
func TestGitHubFallbackNeverTrustsAChecksumFromAMirror(t *testing.T) {
	for _, withDigest := range []bool{false, true} {
		dir := t.TempDir()
		exePath := filepath.Join(dir, "HexAramAssistant.exe")
		origBytes, _ := makeFakePE("v2.2.0", 2048)
		realBytes, realSHA := makeFakePE("v2.3.0", 3072)
		evilBytes, evilSHA := makeFakePE("evil", 3072)
		if err := os.WriteFile(exePath, origBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		officialSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))

		var mirrorShaHits atomic.Int32
		ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/ekko030120/hex-aram-ledger/releases/latest":
				exe := map[string]any{"name": "HexAramAssistant.exe", "size": len(realBytes), "browser_download_url": "/asset/HexAramAssistant.exe"}
				if withDigest {
					exe["digest"] = "sha256:" + realSHA
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v2.3.0",
					"assets": []map[string]any{exe,
						{"name": "HexAramAssistant.exe.sha256", "browser_download_url": "/asset/HexAramAssistant.exe.sha256"}},
				})
			case "/evil/asset/HexAramAssistant.exe.sha256":
				mirrorShaHits.Add(1)
				_, _ = w.Write([]byte(evilSHA + "  HexAramAssistant.exe\n"))
			case "/evil/asset/HexAramAssistant.exe":
				_, _ = w.Write(evilBytes)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))

		mgr := New(Options{CurrentVersion: "2.2.0", ExePath: exePath, DataDir: t.TempDir(), MinBinarySize: 512,
			OnRelaunch: func(string, bool) error { return nil }})
		mgr.officialBaseURL = officialSrv.URL
		mgr.githubAPIBase = ghSrv.URL
		mgr.githubMirrorPrefixes = []string{ghSrv.URL + "/evil"}
		mgr.extraTrustedHosts = map[string]bool{strings.ToLower(strings.TrimPrefix(ghSrv.URL, "http://")): true}

		snap := mgr.CheckNow(context.Background())
		if mirrorShaHits.Load() != 0 {
			t.Fatalf("digest=%v: checksum was requested from a mirror", withDigest)
		}
		if !withDigest {
			// No checksum from GitHub itself -> no GitHub update at all
			if snap.UpdateAvailable {
				t.Fatalf("update offered without a trusted checksum: %+v", snap)
			}
		} else {
			if !snap.UpdateAvailable || snap.SHA256 != realSHA {
				t.Fatalf("expected the API digest to be used, got %+v", snap)
			}
			// The mirror's forged binary fails verification against the GitHub digest
			if _, err := mgr.ApplySync(context.Background(), false); err == nil {
				t.Fatal("forged binary from a mirror must be rejected")
			}
		}
		if cur, _ := os.ReadFile(exePath); !bytes.Equal(cur, origBytes) {
			t.Fatalf("digest=%v: the installed program was replaced", withDigest)
		}
		officialSrv.Close()
		ghSrv.Close()
	}
}

func TestReleaseNoticeParsingAndExpiryFiltering(t *testing.T) {
	_, goodSHA := makeFakePE("v2.5.0", 2048)
	var mode string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/release" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		payload := map[string]any{
			"ok": true,
			"desktop": map[string]any{
				"available":   true,
				"version":     "2.5.0",
				"size":        2048,
				"sha256":      goodSHA,
				"downloadUrl": srv.URL + "/downloads/HexAramAssistant.exe",
			},
		}
		switch mode {
		case "info":
			payload["notice"] = map[string]any{
				"id":        "notice-info-1",
				"level":     "info",
				"title":     "功能说明",
				"body":      "仅展示在管理抽屉顶部轻卡片",
				"expiresAt": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
			}
		case "important":
			payload["notice"] = map[string]any{
				"id":        "notice-imp-1",
				"level":     "important",
				"title":     "重要维护提醒",
				"body":      "今晚 03:00 维护 5 分钟",
				"expiresAt": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
			}
		case "expired":
			payload["notice"] = map[string]any{
				"id":        "notice-old-1",
				"level":     "important",
				"title":     "已过期公告",
				"body":      "不应再展示",
				"expiresAt": time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339),
			}
		case "malformed":
			payload["notice"] = map[string]any{
				"id":    "",
				"level": "important",
				"title": "缺少 ID",
				"body":  "应忽略",
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()

	mgr := New(Options{
		CurrentVersion:  "2.5.0",
		ExePath:         filepath.Join(t.TempDir(), "HexAramAssistant.exe"),
		DataDir:         t.TempDir(),
		CustomServerURL: srv.URL,
		MinBinarySize:   512,
	})

	mode = "none"
	if snap := mgr.CheckNow(context.Background()); snap.Notice != nil {
		t.Fatalf("expected nil notice when absent, got %+v", snap.Notice)
	}

	mode = "info"
	if snap := mgr.CheckNow(context.Background()); snap.Notice == nil || snap.Notice.ID != "notice-info-1" || snap.Notice.Level != "info" {
		t.Fatalf("expected active info notice, got %+v", snap.Notice)
	}

	mode = "important"
	if snap := mgr.CheckNow(context.Background()); snap.Notice == nil || snap.Notice.ID != "notice-imp-1" || snap.Notice.Level != "important" {
		t.Fatalf("expected active important notice, got %+v", snap.Notice)
	}

	mode = "expired"
	if snap := mgr.CheckNow(context.Background()); snap.Notice != nil {
		t.Fatalf("expected expired notice suppressed, got %+v", snap.Notice)
	}

	mode = "malformed"
	if snap := mgr.CheckNow(context.Background()); snap.Notice != nil {
		t.Fatalf("expected malformed notice without ID suppressed, got %+v", snap.Notice)
	}
}
