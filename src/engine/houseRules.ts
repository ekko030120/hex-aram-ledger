import { createDefaultRules } from './rulesData';
import {
  AMOUNT_SCALE,
  AVATAR_COLORS,
  BonusFineItem,
  DEFAULT_UNIT_PRESETS,
  HouseRuleProfile,
  HouseRuleRosterMember,
  Player,
  Room,
  SpecialPenaltyPreset,
} from './types';

function deepClone<T>(val: T): T {
  return JSON.parse(JSON.stringify(val)) as T;
}

const BUILTIN_TIMESTAMP = '2026-01-01T00:00:00.000Z';

function buildBuiltinProfiles(): HouseRuleProfile[] {
  // 1. 亲友经典 5黑 4抓1 + 禁炸家规 (10 / 100 / 1000)
  const friendsPreset = deepClone(DEFAULT_UNIT_PRESETS[1]);
  const friendsChicken = 10 * AMOUNT_SCALE;
  const friendsRules = createDefaultRules(friendsChicken);
  friendsRules.main.mode = 'grab_1';
  friendsRules.main.baseStakeCents = friendsChicken;
  friendsRules.main.grab1PayoutStyle = 'per_winner';
  friendsRules.winLoss.enabled = true;
  friendsRules.winLoss.lossMultiplier = 2;
  friendsRules.pentakill.bountyPerTeammateCents = friendsChicken;
  friendsRules.pentakill.exemptFromBottom = true;

  // 2. 大比分牧场桌 (100 / 1000 / 10000 · 4抓1随机分池 + 伤害凑十)
  const streamerPreset = deepClone(DEFAULT_UNIT_PRESETS[0]);
  const streamerChicken = 100 * AMOUNT_SCALE;
  const streamerRules = createDefaultRules(streamerChicken);
  streamerRules.main.mode = 'grab_1';
  streamerRules.main.baseStakeCents = 4 * streamerChicken;
  streamerRules.main.grab1PayoutStyle = 'pool_lucky';
  streamerRules.winLoss.enabled = true;
  streamerRules.winLoss.lossMultiplier = 2;
  streamerRules.niuniu.enabled = true;
  streamerRules.niuniu.baseStakeCents = streamerChicken;
  streamerRules.pentakill.bountyPerTeammateCents = 2 * streamerChicken;
  streamerRules.pentakill.doubleMainStake = true;

  // 3. 亲友保三温柔局 (10 / 50 / 100 · 保三对位 + 经典综合分)
  const gentlePreset = deepClone(DEFAULT_UNIT_PRESETS[2]);
  const gentleChicken = 10 * AMOUNT_SCALE;
  const gentleRules = createDefaultRules(gentleChicken);
  gentleRules.main.mode = 'grab_2';
  gentleRules.main.grab2Variant = 'keep3_paired';
  gentleRules.main.baseStakeCents = gentleChicken;
  gentleRules.metric.metricType = 'classic_composite';
  gentleRules.damageGapCrit.enabled = true;
  gentleRules.damageGapCrit.minDamageThreshold = 12000;
  gentleRules.damageGapCrit.multiplier = 2;

  // 4. 212 牧场伤害桌 (10 / 100 / 1000 · 与桌面助手 212 口径 100% 一致：每队 2鸡 = 双人各1鸡 / 3楼单人2鸡)
  const ranch212Preset = deepClone(DEFAULT_UNIT_PRESETS[1]);
  const ranch212Chicken = 10 * AMOUNT_SCALE;
  const ranch212Rules = createDefaultRules(ranch212Chicken);
  ranch212Rules.main.mode = 'mode_212';
  ranch212Rules.main.baseStakeCents = 2 * ranch212Chicken; // 每队 2鸡：两人组各 1鸡，3楼单人 2鸡
  ranch212Rules.metric.metricType = 'damage';
  ranch212Rules.winLoss.enabled = false;
  ranch212Rules.pentakill.bountyPerTeammateCents = 0;
  ranch212Rules.pentakill.exemptFromBottom = false;
  ranch212Rules.pentakill.doubleMainStake = false;

  return [
    {
      id: 'house_friends_classic',
      name: '车队经典 5黑 4抓1 + 禁炸家规',
      description:
        '亲友十进制 (1鸡=10/1羊=100/1牛=1000) · 4抓1 每份1鸡 · 输局×2 · 五杀免垫底 · 内置禁炸/点水晶/抢五杀规则',
      isBuiltin: true,
      createdAt: BUILTIN_TIMESTAMP,
      updatedAt: BUILTIN_TIMESTAMP,
      unitPreset: friendsPreset,
      defaultRules: friendsRules,
      defaultVariantTags: ['禁炸局', '明牌伤害局'],
      specialPenaltyPresets: [
        {
          id: 'sp_banned_bomb_1',
          category: 'banned_augment',
          label: '选禁炸三禁海克斯 (向全队记分+强制垫底)',
          pattern: 'one_pays_others',
          amountPerPersonCents: friendsChicken,
          forceBottom: true,
          note: '俯冲轰炸/小丑学院/鲨鱼诱饵违约',
        },
        {
          id: 'sp_hit_nexus_1',
          category: 'hit_nexus',
          label: '偷点水晶/违规早投 (向每人记2鸡)',
          pattern: 'one_pays_others',
          amountPerPersonCents: 2 * friendsChicken,
          forceBottom: false,
        },
        {
          id: 'sp_steal_penta_1',
          category: 'steal_penta',
          label: '抢队友五杀 (定向记2鸡)',
          pattern: 'direct',
          amountPerPersonCents: 2 * friendsChicken,
        },
        {
          id: 'sp_zero_death_1',
          category: 'zero_death',
          label: '全场0阵亡铁人加分 (全队各加1鸡)',
          pattern: 'others_pay_one',
          amountPerPersonCents: friendsChicken,
        },
      ],
    },
    {
      id: 'house_streamer_ranch',
      name: '大比分牧场桌 (4抓1随机分池 + 伤害凑十)',
      description:
        '大比分档 (1鸡=100/1羊=1000/1牛=10000) · 4鸡随机分池 · 同步开1鸡伤害凑十 · 输局×2 · 五杀主局×2',
      isBuiltin: true,
      createdAt: BUILTIN_TIMESTAMP,
      updatedAt: BUILTIN_TIMESTAMP,
      unitPreset: streamerPreset,
      defaultRules: streamerRules,
      defaultVariantTags: ['禁炸局'],
      specialPenaltyPresets: [
        {
          id: 'sp_ranch_bomb',
          category: 'banned_augment',
          label: '禁炸违约 (向每人记1鸡+强制垫底)',
          pattern: 'one_pays_others',
          amountPerPersonCents: streamerChicken,
          forceBottom: true,
        },
        {
          id: 'sp_ranch_nexus',
          category: 'hit_nexus',
          label: '点水晶违约 (向每人记2鸡)',
          pattern: 'one_pays_others',
          amountPerPersonCents: 2 * streamerChicken,
        },
        {
          id: 'sp_ranch_first_blood',
          category: 'first_blood',
          label: '开局一血高光加分 (全队各加1鸡)',
          pattern: 'others_pay_one',
          amountPerPersonCents: streamerChicken,
        },
      ],
    },
    {
      id: 'house_gentle_keep3',
      name: '亲友保三温柔局 (经典综合分 + 断层暴击)',
      description:
        '亲友 1:5:10 (1鸡=10/1羊=50/1牛=100) · 5人保三对位 · 伤害+承伤/2 兼顾坦克 · 断层暴击×2',
      isBuiltin: true,
      createdAt: BUILTIN_TIMESTAMP,
      updatedAt: BUILTIN_TIMESTAMP,
      unitPreset: gentlePreset,
      defaultRules: gentleRules,
      defaultVariantTags: ['禁炸局'],
      specialPenaltyPresets: [
        {
          id: 'sp_gentle_dice',
          category: 'dice_fine',
          label: '禁骰局买骰/选Ban英雄 (向每人记1鸡)',
          pattern: 'one_pays_others',
          amountPerPersonCents: gentleChicken,
        },
        {
          id: 'sp_gentle_quadra',
          category: 'quadra_kill',
          label: '四杀高光加分 (全队各加1鸡)',
          pattern: 'others_pay_one',
          amountPerPersonCents: gentleChicken,
        },
      ],
    },
    {
      id: 'house_212_ranch',
      name: '212 牧场伤害桌（桌面同口径 · 每人1鸡）',
      description:
        '亲友十进制 (1鸡=10/1羊=100/1牛=1000) · 212 楼层分组 (1-2楼 A / 3楼×2 B / 4-5楼 C) · 双人组每人1鸡、3楼单人2鸡，与桌面助手 100% 同数',
      isBuiltin: true,
      createdAt: BUILTIN_TIMESTAMP,
      updatedAt: BUILTIN_TIMESTAMP,
      unitPreset: ranch212Preset,
      defaultRules: ranch212Rules,
      defaultVariantTags: ['禁炸局'],
      specialPenaltyPresets: [],
    },
  ];
}

