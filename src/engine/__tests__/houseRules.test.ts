import { describe, expect, it } from 'vitest';
import { createDemoRoom, createInitialAppState } from '../demoData';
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
    const state = createInitialAppState();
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
});
