import {
  MetricConfig,
  MetricType,
  Player,
  RankDirection,
  RoundPlayerStats,
} from './types';

export interface MetricMeta {
  type: MetricType;
  label: string;
  shortLabel: string;
  description: string;
  defaultDirection: RankDirection;
  needsDamage: boolean;
  needsTaken: boolean;
  needsGold: boolean;
  needsKda: boolean;
  needsHealing: boolean;
  needsHeartsteel: boolean;
  needsCustom: boolean;
}

export const METRIC_META_MAP: Record<MetricType, MetricMeta> = {
  damage: {
    type: 'damage',
    label: '纯对英雄伤害',
    shortLabel: '伤害',
    description: '最经典的 ARAM 伤害局口径，只看赛后对英雄总伤害',
    defaultDirection: 'higher_wins',
    needsDamage: true,
    needsTaken: false,
    needsGold: false,
    needsKda: false,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  classic_composite: {
    type: 'classic_composite',
    label: '经典综合分 (伤害 + 承伤/2)',
    shortLabel: '综合分',
    description: '照顾前排坦克：伤害 + 承伤÷2；212 模式 3F 单人自动 ×2 即 伤害×2 + 承伤',
    defaultDirection: 'higher_wins',
    needsDamage: true,
    needsTaken: true,
    needsGold: false,
    needsKda: false,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  op_score: {
    type: 'op_score',
    label: '简化版 OP 综合评分 (0~10分)',
    shortLabel: 'OP分',
    description: '4×(伤/均伤) + 2×(承/均承) + 2×(经/均经) + (K×1.0 + A×0.7 - D×0.8)/10，截断 [0, 10]',
    defaultDirection: 'higher_wins',
    needsDamage: true,
    needsTaken: true,
    needsGold: true,
    needsKda: true,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  healing: {
    type: 'healing',
    label: '治疗量比拼',
    shortLabel: '治疗量',
    description: '软辅/吸血阵容趣味局，按对友方/总治疗量排名',
    defaultDirection: 'higher_wins',
    needsDamage: false,
    needsTaken: false,
    needsGold: false,
    needsKda: false,
    needsHealing: true,
    needsHeartsteel: false,
    needsCustom: false,
  },
  heartsteel: {
    type: 'heartsteel',
    label: '心之钢层数 (叠钢局)',
    shortLabel: '叠钢层数',
    description: '全员心之钢，赛后比拼“叮”出来的叠钢层数',
    defaultDirection: 'higher_wins',
    needsDamage: false,
    needsTaken: false,
    needsGold: false,
    needsKda: false,
    needsHealing: false,
    needsHeartsteel: true,
    needsCustom: false,
  },
  damage_taken: {
    type: 'damage_taken',
    label: '承受伤害榜',
    shortLabel: '承伤',
    description: '坦克肉搏专场，比拼谁抗伤害最高',
    defaultDirection: 'higher_wins',
    needsDamage: false,
    needsTaken: true,
    needsGold: false,
    needsKda: false,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  deaths_most: {
    type: 'deaths_most',
    label: '生存榜 (死亡最少胜 / 死亡最多垫底)',
    shortLabel: '死亡数',
    description: '死亡越少排名越高，死亡最多者垫底让分（可在方向开关反选）',
    defaultDirection: 'lower_wins',
    needsDamage: false,
    needsTaken: false,
    needsGold: false,
    needsKda: true,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  kills_least: {
    type: 'kills_least',
    label: '击杀数比拼',
    shortLabel: '击杀数',
    description: '按击杀数排名，默认击杀最少者垫底（可切换“不拿头局”反向）',
    defaultDirection: 'higher_wins',
    needsDamage: false,
    needsTaken: false,
    needsGold: false,
    needsKda: true,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  gold_least: {
    type: 'gold_least',
    label: '经济榜',
    shortLabel: '经济',
    description: '按本局获取对局经济总量排名，经济最低者垫底让分',
    defaultDirection: 'higher_wins',
    needsDamage: false,
    needsTaken: false,
    needsGold: true,
    needsKda: false,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: false,
  },
  custom_score: {
    type: 'custom_score',
    label: '自定义分 / 锻体帽子数',
    shortLabel: '自定义分',
    description: '适用于纯锻体/帽子局、大招命中次数等任意手动打分玩法',
    defaultDirection: 'higher_wins',
    needsDamage: false,
    needsTaken: false,
    needsGold: false,
    needsKda: false,
    needsHealing: false,
    needsHeartsteel: false,
    needsCustom: true,
  },
};

function safeNum(n: number | undefined): number {
  return Number.isFinite(n) ? (n as number) : 0;
}

export function computeMetricScores(
  statsList: RoundPlayerStats[],
  playersById: Map<string, Player>,
  metric: MetricConfig
): Map<string, number> {
  const result = new Map<string, number>();
  if (statsList.length === 0) return result;

  // Averages for OP score
  const avgDmg =
    statsList.reduce((acc, s) => acc + Math.max(0, safeNum(s.damage)), 0) /
    statsList.length;
  const avgTaken =
    statsList.reduce((acc, s) => acc + Math.max(0, safeNum(s.damageTaken)), 0) /
    statsList.length;
  const avgGold =
    statsList.reduce((acc, s) => acc + Math.max(0, safeNum(s.gold)), 0) /
    statsList.length;

  for (const s of statsList) {
    let raw = 0;
    switch (metric.metricType) {
      case 'damage':
        raw = safeNum(s.damage);
        break;
      case 'classic_composite':
        raw = safeNum(s.damage) + safeNum(s.damageTaken) / 2;
        break;
      case 'op_score': {
        const dmgRatio = avgDmg > 0 ? Math.max(0, safeNum(s.damage)) / avgDmg : 1;
        const takenRatio =
          avgTaken > 0 ? Math.max(0, safeNum(s.damageTaken)) / avgTaken : 1;
        const goldRatio =
          avgGold > 0 ? Math.max(0, safeNum(s.gold)) / avgGold : 1;
        const kdaPart =
          (safeNum(s.kills) * 1.0 +
            safeNum(s.assists) * 0.7 -
            safeNum(s.deaths) * 0.8) /
          10;
        const score = 4 * dmgRatio + 2 * takenRatio + 2 * goldRatio + kdaPart;
        raw = Math.min(10, Math.max(0, Math.round(score * 100) / 100));
        break;
      }
      case 'healing':
        raw = safeNum(s.healing);
        break;
      case 'heartsteel':
        raw = safeNum(s.heartsteelStacks);
        break;
      case 'damage_taken':
        raw = safeNum(s.damageTaken);
        break;
      case 'deaths_most':
        raw = safeNum(s.deaths);
        break;
      case 'kills_least':
        raw = safeNum(s.kills);
        break;
      case 'gold_least':
        raw = safeNum(s.gold);
        break;
      case 'custom_score':
        raw = safeNum(s.customScore);
        break;
    }

    // Apply optional "只刷伤害不拿头局" kill penalty
    if (metric.killPenaltyPerKill > 0) {
      const sign = metric.rankDirection === 'higher_wins' ? -1 : 1;
      raw += sign * safeNum(s.kills) * metric.killPenaltyPerKill;
    }

    // Apply personal handicap compensation if enabled (prefer per-round snapshot over mutable room player)
    if (metric.applyHandicap) {
      const player = playersById.get(s.playerId);
      const rawMult =
        s.handicapMultiplier !== undefined
          ? s.handicapMultiplier
          : player?.handicapMultiplier;
      const rawBonus =
        s.handicapBonus !== undefined ? s.handicapBonus : player?.handicapBonus;
      const mult =
        rawMult !== undefined && Number.isFinite(rawMult) && rawMult > 0
          ? rawMult
          : 1;
      const bonus =
        rawBonus !== undefined && Number.isFinite(rawBonus) ? rawBonus : 0;
      raw = raw * mult + bonus;
    }

    // Round to 2 decimal places to avoid floating-point comparison jitter
    result.set(s.playerId, Math.round(raw * 100) / 100);
  }

  return result;
}

/**
 * Returns >0 if scoreA is better than scoreB, <0 if worse, 0 if tied.
 */
export function compareMetricScore(
  scoreA: number,
  scoreB: number,
  direction: RankDirection
): number {
  const diff = scoreA - scoreB;
  if (Math.abs(diff) < 1e-9) return 0;
  return direction === 'higher_wins' ? diff : -diff;
}

export interface RankedPlayer {
  playerId: string;
  score: number;
  /** 1-based rank (1 = best). Forced-bottom players are placed at the end. */
  rank: number;
  forcedBottom: boolean;
  exemptFromBottom: boolean;
}

/**
 * Ranks players from best (index 0) to worst (index N-1).
 * Respects:
 * 1) forcedBottom players are always placed at the worst positions.
 * 2) exemptFromBottom (e.g. pentakill exemption) prevents landing in the last position when non-exempt players exist.
 */
export function rankRoundPlayers(
  statsList: RoundPlayerStats[],
  scoreMap: Map<string, number>,
  direction: RankDirection,
  pentakillExemptBottom: boolean
): RankedPlayer[] {
  const items = statsList.map((s) => ({
    playerId: s.playerId,
    score: scoreMap.get(s.playerId) ?? 0,
    forcedBottom: Boolean(s.forcedBottom),
    exemptFromBottom:
      pentakillExemptBottom && s.pentakills > 0 && !s.forcedBottom,
  }));

  // First sort normally (non-forcedBottom before forcedBottom; within each group best score first)
  items.sort((a, b) => {
    if (a.forcedBottom !== b.forcedBottom) {
      return a.forcedBottom ? 1 : -1;
    }
    const cmp = compareMetricScore(b.score, a.score, direction);
    if (cmp !== 0) return cmp;
    return a.playerId.localeCompare(b.playerId);
  });

  // If last place is exemptFromBottom (e.g. got a Pentakill) and there is a non-exempt player above them,
  // demote ONLY the worst non-exempt player into the last position so the exempt player escapes last
  // without being vaulted past higher-ranked players.
  if (items.length >= 2) {
    const lastIdx = items.length - 1;
    if (items[lastIdx].exemptFromBottom && !items[lastIdx].forcedBottom) {
      let swapIdx = lastIdx - 1;
      while (swapIdx >= 0 && items[swapIdx].exemptFromBottom) {
        swapIdx--;
      }
      if (swapIdx >= 0) {
        const [demoted] = items.splice(swapIdx, 1);
        items.push(demoted);
      }
    }
  }

  // Assign 1-based ranks (tied non-forced players share rank number only in display, index defines order)
  return items.map((item, index) => ({
    ...item,
    rank: index + 1,
  }));
}
