import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import { createDemoRoom, createDemoAppState } from '../engine/demoData';
import { generateWeChatReport } from '../engine/export';
import { createDefaultHouseRuleProfiles } from '../engine/houseRules';
import { RULES_ENCYCLOPEDIA } from '../engine/rulesData';
import { buildInviteMessage } from '../sync/syncClient';
import { HeaderBar } from '../components/HeaderBar';
import { RecordRoundTab } from '../components/RecordRoundTab';
import { LedgerSettlementTab } from '../components/LedgerSettlementTab';
import { RoomSettingsTab } from '../components/RoomSettingsTab';
import { HistoryTab } from '../components/HistoryTab';
import { ToolkitTab } from '../components/ToolkitTab';
import { RulesEncyclopediaTab } from '../components/RulesEncyclopediaTab';
import { LobbyTab } from '../components/LobbyTab';
import { LiveSyncModal } from '../components/LiveSyncModal';
import { AutoEntryModal } from '../components/AutoEntryModal';
import { HouseRulesSection } from '../components/HouseRulesSection';
import { DisclaimerModal } from '../components/DisclaimerModal';
import { AutoScoreNotice, NightBoardGames, NightBoardSummary } from '../components/NightBoardView';
import { TableSealStrip } from '../components/TableSealStrip';
import { ShareCardModal } from '../components/ShareCardModal';
import type { NightBoard } from '../sync/types';

const REPO_ROOT = path.resolve(__dirname, '..', '..');

const FORBIDDEN_PATTERN = new RegExp(
  [
    '红包', '发包', '拆包', '拼手气', '手气王', '挂包', '围剿包', '单包', '合包',
    '赌', '押注', '下注', '底注', '基准注', '挂注', '注额', '筹码', '赔率', '买马', '外围',
    '资金', '现金', '人民币', '块钱', '钱', '转账', '收款', '付款', '打款', '提现', '充值', '支付', '实付',
    '账本', '记账', '算账', '总账', '结账', '封账', '入账', '混账', '分账', '账单', '对账', '台账', '账目',
    '结清', '盈亏', '净额', '余额', '金额', '计费', '保本', '破产',
    '牛牛', '炸金花', '神龙炸弹', '五小牛', '顺子牛', '葫芦牛', '炸弹牛', '扑克', '豹子', '庄闲', '庄家', '闲家', '通吃', '通比',
    '主盘', '副盘', '赏金', '罚款', '罚则', '赏罚', '特赏',
    '微信', '外挂', '注入', '内存', '脚本', '作弊', '封号', '防封', '绕过', '抓包', '修改游戏', '改游戏',
    '给最高组发', '给高的组发', '官方本地接口', '官方结算接口', '官方只读接口', '官方只读实时', '只读官方接口',
  ].join('|'),
  'g'
);

function findForbiddenMatches(text: string): string[] {
  const matches = text.match(FORBIDDEN_PATTERN);
  return matches ? Array.from(new Set(matches)) : [];
}

function walkSourceFiles(dir: string, exts: string[]): string[] {
  const out: string[] = [];
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (
      entry.name === '__tests__' ||
      entry.name === 'node_modules' ||
      entry.name === 'dist' ||
      entry.name === '.sync-data'
    ) {
      continue;
    }
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walkSourceFiles(full, exts));
    } else if (exts.some((ext) => entry.name.endsWith(ext))) {
      out.push(full);
    }
  }
  return out;
}

