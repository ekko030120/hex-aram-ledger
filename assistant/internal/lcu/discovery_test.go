package lcu

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseLockfileAndCmdline(t *testing.T) {
	creds := ParseLockfileContent("LeagueClient:12345:54321:SecRet_Token-123=:https")
	if creds == nil || creds.Port != 54321 || creds.Password != "SecRet_Token-123=" || creds.PID != 12345 {
		t.Fatalf("unexpected lockfile creds: %+v", creds)
	}
	if ParseLockfileContent("") != nil {
		t.Fatal("empty lockfile should return nil")
	}

	// Multi-line command line must never mix port from process 1 with token from process 2
	multi := `LeagueClientUx.exe --app-port=11111
LeagueClientUx.exe --app-port="55220" --remoting-auth-token="AbC_123==" --app-pid=7788`
	c2 := ParseCommandLine(multi)
	if c2 == nil || c2.Port != 55220 || c2.Password != "AbC_123==" || c2.PID != 7788 {
		t.Fatalf("unexpected cmdline creds: %+v", c2)
	}
}

func TestDiscoverDistinguishesWeGameElevationRequired(t *testing.T) {
	// Scenario 1: WeGame 0-byte lockfile + LeagueClientUx.exe running elevated + empty cmdline
	res := Discover(DiscoverOptions{
		CandidatePaths: []string{`D:\WeGameApps\英雄联盟\LeagueClient\lockfile`},
		ReadFile: func(path string) ([]byte, error) {
			return []byte{}, nil // 0-byte WeGame lockfile
		},
		FindProcess:  func() ProcessInfo { return ProcessInfo{Found: true, PID: 9001} },
		QueryCmdLine: func() string { return "" },
		IsElevatedFn: func() bool { return false },
	})
	if res.Status != StatusElevationRequired {
		t.Fatalf("expected StatusElevationRequired, got %q (diags=%v)", res.Status, res.Diagnostics)
	}
	if !res.ProcessFound || res.ProcessPID != 9001 {
		t.Fatalf("expected process found PID 9001, got %+v", res)
	}

	// Scenario 2: Client not running at all -> MUST NOT invoke QueryCmdLine subprocesses!
	cmdCalled := false
	res2 := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\missing\lockfile`},
		ReadFile:       func(string) ([]byte, error) { return nil, errors.New("not found") },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: false} },
		QueryCmdLine: func() string {
			cmdCalled = true
			return ""
		},
		IsElevatedFn: func() bool { return false },
	})
	if res2.Status != StatusClientNotRunning {
		t.Fatalf("expected StatusClientNotRunning, got %q", res2.Status)
	}
	if cmdCalled {
		t.Fatal("QueryCmdLine should NOT be spawned when LeagueClientUx.exe is not running")
	}

	// Scenario 2b: Process running at medium integrity (cmdline readable), LCU still starting up (ProbeFn=false)
	// MUST NOT falsely report StatusElevationRequired!
	resBoot := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\missing\lockfile`},
		ReadFile:       func(string) ([]byte, error) { return nil, errors.New("not found") },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 3333} },
		QueryCmdLine:   func() string { return `LeagueClientUx.exe --app-port=33333 --remoting-auth-token=bootTok` },
		IsElevatedFn:   func() bool { return false },
		ProbeFn:        func(*Credentials) bool { return false },
	})
	if resBoot.Status != StatusClientNotRunning {
		t.Fatalf("expected StatusClientNotRunning while LCU boots with readable cmdline, got %q", resBoot.Status)
	}

	// Scenario 3: Stale lockfile rejected by ProbeFn -> falls back to live cmdline!
	res3 := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\stale\lockfile`},
		ReadFile:       func(string) ([]byte, error) { return []byte("LeagueClient:1:11111:oldtok:https"), nil },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 2222} },
		QueryCmdLine:   func() string { return `LeagueClientUx.exe --app-port=22222 --remoting-auth-token=freshTok` },
		IsElevatedFn:   func() bool { return false },
		ProbeFn:        func(c *Credentials) bool { return c.Port == 22222 },
	})
	if res3.Status != StatusConnected || res3.Creds == nil || res3.Creds.Port != 22222 || res3.Creds.Source != "process_cmdline" {
		t.Fatalf("expected cmdline fallback hit, got %+v", res3)
	}

	// Scenario 4: Multi-PID cmdlines where PID 1 is stale/unreachable and PID 2 is live -> MUST probe PID 2!
	res4 := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\missing\lockfile`},
		ReadFile:       func(string) ([]byte, error) { return nil, errors.New("not found") },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 1001} },
		QueryCmdLine: func() string {
			return "LeagueClientUx.exe --app-port=11111 --remoting-auth-token=staleTok --app-pid=1001\n" +
				"LeagueClientUx.exe --app-port=22222 --remoting-auth-token=liveTok --app-pid=2002"
		},
		IsElevatedFn: func() bool { return false },
		ProbeFn:      func(c *Credentials) bool { return c.Port == 22222 && c.Password == "liveTok" },
	})
	if res4.Status != StatusConnected || res4.Creds == nil || res4.Creds.Port != 22222 || res4.ProcessPID != 2002 {
		t.Fatalf("expected multi-PID fallback to connect to PID 2002 port 22222, got %+v", res4)
	}
}

