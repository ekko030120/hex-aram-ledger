package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/lcu"
)

// One ledger for every account (the default).
//
// Friends often swap accounts during a night, and who played is read from the room, not from which
// account is logged in on this computer. So by default every account here writes into the same
// ledger (stored in accounts/_manual), 「按日期」 keeps one archive, and the cloud room stays bound
// across account switches and client restarts. 「每个登录账号各用各的算分板」 (SeparateAccountLedgers) turns
// on one ledger per account instead, for several people sharing one computer.

// sharedLedgerSources lists every other ledger on this computer that belongs in the shared one: the
// files of versions before 2.5 and each account's own folder.
func (e *Engine) sharedLedgerSources() []damage.WorkspaceSource {
	if e.dataDir == "" {
		return nil
	}
	srcs := []damage.WorkspaceSource{{
		SessionPath: filepath.Join(e.dataDir, "damage_session.json"),
		ArchivePath: filepath.Join(e.dataDir, "damage_archive.json"),
	}}
	for _, id := range e.accountFolderIDs() {
		srcs = append(srcs, damage.WorkspaceSource{
			SessionPath: e.accountSessionPath(id),
			ArchivePath: e.accountArchivePath(id),
		})
	}
	return srcs
}

// accountFolderIDs lists the per-account folders under accounts/ (not the shared one).
func (e *Engine) accountFolderIDs() []string {
	entries, err := os.ReadDir(filepath.Join(e.dataDir, "accounts"))
	if err != nil {
		return nil
	}
	ids := make([]string, 0, len(entries))
	for _, de := range entries {
		if de.IsDir() && de.Name() != ManualAccountID {
			ids = append(ids, de.Name())
		}
	}
	sort.Strings(ids)
	return ids
}

// rememberSharedAbsorbed records merged source items so they are never merged again.
func rememberSharedAbsorbed(st *legacyMigrationState, keys []string) bool {
	changed := false
	for _, k := range keys {
		if st.SharedAbsorbed[k] {
			continue
		}
		if st.SharedAbsorbed == nil {
			st.SharedAbsorbed = make(map[string]bool)
		}
		st.SharedAbsorbed[k] = true
		changed = true
	}
	return changed
}

// adoptSharedCloudBinding gives the shared ledger a cloud room once, if it has none: the room bound
// most recently on any account, else the room of versions before 2.5. Unbinding later is respected.
func (e *Engine) adoptSharedCloudBinding(st *legacyMigrationState) bool {
	if st.SharedBindingAdopted {
		return false
	}
	st.SharedBindingAdopted = true
	if b, ok := e.readAccountCloudBinding(ManualAccountID); ok && b.RoomCode != "" {
		return true
	}
	var best AccountCloudBinding
	for _, id := range e.accountFolderIDs() {
		if b, ok := e.readAccountCloudBinding(id); ok && b.RoomCode != "" && (best.RoomCode == "" || b.UpdatedAt > best.UpdatedAt) {
			best = b
		}
	}
	if best.RoomCode == "" && !st.LegacyCloudClaimed && st.LegacyRoomCode != "" {
		best = AccountCloudBinding{ServerURL: st.LegacyServerURL, RoomCode: st.LegacyRoomCode, Pin: st.LegacyPin}
		st.LegacyCloudClaimed = true
	}
	if best.RoomCode != "" {
		e.saveAccountCloudBinding(ManualAccountID, best)
	}
	return true
}

// sharedMergeLog tells what bringing an old save back and folding the other ledgers in did, or ""
// when nothing new arrived.
func sharedMergeLog(restored damage.CopyResult, merged damage.AbsorbResult) string {
	parts := make([]string, 0, 4)
	if restored.Rounds > 0 {
		parts = append(parts, fmt.Sprintf("旧版本存的 %d 局", restored.Rounds))
	}
	if restored.Nights > 0 {
		parts = append(parts, fmt.Sprintf("旧版本「按日期」里的 %d 晚", restored.Nights))
	}
	if n := merged.TonightRounds + merged.ArchivedRounds; n > 0 {
		parts = append(parts, fmt.Sprintf("各账号的 %d 局", n))
	}
	if merged.Nights > 0 {
		parts = append(parts, fmt.Sprintf("各账号「按日期」里的 %d 晚", merged.Nights))
	}
	if len(parts) == 0 {
		return ""
	}
	return "已把" + strings.Join(parts, "、") + "合到同一个算分板，重复的局不会算两次"
}

