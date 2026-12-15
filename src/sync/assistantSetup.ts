import {
  MainMode,
  MetricConfig,
  Player,
  RoundPlayerStats,
  Team10pSide,
  Team212Id,
} from '../engine/types';
import { matchRowsToRoomPlayers } from '../ocr/scoreboardParser';
import { ParsedScoreboardRow } from '../ocr/types';
import {
  AssistantGroupId,
  AssistantMode,
  AssistantSetupPayload,
  AssistantSetupPlayer,
} from './types';

/**
 * How the desktop assistant's modes map onto the web ledger:
 *   2+2+1 → 212 / 2v2 (A·B 两人组 + C 单人×2)
 *   2+2   → 212 / 2v2 (A·B 两人组 + 场外把挂 OUT)
 *   十人自定义 → 10人内战 (蓝 / 红)
 *   个人赛 → keep an individual-ranking web mode (4抓1 by default)
 */
export const ASSISTANT_MODE_LABELS: Record<AssistantMode, string> = {
  '2+2+1': '2+2+1',
  '2+2': '2+2',
  solo: '个人赛',
  custom10: '十人自定义',
};

const INDIVIDUAL_WEB_MODES: MainMode[] = ['grab_1', 'grab_2', 'vote_culprit', 'none'];

export function assistantModeToMainMode(
  mode: AssistantMode | undefined,
  current: MainMode
): MainMode {
  switch (mode) {
    case '2+2+1':
    case '2+2':
      return 'mode_212';
    case 'custom10':
      return 'custom_10p';
    case 'solo':
      return INDIVIDUAL_WEB_MODES.includes(current) ? current : 'grab_1';
    default:
      return current;
  }
}

/** The assistant always scores "对英雄伤害 × 个人系数"; mirror that on the web. */
export function assistantMetric(
  current: MetricConfig,
  hasFactors: boolean
): MetricConfig {
  return {
    ...current,
    metricType: 'damage',
    rankDirection: 'higher_wins',
    applyHandicap: current.applyHandicap || hasFactors,
  };
}

export function assistantGroupLabel(
  group: AssistantGroupId | undefined,
  multiplier = 1
): string {
  switch (group) {
    case 'A':
      return 'A 组';
    case 'B':
      return 'B 组';
    case 'C':
      return multiplier > 1 ? `C 组 · 单人×${multiplier}` : 'C 组';
    case 'OUT':
      return '场外把挂';
    case 'BLUE':
      return '蓝方';
    case 'RED':
      return '红方';
    default:
      return '个人';
  }
}

export function formatFactorPct(pct: number | undefined): string {
  const v = Number(pct) > 0 ? Number(pct) / 100 : 1;
  return Number.isInteger(v) ? String(v) : v.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
}

export interface AssistantSetupSection {
  key: string;
  label: string;
  players: AssistantSetupPlayer[];
}

const SECTION_ORDER = ['SOLO', 'A', 'B', 'C', 'BLUE', 'RED', 'OUT', 'EXCLUDED'];

/** Groups the mirrored players into display sections (A / B / C / 场外 / 蓝 / 红 / 路人). */
export function groupAssistantSetup(setup: AssistantSetupPayload): AssistantSetupSection[] {
  const sections = new Map<string, AssistantSetupSection>();
  for (const p of setup.players) {
    const key = p.excluded ? 'EXCLUDED' : p.group || 'SOLO';
    let sec = sections.get(key);
    if (!sec) {
      sec = {
        key,
        label:
          key === 'EXCLUDED'
            ? '路人（不计）'
            : key === 'SOLO'
            ? setup.mode === 'solo'
              ? '个人赛 · 各自排名'
              : '未分组'
            : assistantGroupLabel(p.group, p.multiplier),
        players: [],
      };
      sections.set(key, sec);
    }
    sec.players.push(p);
  }
  const rank = (k: string) => {
    const i = SECTION_ORDER.indexOf(k);
    return i >= 0 ? i : 50;
  };
  return [...sections.values()].sort((a, b) => rank(a.key) - rank(b.key));
}

function setupPlayerSourceName(p: AssistantSetupPlayer): string {
  if (p.gameName) return p.tagLine ? `${p.gameName}#${p.tagLine}` : p.gameName;
  return p.name;
}

/**
 * Applies the assistant's groups / personal factors to the web draft for every table player
 * that can be matched confidently (remembered binding or a clear name match).
 * Unmatched players are left untouched and reported back.
 */
export function alignStatsWithAssistantSetup(
  stats: RoundPlayerStats[],
  setup: AssistantSetupPayload,
  roomPlayers: Player[],
  savedBindings?: Record<string, string>
): { playerStats: RoundPlayerStats[]; matchedCount: number; unmatchedNames: string[] } {
  const counted = setup.players.filter((p) => !p.excluded);
  const rows: ParsedScoreboardRow[] = counted.map((p, idx) => ({
    id: `setup_${idx + 1}`,
    rawName: setupPlayerSourceName(p),
    displayName: p.name,
    assistantGroup: p.group,
    assistantFactorPct: p.factorPct,
    kills: 0,
    deaths: 0,
    assists: 0,
    damage: 0,
    damageTaken: 0,
    gold: 0,
    healing: 0,
    pentakills: 0,
    confidence: 'high',
    rawLine: p.name,
  }));
  const mapped = matchRowsToRoomPlayers(rows, roomPlayers, savedBindings);
  const byPlayerId = new Map<string, (typeof mapped)[number]>();
  const unmatchedNames: string[] = [];
  mapped.forEach((m, idx) => {
    if (m.targetPlayerId && m.matchScore >= 0.6) {
      byPlayerId.set(m.targetPlayerId, m);
    } else {
      unmatchedNames.push(counted[idx].name);
    }
  });

  const is212 = setup.mode === '2+2+1' || setup.mode === '2+2';
  const is10 = setup.mode === 'custom10';
  const playerStats = stats.map((s) => {
    const m = byPlayerId.get(s.playerId);
    if (!m) return s;
    const g = m.assistantGroup;
    const team212: Team212Id | undefined =
      is212 && (g === 'A' || g === 'B' || g === 'C' || g === 'OUT') ? g : s.team212;
    const team10p: Team10pSide | undefined = is10
      ? g === 'BLUE'
        ? 'blue'
        : g === 'RED'
        ? 'red'
        : s.team10p
      : s.team10p;
    const factor = m.assistantFactorPct ? m.assistantFactorPct / 100 : undefined;
    return {
      ...s,
      team212,
      team10p,
      handicapMultiplier: factor ?? s.handicapMultiplier,
      handicapBonus: factor !== undefined ? 0 : s.handicapBonus,
    };
  });
  return { playerStats, matchedCount: byPlayerId.size, unmatchedNames };
}

/** True when nothing has been typed into the draft yet (safe to re-arrange automatically). */
export function isPristineDraftStats(stats: RoundPlayerStats[]): boolean {
  return stats.every(
    (s) =>
      !s.damage &&
      !s.damageTaken &&
      !s.gold &&
      !s.kills &&
      !s.deaths &&
      !s.assists &&
      !s.healing &&
      !s.customScore
  );
}

export function assistantSetupSignature(setup: AssistantSetupPayload | null | undefined): string {
  if (!setup || !setup.active) return '';
  return JSON.stringify({
    m: setup.mode,
    l: setup.groupsLocked,
    p: setup.players.map((p) => [p.name, p.group || '', p.factorPct, p.excluded]),
  });
}
