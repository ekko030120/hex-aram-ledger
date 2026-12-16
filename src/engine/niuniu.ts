import {
  LedgerTransfer,
  NiuNiuConfig,
  NiuNiuMultipliers,
  NiuNiuPlayerResult,
  NiuNiuRankKey,
  NiuNiuTieBreaker,
  NiuNiuZeroMode,
} from './types';

export const NIUNIU_RANK_META: Record<
  NiuNiuRankKey,
  { order: number; label: string }
> = {
  no_niu: { order: 0, label: '无凑十' },
  niu_1: { order: 1, label: '凑十·1点' },
  niu_2: { order: 2, label: '凑十·2点' },
  niu_3: { order: 3, label: '凑十·3点' },
  niu_4: { order: 4, label: '凑十·4点' },
  niu_5: { order: 5, label: '凑十·5点' },
  niu_6: { order: 6, label: '凑十·6点' },
  niu_7: { order: 7, label: '凑十·7点' },
  niu_8: { order: 8, label: '凑十·8点' },
  niu_9: { order: 9, label: '凑十·9点' },
  niu_niu: { order: 10, label: '满十' },
  straight_niu: { order: 11, label: '五连顺' },
  full_house_niu: { order: 12, label: '三带二' },
  bomb_niu: { order: 13, label: '四连同' },
  five_small_niu: { order: 14, label: '五小数' },
  five_small_bomb: { order: 15, label: '五小四同(21111满贯)' },
  five_of_a_kind: { order: 16, label: '五连同' },
};

export interface EvaluatedFiveDigitHand {
  digits: string;
  rankKey: NiuNiuRankKey;
  rankLabel: string;
  rankOrder: number;
  multiplier: number;
  isFiveSmallAndFiveKind: boolean;
  tieVector: number[];
  detailNote: string;
}

function digitValue(ch: string, zeroMode: NiuNiuZeroMode): number {
  const n = Number(ch);
  if (n === 0 && zeroMode === 'poker_ten') return 10;
  return n;
}

function buildTieVector(
  digits: string,
  rankKey: NiuNiuRankKey,
  zeroMode: NiuNiuZeroMode
): number[] {
  const vals = [...digits].map((ch) => digitValue(ch, zeroMode));
  const freqMap = new Map<number, number>();
  for (const v of vals) {
    freqMap.set(v, (freqMap.get(v) ?? 0) + 1);
  }
  const entries = [...freqMap.entries()].sort((a, b) => {
    if (b[1] !== a[1]) return b[1] - a[1]; // higher frequency first
    return b[0] - a[0]; // higher value first
  });

  if (
    rankKey === 'bomb_niu' ||
    rankKey === 'five_small_bomb' ||
    rankKey === 'full_house_niu' ||
    rankKey === 'five_of_a_kind'
  ) {
    return entries.map(([v]) => v);
  }

  return [...vals].sort((a, b) => b - a);
}

function compareVectors(a: number[], b: number[]): number {
  const len = Math.max(a.length, b.length);
  for (let i = 0; i < len; i++) {
    const va = a[i] ?? 0;
    const vb = b[i] ?? 0;
    if (va !== vb) return va - vb;
  }
  return 0;
}

