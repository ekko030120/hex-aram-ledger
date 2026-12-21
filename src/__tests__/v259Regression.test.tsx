import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import { createDemoRoom, createInitialAppState } from '../engine/demoData';
import { generateWeChatReport } from '../engine/export';
import { calculateRoundSettlement } from '../engine/roundEngine';
import { buildBatchHooksForChallenger } from '../store/ledgerHelpers';
import { AssistantSetupStrip } from '../components/AssistantSetupStrip';
import { RoomSettingsTab } from '../components/RoomSettingsTab';
import { HistoryTab } from '../components/HistoryTab';
import { LedgerSettlementTab } from '../components/LedgerSettlementTab';
import { AssistantSetupPayload } from '../sync/types';

describe('v2.5.9 UI regressions: hook raw-vs-handicap badges & zero sensitive words', () => {
  it('renders raw-damage vs personal-factor badges on AssistantSetupStrip, RoomSettingsTab, and HistoryTab', () => {
    const setup: AssistantSetupPayload = {
      active: true,
      mode: '2+2+1',
      modeLabel: '212',
      formula: '对英雄伤害 × 个人系数，单人组 ×2',
      groupsLocked: true,
      floorOrdered: true,
      rosterSource: 'lcu',
      rev: 5,
      updatedAt: new Date().toISOString(),
      senderName: '房主',
      players: [
        { name: '炫神', group: 'A', multiplier: 1, factorPct: 150, isHost: true, excluded: false },
        { name: '龙神', group: 'A', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '阿伟', group: 'B', multiplier: 2, factorPct: 100, isHost: false, excluded: false },
        { name: '老陈', group: 'C', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '小胖', group: 'C', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
      ],
      hooks: [
        {
          playerA: '炫神',
          playerB: '龙神',
          ratioA: 100,
          ratioB: 100,
          ratioLabel: '1 : 1',
          usePersonalFactor: false,
          singleRound: false,
          active: true,
        },
        {
          playerA: '阿伟',
          playerB: '小胖',
          ratioA: 100,
          ratioB: 150,
          ratioLabel: '1 : 1.5',
          usePersonalFactor: true,
          singleRound: true,
          active: true,
        },
      ],
    };

    const stripHtml = renderToStaticMarkup(
      <AssistantSetupStrip setup={setup} webMode="mode_212" canAlign={true} />
    );
    expect(stripHtml).toContain('原始伤害');
    expect(stripHtml).toContain('含个人系数');

    const room = createDemoRoom();
    room.persistentHooks = [
      {
        id: 'hk_raw_ui',
        playerAId: room.players[0].id,
        playerBId: room.players[1].id,
        stakeCents: 1000,
        metric: 'inherit',
        active: true,
        createdAt: new Date().toISOString(),
        ignoreHandicap: true,
      },
    ];
    const settingsHtml = renderToStaticMarkup(
      <RoomSettingsTab
        room={room}
        rooms={[room]}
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
    );
    expect(settingsHtml).toContain('原始伤害');

    room.rounds[room.rounds.length - 1].adhocHooks = [
      {
        id: 'ah_raw_ui',
        label: '单局单挑 (1 : 1)',
        challengerId: room.players[0].id,
        opponentIds: [room.players[1].id],
        stakePerOpponentCents: 500,
        resolution: 'metric',
        ignoreHandicap: true,
      },
    ];
    const historyHtml = renderToStaticMarkup(
      <HistoryTab
        room={room}
        displayMode="both"
        onEditRound={() => {}}
        onSetVoidScope={() => {}}
        onDeleteRound={() => {}}
      />
    );
    expect(historyHtml).toContain('原始伤害');

    // Verify RoomSettingsTab exposes manual toggle + checkbox for ignoreHandicap
    expect(settingsHtml).toContain('原始伤害直比(不含个人系数)');
    expect(settingsHtml).toContain('切含系数');

    // Verify LedgerSettlementTab and text summary export display 原始伤害 on raw-damage persistent hooks
    const rawRound = room.rounds[room.rounds.length - 1];
    rawRound.ruleSnapshot.persistentHooksSnapshot = room.persistentHooks;
    rawRound.result = calculateRoundSettlement(rawRound, room.players, room.persistentHooks);
    const appState = createInitialAppState();
    appState.rooms = [room];
    appState.activeRoomId = room.id;
    const ledgerHtml = renderToStaticMarkup(
      <LedgerSettlementTab
        room={room}
        state={appState}
        displayMode="both"
        onRecordCheckout={() => {}}
        onDeletePayment={() => {}}
        onImportJson={() => ({ ok: true })}
      />
    );
    expect(ledgerHtml).toContain('原始伤害');

    const textSummary = generateWeChatReport(room, 'both');
    expect(textSummary).toContain('原始伤害');

    // Verify buildBatchHooksForChallenger propagates ignoreHandicap
    const batch = buildBatchHooksForChallenger(
      { players: room.players, persistentHooks: [] },
      room.players[0].id,
      { stakeCents: 1000, metric: 'inherit', ignoreHandicap: true }
    );
    expect(batch.created.length).toBeGreaterThan(0);
    expect(batch.created.every((h) => h.ignoreHandicap === true)).toBe(true);

    // Verify non-damage metric with ignoreHandicap uses 原始指标直比
    const goldRules = JSON.parse(JSON.stringify(rawRound.ruleSnapshot));
    goldRules.metric.metricType = 'gold';
    goldRules.metric.applyHandicap = true;
    const goldRes = calculateRoundSettlement(
      {
        ...rawRound,
        ruleSnapshot: goldRules,
      },
      room.players,
      room.persistentHooks
    );
    expect(goldRes.persistentHookResults[0]?.formulaNote).toContain('原始指标直比');
  });
});
