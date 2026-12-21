import {
  BANNED_HEXTECH_AUGMENTS,
  BonusFineItem,
  MatchOutcome,
  Player,
  RoundPlayerStats,
  Team10pSide,
} from '../engine/types';
import { MatchIngestPayload } from '../sync/types';
import {
  AutoEntryApplyResult,
  DetectedAugmentViolation,
  MappedPlayerImportRow,
  OcrColumnOrder,
  ParsedScoreboardResult,
  ParsedScoreboardRow,
} from './types';

function normalizeOcrPunctuation(text: string): string {
  return text
    .replace(/，/g, ',')
    .replace(/／/g, '/')
    .replace(/：/g, ':')
    .replace(/\u3000/g, ' ');
}

function fixNumericOcrTypos(token: string): string {
  return token
    .replace(/[OoQq]/g, '0')
    .replace(/[Il|]/g, '1')
    .replace(/[Ss]/g, '5')
    .replace(/[Bb]/g, '8');
}

/**
 * Parses a numeric stat string supporting commas, spaces, k/K, w/W/万, optional trailing g/G.
 * Examples: "54,820" -> 54820, "54.8k" -> 54800, "5.48万" -> 54800, "15 800" -> 15800, "54 82O" -> 54820
 */
export function parseStatNumber(raw: string): number | null {
  const trimmed = normalizeOcrPunctuation(raw).trim().replace(/[gG]$/, '').trim();
  if (!trimmed) return null;

  // Match suffix k / w / 万
  const suffixMatch = trimmed.match(/^([0-9OoIl|,.]+)\s*([kKwW万])$/);
  if (suffixMatch) {
    const cleaned = fixNumericOcrTypos(suffixMatch[1]).replace(/,/g, '');
    const num = Number(cleaned);
    if (!Number.isFinite(num) || num < 0) return null;
    const unit = suffixMatch[2].toLowerCase();
    const mult = unit === 'k' ? 1000 : 10000;
    return Math.round(num * mult);
  }

  // Fix OCR letter typos before checking spaced/comma thousand groups (e.g. "54 82O" -> "54 820")
  const typoFixed = fixNumericOcrTypos(trimmed);

  // Plain integer with optional commas or thousands spaces (e.g. 54,820 or 54 820)
  const spaced = typoFixed.match(/^(\d{1,3}(?:[\s,]\d{3})+)$/);
  if (spaced) {
    const digits = spaced[1].replace(/[\s,]/g, '');
    const num = Number(digits);
    return Number.isFinite(num) ? num : null;
  }

  const compact = typoFixed.replace(/,/g, '');
  if (/^\d+(?:\.\d+)?$/.test(compact)) {
    const num = Number(compact);
    return Number.isFinite(num) ? Math.round(num) : null;
  }
  return null;
}

function extractLabeledValue(line: string, patterns: string[]): number | null {
  for (const pat of patterns) {
    const re = new RegExp(
      `(?:${pat})[\\s:=]*([0-9OoIl|]{1,3}(?:[,\\s][0-9OoIl|]{3})+|[0-9OoIl|]+(?:\\.[0-9OoIl|]+)?\\s*[kKwW万gG]?)`,
      'i'
    );
    const m = line.match(re);
    if (m) {
      const val = parseStatNumber(m[1]);
      if (val !== null) return val;
    }
  }
  return null;
}