export function evaluateFiveDigits(
  fiveDigits: string,
  zeroMode: NiuNiuZeroMode,
  multipliers: NiuNiuMultipliers
): EvaluatedFiveDigitHand {
  if (fiveDigits.length !== 5 || !/^\d{5}$/.test(fiveDigits)) {
    throw new Error(`Expected 5 digits, got "${fiveDigits}"`);
  }

  const vals = [...fiveDigits].map((ch) => digitValue(ch, zeroMode));
  const sortedValsAsc = [...vals].sort((a, b) => a - b);
  const sumVals = vals.reduce((acc, v) => acc + v, 0);

  const freqMap = new Map<string, number>();
  for (const ch of fiveDigits) {
    freqMap.set(ch, (freqMap.get(ch) ?? 0) + 1);
  }
  const freqs = [...freqMap.values()].sort((a, b) => b - a);

  const isFiveOfAKind = freqs[0] === 5;
  const isBomb = freqs[0] === 4;
  const isFullHouse = freqs[0] === 3 && freqs[1] === 2;
  const isFiveSmall = vals.every((v) => v <= 4) && sumVals <= 10;
  const isStraight =
    freqs.length === 5 &&
    sortedValsAsc[4] - sortedValsAsc[0] === 4;

  let rankKey: NiuNiuRankKey;
  let detailNote: string;

  if (isFiveOfAKind) {
    rankKey = 'five_of_a_kind';
    detailNote = isFiveSmall
      ? `五位相同(${fiveDigits}) 且 满足五小数(和=${sumVals})`
      : `五位相同(${fiveDigits})`;
  } else if (isFiveSmall && isBomb) {
    rankKey = 'five_small_bomb';
    detailNote = `四位相同 + 五小数(全≤4且和=${sumVals}) 双重触发`;
  } else if (isFiveSmall) {
    rankKey = 'five_small_niu';
    detailNote = `5位均≤4且和=${sumVals}≤10`;
  } else if (isBomb) {
    rankKey = 'bomb_niu';
    detailNote = `四位相同(${fiveDigits})`;
  } else if (isFullHouse) {
    rankKey = 'full_house_niu';
    detailNote = `三同带二同(${fiveDigits})`;
  } else if (isStraight) {
    rankKey = 'straight_niu';
    detailNote = `五位连续(${sortedValsAsc.join('-')})`;
  } else {
    // Check all C(5,3) = 10 triples
    let bestNiu = 0;
    let bestTripleText = '';
    for (let i = 0; i < 5; i++) {
      for (let j = i + 1; j < 5; j++) {
        for (let k = j + 1; k < 5; k++) {
          if ((vals[i] + vals[j] + vals[k]) % 10 === 0) {
            const remIdx: number[] = [];
            for (let m = 0; m < 5; m++) {
              if (m !== i && m !== j && m !== k) remIdx.push(m);
            }
            const rem = (vals[remIdx[0]] + vals[remIdx[1]]) % 10;
            const niuScore = rem === 0 ? 10 : rem;
            if (niuScore > bestNiu) {
              bestNiu = niuScore;
              bestTripleText = `(${fiveDigits[i]}+${fiveDigits[j]}+${fiveDigits[k]})凑整 + (${fiveDigits[remIdx[0]]}+${fiveDigits[remIdx[1]]})`;
            }
          }
        }
      }
    }

    if (bestNiu === 10) {
      rankKey = 'niu_niu';
      detailNote = bestTripleText;
    } else if (bestNiu >= 1) {
      rankKey = `niu_${bestNiu}` as NiuNiuRankKey;
      detailNote = bestTripleText;
    } else {
      rankKey = 'no_niu';
      detailNote = '无任意3位之和为10的倍数';
    }
  }

  const meta = NIUNIU_RANK_META[rankKey];
  const tieVector = buildTieVector(fiveDigits, rankKey, zeroMode);

  return {
    digits: fiveDigits,
    rankKey,
    rankLabel:
      isFiveOfAKind && isFiveSmall
        ? '五小五连同'
        : meta.label,
    rankOrder: meta.order,
    multiplier: multipliers[rankKey] ?? 1,
    isFiveSmallAndFiveKind: isFiveOfAKind && isFiveSmall,
    tieVector,
    detailNote,
  };
}

/**
 * Generates all C(n, 5) subsequences of length 5 preserving original digit order.
 */
export function generateFiveDigitSubsequences(digitStr: string): string[] {
  const capped = digitStr.length > 10 ? digitStr.slice(-10) : digitStr;
  const n = capped.length;
  if (n < 5) return [];
  if (n === 5) return [capped];

  const results: string[] = [];
  const seen = new Set<string>();

  function backtrack(start: number, current: string) {
    if (current.length === 5) {
      if (!seen.has(current)) {
        seen.add(current);
        results.push(current);
      }
      return;
    }
    const needed = 5 - current.length;
    for (let i = start; i <= n - needed; i++) {
      backtrack(i + 1, current + capped[i]);
    }
  }

  backtrack(0, '');
  return results;
}

export interface PlayerNiuNiuEvaluation {
  result: NiuNiuPlayerResult;
  tieVector: number[];
  allCandidates: EvaluatedFiveDigitHand[];
}

