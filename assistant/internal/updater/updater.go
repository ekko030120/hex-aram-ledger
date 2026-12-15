package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"hex-aram-assistant/internal/cloud"
	"hex-aram-assistant/internal/protocol"
)

const (
	DefaultOfficialServer    = protocol.DefaultCloudServer
	DefaultGitHubRepo        = "ekko030120/hex-aram-ledger"
	defaultMinBinarySize     = 64 * 1024         // 64 KB sanity lower bound for real Go PE binary
	maxBinarySize            = 128 * 1024 * 1024 // 128 MB hard upper bound
	defaultAutoRetryCooldown = 30 * time.Minute
	defaultGitHubAPIBase     = "https://api.github.com"
)

const (
	PhaseIdle        = "idle"
	PhaseChecking    = "checking"
	PhaseUpToDate    = "up_to_date"
	PhaseAvailable   = "available"
	PhaseDeferred    = "deferred"
	PhaseDownloading = "downloading"
	PhaseVerifying   = "verifying"
	PhaseApplying    = "applying"
	PhaseRestarting  = "restarting"
	PhaseError       = "error"
)

var sha256HexRe = regexp.MustCompile(`(?i)\b([0-9a-f]{64})\b`)

var officialTrustedHosts = map[string]bool{
	"hd.thewzy.com":                        true,
	"github.com":                           true,
	"api.github.com":                       true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
	"ghfast.top":                           true,
	"gh-proxy.com":                         true,
}