function cleanExtractedName(prefix: string): string {
  let cleaned = prefix
    // Remove leading seat / level badge like "18 " or "[18]"
    .replace(/^\s*[[(（]?\d{1,2}[\])）]?\s+/, '')
    // Remove stray UI bullets/separators
    .replace(/[|•·▪▫◆◇★☆]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();

  // Strip trailing standalone tiny numbers (level or badge)
  cleaned = cleaned.replace(/\s+\d{1,2}$/, '').trim();
  return cleaned;
}

/**
 * Parses raw OCR text (or copied WeGame/scoreboard text) into structured LoL ARAM player rows.
 */
export function parseScoreboardOcrText(
  rawText: string,
  columnOrder: OcrColumnOrder = 'auto_smart'
): ParsedScoreboardResult {
  const warnings: string[] = [];
  if (!rawText || !rawText.trim()) {
    return {
      matchOutcome: null,
      rows: [],
      detectedBannedAugments: [],
      warnings: ['未提供可解析的识别文本。'],
    };
  }

  const normalizedText = normalizeOcrPunctuation(rawText)
    .replace(/\r\n/g, '\n')
    .replace(/\t/g, '  ');
  const lines = normalizedText
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0);

  // Detect match outcome from header / banner lines
  let matchOutcome: MatchOutcome | null = null;
  for (const line of lines.slice(0, 6)) {
    if (/(?:^|\s)(胜利|VICTORY)(?:\s|$|[!！])/i.test(line)) {
      matchOutcome = 'win';
      break;
    }
    if (/(?:^|\s)(失败|DEFEAT)(?:\s|$|[!！])/i.test(line)) {
      matchOutcome = 'loss';
      break;
    }
  }

  interface PendingRow {
    rawName: string;
    kills: number;
    deaths: number;
    assists: number;
    labeledDamage: number | null;
    labeledTaken: number | null;
    labeledGold: number | null;
    labeledHealing: number | null;
    bigNumbers: number[];
    pentakills: number;
    augments: number[];
    hasKda: boolean;
    rawLine: string;
  }

  const pendingRows: PendingRow[] = [];
  const detectedBannedAugments: DetectedAugmentViolation[] = [];

  for (const line of lines) {
    // Check for banned augment mentions on this line first
    const lineBannedAugments = BANNED_HEXTECH_AUGMENTS.filter(
      (aug) =>
        line.includes(aug.cnName) ||
        line.toLowerCase().includes(aug.apiName.toLowerCase())
    );

    // Skip pure date/timestamp lines like "24/04/01", "2026-04-01 18:42"
    if (
      /^(?:20\d{2}|\d{2})[-/.]\d{1,2}[-/.]\d{1,2}(?:\s+\d{1,2}:\d{2}(?::\d{2})?)?$/.test(
        line
      )
    ) {
      continue;
    }

    // 1) Try to find K/D/A pattern: e.g. "14 / 7 / 18" or "14/7/18" or "14-7-18"
    const kdaMatch = line.match(
      /(?:^|\s)([0-9OoIl|]{1,2})\s*[/\\-]\s*([0-9OoIl|]{1,2})\s*[/\\-]\s*([0-9OoIl|]{1,2})(?=\s|$|[,;])/
    );

    // Negative lookbehind prevents "承受伤害: 46,500" from hijacking "伤害"
    const labeledDamage = extractLabeledValue(line, [
      '输出伤害',
      '英雄伤害',
      '对英雄伤害',
      '(?<!承受|承)伤害',
      '\\bDMG\\b',
      '(?<!Taken\\s)\\bDamage\\b',
    ]);
    const labeledTaken = extractLabeledValue(line, ['承受伤害', '承伤', '\\bTaken\\b']);
    const labeledGold = extractLabeledValue(line, ['经济', '金币', '\\bGold\\b']);
    const labeledHealing = extractLabeledValue(line, ['治疗量', '治疗', '\\bHeal\\b']);
    const hasLabeledStats =
      labeledDamage !== null ||
      labeledTaken !== null ||
      labeledGold !== null ||
      labeledHealing !== null;

    // Extract candidate big numbers from the portion AFTER KDA (or entire line if no KDA)
    const afterKda = kdaMatch
      ? line.slice((kdaMatch.index ?? 0) + kdaMatch[0].length)
      : line;

    // Match big numbers: comma-grouped (even with leading OCR 'l'/'I' like l5,8OO), space-grouped (54 82O), suffixed (54.8k / 5.48万), or 4-6 digit plain ints
    const numTokenRegex =
      /(?<![0-9A-Za-z])(?:[0-9Il][0-9OoIl]{0,2}(?:,[0-9OoIl]{3})+[gG]?|\d{1,3}\s[0-9OoIl]{3}(?:\s[0-9OoIl]{3})*[gG]?|\d+(?:\.\d+)?\s*[kKwW万]|\d[0-9OoIl]{3,5}[gG]?)(?![0-9A-Za-z])/g;
    const rawTokens = afterKda.match(numTokenRegex) || [];
    const bigNumbers = rawTokens
      .map((t) => parseStatNumber(t))
      .filter((n): n is number => n !== null && n >= 500 && n <= 500_000);

    // Skip noise/header lines that have neither KDA nor labeled stats nor big stat numbers
    if (!kdaMatch && !hasLabeledStats && bigNumbers.length === 0) {
      if (lineBannedAugments.length > 0) {
        const standaloneName = cleanExtractedName(line.split(/[\s:]/)[0] || '');
        for (const aug of lineBannedAugments) {
          detectedBannedAugments.push({
            rawName: standaloneName,
            augmentId: aug.id,
            cnName: aug.cnName,
          });
        }
      }
      continue;
    }

    // Also skip pure header / summary lines like "总伤害 180,000" or "2026-04-01"
    if (
      !kdaMatch &&
      /^(?:总计|合计|团队|蓝方|红方|我方|敌方|时间|对局|极地大乱斗|海克斯|20\d{2}[-/.])/.test(
        line
      )
    ) {
      continue;
    }

    // Extract player name before KDA (or before first big number / keyword)
    let rawPrefix: string;
    if (kdaMatch && kdaMatch.index !== undefined) {
      rawPrefix = line.slice(0, kdaMatch.index);
    } else {
      const firstStatPos = line.search(
        /(?:输出伤害|英雄伤害|对英雄伤害|承受伤害|伤害|承伤|经济|金币|治疗|DMG|Gold|[0-9Il][0-9OoIl]{0,2},[0-9OoIl]{3}|\d{4,6}|\d+(?:\.\d+)?[kKwW万])/i
      );
      rawPrefix = firstStatPos > 0 ? line.slice(0, firstStatPos) : line;
    }

    const rawName = cleanExtractedName(rawPrefix) || `识别行 #${pendingRows.length + 1}`;
    const rowAugments = lineBannedAugments.map((aug) => aug.id);
    for (const aug of lineBannedAugments) {
      detectedBannedAugments.push({
        rawName,
        augmentId: aug.id,
        cnName: aug.cnName,
      });
    }

    const kills = kdaMatch ? Number(fixNumericOcrTypos(kdaMatch[1])) || 0 : 0;
    const deaths = kdaMatch ? Number(fixNumericOcrTypos(kdaMatch[2])) || 0 : 0;
    const assists = kdaMatch ? Number(fixNumericOcrTypos(kdaMatch[3])) || 0 : 0;
    const pentakills = /(?:五杀|5杀|PENTA)/i.test(line) ? 1 : 0;

    pendingRows.push({
      rawName,
      kills,
      deaths,
      assists,
      labeledDamage,
      labeledTaken,
      labeledGold,
      labeledHealing,
      bigNumbers,
      pentakills,
      augments: rowAugments,
      hasKda: Boolean(kdaMatch),
      rawLine: line,
    });
  }

  // Pass 2: For `auto_smart`, infer a consistent table-wide column order across all unlabeled 3-number rows
  // so a low-damage tank/support (whose gold > damage) stays aligned with teammates on the same scoreboard.
  let inferred3ColOrder: 'gold_damage_taken' | 'damage_taken_gold' | null = null;
  let inferred2ColOrder: 'gold_damage' | 'damage_taken' | null = null;
  if (columnOrder === 'auto_smart') {
    let votesGoldFirst3 = 0;
    let votesGoldLast3 = 0;
    let votesGoldFirst2 = 0;
    let votesDamageTaken2 = 0;
    for (const pr of pendingRows) {
      const hasLabeled =
        pr.labeledDamage !== null ||
        pr.labeledTaken !== null ||
        pr.labeledGold !== null ||
        pr.labeledHealing !== null;
      if (hasLabeled) continue;
      if (pr.bigNumbers.length >= 3) {
        const [a, b, c] = pr.bigNumbers;
        if (a >= 6000 && a <= 26000 && b > a && (c >= a || b > a * 1.3)) {
          votesGoldFirst3 += 1;
        } else if (c >= 6000 && c <= 26000 && a > c && b >= c * 0.7) {
          votesGoldLast3 += 1;
        }
      } else if (pr.bigNumbers.length === 2) {
        const [a, b] = pr.bigNumbers;
        if (a >= 7000 && a <= 25000 && b > a * 1.15) {
          votesGoldFirst2 += 1;
        } else {
          votesDamageTaken2 += 1;
        }
      }
    }
    if (votesGoldFirst3 > votesGoldLast3 && votesGoldFirst3 > 0) {
      inferred3ColOrder = 'gold_damage_taken';
    } else if (votesGoldLast3 > votesGoldFirst3 && votesGoldLast3 > 0) {
      inferred3ColOrder = 'damage_taken_gold';
    }
    if (votesGoldFirst2 > votesDamageTaken2 && votesGoldFirst2 > 0) {
      inferred2ColOrder = 'gold_damage';
    } else if (votesDamageTaken2 > votesGoldFirst2 && votesDamageTaken2 > 0) {
      inferred2ColOrder = 'damage_taken';
    }
  }

  const rows: ParsedScoreboardRow[] = pendingRows.map((pr, idx) => {
    const hasLabeled =
      pr.labeledDamage !== null ||
      pr.labeledTaken !== null ||
      pr.labeledGold !== null ||
      pr.labeledHealing !== null;

    let damage = pr.labeledDamage ?? 0;
    let damageTaken = pr.labeledTaken ?? 0;
    let gold = pr.labeledGold ?? 0;
    const healing = pr.labeledHealing ?? 0;

    if (!hasLabeled && pr.bigNumbers.length > 0) {
      if (columnOrder === 'damage_only' || pr.bigNumbers.length === 1) {
        damage = pr.bigNumbers[0];
      } else if (columnOrder === 'gold_damage_taken') {
        gold = pr.bigNumbers[0] ?? 0;
        damage = pr.bigNumbers[1] ?? 0;
        damageTaken = pr.bigNumbers[2] ?? 0;
      } else if (columnOrder === 'damage_taken_gold') {
        damage = pr.bigNumbers[0] ?? 0;
        damageTaken = pr.bigNumbers[1] ?? 0;
        gold = pr.bigNumbers[2] ?? 0;
      } else if (pr.bigNumbers.length === 2) {
        const [a, b] = pr.bigNumbers;
        if (
          inferred2ColOrder === 'gold_damage' ||
          (inferred2ColOrder === null && a >= 7000 && a <= 25000 && b > a * 1.15)
        ) {
          gold = a;
          damage = b;
        } else {
          damage = a;
          damageTaken = b;
        }
      } else {
        const [a, b, c] = pr.bigNumbers;
        if (inferred3ColOrder === 'gold_damage_taken') {
          gold = a;
          damage = b;
          damageTaken = c;
        } else if (inferred3ColOrder === 'damage_taken_gold') {
          damage = a;
          damageTaken = b;
          gold = c;
        } else if (a >= 6000 && a <= 26000 && b > a && (c >= a || b > a * 1.3)) {
          gold = a;
          damage = b;
          damageTaken = c;
        } else {
          damage = a;
          damageTaken = b;
          gold = c;
        }
      }
    }

    const confidence: ParsedScoreboardRow['confidence'] =
      pr.hasKda && damage > 0
        ? 'high'
        : damage > 0 || pr.hasKda
        ? 'medium'
        : 'low';

    return {
      id: `ocr_row_${idx + 1}`,
      rawName: pr.rawName,
      kills: pr.kills,
      deaths: pr.deaths,
      assists: pr.assists,
      damage,
      damageTaken,
      gold,
      healing,
      pentakills: pr.pentakills,
      augments: pr.augments.length > 0 ? pr.augments : undefined,
      confidence,
      rawLine: pr.rawLine,
    };
  });

  if (rows.length === 0) {
    warnings.push(
      '未能从识别文本中提取出有效战绩行。请确认截图包含 K/D/A 或伤害数字，或手动调整识别文本后重新解析。'
    );
  } else if (rows.length > 10) {
    warnings.push(
      `识别出 ${rows.length} 行数据（超过 10 人），建议在下方检查映射并忽略多余行。`
    );
  }

  return {
    matchOutcome,
    rows,
    detectedBannedAugments,
    warnings,
  };
}