export function evaluatePlayerNiuNiu(
  playerId: string,
  rawDamage: number,
  config: Pick<
    NiuNiuConfig,
    'digitMode' | 'shortDigitPolicy' | 'zeroMode' | 'multipliers'
  >
): PlayerNiuNiuEvaluation {
  const safeDamage = Math.max(0, Math.floor(Number.isFinite(rawDamage) ? rawDamage : 0));
  if (safeDamage === 0) {
    const meta = NIUNIU_RANK_META.no_niu;
    return {
      result: {
        playerId,
        rawDamage: 0,
        chosenDigits: '00000',
        rankKey: 'no_niu',
        rankLabel: meta.label,
        rankOrder: meta.order,
        multiplier: config.multipliers.no_niu ?? 1,
        totalCandidates: 0,
        detailNote: '0 伤害/未录入默认判无凑十（不按 00000 五连同计）',
      },
      tieVector: [-1, -1, -1, -1, -1],
      allCandidates: [],
    };
  }
  const rawStr = String(safeDamage);

  if (rawStr.length < 5) {
    if (config.shortDigitPolicy === 'no_niu') {
      const meta = NIUNIU_RANK_META.no_niu;
      return {
        result: {
          playerId,
          rawDamage: safeDamage,
          chosenDigits: rawStr,
          rankKey: 'no_niu',
          rankLabel: meta.label,
          rankOrder: meta.order,
          multiplier: config.multipliers.no_niu ?? 1,
          totalCandidates: 1,
          detailNote: `仅${rawStr.length}位数字，按规则判无凑十`,
        },
        tieVector: [...rawStr]
          .map((ch) => digitValue(ch, config.zeroMode))
          .sort((a, b) => b - a),
        allCandidates: [],
      };
    }
    const padded = rawStr.padStart(5, '0');
    const hand = evaluateFiveDigits(padded, config.zeroMode, config.multipliers);
    return {
      result: {
        playerId,
        rawDamage: safeDamage,
        chosenDigits: hand.digits,
        rankKey: hand.rankKey,
        rankLabel: hand.rankLabel,
        rankOrder: hand.rankOrder,
        multiplier: hand.multiplier,
        isFiveSmallAndFiveKind: hand.isFiveSmallAndFiveKind,
        totalCandidates: 1,
        detailNote: `高位补0→${padded}；${hand.detailNote}`,
      },
      tieVector: hand.tieVector,
      allCandidates: [hand],
    };
  }

  let candidateStrings: string[];
  if (rawStr.length === 5) {
    candidateStrings = [rawStr];
  } else if (config.digitMode === 'last_5') {
    candidateStrings = [rawStr.slice(-5)];
  } else if (config.digitMode === 'first_5') {
    candidateStrings = [rawStr.slice(0, 5)];
  } else {
    candidateStrings = generateFiveDigitSubsequences(rawStr);
  }

  const evaluated = candidateStrings.map((cand) =>
    evaluateFiveDigits(cand, config.zeroMode, config.multipliers)
  );

  // Pick the strictly strongest candidate
  evaluated.sort((a, b) => {
    if (b.rankOrder !== a.rankOrder) return b.rankOrder - a.rankOrder;
    if (b.multiplier !== a.multiplier) return b.multiplier - a.multiplier;
    return compareVectors(b.tieVector, a.tieVector);
  });

  const best = evaluated[0];
  const prefix =
    rawStr.length > 5 && config.digitMode === 'best_5'
      ? `从${rawStr.length}位中枚举${evaluated.length}组选最优[${best.digits}]：`
      : rawStr.length > 5 && config.digitMode === 'last_5'
      ? `取末5位[${best.digits}]：`
      : rawStr.length > 5 && config.digitMode === 'first_5'
      ? `取前5位[${best.digits}]：`
      : '';

  return {
    result: {
      playerId,
      rawDamage: safeDamage,
      chosenDigits: best.digits,
      rankKey: best.rankKey,
      rankLabel: best.rankLabel,
      rankOrder: best.rankOrder,
      multiplier: best.multiplier,
      isFiveSmallAndFiveKind: best.isFiveSmallAndFiveKind,
      totalCandidates: evaluated.length,
      detailNote: `${prefix}${best.detailNote}`,
    },
    tieVector: best.tieVector,
    allCandidates: evaluated,
  };
}

export function compareNiuNiuEvaluations(
  a: PlayerNiuNiuEvaluation,
  b: PlayerNiuNiuEvaluation,
  tieBreaker: NiuNiuTieBreaker
): number {
  if (a.result.rankOrder !== b.result.rankOrder) {
    return a.result.rankOrder - b.result.rankOrder;
  }
  if (tieBreaker === 'draw') return 0;
  if (tieBreaker === 'total_damage') {
    return a.result.rawDamage - b.result.rawDamage;
  }
  // max_digit tie-breaker
  return compareVectors(a.tieVector, b.tieVector);
}

