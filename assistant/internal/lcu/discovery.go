package lcu

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const uxLogHeadMaxBytes = 64 * 1024

// DefaultLockfileCandidates covers Riot global + Tencent WeGame install paths.
var DefaultLockfileCandidates = []string{
	`C:\Riot Games\League of Legends\lockfile`,
	`D:\Riot Games\League of Legends\lockfile`,
	`C:\WeGameApps\英雄联盟\LeagueClient\lockfile`,
	`D:\WeGameApps\英雄联盟\LeagueClient\lockfile`,
	`E:\WeGameApps\英雄联盟\LeagueClient\lockfile`,
	`F:\WeGameApps\英雄联盟\LeagueClient\lockfile`,
	`C:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile`,
	`D:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile`,
	`E:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile`,
	`F:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile`,
	`C:\WeGame\英雄联盟\LeagueClient\lockfile`,
	`D:\WeGame\英雄联盟\LeagueClient\lockfile`,
	`E:\WeGame\英雄联盟\LeagueClient\lockfile`,
	`F:\WeGame\英雄联盟\LeagueClient\lockfile`,
	`C:\WeGame\英雄联盟(26)\LeagueClient\lockfile`,
	`D:\WeGame\英雄联盟(26)\LeagueClient\lockfile`,
	`E:\WeGame\英雄联盟(26)\LeagueClient\lockfile`,
	`F:\WeGame\英雄联盟(26)\LeagueClient\lockfile`,
	`C:\Program Files\Tencent\英雄联盟\LeagueClient\lockfile`,
	`D:\Program Files\Tencent\英雄联盟\LeagueClient\lockfile`,
	`C:\Program Files (x86)\Tencent\英雄联盟\LeagueClient\lockfile`,
}

// DiscoveryStatus explicitly separates client-not-running from WeGame UAC ElevationRequired.
type DiscoveryStatus string

const (
	StatusConnected         DiscoveryStatus = "connected"
	StatusElevationRequired DiscoveryStatus = "elevation_required"
	StatusClientNotRunning  DiscoveryStatus = "client_not_running"
)

// Credentials contains local LCU loopback port and Basic auth token.
type Credentials struct {
	Port     int    `json:"port"`
	Password string `json:"-"`
	Protocol string `json:"protocol"`
	PID      int    `json:"pid,omitempty"`
	Source   string `json:"source"`
}

// ProcessInfo represents a detected LeagueClientUx.exe or LeagueClient.exe process.
type ProcessInfo struct {
	Found   bool
	PID     int
	Name    string
	ExePath string
}

// DiscoveryResult conveys both credentials (if found) and exact diagnostic status.
type DiscoveryResult struct {
	Creds        *Credentials    `json:"creds,omitempty"`
	Status       DiscoveryStatus `json:"status"`
	ProcessFound bool            `json:"processFound"`
	ProcessPID   int             `json:"processPid,omitempty"`
	IsElevated   bool            `json:"isElevated"`
	Diagnostics  []string        `json:"diagnostics"`
}

// DiscoverOptions allows dependency injection for deterministic unit testing.
type DiscoverOptions struct {
	ExplicitLockfile string
	CandidatePaths   []string
	LogDirs          []string
	DiscoverDirs     func() []string
	ReadFile         func(path string) ([]byte, error)
	ReadLogHead      func(path string, maxBytes int) ([]byte, error)
	FindProcess      func() ProcessInfo
	QueryCmdLine     func() string
	IsElevatedFn     func() bool
	ProbeFn          func(creds *Credentials) bool
}

var (
	reAppPort        = regexp.MustCompile(`--app-port=["']?(\d{2,5})["']?`)
	reAuthTok        = regexp.MustCompile(`--remoting-auth-token=["']?([A-Za-z0-9_\-=+/]+)["']?`)
	reAppPID         = regexp.MustCompile(`--app-pid=["']?(\d+)["']?`)
	reLogRemotingURL = regexp.MustCompile(`(https?)://riot:([^@\s"'<>]+)@127\.0\.0\.1:(\d{2,5})`)
	reUxLogPID       = regexp.MustCompile(`(?i)_(\d+)_LeagueClientUx\.log$`)
	reUxLogDualPID   = regexp.MustCompile(`(?i)_(\d+)_(\d+)_LeagueClientUx\.log$`)
)