const SAVED_SUMMONER_BINDINGS_KEY = 'hex_aram_summoner_bindings_v1';

function normalizeNameForMatch(name: string): string {
  return name
    .toLowerCase()
    // Strip Riot tag "#1234"
    .replace(/#[\w\u4e00-\u9fa5]+$/, '')
    // Strip seat prefixes like "1楼·", "1F ", "观战·"
    .replace(/^(?:\d+[楼fF]|观战)[·.\s:-]*/i, '')
    // Keep letters, digits, CJK chars only
    .replace(/[^\da-z\u4e00-\u9fa5]/g, '');
}

export function normalizeSummonerBindingKey(name: string): string {
  return normalizeNameForMatch(name);
}

export function loadSavedSummonerBindings(): Record<string, string> {
  if (typeof window === 'undefined') return {};
  try {
    const raw = window.localStorage.getItem(SAVED_SUMMONER_BINDINGS_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object') return {};
    const clean: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === 'string' && v.trim()) {
        clean[k] = v.trim();
      }
    }
    return clean;
  } catch {
    return {};
  }
}

export function saveSummonerBindings(mappings: MappedPlayerImportRow[]): void {
  if (typeof window === 'undefined') return;
  try {
    const current = loadSavedSummonerBindings();
    for (const row of mappings) {
      const key = normalizeSummonerBindingKey(row.sourceName);
      if (key && row.targetPlayerId) {
        current[key] = row.targetPlayerId;
      }
    }
    // Cap at 120 recent bindings to avoid unbounded localStorage growth
    const entries = Object.entries(current);
    const trimmed =
      entries.length > 120
        ? Object.fromEntries(entries.slice(entries.length - 120))
        : current;
    window.localStorage.setItem(
      SAVED_SUMMONER_BINDINGS_KEY,
      JSON.stringify(trimmed)
    );
  } catch {
    // ignore storage errors
  }
}

