import { describe, expect, it } from 'vitest';
import { createDemoRoom, createFreshRoom } from '../../engine/demoData';
import { RoundPlayerStats } from '../../engine/types';
import {
  applyMappedRowsToRoundStats,
  ingestPayloadToParsedScoreboard,
  matchRowsToRoomPlayers,
} from '../../ocr/scoreboardParser';
import {
  adjustBaseStakeForModeSwitch,
  alignStatsWithAssistantSetup,
  assistantMetric,
  assistantModeToMainMode,
  assistantSetupSignature,
  assistantSetupToWebMainRule,
  computePlaceholderRenamesFromSetup,
  defaultPerMemberStakeCents,
  formatWebMainRuleLabel,
  groupAssistantSetup,
  isPlaceholderSeatName,
  isPristineDraftStats,
  matchAssistantHooksToRoomPlayers,
  reconcileAssistantHooksWithWebState,
} from '../assistantSetup';
import {
  computeClientExpiryDelayMs,
  isSyncOperationCurrent,
  restorePendingIngestAtIndex,
} from '../useLiveRoomSync';
import { AssistantSetupPayload, MatchIngestPayload } from '../types';

function blankStats(ids: string[]): RoundPlayerStats[] {
  return ids.map((playerId, idx) => ({
    playerId,
    damage: 0,
    damageTaken: 0,
    gold: 0,
    kills: 0,
    deaths: 0,
    assists: 0,
    healing: 0,
    heartsteelStacks: 0,
    customScore: 0,
    pentakills: 0,
    forcedBottom: false,
    handicapMultiplier: 1,
    handicapBonus: 0,
    team212: idx < 2 ? 'A' : idx === 2 ? 'B' : 'C',
    team10p: idx < 3 ? 'blue' : 'red',
    isPrince: false,
    votesReceived: 0,
    isUndercover: false,
  }));
}

