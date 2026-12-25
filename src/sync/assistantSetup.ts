import {
  AdHocHook,
  Custom10pVariant,
  Grab1PayoutStyle,
  Grab2Variant,
  MainMode,
  MainRuleConfig,
  MetricConfig,
  PersistentHook,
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
 *   2+2+1 → 212 (A 1-2楼 + B 3楼单人×2 + C 4-5楼; assistants before 2.4 put the single in C —
 *           the web 212 math doubles whichever team has one member, so both line up)
 *   2+2   → 212 / 2v2 (A·B 两人组 + 场外把挂 OUT)
 *   十人自定义 → 10人内战 (蓝 / 红)
 *   个人赛 / 各自为战 (also 212 picked with fewer than 5 people) → an individual web mode (4抓1 by default)
 */
export const ASSISTANT_MODE_LABELS: Record<AssistantMode, string> = {
  '2+2+1': '212',
  '2+2': '2+2',
  solo: '各自为战',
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

/**
 * Maps a desktop AssistantSetupPayload (including its selected soloPayout rule when in solo mode)
 * onto the matching Web main mode & grab2Variant, preserving backward compatibility when soloPayout
 * is absent (older desktop versions).
 */
export function assistantSetupToWebMainRule(
  setup: Pick<AssistantSetupPayload, 'mode' | 'soloPayout'>,
  currentMode: MainMode,
  currentGrab2Variant: Grab2Variant
): { mode: MainMode; grab2Variant: Grab2Variant } {
  if (setup.mode === 'solo' && setup.soloPayout) {
    switch (setup.soloPayout) {
      case 'head_tail':
        return { mode: 'grab_2', grab2Variant: 'head_tail' };
      case 'winner_all':
        return { mode: 'grab_2', grab2Variant: 'winner_takes_all' };
      case 'keep_mid':
        return { mode: 'grab_2', grab2Variant: 'keep3_paired' };
      case 'grab_1':
        return { mode: 'grab_1', grab2Variant: currentGrab2Variant };
    }
  }
  return {
    mode: assistantModeToMainMode(setup.mode, currentMode),
    grab2Variant: currentGrab2Variant,
  };
}

/** Formats a concise, accurate display badge for a Web main rule (showing the active grab2Variant). */
export function formatWebMainRuleLabel(
  main: Pick<MainRuleConfig, 'mode' | 'grab2Variant'>,
  playerCount?: number
): string {
  switch (main.mode) {
    case 'grab_1':
      if (playerCount === 3) return '3给1、2';
      if (playerCount === 4) return '3抓1';
      return '4抓1';
    case 'grab_2':
      switch (main.grab2Variant) {
        case 'head_tail':
          return playerCount === 3 ? '1收2跑3出' : '首尾对决';
        case 'winner_takes_all':
          return playerCount === 3 ? '2、3给1' : '首位独收';
        case 'keep3_paired':
          return playerCount === 3 ? '1收2跑3出' : playerCount === 4 ? '2抓2对位' : '保三对位';
        case 'keep3_pool_equal':
          return '保三分池平分';
        case 'keep3_pool_lucky':
          return '保三随机分池';
        case 'keep3_double_last':
          return '保三加重';
        case 'full_ladder':
          return '全梯度排位';
        default:
          return '保三 / 2抓2';
      }
    case 'mode_212':
      return '212 / 2v2';
    case 'custom_10p':
      return '10人内战';
    case 'vote_culprit':
      return '战犯 / 卧底';
    case 'none':
      return '仅互动玩法';
    default:
      return main.mode;
  }
}

/**
 * Returns the per-member stake corresponding to a mode's `baseStakeCents`:
 * in `mode_212` and `custom_10p (dual_212)`, `baseStakeCents` is per team (= 2× per duo member),
 * while 1v1 hooks, fines, and side-bets are per member.
 */
export function defaultPerMemberStakeCents(
  mainRules: Pick<MainRuleConfig, 'mode' | 'baseStakeCents' | 'custom10pVariant'>,
  fallbackCents = 10000
): number {
  const raw =
    Number.isFinite(mainRules.baseStakeCents) && mainRules.baseStakeCents > 0
      ? mainRules.baseStakeCents
      : fallbackCents;
  const isTeam212Stake =
    mainRules.mode === 'mode_212' ||
    (mainRules.mode === 'custom_10p' && mainRules.custom10pVariant === 'dual_212');
  return isTeam212Stake ? Math.max(1, Math.round(raw / 2)) : Math.max(1, Math.round(raw));
}

/**
 * Keeps the per-member stake consistent when the desktop assistant switches between
 * team-stake 212 modes (`mode_212`, or `custom_10p` with `dual_212`, where web `baseStakeCents`
 * is per team = 2× per duo member) and per-player modes (`grab_1` per_winner, `grab_2`,
 * standard `custom_10p`, `vote_culprit`).
 */
export function adjustBaseStakeForModeSwitch(
  baseStakeCents: number,
  prevMode: MainMode,
  nextMode: MainMode,
  grab1PayoutStyle?: Grab1PayoutStyle,
  custom10pVariant?: Custom10pVariant
): number {
  if (prevMode === nextMode || !Number.isFinite(baseStakeCents) || baseStakeCents <= 0) {
    return baseStakeCents;
  }
  const isTeam212StakeMode = (m: MainMode) =>
    m === 'mode_212' || (m === 'custom_10p' && custom10pVariant === 'dual_212');
  const isPerPlayerMode = (m: MainMode) =>
    m === 'grab_2' ||
    (m === 'custom_10p' && custom10pVariant !== 'dual_212') ||
    m === 'vote_culprit' ||
    (m === 'grab_1' && (!grab1PayoutStyle || grab1PayoutStyle === 'per_winner'));
  if (isTeam212StakeMode(prevMode) && isPerPlayerMode(nextMode)) {
    return Math.max(1, Math.round(baseStakeCents / 2));
  }
  if (isPerPlayerMode(prevMode) && isTeam212StakeMode(nextMode)) {
    return Math.round(baseStakeCents * 2);
  }
  return baseStakeCents;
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
    case 'B':
    case 'C':
      return multiplier > 1 ? `${group} 组 · 单人×${multiplier}` : `${group} 组`;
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
    floor:
      typeof p.floor === 'number' && Number.isInteger(p.floor) && p.floor >= 1 && p.floor <= 10
        ? p.floor
        : undefined,
    assistantGroup: p.group,
    assistantGroupMultiplier: p.multiplier,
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
  const moveUnmatchedToOut =
    byPlayerId.size > 0 &&
    (setup.mode === '2+2' || (setup.mode === '2+2+1' && unmatchedNames.length === 0));
  const playerStats = stats.map((s) => {
    const m = byPlayerId.get(s.playerId);
    if (!m) {
      return moveUnmatchedToOut ? { ...s, team212: 'OUT' as Team212Id } : s;
    }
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

/** True when a room player still carries a factory default placeholder name (e.g. 1楼·大飞 / 1号玩家 / 桌长). */
export function isPlaceholderSeatName(name: string | undefined): boolean {
  const clean = (name || '').trim();
  if (!clean) return true;
  if (/^[1-5]楼[·•.\s]?(大飞|小虎|阿水|左手|小天)$/.test(clean)) return true;
  if (/^\d+号玩家$/.test(clean)) return true;
  if (/^(桌长|玩家\d+|席位\d+)$/.test(clean)) return true;
  return false;
}

/**
 * When the web room still uses factory placeholder seat names (like 1楼·大飞..5楼·小天)
 * and the desktop assistant pushes real players, pair placeholder seats in order to the
 * desktop summoner names so grouping, stats import, and hooks line up automatically.
 */
export function computePlaceholderRenamesFromSetup(
  setup: AssistantSetupPayload,
  roomPlayers: Player[]
): Array<{ playerId: string; oldName: string; newName: string }> {
  const countedRaw = setup.players.filter((p) => !p.excluded && p.name.trim());
  const allHaveDistinctFloors =
    countedRaw.length >= 2 &&
    countedRaw.every(
      (p) => typeof p.floor === 'number' && Number.isInteger(p.floor) && p.floor >= 1
    ) &&
    new Set(countedRaw.map((p) => p.floor)).size === countedRaw.length;
  const counted = allHaveDistinctFloors
    ? [...countedRaw].sort((a, b) => (a.floor ?? 99) - (b.floor ?? 99))
    : countedRaw;
  const activeSeatPlayers = roomPlayers
    .filter((p) => p.role === 'player' && p.active)
    .sort((a, b) => a.seat - b.seat);
  const placeholderSeats = activeSeatPlayers.filter((p) =>
    isPlaceholderSeatName(p.name)
  );
  if (placeholderSeats.length === 0 || counted.length === 0) return [];

  const takenNames = new Set(
    roomPlayers
      .filter((p) => !isPlaceholderSeatName(p.name))
      .map((p) => p.name.trim().toLowerCase())
  );
  const candidateNames = counted
    .map((p) => p.name.trim().slice(0, 24))
    .filter((nm) => nm && !isPlaceholderSeatName(nm) && !takenNames.has(nm.toLowerCase()));

  const renames: Array<{ playerId: string; oldName: string; newName: string }> = [];
  const usedNames = new Set<string>(takenNames);
  let candIdx = 0;
  for (const seatPlayer of placeholderSeats) {
    while (candIdx < candidateNames.length && usedNames.has(candidateNames[candIdx].toLowerCase())) {
      candIdx += 1;
    }
    if (candIdx >= candidateNames.length) break;
    const nextName = candidateNames[candIdx++];
    usedNames.add(nextName.toLowerCase());
    renames.push({
      playerId: seatPlayer.id,
      oldName: seatPlayer.name,
      newName: nextName,
    });
  }
  return renames;
}

export interface MatchedAssistantHook {
  playerAId: string;
  playerBId: string;
  scoreRatioA: number;
  scoreRatioB: number;
  ratioLabel: string;
  singleRound: boolean;
  usePersonalFactor: boolean;
}

/** Maps active desktop assistant side hooks / single-round packages onto matched web room player IDs. */
export function matchAssistantHooksToRoomPlayers(
  setup: AssistantSetupPayload,
  roomPlayers: Player[],
  savedBindings?: Record<string, string>
): MatchedAssistantHook[] {
  const activeHooks = (setup.hooks || []).filter((h) => h.active);
  if (activeHooks.length === 0 || roomPlayers.length < 2) return [];

  const counted = setup.players.filter((p) => !p.excluded);
  const rows: ParsedScoreboardRow[] = counted.map((p, idx) => ({
    id: `hk_setup_${idx + 1}`,
    rawName: setupPlayerSourceName(p),
    displayName: p.name,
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
  const idByName = new Map<string, string>();
  mapped.forEach((m, idx) => {
    if (m.targetPlayerId && m.matchScore >= 0.6) {
      const p = counted[idx];
      idByName.set(p.name.trim().toLowerCase(), m.targetPlayerId);
      if (p.gameName) idByName.set(p.gameName.trim().toLowerCase(), m.targetPlayerId);
    }
  });
  for (const rp of roomPlayers) {
    const k = rp.name.trim().toLowerCase();
    if (k && !idByName.has(k)) idByName.set(k, rp.id);
  }

  const out: MatchedAssistantHook[] = [];
  for (const h of activeHooks) {
    const aId = idByName.get(h.playerA.trim().toLowerCase());
    const bId = idByName.get(h.playerB.trim().toLowerCase());
    if (!aId || !bId || aId === bId) continue;
    const srA = Math.round(((Number(h.ratioA) || 100) / 100) * 100) / 100;
    const srB = Math.round(((Number(h.ratioB) || 100) / 100) * 100) / 100;
    out.push({
      playerAId: aId,
      playerBId: bId,
      scoreRatioA: srA > 0 ? srA : 1,
      scoreRatioB: srB > 0 ? srB : 1,
      ratioLabel: h.ratioLabel || `${srA} : ${srB}`,
      singleRound: Boolean(h.singleRound),
      usePersonalFactor: Boolean(h.usePersonalFactor),
    });
  }
  return out;
}

export interface ReconciledAssistantHooksPlan {
  nextAdhocHooks: AdHocHook[];
  persistentToAdd: PersistentHook[];
  persistentToUpdate: Array<{
    hookId: string;
    patch: Pick<PersistentHook, 'scoreRatioA' | 'scoreRatioB' | 'ignoreHandicap'>;
  }>;
  syncedPersistCount: number;
  syncedSingleRoundCount: number;
}

function canonicalHookPairKey(a: string, b: string): string {
  return a < b ? `${a}\0${b}` : `${b}\0${a}`;
}

function isAssistantSyncedAdhocHook(ah: AdHocHook): boolean {
  return (
    ah.source === 'assistant' ||
    (ah.resolution === 'metric' && ah.label.startsWith('单局单挑 ('))
  );
}

/**
 * Reconciles active desktop assistant hooks against existing Web room persistentHooks and
 * draft adhocHooks:
 * - Matches unordered pairs (A, B) and (B, A) cleanly so swapping A/B on desktop never creates duplicates.
 * - Updates previously assistant-synced hooks in place when ratio or usePersonalFactor changes.
 * - Never overwrites user-customized Web hooks (persistent hooks whose note !== '同步自桌面助手'
 *   or manually created ad-hoc hooks).
 */
export function reconcileAssistantHooksWithWebState(
  matchedHooks: MatchedAssistantHook[],
  existingPersistentHooks: PersistentHook[],
  existingAdhocHooks: AdHocHook[],
  options: {
    baseStakeCents: number;
    generateId: (prefix: string) => string;
    nowIso?: string;
    allowPersistentCreate?: boolean;
    allowPersistentUpdate?: boolean;
  }
): ReconciledAssistantHooksPlan {
  const nowIso = options.nowIso ?? new Date().toISOString();
  const allowPersistAdd = options.allowPersistentCreate !== false;
  const allowPersistUpd = options.allowPersistentUpdate !== false;
  const nextAdhocHooks = [...existingAdhocHooks];
  const persistentToAdd: PersistentHook[] = [];
  const persistentToUpdate: ReconciledAssistantHooksPlan['persistentToUpdate'] = [];
  let syncedPersistCount = 0;
  let syncedSingleRoundCount = 0;

  const activePersistByPair = new Map<string, PersistentHook>();
  for (const h of existingPersistentHooks) {
    if (!h.active) continue;
    const pk = canonicalHookPairKey(h.playerAId, h.playerBId);
    if (!activePersistByPair.has(pk)) {
      activePersistByPair.set(pk, h);
    }
  }

  for (const mh of matchedHooks) {
    const wantIgnoreHandicap = !mh.usePersonalFactor;
    const pk = canonicalHookPairKey(mh.playerAId, mh.playerBId);

    if (mh.singleRound) {
      // Find any 1v1 ad-hoc hook matching this unordered pair (A vs B or B vs A)
      const existingIdx = nextAdhocHooks.findIndex(
        (ah) =>
          ah.opponentIds.length === 1 &&
          canonicalHookPairKey(ah.challengerId, ah.opponentIds[0]) === pk
      );
      if (existingIdx < 0) {
        nextAdhocHooks.push({
          id: options.generateId('adhoc'),
          label: `单局单挑 (${mh.ratioLabel})`,
          challengerId: mh.playerAId,
          opponentIds: [mh.playerBId],
          stakePerOpponentCents: options.baseStakeCents,
          resolution: 'metric',
          scoreRatioA: mh.scoreRatioA,
          scoreRatioB: mh.scoreRatioB,
          ignoreHandicap: wantIgnoreHandicap,
          source: 'assistant',
        });
        syncedSingleRoundCount += 1;
      } else {
        const cur = nextAdhocHooks[existingIdx];
        if (isAssistantSyncedAdhocHook(cur)) {
          const sameOrder =
            cur.challengerId === mh.playerAId && cur.opponentIds[0] === mh.playerBId;
          const nextLabel = `单局单挑 (${mh.ratioLabel})`;
          if (
            !sameOrder ||
            cur.label !== nextLabel ||
            (cur.scoreRatioA ?? 1) !== mh.scoreRatioA ||
            (cur.scoreRatioB ?? 1) !== mh.scoreRatioB ||
            Boolean(cur.ignoreHandicap) !== wantIgnoreHandicap ||
            cur.source !== 'assistant'
          ) {
            nextAdhocHooks[existingIdx] = {
              ...cur,
              label: nextLabel,
              challengerId: mh.playerAId,
              opponentIds: [mh.playerBId],
              scoreRatioA: mh.scoreRatioA,
              scoreRatioB: mh.scoreRatioB,
              ignoreHandicap: wantIgnoreHandicap,
              source: 'assistant',
            };
            syncedSingleRoundCount += 1;
          }
        }
      }
    } else if (allowPersistAdd) {
      const existing = activePersistByPair.get(pk);
      if (!existing) {
        const created: PersistentHook = {
          id: options.generateId('hook'),
          playerAId: mh.playerAId,
          playerBId: mh.playerBId,
          stakeCents: options.baseStakeCents,
          metric: 'inherit',
          active: true,
          createdAt: nowIso,
          note: '同步自桌面助手',
          scoreRatioA: mh.scoreRatioA,
          scoreRatioB: mh.scoreRatioB,
          payoutRatioA: 1,
          payoutRatioB: 1,
          ignoreHandicap: wantIgnoreHandicap,
        };
        activePersistByPair.set(pk, created);
        persistentToAdd.push(created);
        syncedPersistCount += 1;
      } else if (allowPersistUpd && existing.note === '同步自桌面助手') {
        const sameOrder =
          existing.playerAId === mh.playerAId && existing.playerBId === mh.playerBId;
        const nextRatioA = sameOrder ? mh.scoreRatioA : mh.scoreRatioB;
        const nextRatioB = sameOrder ? mh.scoreRatioB : mh.scoreRatioA;
        if (
          (existing.scoreRatioA ?? 1) !== nextRatioA ||
          (existing.scoreRatioB ?? 1) !== nextRatioB ||
          Boolean(existing.ignoreHandicap) !== wantIgnoreHandicap
        ) {
          persistentToUpdate.push({
            hookId: existing.id,
            patch: {
              scoreRatioA: nextRatioA,
              scoreRatioB: nextRatioB,
              ignoreHandicap: wantIgnoreHandicap,
            },
          });
          activePersistByPair.set(pk, {
            ...existing,
            scoreRatioA: nextRatioA,
            scoreRatioB: nextRatioB,
            ignoreHandicap: wantIgnoreHandicap,
          });
          syncedPersistCount += 1;
        }
      }
    }
  }

  return {
    nextAdhocHooks,
    persistentToAdd,
    persistentToUpdate,
    syncedPersistCount,
    syncedSingleRoundCount,
  };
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
    sp: setup.soloPayout || '',
    rl: setup.ruleLabel || '',
    l: setup.groupsLocked,
    fo: Boolean(setup.floorOrdered),
    p: setup.players.map((p) => [p.name, p.group || '', p.floor || 0, p.factorPct, p.excluded]),
    h: (setup.hooks || []).map((h) => [
      h.playerA,
      h.playerB,
      h.ratioA,
      h.ratioB,
      h.ratioLabel || '',
      Boolean(h.usePersonalFactor),
      Boolean(h.singleRound),
      Boolean(h.active),
    ]),
  });
}