function bigrams(s: string): string[] {
  if (s.length <= 1) return s ? [s] : [];
  const res: string[] = [];
  for (let i = 0; i < s.length - 1; i++) {
    res.push(s.slice(i, i + 2));
  }
  return res;
}

export function computeNameSimilarity(a: string, b: string): number {
  const na = normalizeNameForMatch(a);
  const nb = normalizeNameForMatch(b);
  if (!na || !nb) return 0;
  if (na === nb) return 1.0;
  if (na.includes(nb) || nb.includes(na)) {
    const ratio = Math.min(na.length, nb.length) / Math.max(na.length, nb.length);
    return Math.max(0.72, ratio);
  }
  const ba = bigrams(na);
  const bb = bigrams(nb);
  if (ba.length === 0 || bb.length === 0) return 0;
  const counts = new Map<string, number>();
  for (const g of ba) counts.set(g, (counts.get(g) ?? 0) + 1);
  let overlap = 0;
  for (const g of bb) {
    const c = counts.get(g) ?? 0;
    if (c > 0) {
      overlap += 1;
      counts.set(g, c - 1);
    }
  }
  return (2 * overlap) / (ba.length + bb.length);
}

/**
 * Maps extracted scoreboard / LCU rows onto room players using:
 *   0. Persistent saved summonerName -> playerId bindings (from previous confirmed games)
 *   1. Greedy fuzzy name matching
 *   2. Captured ChampSelect floor (1F-5F) -> seat alignment
 *   3. Remaining active on-table seat order fallback
 */