func TestDiscoverUxLogNoUACPIDPreferenceTracingExclusionAnd64KBCap(t *testing.T) {
	logDir := t.TempDir()

	// 1. Tracing log (newest, even with matching PID) MUST be ignored
	tracingFile := filepath.Join(logDir, "2026-04-14T22-00-00_9001_LeagueClientUx-tracing.log")
	_ = os.WriteFile(tracingFile, []byte("https://riot:WrongTracing@127.0.0.1:11111"), 0o600)

	// 2. Newer log from a DIFFERENT PID (9999)
	otherPIDFile := filepath.Join(logDir, "2026-04-14T21-59-00_9999_LeagueClientUx.log")
	_ = os.WriteFile(otherPIDFile, []byte("https://riot:OtherPIDTok@127.0.0.1:22222"), 0o600)
	now := time.Now()
	_ = os.Chtimes(otherPIDFile, now, now)

	// 3. Slightly older log matching the RUNNING elevated PID (9001), with >64KB tail padding
	pidMatchFile := filepath.Join(logDir, "2026-04-14T21-50-00_9001_LeagueClientUx.log")
	head := "INFO starting ux\nhttps://riot:WeGame_NoUAC_Tok==@127.0.0.1:54321/\n" + strings.Repeat("A", 80*1024)
	_ = os.WriteFile(pidMatchFile, []byte(head), 0o600)
	older := now.Add(-5 * time.Minute)
	_ = os.Chtimes(pidMatchFile, older, older)

	// Elevated WeGame client (0-byte lockfile + empty cmdline + !isElevated) MUST connect via ux_log WITHOUT UAC!
	res := Discover(DiscoverOptions{
		CandidatePaths: []string{`D:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile`},
		LogDirs:        []string{logDir},
		ReadFile:       func(string) ([]byte, error) { return []byte{}, nil },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 9001, Name: "LeagueClientUx.exe"} },
		QueryCmdLine:   func() string { return "" },
		IsElevatedFn:   func() bool { return false },
		ProbeFn:        func(c *Credentials) bool { return c.Port == 54321 || c.Port == 22222 },
	})
	if res.Status != StatusConnected || res.Creds == nil {
		t.Fatalf("expected ux_log no-UAC connection, got %+v", res)
	}
	if res.Creds.Source != "ux_log" || res.Creds.Port != 54321 || res.Creds.Password != "WeGame_NoUAC_Tok==" || res.ProcessPID != 9001 {
		t.Fatalf("expected PID-matched ux_log creds on port 54321, got %+v", res)
	}

	// 4. Credentials placed strictly AFTER 64 KB MUST NOT be read (verifies 64 KB head limit)
	deepDir := t.TempDir()
	deepFile := filepath.Join(deepDir, "2026-04-14T22-10-00_7777_LeagueClientUx.log")
	deepContent := strings.Repeat("B", uxLogHeadMaxBytes+2048) + "\nhttps://riot:TooDeepTok@127.0.0.1:59999\n"
	_ = os.WriteFile(deepFile, []byte(deepContent), 0o600)

	resDeep := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\missing\lockfile`},
		LogDirs:        []string{deepDir},
		ReadFile:       func(string) ([]byte, error) { return nil, errors.New("missing") },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 7777} },
		QueryCmdLine:   func() string { return "" },
		IsElevatedFn:   func() bool { return false },
	})
	if resDeep.Status != StatusElevationRequired {
		t.Fatalf("expected 64KB cap to skip credentials past 64KB and report StatusElevationRequired, got %+v", resDeep)
	}

	// 5. ParseRiotClientInstallsJSON extracts associated_client dirs
	installsJSON := []byte(`{
		"associated_client": {
			"C:/Riot Games/League of Legends/": "C:/Riot Games/Riot Client/RiotClientServices.exe",
			"D:/Games/LoL/": "C:/Riot Games/Riot Client/RiotClientServices.exe"
		}
	}`)
	dirs := ParseRiotClientInstallsJSON(installsJSON)
	if len(dirs) != 2 {
		t.Fatalf("expected 2 install dirs from RiotClientInstalls.json, got %v", dirs)
	}

	// 6. Real-world log containing BOTH Riot Client URL and LCU --app-port/--remoting-auth-token:
	//    MUST prioritize LCU --app-port (52222) ahead of earlier Riot Client URL (41111)!
	mixedDir := t.TempDir()
	mixedFile := filepath.Join(mixedDir, "2026-04-14T22-20-00_8123_LeagueClientUx.log")
	mixedContent := strings.Join([]string{
		"000000.001| ALWAYS| RiotClient remoting https://riot:RiotClientTok@127.0.0.1:41111/",
		`000000.010| ALWAYS| Command line: --riotclient-app-port=41111 --riotclient-auth-token=RiotClientTok --app-port=52222 --remoting-auth-token=RealLCUTok== --app-pid=8123`,
	}, "\n")
	_ = os.WriteFile(mixedFile, []byte(mixedContent), 0o600)
	resMixed := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\missing\lockfile`},
		LogDirs:        []string{mixedDir},
		ReadFile:       func(string) ([]byte, error) { return nil, errors.New("missing") },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 8123, Name: "LeagueClientUx.exe"} },
		QueryCmdLine:   func() string { return "" },
		IsElevatedFn:   func() bool { return false },
		// Simulate BOTH Riot Client (41111) and LCU (52222) passing probe!
		ProbeFn: func(c *Credentials) bool { return c.Port == 41111 || c.Port == 52222 },
	})
	if resMixed.Status != StatusConnected || resMixed.Creds == nil || resMixed.Creds.Port != 52222 || resMixed.Creds.Password != "RealLCUTok==" {
		t.Fatalf("expected LCU --app-port 52222 prioritized over earlier Riot Client URL 41111, got %+v", resMixed)
	}

	// 7. Multi-URL ux_log where first URL fails ProbeFn -> MUST probe second URL in the same log!
	multiURLDir := t.TempDir()
	multiURLFile := filepath.Join(multiURLDir, "2026-04-14T22-25-00_8124_LeagueClientUx.log")
	multiURLContent := "https://riot:StaleURLTok@127.0.0.1:41112\nhttps://riot:LiveLCUURLTok@127.0.0.1:53333\n"
	_ = os.WriteFile(multiURLFile, []byte(multiURLContent), 0o600)
	resMulti := Discover(DiscoverOptions{
		CandidatePaths: []string{`C:\missing\lockfile`},
		LogDirs:        []string{multiURLDir},
		ReadFile:       func(string) ([]byte, error) { return nil, errors.New("missing") },
		FindProcess:    func() ProcessInfo { return ProcessInfo{Found: true, PID: 8124, Name: "LeagueClientUx.exe"} },
		QueryCmdLine:   func() string { return "" },
		IsElevatedFn:   func() bool { return false },
		ProbeFn:        func(c *Credentials) bool { return c.Port == 53333 },
	})
	if resMulti.Status != StatusConnected || resMulti.Creds == nil || resMulti.Creds.Port != 53333 || resMulti.Creds.Password != "LiveLCUURLTok" {
		t.Fatalf("expected multi-URL ux_log fallback to probe second URL 53333, got %+v", resMulti)
	}
}