// ParseLockfileContent parses `processName:pid:port:password:protocol`.
func ParseLockfileContent(content string) *Credentials {
	text := strings.TrimSpace(content)
	if text == "" {
		return nil
	}
	parts := strings.Split(text, ":")
	if len(parts) < 5 {
		return nil
	}
	pid, err1 := strconv.Atoi(strings.TrimSpace(parts[1]))
	port, err2 := strconv.Atoi(strings.TrimSpace(parts[2]))
	if err1 != nil || err2 != nil || port < 1 || port > 65535 {
		return nil
	}
	password := strings.TrimSpace(parts[3])
	if password == "" {
		return nil
	}
	proto := strings.ToLower(strings.TrimSpace(parts[4]))
	if proto != "http" && proto != "https" {
		proto = "https"
	}
	return &Credentials{
		Port:     port,
		Password: password,
		Protocol: proto,
		PID:      pid,
		Source:   "lockfile",
	}
}

// ParseAllCommandLines extracts all valid (--app-port, --remoting-auth-token) credential
// pairs line-by-line so multi-PID LeagueClientUx.exe outputs never mix fields across processes
// and Discover can probe PID 2..N if PID 1 is stale/unreachable.
func ParseAllCommandLines(cmdline string) []*Credentials {
	trimmed := strings.TrimSpace(cmdline)
	if trimmed == "" {
		return nil
	}
	rawLines := strings.Split(trimmed, "\n")
	candidates := make([]string, 0, len(rawLines))
	for _, ln := range rawLines {
		if s := strings.TrimSpace(ln); s != "" {
			candidates = append(candidates, s)
		}
	}
	if len(candidates) == 0 {
		candidates = []string{trimmed}
	}

	results := make([]*Credentials, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		pm := reAppPort.FindStringSubmatch(cand)
		tm := reAuthTok.FindStringSubmatch(cand)
		if len(pm) < 2 || len(tm) < 2 {
			continue
		}
		port, err := strconv.Atoi(pm[1])
		if err != nil || port < 1 || port > 65535 {
			continue
		}
		password := strings.TrimSpace(tm[1])
		if password == "" {
			continue
		}
		key := strconv.Itoa(port) + ":" + password
		if seen[key] {
			continue
		}
		seen[key] = true
		pid := 0
		if pidm := reAppPID.FindStringSubmatch(cand); len(pidm) >= 2 {
			pid, _ = strconv.Atoi(pidm[1])
		}
		results = append(results, &Credentials{
			Port:     port,
			Password: password,
			Protocol: "https",
			PID:      pid,
			Source:   "process_cmdline",
		})
	}
	return results
}

