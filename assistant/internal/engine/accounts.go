package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
	"hex-aram-assistant/internal/protocol"
)

const (
	AccountModeManual          = "manual"
	AccountModeAccount         = "account"
	AccountModeOfflineCheckout = "offline_checkout"
	ManualAccountID            = "_manual"
)

// AccountContext describes which isolated account workspace is currently active in the assistant.
type AccountContext struct {
	Mode      string `json:"mode"`              // "manual" | "account" | "offline_checkout"
	AccountID string `json:"accountId"`         // "_manual" or sanitized puuid
	PUUID     string `json:"puuid,omitempty"`   // real puuid when Mode is account / offline_checkout
	Name      string `json:"name,omitempty"`    // summoner name for account / offline_checkout
	TagLine   string `json:"tagLine,omitempty"` // riot tagLine when known
	ReadOnly  bool   `json:"readOnly"`          // true only in offline_checkout
}

// AccountCloudBinding stores per-account cloud room binding under accounts/<accountId>/cloud_binding.json.
type AccountCloudBinding struct {
	ServerURL string `json:"serverUrl,omitempty"`
	RoomCode  string `json:"roomCode,omitempty"`
	Pin       string `json:"pin,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	Force     bool   `json:"-"` // internal: true for explicit hexaram:// URI or CLI --room handoff
}

type legacyMigrationState struct {
	ManualMigrated     bool            `json:"manualMigrated,omitempty"`
	MigratedAccounts   map[string]bool `json:"migratedAccounts,omitempty"`
	ClaimedRounds      map[string]bool `json:"claimedRounds,omitempty"`
	ClaimedNights      map[string]bool `json:"claimedNights,omitempty"`
	LegacyCloudClaimed bool            `json:"legacyCloudClaimed,omitempty"`
	LegacyServerURL    string          `json:"legacyServerUrl,omitempty"`
	LegacyRoomCode     string          `json:"legacyRoomCode,omitempty"`
	LegacyPin          string          `json:"legacyPin,omitempty"`
	// SharedAbsorbed lists every game/night already folded into the shared ledger, so a game deleted
	// there is never merged back in.
	SharedAbsorbed       map[string]bool `json:"sharedAbsorbed,omitempty"`
	SharedBindingAdopted bool            `json:"sharedBindingAdopted,omitempty"`
}

type summonerInfo struct {
	PUUID         string
	SummonerID    int64
	Name          string
	TagLine       string
	ProfileIconID int
	Level         int
}

func sanitizeAccountID(puuid string) string {
	clean := lcu.CleanPUUID(puuid)
	if clean == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(clean))
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" || strings.EqualFold(out, ManualAccountID) || out == "." || out == ".." {
		return ""
	}
	if len(out) > 96 {
		out = out[:96]
	}
	return out
}

func (e *Engine) remarksFilePath() string {
	return filepath.Join(e.dataDir, "remarks.json")
}

func (e *Engine) accountDirPath(accountID string) string {
	id := strings.TrimSpace(accountID)
	if id == "" {
		id = ManualAccountID
	}
	return filepath.Join(e.dataDir, "accounts", id)
}

func (e *Engine) accountSessionPath(accountID string) string {
	return filepath.Join(e.accountDirPath(accountID), "damage_session.json")
}

func (e *Engine) accountArchivePath(accountID string) string {
	return filepath.Join(e.accountDirPath(accountID), "damage_archive.json")
}

func (e *Engine) accountCloudBindingPath(accountID string) string {
	return filepath.Join(e.accountDirPath(accountID), "cloud_binding.json")
}

func (e *Engine) legacyMigrationStatePath() string {
	return filepath.Join(e.dataDir, "legacy_migration_state.json")
}

func (e *Engine) hasLegacyRootFiles() bool {
	if _, err := os.Stat(filepath.Join(e.dataDir, "damage_session.json")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(e.dataDir, "damage_archive.json")); err == nil {
		return true
	}
	return false
}

func (e *Engine) readAccountCloudBinding(accountID string) (AccountCloudBinding, bool) {
	raw, err := os.ReadFile(e.accountCloudBindingPath(accountID))
	if err != nil {
		return AccountCloudBinding{}, false
	}
	var b AccountCloudBinding
	if json.Unmarshal(raw, &b) != nil {
		return AccountCloudBinding{}, false
	}
	b.RoomCode = protocol.NormalizeRoomCode(b.RoomCode)
	b.Pin = strings.TrimSpace(b.Pin)
	if strings.TrimSpace(b.ServerURL) != "" {
		b.ServerURL = protocol.NormalizeServerURL(b.ServerURL)
	}
	return b, true
}

func (e *Engine) saveAccountCloudBinding(accountID string, b AccountCloudBinding) {
	if e.dataDir == "" {
		return
	}
	p := e.accountCloudBindingPath(accountID)
	b.RoomCode = protocol.NormalizeRoomCode(b.RoomCode)
	b.Pin = strings.TrimSpace(b.Pin)
	if strings.TrimSpace(b.ServerURL) != "" {
		b.ServerURL = protocol.NormalizeServerURL(b.ServerURL)
	}
	b.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return
	}
	_ = damage.AtomicWriteFile(p, raw, 0o600)
}

func (e *Engine) readLegacyMigrationState() legacyMigrationState {
	st := legacyMigrationState{
		MigratedAccounts: make(map[string]bool),
		ClaimedRounds:    make(map[string]bool),
		ClaimedNights:    make(map[string]bool),
	}
	raw, err := os.ReadFile(e.legacyMigrationStatePath())
	if err != nil {
		return st
	}
	var loaded legacyMigrationState
	if json.Unmarshal(raw, &loaded) != nil {
		return st
	}
	if loaded.MigratedAccounts == nil {
		loaded.MigratedAccounts = make(map[string]bool)
	}
	if loaded.ClaimedRounds == nil {
		loaded.ClaimedRounds = make(map[string]bool)
	}
	if loaded.ClaimedNights == nil {
		loaded.ClaimedNights = make(map[string]bool)
	}
	return loaded
}

func (e *Engine) saveLegacyMigrationState(st legacyMigrationState) {
	if e.dataDir == "" {
		return
	}
	if st.MigratedAccounts == nil {
		st.MigratedAccounts = make(map[string]bool)
	}
	if st.ClaimedRounds == nil {
		st.ClaimedRounds = make(map[string]bool)
	}
	if st.ClaimedNights == nil {
		st.ClaimedNights = make(map[string]bool)
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = damage.AtomicWriteFile(e.legacyMigrationStatePath(), raw, 0o600)
}

// prepareLegacyStorageOnStart seeds machine-local shared remarks from any legacy root damage_session.json,
// migrates purely manual legacy files into accounts/_manual/, and preserves legacy root cloud room binding
// for the account that owns the legacy data. With one ledger for every account (the default) it also
// folds the legacy files and every account's own ledger into it.
func (e *Engine) prepareLegacyStorageOnStart(legacySrv, legacyRoom, legacyPin string) (logMsg string) {
	if e.dataDir == "" {
		return ""
	}
	e.migrationMu.Lock()
	defer e.migrationMu.Unlock()

	legacySessionPath := filepath.Join(e.dataDir, "damage_session.json")
	legacyArchivePath := filepath.Join(e.dataDir, "damage_archive.json")
	if _, err := os.Stat(e.remarksFilePath()); os.IsNotExist(err) {
		_ = damage.ExtractLegacySharedRemarks(legacySessionPath, e.remarksFilePath())
	}

	st := e.readLegacyMigrationState()
	dirty := false

	normRoom := protocol.NormalizeRoomCode(legacyRoom)
	if normRoom != "" && !st.LegacyCloudClaimed && st.LegacyRoomCode == "" {
		st.LegacyRoomCode = normRoom
		st.LegacyPin = strings.TrimSpace(legacyPin)
		if strings.TrimSpace(legacySrv) != "" {
			st.LegacyServerURL = protocol.NormalizeServerURL(legacySrv)
		}
		dirty = true
	}

	if !st.ManualMigrated {
		migratedManual, err := damage.MigratePureManualLegacy(
			legacySessionPath,
			legacyArchivePath,
			e.accountSessionPath(ManualAccountID),
			e.accountArchivePath(ManualAccountID),
		)
		if err == nil {
			st.ManualMigrated = true
			dirty = true
			if migratedManual && !st.LegacyCloudClaimed && st.LegacyRoomCode != "" {
				if _, exists := e.readAccountCloudBinding(ManualAccountID); !exists {
					e.saveAccountCloudBinding(ManualAccountID, AccountCloudBinding{
						ServerURL: st.LegacyServerURL,
						RoomCode:  st.LegacyRoomCode,
						Pin:       st.LegacyPin,
					})
				}
				st.LegacyCloudClaimed = true
			}
		}
	}

	if !e.cfg.SeparateAccountLedgers {
		// First start of the shared ledger after a version before 2.5: that save becomes it as a whole
		// (room roster, groups, side games and settings included); everything else is merged in below.
		restored, _ := damage.CopyWorkspaceIfAbsent(legacySessionPath, legacyArchivePath, e.accountSessionPath(ManualAccountID), e.accountArchivePath(ManualAccountID))
		res, err := damage.AbsorbWorkspaces(e.accountSessionPath(ManualAccountID), e.remarksFilePath(), e.sharedLedgerSources(), st.SharedAbsorbed, time.Time{})
		if err == nil && rememberSharedAbsorbed(&st, res.Keys) {
			dirty = true
		}
		logMsg = sharedMergeLog(restored, res)
		if e.adoptSharedCloudBinding(&st) {
			dirty = true
		}
	}

	if dirty {
		e.saveLegacyMigrationState(st)
	}
	return logMsg
}

func (e *Engine) ensureAccountMigrated(puuid, accountID, gameName string) bool {
	if e.dataDir == "" || accountID == "" || accountID == ManualAccountID {
		return false
	}
	e.migrationMu.Lock()
	defer e.migrationMu.Unlock()

	st := e.readLegacyMigrationState()
	if st.MigratedAccounts[accountID] {
		return false
	}
	mRes, err := damage.MigrateLegacyForPUUID(
		filepath.Join(e.dataDir, "damage_session.json"),
		filepath.Join(e.dataDir, "damage_archive.json"),
		e.accountSessionPath(accountID),
		e.accountArchivePath(accountID),
		e.remarksFilePath(),
		puuid,
		gameName,
		st.ClaimedRounds,
		st.ClaimedNights,
	)
	if err != nil {
		return false
	}
	st.MigratedAccounts[accountID] = true
	for _, rid := range mRes.ClaimedRoundIDs {
		st.ClaimedRounds[rid] = true
	}
	for _, nid := range mRes.ClaimedNightIDs {
		st.ClaimedNights[nid] = true
	}
	migratedData := mRes.SessionMigrated || mRes.ArchiveMigrated

	shouldClaimCloud := !st.LegacyCloudClaimed && st.LegacyRoomCode != "" && (migratedData || !e.hasLegacyRootFiles())
	if shouldClaimCloud {
		if existing, ok := e.readAccountCloudBinding(accountID); !ok || existing.RoomCode == "" {
			e.saveAccountCloudBinding(accountID, AccountCloudBinding{
				ServerURL: st.LegacyServerURL,
				RoomCode:  st.LegacyRoomCode,
				Pin:       st.LegacyPin,
			})
		}
		st.LegacyCloudClaimed = true
	}
	e.saveLegacyMigrationState(st)
	return migratedData
}

func (e *Engine) accountContextLocked() AccountContext {
	mode := e.accountMode
	if mode == "" {
		mode = AccountModeManual
	}
	id := e.activeAccountID
	if id == "" {
		id = ManualAccountID
	}
	return AccountContext{
		Mode:      mode,
		AccountID: id,
		PUUID:     e.accountPUUID,
		Name:      e.accountName,
		TagLine:   e.accountTagLine,
		ReadOnly:  mode == AccountModeOfflineCheckout,
	}
}

// IsOfflineCheckoutReadOnly reports whether the assistant is currently holding a disconnected account's
// read-only checkout view ("离线清分").
func (e *Engine) IsOfflineCheckoutReadOnly() bool {
	e.mu.RLock()
	ro := e.accountMode == AccountModeOfflineCheckout
	e.mu.RUnlock()
	return ro
}

// ExitOfflineCheckout leaves the disconnected account's read-only checkout view and returns to the
// clean offline manual workspace (accounts/_manual/).
func (e *Engine) ExitOfflineCheckout() bool {
	e.accountMu.Lock()
	defer e.accountMu.Unlock()

	e.mu.RLock()
	isOffline := e.accountMode == AccountModeOfflineCheckout
	prevName := e.accountName
	e.mu.RUnlock()
	if !isOffline {
		return false
	}
	e.switchToManualWorkspaceLocked()
	if prevName != "" {
		e.addLog("info", fmt.Sprintf("已退出「%s」的离线清分视图，切换至离线手动工作区", prevName))
	} else {
		e.addLog("info", "已退出离线清分视图，切换至离线手动工作区")
	}
	return true
}

// CompleteOfflineCheckoutArchive archives the disconnected account's tonight ledger into its own
// per-account archive file, clears its active tonight session, and returns to the offline manual workspace.
func (e *Engine) CompleteOfflineCheckoutArchive() error {
	e.accountMu.Lock()
	defer e.accountMu.Unlock()

	e.mu.RLock()
	isOffline := e.accountMode == AccountModeOfflineCheckout
	prevName := e.accountName
	e.mu.RUnlock()
	if !isOffline {
		return fmt.Errorf("当前不在离线清分模式")
	}
	e.damage.SetReadOnly(false)
	if err := e.damage.ResetTonight(); err != nil {
		e.damage.SetReadOnly(true)
		return err
	}
	e.ClearLastIngestForGame("")
	e.switchToManualWorkspaceLocked()
	if prevName != "" {
		e.addLog("ok", fmt.Sprintf("已将「%s」今晚数据归档至其专属历史，并切换至离线手动工作区", prevName))
	} else {
		e.addLog("ok", "已完成离线清分归档并切换至离线手动工作区")
	}
	return nil
}

func (e *Engine) switchToManualWorkspaceLocked() {
	binding, hasBinding := e.readAccountCloudBinding(ManualAccountID)

	e.mu.Lock()
	e.accountMode = AccountModeManual
	e.activeAccountID = ManualAccountID
	e.accountPUUID = ""
	e.accountName = ""
	e.accountTagLine = ""
	e.cfg.RoomCode = ""
	e.cfg.Pin = ""
	if hasBinding && binding.RoomCode != "" {
		e.cfg.RoomCode = binding.RoomCode
		e.cfg.Pin = binding.Pin
		if binding.ServerURL != "" {
			e.cfg.ServerURL = binding.ServerURL
		}
	}
	e.cloudStatus = "unbound"
	e.cloudError = ""
	e.roomName = ""
	e.hasPin = false
	e.telemetryPausedReason = ""
	e.cloudTelemetryActive = false
	e.liveTelemetrySeq++
	cancelChamp := e.cancelChampPush
	e.cancelChampPush = nil
	verifySrv := e.cfg.ServerURL
	verifyCode := e.cfg.RoomCode
	verifyPin := e.cfg.Pin
	e.mu.Unlock()

	if cancelChamp != nil {
		cancelChamp()
	}
	e.resetSetupSyncForRebind()
	e.damage.SwitchAccountStorage(
		ManualAccountID,
		e.accountSessionPath(ManualAccountID),
		e.remarksFilePath(),
		false,
	)
	e.syncHUD()

	if verifyCode != "" {
		go e.verifyBoundRoomForAccount(ManualAccountID, verifySrv, verifyCode, verifyPin)
	}
}

func (e *Engine) verifyBoundRoomForAccount(expectedAccountID, srv, code, pin string) {
	e.verifyBoundRoom(expectedAccountID, srv, code, pin, false)
}

// verifyBoundRoom checks the bound room and starts mirroring to it. A retry stays silent while the
// server still cannot be reached.
func (e *Engine) verifyBoundRoom(expectedAccountID, srv, code, pin string, retry bool) {
	if !protocol.IsValidRoomCode(code) {
		return
	}
	if retry && e.isNightShuttingDown() {
		return
	}
	vCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	summary, err := e.cloudClient.VerifyRoom(vCtx, srv, code, pin)

	e.mu.Lock()
	if e.activeAccountID != expectedAccountID || e.cfg.RoomCode != code || (retry && e.cloudStatus != "error") {
		e.mu.Unlock()
		return
	}
	if err != nil {
		e.setRoomErrorLocked(err)
		again := e.cloudProblem == roomUnreachable
		e.mu.Unlock()
		switch {
		case !again:
			e.addLog("error", fmt.Sprintf("绑定房间 %s 失败: %v", code, err))
		case !retry:
			e.addLog("warn", fmt.Sprintf("暂时连不上房间 %s，网络恢复后会自动重连: %v", code, err))
		}
		e.syncHUD()
		return
	}
	e.cloudStatus = "connected"
	e.cloudError = ""
	e.cloudProblem = ""
	e.telemetryPausedReason = ""
	e.roomName = summary.Room.Name
	e.hasPin = summary.HasPin
	savePinClear := false
	if !summary.HasPin && e.cfg.Pin != "" {
		e.cfg.Pin = ""
		savePinClear = true
	}
	curSrv := e.cfg.ServerURL
	e.mu.Unlock()

	if savePinClear {
		e.saveAccountCloudBinding(expectedAccountID, AccountCloudBinding{
			ServerURL: curSrv,
			RoomCode:  code,
			Pin:       "",
		})
	}
	e.addLog("ok", fmt.Sprintf("已恢复当前账号绑定的云端房间 %s「%s」", code, summary.Room.Name))
	e.syncHUD()
	e.startRoomSync(curSrv, code, summary.Status)
}

// applyCurrentSummoner atomically applies the logged-in LCU summoner identity, performing full
// per-puuid storage/cloud/cache isolation whenever the active account changes.
func (e *Engine) applyCurrentSummoner(ctx context.Context, client *lcu.Client, info summonerInfo) (accountSwitched bool, firstAcquire bool) {
	e.accountMu.Lock()
	defer e.accountMu.Unlock()
	return e.applyCurrentSummonerLocked(ctx, client, info)
}

// applyCurrentSummonerLocked is applyCurrentSummoner for a caller that holds accountMu.
func (e *Engine) applyCurrentSummonerLocked(ctx context.Context, client *lcu.Client, info summonerInfo) (accountSwitched bool, firstAcquire bool) {
	puuid := lcu.CleanPUUID(info.PUUID)
	accountID := sanitizeAccountID(puuid)
	name := strings.TrimSpace(info.Name)
	tagLine := strings.TrimSpace(info.TagLine)
	if puuid == "" && info.SummonerID == 0 {
		return false, false
	}

	e.mu.RLock()
	prevLocalPUUID := e.localPUUID
	prevAccountID := e.activeAccountID
	prevAccountMode := e.accountMode
	wasCloudActive := e.cloudTelemetryActive
	separate := e.cfg.SeparateAccountLedgers
	e.mu.RUnlock()

	if !separate && puuid != "" {
		return e.applySummonerSharedLocked(ctx, info, puuid, name, tagLine, prevLocalPUUID, prevAccountID, prevAccountMode, wasCloudActive)
	}

	needStorageSwitch := accountID != "" && (prevAccountID != accountID || prevAccountMode == AccountModeManual)
	exitingOfflineSameAccount := accountID != "" && prevAccountID == accountID && prevAccountMode == AccountModeOfflineCheckout
	switchedBetweenRealAccounts := prevLocalPUUID != "" && puuid != "" && prevLocalPUUID != puuid
	firstAcquire = prevLocalPUUID == "" || switchedBetweenRealAccounts || needStorageSwitch

	// If switching from one connected account directly to another while cloud telemetry was live,
	// retract the old room's live banner BEFORE overwriting e.cfg.RoomCode.
	if needStorageSwitch && prevAccountMode == AccountModeAccount && wasCloudActive {
		rCtx, rCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		e.clearCloudLiveTelemetry(rCtx, true)
		rCancel()
	}

	if needStorageSwitch {
		migrated := e.ensureAccountMigrated(puuid, accountID, name)
		binding, hasBinding := e.readAccountCloudBinding(accountID)
		clearMatchTrackers := switchedBetweenRealAccounts || (prevAccountMode == AccountModeOfflineCheckout && prevAccountID != accountID)

		e.mu.Lock()
		// If the user explicitly bound a cloud room in THIS process while LOL wasn't open yet:
		// - Force=true (hexaram://connect or CLI --room) hands off to the first logged-in account.
		// - Force=false (manual UI BindRoom before LOL login) hands off ONLY if the account has no
		//   saved binding of its own, so manual offline use never overwrites an existing account's room.
		var sessionBind *AccountCloudBinding
		var preserveConnected bool
		var prevRoomName string
		var prevHasPin bool
		if prevAccountMode == AccountModeManual && e.pendingSessionBind != nil && e.pendingSessionBind.RoomCode != "" {
			cp := *e.pendingSessionBind
			e.pendingSessionBind = nil
			if cp.Force || !hasBinding || binding.RoomCode == "" {
				sessionBind = &cp
				if e.cloudStatus == "connected" && e.cfg.RoomCode == cp.RoomCode {
					preserveConnected = true
					prevRoomName = e.roomName
					prevHasPin = e.hasPin
				}
			}
		}

		e.summonerProfileCache = make(map[string]cachedProfile)
		e.assetCache = make(map[string]cachedAsset)
		if clearMatchTrackers {
			e.seenGameIDs = make(map[string]bool)
			e.capturedGameIDs = make(map[string]bool)
			e.inFlightEog = make(map[string]bool)
			e.lastActiveGameID = ""
			e.lastActiveGIDReachedInGame = false
			e.gameIDQueriedForMatch = false
			e.postGameSettled = false
		}
		e.seenSeeded = false
		e.lastIngest = nil
		e.lastIngestAt = ""
		e.lastIngestPushed = false
		e.liveTelemetry = nil
		e.floors = nil
		e.floorsGameID = ""
		e.lastChampSelectSig = ""
		e.lobbySkipLabel = ""
		e.sessionSkipLabel = ""
		e.sessionModeKnown = false
		e.sessionModeGID = ""
		e.sessionFetchTried = ""
		e.liveTelemetrySeq++
		cancelChamp := e.cancelChampPush
		e.cancelChampPush = nil

		e.localPUUID = puuid
		if info.SummonerID > 0 {
			e.localSummonerID = info.SummonerID
		} else {
			e.localSummonerID = 0
		}
		e.localGameName = name
		e.localTagLine = tagLine
		e.localProfileIconID = info.ProfileIconID
		e.localLevel = info.Level
		e.lastSummonerCheck = time.Now()

		e.accountMode = AccountModeAccount
		e.activeAccountID = accountID
		e.accountPUUID = puuid
		e.accountName = name
		e.accountTagLine = tagLine

		e.cfg.RoomCode = ""
		e.cfg.Pin = ""
		if sessionBind != nil {
			e.cfg.RoomCode = sessionBind.RoomCode
			e.cfg.Pin = sessionBind.Pin
			if sessionBind.ServerURL != "" {
				e.cfg.ServerURL = sessionBind.ServerURL
			}
		} else if hasBinding && binding.RoomCode != "" {
			e.cfg.RoomCode = binding.RoomCode
			e.cfg.Pin = binding.Pin
			if binding.ServerURL != "" {
				e.cfg.ServerURL = binding.ServerURL
			}
		}
		if preserveConnected {
			e.cloudStatus = "connected"
			e.cloudError = ""
			e.roomName = prevRoomName
			e.hasPin = prevHasPin
			e.telemetryPausedReason = ""
		} else {
			e.cloudStatus = "unbound"
			e.cloudError = ""
			e.roomName = ""
			e.hasPin = false
			e.telemetryPausedReason = ""
		}
		e.cloudTelemetryActive = false
		verifySrv := e.cfg.ServerURL
		verifyCode := e.cfg.RoomCode
		verifyPin := e.cfg.Pin
		needVerify := verifyCode != "" && !preserveConnected
		e.mu.Unlock()

		if sessionBind != nil {
			e.saveAccountCloudBinding(accountID, *sessionBind)
		}
		if cancelChamp != nil {
			cancelChamp()
		}
		e.resetCrewState()
		e.resetSetupSyncForRebind()
		e.damage.SwitchAccountStorage(
			accountID,
			e.accountSessionPath(accountID),
			e.remarksFilePath(),
			true,
		)
		if migrated {
			disp := name
			if disp == "" {
				disp = accountID
			}
			e.addLog("ok", fmt.Sprintf("已将历史旧数据按参战账号无损迁移至「%s」独立目录", disp))
		}
		if switchedBetweenRealAccounts && name != "" {
			e.addLog("info", fmt.Sprintf("检测到切换账号，已瞬间切换至「%s」专属算分板", name))
		} else if name != "" {
			e.addLog("info", fmt.Sprintf("当前登录召唤师: %s", name))
		}
		e.syncHUD()
		if needVerify {
			go e.verifyBoundRoomForAccount(accountID, verifySrv, verifyCode, verifyPin)
		}
		return true, true
	}

	if exitingOfflineSameAccount {
		binding, hasBinding := e.readAccountCloudBinding(accountID)
		e.mu.Lock()
		e.localPUUID = puuid
		if info.SummonerID > 0 {
			e.localSummonerID = info.SummonerID
		}
		if name != "" {
			e.localGameName = name
			e.accountName = name
		}
		e.localTagLine = tagLine
		e.accountTagLine = tagLine
		if info.ProfileIconID > 0 {
			e.localProfileIconID = info.ProfileIconID
		}
		if info.Level > 0 {
			e.localLevel = info.Level
		}
		e.lastSummonerCheck = time.Now()
		e.accountMode = AccountModeAccount
		e.accountPUUID = puuid
		verifyCode := e.cfg.RoomCode
		verifySrv := e.cfg.ServerURL
		verifyPin := e.cfg.Pin
		if verifyCode == "" && hasBinding && binding.RoomCode != "" {
			e.cfg.RoomCode = binding.RoomCode
			e.cfg.Pin = binding.Pin
			if binding.ServerURL != "" {
				e.cfg.ServerURL = binding.ServerURL
			}
			verifyCode = e.cfg.RoomCode
			verifySrv = e.cfg.ServerURL
			verifyPin = e.cfg.Pin
		}
		needVerify := verifyCode != "" && e.cloudStatus != "connected"
		e.mu.Unlock()

		e.damage.SetReadOnly(false)
		if name != "" {
			e.addLog("ok", fmt.Sprintf("客户端已重新登录「%s」，已退出离线清分并恢复可写算分板", name))
		}
		e.syncHUD()
		if needVerify {
			go e.verifyBoundRoomForAccount(accountID, verifySrv, verifyCode, verifyPin)
		}
		return false, true
	}

	// Same account (or PUUID-less metadata update)
	e.mu.Lock()
	if puuid != "" {
		e.localPUUID = puuid
	}
	if info.SummonerID > 0 {
		e.localSummonerID = info.SummonerID
	}
	if name != "" {
		e.localGameName = name
		if e.accountMode == AccountModeAccount {
			e.accountName = name
		}
	}
	if tagLine != "" {
		e.localTagLine = tagLine
		if e.accountMode == AccountModeAccount {
			e.accountTagLine = tagLine
		}
	}
	if info.ProfileIconID > 0 {
		e.localProfileIconID = info.ProfileIconID
	}
	if info.Level > 0 {
		e.localLevel = info.Level
	}
	e.lastSummonerCheck = time.Now()
	e.mu.Unlock()
	e.notifyUI()
	return false, firstAcquire
}

// verifyCurrentSummoner actively re-queries /lol-summoner/v1/current-summoner so silent account
// switches (e.g. client restart or WS event drop on Lobby/None) are caught immediately.
func (e *Engine) verifyCurrentSummoner(ctx context.Context, client *lcu.Client, seedHistory bool) {
	if client == nil {
		return
	}
	qCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	var cur struct {
		PUUID         string      `json:"puuid"`
		SummonerID    json.Number `json:"summonerId"`
		GameName      string      `json:"gameName"`
		DisplayName   string      `json:"displayName"`
		TagLine       string      `json:"tagLine"`
		ProfileIconID json.Number `json:"profileIconId"`
		SummonerLevel json.Number `json:"summonerLevel"`
	}
	if err := client.GetJSON(qCtx, "/lol-summoner/v1/current-summoner", &cur); err != nil {
		return
	}
	name := strings.TrimSpace(cur.GameName)
	if name == "" {
		name = strings.TrimSpace(cur.DisplayName)
	}
	switched, firstAcquire := e.applyCurrentSummoner(ctx, client, summonerInfo{
		PUUID:         cur.PUUID,
		SummonerID:    lcu.SafeInt64(cur.SummonerID),
		Name:          name,
		TagLine:       strings.TrimSpace(cur.TagLine),
		ProfileIconID: int(lcu.SafeInt64(cur.ProfileIconID)),
		Level:         int(lcu.SafeInt64(cur.SummonerLevel)),
	})
	if switched || firstAcquire {
		e.hydrateDictionariesAndHistory(ctx, client, seedHistory, switched || firstAcquire)
		if switched {
			e.pollLobby(qCtx, client)
		}
	}
}