export function matchRowsToRoomPlayers(
  rows: ParsedScoreboardRow[],
  roomPlayers: Player[],
  savedBindings?: Record<string, string>
): MappedPlayerImportRow[] {
  const onTable = roomPlayers
    .filter((p) => p.role === 'player' && p.active)
    .sort((a, b) => a.seat - b.seat);
  const fallbackPool =
    onTable.length > 0
      ? onTable
      : roomPlayers.slice().sort((a, b) => a.seat - b.seat);

  const validPoolIds = new Set(fallbackPool.map((p) => p.id));
  const assignments = new Map<number, { playerId: string; score: number }>();
  const usedPlayerIds = new Set<string>();

  // Phase 0: Persistent remembered summonerName -> playerId bindings
  if (savedBindings) {
    rows.forEach((row, rowIdx) => {
      if (row.excluded) return; // host marked this player as 路人 in the desktop assistant
      const key = normalizeSummonerBindingKey(row.rawName);
      const targetId = key ? savedBindings[key] : undefined;
      if (targetId && validPoolIds.has(targetId) && !usedPlayerIds.has(targetId)) {
        assignments.set(rowIdx, { playerId: targetId, score: 1 });
        usedPlayerIds.add(targetId);
      }
    });
  }

  // Phase 1: Score all (row, player) pairs and greedily match high-confidence name matches first
  const candidates: Array<{ rowIdx: number; playerId: string; score: number }> = [];
  rows.forEach((row, rowIdx) => {
    if (assignments.has(rowIdx) || row.excluded) return;
    for (const pl of fallbackPool) {
      if (usedPlayerIds.has(pl.id)) continue;
      // Match on the game name and on the nickname the host gave in the desktop assistant
      const score = Math.max(
        computeNameSimilarity(row.rawName, pl.name),
        row.displayName ? computeNameSimilarity(row.displayName, pl.name) : 0
      );
      if (score >= 0.45) {
        candidates.push({ rowIdx, playerId: pl.id, score });
      }
    }
  });
  candidates.sort((a, b) => b.score - a.score);

  for (const cand of candidates) {
    if (assignments.has(cand.rowIdx) || usedPlayerIds.has(cand.playerId)) {
      continue;
    }
    assignments.set(cand.rowIdx, { playerId: cand.playerId, score: cand.score });
    usedPlayerIds.add(cand.playerId);
  }

  // Phase 2: Match remaining rows by captured ChampSelect floor (1F-5F -> matching seat)
  rows.forEach((row, rowIdx) => {
    if (assignments.has(rowIdx) || !row.floor || row.excluded) return;
    const seatMatch = fallbackPool.find(
      (p) => p.seat === row.floor && !usedPlayerIds.has(p.id)
    );
    if (seatMatch) {
      assignments.set(rowIdx, { playerId: seatMatch.id, score: 0 });
      usedPlayerIds.add(seatMatch.id);
    }
  });

  // Phase 3: Assign remaining unmatched rows sequentially to remaining available seats
  const remainingPlayers = fallbackPool.filter((p) => !usedPlayerIds.has(p.id));
  let remIdx = 0;
  rows.forEach((row, rowIdx) => {
    if (!assignments.has(rowIdx) && !row.excluded && remIdx < remainingPlayers.length) {
      assignments.set(rowIdx, {
        playerId: remainingPlayers[remIdx].id,
        score: 0,
      });
      remIdx += 1;
    }
  });

  return rows.map((row, idx) => {
    const match = assignments.get(idx);
    return {
      rowId: row.id,
      sourceName: row.rawName,
      championName: row.championName,
      floor: row.floor,
      targetPlayerId: match?.playerId ?? '',
      matchScore: match?.score ?? 0,
      kills: row.kills,
      deaths: row.deaths,
      assists: row.assists,
      damage: row.damage,
      damageTaken: row.damageTaken,
      gold: row.gold,
      healing: row.healing,
      pentakills: row.pentakills,
      team10p: row.team10p,
      augments: row.augments,
      displayName: row.displayName,
      assistantGroup: row.assistantGroup,
      assistantGroupMultiplier: row.assistantGroupMultiplier,
      assistantFactorPct: row.assistantFactorPct,
      excluded: row.excluded,
    };
  });
}

/**
 * Converts a normalized MatchIngestPayload (from LCU companion script or server) into ParsedScoreboardResult.
 */
export function ingestPayloadToParsedScoreboard(
  ingest: Pick<
    MatchIngestPayload,
    'matchOutcome' | 'players' | 'bannedAugmentsDetected'
  >
): ParsedScoreboardResult {
  const rows: ParsedScoreboardRow[] = ingest.players.map((p, idx) => ({
    id: `lcu_row_${idx + 1}`,
    rawName: p.summonerName || `玩家${idx + 1}`,
    championName: p.championName,
    floor:
      typeof p.floor === 'number' && Number.isInteger(p.floor) && p.floor >= 1 && p.floor <= 10
        ? p.floor
        : undefined,
    team10p: p.team10p,
    kills: p.kills,
    deaths: p.deaths,
    assists: p.assists,
    damage: p.damage,
    damageTaken: p.damageTaken,
    gold: p.gold,
    healing: p.healing,
    pentakills: p.pentakills,
    augments: p.augments,
    displayName: p.displayName || undefined,
    assistantGroup: p.group || undefined,
    assistantGroupMultiplier:
      typeof p.groupMultiplier === 'number' && Number.isFinite(p.groupMultiplier) && p.groupMultiplier > 0
        ? Math.round(p.groupMultiplier)
        : undefined,
    assistantFactorPct:
      typeof p.factorPct === 'number' && Number.isFinite(p.factorPct) && p.factorPct > 0
        ? p.factorPct
        : undefined,
    excluded: p.excluded === true ? true : undefined,
    confidence: 'high',
    rawLine: `${p.summonerName} ${p.kills}/${p.deaths}/${p.assists} DMG:${p.damage}`,
  }));

  const detectedBannedAugments: DetectedAugmentViolation[] = (
    ingest.bannedAugmentsDetected || []
  ).map((b) => ({
    rawName: b.summonerName,
    augmentId: b.augmentId,
    cnName:
      b.cnName ||
      BANNED_HEXTECH_AUGMENTS.find((a) => a.id === b.augmentId)?.cnName ||
      String(b.augmentId),
  }));

  return {
    matchOutcome: ingest.matchOutcome,
    rows,
    detectedBannedAugments,
    warnings: [],
  };
}

