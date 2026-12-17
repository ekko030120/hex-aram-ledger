import { describe, expect, it } from 'vitest';
import {
  createDemoAppState,
  createDemoRoom,
  createInitialAppState,
} from '../demoData';
import { exportAppStateJson, parseAndValidateImportJson } from '../export';
import {
  DEFAULT_HOUSE_RULE_PROFILES,
  applyHouseRuleProfileToRoom,
  buildHouseRuleProfileFromRoom,
  createDefaultHouseRuleProfiles,
  createRoomFromHouseRuleProfile,
  materializePenaltyPresetToBonusFine,
  validateHouseRuleProfile,
} from '../houseRules';
import { calculateRoundSettlement } from '../roundEngine';
import { solveMinimalTransfers } from '../settlement';
import { AMOUNT_SCALE, RoundInput } from '../types';

describe('Squad house-rule default profiles', () => {
  it('all built-in house-rule profiles pass strict validation', () => {
    expect(DEFAULT_HOUSE_RULE_PROFILES.length).toBeGreaterThanOrEqual(3);
    for (const prof of DEFAULT_HOUSE_RULE_PROFILES) {
      const res = validateHouseRuleProfile(prof);
      expect(res.ok).toBe(true);
    }
  });

  it('rejects malformed house-rule profiles cleanly', () => {
    expect(validateHouseRuleProfile(null).ok).toBe(false);
    const bad = createDefaultHouseRuleProfiles()[0];
    bad.unitPreset.units[0].valueCents = 0;
    expect(validateHouseRuleProfile(bad).ok).toBe(false);

    const badStake = createDefaultHouseRuleProfiles()[0];
    badStake.defaultRules.main.baseStakeCents = -100;
    expect(validateHouseRuleProfile(badStake).ok).toBe(false);

    const badPenalty = createDefaultHouseRuleProfiles()[0];
    badPenalty.specialPenaltyPresets[0].amountPerPersonCents = -50;
    expect(validateHouseRuleProfile(badPenalty).ok).toBe(false);
  });

  it('captures current room settings & roster into a reusable profile and creates new rooms from it', () => {
    const demo = createDemoRoom();
    const profile = buildHouseRuleProfileFromRoom(demo, {
      name: '周五固定5黑牧场家规',
      description: '1鸡=100，4抓1，带禁炸三禁特殊罚则',
      includeRoster: true,
    });

    expect(profile.name).toBe('周五固定5黑牧场家规');
    expect(profile.unitPreset.units).toHaveLength(3);
    expect(profile.rosterDefaults).toHaveLength(demo.players.length);
    expect(profile.specialPenaltyPresets.length).toBeGreaterThan(0);

    // Custom mutation to profile must not affect source room
    profile.unitPreset.units[2].valueCents = 25 * AMOUNT_SCALE; // 1鸡=25
    profile.defaultRules.main.baseStakeCents = 50 * AMOUNT_SCALE;
    profile.specialPenaltyPresets.push({
      id: 'sp_yasuo',
      category: 'manual',
      label: '选亚索自动发1鸡',
      pattern: 'one_pays_others',
      amountPerPersonCents: 25 * AMOUNT_SCALE,
      forceBottom: true,
    });

    const newRoom = createRoomFromHouseRuleProfile('今晚开黑桌', profile);
    expect(newRoom.name).toBe('今晚开黑桌');
    expect(newRoom.houseRuleProfileId).toBe(profile.id);
    expect(newRoom.unitPreset.units[2].valueCents).toBe(25 * AMOUNT_SCALE);
    expect(newRoom.defaultRules.main.baseStakeCents).toBe(50 * AMOUNT_SCALE);
    expect(newRoom.players.map((p) => p.name)).toEqual(
      demo.players.map((p) => p.name)
    );
    expect(
      newRoom.customPenaltyPresets?.some((sp) => sp.id === 'sp_yasuo')
    ).toBe(true);
    // Source demo room stays completely untouched
    expect(demo.unitPreset.units[2].valueCents).toBe(100 * AMOUNT_SCALE);
  });

  it('falls back to 5 default seats when profile has no rosterDefaults', () => {
    const profile = createDefaultHouseRuleProfiles()[0];
    delete profile.rosterDefaults;
    const room = createRoomFromHouseRuleProfile('默认名单桌', profile);
    expect(room.players).toHaveLength(5);
    expect(room.defaultVariantTags).toEqual(profile.defaultVariantTags);
  });

  it('applies a house-rule profile onto an existing room without mutating historical rounds or rosters with history', () => {
    const demo = createDemoRoom();
    const originalRoundsJson = JSON.stringify(demo.rounds);
    const originalPlayersJson = JSON.stringify(demo.players);

    const gentle = createDefaultHouseRuleProfiles().find(
      (p) => p.id === 'house_gentle_keep3'
    )!;
    gentle.rosterDefaults = [
      { name: '新队友A', role: 'player', handicapMultiplier: 1, handicapBonus: 0 },
      { name: '新队友B', role: 'player', handicapMultiplier: 1, handicapBonus: 0 },
    ];

    // Even with applyRosterIfEmpty=true, room with historical rounds MUST keep its players & rounds intact!
    const updatedDemo = applyHouseRuleProfileToRoom(demo, gentle, {
      applyRosterIfEmpty: true,
    });
    expect(updatedDemo.houseRuleProfileId).toBe(gentle.id);
    expect(updatedDemo.defaultRules.main.mode).toBe('grab_2');
    expect(updatedDemo.unitPreset.id).toBe(gentle.unitPreset.id);
    expect(JSON.stringify(updatedDemo.rounds)).toBe(originalRoundsJson);
    expect(JSON.stringify(updatedDemo.players)).toBe(originalPlayersJson);

    // On an empty room (0 rounds/payments/hooks), applyRosterIfEmpty=true replaces roster cleanly
    const emptyRoom = createRoomFromHouseRuleProfile(
      '空白桌',
      createDefaultHouseRuleProfiles()[0]
    );
    const updatedEmpty = applyHouseRuleProfileToRoom(emptyRoom, gentle, {
      applyRosterIfEmpty: true,
    });
    expect(updatedEmpty.players.map((p) => p.name)).toEqual(['新队友A', '新队友B']);
  });

  it('materializes special penalty presets into zero-sum BonusFineItems', () => {
    const profile = createDefaultHouseRuleProfiles()[0];
    const room = createRoomFromHouseRuleProfile('罚则测试桌', profile);
    const penalty = profile.specialPenaltyPresets[0]; // one_pays_others
    const directPenalty = profile.specialPenaltyPresets.find(
      (p) => p.pattern === 'direct'
    )!;

    const bf1 = materializePenaltyPresetToBonusFine(
      penalty,
      room.players[0].id,
      room.players[1].id
    );
    const bf2 = materializePenaltyPresetToBonusFine(
      directPenalty,
      room.players[1].id,
      room.players[2].id
    );
    expect(bf1.pattern).toBe('one_pays_others');
    expect(bf1.forceBottom).toBe(true);
    expect(bf2.pattern).toBe('direct');
    expect(bf2.forceBottom).toBeUndefined();
    expect(bf2.targetIds).toEqual([room.players[2].id]);

    // Self-target guard for direct pattern
    const bfSelf = materializePenaltyPresetToBonusFine(
      directPenalty,
      room.players[1].id,
      room.players[1].id
    );
    expect(bfSelf.targetIds).toEqual([]);

    // Settlement with materialized special penalties remains strictly zero-sum
    const roundInput: RoundInput = {
      id: 'r_house_penalty',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win',
      variantTags: room.defaultVariantTags ?? [],
      note: '',
      voidScope: 'none',
      luckySeed: 77,
      ruleSnapshot: {
        ...room.defaultRules,
        unitPresetSnapshot: room.unitPreset,
        persistentHooksSnapshot: [],
      },
      playerStats: room.players.map((p, idx) => ({
        playerId: p.id,
        damage: 50000 - idx * 5000,
        damageTaken: 20000,
        gold: 14000,
        kills: 10,
        deaths: 5,
        assists: 15,
        healing: 0,
        heartsteelStacks: 0,
        customScore: 0,
        pentakills: 0,
        forcedBottom: idx === 0 && Boolean(penalty.forceBottom),
      })),
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [bf1, bf2],
      sideBets: [],
    };
    const res = calculateRoundSettlement(roundInput, room.players, []);
    expect(res.zeroSumCheckCents).toBe(0);
    // Forced bottom pushes player 0 to rank 5 despite highest damage
    const p0 = res.playerBreakdowns.find((b) => b.playerId === room.players[0].id)!;
    expect(p0.rank).toBe(5);
    expect(p0.bonusFineCents).toBe(-4 * penalty.amountPerPersonCents);
  });

  it('round-trips houseRuleProfiles through JSON export/import and remains backward-compatible with legacy v1 backups', () => {
    const state = createDemoAppState();
    const custom = buildHouseRuleProfileFromRoom(state.rooms[0], {
      name: '我的自定义车队家规',
    });
    state.houseRuleProfiles = [...(state.houseRuleProfiles ?? []), custom];
    state.defaultHouseRuleProfileId = custom.id;

    const json = exportAppStateJson(state);
    const parsed = parseAndValidateImportJson(json);
    expect(parsed.ok).toBe(true);
    if (parsed.ok) {
      expect(parsed.state.defaultHouseRuleProfileId).toBe(custom.id);
      expect(
        parsed.state.houseRuleProfiles?.some((p) => p.id === custom.id)
      ).toBe(true);
    }

    // Legacy v1 JSON without houseRuleProfiles still imports cleanly with defaults populated
    const legacyObj = JSON.parse(json);
    delete legacyObj.houseRuleProfiles;
    delete legacyObj.defaultHouseRuleProfileId;
    const legacyParsed = parseAndValidateImportJson(JSON.stringify(legacyObj));
    expect(legacyParsed.ok).toBe(true);
    if (legacyParsed.ok) {
      expect(legacyParsed.state.houseRuleProfiles?.length).toBeGreaterThanOrEqual(3);
    }

    // Corrupt houseRuleProfiles in JSON is rejected
    const badObj = JSON.parse(json);
    badObj.houseRuleProfiles[0].unitPreset.units[0].valueCents = -10;
    const badParsed = parseAndValidateImportJson(JSON.stringify(badObj));
    expect(badParsed.ok).toBe(false);
  });

  it('provides house_212_ranch profile with Desktop-identical 212 integer chicken settlement (no half-chicken remainder)', () => {
    const profile = createDefaultHouseRuleProfiles().find(
      (p) => p.id === 'house_212_ranch'
    );
    expect(profile).toBeDefined();
    expect(profile!.defaultRules.main.mode).toBe('mode_212');
    expect(profile!.defaultRules.winLoss.enabled).toBe(false);
    expect(profile!.defaultRules.pentakill.bountyPerTeammateCents).toBe(0);

    const room = createRoomFromHouseRuleProfile('212牧场同口径测试', profile!);
    const names = [
      '迷离之道',
      '冰块哥',
      '石页',
      '炫神',
      '酱油瓶',
    ];
    room.players.forEach((p, idx) => {
      p.name = names[idx];
    });

    const threeGames: Array<{
      id: string;
      outcome: 'win' | 'loss';
      damages: number[];
      pentas: number[];
    }> = [
      { id: 'r1', outcome: 'win', damages: [65645, 36213, 66351, 66417, 28001], pentas: [0, 0, 0, 0, 0] },
      { id: 'r2', outcome: 'win', damages: [119749, 14191, 49792, 57889, 36481], pentas: [1, 0, 0, 0, 0] },
      { id: 'r3', outcome: 'loss', damages: [12814, 16508, 49690, 54469, 28559], pentas: [0, 0, 0, 1, 0] },
    ];

    const chicken = 10 * AMOUNT_SCALE;
    const netById = new Map<string, number>(room.players.map((p) => [p.id, 0]));

    threeGames.forEach((g, idx) => {
      const roundInput: RoundInput = {
        id: g.id,
        roundNumber: idx + 1,
        createdAt: new Date().toISOString(),
        matchOutcome: g.outcome,
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: idx + 1,
        ruleSnapshot: {
          ...room.defaultRules,
          unitPresetSnapshot: room.unitPreset,
          persistentHooksSnapshot: [],
        },
        playerStats: room.players.map((p, i) => ({
          playerId: p.id,
          damage: g.damages[i],
          damageTaken: 0,
          gold: 0,
          kills: 0,
          deaths: 0,
          assists: 0,
          healing: 0,
          heartsteelStacks: 0,
          customScore: 0,
          pentakills: g.pentas[i],
          forcedBottom: false,
          team212: i < 2 ? 'A' : i === 2 ? 'B' : 'C',
        })),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      };
      const res = calculateRoundSettlement(roundInput, room.players, []);
      expect(res.zeroSumCheckCents).toBe(0);
      for (const b of res.playerBreakdowns) {
        netById.set(b.playerId, (netById.get(b.playerId) ?? 0) + b.totalCents);
      }
    });

    // Exact parity with Desktop EXE (MainStake = 1鸡):
    // 石页 +4鸡, 迷离之道 0, 冰块哥 0, 炫神 -2鸡, 酱油瓶 -2鸡
    const netByName = Object.fromEntries(
      room.players.map((p) => [p.name, netById.get(p.id) ?? 0])
    );
    expect(netByName).toEqual({
      '迷离之道': 0,
      '冰块哥': 0,
      '石页': 4 * chicken,
      '炫神': -2 * chicken,
      '酱油瓶': -2 * chicken,
    });

    const plan = solveMinimalTransfers(
      Object.fromEntries(
        room.players.map((p) => [p.id, netById.get(p.id) ?? 0])
      )
    );
    expect(plan.transfers).toHaveLength(2);
    expect(plan.transfers.every((t) => t.amountCents === 2 * chicken)).toBe(true);
  });
});

describe('first-visit state', () => {
  it('starts with one empty table from the default house rules instead of the example table', () => {
    const state = createInitialAppState();
    expect(state.rooms).toHaveLength(1);
    const room = state.rooms[0];
    expect(state.activeRoomId).toBe(room.id);
    expect(room.rounds).toHaveLength(0);
    expect(room.name).toBe('我的海斗桌');
    expect(state.defaultHouseRuleProfileId).toBe(DEFAULT_HOUSE_RULE_PROFILES[0].id);
    expect(room.players.some((p) => p.name === '炫神')).toBe(false);

    // The example table is still available on demand (「看一桌示例」).
    const demo = createDemoAppState();
    expect(demo.rooms[0].rounds.length).toBeGreaterThan(0);
  });
});