func TestTightenedProbeCredentialsRejectsNonLCUServices(t *testing.T) {
	ctx := context.Background()

	// 1. Valid LCU 200 JSON string -> true
	s200 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`"Lobby"`))
	}))
	defer s200.Close()
	c200 := NewClientWithBaseURL(s200.URL, Credentials{Port: 1, Password: "ok", Protocol: "http"}, time.Second)
	defer c200.CloseIdleConnections()
	if !probeClient(ctx, c200) {
		t.Fatal("expected valid LCU 200 JSON response to pass probe")
	}

	// 2. Valid LCU 404 JSON error with errorCode/httpStatus -> true
	s404LCU := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errorCode":"RPC_ERROR","httpStatus":404,"message":"Not found"}`))
	}))
	defer s404LCU.Close()
	c404LCU := NewClientWithBaseURL(s404LCU.URL, Credentials{Port: 1, Password: "ok", Protocol: "http"}, time.Second)
	defer c404LCU.CloseIdleConnections()
	if !probeClient(ctx, c404LCU) {
		t.Fatal("expected valid LCU 404 JSON error to pass probe")
	}

	// 3. Unrelated local HTTP server returning 404 HTML -> MUST reject (false)
	s404HTML := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<html><body>404 page not found</body></html>`))
	}))
	defer s404HTML.Close()
	c404HTML := NewClientWithBaseURL(s404HTML.URL, Credentials{Port: 1, Password: "ok", Protocol: "http"}, time.Second)
	defer c404HTML.CloseIdleConnections()
	if probeClient(ctx, c404HTML) {
		t.Fatal("expected non-LCU HTML 404 to be rejected by tightened probe")
	}

	// 4. 401 Unauthorized -> false
	s401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errorCode":"RPC_ERROR","httpStatus":401}`))
	}))
	defer s401.Close()
	c401 := NewClientWithBaseURL(s401.URL, Credentials{Port: 1, Password: "bad", Protocol: "http"}, time.Second)
	defer c401.CloseIdleConnections()
	if probeClient(ctx, c401) {
		t.Fatal("expected 401 Unauthorized to be rejected")
	}
}