/**
 * Parses offline JSON exported by `lcu_bridge.py --dump-json` or raw LCU EOG/match JSON.
 */
export function parseLcuJsonText(
  rawJson: string
): { ok: true; parsed: ParsedScoreboardResult } | { ok: false; error: string } {
  try {
    const obj = JSON.parse(rawJson) as Record<string, unknown>;
    if (!obj || typeof obj !== 'object') {
      return { ok: false, error: 'JSON 根节点必须是对象。' };
    }

    // Format A: Companion normalized ingest JSON ({ players: [...] })
    if (Array.isArray(obj.players)) {
      const players = obj.players
        .filter((p): p is Record<string, unknown> => Boolean(p && typeof p === 'object'))
        .map((p, idx) => ({
          summonerName: String(
            p.summonerName ?? p.riotIdGameName ?? p.name ?? `玩家${idx + 1}`
          ),
          championName:
            typeof p.championName === 'string' ? p.championName : undefined,
          floor:
            Number.isInteger(Number(p.floor)) && Number(p.floor) >= 1 && Number(p.floor) <= 10
              ? Number(p.floor)
              : undefined,
          team10p:
            p.team10p === 'blue' || p.team10p === 'red'
              ? (p.team10p as Team10pSide)
              : p.teamId === 100
              ? ('blue' as const)
              : p.teamId === 200
              ? ('red' as const)
              : undefined,
          damage: Math.max(0, Math.round(Number(p.damage ?? p.totalDamageDealtToChampions) || 0)),
          damageTaken: Math.max(0, Math.round(Number(p.damageTaken ?? p.totalDamageTaken) || 0)),
          gold: Math.max(0, Math.round(Number(p.gold ?? p.goldEarned) || 0)),
          kills: Math.max(0, Math.round(Number(p.kills) || 0)),
          deaths: Math.max(0, Math.round(Number(p.deaths) || 0)),
          assists: Math.max(0, Math.round(Number(p.assists) || 0)),
          healing: Math.max(0, Math.round(Number(p.healing ?? p.totalHeal) || 0)),
          pentakills: Math.max(0, Math.round(Number(p.pentakills ?? p.pentaKills) || 0)),
          augments: Array.isArray(p.augments)
            ? p.augments.map(Number).filter((n) => Number.isFinite(n) && n > 0)
            : [],
        }));

      if (players.length === 0) {
        return { ok: false, error: 'JSON 中的 players 数组为空。' };
      }

      const matchOutcome: MatchOutcome =
        obj.matchOutcome === 'win' ||
        obj.matchOutcome === 'loss' ||
        obj.matchOutcome === 'custom'
          ? obj.matchOutcome
          : 'win';

      const bannedList: Array<{ summonerName: string; augmentId: number; cnName: string }> =
        Array.isArray(obj.bannedAugmentsDetected)
          ? obj.bannedAugmentsDetected
              .filter((x): x is Record<string, unknown> => Boolean(x && typeof x === 'object'))
              .map((x) => ({
                summonerName: String(x.summonerName || ''),
                augmentId: Number(x.augmentId) || 0,
                cnName: String(x.cnName || ''),
              }))
          : [];

      // Also scan player augments in case bannedAugmentsDetected wasn't precomputed
      const bannedIds = new Map(BANNED_HEXTECH_AUGMENTS.map((a) => [a.id, a]));
      for (const p of players) {
        for (const aid of p.augments) {
          const info = bannedIds.get(aid);
          if (
            info &&
            !bannedList.some(
              (b) => b.summonerName === p.summonerName && b.augmentId === aid
            )
          ) {
            bannedList.push({
              summonerName: p.summonerName,
              augmentId: aid,
              cnName: info.cnName,
            });
          }
        }
      }

      return {
        ok: true,
        parsed: ingestPayloadToParsedScoreboard({
          matchOutcome,
          players,
          bannedAugmentsDetected: bannedList,
        }),
      };
    }

    // Format B: Raw Riot LCU match history JSON ({ participants: [...], participantIdentities?: [...] })
    if (Array.isArray(obj.participants)) {
      const identities = new Map<number, string>();
      if (Array.isArray(obj.participantIdentities)) {
        for (const idObj of obj.participantIdentities) {
          if (!idObj || typeof idObj !== 'object') continue;
          const rec = idObj as Record<string, unknown>;
          const pid = Number(rec.participantId);
          const pl = (rec.player ?? {}) as Record<string, unknown>;
          const nm = String(
            pl.gameName || pl.summonerName || `玩家${pid}`
          ).trim();
          if (Number.isFinite(pid)) identities.set(pid, nm);
        }
      }

      const bannedIds = new Map(BANNED_HEXTECH_AUGMENTS.map((a) => [a.id, a]));
      const bannedList: Array<{ summonerName: string; augmentId: number; cnName: string }> = [];
      let firstWin: boolean | null = null;

      const sortedParticipants = obj.participants
        .filter((p): p is Record<string, unknown> => Boolean(p && typeof p === 'object'))
        .map((p, origIdx) => ({ p, origIdx }))
        .sort((a, b) => {
          const idA = Number(a.p.participantId);
          const idB = Number(b.p.participantId);
          const validA = Number.isFinite(idA) && idA > 0;
          const validB = Number.isFinite(idB) && idB > 0;
          if (validA && validB && idA !== idB) return idA - idB;
          if (validA !== validB) return validA ? -1 : 1;
          return a.origIdx - b.origIdx;
        });

      const players = sortedParticipants.map(({ p }, idx) => {
          const stats = ((p.stats as Record<string, unknown>) ?? p) as Record<string, unknown>;
          const pid = Number(p.participantId ?? idx + 1);
          const summonerName = String(
            p.riotIdGameName ||
              p.summonerName ||
              identities.get(pid) ||
              `玩家${idx + 1}`
          ).trim();
          if (firstWin === null && typeof stats.win === 'boolean') {
            firstWin = stats.win;
          }
          const augments: number[] = [];
          for (let i = 1; i <= 6; i++) {
            const aid = Number(stats[`playerAugment${i}`] ?? p[`playerAugment${i}`] ?? 0);
            if (Number.isFinite(aid) && aid > 0) {
              augments.push(aid);
              const info = bannedIds.get(aid);
              if (info) {
                bannedList.push({
                  summonerName,
                  augmentId: aid,
                  cnName: info.cnName,
                });
              }
            }
          }
          return {
            summonerName,
            team10p:
              p.teamId === 100
                ? ('blue' as const)
                : p.teamId === 200
                ? ('red' as const)
                : undefined,
            damage: Math.max(0, Math.round(Number(stats.totalDamageDealtToChampions) || 0)),
            damageTaken: Math.max(0, Math.round(Number(stats.totalDamageTaken) || 0)),
            gold: Math.max(0, Math.round(Number(stats.goldEarned) || 0)),
            kills: Math.max(0, Math.round(Number(stats.kills) || 0)),
            deaths: Math.max(0, Math.round(Number(stats.deaths) || 0)),
            assists: Math.max(0, Math.round(Number(stats.assists) || 0)),
            healing: Math.max(0, Math.round(Number(stats.totalHeal) || 0)),
            pentakills: Math.max(0, Math.round(Number(stats.pentaKills) || 0)),
            augments,
          };
        });

      return {
        ok: true,
        parsed: ingestPayloadToParsedScoreboard({
          matchOutcome: firstWin === false ? 'loss' : 'win',
          players,
          bannedAugmentsDetected: bannedList,
        }),
      };
    }

    return {
      ok: false,
      error: '未识别的 LCU JSON 结构（期望包含 players 或 participants 数组）。',
    };
  } catch (err) {
    return {
      ok: false,
      error: `LCU JSON 解析失败：${err instanceof Error ? err.message : String(err)}`,
    };
  }
}