describe('Zero-sensitive-word compliance gate (Web, Server & Release)', () => {
  it('contains zero sensitive words across index.html, src/, server/, assistant/release.json, DISCLAIMER.md, and docs', () => {
    const files = [
      path.join(REPO_ROOT, 'index.html'),
      path.join(REPO_ROOT, 'assistant', 'release.json'),
      path.join(REPO_ROOT, 'DISCLAIMER.md'),
      path.join(REPO_ROOT, 'README.md'),
      path.join(REPO_ROOT, 'promo', 'BILIBILI_POST.md'),
      path.join(REPO_ROOT, 'docs', '玩法与使用流程.md'),
      ...walkSourceFiles(path.join(REPO_ROOT, 'src'), ['.ts', '.tsx', '.css']),
      ...walkSourceFiles(path.join(REPO_ROOT, 'server'), ['.mjs']),
    ];
    const violations: string[] = [];
    for (const fp of files) {
      const text = fs.readFileSync(fp, 'utf8');
      const hits = findForbiddenMatches(text);
      if (hits.length > 0) {
        violations.push(`${path.relative(REPO_ROOT, fp)}: [${hits.join(', ')}]`);
      }
    }
    expect(violations).toEqual([]);
  });

  it('produces zero sensitive words in exported reports, invites, presets, rules encyclopedia, and rendered UI tabs/modals', () => {
    const room = createDemoRoom();
    const state = {
      ...createDemoAppState(),
      rooms: [room],
      activeRoomId: room.id,
    };
    const profiles = createDefaultHouseRuleProfiles();
    const sampleNightBoard: NightBoard = {
      date: '2026-12-22',
      unit: '鸡',
      rounds: 1,
      remakes: 1,
      lastGameAtMs: 0,
      people: [
        { name: '阿乐', games: 1, wins: 1, lasts: 0, net: 150, avgDamage: 41234, maxDamage: 41234 },
        { name: '老陈', games: 1, wins: 0, lasts: 1, net: -150, avgDamage: 12000, maxDamage: 12000 },
      ],
      transfers: [{ from: '老陈', to: '阿乐', amount: 150 }],
      hooks: [{ a: '阿乐', b: '老陈', winsA: 1, winsB: 0, draws: 0, ratio: '' }],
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
            { name: '阿乐', champion: '杰斯', group: 'A', damage: 41234, net: 150, hook: 50, win: true },
            { name: '老陈', champion: '泽丽', group: 'B', damage: 12000, score: 24000, net: -150, win: false },
          ],
        },
        {
          no: 2,
          gameId: 'G2',
          time: '21:30',
          durationSec: 120,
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

    const payloads: Array<{ name: string; content: string }> = [
      { name: 'export report (both)', content: generateWeChatReport(room, 'both') },
      { name: 'export report (ranch)', content: generateWeChatReport(room, 'ranch') },
      { name: 'export report (numeric)', content: generateWeChatReport(room, 'numeric') },
      {
        name: 'invite message',
        content: buildInviteMessage({
          roomName: room.name,
          roomCode: 'AB12CD',
          shareUrl: 'https://hd.thewzy.com/?join=AB12CD',
          hasPin: true,
          unitLabel: '1鸡=100',
        }),
      },
      {
        name: 'invite message (view only)',
        content: buildInviteMessage({
          roomName: room.name,
          roomCode: 'AB12CD',
          shareUrl: 'https://hd.thewzy.com/?join=AB12CD&mode=view',
          viewOnly: true,
        }),
      },
      { name: 'builtin house rule profiles', content: JSON.stringify(profiles) },
      { name: 'rules encyclopedia data', content: JSON.stringify(RULES_ENCYCLOPEDIA) },
      {
        name: 'HeaderBar',
        content: renderToStaticMarkup(
          <HeaderBar
            activeTab="record"
            onTabChange={() => {}}
            rooms={state.rooms}
            activeRoom={room}
            onSelectRoom={() => {}}
            onNewTable={() => {}}
            onOpenLiveSync={() => {}}
            zeroSumOk
            roundCount={room.rounds.length}
            liveSyncStatus="offline"
          />
        ),
      },
      {
        name: 'RecordRoundTab',
        content: renderToStaticMarkup(
          <RecordRoundTab
            room={room}
            displayMode="both"
            editingRound={null}
            onCancelEdit={() => {}}
            onSaveRound={() => {}}
          />
        ),
      },
      {
        name: 'LedgerSettlementTab',
        content: renderToStaticMarkup(
          <LedgerSettlementTab
            state={state}
            room={room}
            displayMode="both"
            onRecordCheckout={() => {}}
            onDeletePayment={() => {}}
            onImportJson={() => ({ ok: true })}
          />
        ),
      },
      {
        name: 'RoomSettingsTab',
        content: renderToStaticMarkup(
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
          />
        ),
      },
      {
        name: 'HouseRulesSection',
        content: renderToStaticMarkup(
          <HouseRulesSection
            room={room}
            profiles={profiles}
            defaultProfileId={profiles[0].id}
            onUpsertProfile={() => {}}
            onDeleteProfile={() => {}}
            onSetDefaultProfile={() => {}}
            onApplyProfileToRoom={() => {}}
          />
        ),
      },
      {
        name: 'HistoryTab',
        content: renderToStaticMarkup(
          <HistoryTab
            room={room}
            displayMode="both"
            onEditRound={() => {}}
            onSetVoidScope={() => {}}
            onDeleteRound={() => {}}
          />
        ),
      },
      {
        name: 'ToolkitTab',
        content: renderToStaticMarkup(<ToolkitTab room={room} />),
      },
      {
        name: 'RulesEncyclopediaTab',
        content: renderToStaticMarkup(
          <RulesEncyclopediaTab onQuickApplyRule={() => {}} />
        ),
      },
      {
        name: 'LobbyTab',
        content: renderToStaticMarkup(
          <LobbyTab
            nickname="阿伟"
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
            session={null}
            activeRoom={room}
            participantsCount={5}
            recentTables={[]}
            houseRuleProfiles={profiles}
            defaultHouseRuleProfileId={profiles[0].id}
            onProbeServer={async () => true}
            onCreateCloudTable={async () => ({ ok: true, roomCode: 'NEW001' })}
            onJoinTable={async () => ({ ok: true, status: 'open' })}
            onRemoveRecentTable={() => {}}
            onDisconnect={() => {}}
            onGoToTable={() => {}}
            onOpenLiveSyncModal={() => {}}
            onLoadDemo={() => {}}
          />
        ),
      },
      {
        name: 'LiveSyncModal',
        content: renderToStaticMarkup(
          <LiveSyncModal
            open
            onClose={() => {}}
            activeRoomName={room.name}
            nickname="阿伟"
            onNicknameChange={() => {}}
            onGoToLobby={() => {}}
            serverBaseUrl=""
            onServerBaseUrlChange={() => {}}
            serverOnline
            serverHealth={null}
            networkInfo={null}
            session={null}
            status="offline"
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
        ),
      },
      {
        name: 'AutoEntryModal',
        content: renderToStaticMarkup(
          <AutoEntryModal
            open
            initialTab="lcu"
            onClose={() => {}}
            roomPlayers={room.players}
            liveRoomCode="AB12CD"
            pendingIngests={[]}
            onConfirmImport={() => {}}
          />
        ),
      },
      {
        name: 'DisclaimerModal',
        content: renderToStaticMarkup(
          <DisclaimerModal open canDismiss={false} onAccept={() => {}} />
        ),
      },
      {
        name: 'NightBoardSummary',
        content: renderToStaticMarkup(
          <NightBoardSummary board={sampleNightBoard} canEdit />
        ),
      },
      {
        name: 'NightBoardGames',
        content: renderToStaticMarkup(<NightBoardGames board={sampleNightBoard} />),
      },
      {
        name: 'AutoScoreNotice (auto)',
        content: renderToStaticMarkup(
          <AutoScoreNotice
            rounds={sampleNightBoard.rounds}
            autoScored
            canEdit
            onOpenLedger={() => {}}
            onChangeSource={() => {}}
          />
        ),
      },
      {
        name: 'AutoScoreNotice (pending + manual)',
        content:
          renderToStaticMarkup(
            <AutoScoreNotice
              rounds={sampleNightBoard.rounds}
              autoScored
              canEdit
              pendingCount={1}
              onOpenLedger={() => {}}
              onChangeSource={() => {}}
            />
          ) +
          renderToStaticMarkup(
            <AutoScoreNotice
              rounds={sampleNightBoard.rounds}
              autoScored={false}
              canEdit
              onOpenLedger={() => {}}
              onChangeSource={() => {}}
            />
          ),
      },
      {
        name: 'TableSealStrip',
        content:
          renderToStaticMarkup(
            <TableSealStrip
              liveRoomCode="AB12CD"
              tableStatus="open"
              canToggleTableSettled
              onToggleTableSettled={async () => {}}
            />
          ) +
          renderToStaticMarkup(
            <TableSealStrip
              liveRoomCode="AB12CD"
              tableStatus="settled"
              canToggleTableSettled
              onToggleTableSettled={async () => {}}
            />
          ),
      },
      {
        name: 'ShareCardModal',
        content: renderToStaticMarkup(
          <ShareCardModal draw={() => {}} fileName="大乱斗今晚总分" onClose={() => {}} />
        ),
      },
    ];

    const violations: string[] = [];
    for (const p of payloads) {
      const hits = findForbiddenMatches(p.content);
      if (hits.length > 0) {
        violations.push(`${p.name}: [${hits.join(', ')}]`);
      }
    }
    expect(violations).toEqual([]);
  });
});