// applySummonerSharedLocked applies the logged-in summoner while every account shares one ledger:
// switching accounts keeps tonight's games, the 「按日期」 archive and the cloud room; only what
// belongs to one login (match trackers, crew detection, caches) starts over. Caller holds accountMu.
func (e *Engine) applySummonerSharedLocked(ctx context.Context, info summonerInfo, puuid, name, tagLine, prevLocalPUUID, prevAccountID, prevAccountMode string, wasCloudActive bool) (accountSwitched bool, firstAcquire bool) {
	if prevAccountID != "" && prevAccountID != ManualAccountID {
		// Still on an account's own ledger from the per-account option (e.g. its read-only offline view).
		e.switchToSharedLedgerLocked(ctx)
		e.mu.RLock()
		prevAccountMode = e.accountMode
		e.mu.RUnlock()
	}
	switched := prevLocalPUUID != "" && prevLocalPUUID != puuid
	firstAcquire = prevLocalPUUID == "" || switched || prevAccountMode != AccountModeAccount
	if switched && wasCloudActive {
		rCtx, rCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		e.clearCloudLiveTelemetry(rCtx, true)
		rCancel()
	}

	e.mu.Lock()
	// A room handed over by a hexaram:// link or --room before LOL was open belongs to the shared
	// ledger now; a room bound in the UI is already saved there.
	var handoff *AccountCloudBinding
	if e.pendingSessionBind != nil {
		if e.pendingSessionBind.Force && e.pendingSessionBind.RoomCode != "" {
			cp := *e.pendingSessionBind
			handoff = &cp
		}
		e.pendingSessionBind = nil
	}
	var cancelChamp context.CancelFunc
	if switched {
		e.seenGameIDs = make(map[string]bool)
		e.capturedGameIDs = make(map[string]bool)
		e.inFlightEog = make(map[string]bool)
		e.lastActiveGameID = ""
		e.lastActiveGIDReachedInGame = false
		e.gameIDQueriedForMatch = false
		e.postGameSettled = false
		e.seenSeeded = false
		e.summonerProfileCache = make(map[string]cachedProfile)
		e.assetCache = make(map[string]cachedAsset)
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
		e.cloudTelemetryActive = false
		e.liveTelemetrySeq++
		cancelChamp = e.cancelChampPush
		e.cancelChampPush = nil
		e.localSummonerID = 0
		e.localGameName = ""
		e.localTagLine = ""
		e.localProfileIconID = 0
		e.localLevel = 0
	}
	e.localPUUID = puuid
	if info.SummonerID > 0 {
		e.localSummonerID = info.SummonerID
	}
	if name != "" {
		e.localGameName = name
	}
	if tagLine != "" {
		e.localTagLine = tagLine
	}
	if info.ProfileIconID > 0 {
		e.localProfileIconID = info.ProfileIconID
	}
	if info.Level > 0 {
		e.localLevel = info.Level
	}
	e.lastSummonerCheck = time.Now()
	e.accountMode = AccountModeAccount
	e.activeAccountID = ManualAccountID
	e.accountPUUID = puuid
	e.accountName = e.localGameName
	e.accountTagLine = e.localTagLine
	e.mu.Unlock()

	if cancelChamp != nil {
		cancelChamp()
	}
	if handoff != nil {
		e.saveAccountCloudBinding(ManualAccountID, *handoff)
	}
	if switched {
		e.resetCrewState()
		disp := name
		if disp == "" {
			disp = "新账号"
		}
		e.addLog("info", fmt.Sprintf("检测到切换账号「%s」：继续记在同一个算分板里（按房间里的人算，今晚的局都还在）", disp))
	} else if firstAcquire && name != "" {
		e.addLog("info", fmt.Sprintf("当前登录召唤师: %s", name))
	}
	if firstAcquire {
		e.syncHUD()
	} else {
		e.notifyUI()
	}
	return firstAcquire, firstAcquire
}