/**
 * Applies confirmed player row mappings into a round's `playerStats`,
 * preserving existing player metadata (team212, handicap snapshots, etc.)
 * and optionally generating banned-augment fines when violations are detected.
 */
export function applyMappedRowsToRoundStats(
  existingStats: RoundPlayerStats[],
  mappings: MappedPlayerImportRow[],
  roomPlayers: Player[],
  options?: {
    matchOutcome?: MatchOutcome | null;
    defaultFineCents?: number;
    autoFlagBannedAugments?: boolean;
    applyFloorTo212?: boolean;
    /**
     * The rows come from the desktop assistant with its own groups (A/B/C/OUT or BLUE/RED) and
     * personal factors: use them as-is so the web settles exactly what the host picked.
     * Table seats that did not play this game are moved to 'OUT' (2+2+1 / 2+2 only) or excluded
     * when `excludeUnmappedSeats` is enabled.
     */
    useAssistantGroups?: boolean;
    /**
     * When true and at least 2 players were mapped, drop unmapped zero-stat seats from playerStats
     * so absent table members never settle with damage=0 (including in 2+2 / 212 persistent hooks).
     */
    excludeUnmappedSeats?: boolean;
    /** When true, keep unmapped zero-stat seats in playerStats even when >=2 players were mapped. */
    keepUnmappedSeats?: boolean;
  }
): AutoEntryApplyResult {
  const playersById = new Map(roomPlayers.map((p) => [p.id, p]));
  const bannedById = new Map(BANNED_HEXTECH_AUGMENTS.map((a) => [a.id, a]));
  const statsByPlayerId = new Map(
    existingStats.map((s) => [s.playerId, { ...s }])
  );

  const suggestedFines: BonusFineItem[] = [];
  let importedCount = 0;
  const seenTargets = new Set<string>();
  // If the user explicitly configured a 2+2 + 场外把挂 ('OUT') layout, preserve their custom team212
  // assignments instead of clobbering them back to 1F-5F 2+1+2 floors on LCU import.
  const hasOutsideBenchSetup = existingStats.some((s) => s.team212 === 'OUT');

  for (const row of mappings) {
    if (!row.targetPlayerId || seenTargets.has(row.targetPlayerId)) continue;
    const roomPlayer = playersById.get(row.targetPlayerId);
    if (!roomPlayer) continue;
    seenTargets.add(row.targetPlayerId);

    const floorTeam212 =
      options?.applyFloorTo212 && row.floor && row.floor >= 1 && row.floor <= 5
        ? row.floor <= 2
          ? ('A' as const)
          : row.floor === 3
          ? ('B' as const)
          : ('C' as const)
        : undefined;
    const prev = statsByPlayerId.get(row.targetPlayerId);
    const assistantTeam212 =
      options?.useAssistantGroups &&
      (row.assistantGroup === 'A' ||
        row.assistantGroup === 'B' ||
        row.assistantGroup === 'C' ||
        row.assistantGroup === 'OUT')
        ? row.assistantGroup
        : undefined;
    const assistantTeam10p: Team10pSide | undefined = options?.useAssistantGroups
      ? row.assistantGroup === 'BLUE'
        ? 'blue'
        : row.assistantGroup === 'RED'
        ? 'red'
        : undefined
      : undefined;
    const assistantMultiplier =
      options?.useAssistantGroups && row.assistantFactorPct
        ? Math.round(row.assistantFactorPct) / 100
        : undefined;
    const resolvedTeam212 =
      assistantTeam212 ??
      (hasOutsideBenchSetup
        ? prev?.team212 ?? floorTeam212
        : floorTeam212 ?? prev?.team212);
    const updated: RoundPlayerStats = {
      playerId: row.targetPlayerId,
      damage: Math.max(0, Math.round(row.damage)),
      damageTaken: Math.max(0, Math.round(row.damageTaken)),
      gold: Math.max(0, Math.round(row.gold)),
      kills: Math.max(0, Math.round(row.kills)),
      deaths: Math.max(0, Math.round(row.deaths)),
      assists: Math.max(0, Math.round(row.assists)),
      healing: Math.max(0, Math.round(row.healing)),
      heartsteelStacks: prev?.heartsteelStacks ?? 0,
      customScore: prev?.customScore ?? 0,
      pentakills: Math.max(0, Math.round(row.pentakills)),
      forcedBottom: prev?.forcedBottom ?? false,
      handicapMultiplier:
        assistantMultiplier ?? prev?.handicapMultiplier ?? roomPlayer.handicapMultiplier,
      handicapBonus: assistantMultiplier !== undefined
        ? 0
        : prev?.handicapBonus ?? roomPlayer.handicapBonus,
      team212: resolvedTeam212,
      team10p: assistantTeam10p ?? row.team10p ?? prev?.team10p,
      isPrince: prev?.isPrince ?? false,
      votesReceived: prev?.votesReceived ?? 0,
      isUndercover: prev?.isUndercover ?? false,
    };

    if (options?.autoFlagBannedAugments && Array.isArray(row.augments)) {
      for (const aid of row.augments) {
        const aug = bannedById.get(aid);
        if (aug) {
          suggestedFines.push({
            id: `bf_auto_${Date.now()}_${aid}_${Math.random().toString(36).slice(2, 5)}`,
            category: 'banned_augment',
            label: `自动检出禁炸违约：${aug.cnName}(${aug.id} ${aug.tier})`,
            pattern: 'one_pays_others',
            actorId: row.targetPlayerId,
            targetIds: [],
            amountPerPersonCents: Math.max(0, options.defaultFineCents ?? 0),
            augmentId: aug.id,
          });
        }
      }
    }

    statsByPlayerId.set(row.targetPlayerId, updated);
    importedCount += 1;
  }

  const isZeroPlayerStats = (item: RoundPlayerStats) =>
    !item.damage &&
    !item.damageTaken &&
    !item.gold &&
    !item.kills &&
    !item.deaths &&
    !item.assists &&
    !item.healing &&
    !item.heartsteelStacks &&
    !item.customScore &&
    !item.pentakills;

  const hasAssistant212Groups = Boolean(
    options?.useAssistantGroups &&
      mappings.some(
        (m) =>
          m.targetPlayerId &&
          m.assistantGroup &&
          m.assistantGroup !== 'BLUE' &&
          m.assistantGroup !== 'RED'
      )
  );
  const shouldDropUnmappedZeroSeats =
    seenTargets.size >= 2 &&
    !options?.keepUnmappedSeats &&
    (options?.excludeUnmappedSeats === true || !hasAssistant212Groups);

  // Seats on the table that did not play this game must never stay as damage=0 automatic losers
  // or stray 212 'C' team members.
  for (const [pid, item] of Array.from(statsByPlayerId.entries())) {
    if (seenTargets.has(pid)) continue;
    if (shouldDropUnmappedZeroSeats && isZeroPlayerStats(item)) {
      statsByPlayerId.delete(pid);
      continue;
    }
    if (hasAssistant212Groups || options?.applyFloorTo212) {
      statsByPlayerId.set(pid, { ...item, team212: 'OUT' });
    }
  }

  // Keep existing order, then append any newly brought-in players sorted by seat
  const orderedStats: RoundPlayerStats[] = [];
  const addedIds = new Set<string>();
  for (const s of existingStats) {
    const item = statsByPlayerId.get(s.playerId);
    if (item) {
      orderedStats.push(item);
      addedIds.add(s.playerId);
    }
  }
  for (const [pid, item] of statsByPlayerId.entries()) {
    if (!addedIds.has(pid)) {
      orderedStats.push(item);
    }
  }

  return {
    playerStats: orderedStats,
    matchOutcome: options?.matchOutcome ?? undefined,
    suggestedFines,
    importedCount,
  };
}