// ParseCommandLine extracts the first valid --app-port and --remoting-auth-token pair.
func ParseCommandLine(cmdline string) *Credentials {
	all := ParseAllCommandLines(cmdline)
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

// ExtractPIDFromUxLogName extracts the numeric UX PID from `<timestamp>_<pid>_LeagueClientUx.log`
// or `<timestamp>_<appPid>_<uxPid>_LeagueClientUx.log`.
func ExtractPIDFromUxLogName(name string) int {
	m := reUxLogPID.FindStringSubmatch(strings.TrimSpace(name))
	if len(m) < 2 {
		return 0
	}
	pid, err := strconv.Atoi(m[1])
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// ExtractPIDsFromUxLogName returns all numeric PIDs present in a `*_LeagueClientUx.log` filename.
// Tencent CN client names logs `<timestamp>_<leagueClientAppPid>_<uxPid>_LeagueClientUx.log`,
// so matching BOTH PIDs preserves active-PID priority even in low-spec mode when LeagueClientUx.exe exits.
func ExtractPIDsFromUxLogName(name string) []int {
	trimmed := strings.TrimSpace(name)
	if m := reUxLogDualPID.FindStringSubmatch(trimmed); len(m) >= 3 {
		var out []int
		if p2, err := strconv.Atoi(m[2]); err == nil && p2 > 0 {
			out = append(out, p2)
		}
		if p1, err := strconv.Atoi(m[1]); err == nil && p1 > 0 && (len(out) == 0 || out[0] != p1) {
			out = append(out, p1)
		}
		if len(out) > 0 {
			return out
		}
	}
	if p := ExtractPIDFromUxLogName(trimmed); p > 0 {
		return []int{p}
	}
	return nil
}

// IsUxLogFileName checks whether a filename is a non-tracing `*_LeagueClientUx.log`.
func IsUxLogFileName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasSuffix(lower, "_leagueclientux.log") {
		return false
	}
	if strings.Contains(lower, "-tracing") {
		return false
	}
	return true
}

// ParseAllUxLogCredentials extracts all unique candidate LCU credentials from the head
// (first 64 KB) of a `*_LeagueClientUx.log` file, prioritizing explicit LCU flags
// (`--app-port`/`--remoting-auth-token`, which never collide with `--riotclient-app-port`)
// ahead of generic `https?://riot:<token>@127.0.0.1:<port>` remoting URLs.
func ParseAllUxLogCredentials(content string, fallbackPID int) []*Credentials {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	results := make([]*Credentials, 0, 4)
	seen := make(map[string]bool, 4)
	addCred := func(c *Credentials) {
		if c == nil || c.Port < 1 || c.Port > 65535 || strings.TrimSpace(c.Password) == "" {
			return
		}
		key := strconv.Itoa(c.Port) + ":" + c.Password
		if seen[key] {
			return
		}
		seen[key] = true
		cp := *c
		cp.Source = "ux_log"
		if cp.PID == 0 {
			cp.PID = fallbackPID
		}
		results = append(results, &cp)
	}

	// Priority 1: LCU-specific command-line flags (--app-port + --remoting-auth-token)
	// logged at startup; uniquely identifies LCU and never matches --riotclient-app-port.
	for _, c := range ParseAllCommandLines(content) {
		addCred(c)
	}
	// Cross-line fallback inside the single log head if flags were logged on separate lines
	if len(results) == 0 {
		pm := reAppPort.FindStringSubmatch(content)
		tm := reAuthTok.FindStringSubmatch(content)
		if len(pm) >= 2 && len(tm) >= 2 {
			port, err := strconv.Atoi(pm[1])
			password := strings.TrimSpace(tm[1])
			if err == nil && port >= 1 && port <= 65535 && password != "" {
				pid := fallbackPID
				if pidm := reAppPID.FindStringSubmatch(content); len(pidm) >= 2 {
					if p, err := strconv.Atoi(pidm[1]); err == nil && p > 0 {
						pid = p
					}
				}
				addCred(&Credentials{
					Port:     port,
					Password: password,
					Protocol: "https",
					PID:      pid,
					Source:   "ux_log",
				})
			}
		}
	}

	// Priority 2: Explicit remoting URLs (`https?://riot:<token>@127.0.0.1:<port>`)
	// Collect ALL matches so if a Riot Client URL appears before the LCU URL, ProbeFn still finds LCU.
	for _, um := range reLogRemotingURL.FindAllStringSubmatch(content, -1) {
		if len(um) < 4 {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(um[1]))
		if proto != "http" && proto != "https" {
			proto = "https"
		}
		password := strings.TrimSpace(um[2])
		port, err := strconv.Atoi(um[3])
		if err != nil || port < 1 || port > 65535 || password == "" {
			continue
		}
		pid := fallbackPID
		if pidm := reAppPID.FindStringSubmatch(content); len(pidm) >= 2 {
			if p, err := strconv.Atoi(pidm[1]); err == nil && p > 0 {
				pid = p
			}
		}
		addCred(&Credentials{
			Port:     port,
			Password: password,
			Protocol: proto,
			PID:      pid,
			Source:   "ux_log",
		})
	}

	return results
}

// ParseUxLogContent extracts the highest-priority LCU credentials from the head (first 64 KB)
// of a `*_LeagueClientUx.log` file.
func ParseUxLogContent(content string, fallbackPID int) *Credentials {
	all := ParseAllUxLogCredentials(content, fallbackPID)
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

// ParseRiotClientInstallsJSON extracts LoL installation directories from
// `C:\ProgramData\Riot Games\RiotClientInstalls.json`.
func ParseRiotClientInstallsJSON(raw []byte) []string {
	var doc struct {
		AssociatedClient map[string]any `json:"associated_client"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	dirs := make([]string, 0, len(doc.AssociatedClient))
	for k := range doc.AssociatedClient {
		clean := strings.TrimRight(strings.TrimSpace(k), `/\`)
		if clean == "" {
			continue
		}
		dirs = append(dirs, filepath.FromSlash(clean))
	}
	sort.Strings(dirs)
	return dirs
}

func readFileHeadDefault(path string, maxBytes int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(maxBytes)))
}

type uxLogCandidate struct {
	path       string
	pid        int
	modTime    time.Time
	pidMatched bool
}

func discoverFromUxLogs(
	logDirs []string,
	activePIDs map[int]bool,
	readHead func(path string, maxBytes int) ([]byte, error),
	probeFn func(creds *Credentials) bool,
	diags *[]string,
) *Credentials {
	if len(logDirs) == 0 {
		return nil
	}
	if readHead == nil {
		readHead = readFileHeadSharedPlatform
	}

	candidates := make([]uxLogCandidate, 0, 16)
	seenFile := make(map[string]bool)
	for _, dir := range logDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			name := ent.Name()
			if !IsUxLogFileName(name) {
				continue
			}
			full := filepath.Join(dir, name)
			key := strings.ToLower(full)
			if seenFile[key] {
				continue
			}
			seenFile[key] = true
			info, err := ent.Info()
			if err != nil {
				continue
			}
			pids := ExtractPIDsFromUxLogName(name)
			pid := 0
			matched := false
			for _, p := range pids {
				if pid == 0 {
					pid = p
				}
				if activePIDs[p] {
					matched = true
				}
			}
			candidates = append(candidates, uxLogCandidate{
				path:       full,
				pid:        pid,
				modTime:    info.ModTime(),
				pidMatched: matched,
			})
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].pidMatched != candidates[j].pidMatched {
			return candidates[i].pidMatched
		}
		return candidates[i].modTime.After(candidates[j].modTime)
	})
	if len(candidates) > 10 {
		candidates = candidates[:10]
	}

	seenCred := make(map[string]bool)
	for _, cand := range candidates {
		raw, err := readHead(cand.path, uxLogHeadMaxBytes)
		if err != nil || len(raw) == 0 {
			continue
		}
		allCreds := ParseAllUxLogCredentials(string(raw), cand.pid)
		for _, creds := range allCreds {
			ckey := strconv.Itoa(creds.Port) + ":" + creds.Password
			if seenCred[ckey] {
				continue
			}
			seenCred[ckey] = true
			if probeFn != nil && !probeFn(creds) {
				*diags = append(*diags, "ux_log_stale:"+filepath.Base(cand.path))
				continue
			}
			*diags = append(*diags, "ux_log_hit:"+filepath.Base(cand.path))
			return creds
		}
	}
	return nil
}

// Discover performs multi-channel LCU credential discovery (lockfile -> native process cmdline ->
// `*_LeagueClientUx.log` head scan) and accurately detects WeGame UAC ElevationRequired when
// LeagueClientUx.exe runs at High integrity and no readable log/lockfile exists.
func Discover(opts DiscoverOptions) DiscoveryResult {
	readFile := opts.ReadFile
	if readFile == nil {
		readFile = readFileSharedPlatform
	}
	findProc := opts.FindProcess
	if findProc == nil {
		findProc = findLeagueProcessPlatform
	}
	queryCmd := opts.QueryCmdLine
	if queryCmd == nil {
		queryCmd = queryLeagueCommandLinePlatform
	}
	isElevFn := opts.IsElevatedFn
	if isElevFn == nil {
		isElevFn = IsCurrentProcessElevated
	}

	isElevated := isElevFn()
	var allProcs []ProcessInfo
	var procInfo ProcessInfo
	if opts.FindProcess != nil {
		procInfo = findProc()
		if procInfo.Found {
			allProcs = []ProcessInfo{procInfo}
		}
	} else {
		allProcs = findAllLeagueProcessesPlatform()
		if len(allProcs) > 0 {
			procInfo = allProcs[0]
		}
	}
	diags := make([]string, 0, 10)

	// Collect dynamic install dirs (Windows Registry + RiotClientInstalls.json) in real discovery
	var discoveredInstallDirs []string
	if opts.DiscoverDirs != nil {
		discoveredInstallDirs = opts.DiscoverDirs()
	} else if opts.CandidatePaths == nil && opts.ReadFile == nil {
		discoveredInstallDirs = discoverInstallDirsPlatform()
	}

	// Build deduplicated lockfile candidates
	paths := make([]string, 0, len(DefaultLockfileCandidates)+len(allProcs)*2+len(discoveredInstallDirs)*2+2)
	seen := make(map[string]bool)
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := strings.ToLower(p)
		if !seen[key] {
			seen[key] = true
			paths = append(paths, p)
		}
	}
	if opts.ExplicitLockfile != "" {
		addPath(opts.ExplicitLockfile)
	}
	for _, pi := range allProcs {
		if pi.ExePath != "" {
			dir := filepath.Dir(pi.ExePath)
			addPath(filepath.Join(dir, "lockfile"))
			addPath(filepath.Join(filepath.Dir(dir), "lockfile"))
		}
	}
	for _, dir := range discoveredInstallDirs {
		addPath(filepath.Join(dir, "lockfile"))
		addPath(filepath.Join(dir, "LeagueClient", "lockfile"))
	}
	candidates := opts.CandidatePaths
	if candidates == nil {
		candidates = DefaultLockfileCandidates
	}
	for _, p := range candidates {
		addPath(p)
	}

	// Channel 1: lockfile
	for _, p := range paths {
		raw, err := readFile(p)
		if err != nil {
			if opts.ExplicitLockfile != "" && strings.EqualFold(p, opts.ExplicitLockfile) {
				diags = append(diags, "lockfile_unreadable:"+p)
			}
			continue
		}
		if len(raw) == 0 {
			diags = append(diags, "lockfile_empty_0_bytes:"+p)
			continue
		}
		creds := ParseLockfileContent(string(raw))
		if creds == nil {
			diags = append(diags, "lockfile_malformed:"+p)
			continue
		}
		if opts.ProbeFn != nil && !opts.ProbeFn(creds) {
			diags = append(diags, "lockfile_stale:"+p)
			continue
		}
		diags = append(diags, "lockfile_hit:"+p)
		return DiscoveryResult{
			Creds:        creds,
			Status:       StatusConnected,
			ProcessFound: true,
			ProcessPID:   creds.PID,
			IsElevated:   isElevated,
			Diagnostics:  diags,
		}
	}

	// Channel 2: LeagueClientUx.exe command line
	// Only spawn process-cmdline lookup when LeagueClientUx.exe / LeagueClient.exe is detected.
	cmdline := ""
	if procInfo.Found {
		cmdline = queryCmd()
		if strings.TrimSpace(cmdline) != "" {
			allCreds := ParseAllCommandLines(cmdline)
			if len(allCreds) > 0 {
				for _, creds := range allCreds {
					if opts.ProbeFn != nil && !opts.ProbeFn(creds) {
						diags = append(diags, "cmdline_unreachable:"+strconv.Itoa(creds.Port))
						continue
					}
					diags = append(diags, "cmdline_hit:"+strconv.Itoa(creds.Port))
					pid := creds.PID
					if pid == 0 {
						pid = procInfo.PID
					}
					return DiscoveryResult{
						Creds:        creds,
						Status:       StatusConnected,
						ProcessFound: true,
						ProcessPID:   pid,
						IsElevated:   isElevated,
						Diagnostics:  diags,
					}
				}
			} else {
				diags = append(diags, "cmdline_unparseable")
			}
		} else {
			diags = append(diags, "cmdline_empty")
		}
	}

	// Channel 3: `*_LeagueClientUx.log` head scan (works WITHOUT UAC even when WeGame runs elevated,
	// and handles low-spec mode when LeagueClientUx.exe closes during gameplay).
	if procInfo.Found || len(opts.LogDirs) > 0 {
		logDirs := make([]string, 0, len(opts.LogDirs)+len(discoveredInstallDirs)*2+len(allProcs)*2+len(paths))
		seenLogDir := make(map[string]bool)
		addLogDir := func(d string) {
			d = strings.TrimSpace(d)
			if d == "" {
				return
			}
			key := strings.ToLower(d)
			if !seenLogDir[key] {
				seenLogDir[key] = true
				logDirs = append(logDirs, d)
			}
		}
		for _, d := range opts.LogDirs {
			addLogDir(d)
		}
		// Only derive host filesystem log dirs when not running a hermetic mocked-ReadFile test
		if opts.ReadFile == nil || len(opts.LogDirs) > 0 || opts.DiscoverDirs != nil {
			for _, pi := range allProcs {
				if pi.ExePath != "" {
					dir := filepath.Dir(pi.ExePath)
					parent := filepath.Dir(dir)
					// Tencent CN client writes `<ts>_<appPid>_<uxPid>_LeagueClientUx.log` directly into LeagueClient\
					// and places LeagueClient Logs under `<installRoot>\Game\Logs\LeagueClient Logs`.
					addLogDir(dir)
					addLogDir(filepath.Join(dir, "Logs", "LeagueClient Logs"))
					addLogDir(filepath.Join(parent, "Logs", "LeagueClient Logs"))
					addLogDir(filepath.Join(parent, "Game", "Logs", "LeagueClient Logs"))
				}
			}
			for _, dir := range discoveredInstallDirs {
				addLogDir(dir)
				addLogDir(filepath.Join(dir, "LeagueClient"))
				addLogDir(filepath.Join(dir, "Logs", "LeagueClient Logs"))
				addLogDir(filepath.Join(dir, "LeagueClient", "Logs", "LeagueClient Logs"))
				addLogDir(filepath.Join(dir, "Game", "Logs", "LeagueClient Logs"))
			}
			if opts.ReadFile == nil && opts.CandidatePaths == nil {
				for _, p := range paths {
					dir := filepath.Dir(p)
					parent := filepath.Dir(dir)
					addLogDir(dir)
					addLogDir(filepath.Join(dir, "Logs", "LeagueClient Logs"))
					addLogDir(filepath.Join(parent, "Logs", "LeagueClient Logs"))
					addLogDir(filepath.Join(parent, "Game", "Logs", "LeagueClient Logs"))
				}
			}
		}

		activePIDs := make(map[int]bool, len(allProcs))
		for _, pi := range allProcs {
			if pi.PID > 0 {
				activePIDs[pi.PID] = true
			}
		}
		if creds := discoverFromUxLogs(logDirs, activePIDs, opts.ReadLogHead, opts.ProbeFn, &diags); creds != nil {
			pid := creds.PID
			if pid == 0 {
				pid = procInfo.PID
			}
			return DiscoveryResult{
				Creds:        creds,
				Status:       StatusConnected,
				ProcessFound: true,
				ProcessPID:   pid,
				IsElevated:   isElevated,
				Diagnostics:  diags,
			}
		}
	}

	// Distinguish WeGame UAC ElevationRequired vs ClientNotRunning / starting-up.
	// If cmdline WAS readable (non-empty), we already have permission to inspect the process
	// and LCU is simply still initializing its HTTPS listener.
	if procInfo.Found && !isElevated && strings.TrimSpace(cmdline) == "" {
		diags = append(diags, "elevation_required:wegame_or_admin_client")
		return DiscoveryResult{
			Status:       StatusElevationRequired,
			ProcessFound: true,
			ProcessPID:   procInfo.PID,
			IsElevated:   false,
			Diagnostics:  diags,
		}
	}

	if procInfo.Found {
		diags = append(diags, "process_found_starting_up")
	} else {
		diags = append(diags, "client_not_running")
	}
	return DiscoveryResult{
		Status:       StatusClientNotRunning,
		ProcessFound: procInfo.Found,
		ProcessPID:   procInfo.PID,
		IsElevated:   isElevated,
		Diagnostics:  diags,
	}
}
