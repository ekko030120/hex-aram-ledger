import {
  createDefaultHouseRuleProfiles,
  createRoomFromHouseRuleProfile,
} from './houseRules';
import { calculateRoundSettlement } from './roundEngine';
import { createDefaultRules } from './rulesData';
import {
  AMOUNT_SCALE,
  AVATAR_COLORS,
  AppStateV1,
  DEFAULT_UNIT_PRESETS,
  PersistentHook,
  Player,
  Room,
  RoundInput,
  RoundRecord,
} from './types';

export { AVATAR_COLORS };

export function createFreshRoom(name: string, presetId: string = 'friends_dec'): Room {
  const preset =
    DEFAULT_UNIT_PRESETS.find((p) => p.id === presetId) ?? DEFAULT_UNIT_PRESETS[1];
  const chickenUnit =
    [...preset.units].sort((a, b) => a.valueCents - b.valueCents)[0]?.valueCents ??
    10 * AMOUNT_SCALE;
  const now = new Date().toISOString();
  const id = `room_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;

  const players: Player[] = [
    { id: `${id}_p1`, name: '1楼·大飞', seat: 1, role: 'player', active: true, avatarColor: AVATAR_COLORS[0], handicapMultiplier: 1, handicapBonus: 0 },
    { id: `${id}_p2`, name: '2楼·小虎', seat: 2, role: 'player', active: true, avatarColor: AVATAR_COLORS[1], handicapMultiplier: 1, handicapBonus: 0 },
    { id: `${id}_p3`, name: '3楼·阿水', seat: 3, role: 'player', active: true, avatarColor: AVATAR_COLORS[2], handicapMultiplier: 1, handicapBonus: 0 },
    { id: `${id}_p4`, name: '4楼·左手', seat: 4, role: 'player', active: true, avatarColor: AVATAR_COLORS[3], handicapMultiplier: 1, handicapBonus: 0 },
    { id: `${id}_p5`, name: '5楼·小天', seat: 5, role: 'player', active: true, avatarColor: AVATAR_COLORS[4], handicapMultiplier: 1, handicapBonus: 0 },
  ];

  return {
    id,
    name,
    createdAt: now,
    updatedAt: now,
    unitPreset: JSON.parse(JSON.stringify(preset)),
    defaultRules: createDefaultRules(chickenUnit),
    players,
    persistentHooks: [],
    rounds: [],
    settlementPayments: [],
  };
}

export function createDemoRoom(): Room {
  const streamerPreset = JSON.parse(JSON.stringify(DEFAULT_UNIT_PRESETS[0]));
  const chicken = 100 * AMOUNT_SCALE; // 1鸡 = 100
  const defaultRules = createDefaultRules(chicken);
  const now = new Date().toISOString();

  const players: Player[] = [
    { id: 'demo_p1', name: '炫神', seat: 1, role: 'player', active: true, avatarColor: '#f59e0b', handicapMultiplier: 1, handicapBonus: 0 },
    { id: 'demo_p2', name: '龙神', seat: 2, role: 'player', active: true, avatarColor: '#06b6d4', handicapMultiplier: 1, handicapBonus: 0 },
    { id: 'demo_p3', name: '阿伟', seat: 3, role: 'player', active: true, avatarColor: '#10b981', handicapMultiplier: 1, handicapBonus: 0 },
    { id: 'demo_p4', name: '老陈', seat: 4, role: 'player', active: true, avatarColor: '#ec4899', handicapMultiplier: 1, handicapBonus: 0 },
    { id: 'demo_p5', name: '小胖', seat: 5, role: 'player', active: true, avatarColor: '#8b5cf6', handicapMultiplier: 1, handicapBonus: 0 },
    { id: 'demo_spec', name: '观战·老王', seat: 6, role: 'spectator', active: true, avatarColor: '#64748b', handicapMultiplier: 1, handicapBonus: 0 },
  ];

  const persistentHooks: PersistentHook[] = [
    {
      id: 'demo_hook_1',
      playerAId: 'demo_p1',
      playerBId: 'demo_p2',
      stakeCents: 2 * chicken, // 2鸡/局
      metric: 'damage',
      active: true,
      createdAt: now,
      note: '炫龙宿敌把挂',
    },
  ];

  const buildRound = (input: RoundInput): RoundRecord => {
    const withSnap: RoundInput = {
      ...input,
      ruleSnapshot: {
        ...input.ruleSnapshot,
        persistentHooksSnapshot: JSON.parse(JSON.stringify(persistentHooks)),
      },
    };
    return {
      ...withSnap,
      result: calculateRoundSettlement(withSnap, players, persistentHooks),
    };
  };

  // Round 1: 4抓1 + 伤害凑十 (demo_p3 hits 21111 五小四同!) + 把挂
  const r1Rules = JSON.parse(JSON.stringify({ ...defaultRules, unitPresetSnapshot: streamerPreset }));
  r1Rules.main.mode = 'grab_1';
  r1Rules.main.baseStakeCents = 4 * chicken; // 4鸡随机分池
  r1Rules.main.grab1PayoutStyle = 'pool_lucky';
  r1Rules.niuniu.enabled = true;
  r1Rules.niuniu.baseStakeCents = chicken; // 1鸡基准分

  const round1 = buildRound({
    id: 'demo_r1',
    roundNumber: 1,
    createdAt: new Date(Date.now() - 3600_000 * 3).toISOString(),
    matchOutcome: 'win',
    variantTags: ['禁炸局', '明牌伤害局'],
    note: '开局热身：4抓1随机分池 + 伤害凑十，阿伟 21,111 触发五小四同(21111满贯)横扫全场！',
    voidScope: 'none',
    luckySeed: 20260401,
    ruleSnapshot: r1Rules,
    playerStats: [
      { playerId: 'demo_p1', damage: 54820, damageTaken: 28000, gold: 15800, kills: 14, deaths: 7, assists: 18, healing: 2400, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p2', damage: 49315, damageTaken: 31000, gold: 14900, kills: 11, deaths: 9, assists: 22, healing: 1200, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p3', damage: 21111, damageTaken: 46500, gold: 13200, kills: 6, deaths: 8, assists: 27, healing: 8500, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p4', damage: 38900, damageTaken: 25400, gold: 14100, kills: 10, deaths: 10, assists: 15, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p5', damage: 18426, damageTaken: 34200, gold: 12600, kills: 5, deaths: 12, assists: 19, healing: 6200, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
    ],
    persistentHookEntries: [{ hookId: 'demo_hook_1', enabled: true, overrideWinner: 'auto' }],
    adhocHooks: [],
    bonusFines: [],
    sideBets: [],
  });

  // Round 2: 212 楼层分组 (经典综合分 + 3F单人x2) + 五杀高光加分 + 把挂
  const r2Rules = JSON.parse(JSON.stringify({ ...defaultRules, unitPresetSnapshot: streamerPreset }));
  r2Rules.main.mode = 'mode_212';
  r2Rules.main.baseStakeCents = 4 * chicken; // 每队基准分 4鸡（双人各2鸡，3F单人4鸡）
  r2Rules.metric.metricType = 'classic_composite';
  r2Rules.pentakill.bountyPerTeammateCents = 2 * chicken;

  const round2 = buildRound({
    id: 'demo_r2',
    roundNumber: 2,
    createdAt: new Date(Date.now() - 3600_000 * 2).toISOString(),
    matchOutcome: 'win',
    variantTags: ['禁炸局'],
    note: '212经典综合分：3F阿伟单人双倍爆C拿五杀，4+5F惨遭垫底！',
    voidScope: 'none',
    luckySeed: 20260402,
    ruleSnapshot: r2Rules,
    playerStats: [
      { playerId: 'demo_p1', damage: 41000, damageTaken: 26000, gold: 15100, kills: 12, deaths: 6, assists: 19, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false, team212: 'A' },
      { playerId: 'demo_p2', damage: 46500, damageTaken: 22000, gold: 15400, kills: 13, deaths: 7, assists: 17, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false, team212: 'A' },
      { playerId: 'demo_p3', damage: 52000, damageTaken: 29000, gold: 17200, kills: 19, deaths: 5, assists: 14, healing: 3200, heartsteelStacks: 0, customScore: 0, pentakills: 1, forcedBottom: false, team212: 'B' },
      { playerId: 'demo_p4', damage: 29000, damageTaken: 35000, gold: 13000, kills: 7, deaths: 10, assists: 21, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false, team212: 'C' },
      { playerId: 'demo_p5', damage: 31500, damageTaken: 28000, gold: 13400, kills: 8, deaths: 9, assists: 20, healing: 4100, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false, team212: 'C' },
    ],
    persistentHookEntries: [{ hookId: 'demo_hook_1', enabled: true, overrideWinner: 'auto' }],
    adhocHooks: [],
    bonusFines: [],
    sideBets: [],
  });

  // Round 3: 5人保三加重 + 输局2x + 禁炸规则扣分 + 观战互动加分
  const r3Rules = JSON.parse(JSON.stringify({ ...defaultRules, unitPresetSnapshot: streamerPreset }));
  r3Rules.main.mode = 'grab_2';
  r3Rules.main.grab2Variant = 'keep3_double_last';
  r3Rules.main.baseStakeCents = 2 * chicken;
  r3Rules.winLoss.enabled = true;
  r3Rules.winLoss.lossMultiplier = 2;

  const round3 = buildRound({
    id: 'demo_r3',
    roundNumber: 3,
    createdAt: new Date(Date.now() - 3600_000).toISOString(),
    matchOutcome: 'loss',
    variantTags: ['禁炸局', '马喽局(下家选人)'],
    note: '输局×2！老陈误选禁炸海克斯「俯冲轰炸(1025)」触发规则扣分，观战老王互动预测命中炫神！',
    voidScope: 'none',
    luckySeed: 20260403,
    ruleSnapshot: r3Rules,
    playerStats: [
      { playerId: 'demo_p1', damage: 61200, damageTaken: 24000, gold: 16200, kills: 15, deaths: 8, assists: 14, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p2', damage: 47800, damageTaken: 31000, gold: 14600, kills: 10, deaths: 10, assists: 16, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p3', damage: 39400, damageTaken: 29500, gold: 13800, kills: 9, deaths: 11, assists: 18, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p4', damage: 55100, damageTaken: 38000, gold: 14900, kills: 12, deaths: 14, assists: 11, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: true },
      { playerId: 'demo_p5', damage: 34200, damageTaken: 26000, gold: 13100, kills: 6, deaths: 12, assists: 15, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
    ],
    persistentHookEntries: [{ hookId: 'demo_hook_1', enabled: true, overrideWinner: 'auto' }],
    adhocHooks: [],
    bonusFines: [
      {
        id: 'demo_fine_1',
        category: 'banned_augment',
        label: '违约选禁炸海克斯：俯冲轰炸(1025 银)',
        pattern: 'one_pays_others',
        actorId: 'demo_p4',
        targetIds: [],
        amountPerPersonCents: chicken,
        augmentId: 1025,
      },
    ],
    sideBets: [
      {
        id: 'demo_bet_1',
        label: '观战老王互动预测炫神拿第1',
        fromPlayerId: 'demo_p2',
        toPlayerId: 'demo_spec',
        amountCents: 3 * chicken,
      },
    ],
  });

  // Round 4: 主局作废(对面怨恨锁链), 仅把挂独立结算
  const r4Rules = JSON.parse(JSON.stringify({ ...defaultRules, unitPresetSnapshot: streamerPreset }));
  const round4 = buildRound({
    id: 'demo_r4',
    roundNumber: 4,
    createdAt: new Date(Date.now() - 1800_000).toISOString(),
    matchOutcome: 'loss',
    variantTags: ['禁炸局'],
    note: '对面出怨恨锁链针对导致主局流局作废，但炫神与龙神的把挂独立照常结算。',
    voidScope: 'main_only',
    voidReason: '怨恨锁链主局作废',
    luckySeed: 20260404,
    ruleSnapshot: r4Rules,
    playerStats: [
      { playerId: 'demo_p1', damage: 28500, damageTaken: 21000, gold: 11200, kills: 6, deaths: 9, assists: 11, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p2', damage: 36400, damageTaken: 24000, gold: 12100, kills: 9, deaths: 7, assists: 13, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p3', damage: 31200, damageTaken: 22000, gold: 11800, kills: 7, deaths: 8, assists: 12, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p4', damage: 29800, damageTaken: 25000, gold: 11400, kills: 6, deaths: 8, assists: 14, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
      { playerId: 'demo_p5', damage: 27100, damageTaken: 26500, gold: 11000, kills: 5, deaths: 9, assists: 15, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
    ],
    persistentHookEntries: [{ hookId: 'demo_hook_1', enabled: true, overrideWinner: 'auto' }],
    adhocHooks: [],
    bonusFines: [],
    sideBets: [],
  });

  const streamerHouse = createDefaultHouseRuleProfiles().find(
    (p) => p.id === 'house_streamer_ranch'
  );

  return {
    id: 'demo_room_streamer',
    name: '炫龙牧场示例桌 (1鸡=100)',
    createdAt: new Date(Date.now() - 3600_000 * 4).toISOString(),
    updatedAt: now,
    unitPreset: streamerPreset,
    defaultRules,
    players,
    persistentHooks,
    rounds: [round1, round2, round3, round4],
    settlementPayments: [],
    houseRuleProfileId: streamerHouse?.id,
    defaultVariantTags: streamerHouse?.defaultVariantTags ?? ['禁炸局'],
    customPenaltyPresets: streamerHouse?.specialPenaltyPresets ?? [],
  };
}

/** State holding only the example table (4 recorded rounds); also the fixture most UI tests render. */
export function createDemoAppState(): AppStateV1 {
  const demoRoom = createDemoRoom();
  const houseRuleProfiles = createDefaultHouseRuleProfiles();
  return {
    schemaVersion: 1,
    activeRoomId: demoRoom.id,
    displayMode: 'both',
    rooms: [demoRoom],
    houseRuleProfiles,
    defaultHouseRuleProfileId: houseRuleProfiles[0]?.id,
  };
}

/**
 * First-visit state: one empty table from the default house rules, not the example table.
 * The example (4 recorded rounds) is one click away via 「看一桌示例」 / loadDemoRoom, so new
 * visitors never mistake made-up rounds for real data.
 */
export function createInitialAppState(): AppStateV1 {
  const houseRuleProfiles = createDefaultHouseRuleProfiles();
  const defaultProfile = houseRuleProfiles[0];
  const firstRoom = defaultProfile
    ? createRoomFromHouseRuleProfile('我的海斗桌', defaultProfile)
    : createFreshRoom('我的海斗桌', 'friends_dec');
  return {
    schemaVersion: 1,
    activeRoomId: firstRoom.id,
    displayMode: 'both',
    rooms: [firstRoom],
    houseRuleProfiles,
    defaultHouseRuleProfileId: defaultProfile?.id,
  };
}
