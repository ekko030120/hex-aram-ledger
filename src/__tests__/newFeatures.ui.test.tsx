import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { AutoEntryModal } from '../components/AutoEntryModal';
import { HeaderBar } from '../components/HeaderBar';
import { HistoryTab } from '../components/HistoryTab';
import { HouseRulesSection } from '../components/HouseRulesSection';
import { LedgerSettlementTab } from '../components/LedgerSettlementTab';
import { LiveSyncModal } from '../components/LiveSyncModal';
import { LobbyTab } from '../components/LobbyTab';
import { RecordRoundTab } from '../components/RecordRoundTab';
import { RoomSettingsTab } from '../components/RoomSettingsTab';
import {
  ReleaseNotesModal,
  UpdateNoticeBanner,
} from '../components/UpdateNoticeBanner';
import { createDemoRoom, createInitialAppState } from '../engine/demoData';
import { createDefaultHouseRuleProfiles } from '../engine/houseRules';
import { DesktopReleaseInfo, MatchIngestPayload } from '../sync/types';

describe('New features UI render checks (House Rules, Live Sync + QR, OCR & LCU Auto Entry)', () => {
  const state = createInitialAppState();
  const room = createDemoRoom();
  const profiles = createDefaultHouseRuleProfiles();

  const sampleIngest: MatchIngestPayload = {
    id: 'ing_1',
    source: 'lcu',
    gameId: '10001',
    queueName: '海克斯大乱斗',
    gameDurationSec: 1105,
    matchOutcome: 'win',
    createdAt: '2026-04-01T12:00:00.000Z',
    players: [
      {
        summonerName: '炫神',
        damage: 55200,
        damageTaken: 24000,
        gold: 15800,
        kills: 15,
        deaths: 6,
        assists: 18,
        healing: 1200,
        pentakills: 0,
        augments: [1025],
      },
    ],
    bannedAugmentsDetected: [
      { summonerName: '炫神', augmentId: 1025, cnName: '俯冲轰炸' },
    ],
    consumed: false,
  };

  it('renders HouseRulesSection & integrated RoomSettingsTab cleanly', () => {
    const html = renderToStaticMarkup(
      <HouseRulesSection
        room={room}
        profiles={profiles}
        defaultProfileId={profiles[0].id}
        onUpsertProfile={() => {}}
        onDeleteProfile={() => {}}
        onSetDefaultProfile={() => {}}
        onApplyProfileToRoom={() => {}}
        onCreateRoomFromProfile={() => {}}
      />
    );
    expect(html).toContain('车队专属家规默认值');
    expect(html).toContain('车队经典 5黑 4抓1 + 禁炸家规');
    expect(html).toContain('从当前房间保存为车队家规');
    expect(html).not.toContain('NaN');

    const settingsHtml = renderToStaticMarkup(
      <RoomSettingsTab
        room={room}
        rooms={state.rooms}
        displayMode="both"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
        houseRuleProfiles={profiles}
        defaultHouseRuleProfileId={profiles[0].id}
        onUpsertHouseRuleProfile={() => {}}
        onDeleteHouseRuleProfile={() => {}}
        onSetDefaultHouseRuleProfile={() => {}}
        onApplyHouseRuleProfile={() => {}}
        onCreateRoomFromProfile={() => {}}
      />
    );
    expect(settingsHtml).toContain('车队专属家规默认值');
    expect(settingsHtml).toContain('把挂管理器');
    expect(settingsHtml).not.toContain('NaN');
  });

  it('renders LiveSyncModal in both offline/disconnected and connected/conflict states', () => {
    const offlineHtml = renderToStaticMarkup(
      <LiveSyncModal
        open
        onClose={() => {}}
        activeRoomName={room.name}
        nickname="大飞"
        onNicknameChange={() => {}}
        serverBaseUrl=""
        onServerBaseUrlChange={() => {}}
        serverOnline={false}
        serverHealth={null}
        networkInfo={null}
        session={null}
        status="offline"
        errorMessage={null}
        participants={[]}
        conflict={null}
        lastSyncedAt={null}
        onProbeServer={async () => false}
        onHostRoom={async () => ({ ok: true })}
        onJoinRoom={async () => ({ ok: true })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
      />
    );
    expect(offlineHtml).toContain('多人跨设备实时联机房间');
    expect(offlineHtml).toContain('npm run server');
    expect(offlineHtml).toContain('房主发起联机');
    expect(offlineHtml).not.toContain('NaN');

    const connectedHtml = renderToStaticMarkup(
      <LiveSyncModal
        open
        onClose={() => {}}
        activeRoomName={room.name}
        nickname="大飞"
        onNicknameChange={() => {}}
        serverBaseUrl=""
        onServerBaseUrlChange={() => {}}
        serverOnline
        serverHealth={{ ok: true, activeRooms: 1, sseClients: 3, uptimeSec: 120 }}
        networkInfo={{
          port: 8787,
          hostname: 'HOST-PC',
          lanAddresses: [{ name: 'WLAN', address: '192.168.1.50' }],
          suggestedOrigins: ['http://192.168.1.50:8787'],
        }}
        session={{
          roomCode: 'AB34CD',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'editor',
          hasPin: true,
          pin: '2468',
          version: 4,
        }}
        status="conflict"
        errorMessage="版本冲突"
        participants={[
          {
            clientId: 'c1',
            nickname: '房主PC',
            role: 'editor',
            connectedAt: '2026-04-01T12:00:00.000Z',
          },
          {
            clientId: 'c2',
            nickname: '手机队友',
            role: 'viewer',
            connectedAt: '2026-04-01T12:01:00.000Z',
          },
        ]}
        conflict={{
          latestVersion: 5,
          room,
          updatedAt: '2026-04-01T12:02:00.000Z',
          message: '版本冲突',
        }}
        lastSyncedAt="2026-04-01T12:01:00.000Z"
        onProbeServer={async () => true}
        onHostRoom={async () => ({ ok: true })}
        onJoinRoom={async () => ({ ok: true })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
      />
    );
    expect(connectedHtml).toContain('AB34CD');
    expect(connectedHtml).toContain('队友协作扫码');
    expect(connectedHtml).toContain('观战只读扫码');
    expect(connectedHtml).toContain('192.168.1.50');
    expect(connectedHtml).toContain('检测到多人同时编辑冲突');
    expect(connectedHtml).toContain('验证口令');
    expect(connectedHtml).not.toContain('NaN');
  });

  it('renders AutoEntryModal (OCR & LCU tabs), HeaderBar with live sync badge, and RecordRoundTab with incoming LCU banner + read-only guard', () => {
    const ocrHtml = renderToStaticMarkup(
      <AutoEntryModal
        open
        initialTab="ocr"
        onClose={() => {}}
        roomPlayers={room.players}
        liveRoomCode="AB34CD"
        pendingIngests={[sampleIngest]}
        onConfirmImport={() => {}}
      />
    );
    expect(ocrHtml).toContain('自动录数扩展中心');
    expect(ocrHtml).toContain('暗色结算界面自动反色增强');
    expect(ocrHtml).toContain('开始浏览器本地 OCR 识别');
    expect(ocrHtml).not.toContain('NaN');

    const lcuHtml = renderToStaticMarkup(
      <AutoEntryModal
        open
        initialTab="lcu"
        onClose={() => {}}
        roomPlayers={room.players}
        liveRoomCode="AB34CD"
        livePin="8888"
        pendingIngests={[sampleIngest]}
        onConfirmImport={() => {}}
      />
    );
    expect(lcuHtml).toContain('companion/lcu_bridge.py');
    expect(lcuHtml).toContain('--room AB34CD --pin 8888');
    expect(lcuHtml).toContain('WeGame');
    expect(lcuHtml).toContain('海克斯大乱斗');
    expect(lcuHtml).not.toContain('NaN');

    const headerHtml = renderToStaticMarkup(
      <HeaderBar
        activeTab="record"
        onTabChange={() => {}}
        rooms={state.rooms}
        activeRoom={room}
        onSelectRoom={() => {}}
        onCreateRoom={() => {}}
        houseRuleProfiles={profiles}
        defaultHouseRuleProfileId={profiles[0].id}
        onCreateRoomFromProfile={() => {}}
        displayMode="both"
        onDisplayModeChange={() => {}}
        zeroSumOk
        roundCount={room.rounds.length}
        liveSyncStatus="connected"
        liveRoomCode="AB34CD"
        liveOnlineCount={5}
        liveRole="editor"
        onOpenLiveSync={() => {}}
      />
    );
    expect(headerHtml).toContain('AB34CD');
    expect(headerHtml).toContain('5人在线');
    expect(headerHtml).not.toContain('NaN');

    const recordHtml = renderToStaticMarkup(
      <RecordRoundTab
        room={room}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        isReadOnlyView
        liveRoomCode="AB34CD"
        pendingIngests={[sampleIngest]}
        onSaveRulesAsRoomDefault={() => {}}
      />
    );
    expect(recordHtml).toContain('收到 Windows LCU 自动推送战绩');
    expect(recordHtml).toContain('只读同步模式');
    expect(recordHtml).toContain('截图 OCR 识别');
    expect(recordHtml).toContain('LCU 自动推数');
    expect(recordHtml).not.toContain('NaN');

    // Read-only viewer mode locks mutations across HistoryTab, LedgerSettlementTab, and RoomSettingsTab too
    const roHistory = renderToStaticMarkup(
      <HistoryTab
        room={room}
        displayMode="both"
        isReadOnlyView
        onEditRound={() => {}}
        onSetVoidScope={() => {}}
        onDeleteRound={() => {}}
      />
    );
    expect(roHistory).not.toContain('整局流局');
    expect(roHistory).not.toContain('删除对局');

    const roLedger = renderToStaticMarkup(
      <LedgerSettlementTab
        state={state}
        room={room}
        displayMode="both"
        isReadOnlyView
        onRecordCheckout={() => {}}
        onDeletePayment={() => {}}
        onImportJson={() => ({ ok: true })}
      />
    );
    expect(roLedger).toContain('只读观战模式已锁定清分操作');
  });

  it('renders cloud multi-table LobbyTab, cloud-mode LiveSyncModal, and settled-table LedgerSettlementTab cleanly', () => {
    const lobbyHtml = renderToStaticMarkup(
      <LobbyTab
        nickname="大飞"
        onNicknameChange={() => {}}
        serverOnline
        serverHealth={{
          ok: true,
          mode: 'cloud',
          publicOrigin: 'https://aram.example.com',
          activeRooms: 3,
          openRooms: 2,
          settledRooms: 1,
          publicRooms: 2,
          sseClients: 11,
          uptimeSec: 600,
        }}
        networkInfo={{
          mode: 'cloud',
          publicOrigin: 'https://aram.example.com',
          port: 8787,
          hostname: '',
          lanAddresses: [],
          suggestedOrigins: ['https://aram.example.com'],
        }}
        session={{
          roomCode: 'TBL001',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'editor',
          hasPin: false,
          pin: '',
          version: 3,
          visibility: 'public',
          status: 'open',
          maxSeats: 5,
        }}
        activeRoom={room}
        participantsCount={4}
        lobbyTables={[
          {
            roomCode: 'TBL001',
            name: '北京上海5黑A桌',
            hostNickname: '大飞',
            status: 'open',
            settledAt: null,
            visibility: 'public',
            hasPin: false,
            playerCount: 4,
            totalPlayers: 4,
            maxSeats: 5,
            roundCount: 3,
            validRounds: 3,
            onlineCount: 4,
            unitLabel: '鸡/羊/牛 (1鸡=10)',
            mainMode: 'grab_1',
            createdAt: '2026-04-01T12:00:00.000Z',
            updatedAt: '2026-04-01T12:30:00.000Z',
          },
          {
            roomCode: 'TBL002',
            name: '深圳内战封账桌',
            hostNickname: '老陈',
            status: 'settled',
            settledAt: '2026-04-01T11:50:00.000Z',
            visibility: 'public',
            hasPin: true,
            playerCount: 10,
            totalPlayers: 10,
            maxSeats: 10,
            roundCount: 5,
            validRounds: 5,
            onlineCount: 1,
            unitLabel: '鸡/羊/牛 (1鸡=100)',
            mainMode: 'custom_10p',
            createdAt: '2026-04-01T10:00:00.000Z',
            updatedAt: '2026-04-01T11:50:00.000Z',
          },
        ]}
        lobbyStats={{
          totalRooms: 3,
          openRooms: 2,
          settledRooms: 1,
          publicRooms: 2,
          onlineClients: 11,
        }}
        lobbyLoading={false}
        recentTables={[
          {
            roomCode: 'PRIV99',
            name: '私密亲友车',
            role: 'editor',
            serverBaseUrl: '',
            status: 'open',
            lastJoinedAt: '2026-04-01T12:20:00.000Z',
          },
        ]}
        houseRuleProfiles={profiles}
        defaultHouseRuleProfileId={profiles[0].id}
        onRefreshLobby={async () => true}
        onProbeServer={async () => true}
        onCreateCloudTable={async () => ({ ok: true, roomCode: 'NEW001' })}
        onJoinTable={async () => ({ ok: true, status: 'open' })}
        onRemoveRecentTable={() => {}}
        onDisconnect={() => {}}
        onGoToTable={() => {}}
        onOpenLiveSyncModal={() => {}}
      />
    );
    expect(lobbyHtml).toContain('云端多桌组局大厅');
    expect(lobbyHtml).toContain('仅做战绩统计与最少步数清分');
    expect(lobbyHtml).toContain('北京上海5黑A桌');
    expect(lobbyHtml).toContain('深圳内战封账桌');
    expect(lobbyHtml).toContain('PRIV99');
    expect(lobbyHtml).toContain('https://aram.example.com/?join=TBL001');
    expect(lobbyHtml).not.toContain('NaN');

    const cloudModalHtml = renderToStaticMarkup(
      <LiveSyncModal
        open
        onClose={() => {}}
        activeRoomName={room.name}
        nickname="大飞"
        onNicknameChange={() => {}}
        serverBaseUrl=""
        onServerBaseUrlChange={() => {}}
        serverOnline
        serverHealth={{
          ok: true,
          mode: 'cloud',
          publicOrigin: 'https://aram.example.com',
          activeRooms: 5,
          sseClients: 18,
          uptimeSec: 900,
        }}
        networkInfo={{
          mode: 'cloud',
          publicOrigin: 'https://aram.example.com',
          port: 8787,
          hostname: '',
          lanAddresses: [],
          suggestedOrigins: ['https://aram.example.com'],
        }}
        session={{
          roomCode: 'CLD888',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'editor',
          hasPin: false,
          pin: '',
          version: 2,
          visibility: 'private',
          status: 'open',
        }}
        status="connected"
        errorMessage={null}
        participants={[]}
        conflict={null}
        lastSyncedAt="2026-04-01T12:00:00.000Z"
        onProbeServer={async () => true}
        onHostRoom={async () => ({ ok: true })}
        onJoinRoom={async () => ({ ok: true })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
        onUpdateTableMeta={async () => ({ ok: true })}
      />
    );
    expect(cloudModalHtml).toContain('https://aram.example.com/?join=CLD888');
    expect(cloudModalHtml).toContain('复制开黑群邀请文案');
    expect(cloudModalHtml).toContain('标记本桌已清分归档');
    expect(cloudModalHtml).not.toContain('192.168.');

    const settledLedgerHtml = renderToStaticMarkup(
      <LedgerSettlementTab
        state={state}
        room={room}
        displayMode="both"
        isReadOnlyView
        liveRoomCode="CLD888"
        tableStatus="settled"
        canToggleTableSettled
        onToggleTableSettled={async () => {}}
        onRecordCheckout={() => {}}
        onDeletePayment={() => {}}
        onImportJson={() => ({ ok: true })}
      />
    );
    expect(settledLedgerHtml).toContain('云端桌 CLD888 已完成清分归档');
    expect(settledLedgerHtml).toContain('重新开启算分');
    expect(settledLedgerHtml).toContain('本桌已清分归档（只读视图）');
    expect(settledLedgerHtml).not.toContain('NaN');

    // Remote group-forming waiting room with only 1 seated host player renders cleanly with 2-player save guard
    const onePlayerRoom = {
      ...room,
      id: 'wait_remote_1p',
      rounds: [],
      persistentHooks: [],
      players: [room.players[0]],
    };
    const waitingRecordHtml = renderToStaticMarkup(
      <RecordRoundTab
        room={onePlayerRoom}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        liveRoomCode="WAIT01"
        publicOrigin="https://aram.example.com"
      />
    );
    expect(waitingRecordHtml).toContain('本局主局玩法');
    expect(waitingRecordHtml).toContain('等待至少 2 人入座后保存');
    expect(waitingRecordHtml).not.toContain('NaN');

    // Desktop assistant download, SHA-256, hexaram:// URI, and live in-game telemetry strip render cleanly
    const assistantModalHtml = renderToStaticMarkup(
      <AutoEntryModal
        open
        initialTab="lcu"
        onClose={() => {}}
        roomPlayers={room.players}
        liveRoomCode="HEX888"
        publicOrigin="https://hd.thewzy.com"
        livePin="2468"
        pendingIngests={[]}
        downloadArtifacts={[
          {
            filename: 'HexAramAssistant.exe',
            size: 7_500_000,
            sha256: 'abc123def456',
            updatedAt: '2026-12-14T08:00:00.000Z',
            url: '/downloads/HexAramAssistant.exe',
          },
        ]}
        onToggleAutoOpenOnIngest={() => {}}
        onConfirmImport={() => {}}
      />
    );
    expect(assistantModalHtml).toContain('下载 Windows 助手 (.exe)');
    expect(assistantModalHtml).toContain('/downloads/HexAramAssistant.exe');
    expect(assistantModalHtml).toContain('abc123def456');
    expect(assistantModalHtml).toContain('hexaram://connect?');
    expect(assistantModalHtml).toContain('本地只读技术边界与风险提示');
    expect(assistantModalHtml).not.toContain('NaN');

    const liveTelemetryHtml = renderToStaticMarkup(
      <RecordRoundTab
        room={room}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        liveRoomCode="HEX888"
        liveTelemetry={{
          active: true,
          phase: 'InProgress',
          source: 'liveclient',
          gameMode: 'KIWI',
          mapName: '嚎哭深渊 · 海克斯大乱斗',
          gameTimeSec: 745,
          damageAvailable: false,
          updatedAt: '2026-12-14T08:30:00.000Z',
          players: [
            {
              summonerName: '炫神',
              championName: '杰斯',
              floor: 1,
              level: 15,
              kills: 12,
              deaths: 4,
              assists: 16,
              cs: 50,
              itemGold: 12400,
              isDead: false,
              respawnTimerSec: 0,
              pentakills: 1,
            },
          ],
          recentEvents: [
            {
              eventName: 'Multikill',
              eventTimeSec: 730,
              killerName: '炫神',
              killStreak: 5,
              summary: '🔥 五杀！炫神 (12:10)',
            },
          ],
        }}
      />
    );
    expect(liveTelemetryHtml).toContain('对局进行中 12:25');
    expect(liveTelemetryHtml).toContain('12,400g');
    expect(liveTelemetryHtml).toContain('五杀×1');
    expect(liveTelemetryHtml).toContain('局末自动读取精准伤害');
    expect(liveTelemetryHtml).not.toContain('NaN');

    // Verify inline rename button, remove-stranger button, and 2+2 OUT seat rendering cleanly
    const mode212Room = createDemoRoom();
    mode212Room.defaultRules.main.mode = 'mode_212';
    const html212 = renderToStaticMarkup(
      <RecordRoundTab
        room={mode212Room}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        onRenamePlayer={() => {}}
        onAddHook={() => {}}
      />
    );
    expect(html212).toContain('自定义主播/好友昵称');
    expect(html212).toContain('移出本局');
    expect(html212).toContain('场外把挂位：不计 2+2 主局');
    expect(html212).not.toContain('NaN');
  });

  it('renders UpdateNoticeBanner (web update, legacy assistant, new release) and ReleaseNotesModal cleanly', () => {
    const sampleRelease: DesktopReleaseInfo = {
      available: true,
      version: '2.2.0',
      filename: 'HexAramAssistant.exe',
      size: 8_800_000,
      sha256: 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2',
      publishedAt: '2026-12-15T10:00:00Z',
      updatedAt: '2026-12-15T10:00:00Z',
      url: '/downloads/HexAramAssistant.exe',
      downloadUrl: 'https://hd.thewzy.com/downloads/HexAramAssistant.exe?v=a1b2c3d4e5f6',
      highlights: '新增桌面内置自动检查与一键热更新',
      notes: ['内置 SHA-256 校验与原地热替换', '网页端提醒旧版桌面助手升级'],
      releasePageUrl: 'https://github.com/ekko030120/hex-aram-ledger/releases/tag/v2.2.0',
      mirrors: ['https://ghfast.top/https://github.com/ekko030120/hex-aram-ledger/releases/download/v2.2.0/HexAramAssistant.exe'],
    };

    // 1. General new release + web update banner
    const htmlGeneral = renderToStaticMarkup(
      <UpdateNoticeBanner
        webUpdateAvailable
        desktopRelease={sampleRelease}
        dismissedDesktopVersion=""
        onOpenReleaseNotes={() => {}}
      />
    );
    expect(htmlGeneral).toContain('网页端已发布新版本');
    expect(htmlGeneral).toContain('立即刷新');
    expect(htmlGeneral).toContain('桌面助手新版 v2.2.0 已发布');
    expect(htmlGeneral).toContain('以前下载过旧版的同学');
    expect(htmlGeneral).not.toContain('NaN');

    // 2. Room connected to legacy v2.0.0/v2.1.0 desktop assistant
    const htmlLegacy = renderToStaticMarkup(
      <UpdateNoticeBanner
        desktopRelease={sampleRelease}
        assistantClient={{
          version: 'legacy',
          isLegacy: true,
          outdated: true,
          latestVersion: '2.2.0',
          seenAt: '2026-12-15T10:05:00Z',
        }}
        isViewingSyncedRoom
        onOpenReleaseNotes={() => {}}
      />
    );
    expect(htmlLegacy).toContain('检测到本桌电脑助手为旧版本');
    expect(htmlLegacy).toContain('复制电脑下载链接');
    expect(htmlLegacy).not.toContain('NaN');

    // 3. Dismissed general banner hides cleanly when dismissed >= release version, and reappears for newer version
    const htmlDismissed = renderToStaticMarkup(
      <UpdateNoticeBanner
        desktopRelease={sampleRelease}
        dismissedDesktopVersion="2.2.0"
      />
    );
    expect(htmlDismissed).toBe('');

    const htmlDismissedOlder = renderToStaticMarkup(
      <UpdateNoticeBanner
        desktopRelease={{ ...sampleRelease, version: '2.1.0' }}
        dismissedDesktopVersion="2.2.0"
      />
    );
    expect(htmlDismissedOlder).toBe('');

    const htmlReappearNewer = renderToStaticMarkup(
      <UpdateNoticeBanner
        desktopRelease={{ ...sampleRelease, version: '2.3.0' }}
        dismissedDesktopVersion="2.2.0"
      />
    );
    expect(htmlReappearNewer).toContain('桌面助手新版 v2.3.0 已发布');

    // 3b. Client-side semver outdated fallback catches newly released desktopRelease even before SSE updates assistantClient.outdated
    const htmlClientDrift = renderToStaticMarkup(
      <UpdateNoticeBanner
        desktopRelease={{ ...sampleRelease, version: '2.3.0' }}
        assistantClient={{
          version: '2.2.0',
          isLegacy: false,
          outdated: false,
          latestVersion: '2.2.0',
          seenAt: '2026-12-15T10:05:00Z',
        }}
        isViewingSyncedRoom
      />
    );
    expect(htmlClientDrift).toContain('本桌电脑助手版本为 v2.2.0，已发布新版 v2.3.0');

    // 4. ReleaseNotesModal displays version, SHA-256, mirrors, and upgrade guidance
    const modalHtml = renderToStaticMarkup(
      <ReleaseNotesModal
        open
        onClose={() => {}}
        desktopRelease={sampleRelease}
      />
    );
    expect(modalHtml).toContain('v2.2.0 更新说明');
    expect(modalHtml).toContain('内置 SHA-256 校验与原地热替换');
    expect(modalHtml).toContain('a1b2c3d4e5f6');
    expect(modalHtml).toContain('GitHub Release');
    expect(modalHtml).not.toContain('NaN');
  });

  it('keeps zero-pixel footprint for absent/expired/info notices on main banner and shows important strip or modal info card on demand', () => {
    const futureIso = new Date(Date.now() + 3600_000).toISOString();
    const pastIso = new Date(Date.now() - 3600_000).toISOString();

    // 1. Absent, expired, or info-level notice renders 0 DOM on main page banner
    expect(renderToStaticMarkup(<UpdateNoticeBanner notice={null} />)).toBe('');
    expect(
      renderToStaticMarkup(
        <UpdateNoticeBanner
          notice={{
            id: 'exp-1',
            level: 'important',
            title: '过期重要公告',
            body: '不应出现',
            expiresAt: pastIso,
          }}
        />
      )
    ).toBe('');
    expect(
      renderToStaticMarkup(
        <UpdateNoticeBanner
          notice={{
            id: 'info-1',
            level: 'info',
            title: '轻量提示',
            body: '仅放弹窗不占主屏',
            expiresAt: futureIso,
          }}
        />
      )
    ).toBe('');

    // 2. Active important notice renders compact 1-line dismissible strip, and disappears once dismissed by id
    const impNotice = {
      id: 'imp-250',
      level: 'important' as const,
      title: '维护通知',
      body: '服务器将于 04:00 重启 2 分钟',
      expiresAt: futureIso,
    };
    const impHtml = renderToStaticMarkup(
      <UpdateNoticeBanner notice={impNotice} dismissedNoticeIds={[]} />
    );
    expect(impHtml).toContain('维护通知');
    expect(impHtml).toContain('服务器将于 04:00 重启 2 分钟');

    expect(
      renderToStaticMarkup(
        <UpdateNoticeBanner notice={impNotice} dismissedNoticeIds={['imp-250']} />
      )
    ).toBe('');

    // 3. Info notice renders cleanly inside ReleaseNotesModal (and expired info notice does not)
    const infoModalHtml = renderToStaticMarkup(
      <ReleaseNotesModal
        open
        onClose={() => {}}
        notice={{
          id: 'info-modal-1',
          level: 'info',
          title: '版本公告',
          body: '欢迎体验 v2.5.0 多账号强隔离',
          expiresAt: futureIso,
        }}
      />
    );
    expect(infoModalHtml).toContain('版本公告');
    expect(infoModalHtml).toContain('欢迎体验 v2.5.0 多账号强隔离');

    const expiredInfoModalHtml = renderToStaticMarkup(
      <ReleaseNotesModal
        open
        onClose={() => {}}
        notice={{
          id: 'info-modal-exp',
          level: 'info',
          title: '旧公告',
          body: '已过期不显示',
          expiresAt: pastIso,
        }}
      />
    );
    expect(expiredInfoModalHtml).not.toContain('旧公告');
  });
});
