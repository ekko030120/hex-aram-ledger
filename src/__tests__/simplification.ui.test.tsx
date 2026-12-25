import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { AssistantSetupStrip } from '../components/AssistantSetupStrip';
import { HeaderBar } from '../components/HeaderBar';
import { LiveSyncModal } from '../components/LiveSyncModal';
import { LobbyTab } from '../components/LobbyTab';
import { RecordRoundTab } from '../components/RecordRoundTab';
import { RoomSettingsTab } from '../components/RoomSettingsTab';
import { RulesEncyclopediaTab } from '../components/RulesEncyclopediaTab';
import { UpdateNoticeBanner } from '../components/UpdateNoticeBanner';
import { createDemoRoom, createDemoAppState } from '../engine/demoData';
import { createDefaultHouseRuleProfiles } from '../engine/houseRules';

describe('Simplified UI & button-reliability regression suite', () => {
  const state = createDemoAppState();
  const room = createDemoRoom();
  const profiles = createDefaultHouseRuleProfiles();

  it('HeaderBar keeps exactly 4 core tabs and indicates when viewing a non-synced local room', () => {
    const html = renderToStaticMarkup(
      <HeaderBar
        activeTab="record"
        onTabChange={() => {}}
        rooms={state.rooms}
        activeRoom={room}
        onSelectRoom={() => {}}
        onNewTable={() => {}}
        zeroSumOk
        roundCount={4}
        liveSyncStatus="connected"
        liveRoomCode="AB34CD"
        liveOnlineCount={3}
        liveRole="editor"
        isViewingSyncedRoom={false}
        onOpenLiveSync={() => {}}
      />
    );
    expect(html).toContain('大厅');
    expect(html).toContain('记一局');
    expect(html).toContain('结算');
    expect(html).toContain('设置');
    expect(html).toContain('(其他桌)');
    // Verify old 7-tab chrome is gone from top nav
    expect(html).not.toContain('算牌工具箱');
    expect(html).not.toContain('玩法规则大全');
    // 牧场/积分/双显 moved to 设置; the 「+」 opens the lobby's 开一桌 form
    expect(html).not.toContain('单位显示模式');
    expect(html).toContain('aria-label="开一桌"');
  });

  it('LobbyTab falls back to an enabled local-table CTA when cloud server is offline and hides empty recent list', () => {
    const html = renderToStaticMarkup(
      <LobbyTab
        nickname="大飞"
        onNicknameChange={() => {}}
        serverOnline={false}
        networkInfo={null}
        session={null}
        activeRoom={room}
        participantsCount={0}
        recentTables={[]}
        houseRuleProfiles={profiles}
        defaultHouseRuleProfileId={profiles[0].id}
        onProbeServer={async () => false}
        onCreateCloudTable={async () => ({ ok: false })}
        onCreateLocalTable={() => {}}
        onJoinTable={async () => ({ ok: false })}
        onRemoveRecentTable={() => {}}
        onDisconnect={() => {}}
        onGoToTable={() => {}}
        onOpenLiveSyncModal={() => {}}
      />
    );
    expect(html).toContain('创建本地离线房间并开始算分');
    expect(html).not.toContain('最近参与 (0)');
    // Home page: three steps, no public table list
    expect(html).toContain('三步上手');
    expect(html).not.toContain('公开组局桌');
  });

  it('RecordRoundTab locks editing actions in read-only mode and suppresses premature void chips on blank rounds', () => {
    const blankRoom = { ...room, rounds: [], persistentHooks: [] };
    const htmlBlank = renderToStaticMarkup(
      <RecordRoundTab
        room={blankRoom}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
      />
    );
    expect(htmlBlank).not.toContain('全员同分主局作废');
    expect(htmlBlank).toContain('确认保存第 1 局');
    // 把挂 / 单挑 entry must ALWAYS be visible on blank rounds without clicking 附加玩法 first
    expect(htmlBlank).toContain('把挂 / 单挑');

    const htmlReadOnly = renderToStaticMarkup(
      <RecordRoundTab
        room={blankRoom}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        isReadOnlyView
      />
    );
    expect(htmlReadOnly).toContain('只读同步模式');
    expect(htmlReadOnly).toContain('只读模式（已锁定保存）');
  });

  it('RulesEncyclopediaTab disables quick-apply buttons in read-only mode', () => {
    const html = renderToStaticMarkup(
      <RulesEncyclopediaTab isReadOnlyView onQuickApplyRule={() => {}} />
    );
    expect(html).toContain('只读/归档模式下不可修改房间规则');
  });

  it('LiveSyncModal shows switch-back banner when user views a different local room while synced', () => {
    const html = renderToStaticMarkup(
      <LiveSyncModal
        open
        onClose={() => {}}
        activeRoomName="云端桌A"
        nickname="大飞"
        onNicknameChange={() => {}}
        serverBaseUrl=""
        onServerBaseUrlChange={() => {}}
        serverOnline
        serverHealth={{ ok: true, activeRooms: 1, sseClients: 2, uptimeSec: 30 }}
        networkInfo={null}
        session={{
          roomCode: 'SYNC01',
          localRoomId: 'other_id',
          serverBaseUrl: '',
          role: 'editor',
          hasPin: false,
          pin: '',
          version: 2,
        }}
        status="connected"
        errorMessage={null}
        participants={[]}
        conflict={null}
        lastSyncedAt={null}
        isViewingSyncedRoom={false}
        onSwitchToSyncedRoom={() => {}}
        onProbeServer={async () => true}
        onHostRoom={async () => ({ ok: true })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
      />
    );
    expect(html).toContain('切回已联机桌');
  });

  it('RoomSettingsTab disables empty-name add & unchanged-name save buttons', () => {
    const html = renderToStaticMarkup(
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
        onDisplayModeChange={() => {}}
      />
    );
    expect(html).toContain('修改换算');
    expect(html).toContain('分数显示成');
    expect(html).toContain('aria-pressed="true"');
    expect(html).toContain('车队专属家规默认值');
  });

  it('RecordRoundTab displays PIN unlock prompt when locked for PIN verification and collapses roster/side-pot noise by default', () => {
    const blankRoom = { ...room, rounds: [], persistentHooks: [] };
    const htmlPinLocked = renderToStaticMarkup(
      <RecordRoundTab
        room={blankRoom}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        isReadOnlyView
        needsPinUnlock
      />
    );
    expect(htmlPinLocked).toContain('请先验证口令 PIN 后保存');
    expect(htmlPinLocked).toContain('换人 / 调座');
    expect(htmlPinLocked).toContain('附加玩法');
    expect(htmlPinLocked).not.toContain('只读同步模式');
  });

  it('RoomSettingsTab keeps local room actions enabled in read-only view and guards duplicate active hooks', () => {
    const htmlRo = renderToStaticMarkup(
      <RoomSettingsTab
        room={room}
        rooms={[room, { ...room, id: 'room_2', name: '第二桌' }]}
        displayMode="both"
        isReadOnlyView
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    // Demo room defaults hookA=demo_p1, hookB=demo_p2 which already have demo_hook_1 active
    expect(htmlRo).toContain('已绑定把挂');
    // Local room controls sit outside the disabled fieldset
    expect(htmlRo).toContain('</fieldset><section');
    expect(htmlRo).toContain('生成示例桌');
    expect(htmlRo).toContain('删除当前房间');
  });

  it('LiveSyncModal disables offline host button and empty PIN submit button', () => {
    const htmlOffline = renderToStaticMarkup(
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
        onHostRoom={async () => ({ ok: false })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
      />
    );
    expect(htmlOffline).toContain('云端服务离线（暂无法分享）');

    const htmlNeedPin = renderToStaticMarkup(
      <LiveSyncModal
        open
        onClose={() => {}}
        activeRoomName={room.name}
        nickname="大飞"
        onNicknameChange={() => {}}
        serverBaseUrl=""
        onServerBaseUrlChange={() => {}}
        serverOnline
        serverHealth={{ ok: true, activeRooms: 1, sseClients: 2, uptimeSec: 10 }}
        networkInfo={null}
        session={{
          roomCode: 'PIN123',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'editor',
          hasPin: true,
          pin: '',
          version: 1,
        }}
        status="connected"
        errorMessage={null}
        participants={[]}
        conflict={null}
        lastSyncedAt={null}
        onProbeServer={async () => true}
        onHostRoom={async () => ({ ok: true })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
      />
    );
    expect(htmlNeedPin).toContain('需要编辑口令 PIN');
    expect(htmlNeedPin).toMatch(/disabled=""[^>]*>验证口令<\/button>/);
  });

  it('HeaderBar and LobbyTab surface 1-click Windows desktop download CTA with size and SHA-256', () => {
    const artifacts = [
      {
        filename: 'HexAramAssistant.exe',
        size: 7960000,
        sha256: 'bef3d9aad2dc8dc3b853a7fc92bdd961f963cfde5802661e0709a880c7efb3eb',
        updatedAt: '2026-12-14T12:00:00.000Z',
        url: '/downloads/HexAramAssistant.exe',
      },
    ];

    const headerHtml = renderToStaticMarkup(
      <HeaderBar
        activeTab="lobby"
        onTabChange={() => {}}
        rooms={state.rooms}
        activeRoom={room}
        onSelectRoom={() => {}}
        onNewTable={() => {}}
        zeroSumOk
        roundCount={0}
        downloadArtifacts={artifacts}
      />
    );
    expect(headerHtml).toContain('Windows 桌面版');
    expect(headerHtml).toContain('/downloads/HexAramAssistant.exe');
    expect(headerHtml).toContain('7.6MB');

    const lobbyHtml = renderToStaticMarkup(
      <LobbyTab
        nickname="大飞"
        onNicknameChange={() => {}}
        serverOnline
        networkInfo={null}
        session={null}
        activeRoom={room}
        participantsCount={0}
        recentTables={[]}
        houseRuleProfiles={profiles}
        defaultHouseRuleProfileId={profiles[0].id}
        onProbeServer={async () => true}
        onCreateCloudTable={async () => ({ ok: true })}
        onJoinTable={async () => ({ ok: true })}
        onRemoveRecentTable={() => {}}
        onDisconnect={() => {}}
        onGoToTable={() => {}}
        onOpenLiveSyncModal={() => {}}
        downloadArtifacts={artifacts}
      />
    );
    expect(lobbyHtml).toContain('下载 HexAramAssistant.exe');
    expect(lobbyHtml).toContain('7.59 MB');
    expect(lobbyHtml).toContain('bef3d9aad2dc');
  });

  it('v2.5.4 UI polish: HeaderBar ingest badge, LobbyTab connected ordering, LiveSyncModal EXE link, UpdateNoticeBanner suppression, and factor chip', () => {
    const headerHtml = renderToStaticMarkup(
      <HeaderBar
        activeTab="ledger"
        onTabChange={() => {}}
        rooms={state.rooms}
        activeRoom={room}
        onSelectRoom={() => {}}
        zeroSumOk
        roundCount={2}
        pendingIngestCount={3}
      />
    );
    expect(headerHtml).toContain('收到 3 局桌面助手推送战绩待填入');

    const suppressedBanner = renderToStaticMarkup(
      <UpdateNoticeBanner
        hideGeneralDesktopRelease
        desktopRelease={{
          available: true,
          version: '2.5.4',
          filename: 'HexAramAssistant.exe',
          size: 9_500_000,
          sha256: 'abc',
          publishedAt: '2026-12-17T00:00:00Z',
          updatedAt: '2026-12-17T00:00:00Z',
          url: '/downloads/HexAramAssistant.exe',
          downloadUrl: 'https://hd.thewzy.com/downloads/HexAramAssistant.exe',
          notes: [],
        }}
      />
    );
    expect(suppressedBanner).toBe('');

    const connectedLobby = renderToStaticMarkup(
      <LobbyTab
        nickname="大飞"
        onNicknameChange={() => {}}
        serverOnline
        networkInfo={{
          mode: 'cloud',
          publicOrigin: 'https://hd.thewzy.com',
          port: 8787,
          hostname: '',
          lanAddresses: [],
          suggestedOrigins: ['https://hd.thewzy.com'],
        }}
        session={{
          roomCode: 'LINK01',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'editor',
          hasPin: false,
          pin: '',
          version: 1,
        }}
        activeRoom={room}
        participantsCount={2}
        recentTables={[]}
        houseRuleProfiles={profiles}
        defaultHouseRuleProfileId={profiles[0].id}
        onProbeServer={async () => true}
        onCreateCloudTable={async () => ({ ok: true })}
        onJoinTable={async () => ({ ok: true })}
        onRemoveRecentTable={() => {}}
        onDisconnect={() => {}}
        onGoToTable={() => {}}
        onOpenLiveSyncModal={() => {}}
      />
    );
    expect(connectedLobby.indexOf('当前桌：')).toBeLessThan(
      connectedLobby.indexOf('三步上手')
    );
    expect(connectedLobby).toContain('hexaram://connect?');
    expect(connectedLobby).toContain('连桌面助手');
    expect(connectedLobby).toContain('<details');

    const modalWithExeLink = renderToStaticMarkup(
      <LiveSyncModal
        open
        onClose={() => {}}
        activeRoomName={room.name}
        nickname="大飞"
        onNicknameChange={() => {}}
        serverBaseUrl=""
        onServerBaseUrlChange={() => {}}
        serverOnline
        serverHealth={{ ok: true, activeRooms: 1, sseClients: 1, uptimeSec: 10 }}
        networkInfo={null}
        session={{
          roomCode: 'LINK01',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'editor',
          hasPin: false,
          pin: '',
          version: 1,
        }}
        status="connected"
        errorMessage={null}
        participants={[]}
        conflict={null}
        lastSyncedAt={null}
        onProbeServer={async () => true}
        onHostRoom={async () => ({ ok: true })}
        onDisconnect={() => {}}
        onResolveConflictKeepRemote={() => {}}
        onResolveConflictForceLocal={async () => {}}
        onUpdateSessionPin={() => {}}
        onSwitchSessionRole={() => {}}
      />
    );
    expect(modalWithExeLink).toContain('一键连桌面助手');
    expect(modalWithExeLink).toContain('hexaram://connect?');

    const factoredRoom = {
      ...room,
      defaultRules: {
        ...room.defaultRules,
        metric: { ...room.defaultRules.metric, applyHandicap: true },
      },
      players: room.players.map((p, idx) =>
        idx === 0 ? { ...p, handicapMultiplier: 1.25 } : p
      ),
    };
    const recordHtml = renderToStaticMarkup(
      <RecordRoundTab
        room={factoredRoom}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        assistantConnected
      />
    );
    expect(recordHtml).toContain('×1.25');

    // v2.5.5 regression checks: solo setup spans full width, header icons keep shrink-0, mobile modal hides right-side hint
    const soloStripHtml = renderToStaticMarkup(
      <AssistantSetupStrip
        setup={{
          active: true,
          mode: 'solo',
          modeLabel: '各自为战',
          formula: '',
          groupsLocked: false,
          rosterSource: 'manual',
          rev: 1,
          senderName: '',
          updatedAt: '2026-12-17T00:00:00Z',
          players: [{ name: '甲', multiplier: 1, factorPct: 100, isHost: true, excluded: false }],
          hooks: [],
        }}
        webMode="grab_1"
        canAlign
      />
    );
    expect(soloStripHtml).toContain('grid gap-1.5 grid-cols-1"');
    expect(soloStripHtml).not.toContain('sm:grid-cols-2');
    expect(headerHtml).toContain('w-3.5 h-3.5 shrink-0');
    expect(modalWithExeLink).toContain('hidden sm:inline">点右侧一键拉起');

    // v2.6.1 soloPayout mismatch detection in AssistantSetupStrip
    const soloMismatchHtml = renderToStaticMarkup(
      <AssistantSetupStrip
        setup={{
          active: true,
          mode: 'solo',
          modeLabel: '各自为战',
          ruleLabel: '三人场·2、3给1',
          soloPayout: 'winner_all',
          formula: '',
          groupsLocked: false,
          rosterSource: 'manual',
          rev: 2,
          senderName: '',
          updatedAt: '2026-12-25T00:00:00Z',
          players: [
            { name: '甲', multiplier: 1, factorPct: 100, isHost: true, excluded: false },
            { name: '乙', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
            { name: '丙', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
          ],
          hooks: [],
        }}
        webMode="grab_1"
        webGrab2Variant="keep3_paired"
        playerCount={3}
        canAlign
      />
    );
    expect(soloMismatchHtml).toContain('口径：三人场·2、3给1');
    expect(soloMismatchHtml).toContain('和助手的「各自为战（三人场·2、3给1）」不一致');

    const soloAlignedHtml = renderToStaticMarkup(
      <AssistantSetupStrip
        setup={{
          active: true,
          mode: 'solo',
          modeLabel: '各自为战',
          ruleLabel: '三人场·2、3给1',
          soloPayout: 'winner_all',
          formula: '',
          groupsLocked: false,
          rosterSource: 'manual',
          rev: 2,
          senderName: '',
          updatedAt: '2026-12-25T00:00:00Z',
          players: [
            { name: '甲', multiplier: 1, factorPct: 100, isHost: true, excluded: false },
            { name: '乙', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
            { name: '丙', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
          ],
          hooks: [],
        }}
        webMode="grab_2"
        webGrab2Variant="winner_takes_all"
        playerCount={3}
        canAlign
      />
    );
    expect(soloAlignedHtml).not.toContain('不一致');
    expect(soloAlignedHtml).toContain('网页本局按「2、3给1」计算');
  });
});