export const DEFAULT_HOUSE_RULE_PROFILES: HouseRuleProfile[] =
  buildBuiltinProfiles();

export function createDefaultHouseRuleProfiles(): HouseRuleProfile[] {
  return deepClone(DEFAULT_HOUSE_RULE_PROFILES);
}

export function validateHouseRuleProfile(
  profile: unknown
): { ok: true; profile: HouseRuleProfile } | { ok: false; error: string } {
  if (!profile || typeof profile !== 'object') {
    return { ok: false, error: '家规模板必须是对象。' };
  }
  const p = profile as Partial<HouseRuleProfile>;
  if (typeof p.id !== 'string' || !p.id.trim()) {
    return { ok: false, error: '家规模板缺少有效 id。' };
  }
  if (typeof p.name !== 'string' || !p.name.trim()) {
    return { ok: false, error: '家规模板名称不能为空。' };
  }
  if (
    !p.unitPreset ||
    !Array.isArray(p.unitPreset.units) ||
    p.unitPreset.units.length === 0
  ) {
    return { ok: false, error: `家规模板 "${p.name}" 缺少有效的牧场单位配置。` };
  }
  for (const u of p.unitPreset.units) {
    if (!u || !Number.isFinite(u.valueCents) || u.valueCents <= 0) {
      return {
        ok: false,
        error: `家规模板 "${p.name}" 存在无效的牧场单位换算值。`,
      };
    }
  }
  if (!p.defaultRules || !p.defaultRules.main || !p.defaultRules.metric) {
    return {
      ok: false,
      error: `家规模板 "${p.name}" 缺少默认主玩法或计分规则。`,
    };
  }
  if (
    !Number.isFinite(p.defaultRules.main.baseStakeCents) ||
    p.defaultRules.main.baseStakeCents < 0
  ) {
    return {
      ok: false,
      error: `家规模板 "${p.name}" 的主玩法基准分数值非法。`,
    };
  }
  const penalties = Array.isArray(p.specialPenaltyPresets)
    ? p.specialPenaltyPresets
    : [];
  for (const sp of penalties) {
    if (
      !sp ||
      typeof sp.id !== 'string' ||
      typeof sp.label !== 'string' ||
      !Number.isFinite(sp.amountPerPersonCents) ||
      sp.amountPerPersonCents < 0
    ) {
      return {
        ok: false,
        error: `家规模板 "${p.name}" 包含无效的特殊规则项。`,
      };
    }
  }

  const now = new Date().toISOString();
  const sanitizedRoster: HouseRuleRosterMember[] | undefined = Array.isArray(
    p.rosterDefaults
  )
    ? p.rosterDefaults
        .filter((m) => m && typeof m.name === 'string' && m.name.trim().length > 0)
        .map((m) => ({
          name: m.name.trim(),
          role: m.role === 'spectator' ? 'spectator' : 'player',
          handicapMultiplier: Number.isFinite(m.handicapMultiplier)
            ? Math.min(5, Math.max(0.5, m.handicapMultiplier))
            : 1,
          handicapBonus: Number.isFinite(m.handicapBonus) ? m.handicapBonus : 0,
        }))
    : undefined;

  return {
    ok: true,
    profile: {
      id: p.id.trim(),
      name: p.name.trim(),
      description: typeof p.description === 'string' ? p.description.trim() : '',
      isBuiltin: Boolean(p.isBuiltin),
      createdAt: typeof p.createdAt === 'string' ? p.createdAt : now,
      updatedAt: typeof p.updatedAt === 'string' ? p.updatedAt : now,
      unitPreset: deepClone(p.unitPreset),
      defaultRules: deepClone(p.defaultRules),
      defaultVariantTags: Array.isArray(p.defaultVariantTags)
        ? p.defaultVariantTags.filter((t): t is string => typeof t === 'string')
        : [],
      specialPenaltyPresets: deepClone(penalties),
      rosterDefaults:
        sanitizedRoster && sanitizedRoster.length > 0
          ? sanitizedRoster
          : undefined,
    },
  };
}

