import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { HeaderBar } from '../components/HeaderBar';
import { LedgerSettlementTab } from '../components/LedgerSettlementTab';
import { LiveSyncModal } from '../components/LiveSyncModal';
import { LobbyTab } from '../components/LobbyTab';
import { AutoScoreNotice, NightBoardGames, NightBoardSummary } from '../components/NightBoardView';
import { RecordRoundTab } from '../components/RecordRoundTab';
import { RoomSettingsTab } from '../components/RoomSettingsTab';
import { RulesEncyclopediaTab } from '../components/RulesEncyclopediaTab';
import { TableSealStrip } from '../components/TableSealStrip';
import { createDemoAppState, createDemoRoom } from '../engine/demoData';
import { renderNightBoardCard } from '../sync/nightBoardCard';
import { buildInviteMessage } from '../sync/syncClient';
import { AssistantSetupPayload, NightBoard } from '../sync/types';

const board: NightBoard = {
  date: '2026-12-22',
  unit: '鸡',
  rounds: 2,
  remakes: 1,
  lastGameAtMs: 0,
  people: [
    { name: '阿乐', games: 2, wins: 2, lasts: 0, net: 250, avgDamage: 41234, maxDamage: 50000 },
    { name: '小宝', games: 2, wins: 0, lasts: 0, net: 0, avgDamage: 30000, maxDamage: 31000 },
    { name: '老陈', games: 2, wins: 0, lasts: 2, net: -250, avgDamage: 12000, maxDamage: 13000 },
  ],
  transfers: [{ from: '老陈', to: '阿乐', amount: 250 }],
  hooks: [{ a: '阿乐', b: '老陈', winsA: 2, winsB: 0, draws: 0, ratio: '' }],
  games: [
    {
      no: 1,
      gameId: 'G1',
      time: '21:10',
      durationSec: 900,
      mode: '2+2+1',
      queueName: '海克斯大乱斗',
      remake: false,
      winners: ['A 组'],
      note: '',
      players: [
        { name: '阿乐', champion: '杰斯', group: 'A', damage: 40000, net: 150, hook: 50, win: true },
        { name: '老陈', champion: '泽丽', group: 'B', damage: 9000, score: 18000, net: -150, win: false },
      ],
    },
    {
      no: 2,
      gameId: 'G2',
      time: '21:30',
      durationSec: 100,
      mode: 'solo',
      queueName: '海克斯大乱斗',
      remake: true,
      winners: [],
      note: '',
      players: [],
    },
  ],
  text: '今晚战报',
  senderName: '阿乐',
  updatedAt: '2026-12-22T13:35:00.000Z',
};

const setup: AssistantSetupPayload = {
  active: true,
  mode: '2+2+1',
  modeLabel: '2+2+1',
  formula: '',
  rosterSource: 'lobby',
  rev: 1,
  floorOrdered: true,
  groupsLocked: false,
  players: [
    { name: '阿乐', gameName: '阿乐#1', group: 'A', floor: 1, multiplier: 1, factorPct: 100, isHost: true, excluded: false },
    { name: '老陈', gameName: '老陈#1', group: 'B', floor: 3, multiplier: 2, factorPct: 100, isHost: false, excluded: false },
  ],
  hooks: [],
  senderName: '阿乐',
  updatedAt: '2026-12-22T13:35:00.000Z',
};