func TestTencentWeGameRootUxLogAndDualPIDLowSpecMatching(t *testing.T) {
	// Real Tencent CN WeGame v16.24 layout:
	// - <installRoot>\LeagueClient\lockfile is 0 bytes
	// - <installRoot>\LeagueClient\2026-12-15T11-54-43_446708_432056_LeagueClientUx.log sits directly in LeagueClient\
	// - In low-spec mode (or elevated UX), only LeagueClient.exe (PID 446708) may be matched while cmdline is empty.
	root := t.TempDir()
	lcDir := filepath.Join(root, "LeagueClient")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lcDir, "lockfile"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	staleLog := filepath.Join(lcDir, "2026-12-15T10-00-00_111111_222222_LeagueClientUx.log")
	activeLog := filepath.Join(lcDir, "2026-12-15T11-54-43_446708_432056_LeagueClientUx.log")
	if err := os.WriteFile(staleLog, []byte("Command line arguments: --app-port=51111 --remoting-auth-token=StaleTok --app-pid=111111\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activeLog, []byte("000000.000| OKAY| Command line arguments: --riotclient-auth-token=RiotTok --riotclient-app-port=64402 --remoting-auth-token=RealCNTok_123 --app-port=62673 --app-pid=446708\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pids := ExtractPIDsFromUxLogName(filepath.Base(activeLog))
	if len(pids) != 2 || pids[0] != 432056 || pids[1] != 446708 {
		t.Fatalf("expected dual PIDs [432056 446708], got %v", pids)
	}

	// Simulate low-spec mode: only LeagueClient.exe (PID 446708) running, cmdline unreadable (empty)
	res := Discover(DiscoverOptions{
		CandidatePaths: []string{filepath.Join(lcDir, "lockfile")},
		DiscoverDirs:   func() []string { return []string{root} },
		FindProcess: func() ProcessInfo {
			return ProcessInfo{Found: true, PID: 446708, Name: "LeagueClient.exe", ExePath: filepath.Join(lcDir, "LeagueClient.exe")}
		},
		QueryCmdLine: func() string { return "" },
		IsElevatedFn: func() bool { return false },
		ProbeFn: func(c *Credentials) bool {
			return c.Port == 62673 && c.Password == "RealCNTok_123"
		},
	})
	if res.Status != StatusConnected || res.Creds == nil {
		t.Fatalf("expected connected via Tencent root ux_log without UAC, got %+v", res)
	}
	if res.Creds.Port != 62673 || res.Creds.Password != "RealCNTok_123" || res.Creds.Source != "ux_log" {
		t.Fatalf("unexpected creds: %+v", res.Creds)
	}
}