export function settleNiuNiu(
  entries: Array<{ playerId: string; rawDamage: number }>,
  config: NiuNiuConfig
): {
  results: NiuNiuPlayerResult[];
  transfers: LedgerTransfer[];
} {
  if (!config.enabled || entries.length < 2 || config.baseStakeCents <= 0) {
    return {
      results: entries.map(
        (e) => evaluatePlayerNiuNiu(e.playerId, e.rawDamage, config).result
      ),
      transfers: [],
    };
  }

  const evals = entries.map((e) =>
    evaluatePlayerNiuNiu(e.playerId, e.rawDamage, config)
  );
  const transfers: LedgerTransfer[] = [];
  const baseStake = Math.round(config.baseStakeCents);

  if (config.topology === 'round_robin') {
    for (let i = 0; i < evals.length; i++) {
      for (let j = i + 1; j < evals.length; j++) {
        const cmp = compareNiuNiuEvaluations(
          evals[i],
          evals[j],
          config.tieBreaker
        );
        if (cmp > 0) {
          const amount = Math.round(baseStake * evals[i].result.multiplier);
          if (amount > 0) {
            transfers.push({
              fromPlayerId: evals[j].result.playerId,
              toPlayerId: evals[i].result.playerId,
              amountCents: amount,
              category: 'niuniu',
              note: `凑十两两对比: ${evals[i].result.rankLabel}(${evals[i].result.chosenDigits}, ${evals[i].result.multiplier}×) 胜 ${evals[j].result.rankLabel}(${evals[j].result.chosenDigits})`,
            });
          }
        } else if (cmp < 0) {
          const amount = Math.round(baseStake * evals[j].result.multiplier);
          if (amount > 0) {
            transfers.push({
              fromPlayerId: evals[i].result.playerId,
              toPlayerId: evals[j].result.playerId,
              amountCents: amount,
              category: 'niuniu',
              note: `凑十两两对比: ${evals[j].result.rankLabel}(${evals[j].result.chosenDigits}, ${evals[j].result.multiplier}×) 胜 ${evals[i].result.rankLabel}(${evals[i].result.chosenDigits})`,
            });
          }
        }
      }
    }
  } else if (config.topology === 'banker') {
    const banker =
      evals.find((e) => e.result.playerId === config.bankerPlayerId) ?? evals[0];
    for (const player of evals) {
      if (player.result.playerId === banker.result.playerId) continue;
      const cmp = compareNiuNiuEvaluations(banker, player, config.tieBreaker);
      if (cmp > 0) {
        const amount = Math.round(baseStake * banker.result.multiplier);
        if (amount > 0) {
          transfers.push({
            fromPlayerId: player.result.playerId,
            toPlayerId: banker.result.playerId,
            amountCents: amount,
            category: 'niuniu',
            note: `凑十擂主制: 擂主${banker.result.rankLabel}(${banker.result.multiplier}×) 胜 ${player.result.rankLabel}`,
          });
        }
      } else if (cmp < 0) {
        const amount = Math.round(baseStake * player.result.multiplier);
        if (amount > 0) {
          transfers.push({
            fromPlayerId: banker.result.playerId,
            toPlayerId: player.result.playerId,
            amountCents: amount,
            category: 'niuniu',
            note: `凑十擂主制: 挑战者${player.result.rankLabel}(${player.result.multiplier}×) 胜 擂主${banker.result.rankLabel}`,
          });
        }
      }
    }
  } else if (config.topology === 'winner_takes_all') {
    const sorted = [...evals].sort((a, b) =>
      compareNiuNiuEvaluations(b, a, config.tieBreaker)
    );
    const isTopTie =
      sorted.length >= 2 &&
      compareNiuNiuEvaluations(sorted[0], sorted[1], config.tieBreaker) === 0;
    if (!isTopTie) {
      const winner = sorted[0];
      const amount = Math.round(baseStake * winner.result.multiplier);
      if (amount > 0) {
        for (let i = 1; i < sorted.length; i++) {
          transfers.push({
            fromPlayerId: sorted[i].result.playerId,
            toPlayerId: winner.result.playerId,
            amountCents: amount,
            category: 'niuniu',
            note: `凑十榜首独揽: ${winner.result.rankLabel}(${winner.result.chosenDigits}, ${winner.result.multiplier}×)`,
          });
        }
      }
    }
  }

  return {
    results: evals.map((e) => e.result),
    transfers,
  };
}