// ReleaseNotice represents an optional, on-demand announcement returned by /api/release.
// When absent or expired, clients occupy 0 pixels.
type ReleaseNotice struct {
	ID        string `json:"id"`
	Level     string `json:"level"` // "info" | "important"
	Title     string `json:"title"`
	Body      string `json:"body"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

func normalizeReleaseNotice(raw *ReleaseNotice, now time.Time) *ReleaseNotice {
	if raw == nil {
		return nil
	}
	id := strings.TrimSpace(raw.ID)
	level := strings.ToLower(strings.TrimSpace(raw.Level))
	title := strings.TrimSpace(raw.Title)
	body := strings.TrimSpace(raw.Body)
	expires := strings.TrimSpace(raw.ExpiresAt)
	if id == "" || (title == "" && body == "") {
		return nil
	}
	if level != "info" && level != "important" {
		level = "info"
	}
	if expires != "" {
		parsed, err := time.Parse(time.RFC3339, expires)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339Nano, expires)
		}
		if err != nil || !parsed.After(now) {
			return nil
		}
	}
	return &ReleaseNotice{
		ID:        id,
		Level:     level,
		Title:     title,
		Body:      body,
		ExpiresAt: expires,
	}
}

// UpdateSnapshot is serialized to JSON for /api/status and /api/update/status.
type UpdateSnapshot struct {
	CurrentVersion   string         `json:"currentVersion"`
	Phase            string         `json:"phase"`
	UpdateAvailable  bool           `json:"updateAvailable"`
	LatestVersion    string         `json:"latestVersion,omitempty"`
	Highlights       string         `json:"highlights,omitempty"`
	Notes            []string       `json:"notes,omitempty"`
	PublishedAt      string         `json:"publishedAt,omitempty"`
	DownloadSize     int64          `json:"downloadSize,omitempty"`
	SHA256           string         `json:"sha256,omitempty"`
	DownloadURL      string         `json:"downloadUrl,omitempty"`
	ReleasePageURL   string         `json:"releasePageUrl,omitempty"`
	Source           string         `json:"source,omitempty"`
	CheckedAt        string         `json:"checkedAt,omitempty"`
	DownloadedBytes  int64          `json:"downloadedBytes,omitempty"`
	TotalBytes       int64          `json:"totalBytes,omitempty"`
	Percent          int            `json:"percent,omitempty"`
	Error            string         `json:"error,omitempty"`
	CanSelfUpdate    bool           `json:"canSelfUpdate"`
	SelfUpdateHint   string         `json:"selfUpdateHint,omitempty"`
	AutoCheck        bool           `json:"autoCheck"`
	AutoInstall      bool           `json:"autoInstall"`
	SkippedVersion   string         `json:"skippedVersion,omitempty"`
	JustUpdatedFrom  string         `json:"justUpdatedFrom,omitempty"`
	JustUpdatedNotes []string       `json:"justUpdatedNotes,omitempty"`
	Notice           *ReleaseNotice `json:"notice,omitempty"`
}

// Options configures a Manager instance.
type Options struct {
	CurrentVersion  string
	ExePath         string
	DataDir         string
	CustomServerURL string // Optional explicit --update-url (origin-pinned, disables GitHub fallback)
	GitHubRepo      string
	AutoCheck       bool
	AutoInstall     bool
	SkippedVersion  string
	MinBinarySize   int64 // Optional override for unit tests with tiny synthetic PE payloads

	OnChange       func()
	OnNewVersion   func(UpdateSnapshot)
	OnLog          func(level, msg string)
	OnPrefsChanged func(autoCheck, autoInstall bool, skippedVersion string)
	OnRelaunch     func(exePath string, reopenWindow bool) error
	OnShutdown     func()
	CanAutoInstall func() bool
}

type releaseCandidate struct {
	version        string
	highlights     string
	notes          []string
	publishedAt    string
	size           int64
	sha256         string
	downloadURLs   []string
	releasePageURL string
	source         string
	notice         *ReleaseNotice
}

// Manager coordinates version discovery, download verification, atomic binary replacement, and relaunch.
type Manager struct {
	mu                   sync.RWMutex
	currentVersion       string
	exePath              string
	dataDir              string
	officialBaseURL      string
	customServerURL      string
	customAllowedKey     string
	githubRepo           string
	githubAPIBase        string
	githubMirrorPrefixes []string
	extraTrustedHosts    map[string]bool
	minBinarySize        int64
	autoRetryCooldown    time.Duration

	apiHTTP            *http.Client
	directAPIHTTP      *http.Client
	downloadHTTP       *http.Client
	directDownloadHTTP *http.Client
	loopbackHTTP       *http.Client

	onChange       func()
	onNewVersion   func(UpdateSnapshot)
	onLog          func(level, msg string)
	onPrefsChanged func(autoCheck, autoInstall bool, skippedVersion string)
	onRelaunch     func(exePath string, reopenWindow bool) error
	onShutdown     func()
	canAutoInstall func() bool

	phase            string
	updateAvailable  bool
	candidate        *releaseCandidate
	checkedAt        string
	downloadedBytes  int64
	totalBytes       int64
	percent          int
	lastErr          string
	canSelfUpdate    bool
	selfUpdateHint   string
	autoCheck        bool
	autoInstall      bool
	skippedVersion   string
	notifiedVersion  string
	autoTriedVersion string
	autoTriedAt      time.Time
	justUpdatedFrom  string
	justUpdatedNotes []string
}

// New constructs an update Manager and checks for any freshly applied update marker.
func New(opts Options) *Manager {
	exePath := strings.TrimSpace(opts.ExePath)
	if exePath == "" {
		exePath = ResolveExecutablePath()
	}
	repo := strings.TrimSpace(opts.GitHubRepo)
	if repo == "" {
		repo = DefaultGitHubRepo
	}
	minSize := opts.MinBinarySize
	if minSize <= 0 {
		minSize = defaultMinBinarySize
	}

	customSrv := strings.TrimSpace(opts.CustomServerURL)
	customHostKey := ""
	if customSrv != "" {
		customSrv = protocol.NormalizeServerURL(customSrv)
		if u, err := url.Parse(customSrv); err == nil && u.Host != "" {
			customHostKey = strings.ToLower(u.Host)
		}
	}

	m := &Manager{
		currentVersion:       strings.TrimSpace(opts.CurrentVersion),
		exePath:              exePath,
		dataDir:              strings.TrimSpace(opts.DataDir),
		officialBaseURL:      DefaultOfficialServer,
		customServerURL:      customSrv,
		customAllowedKey:     customHostKey,
		githubRepo:           repo,
		githubAPIBase:        defaultGitHubAPIBase,
		githubMirrorPrefixes: []string{"https://gh-proxy.com/", "", "https://ghfast.top/"},
		minBinarySize:        minSize,
		autoRetryCooldown:    defaultAutoRetryCooldown,
		onChange:             opts.OnChange,
		onNewVersion:         opts.OnNewVersion,
		onLog:                opts.OnLog,
		onPrefsChanged:       opts.OnPrefsChanged,
		onRelaunch:           opts.OnRelaunch,
		onShutdown:           opts.OnShutdown,
		canAutoInstall:       opts.CanAutoInstall,
		phase:                PhaseIdle,
		autoCheck:            opts.AutoCheck,
		autoInstall:          opts.AutoInstall,
		skippedVersion:       NormalizeVersion(opts.SkippedVersion),
	}

	checkRedirect := func(req *http.Request, via []*http.Request) error {
		if len(via) >= 6 {
			return errors.New("重定向次数过多")
		}
		if !m.isAllowedDownloadURL(req.URL.String()) {
			return fmt.Errorf("拒绝跳转到不受信任的更新域名: %s", req.URL.Host)
		}
		return nil
	}

	m.apiHTTP = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: cloud.ResolveRemoteProxy,
			DialContext: (&net.Dialer{
				Timeout:   4 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 8 * time.Second,
		},
		CheckRedirect: checkRedirect,
	}
	m.directAPIHTTP = &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   6 * time.Second,
			ResponseHeaderTimeout: 9 * time.Second,
		},
		CheckRedirect: checkRedirect,
	}
	m.downloadHTTP = &http.Client{
		Timeout: 3 * time.Minute,
		Transport: &http.Transport{
			Proxy: cloud.ResolveRemoteProxy,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
		},
		CheckRedirect: checkRedirect,
	}
	m.directDownloadHTTP = &http.Client{
		Timeout: 3 * time.Minute,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   6 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
		},
		CheckRedirect: checkRedirect,
	}
	m.loopbackHTTP = &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
		},
		CheckRedirect: checkRedirect,
	}

	writable, hint := CheckDirWritable(exePath)
	m.canSelfUpdate = writable
	m.selfUpdateHint = hint

	if marker := LoadAppliedMarker(m.dataDir); marker != nil {
		if marker.FromVersion != "" && (marker.ToVersion == "" || CompareVersions(m.currentVersion, marker.ToVersion) == 0) {
			m.justUpdatedFrom = marker.FromVersion
			m.justUpdatedNotes = append([]string(nil), marker.Notes...)
		} else {
			// Stale marker from an unrelated version; clean it up quietly.
			ClearAppliedMarker(m.dataDir)
		}
	}

	return m
}

// SetLifecycleHooks attaches runtime relaunch/shutdown/idle callbacks after engine initialization.
func (m *Manager) SetLifecycleHooks(
	onRelaunch func(exePath string, reopenWindow bool) error,
	onShutdown func(),
	onNewVersion func(UpdateSnapshot),
	canAutoInstall func() bool,
) {
	m.mu.Lock()
	if onRelaunch != nil {
		m.onRelaunch = onRelaunch
	}
	if onShutdown != nil {
		m.onShutdown = onShutdown
	}
	if onNewVersion != nil {
		m.onNewVersion = onNewVersion
	}
	if canAutoInstall != nil {
		m.canAutoInstall = canAutoInstall
	}
	m.mu.Unlock()
}

func (m *Manager) notifyChange() {
	m.mu.RLock()
	fn := m.onChange
	m.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (m *Manager) logMsg(level, msg string) {
	m.mu.RLock()
	fn := m.onLog
	m.mu.RUnlock()
	if fn != nil {
		fn(level, msg)
	}
}

func (m *Manager) isAllowedDownloadURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	hostLower := strings.ToLower(u.Host)
	hostnameLower := strings.ToLower(u.Hostname())

	if m.customAllowedKey != "" {
		if scheme != "http" && scheme != "https" {
			return false
		}
		return hostLower == m.customAllowedKey
	}
	if m.extraTrustedHosts != nil && (scheme == "http" || scheme == "https") && (m.extraTrustedHosts[hostLower] || m.extraTrustedHosts[hostnameLower]) {
		return true
	}
	if scheme != "https" {
		return false
	}
	return officialTrustedHosts[hostnameLower]
}

func (m *Manager) doHTTPGet(ctx context.Context, rawURL string, accept string, forDownload bool) (*http.Response, error) {
	makeReq := func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("User-Agent", fmt.Sprintf("HexAramAssistant/%s (OfficialReadOnly)", m.currentVersion))
		return req, nil
	}

	req, err := makeReq()
	if err != nil {
		return nil, err
	}
	if protocol.IsLoopbackURL(rawURL) {
		return m.loopbackHTTP.Do(req)
	}
	proxyURL, _ := cloud.ResolveRemoteProxy(req)
	primary := m.apiHTTP
	direct := m.directAPIHTTP
	if forDownload {
		primary = m.downloadHTTP
		direct = m.directDownloadHTTP
	}
	resp, err := primary.Do(req)
	// Only retry direct when a proxy was actually active (avoids double-dialing dead hosts when direct).
	proxyFailed := proxyURL != nil && ctx.Err() == nil && (err != nil ||
		(resp != nil && (resp.StatusCode == http.StatusProxyAuthRequired ||
			resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable)))
	if proxyFailed {
		if directReq, rErr := makeReq(); rErr == nil {
			if directResp, dErr := direct.Do(directReq); dErr == nil {
				if resp != nil && resp.Body != nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
					_ = resp.Body.Close()
				}
				return directResp, nil
			}
		}
	}
	return resp, err
}

// Snapshot returns a thread-safe view of current update status.
func (m *Manager) Snapshot() UpdateSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshotLocked()
}

func (m *Manager) snapshotLocked() UpdateSnapshot {
	snap := UpdateSnapshot{
		CurrentVersion:   m.currentVersion,
		Phase:            m.phase,
		UpdateAvailable:  m.updateAvailable,
		CheckedAt:        m.checkedAt,
		DownloadedBytes:  m.downloadedBytes,
		TotalBytes:       m.totalBytes,
		Percent:          m.percent,
		Error:            m.lastErr,
		CanSelfUpdate:    m.canSelfUpdate,
		SelfUpdateHint:   m.selfUpdateHint,
		AutoCheck:        m.autoCheck,
		AutoInstall:      m.autoInstall,
		SkippedVersion:   m.skippedVersion,
		JustUpdatedFrom:  m.justUpdatedFrom,
		JustUpdatedNotes: append([]string(nil), m.justUpdatedNotes...),
	}
	if m.candidate != nil {
		snap.LatestVersion = m.candidate.version
		snap.Highlights = m.candidate.highlights
		snap.Notes = append([]string(nil), m.candidate.notes...)
		snap.PublishedAt = m.candidate.publishedAt
		snap.DownloadSize = m.candidate.size
		snap.SHA256 = m.candidate.sha256
		if len(m.candidate.downloadURLs) > 0 {
			snap.DownloadURL = m.candidate.downloadURLs[0]
		}
		snap.ReleasePageURL = m.candidate.releasePageURL
		snap.Source = m.candidate.source
		snap.Notice = normalizeReleaseNotice(m.candidate.notice, time.Now())
	}
	return snap
}

func (m *Manager) isBusyLocked() bool {
	return m.phase == PhaseDownloading ||
		m.phase == PhaseVerifying ||
		m.phase == PhaseApplying ||
		m.phase == PhaseRestarting
}

// SetPrefs updates auto-check / auto-install / skippedVersion preferences.
func (m *Manager) SetPrefs(autoCheck *bool, autoInstall *bool, skippedVersion *string) UpdateSnapshot {
	m.mu.Lock()
	if autoCheck != nil {
		m.autoCheck = *autoCheck
	}
	if autoInstall != nil {
		m.autoInstall = *autoInstall
		if *autoInstall {
			// Reset prior auto-try guard so enabling auto-install can immediately act on a pending update.
			m.autoTriedVersion = ""
			m.autoTriedAt = time.Time{}
		}
	}
	if skippedVersion != nil {
		raw := strings.TrimSpace(*skippedVersion)
		if raw == "" {
			m.skippedVersion = ""
		} else {
			m.skippedVersion = NormalizeVersion(raw)
		}
	}
	ac, ai, sv := m.autoCheck, m.autoInstall, m.skippedVersion
	cb := m.onPrefsChanged
	snap := m.snapshotLocked()
	m.mu.Unlock()

	if cb != nil {
		cb(ac, ai, sv)
	}
	m.notifyChange()
	return snap
}

// AckJustUpdated dismisses the post-update confirmation banner and removes update_applied.json.
func (m *Manager) AckJustUpdated() UpdateSnapshot {
	m.mu.Lock()
	m.justUpdatedFrom = ""
	m.justUpdatedNotes = nil
	dataDir := m.dataDir
	snap := m.snapshotLocked()
	m.mu.Unlock()

	ClearAppliedMarker(dataDir)
	m.notifyChange()
	return snap
}

// CheckNow queries the official release server (with optional GitHub Releases fallback) and refreshes update state.
func (m *Manager) CheckNow(ctx context.Context) UpdateSnapshot {
	m.mu.Lock()
	if m.isBusyLocked() {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap
	}
	m.phase = PhaseChecking
	m.lastErr = ""
	m.mu.Unlock()
	m.notifyChange()

	primaryBase := m.officialBaseURL
	if primaryBase == "" {
		primaryBase = DefaultOfficialServer
	}
	if m.customServerURL != "" {
		primaryBase = m.customServerURL
	}

	officialCtx, officialCancel := context.WithTimeout(ctx, 9*time.Second)
	cand, err := m.fetchOfficialRelease(officialCtx, primaryBase)
	officialCancel()
	if err != nil && m.customServerURL == "" && ctx.Err() == nil {
		if ghCand, ghErr := m.fetchGitHubRelease(ctx); ghErr == nil {
			cand = ghCand
			err = nil
		}
	}

	nowStr := time.Now().Format("15:04:05")
	writable, hint := CheckDirWritable(m.exePath)

	var notifySnap *UpdateSnapshot
	m.mu.Lock()
	if m.isBusyLocked() {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap
	}
	m.checkedAt = nowStr
	m.canSelfUpdate = writable
	m.selfUpdateHint = hint

	if err != nil {
		m.phase = PhaseError
		m.lastErr = err.Error()
		snap := m.snapshotLocked()
		m.mu.Unlock()
		m.notifyChange()
		return snap
	}

	m.candidate = cand
	m.lastErr = ""
	if IsNewerVersion(cand.version, m.currentVersion) {
		m.updateAvailable = true
		m.phase = PhaseAvailable
		if m.notifiedVersion != cand.version && m.skippedVersion != cand.version {
			m.notifiedVersion = cand.version
			s := m.snapshotLocked()
			notifySnap = &s
		}
	} else {
		m.updateAvailable = false
		m.phase = PhaseUpToDate
	}
	snap := m.snapshotLocked()
	cbNotify := m.onNewVersion
	m.mu.Unlock()

	m.notifyChange()
	if notifySnap != nil {
		m.logMsg("info", fmt.Sprintf("发现新版本 v%s（当前 v%s），可在界面弹窗或管理抽屉一键更新", notifySnap.LatestVersion, notifySnap.CurrentVersion))
		if cbNotify != nil {
			cbNotify(*notifySnap)
		}
	}
	return snap
}

func (m *Manager) fetchOfficialRelease(ctx context.Context, base string) (*releaseCandidate, error) {
	endpoint := strings.TrimRight(base, "/") + "/api/release"
	resp, err := m.doHTTPGet(ctx, endpoint, "application/json", false)
	if err != nil {
		return nil, fmt.Errorf("检查更新失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("更新服务器返回异常 (HTTP %d)", resp.StatusCode)
	}

	var body struct {
		OK      bool           `json:"ok"`
		Notice  *ReleaseNotice `json:"notice,omitempty"`
		Desktop struct {
			Available      bool     `json:"available"`
			Version        string   `json:"version"`
			Filename       string   `json:"filename"`
			Size           int64    `json:"size"`
			SHA256         string   `json:"sha256"`
			PublishedAt    string   `json:"publishedAt"`
			URL            string   `json:"url"`
			DownloadURL    string   `json:"downloadUrl"`
			Highlights     string   `json:"highlights"`
			Notes          []string `json:"notes"`
			ReleasePageURL string   `json:"releasePageUrl"`
			Mirrors        []string `json:"mirrors"`
		} `json:"desktop"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("解析版本清单失败: %w", err)
	}
	d := body.Desktop
	ver := NormalizeVersion(d.Version)
	if !d.Available || ver == "" {
		return nil, errors.New("服务器暂未发布可用的桌面助手版本信息")
	}
	sha := strings.ToLower(strings.TrimSpace(d.SHA256))
	if !sha256HexRe.MatchString(sha) || len(sha) != 64 {
		return nil, errors.New("版本清单缺少有效的 SHA-256 校验码，已拒绝更新以保证安全")
	}

	baseHost := ""
	if bu, bErr := url.Parse(strings.TrimSpace(base)); bErr == nil {
		baseHost = strings.ToLower(bu.Host)
	}
	urls := make([]string, 0, 1+len(d.Mirrors))
	seen := make(map[string]bool)
	addURL := func(rawU string) {
		u := strings.TrimSpace(rawU)
		if u == "" {
			return
		}
		if strings.HasPrefix(u, "/") {
			u = strings.TrimRight(base, "/") + u
		}
		if !m.isAllowedDownloadURL(u) {
			return
		}
		// Only append ?v= cache-buster to same-origin /downloads/ URLs; leave external mirror URLs untouched.
		if parsedU, pErr := url.Parse(u); pErr == nil && baseHost != "" && strings.EqualFold(parsedU.Host, baseHost) {
			if !strings.Contains(u, "?") && len(sha) >= 12 {
				u = u + "?v=" + sha[:12]
			}
		}
		if !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}

	addURL(d.DownloadURL)
	addURL(d.URL)
	for _, mir := range d.Mirrors {
		addURL(mir)
	}
	if len(urls) == 0 {
		return nil, errors.New("版本清单未提供受信任的下载地址")
	}

	return &releaseCandidate{
		version:        ver,
		highlights:     strings.TrimSpace(d.Highlights),
		notes:          d.Notes,
		publishedAt:    strings.TrimSpace(d.PublishedAt),
		size:           d.Size,
		sha256:         sha,
		downloadURLs:   urls,
		releasePageURL: strings.TrimSpace(d.ReleasePageURL),
		source:         "official",
		notice:         normalizeReleaseNotice(body.Notice, time.Now()),
	}, nil
}