describe('Tonight result from the desktop assistant on the web', () => {
  it('answers who gives whom how much, then the ranking, without anyone filling in a game', () => {
    const html = renderToStaticMarkup(<NightBoardSummary board={board} />);
    expect(html).toContain('散场清分方案');
    expect(html).toContain('最少 1 步');
    expect(html).toContain('2.5 鸡');
    expect(html.indexOf('老陈')).toBeLessThan(html.indexOf('今晚总分'));
    expect(html).toContain('+2.5');
    expect(html).toContain('-2.5');
    expect(html).toContain('12月22日');
    expect(html).toContain('另有重开 1 局');
    expect(html).toContain('2 局 · 胜 2 · 垫底 0');
    expect(html).toContain('41,234');
    expect(html).toContain('2 : 0');
    expect(html).toContain('复制群战报');
    expect(html).toContain('生成战报图');
    expect(html).not.toContain('在桌面助手里改');
    expect(renderToStaticMarkup(<NightBoardSummary board={board} canEdit />)).toContain('在桌面助手里改');
    const withRule = renderToStaticMarkup(
      <NightBoardSummary board={{ ...board, ruleLabel: '三人场·2、3给1' }} />
    );
    expect(withRule).toContain('口径：三人场·2、3给1');
  });

  it('says so when everybody is even or only remakes were played', () => {
    const even = renderToStaticMarkup(<NightBoardSummary board={{ ...board, transfers: [] }} />);
    expect(even).toContain('无需清分');
    expect(even).not.toContain('最少 0 步');
    const none = renderToStaticMarkup(
      <NightBoardSummary board={{ ...board, rounds: 0, transfers: [], people: [], hooks: [] }} />
    );
    expect(none).toContain('还只有重开局');
    expect(none).toContain('重开 1 局');
    expect(none).not.toContain('最少 0 步');
    expect(none).not.toContain('今晚总分');
    expect(none).not.toContain('生成战报图');
    expect(none).not.toContain('复制群战报');
  });

  it('lists every game with teams, doubled damage and points, newest first', () => {
    const html = renderToStaticMarkup(<NightBoardGames board={board} />);
    expect(html.indexOf('第 2 局')).toBeLessThan(html.indexOf('第 1 局'));
    expect(html).toContain('重开，不计分');
    expect(html).toContain('212');
    expect(html).toContain('B 组 ×2 · 泽丽');
    expect(html).toContain('计 18,000');
    expect(html).toContain('含单挑 +0.5');
    // 最近打完的一局默认展开（重开局不算）
    expect(html.match(/<details[^>]*open/g)).toHaveLength(1);

    // 主局净分为 0 但有单挑/把挂（net === hook !== 0）时也要展示含单挑，且宽数值不折行
    const hookOnly = renderToStaticMarkup(
      <NightBoardGames
        board={{
          ...board,
          games: [
            {
              ...board.games[0],
              players: [
                { name: '中立', champion: '拉克丝', group: 'OUT', damage: 25000, net: -1225, hook: -1225, win: false },
              ],
            },
          ],
        }}
      />
    );
    expect(hookOnly).toContain('含单挑 -12.25');
    expect(hookOnly).toContain('whitespace-nowrap');
  });

  it('replaces the entry form while the desktop keeps score, but keeps teams and the live game', () => {
    const room = createDemoRoom();
    const entry = (autoScored: boolean) =>
      renderToStaticMarkup(
        <RecordRoundTab
          room={room}
          displayMode="both"
          editingRound={null}
          onCancelEdit={() => {}}
          onSaveRound={() => {}}
          isReadOnlyView={false}
          assistantSetup={setup}
          autoScored={autoScored}
        />
      );
    const auto = entry(true);
    expect(auto).toContain('电脑助手 · 212');
    expect(auto).toContain('老陈');
    expect(auto).not.toContain('网页本局');
    expect(auto).not.toContain('确认保存第');
    const manual = entry(false);
    expect(manual).toContain('确认保存第');
    expect(manual).toContain('网页本局');
  });

  it('explains where the scores are and lets only editors switch to manual records', () => {
    const notice = (over: Partial<Parameters<typeof AutoScoreNotice>[0]>) =>
      renderToStaticMarkup(
        <AutoScoreNotice
          rounds={3}
          autoScored
          canEdit
          onOpenLedger={() => {}}
          onChangeSource={() => {}}
          {...over}
        />
      );
    expect(notice({})).toContain('今晚 3 局都在「结算」里');
    expect(notice({})).toContain('改用网页手记');
    expect(notice({})).toContain('这里不用再填');
    expect(notice({ canEdit: false })).not.toContain('改用网页手记');
    expect(notice({ canEdit: false })).not.toContain('不用再填');
    expect(notice({ rounds: 0 })).toContain('打完一局总分就会出现在「结算」里');
    const withPending = notice({ pendingCount: 2 });
    expect(withPending).toContain('另有 2 局未计入总分的战绩');
    expect(withPending).not.toContain('这里不用再填');
    const manual = notice({ autoScored: false });
    expect(manual).toContain('以网页手记为准');
    expect(manual).toContain('改回桌面自动');
    expect(manual).toContain('随时可以改回来');
    expect(manual).not.toContain('看总分');
    expect(notice({ autoScored: false, canEdit: false })).not.toContain('改回');
  });

  it('shows friends who only watch a hand-scored table nothing they cannot use', () => {
    const room = createDemoRoom();
    const round = renderToStaticMarkup(
      <RecordRoundTab
        room={room}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
        isReadOnlyView
        watchOnly
      />
    );
    expect(round).toContain('分数由开桌的人来记');
    expect(round).not.toMatch(/<(input|button|select|textarea)/);

    const ledger = (watchOnly: boolean) =>
      renderToStaticMarkup(
        <LedgerSettlementTab
          state={createDemoAppState()}
          room={room}
          displayMode="both"
          isReadOnlyView={watchOnly}
          watchOnly={watchOnly}
          onRecordCheckout={() => {}}
          onDeletePayment={() => {}}
          onImportJson={() => ({ ok: true })}
        />
      );
    const hostOnly = ['提前清分', '中途下桌', '导出备份', '导入恢复'];
    for (const text of hostOnly) {
      expect(ledger(false)).toContain(text);
      expect(ledger(true)).not.toContain(text);
    }
    for (const text of ['全员战绩排行', '复制群战报', '生成战报图', '战报文字预览']) {
      expect(ledger(true)).toContain(text);
    }
    expect(ledger(true)).not.toMatch(/<button[^>]* disabled/);
  });

  it('waits for the first game with one sentence instead of zeros and buttons that do nothing', () => {
    const room = { ...createDemoRoom(), rounds: [], settlementPayments: [] };
    const page = (over: Partial<Parameters<typeof LedgerSettlementTab>[0]>) =>
      renderToStaticMarkup(
        <LedgerSettlementTab
          state={createDemoAppState()}
          room={room}
          displayMode="both"
          onRecordCheckout={() => {}}
          onDeletePayment={() => {}}
          onImportJson={() => ({ ok: true })}
          {...over}
        />
      );
    for (const html of [page({ autoScored: true }), page({ isReadOnlyView: true })]) {
      expect(html).toContain('打完第一局，总分和清分方案会自动出现在这里');
      expect(html).not.toContain('全员战绩排行');
      expect(html).not.toContain('生成战报图');
    }
    const manual = page({});
    expect(manual).toContain('去「记一局」录一局');
    expect(manual).toContain('全员战绩排行');

    const waiting = (assistantConnected: boolean) =>
      renderToStaticMarkup(
        <RecordRoundTab
          room={room}
          displayMode="both"
          editingRound={null}
          onCancelEdit={() => {}}
          onSaveRound={() => {}}
          isReadOnlyView={false}
          assistantConnected={assistantConnected}
          autoScored
        />
      );
    expect(waiting(true)).toContain('还没认出一起打的人');
    expect(waiting(false)).toContain('桌面助手现在没连着');
  });

  it('hides the settings and rule buttons that change nothing while the desktop keeps score', () => {
    const room = createDemoRoom();
    const settings = (autoScored: boolean, isReadOnlyView = false) =>
      renderToStaticMarkup(
        <RoomSettingsTab
          room={room}
          rooms={[room]}
          displayMode="both"
          autoScored={autoScored}
          isReadOnlyView={isReadOnlyView}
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
    expect(settings(true)).toContain('都在电脑上的助手里改');
    expect(settings(true)).toContain('改用网页手记');
    expect(settings(true, true)).not.toContain('改用网页手记'); // 归档或没填口令时，「本局」没有这个按钮
    expect(settings(true)).toMatch(/<fieldset hidden/);
    expect(settings(true)).toContain('保存名称');
    expect(settings(false)).not.toContain('都在电脑上的助手里改');
    expect(settings(false)).not.toMatch(/<fieldset hidden/);

    const guide = (isReadOnlyView: boolean) =>
      renderToStaticMarkup(
        <RulesEncyclopediaTab guideOnly isReadOnlyView={isReadOnlyView} onQuickApplyRule={() => {}} />
      );
    for (const html of [guide(false), guide(true)]) {
      expect(html).toContain('212 分队');
      expect(html).not.toContain('<button');
      expect(html).not.toContain('套用');
    }
    expect(guide(false)).toContain('都在桌面助手里点');
    expect(guide(true)).not.toContain('都在桌面助手里点');
  });

  it('hands out links that cannot change anything when nobody has to help with the scores', () => {
    const text = buildInviteMessage({
      roomName: '周五车队',
      roomCode: 'CLD888',
      shareUrl: 'https://example.test/?join=CLD888&mode=view',
      viewOnly: true,
    });
    expect(text).toContain('mode=view');
    expect(text).not.toContain('入座');

    const room = createDemoRoom();
    const modal = (status: 'open' | 'settled') =>
      renderToStaticMarkup(
        <LiveSyncModal
          open
          onClose={() => {}}
          activeRoomName="周五车队"
          nickname="阿乐"
          onNicknameChange={() => {}}
          serverBaseUrl=""
          onServerBaseUrlChange={() => {}}
          serverOnline
          serverHealth={null}
          networkInfo={null}
          session={{
            roomCode: 'CLD888',
            localRoomId: room.id,
            serverBaseUrl: '',
            role: 'editor',
            hasPin: false,
            pin: '',
            version: 2,
            status,
          }}
          status="connected"
          errorMessage={null}
          participants={[]}
          conflict={null}
          lastSyncedAt={null}
          autoScored
          inviteViewOnly
          onUpdateTableMeta={async () => ({ ok: true })}
          onProbeServer={async () => true}
          onHostRoom={async () => ({ ok: true })}
          onDisconnect={() => {}}
          onResolveConflictKeepRemote={() => {}}
          onResolveConflictForceLocal={async () => {}}
          onUpdateSessionPin={() => {}}
          onSwitchSessionRole={() => {}}
        />
      );
    expect(modal('open')).toContain('复制看分邀请');
    expect(modal('open')).not.toContain('标记本桌已清分归档'); // 一归档，助手推来的新局就进不来了
    expect(modal('settled')).toContain('重新开启算分');
  });

  it('names the tabs after what the page really shows', () => {
    const room = createDemoRoom();
    const html = renderToStaticMarkup(
      <HeaderBar
        activeTab="ledger"
        onTabChange={() => {}}
        rooms={[room]}
        activeRoom={room}
        onSelectRoom={() => {}}
        onNewTable={() => {}}
        onOpenLiveSync={() => {}}
        zeroSumOk
        roundCount={0}
        tabLabels={{ record: '本局', settings: '玩法' }}
      />
    );
    expect(html).toContain('本局');
    expect(html).toContain('玩法');
    expect(html).not.toContain('记一局');
    expect(html).not.toContain('设置');
  });

  it('keeps the archive strip for both kinds of records', () => {
    const strip = (over: Partial<Parameters<typeof TableSealStrip>[0]>) =>
      renderToStaticMarkup(
        <TableSealStrip liveRoomCode="CLD888" onToggleTableSettled={async () => {}} {...over} />
      );
    expect(strip({ canToggleTableSettled: true })).toContain('清分归档');
    expect(strip({ tableStatus: 'settled' })).toContain('已清分归档，之后打的局不会更新进来');
    expect(strip({ tableStatus: 'settled' })).not.toContain('重新开启算分');
    expect(strip({})).toBe('');
    expect(strip({ liveRoomCode: undefined, canToggleTableSettled: true })).toBe('');
  });

  it('counts the automatically scored games in the lobby', () => {
    const room = createDemoRoom();
    const html = renderToStaticMarkup(
      <LobbyTab
        nickname="阿乐"
        onNicknameChange={() => {}}
        serverOnline
        networkInfo={null}
        session={{
          roomCode: 'CLD888',
          localRoomId: room.id,
          serverBaseUrl: '',
          role: 'viewer',
          hasPin: false,
          pin: '',
          version: 2,
        }}
        activeRoom={{ ...room, rounds: [] }}
        syncedRoundCount={7}
        participantsCount={3}
        recentTables={[]}
        houseRuleProfiles={[]}
        defaultHouseRuleProfileId=""
        onProbeServer={async () => true}
        onCreateCloudTable={async () => ({ ok: true })}
        onCreateLocalTable={() => {}}
        onJoinTable={async () => ({ ok: true })}
        onRemoveRecentTable={() => {}}
        onDisconnect={() => {}}
        onGoToTable={() => {}}
        onOpenLiveSyncModal={() => {}}
      />
    );
    expect(html).toContain('3台在线 · 7局');
  });

  it('draws the share image with every person and transfer inside the canvas', () => {
    const drawn: { text: string; y: number }[] = [];
    const ctx = new Proxy(
      {
        measureText: (t: string) => ({ width: t.length * 10 }),
        fillText: (text: string, _x: number, y: number) => drawn.push({ text, y }),
      } as Record<string, unknown>,
      { get: (o, k: string) => (k in o ? o[k] : vi.fn()), set: () => true }
    );
    const canvas = { width: 0, height: 0, getContext: () => ctx } as unknown as HTMLCanvasElement;
    const people = Array.from({ length: 12 }, (_, i) => ({ ...board.people[0], name: `玩家${i}` }));
    renderNightBoardCard(canvas, { ...board, people });
    const texts = drawn.map((d) => d.text);
    for (const p of people) expect(texts).toContain(p.name);
    expect(texts).toContain('2.5 鸡');
    expect(texts).toContain('2 : 0');
    expect(texts.some((t) => t.includes('纯虚拟趣味计分'))).toBe(true);
    expect(Math.max(...drawn.map((d) => d.y))).toBeLessThan(canvas.height / 2);
  });
});