export function buildHouseRuleProfileFromRoom(
  room: Room,
  meta: {
    id?: string;
    name: string;
    description?: string;
    includeRoster?: boolean;
  }
): HouseRuleProfile {
  const now = new Date().toISOString();
  const rulesCopy = deepClone(room.defaultRules);
  delete (rulesCopy as Partial<{ persistentHooksSnapshot: unknown }>)
    .persistentHooksSnapshot;

  const rosterDefaults: HouseRuleRosterMember[] | undefined = meta.includeRoster
    ? room.players
        .slice()
        .sort((a, b) => a.seat - b.seat)
        .map((p) => ({
          name: p.name,
          role: p.role,
          handicapMultiplier: p.handicapMultiplier,
          handicapBonus: p.handicapBonus,
        }))
    : undefined;

  return {
    id:
      meta.id ??
      `house_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
    name: meta.name.trim() || `${room.name} 家规`,
    description:
      meta.description?.trim() ||
      `保存自房间「${room.name}」的车队专属家规模板`,
    isBuiltin: false,
    createdAt: now,
    updatedAt: now,
    unitPreset: deepClone(room.unitPreset),
    defaultRules: rulesCopy,
    defaultVariantTags: deepClone(room.defaultVariantTags ?? []),
    specialPenaltyPresets: deepClone(room.customPenaltyPresets ?? []),
    rosterDefaults,
  };
}

export function createRoomFromHouseRuleProfile(
  name: string,
  profile: HouseRuleProfile
): Room {
  const now = new Date().toISOString();
  const id = `room_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;

  const roster =
    profile.rosterDefaults && profile.rosterDefaults.length >= 2
      ? profile.rosterDefaults
      : [
          { name: '1楼·大飞', role: 'player' as const, handicapMultiplier: 1, handicapBonus: 0 },
          { name: '2楼·小虎', role: 'player' as const, handicapMultiplier: 1, handicapBonus: 0 },
          { name: '3楼·阿水', role: 'player' as const, handicapMultiplier: 1, handicapBonus: 0 },
          { name: '4楼·左手', role: 'player' as const, handicapMultiplier: 1, handicapBonus: 0 },
          { name: '5楼·小天', role: 'player' as const, handicapMultiplier: 1, handicapBonus: 0 },
        ];

  const players: Player[] = roster.map((m, idx) => ({
    id: `${id}_p${idx + 1}`,
    name: m.name,
    seat: idx + 1,
    role: m.role,
    active: true,
    avatarColor: AVATAR_COLORS[idx % AVATAR_COLORS.length],
    handicapMultiplier: m.handicapMultiplier ?? 1,
    handicapBonus: m.handicapBonus ?? 0,
  }));

  return {
    id,
    name: name.trim() || `${profile.name}桌`,
    createdAt: now,
    updatedAt: now,
    unitPreset: deepClone(profile.unitPreset),
    defaultRules: deepClone(profile.defaultRules),
    players,
    persistentHooks: [],
    rounds: [],
    settlementPayments: [],
    houseRuleProfileId: profile.id,
    defaultVariantTags: deepClone(profile.defaultVariantTags ?? []),
    customPenaltyPresets: deepClone(profile.specialPenaltyPresets ?? []),
  };
}

/**
 * Applies a squad house-rule profile onto an existing room.
 * Historical rounds keep their own immutable ruleSnapshot and are NEVER altered.
 * Optionally replaces players ONLY when `applyRoster` is true AND the room has zero rounds/payments.
 */
export function applyHouseRuleProfileToRoom(
  room: Room,
  profile: HouseRuleProfile,
  options?: { applyRosterIfEmpty?: boolean }
): Room {
  const canReplaceRoster =
    Boolean(options?.applyRosterIfEmpty) &&
    room.rounds.length === 0 &&
    room.settlementPayments.length === 0 &&
    room.persistentHooks.length === 0 &&
    Array.isArray(profile.rosterDefaults) &&
    profile.rosterDefaults.length >= 2;

  const nextPlayers: Player[] = canReplaceRoster
    ? profile.rosterDefaults!.map((m, idx) => ({
        id: `${room.id}_p${idx + 1}_${Math.random().toString(36).slice(2, 4)}`,
        name: m.name,
        seat: idx + 1,
        role: m.role,
        active: true,
        avatarColor: AVATAR_COLORS[idx % AVATAR_COLORS.length],
        handicapMultiplier: m.handicapMultiplier ?? 1,
        handicapBonus: m.handicapBonus ?? 0,
      }))
    : room.players;

  return {
    ...room,
    updatedAt: new Date().toISOString(),
    unitPreset: deepClone(profile.unitPreset),
    defaultRules: deepClone(profile.defaultRules),
    houseRuleProfileId: profile.id,
    defaultVariantTags: deepClone(profile.defaultVariantTags ?? []),
    customPenaltyPresets: deepClone(profile.specialPenaltyPresets ?? []),
    players: nextPlayers,
  };
}

export function materializePenaltyPresetToBonusFine(
  preset: SpecialPenaltyPreset,
  actorId: string,
  fallbackTargetId?: string
): BonusFineItem {
  return {
    id: `bf_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
    category: preset.category,
    label: preset.label,
    pattern: preset.pattern,
    actorId,
    targetIds:
      preset.pattern === 'direct' && fallbackTargetId && fallbackTargetId !== actorId
        ? [fallbackTargetId]
        : [],
    amountPerPersonCents: Math.max(0, Math.round(preset.amountPerPersonCents)),
    augmentId: preset.augmentId,
    forceBottom: preset.forceBottom ? true : undefined,
  };
}