// switchToSharedLedgerLocked moves this computer onto the one shared ledger: if an account's own
// ledger is loaded it is swapped for the shared one, then every other ledger on this computer is
// folded in (nothing lost, nothing twice). The current login, if any, stays. Caller holds accountMu.
func (e *Engine) switchToSharedLedgerLocked(ctx context.Context) {
	e.mu.RLock()
	prevID := e.activeAccountID
	prevMode := e.accountMode
	wasCloudActive := e.cloudTelemetryActive
	loggedIn := e.localPUUID != "" && prevMode == AccountModeAccount
	puuid, name, tagLine := e.localPUUID, e.localGameName, e.localTagLine
	e.mu.RUnlock()

	if prevID != "" && prevID != ManualAccountID {
		if prevMode == AccountModeAccount && wasCloudActive {
			rCtx, rCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			e.clearCloudLiveTelemetry(rCtx, true)
			rCancel()
		}
		e.switchToManualWorkspaceLocked()
		if loggedIn {
			e.mu.Lock()
			e.accountMode = AccountModeAccount
			e.accountPUUID = puuid
			e.accountName = name
			e.accountTagLine = tagLine
			e.mu.Unlock()
		}
	}

	e.migrationMu.Lock()
	st := e.readLegacyMigrationState()
	res, err := e.damage.AbsorbWorkspaces(e.sharedLedgerSources(), st.SharedAbsorbed)
	dirty := false
	if err == nil && rememberSharedAbsorbed(&st, res.Keys) {
		dirty = true
	}
	if dirty {
		e.saveLegacyMigrationState(st)
	}
	e.migrationMu.Unlock()

	if err != nil {
		e.addLog("warn", "合并各账号的记录没完成："+err.Error()+"（下次启动助手会再合并）")
	} else if msg := sharedMergeLog(damage.CopyResult{}, res); msg != "" {
		e.addLog("ok", msg)
	}
	e.syncHUD()
}

// SetSeparateAccountLedgers switches between one ledger for every account on this computer (off, the
// default) and one ledger per logged-in account (on, for several people sharing this computer).
// Turning it off folds every account's own ledger into the shared one.
func (e *Engine) SetSeparateAccountLedgers(ctx context.Context, on bool) {
	var client *lcu.Client
	func() {
		e.accountMu.Lock()
		defer e.accountMu.Unlock()

		e.mu.Lock()
		if e.cfg.SeparateAccountLedgers == on {
			e.mu.Unlock()
			return
		}
		e.cfg.SeparateAccountLedgers = on
		e.saveConfigLocked()
		info := summonerInfo{
			PUUID:         e.localPUUID,
			SummonerID:    e.localSummonerID,
			Name:          e.localGameName,
			TagLine:       e.localTagLine,
			ProfileIconID: e.localProfileIconID,
			Level:         e.localLevel,
		}
		loggedIn := e.localPUUID != "" && e.accountMode == AccountModeAccount
		e.mu.Unlock()

		if on {
			e.addLog("info", "已改为每个登录账号各用各的算分板：之前的记录留在共用算分板里（客户端关着时能看到），关掉这个选项会再合并回来")
			if loggedIn {
				e.applyCurrentSummonerLocked(ctx, nil, info)
				e.mu.RLock()
				client = e.lcuClient
				e.mu.RUnlock()
			}
			return
		}
		e.addLog("info", "已改回本机所有账号共用同一个算分板：换号、关客户端都不拆开，按房间里的人算")
		e.switchToSharedLedgerLocked(ctx)
		if loggedIn {
			e.mu.RLock()
			client = e.lcuClient
			e.mu.RUnlock()
		}
	}()
	if client != nil {
		e.pollLobby(ctx, client) // the account's own ledger starts empty: read the room right away
	}
}
