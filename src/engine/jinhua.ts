import {
  JinhuaConfig,
  JinhuaPlayerResult,
  JinhuaRankKey,
  LedgerTransfer,
  NiuNiuZeroMode,
} from './types';

export const JINHUA_RANK_META: Record<
  JinhuaRankKey,
  { order: number; label: string }
> = {
  high_card: { order: 0, label: '单数' },
  pair: { order: 1, label: '双同号' },
  straight: { order: 2, label: '三连号' },
  leopard: { order: 3, label: '三连同' },
};

interface EvaluatedJinhua {
  result: JinhuaPlayerResult;
  tieVector: number[];
}

function digitVal(ch: string, zeroMode: NiuNiuZeroMode): number {
  const n = Number(ch);
  return n === 0 && zeroMode === 'poker_ten' ? 10 : n;
}

export function evaluateJinhua(
  playerId: string,
  rawDamage: number,
  zeroMode: NiuNiuZeroMode,
  multipliers: Record<JinhuaRankKey, number>
): EvaluatedJinhua {
  const safeDamage = Math.max(0, Math.floor(Number.isFinite(rawDamage) ? rawDamage : 0));
  if (safeDamage === 0) {
    return {
      result: {
        playerId,
        rawDamage: 0,
        last3Digits: '---',
        rankKey: 'high_card',
        rankLabel: '无记录(0伤)',
        rankOrder: -1,
        multiplier: multipliers.high_card ?? 1,
      },
      tieVector: [-1, -1, -1],
    };
  }
  const last3 = String(safeDamage).padStart(3, '0').slice(-3);
  const vals = [...last3].map((ch) => digitVal(ch, zeroMode));
  const sortedAsc = [...vals].sort((a, b) => a - b);
  const sortedDesc = [...vals].sort((a, b) => b - a);

  let rankKey: JinhuaRankKey = 'high_card';
  let tieVector: number[] = sortedDesc;

  if (vals[0] === vals[1] && vals[1] === vals[2]) {
    rankKey = 'leopard';
    tieVector = [vals[0]];
  } else if (
    sortedAsc[0] !== sortedAsc[1] &&
    sortedAsc[1] !== sortedAsc[2] &&
    sortedAsc[2] - sortedAsc[0] === 2
  ) {
    rankKey = 'straight';
    tieVector = [sortedAsc[2]];
  } else if (vals[0] === vals[1] || vals[1] === vals[2] || vals[0] === vals[2]) {
    rankKey = 'pair';
    const pairVal =
      vals[0] === vals[1] ? vals[0] : vals[1] === vals[2] ? vals[1] : vals[0];
    const kicker =
      vals[0] === vals[1] ? vals[2] : vals[1] === vals[2] ? vals[0] : vals[1];
    tieVector = [pairVal, kicker];
  }

  const meta = JINHUA_RANK_META[rankKey];
  return {
    result: {
      playerId,
      rawDamage: safeDamage,
      last3Digits: last3,
      rankKey,
      rankLabel: meta.label,
      rankOrder: meta.order,
      multiplier: multipliers[rankKey] ?? 1,
    },
    tieVector,
  };
}

export function compareJinhua(a: EvaluatedJinhua, b: EvaluatedJinhua): number {
  if (a.result.rankOrder !== b.result.rankOrder) {
    return a.result.rankOrder - b.result.rankOrder;
  }
  const len = Math.max(a.tieVector.length, b.tieVector.length);
  for (let i = 0; i < len; i++) {
    const diff = (a.tieVector[i] ?? 0) - (b.tieVector[i] ?? 0);
    if (diff !== 0) return diff;
  }
  return 0;
}

export function settleJinhua(
  entries: Array<{ playerId: string; rawDamage: number }>,
  config: JinhuaConfig
): {
  results: JinhuaPlayerResult[];
  transfers: LedgerTransfer[];
} {
  const evals = entries.map((e) =>
    evaluateJinhua(e.playerId, e.rawDamage, config.zeroMode, config.multipliers)
  );
  if (!config.enabled || evals.length < 2 || config.baseStakeCents <= 0) {
    return {
      results: evals.map((e) => e.result),
      transfers: [],
    };
  }

  const transfers: LedgerTransfer[] = [];
  const baseStake = Math.round(config.baseStakeCents);

  if (config.topology === 'round_robin') {
    for (let i = 0; i < evals.length; i++) {
      for (let j = i + 1; j < evals.length; j++) {
        const cmp = compareJinhua(evals[i], evals[j]);
        if (cmp > 0) {
          const amount = Math.round(baseStake * evals[i].result.multiplier);
          if (amount > 0) {
            transfers.push({
              fromPlayerId: evals[j].result.playerId,
              toPlayerId: evals[i].result.playerId,
              amountCents: amount,
              category: 'jinhua',
              note: `末三位比拼: ${evals[i].result.rankLabel}(${evals[i].result.last3Digits}, ${evals[i].result.multiplier}×) 胜 ${evals[j].result.rankLabel}(${evals[j].result.last3Digits})`,
            });
          }
        } else if (cmp < 0) {
          const amount = Math.round(baseStake * evals[j].result.multiplier);
          if (amount > 0) {
            transfers.push({
              fromPlayerId: evals[i].result.playerId,
              toPlayerId: evals[j].result.playerId,
              amountCents: amount,
              category: 'jinhua',
              note: `末三位比拼: ${evals[j].result.rankLabel}(${evals[j].result.last3Digits}, ${evals[j].result.multiplier}×) 胜 ${evals[i].result.rankLabel}(${evals[i].result.last3Digits})`,
            });
          }
        }
      }
    }
  } else if (config.topology === 'winner_takes_all') {
    const sorted = [...evals].sort((a, b) => compareJinhua(b, a));
    if (sorted.length >= 2 && compareJinhua(sorted[0], sorted[1]) !== 0) {
      const winner = sorted[0];
      const amount = Math.round(baseStake * winner.result.multiplier);
      if (amount > 0) {
        for (let i = 1; i < sorted.length; i++) {
          transfers.push({
            fromPlayerId: sorted[i].result.playerId,
            toPlayerId: winner.result.playerId,
            amountCents: amount,
            category: 'jinhua',
            note: `末三位榜首独揽: ${winner.result.rankLabel}(${winner.result.last3Digits}, ${winner.result.multiplier}×)`,
          });
        }
      }
    }
  } else if (config.topology === 'loser_pays_all') {
    const sorted = [...evals].sort((a, b) => compareJinhua(a, b));
    if (sorted.length >= 2 && compareJinhua(sorted[0], sorted[1]) !== 0) {
      const loser = sorted[0];
      const amount = Math.round(baseStake);
      if (amount > 0) {
        for (let i = 1; i < sorted.length; i++) {
          transfers.push({
            fromPlayerId: loser.result.playerId,
            toPlayerId: sorted[i].result.playerId,
            amountCents: amount,
            category: 'jinhua',
            note: `末三位末位让分: ${loser.result.rankLabel}(${loser.result.last3Digits})`,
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