func (m *Manager) fetchGitHubRelease(ctx context.Context) (*releaseCandidate, error) {
	apiBase := strings.TrimRight(m.githubAPIBase, "/")
	if apiBase == "" {
		apiBase = defaultGitHubAPIBase
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, m.githubRepo)
	apiCtx, apiCancel := context.WithTimeout(ctx, 8*time.Second)
	resp, err := m.doHTTPGet(apiCtx, endpoint, "application/vnd.github+json", false)
	if err != nil {
		apiCancel()
		return nil, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	_ = resp.Body.Close()
	apiCancel()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API HTTP %d", resp.StatusCode)
	}

	var gh struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		Body        string `json:"body"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			Digest             string `json:"digest"` // "sha256:<hex>", set by GitHub itself
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &gh); err != nil {
		return nil, err
	}
	ver := NormalizeVersion(gh.TagName)
	if ver == "" {
		return nil, errors.New("GitHub Release 版本号无效")
	}
	var exeURL, shaURL, exeDigest string
	var exeSize int64
	for _, a := range gh.Assets {
		lower := strings.ToLower(a.Name)
		if lower == "hexaramassistant.exe" {
			exeURL = a.BrowserDownloadURL
			exeSize = a.Size
			exeDigest = a.Digest
		} else if lower == "hexaramassistant.exe.sha256" {
			shaURL = a.BrowserDownloadURL
		}
	}
	if exeURL == "" {
		return nil, errors.New("GitHub Release 缺少可执行文件")
	}

	prefixes := m.githubMirrorPrefixes
	if len(prefixes) == 0 {
		prefixes = []string{"https://gh-proxy.com/", "", "https://ghfast.top/"}
	}
	buildCandidates := func(assetURL string) []string {
		out := make([]string, 0, len(prefixes))
		seen := make(map[string]bool, len(prefixes))
		for _, pfx := range prefixes {
			u := pfx + assetURL
			if m.isAllowedDownloadURL(u) && !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
		return out
	}

	// The checksum must come straight from GitHub: the asset digest in the API answer, or the .sha256
	// asset downloaded directly from github.com. Third-party mirrors (gh-proxy / ghfast) may carry the
	// binary, which is then checked against this checksum, but never the checksum itself: a mirror
	// that served both could swap in any program.
	shaHex := ""
	if d := strings.ToLower(strings.TrimSpace(exeDigest)); strings.HasPrefix(d, "sha256:") {
		if h := strings.TrimPrefix(d, "sha256:"); len(h) == 64 && sha256HexRe.MatchString(h) {
			shaHex = h
		}
	}
	if shaHex == "" && shaURL != "" && m.isAllowedDownloadURL(shaURL) {
		subCtx, subCancel := context.WithTimeout(ctx, 8*time.Second)
		if sResp, sErr := m.doHTTPGet(subCtx, shaURL, "text/plain", false); sErr == nil {
			sRaw, _ := io.ReadAll(io.LimitReader(sResp.Body, 4<<10))
			_ = sResp.Body.Close()
			if sResp.StatusCode == http.StatusOK {
				if match := sha256HexRe.FindStringSubmatch(string(sRaw)); len(match) >= 2 {
					shaHex = strings.ToLower(match[1])
				}
			}
		}
		subCancel()
	}
	if len(shaHex) != 64 {
		return nil, errors.New("未能直接从 GitHub 获取可信的 SHA-256 校验码，已跳过 GitHub 备用更新")
	}

	dlCandidates := buildCandidates(exeURL)
	if len(dlCandidates) == 0 {
		return nil, errors.New("未找到受信任的 GitHub 下载通道")
	}

	notes := extractReleaseBullets(gh.Body)
	return &releaseCandidate{
		version:        ver,
		highlights:     strings.TrimSpace(gh.Name),
		notes:          notes,
		publishedAt:    strings.TrimSpace(gh.PublishedAt),
		size:           exeSize,
		sha256:         shaHex,
		downloadURLs:   dlCandidates,
		releasePageURL: strings.TrimSpace(gh.HTMLURL),
		source:         "github",
	}, nil
}

func extractReleaseBullets(body string) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
			item := strings.TrimSpace(t[2:])
			if item != "" {
				out = append(out, item)
				if len(out) >= 6 {
					break
				}
			}
		}
	}
	return out
}

// StartApply begins an asynchronous download, verification, atomic replacement, and restart.
func (m *Manager) StartApply(reopenWindow bool) (UpdateSnapshot, error) {
	m.mu.Lock()
	if m.isBusyLocked() {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	if !m.updateAvailable || m.candidate == nil {
		m.mu.Unlock()
		return m.Snapshot(), errors.New("当前已是最新版本，或尚未检测到可用更新")
	}
	writable, hint := CheckDirWritable(m.exePath)
	m.canSelfUpdate = writable
	m.selfUpdateHint = hint
	if !writable {
		m.phase = PhaseError
		m.lastErr = hint
		snap := m.snapshotLocked()
		m.mu.Unlock()
		m.notifyChange()
		return snap, errors.New(hint)
	}
	m.phase = PhaseDownloading
	m.downloadedBytes = 0
	m.totalBytes = m.candidate.size
	m.percent = 0
	m.lastErr = ""
	cand := *m.candidate
	cand.downloadURLs = append([]string(nil), m.candidate.downloadURLs...)
	cand.notes = append([]string(nil), m.candidate.notes...)
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.notifyChange()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		_ = m.executeApply(ctx, cand, reopenWindow)
	}()

	return snap, nil
}

// ApplySync executes download, verification, atomic swap, and relaunch synchronously (handy for tests).
func (m *Manager) ApplySync(ctx context.Context, reopenWindow bool) (UpdateSnapshot, error) {
	m.mu.Lock()
	if m.isBusyLocked() {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, errors.New("更新正在进行中")
	}
	if !m.updateAvailable || m.candidate == nil {
		m.mu.Unlock()
		return m.Snapshot(), errors.New("当前没有可安装的更新")
	}
	writable, hint := CheckDirWritable(m.exePath)
	m.canSelfUpdate = writable
	m.selfUpdateHint = hint
	if !writable {
		m.phase = PhaseError
		m.lastErr = hint
		snap := m.snapshotLocked()
		m.mu.Unlock()
		m.notifyChange()
		return snap, errors.New(hint)
	}
	m.phase = PhaseDownloading
	m.downloadedBytes = 0
	m.totalBytes = m.candidate.size
	m.percent = 0
	m.lastErr = ""
	cand := *m.candidate
	cand.downloadURLs = append([]string(nil), m.candidate.downloadURLs...)
	cand.notes = append([]string(nil), m.candidate.notes...)
	m.mu.Unlock()
	m.notifyChange()

	err := m.executeApply(ctx, cand, reopenWindow)
	return m.Snapshot(), err
}

func (m *Manager) executeApply(ctx context.Context, cand releaseCandidate, reopenWindow bool) error {
	fail := func(err error) error {
		m.mu.Lock()
		m.phase = PhaseError
		m.lastErr = err.Error()
		m.mu.Unlock()
		m.logMsg("error", "自动更新失败: "+err.Error())
		m.notifyChange()
		return err
	}

	m.logMsg("info", fmt.Sprintf("开始下载新版本 v%s...", cand.version))
	staging := StagingPath(m.exePath)
	_ = os.Remove(staging)

	var dlErr error
	downloadedOK := false
	for idx, rawURL := range cand.downloadURLs {
		if idx > 0 {
			m.mu.Lock()
			m.phase = PhaseDownloading
			m.downloadedBytes = 0
			m.percent = 0
			m.mu.Unlock()
			m.notifyChange()
			m.logMsg("warn", fmt.Sprintf("主线路下载失败，自动切换备用通道 (%d/%d)...", idx+1, len(cand.downloadURLs)))
		}
		if err := m.downloadAndVerifyCandidate(ctx, rawURL, cand.size, cand.sha256, staging); err != nil {
			dlErr = err
			_ = os.Remove(staging)
			continue
		}
		downloadedOK = true
		break
	}
	if !downloadedOK {
		if dlErr == nil {
			dlErr = errors.New("所有下载线路均失败")
		}
		return fail(dlErr)
	}

	m.mu.Lock()
	m.phase = PhaseApplying
	m.percent = 100
	m.mu.Unlock()
	m.notifyChange()

	backupPath, err := SwapExecutable(m.exePath, staging)
	if err != nil {
		_ = os.Remove(staging)
		return fail(err)
	}

	_ = SaveAppliedMarker(m.dataDir, AppliedMarker{
		FromVersion:   m.currentVersion,
		ToVersion:     cand.version,
		AppliedAt:     time.Now().UTC().Format(time.RFC3339),
		OldBinaryPath: backupPath,
		Notes:         cand.notes,
	})

	m.mu.Lock()
	m.phase = PhaseRestarting
	relaunchFn := m.onRelaunch
	shutdownFn := m.onShutdown
	m.mu.Unlock()
	m.logMsg("ok", fmt.Sprintf("v%s SHA-256 校验通过，正在无缝重启...", cand.version))
	m.notifyChange()

	if relaunchFn != nil {
		if err := relaunchFn(m.exePath, reopenWindow); err != nil {
			// Roll back immediately so the original executable remains runnable!
			_ = RollbackExecutable(m.exePath, backupPath)
			ClearAppliedMarker(m.dataDir)
			return fail(fmt.Errorf("启动新版本失败（可能被安全软件拦截），已自动回滚到原版本: %w", err))
		}
	}

	if shutdownFn != nil {
		// Brief window for SSE / polling clients to observe phase=="restarting" before listener closes.
		time.Sleep(250 * time.Millisecond)
		shutdownFn()
	}
	return nil
}

func (m *Manager) downloadAndVerifyCandidate(
	ctx context.Context,
	rawURL string,
	expectedSize int64,
	expectedSHA256 string,
	stagingPath string,
) error {
	if !m.isAllowedDownloadURL(rawURL) {
		return fmt.Errorf("拒绝不受信任的下载地址: %s", rawURL)
	}
	resp, err := m.doHTTPGet(ctx, rawURL, "application/octet-stream", true)
	if err != nil {
		return fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载服务器返回异常 (HTTP %d)", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}
	if total > maxBinarySize {
		return fmt.Errorf("更新包体积超出安全上限 (%d bytes)", total)
	}

	f, err := os.OpenFile(stagingPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("无法创建临时更新文件: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var written int64
	var header [2]byte
	var headerLen int
	lastNotify := time.Now()

	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if written+int64(n) > maxBinarySize {
				return errors.New("下载体积超出安全上限，已中止")
			}
			chunk := buf[:n]
			if headerLen < 2 {
				need := 2 - headerLen
				if len(chunk) < need {
					need = len(chunk)
				}
				copy(header[headerLen:], chunk[:need])
				headerLen += need
			}
			if _, wErr := f.Write(chunk); wErr != nil {
				return fmt.Errorf("写入更新文件失败: %w", wErr)
			}
			_, _ = hasher.Write(chunk)
			written += int64(n)

			pct := 0
			if total > 0 {
				pct = int(written * 100 / total)
				if pct > 99 {
					pct = 99
				}
			}
			m.mu.Lock()
			m.downloadedBytes = written
			m.totalBytes = total
			m.percent = pct
			m.mu.Unlock()
			if time.Since(lastNotify) >= 120*time.Millisecond {
				lastNotify = time.Now()
				m.notifyChange()
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return fmt.Errorf("下载更新包中断: %w", rErr)
		}
	}

	if err := f.Sync(); err != nil {
		return fmt.Errorf("同步磁盘失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	closed = true

	m.mu.Lock()
	m.phase = PhaseVerifying
	m.downloadedBytes = written
	m.totalBytes = written
	m.percent = 100
	m.mu.Unlock()
	m.notifyChange()

	if written < m.minBinarySize {
		return fmt.Errorf("下载文件体积异常过小 (%d bytes)，可能被网络劫持或截断", written)
	}
	if expectedSize > 0 && written != expectedSize {
		return fmt.Errorf("下载文件大小不匹配（期望 %d，实际 %d 字节）", expectedSize, written)
	}
	if headerLen < 2 || header[0] != 'M' || header[1] != 'Z' {
		return errors.New("下载内容不是有效的 Windows 可执行文件（缺少 MZ 文件头）")
	}

	actualSHA := strings.ToLower(hex.EncodeToString(hasher.Sum(nil)))
	wantSHA := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if wantSHA == "" || actualSHA != wantSHA {
		return fmt.Errorf("SHA-256 完整性校验未通过（期望 %s…，实际 %s…）", shortHex(wantSHA), shortHex(actualSHA))
	}
	return nil
}

func shortHex(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// TryAutoInstallIfIdle automatically starts updating when AutoInstall is enabled and the app is idle.
// If a match or vote is currently active, marks the update as deferred until safe.
func (m *Manager) TryAutoInstallIfIdle() {
	m.mu.Lock()
	if !m.autoInstall || !m.updateAvailable || m.candidate == nil || m.isBusyLocked() {
		m.mu.Unlock()
		return
	}
	ver := m.candidate.version
	cooldown := m.autoRetryCooldown
	if cooldown <= 0 {
		cooldown = defaultAutoRetryCooldown
	}
	if ver == "" || m.skippedVersion == ver || (m.autoTriedVersion == ver && time.Since(m.autoTriedAt) < cooldown) {
		m.mu.Unlock()
		return
	}
	if !m.canSelfUpdate {
		m.mu.Unlock()
		return
	}
	safeFn := m.canAutoInstall
	m.mu.Unlock()

	if safeFn != nil && !safeFn() {
		m.mu.Lock()
		if m.phase == PhaseAvailable {
			m.phase = PhaseDeferred
			m.mu.Unlock()
			m.notifyChange()
			return
		}
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	if (m.autoTriedVersion == ver && time.Since(m.autoTriedAt) < cooldown) || m.isBusyLocked() {
		m.mu.Unlock()
		return
	}
	m.autoTriedVersion = ver
	m.autoTriedAt = time.Now()
	m.mu.Unlock()

	m.logMsg("info", fmt.Sprintf("检测到空闲状态，按「空闲时自动更新」设置开始自动更新至 v%s...", ver))
	_, _ = m.StartApply(false)
}