// Demo table: 炫神 / 龙神 / 阿伟 / 老陈 / 小胖 (seats 1-5)
const setup22: AssistantSetupPayload = {
  active: true,
  mode: '2+2',
  modeLabel: '2+2',
  formula: '',
  groupsLocked: true,
  rosterSource: 'lcu',
  rev: 3,
  senderName: '炫神',
  updatedAt: new Date().toISOString(),
  players: [
    { name: '小胖', group: 'A', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
    { name: '炫神', group: 'A', multiplier: 1, factorPct: 120, isHost: true, excluded: false },
    { name: '龙神', group: 'B', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
    { name: '老陈', group: 'B', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
    { name: '阿伟', group: 'OUT', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
    { name: '路人甲', multiplier: 1, factorPct: 100, isHost: false, excluded: true },
  ],
  hooks: [],
};

describe('desktop assistant ↔ web mode / group correspondence', () => {
  it('maps every assistant mode onto the matching web mode', () => {
    expect(assistantModeToMainMode('2+2', 'grab_1')).toBe('mode_212');
    expect(assistantModeToMainMode('2+2+1', 'grab_2')).toBe('mode_212');
    expect(assistantModeToMainMode('custom10', 'grab_1')).toBe('custom_10p');
    // 个人赛 keeps an individual web mode, but never stays on a team mode
    expect(assistantModeToMainMode('solo', 'grab_2')).toBe('grab_2');
    expect(assistantModeToMainMode('solo', 'mode_212')).toBe('grab_1');
    expect(assistantModeToMainMode(undefined, 'grab_2')).toBe('grab_2');

    const metric = assistantMetric(
      { metricType: 'classic_composite', rankDirection: 'lower_wins', applyHandicap: false, killPenaltyPerKill: 0 },
      true
    );
    expect(metric).toMatchObject({ metricType: 'damage', rankDirection: 'higher_wins', applyHandicap: true });
  });

  it('groups the mirrored players in A / B / 场外 / 路人 order for display', () => {
    const sections = groupAssistantSetup(setup22);
    expect(sections.map((s) => s.key)).toEqual(['A', 'B', 'OUT', 'EXCLUDED']);
    expect(sections[0].players.map((p) => p.name)).toEqual(['小胖', '炫神']);
    expect(sections[3].label).toBe('路人（不计）');
  });

  it('re-arranges an empty web draft exactly like the assistant (2+2 with 场外 OUT and personal factor)', () => {
    const room = createDemoRoom();
    const stats = blankStats(['demo_p1', 'demo_p2', 'demo_p3', 'demo_p4', 'demo_p5']);
    expect(isPristineDraftStats(stats)).toBe(true);

    const res = alignStatsWithAssistantSetup(stats, setup22, room.players, {});
    expect(res.matchedCount).toBe(5);
    expect(res.unmatchedNames).toEqual([]);
    const byId = new Map(res.playerStats.map((s) => [s.playerId, s]));
    expect(byId.get('demo_p5')?.team212).toBe('A'); // 小胖
    expect(byId.get('demo_p1')?.team212).toBe('A'); // 炫神
    expect(byId.get('demo_p1')?.handicapMultiplier).toBe(1.2);
    expect(byId.get('demo_p2')?.team212).toBe('B'); // 龙神
    expect(byId.get('demo_p4')?.team212).toBe('B'); // 老陈
    expect(byId.get('demo_p3')?.team212).toBe('OUT'); // 阿伟 场外把挂

    // Signature ignores rev / time so heartbeats do not re-trigger alignment
    expect(assistantSetupSignature({ ...setup22, rev: 99, updatedAt: 'x' })).toBe(
      assistantSetupSignature(setup22)
    );
  });

  it('imports an assistant-pushed game with its groups, factors and 路人 left out', () => {
    const room = createDemoRoom();
    const ingest: Pick<MatchIngestPayload, 'matchOutcome' | 'players' | 'bannedAugmentsDetected'> = {
      matchOutcome: 'win',
      bannedAugmentsDetected: [],
      players: [
        // Game name differs from the table name: matched through the assistant nickname
        { summonerName: 'XS_Official#888', displayName: '炫神', group: 'C', groupMultiplier: 2, factorPct: 120, championName: '杰斯', damage: 40000, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '龙神', group: 'A', championName: '拉克丝', damage: 30000, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '阿伟', group: 'A', championName: '吉格斯', damage: 31000, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '老陈', group: 'B', championName: '卡莎', damage: 28000, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '小胖', group: 'B', championName: '泽丽', damage: 27000, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '陌生路人', excluded: true, championName: '提莫', damage: 99999, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
      ],
    };
    const parsed = ingestPayloadToParsedScoreboard(ingest);
    const mappings = matchRowsToRoomPlayers(parsed.rows, room.players, {});
    const stranger = mappings.find((m) => m.sourceName === '陌生路人');
    expect(stranger?.targetPlayerId).toBe(''); // never pushed onto a free seat
    expect(mappings.find((m) => m.sourceName.startsWith('XS_Official'))?.targetPlayerId).toBe('demo_p1');

    const applied = applyMappedRowsToRoundStats(
      blankStats(['demo_p1', 'demo_p2', 'demo_p3', 'demo_p4', 'demo_p5']),
      mappings,
      room.players,
      { applyFloorTo212: true, useAssistantGroups: true }
    );
    const byId = new Map(applied.playerStats.map((s) => [s.playerId, s]));
    expect(byId.get('demo_p1')).toMatchObject({ team212: 'C', handicapMultiplier: 1.2, damage: 40000 });
    expect(byId.get('demo_p2')?.team212).toBe('A');
    expect(byId.get('demo_p3')?.team212).toBe('A');
    expect(byId.get('demo_p4')?.team212).toBe('B');
    expect(byId.get('demo_p5')?.team212).toBe('B');
    expect(applied.importedCount).toBe(5);
  });

  it('moves table seats that did not play this game to 场外 so they cannot change the 2+2 result', () => {
    const room = createDemoRoom();
    const parsed = ingestPayloadToParsedScoreboard({
      matchOutcome: 'win',
      bannedAugmentsDetected: [],
      players: [
        { summonerName: '炫神', group: 'A', damage: 1, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '龙神', group: 'A', damage: 1, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '阿伟', group: 'B', damage: 1, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
        { summonerName: '老陈', group: 'B', damage: 1, damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0, healing: 0, pentakills: 0 },
      ],
    });
    const mappings = matchRowsToRoomPlayers(parsed.rows, room.players, {});
    const applied = applyMappedRowsToRoundStats(
      blankStats(['demo_p1', 'demo_p2', 'demo_p3', 'demo_p4', 'demo_p5']),
      mappings,
      room.players,
      { applyFloorTo212: true, useAssistantGroups: true }
    );
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p5')?.team212).toBe('OUT');
  });

  it('detects placeholder seat names, pairs them to desktop summoners, and matches desktop hooks + single-round packages', () => {
    expect(isPlaceholderSeatName('1楼·大飞')).toBe(true);
    expect(isPlaceholderSeatName('5楼·小天')).toBe(true);
    expect(isPlaceholderSeatName('3号玩家')).toBe(true);
    expect(isPlaceholderSeatName('桌长')).toBe(true);
    expect(isPlaceholderSeatName('鹿渊迢迢')).toBe(false);

    const blank = createFreshRoom('新房');
    // Customize seat 1 so only seats 2..5 are placeholders
    blank.players[0].name = '炫神';
    const setupWithHooks: AssistantSetupPayload = {
      ...setup22,
      hooks: [
        { playerA: '炫神', playerB: '小胖', ratioA: 100, ratioB: 150, ratioLabel: '1 : 1.5', usePersonalFactor: false, singleRound: false, active: true },
        { playerA: '龙神', playerB: '阿伟', ratioA: 100, ratioB: 100, ratioLabel: '1 : 1', usePersonalFactor: true, singleRound: true, active: true },
        { playerA: '老陈', playerB: '阿伟', ratioA: 100, ratioB: 100, ratioLabel: '1 : 1', usePersonalFactor: false, singleRound: true, active: false },
      ],
    };
    const renames = computePlaceholderRenamesFromSetup(setupWithHooks, blank.players);
    expect(renames).toHaveLength(4);
    expect(renames.map((r) => r.newName)).toEqual(['小胖', '龙神', '老陈', '阿伟']);

    const renamedPlayers = blank.players.map((p) => {
      const hit = renames.find((r) => r.playerId === p.id);
      return hit ? { ...p, name: hit.newName } : p;
    });
    const matchedHooks = matchAssistantHooksToRoomPlayers(setupWithHooks, renamedPlayers, {});
    expect(matchedHooks).toHaveLength(2);
    expect(matchedHooks[0]).toMatchObject({ scoreRatioA: 1, scoreRatioB: 1.5, singleRound: false, usePersonalFactor: false });
    expect(matchedHooks[1]).toMatchObject({ scoreRatioA: 1, scoreRatioB: 1, singleRound: true, usePersonalFactor: true });
  });

  it('tracks floorOrdered and per-player ChampSelect floors in assistantSetupSignature', () => {
    const base: AssistantSetupPayload = {
      ...setup22,
      mode: '2+2+1',
      modeLabel: '212',
      groupsLocked: false,
      floorOrdered: false,
      players: [
        { name: '炫神', group: 'A', multiplier: 1, factorPct: 100, isHost: true, excluded: false },
        { name: 'Deft', group: 'A', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '任朝暮OwO', group: 'B', multiplier: 2, factorPct: 100, isHost: false, excluded: false },
        { name: '41200002', group: 'C', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '听细雨点点', group: 'C', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
      ],
    };
    const withFloors: AssistantSetupPayload = {
      ...base,
      floorOrdered: true,
      players: base.players.map((p, i) => ({ ...p, floor: i + 1 })),
    };
    expect(assistantSetupSignature(withFloors)).not.toBe(assistantSetupSignature(base));
  });

  it('preserves 212 B-group solo groupMultiplier=2 without mislabeling C-group duo as solo x2', () => {
    const parsed = ingestPayloadToParsedScoreboard({
      matchOutcome: 'win',
      players: [
        { summonerName: '迷离之道#1001', floor: 1, kills: 10, deaths: 5, assists: 10, damage: 65645, damageTaken: 30000, gold: 15000, healing: 5000, pentakills: 0, group: 'A', groupMultiplier: 1, factorPct: 100 },
        { summonerName: '冰块哥#1002', floor: 2, kills: 5, deaths: 5, assists: 10, damage: 36213, damageTaken: 20000, gold: 14000, healing: 2000, pentakills: 0, group: 'A', groupMultiplier: 1, factorPct: 100 },
        { summonerName: '石页#1003', floor: 3, kills: 12, deaths: 4, assists: 15, damage: 66351, damageTaken: 25000, gold: 16000, healing: 3000, pentakills: 0, group: 'B', groupMultiplier: 2, factorPct: 100 },
        { summonerName: '炫神#1004', floor: 4, kills: 14, deaths: 6, assists: 12, damage: 66417, damageTaken: 40000, gold: 17000, healing: 8000, pentakills: 0, group: 'C', groupMultiplier: 1, factorPct: 100 },
        { summonerName: '酱油瓶#1005', floor: 5, kills: 4, deaths: 3, assists: 20, damage: 28001, damageTaken: 10000, gold: 13000, healing: 500, pentakills: 0, group: 'C', groupMultiplier: 1, factorPct: 100 },
      ],
      bannedAugmentsDetected: [],
    });
    const room = createFreshRoom('212倍数组测试');
    room.players[0].name = '迷离之道';
    room.players[1].name = '冰块哥';
    room.players[2].name = '石页';
    room.players[3].name = '炫神';
    room.players[4].name = '酱油瓶';
    const mapped = matchRowsToRoomPlayers(parsed.rows, room.players, {});
    expect(mapped.map((m) => [m.assistantGroup, m.assistantGroupMultiplier])).toEqual([
      ['A', 1],
      ['A', 1],
      ['B', 2],
      ['C', 1],
      ['C', 1],
    ]);
  });

  it('maps floor-ordered players onto 1楼..5楼 placeholder seats in strict 1F..5F order even when payload array is unsorted', () => {
    const blank = createFreshRoom('楼层排序新桌');
    const unsortedFloorSetup: AssistantSetupPayload = {
      ...setup22,
      mode: '2+2+1',
      modeLabel: '212',
      groupsLocked: false,
      floorOrdered: true,
      players: [
        { name: '炫神', floor: 4, group: 'C', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '石页', floor: 3, group: 'B', multiplier: 2, factorPct: 100, isHost: false, excluded: false },
        { name: '迷离之道', floor: 1, group: 'A', multiplier: 1, factorPct: 100, isHost: true, excluded: false },
        { name: '酱油瓶', floor: 5, group: 'C', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '冰块哥', floor: 2, group: 'A', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
      ],
    };

    const renames = computePlaceholderRenamesFromSetup(unsortedFloorSetup, blank.players);
    expect(renames.map((r) => r.newName)).toEqual([
      '迷离之道',
      '冰块哥',
      '石页',
      '炫神',
      '酱油瓶',
    ]);
  });

  it('scales baseStakeCents between mode_212 (per team = 2x per member) and per-player modes without altering total-pool modes', () => {
    expect(adjustBaseStakeForModeSwitch(2000, 'mode_212', 'grab_1', 'per_winner')).toBe(1000);
    expect(adjustBaseStakeForModeSwitch(1000, 'grab_1', 'mode_212', 'per_winner')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(2000, 'mode_212', 'custom_10p')).toBe(1000);
    expect(adjustBaseStakeForModeSwitch(1000, 'grab_2', 'mode_212')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(4000, 'grab_1', 'mode_212', 'pool_lucky')).toBe(4000);
    expect(adjustBaseStakeForModeSwitch(2000, 'mode_212', 'grab_1', 'pool_equal')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(2000, 'mode_212', 'mode_212')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(0, 'mode_212', 'grab_1', 'per_winner')).toBe(0);
    expect(adjustBaseStakeForModeSwitch(1, 'mode_212', 'grab_1', 'per_winner')).toBe(1);
  });

  it('includes setup.hooks changes in assistantSetupSignature', () => {
    const baseSig = assistantSetupSignature(setup22);
    const withHook: AssistantSetupPayload = {
      ...setup22,
      hooks: [
        {
          playerA: '炫神',
          playerB: 'Deft',
          ratioA: 100,
          ratioB: 150,
          ratioLabel: '1 : 1.5',
          usePersonalFactor: false,
          singleRound: false,
          active: true,
        },
      ],
    };
    const withHookSig = assistantSetupSignature(withHook);
    expect(withHookSig).not.toBe(baseSig);

    const toggledSingle: AssistantSetupPayload = {
      ...withHook,
      hooks: [{ ...withHook.hooks[0], singleRound: true }],
    };
    expect(assistantSetupSignature(toggledSingle)).not.toBe(withHookSig);

    const inactiveHook: AssistantSetupPayload = {
      ...withHook,
      hooks: [{ ...withHook.hooks[0], active: false }],
    };
    expect(assistantSetupSignature(inactiveHook)).not.toBe(withHookSig);
  });

  it('v2.5.8 BUG-3: moves unmatched Seat 5 from C to OUT when desktop pushes 4-player 2+2 setup onto 5-seat table', () => {
    const room = createDemoRoom();
    const stats = blankStats(['demo_p1', 'demo_p2', 'demo_p3', 'demo_p4', 'demo_p5']);
    expect(stats[4].team212).toBe('C');

    const setup4p22: AssistantSetupPayload = {
      ...setup22,
      mode: '2+2',
      players: [
        { name: '炫神', group: 'A', multiplier: 1, factorPct: 100, isHost: true, excluded: false },
        { name: '龙神', group: 'A', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '阿伟', group: 'B', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '老陈', group: 'B', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
      ],
    };
    const aligned = alignStatsWithAssistantSetup(stats, setup4p22, room.players, {});
    expect(aligned.matchedCount).toBe(4);
    expect(aligned.unmatchedNames).toEqual([]);
    const byId = new Map(aligned.playerStats.map((s) => [s.playerId, s]));
    expect(byId.get('demo_p1')?.team212).toBe('A');
    expect(byId.get('demo_p2')?.team212).toBe('A');
    expect(byId.get('demo_p3')?.team212).toBe('B');
    expect(byId.get('demo_p4')?.team212).toBe('B');
    expect(byId.get('demo_p5')?.team212).toBe('OUT');
  });

  it('v2.5.8 BUG-7: normalizes per-member default stakes for mode_212 & custom_10p dual_212 and handles dual_212 mode switches', () => {
    expect(
      defaultPerMemberStakeCents({
        mode: 'mode_212',
        baseStakeCents: 2000,
        custom10pVariant: 'team_5v5_win',
      })
    ).toBe(1000);
    expect(
      defaultPerMemberStakeCents({
        mode: 'custom_10p',
        baseStakeCents: 2000,
        custom10pVariant: 'dual_212',
      })
    ).toBe(1000);
    expect(
      defaultPerMemberStakeCents({
        mode: 'custom_10p',
        baseStakeCents: 1000,
        custom10pVariant: 'team_5v5_damage',
      })
    ).toBe(1000);
    expect(
      defaultPerMemberStakeCents({
        mode: 'grab_1',
        baseStakeCents: 1000,
        custom10pVariant: 'team_5v5_win',
      })
    ).toBe(1000);

    // custom_10p dual_212 shares team-stake semantics with mode_212 (no halving!)
    expect(adjustBaseStakeForModeSwitch(2000, 'mode_212', 'custom_10p', 'per_winner', 'dual_212')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(2000, 'custom_10p', 'mode_212', 'per_winner', 'dual_212')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(1000, 'grab_1', 'custom_10p', 'per_winner', 'dual_212')).toBe(2000);
    expect(adjustBaseStakeForModeSwitch(2000, 'custom_10p', 'grab_1', 'per_winner', 'dual_212')).toBe(1000);

    // Bidirectional mode_212 <-> grab_1 banned-augment default fine stays equal to per-member stake (1000)!
    const stake212ToGrab1 = adjustBaseStakeForModeSwitch(2000, 'mode_212', 'grab_1', 'per_winner', 'team_5v5_win');
    expect(
      defaultPerMemberStakeCents({ mode: 'grab_1', baseStakeCents: stake212ToGrab1, custom10pVariant: 'team_5v5_win' })
    ).toBe(1000);
    const stakeGrab1To212 = adjustBaseStakeForModeSwitch(1000, 'grab_1', 'mode_212', 'per_winner', 'team_5v5_win');
    expect(
      defaultPerMemberStakeCents({ mode: 'mode_212', baseStakeCents: stakeGrab1To212, custom10pVariant: 'team_5v5_win' })
    ).toBe(1000);
  });

  it('v2.5.8 NEW-4 & NEW-1: guards stale in-flight room operations and computes client expiry delays cleanly', () => {
    const sessB = { roomCode: 'ROOMBB', localRoomId: 'local_b' };
    // Stale seq or switched room code / localRoomId must be rejected
    expect(isSyncOperationCurrent(1, 2, 'ROOMAA', sessB, 'local_a')).toBe(false);
    expect(isSyncOperationCurrent(2, 2, 'ROOMAA', sessB, 'local_a')).toBe(false);
    expect(isSyncOperationCurrent(2, 2, 'ROOMBB', sessB, 'local_a')).toBe(false);
    expect(isSyncOperationCurrent(2, 2, 'ROOMBB', null, 'local_b')).toBe(false);
    // Current room & seq passes
    expect(isSyncOperationCurrent(2, 2, 'ROOMBB', sessB, 'local_b')).toBe(true);

    // Expiry helper honors elapsed time and clamps to minimum delay
    const now = Date.parse('2026-12-21T15:00:00.000Z');
    const twentyMinAgo = new Date(now - 20 * 60_000).toISOString();
    expect(computeClientExpiryDelayMs(twentyMinAgo, 30 * 60_000 + 10_000, 10_000, now)).toBe(10 * 60_000 + 10_000);
    const expiredTs = new Date(now - 40 * 60_000).toISOString();
    expect(computeClientExpiryDelayMs(expiredTs, 30 * 60_000 + 10_000, 10_000, now)).toBe(10_000);
  });

  it('v2.5.9 Review Fix: reconcileAssistantHooksWithWebState handles swapped A/B without duplicates and never clobbers manual Web hooks', () => {
    let idSeq = 0;
    const genId = (prefix: string) => `${prefix}_${++idSeq}`;

    // 1. Initial sync creates one assistant-synced single-round adhoc hook and one persistent hook
    const plan1 = reconcileAssistantHooksWithWebState(
      [
        {
          playerAId: 'p1',
          playerBId: 'p2',
          scoreRatioA: 1,
          scoreRatioB: 1.5,
          ratioLabel: '1 : 1.5',
          singleRound: true,
          usePersonalFactor: false,
        },
        {
          playerAId: 'p3',
          playerBId: 'p4',
          scoreRatioA: 1,
          scoreRatioB: 1.5,
          ratioLabel: '1 : 1.5',
          singleRound: false,
          usePersonalFactor: false,
        },
      ],
      [],
      [
        // User-created manual adhoc hook between p1 and p5 MUST never be touched
        {
          id: 'manual_adhoc_1',
          label: '谁先拿五杀',
          challengerId: 'p1',
          opponentIds: ['p5'],
          stakePerOpponentCents: 2000,
          resolution: 'manual_challenger_win',
        },
      ],
      { baseStakeCents: 1000, generateId: genId, nowIso: '2026-12-21T00:00:00.000Z' }
    );
    expect(plan1.nextAdhocHooks).toHaveLength(2);
    expect(plan1.nextAdhocHooks[1]).toMatchObject({
      challengerId: 'p1',
      opponentIds: ['p2'],
      scoreRatioA: 1,
      scoreRatioB: 1.5,
      ignoreHandicap: true,
      source: 'assistant',
    });
    expect(plan1.persistentToAdd).toHaveLength(1);
    expect(plan1.persistentToAdd[0]).toMatchObject({
      playerAId: 'p3',
      playerBId: 'p4',
      scoreRatioA: 1,
      scoreRatioB: 1.5,
      ignoreHandicap: true,
      note: '同步自桌面助手',
    });

    // 2. Desktop SWAPS playerA/playerB on BOTH hooks AND flips ratio + usePersonalFactor ->
    // MUST update in place with ZERO duplicates, and MUST NOT overwrite user's manual adhoc hook or user's custom persistent hook!
    const existingPersist = [
      ...plan1.persistentToAdd,
      {
        id: 'manual_persist_1',
        playerAId: 'p1',
        playerBId: 'p5',
        stakeCents: 3000,
        metric: 'inherit' as const,
        active: true,
        createdAt: '2026-12-21T00:00:00.000Z',
        note: '用户手建把挂',
        scoreRatioA: 2,
        scoreRatioB: 1,
        ignoreHandicap: false,
      },
    ];
    const plan2 = reconcileAssistantHooksWithWebState(
      [
        // Swapped single-round hook p2 vs p1
        {
          playerAId: 'p2',
          playerBId: 'p1',
          scoreRatioA: 1.5,
          scoreRatioB: 1,
          ratioLabel: '1.5 : 1',
          singleRound: true,
          usePersonalFactor: true,
        },
        // Desktop single-round hook overlapping user's manual adhoc p1 vs p5 -> MUST NOT clobber!
        {
          playerAId: 'p5',
          playerBId: 'p1',
          scoreRatioA: 1,
          scoreRatioB: 2,
          ratioLabel: '1 : 2',
          singleRound: true,
          usePersonalFactor: false,
        },
        // Swapped persistent hook p4 vs p3 with updated ratio & factor
        {
          playerAId: 'p4',
          playerBId: 'p3',
          scoreRatioA: 2,
          scoreRatioB: 1,
          ratioLabel: '2 : 1',
          singleRound: false,
          usePersonalFactor: true,
        },
        // Desktop persistent hook overlapping user's custom persistent hook p1 vs p5 -> MUST NOT clobber!
        {
          playerAId: 'p5',
          playerBId: 'p1',
          scoreRatioA: 1,
          scoreRatioB: 3,
          ratioLabel: '1 : 3',
          singleRound: false,
          usePersonalFactor: false,
        },
      ],
      existingPersist,
      plan1.nextAdhocHooks,
      { baseStakeCents: 1000, generateId: genId, nowIso: '2026-12-21T00:01:00.000Z' }
    );

    // Still exactly 2 adhoc hooks (no duplicate on swapped p2 vs p1, no duplicate on manual p1 vs p5!)
    expect(plan2.nextAdhocHooks).toHaveLength(2);
    // Manual adhoc hook untouched
    expect(plan2.nextAdhocHooks[0]).toMatchObject({
      id: 'manual_adhoc_1',
      label: '谁先拿五杀',
      resolution: 'manual_challenger_win',
    });
    // Assistant single-round hook updated in place with swapped order & ignoreHandicap=false
    expect(plan2.nextAdhocHooks[1]).toMatchObject({
      challengerId: 'p2',
      opponentIds: ['p1'],
      label: '单局单挑 (1.5 : 1)',
      scoreRatioA: 1.5,
      scoreRatioB: 1,
      ignoreHandicap: false,
      source: 'assistant',
    });
    // Persistent hook: no new add, 1 update on assistant-synced hook (p3/p4 order preserved -> ratio flipped to 1:2!), manual_persist_1 untouched
    expect(plan2.persistentToAdd).toHaveLength(0);
    expect(plan2.persistentToUpdate).toEqual([
      {
        hookId: plan1.persistentToAdd[0].id,
        patch: {
          scoreRatioA: 1,
          scoreRatioB: 2,
          ignoreHandicap: false,
        },
      },
    ]);
  });

  it('v2.5.9 Review Fix: restorePendingIngestAtIndex restores failed dismissal at original position without duplicates', () => {
    const mk = (id: string): MatchIngestPayload => ({
      id,
      source: 'lcu',
      gameId: `g_${id}`,
      queueName: '海克斯大乱斗',
      matchOutcome: 'win',
      gameDurationSec: 900,
      createdAt: '2026-12-21T00:00:00.000Z',
      consumed: false,
      players: [],
      bannedAugmentsDetected: [],
    });
    const a = mk('ing_1');
    const b = mk('ing_2');
    const c = mk('ing_3');

    // Removed index 1 (b) from [a, b, c] -> restore into [a, c] puts b back at index 1
    expect(restorePendingIngestAtIndex([a, c], b, 1).map((x) => x.id)).toEqual([
      'ing_1',
      'ing_2',
      'ing_3',
    ]);
    // Deduplicates if SSE already re-inserted it
    expect(restorePendingIngestAtIndex([a, b, c], b, 1).map((x) => x.id)).toEqual([
      'ing_1',
      'ing_2',
      'ing_3',
    ]);
    // Out-of-bounds index clamps cleanly to end
    expect(restorePendingIngestAtIndex([a], c, 99).map((x) => x.id)).toEqual([
      'ing_1',
      'ing_3',
    ]);
  });

  it('maps desktop soloPayout rules to exact Web main mode + grab2Variant and updates signature', () => {
    expect(
      assistantSetupToWebMainRule({ mode: 'solo', soloPayout: 'head_tail' }, 'grab_1', 'keep3_paired')
    ).toEqual({ mode: 'grab_2', grab2Variant: 'head_tail' });
    expect(
      assistantSetupToWebMainRule({ mode: 'solo', soloPayout: 'winner_all' }, 'grab_1', 'keep3_paired')
    ).toEqual({ mode: 'grab_2', grab2Variant: 'winner_takes_all' });
    expect(
      assistantSetupToWebMainRule({ mode: 'solo', soloPayout: 'keep_mid' }, 'grab_1', 'head_tail')
    ).toEqual({ mode: 'grab_2', grab2Variant: 'keep3_paired' });
    expect(
      assistantSetupToWebMainRule({ mode: 'solo', soloPayout: 'grab_1' }, 'grab_2', 'winner_takes_all')
    ).toEqual({ mode: 'grab_1', grab2Variant: 'winner_takes_all' });
    // Backward compatibility when older v2.6.0 desktop omits soloPayout
    expect(
      assistantSetupToWebMainRule({ mode: 'solo' }, 'grab_2', 'full_ladder')
    ).toEqual({ mode: 'grab_2', grab2Variant: 'full_ladder' });

    const soloBase: AssistantSetupPayload = {
      ...setup22,
      mode: 'solo',
      soloPayout: 'grab_1',
      ruleLabel: '三人场·3给1、2',
    };
    const sigGrab1 = assistantSetupSignature(soloBase);
    const sigWinnerAll = assistantSetupSignature({
      ...soloBase,
      soloPayout: 'winner_all',
      ruleLabel: '三人场·2、3给1',
    });
    expect(sigWinnerAll).not.toBe(sigGrab1);

    expect(formatWebMainRuleLabel({ mode: 'grab_1', grab2Variant: 'keep3_paired' }, 3)).toBe('3给1、2');
    expect(formatWebMainRuleLabel({ mode: 'grab_2', grab2Variant: 'head_tail' }, 3)).toBe('1收2跑3出');
    expect(formatWebMainRuleLabel({ mode: 'grab_2', grab2Variant: 'winner_takes_all' }, 3)).toBe('2、3给1');
    expect(formatWebMainRuleLabel({ mode: 'grab_2', grab2Variant: 'winner_takes_all' }, 5)).toBe('首位独收');
    expect(formatWebMainRuleLabel({ mode: 'grab_2', grab2Variant: 'keep3_paired' }, 4)).toBe('2抓2对位');
  });
});
