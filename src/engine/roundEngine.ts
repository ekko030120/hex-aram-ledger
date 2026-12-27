import {
  createSeededRng,
  splitEvenCents,
  splitLuckyRedPacketCents,
} from './currency';
import { settleJinhua } from './jinhua';
import { settleNiuNiu } from './niuniu';
import {
  compareMetricScore,
  computeMetricScores,
  rankRoundPlayers,
} from './scoring';
import {
  LedgerTransfer,
  LuckySplitRecord,
  PersistentHook,
  PersistentHookResult,
  Player,
  RoundBreakdownByPlayer,
  RoundInput,
  RoundPlayerStats,
  RoundSettlementResult,
  Team212Id,
} from './types';

/**
 * Emits exact integer-cent transfers matching payers to receivers when sum(payers) === sum(receivers).
 * Guarantees strict zero-sum with zero floating-point arithmetic.
 */
export function emitPoolTransfers(
  payers: Array<{ playerId: string; amountCents: number }>,
  receivers: Array<{ playerId: string; amountCents: number }>,
  category: LedgerTransfer['category'],
  note: string
): LedgerTransfer[] {
  const transfers: LedgerTransfer[] = [];
  const pQueue = payers
    .map((p) => ({ playerId: p.playerId, rem: Math.max(0, Math.round(p.amountCents)) }))
    .filter((p) => p.rem > 0);
  const rQueue = receivers
    .map((r) => ({ playerId: r.playerId, rem: Math.max(0, Math.round(r.amountCents)) }))
    .filter((r) => r.rem > 0);

  let pi = 0;
  let ri = 0;
  while (pi < pQueue.length && ri < rQueue.length) {
    const p = pQueue[pi];
    const r = rQueue[ri];
    const amt = Math.min(p.rem, r.rem);
    if (amt > 0 && p.playerId !== r.playerId) {
      transfers.push({
        fromPlayerId: p.playerId,
        toPlayerId: r.playerId,
        amountCents: amt,
        category,
        note,
      });
    }
    p.rem -= amt;
    r.rem -= amt;
    if (p.rem === 0) pi++;
    if (r.rem === 0) ri++;
  }
  return transfers;
}

export function normalizeHookRatio(value: number | undefined): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0) {
    return 1;
  }
  return Math.max(0.1, Math.min(10, Math.round(value * 100) / 100));
}

export function formatHookRatioNum(value: number): string {
  const r = normalizeHookRatio(value);
  if (Math.abs(r - Math.round(r)) < 1e-9) return String(Math.round(r));
  return r.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
}

export function formatHookRatioLabel(a: number | undefined, b: number | undefined): string {
  return `${formatHookRatioNum(normalizeHookRatio(a))} : ${formatHookRatioNum(normalizeHookRatio(b))}`;
}

function settle212Subset(
  subsetStats: RoundPlayerStats[],
  scoreMap: Map<string, number>,
  direction: 'higher_wins' | 'lower_wins',
  teamTransferCents: number,
  voidOnTie: boolean,
  labelPrefix: string
): {
  transfers: LedgerTransfer[];
  summary: Array<{
    team: Team212Id;
    playerIds: string[];
    teamScore: number;
    isSolo: boolean;
  }>;
  tiedVoided: boolean;
} {
  // Exclude 'OUT' (场外把挂位) players from 2+2 / 2+1+2 main pot grouping so they stay purely in side hooks
  const activeSubset = subsetStats.filter((s) => s.team212 !== 'OUT');
  if (activeSubset.length < 2) {
    return { transfers: [], summary: [], tiedVoided: false };
  }

  // Assign default teams if unset: 5p -> A,A,B,C,C (1+2F, 3F, 4+5F); 4p -> A,A,B,B; 3p -> A,B,C
  const teamBuckets = new Map<Team212Id, RoundPlayerStats[]>();
  activeSubset.forEach((s, idx) => {
    let team: Team212Id | undefined = s.team212;
    if (!team) {
      if (activeSubset.length === 5) {
        team = idx < 2 ? 'A' : idx === 2 ? 'B' : 'C';
      } else if (activeSubset.length === 4) {
        team = idx < 2 ? 'A' : 'B';
      } else {
        team = idx === 0 ? 'A' : idx === 1 ? 'B' : 'C';
      }
    }
    const arr = teamBuckets.get(team) ?? [];
    arr.push(s);
    teamBuckets.set(team, arr);
  });

  const teams = [...teamBuckets.entries()]
    .filter(([, members]) => members.length > 0)
    .map(([team, members]) => {
      const isSolo = members.length === 1;
      const rawSum = members.reduce(
        (acc, m) => acc + (scoreMap.get(m.playerId) ?? 0),
        0
      );
      // 3F solo team receives x2 score multiplier (e.g. classic_composite -> dmg*2 + taken)
      const teamScore = Math.round((isSolo ? rawSum * 2 : rawSum) * 100) / 100;
      const hasForcedBottom = members.some((m) => m.forcedBottom);
      return {
        team,
        playerIds: members.map((m) => m.playerId),
        teamScore,
        isSolo,
        hasForcedBottom,
      };
    });

  if (teams.length < 2) {
    return {
      transfers: [],
      summary: teams.map(({ team, playerIds, teamScore, isSolo }) => ({
        team,
        playerIds,
        teamScore,
        isSolo,
      })),
      tiedVoided: false,
    };
  }

  // Sort teams best -> worst
  teams.sort((a, b) => {
    if (a.hasForcedBottom !== b.hasForcedBottom) {
      return a.hasForcedBottom ? 1 : -1;
    }
    const cmp = compareMetricScore(b.teamScore, a.teamScore, direction);
    if (cmp !== 0) return cmp;
    return a.team.localeCompare(b.team);
  });

  const top = teams[0];
  const bottom = teams[teams.length - 1];
  const topTied =
    teams.length >= 2 &&
    top.hasForcedBottom === teams[1].hasForcedBottom &&
    compareMetricScore(top.teamScore, teams[1].teamScore, direction) === 0;
  const bottomTied =
    teams.length >= 2 &&
    bottom.hasForcedBottom === teams[teams.length - 2].hasForcedBottom &&
    compareMetricScore(
      bottom.teamScore,
      teams[teams.length - 2].teamScore,
      direction
    ) === 0;

  const summary = teams.map(({ team, playerIds, teamScore, isSolo }) => ({
    team,
    playerIds,
    teamScore,
    isSolo,
  }));

  if ((topTied || bottomTied) && voidOnTie) {
    return { transfers: [], summary, tiedVoided: true };
  }

  if (teamTransferCents <= 0) {
    return { transfers: [], summary, tiedVoided: false };
  }

  // If voidOnTie is false and there are ties, split among tied winners/losers cleanly
  const winningTeams = teams.filter(
    (t) =>
      t.hasForcedBottom === top.hasForcedBottom &&
      compareMetricScore(t.teamScore, top.teamScore, direction) === 0
  );
  const losingTeams = teams.filter(
    (t) =>
      t.hasForcedBottom === bottom.hasForcedBottom &&
      compareMetricScore(t.teamScore, bottom.teamScore, direction) === 0
  );

  // If every team tied together, nothing transfers
  if (winningTeams.length === teams.length) {
    return { transfers: [], summary, tiedVoided: true };
  }

  const loseSharesPerTeam = splitEvenCents(teamTransferCents, losingTeams.length);
  const winSharesPerTeam = splitEvenCents(teamTransferCents, winningTeams.length);

  const payers: Array<{ playerId: string; amountCents: number }> = [];
  losingTeams.forEach((t, ti) => {
    const memberAmounts = splitEvenCents(loseSharesPerTeam[ti], t.playerIds.length);
    t.playerIds.forEach((pid, mi) => {
      payers.push({ playerId: pid, amountCents: memberAmounts[mi] });
    });
  });

  const receivers: Array<{ playerId: string; amountCents: number }> = [];
  winningTeams.forEach((t, ti) => {
    const memberAmounts = splitEvenCents(winSharesPerTeam[ti], t.playerIds.length);
    t.playerIds.forEach((pid, mi) => {
      receivers.push({ playerId: pid, amountCents: memberAmounts[mi] });
    });
  });

  const transfers = emitPoolTransfers(
    payers,
    receivers,
    'main',
    `${labelPrefix}${losingTeams.map((t) => `${t.team}队`).join('/')} → ${winningTeams
      .map((t) => `${t.team}队`)
      .join('/')}`
  );

  return { transfers, summary, tiedVoided: false };
}

export function calculateRoundSettlement(
  input: RoundInput,
  players: Player[],
  persistentHooks: PersistentHook[]
): RoundSettlementResult {
  const playersById = new Map<string, Player>(players.map((p) => [p.id, p]));
  const stats = input.playerStats;
  const rules = input.ruleSnapshot;
  const rng = createSeededRng(input.luckySeed || 1);

  // Compute metric scores and rankings (even if voided, useful for display).
  // In mode_212, 'OUT' (场外把挂位) players sit outside the main pot so they must NOT affect
  // main-pot ranking, damageGapCrit, or 1st/last place counts, while retaining full scoreMap for hooks.
  const scoreMap = computeMetricScores(stats, playersById, rules.metric);
  const mainRankStats =
    rules.main.mode === 'mode_212'
      ? stats.filter((s) => s.team212 !== 'OUT')
      : stats;
  const ranked = rankRoundPlayers(
    mainRankStats,
    scoreMap,
    rules.metric.rankDirection,
    rules.pentakill.exemptFromBottom
  );
  const rankByPlayerId = new Map<string, number>(
    ranked.map((r) => [r.playerId, r.rank])
  );

  // Complete void: zero transfers everywhere
  if (input.voidScope === 'all') {
    const emptyBreakdowns: RoundBreakdownByPlayer[] = stats.map((s) => ({
      playerId: s.playerId,
      effectiveScore: scoreMap.get(s.playerId) ?? 0,
      rank: rankByPlayerId.get(s.playerId) ?? 0,
      mainCents: 0,
      persistentHookCents: 0,
      adhocHookCents: 0,
      niuniuCents: 0,
      jinhuaCents: 0,
      damageDiffCents: 0,
      pentakillCents: 0,
      bonusFineCents: 0,
      sideBetCents: 0,
      totalCents: 0,
    }));
    return {
      transfers: [],
      playerBreakdowns: emptyBreakdowns,
      mainAppliedMultiplier: 0,
      mainAppliedReasons: [`流局作废(${input.voidReason || '整局流局'})`],
      luckySplits: [],
      niuniuResults: [],
      jinhuaResults: [],
      persistentHookResults: [],
      zeroSumCheckCents: 0,
    };
  }

  const transfers: LedgerTransfer[] = [];
  const luckySplits: LuckySplitRecord[] = [];
  const mainAppliedReasons: string[] = [];
  let mainAppliedMultiplier = 1;
  let team212Summary: RoundSettlementResult['team212Summary'];
  let dual212Summary: RoundSettlementResult['dual212Summary'];

  // =========================================================
  // 1. MAIN POT SETTLEMENT (unless voidScope === 'main_only')
  // =========================================================
  if (input.voidScope === 'main_only') {
    mainAppliedMultiplier = 0;
    mainAppliedReasons.push(
      `主局作废(${input.voidReason || '仅保留把挂与附加玩法'})`
    );
  } else if (rules.main.mode !== 'none' && stats.length >= 2) {
    // 1a. Compute main pot multipliers
    if (rules.winLoss.enabled && input.matchOutcome === 'loss') {
      if (rules.winLoss.lossMultiplier > 1) {
        mainAppliedMultiplier *= rules.winLoss.lossMultiplier;
        mainAppliedReasons.push(`输局倍率×${rules.winLoss.lossMultiplier}`);
      }
      if (rules.winLoss.lossExtraGrab && rules.main.mode === 'grab_1') {
        mainAppliedReasons.push('输局加抓1人(后2让分)');
      }
    }

    const totalPentakills = stats.reduce(
      (acc, s) => acc + Math.max(0, Math.floor(s.pentakills || 0)),
      0
    );
    if (rules.pentakill.doubleMainStake && totalPentakills > 0) {
      mainAppliedMultiplier *= 2;
      mainAppliedReasons.push('五杀主局×2');
    }

    if (rules.damageGapCrit.enabled && ranked.length >= 2) {
      const statsById = new Map(stats.map((s) => [s.playerId, s]));
      const topStats = statsById.get(ranked[0].playerId);
      const bottomStats = statsById.get(ranked[ranked.length - 1].playerId);
      const topDmg = topStats?.damage ?? 0;
      const bottomDmg = bottomStats?.damage ?? 0;

      // Guard: only evaluate damage gap crit when actual damage (> 0) has been recorded
      if (topDmg > 0) {
        const hitFloor =
          rules.damageGapCrit.minDamageThreshold > 0 &&
          bottomDmg < rules.damageGapCrit.minDamageThreshold;
        const hitHalf =
          rules.damageGapCrit.halfOfFirstEnabled &&
          bottomDmg < topDmg * rules.damageGapCrit.ratioThreshold;

        if ((hitFloor || hitHalf) && rules.damageGapCrit.multiplier > 1) {
          mainAppliedMultiplier *= rules.damageGapCrit.multiplier;
          const why =
            hitFloor && hitHalf
              ? `低于${rules.damageGapCrit.minDamageThreshold}且不足第1名${Math.round(
                  rules.damageGapCrit.ratioThreshold * 100
                )}%`
              : hitFloor
              ? `低于${rules.damageGapCrit.minDamageThreshold}`
              : `不足第1名${Math.round(rules.damageGapCrit.ratioThreshold * 100)}%`;
          mainAppliedReasons.push(
            `伤害断层暴击×${rules.damageGapCrit.multiplier}(${why})`
          );
        }
      }
    }

    const effectiveStake = Math.round(
      Math.max(0, rules.main.baseStakeCents) * mainAppliedMultiplier
    );

    if (effectiveStake > 0) {
      switch (rules.main.mode) {
        case 'grab_1': {
          const extraGrab =
            rules.winLoss.enabled &&
            input.matchOutcome === 'loss' &&
            rules.winLoss.lossExtraGrab &&
            ranked.length >= 4;

          if (extraGrab) {
            const allTiedExtra = ranked.every(
              (r) =>
                !r.forcedBottom &&
                compareMetricScore(
                  r.score,
                  ranked[0].score,
                  rules.metric.rankDirection
                ) === 0
            );
            if (allTiedExtra) {
              mainAppliedReasons.push('全员同分主局作废');
              break;
            }
            const losers = ranked.slice(-2);
            const winners = ranked.slice(0, -2);
            for (const loser of losers) {
              if (rules.main.grab1PayoutStyle === 'per_winner') {
                for (const w of winners) {
                  transfers.push({
                    fromPlayerId: loser.playerId,
                    toPlayerId: w.playerId,
                    amountCents: effectiveStake,
                    category: 'main',
                    note: '输局加抓(后2让分·每人固定1份)',
                  });
                }
              } else if (rules.main.grab1PayoutStyle === 'pool_equal') {
                const shares = splitEvenCents(effectiveStake, winners.length);
                winners.forEach((w, idx) => {
                  if (shares[idx] > 0) {
                    transfers.push({
                      fromPlayerId: loser.playerId,
                      toPlayerId: w.playerId,
                      amountCents: shares[idx],
                      category: 'main',
                      note: '输局加抓(后2均分池)',
                    });
                  }
                });
              } else {
                const shares = splitLuckyRedPacketCents(
                  effectiveStake,
                  winners.length,
                  rng
                );
                luckySplits.push({
                  payerId: loser.playerId,
                  totalCents: effectiveStake,
                  shares: winners.map((w, idx) => ({
                    receiverId: w.playerId,
                    amountCents: shares[idx],
                  })),
                  seed: input.luckySeed,
                });
                winners.forEach((w, idx) => {
                  if (shares[idx] > 0) {
                    transfers.push({
                      fromPlayerId: loser.playerId,
                      toPlayerId: w.playerId,
                      amountCents: shares[idx],
                      category: 'main',
                      note: '输局加抓(后2随机分池)',
                    });
                  }
                });
              }
            }
          } else {
            const last = ranked[ranked.length - 1];
            const tiedLosers = ranked.filter((r) => {
              if (last.forcedBottom) return r.forcedBottom;
              return (
                !r.forcedBottom &&
                !r.exemptFromBottom &&
                compareMetricScore(
                  r.score,
                  last.score,
                  rules.metric.rankDirection
                ) === 0
              );
            });

            if (tiedLosers.length === ranked.length) {
              mainAppliedReasons.push('全员同分主局作废');
            } else if (
              tiedLosers.length > 1 &&
              rules.main.grab1TiePolicy === 'void' &&
              !last.forcedBottom
            ) {
              mainAppliedReasons.push('垫底并列平局作废');
            } else if (tiedLosers.length > 1) {
              const loserSet = new Set(tiedLosers.map((l) => l.playerId));
              const winners = ranked.filter((r) => !loserSet.has(r.playerId));
              const totalPot =
                rules.main.grab1PayoutStyle === 'per_winner'
                  ? effectiveStake * winners.length
                  : effectiveStake;
              const loserPays = splitEvenCents(totalPot, tiedLosers.length);
              const winnerGets =
                rules.main.grab1PayoutStyle === 'pool_lucky'
                  ? splitLuckyRedPacketCents(totalPot, winners.length, rng)
                  : splitEvenCents(totalPot, winners.length);
              if (rules.main.grab1PayoutStyle === 'pool_lucky') {
                luckySplits.push({
                  payerId: tiedLosers.map((l) => l.playerId).join(','),
                  totalCents: totalPot,
                  shares: winners.map((w, idx) => ({
                    receiverId: w.playerId,
                    amountCents: winnerGets[idx],
                  })),
                  seed: input.luckySeed,
                });
              }
              transfers.push(
                ...emitPoolTransfers(
                  tiedLosers.map((l, idx) => ({
                    playerId: l.playerId,
                    amountCents: loserPays[idx],
                  })),
                  winners.map((w, idx) => ({
                    playerId: w.playerId,
                    amountCents: winnerGets[idx],
                  })),
                  'main',
                  last.forcedBottom
                    ? '多人违约垫底共担让分'
                    : '垫底并列平摊让分'
                )
              );
            } else {
              // Single loser
              const loser = last;
              const winners = ranked.slice(0, ranked.length - 1);
              if (rules.main.grab1PayoutStyle === 'per_winner') {
                for (const w of winners) {
                  transfers.push({
                    fromPlayerId: loser.playerId,
                    toPlayerId: w.playerId,
                    amountCents: effectiveStake,
                    category: 'main',
                    note: `抓1主局(${ranked.length - 1}抓1·每人1份)`,
                  });
                }
              } else if (rules.main.grab1PayoutStyle === 'pool_equal') {
                const shares = splitEvenCents(effectiveStake, winners.length);
                winners.forEach((w, idx) => {
                  if (shares[idx] > 0) {
                    transfers.push({
                      fromPlayerId: loser.playerId,
                      toPlayerId: w.playerId,
                      amountCents: shares[idx],
                      category: 'main',
                      note: `抓1主局(均分池)`,
                    });
                  }
                });
              } else {
                const shares = splitLuckyRedPacketCents(
                  effectiveStake,
                  winners.length,
                  rng
                );
                luckySplits.push({
                  payerId: loser.playerId,
                  totalCents: effectiveStake,
                  shares: winners.map((w, idx) => ({
                    receiverId: w.playerId,
                    amountCents: shares[idx],
                  })),
                  seed: input.luckySeed,
                });
                winners.forEach((w, idx) => {
                  if (shares[idx] > 0) {
                    transfers.push({
                      fromPlayerId: loser.playerId,
                      toPlayerId: w.playerId,
                      amountCents: shares[idx],
                      category: 'main',
                      note: `抓1主局(趣味随机分池)`,
                    });
                  }
                });
              }
            }
          }
          break;
        }

        case 'grab_2': {
          const n = ranked.length;
          const allTied =
            n >= 2 &&
            ranked.every(
              (r) =>
                !r.forcedBottom &&
                compareMetricScore(
                  r.score,
                  ranked[0].score,
                  rules.metric.rankDirection
                ) === 0
            );
          if (allTied) {
            mainAppliedReasons.push('全员同分主局作废');
            break;
          }
          const top = ranked[0];
          const last = ranked[n - 1];
          // Scan all ranked players (not just adjacent indices) because pentakill exemptFromBottom
          // demotion can splice a player across an exempt player and break adjacent score order.
          const isTopTied =
            n >= 2 &&
            ranked.some(
              (r, idx) =>
                idx !== 0 &&
                r.forcedBottom === top.forcedBottom &&
                compareMetricScore(
                  r.score,
                  top.score,
                  rules.metric.rankDirection
                ) === 0
            );
          const tiedBottoms = ranked.filter((r) => {
            if (last.forcedBottom) return r.forcedBottom;
            if (r.forcedBottom) return false;
            if (!last.exemptFromBottom && r.exemptFromBottom) return false;
            return (
              compareMetricScore(
                r.score,
                last.score,
                rules.metric.rankDirection
              ) === 0
            );
          });
          const isAllForcedBottom =
            last.forcedBottom && tiedBottoms.length === n;
          const isBottomTied = !last.forcedBottom && tiedBottoms.length > 1;

          const emitHeadTail = (singleNote: string) => {
            if (isAllForcedBottom) {
              mainAppliedReasons.push('全员违约垫底主局作废');
              return;
            }
            if (isTopTied) {
              mainAppliedReasons.push('第一名并列主局作废');
              return;
            }
            if (isBottomTied) {
              mainAppliedReasons.push('垫底并列主局作废');
              return;
            }
            if (last.forcedBottom && tiedBottoms.length > 1) {
              const shares = splitEvenCents(effectiveStake, tiedBottoms.length);
              transfers.push(
                ...emitPoolTransfers(
                  tiedBottoms.map((l, idx) => ({
                    playerId: l.playerId,
                    amountCents: shares[idx],
                  })),
                  [{ playerId: top.playerId, amountCents: effectiveStake }],
                  'main',
                  '多人违约垫底共担让分'
                )
              );
              return;
            }
            transfers.push({
              fromPlayerId: last.playerId,
              toPlayerId: top.playerId,
              amountCents: effectiveStake,
              category: 'main',
              note: singleNote,
            });
          };

          if (rules.main.grab2Variant === 'head_tail') {
            emitHeadTail(
              n === 3
                ? '1收2跑3出(第3→第1, 第2持平)'
                : n === 2
                ? '首尾对决(第2→第1)'
                : '首尾对决(末位→第1, 中间持平)'
            );
            break;
          }

          if (rules.main.grab2Variant === 'winner_takes_all') {
            if (isAllForcedBottom) {
              mainAppliedReasons.push('全员违约垫底主局作废');
              break;
            }
            if (isTopTied) {
              mainAppliedReasons.push('第一名并列主局作废');
              break;
            }
            const winner = top;
            for (const payer of ranked.slice(1)) {
              transfers.push({
                fromPlayerId: payer.playerId,
                toPlayerId: winner.playerId,
                amountCents: effectiveStake,
                category: 'main',
                note:
                  n === 3
                    ? '三人首位独收(2、3→第1)'
                    : n === 2
                    ? '首位独收(第2→第1)'
                    : '首位独收(其余→第1)',
              });
            }
            break;
          }

          if (n < 4 && rules.main.grab2Variant !== 'full_ladder') {
            // Fallback for 3p: last pays first (1收2跑3出)
            emitHeadTail(
              n === 3 ? '1收2跑3出(第3→第1, 第2持平)' : '保中排位(末位→首位)'
            );
            break;
          }

          const sameRankTie = (
            a: (typeof ranked)[number],
            b: (typeof ranked)[number]
          ) =>
            a.forcedBottom === b.forcedBottom &&
            compareMetricScore(a.score, b.score, rules.metric.rankDirection) === 0;
          const hasKeep3OuterBoundaryTie =
            sameRankTie(ranked[1], ranked[2]) ||
            sameRankTie(ranked[n - 3], ranked[n - 2]);

          switch (rules.main.grab2Variant) {
            case 'keep3_paired': {
              if (isAllForcedBottom) {
                mainAppliedReasons.push('全员违约垫底主局作废');
                break;
              }
              if (hasKeep3OuterBoundaryTie) {
                mainAppliedReasons.push('关键名次并列主局作废');
                break;
              }
              // Last -> 1st, 2nd-last -> 2nd; middle (3rd in 5p) breaks even
              transfers.push({
                fromPlayerId: ranked[n - 1].playerId,
                toPlayerId: ranked[0].playerId,
                amountCents: effectiveStake,
                category: 'main',
                note: n === 5 ? '保三对位(第5→第1)' : '2抓2对位(第4→第1)',
              });
              transfers.push({
                fromPlayerId: ranked[n - 2].playerId,
                toPlayerId: ranked[1].playerId,
                amountCents: effectiveStake,
                category: 'main',
                note: n === 5 ? '保三对位(第4→第2)' : '2抓2对位(第3→第2)',
              });
              break;
            }
            case 'keep3_pool_equal': {
              if (isAllForcedBottom) {
                mainAppliedReasons.push('全员违约垫底主局作废');
                break;
              }
              if (hasKeep3OuterBoundaryTie) {
                mainAppliedReasons.push('关键名次并列主局作废');
                break;
              }
              const total = effectiveStake * 2;
              const winShares = splitEvenCents(total, 2);
              transfers.push(
                ...emitPoolTransfers(
                  [
                    { playerId: ranked[n - 1].playerId, amountCents: effectiveStake },
                    { playerId: ranked[n - 2].playerId, amountCents: effectiveStake },
                  ],
                  [
                    { playerId: ranked[0].playerId, amountCents: winShares[0] },
                    { playerId: ranked[1].playerId, amountCents: winShares[1] },
                  ],
                  'main',
                  '保三/2抓2(合池平分)'
                )
              );
              break;
            }
            case 'keep3_pool_lucky': {
              if (isAllForcedBottom) {
                mainAppliedReasons.push('全员违约垫底主局作废');
                break;
              }
              if (hasKeep3OuterBoundaryTie) {
                mainAppliedReasons.push('关键名次并列主局作废');
                break;
              }
              const total = effectiveStake * 2;
              const winShares = splitLuckyRedPacketCents(total, 2, rng);
              luckySplits.push({
                payerId: `${ranked[n - 2].playerId},${ranked[n - 1].playerId}`,
                totalCents: total,
                shares: [
                  { receiverId: ranked[0].playerId, amountCents: winShares[0] },
                  { receiverId: ranked[1].playerId, amountCents: winShares[1] },
                ],
                seed: input.luckySeed,
              });
              transfers.push(
                ...emitPoolTransfers(
                  [
                    { playerId: ranked[n - 1].playerId, amountCents: effectiveStake },
                    { playerId: ranked[n - 2].playerId, amountCents: effectiveStake },
                  ],
                  [
                    { playerId: ranked[0].playerId, amountCents: winShares[0] },
                    { playerId: ranked[1].playerId, amountCents: winShares[1] },
                  ],
                  'main',
                  '保三/2抓2(合池随机分)'
                )
              );
              break;
            }
            case 'keep3_double_last': {
              if (isAllForcedBottom) {
                mainAppliedReasons.push('全员违约垫底主局作废');
                break;
              }
              if (
                hasKeep3OuterBoundaryTie ||
                sameRankTie(ranked[0], ranked[1]) ||
                sameRankTie(ranked[n - 2], ranked[n - 1])
              ) {
                mainAppliedReasons.push('关键名次并列主局作废');
                break;
              }
              // Last pays 2x, 2nd-last pays 1x; 1st gets 2x, 2nd gets 1x
              transfers.push({
                fromPlayerId: ranked[n - 1].playerId,
                toPlayerId: ranked[0].playerId,
                amountCents: effectiveStake * 2,
                category: 'main',
                note: n === 5 ? '保三加重(第5双份→第1)' : '2抓2加重(第4双份→第1)',
              });
              transfers.push({
                fromPlayerId: ranked[n - 2].playerId,
                toPlayerId: ranked[1].playerId,
                amountCents: effectiveStake,
                category: 'main',
                note: n === 5 ? '保三加重(第4单份→第2)' : '2抓2加重(第3单份→第2)',
              });
              break;
            }
            case 'full_ladder': {
              let weights = rules.main.ladderWeights;
              const weightSum = weights.reduce((a, b) => a + b, 0);
              if (weights.length !== n || Math.abs(weightSum) > 1e-6) {
                if (n === 5) weights = [2, 1, 0, -1, -2];
                else if (n === 4) weights = [2, 1, -1, -2];
                else if (n === 3) weights = [1, 0, -1];
                else if (n === 2) weights = [1, -1];
                else {
                  // Generate symmetric ladder weights summing to 0
                  weights = Array.from({ length: n }, (_, i) => n - 1 - 2 * i);
                }
              }
              const payers: Array<{ playerId: string; amountCents: number }> = [];
              const receivers: Array<{ playerId: string; amountCents: number }> = [];
              ranked.forEach((r, idx) => {
                const w = weights[idx] ?? 0;
                if (w > 0) {
                  receivers.push({
                    playerId: r.playerId,
                    amountCents: Math.round(w * effectiveStake),
                  });
                } else if (w < 0) {
                  payers.push({
                    playerId: r.playerId,
                    amountCents: Math.round(-w * effectiveStake),
                  });
                }
              });
              transfers.push(
                ...emitPoolTransfers(payers, receivers, 'main', '阶梯排位主局')
              );
              break;
            }
          }
          break;
        }

        case 'mode_212': {
          const res212 = settle212Subset(
            stats,
            scoreMap,
            rules.metric.rankDirection,
            effectiveStake,
            rules.main.mode212VoidOnTie,
            '212/分组主局: '
          );
          team212Summary = res212.summary;
          if (res212.tiedVoided) {
            mainAppliedReasons.push('212最高/最低队并列平局作废');
          } else {
            transfers.push(...res212.transfers);
          }
          break;
        }

        case 'custom_10p': {
          const half = Math.ceil(stats.length / 2);
          const blueStats = stats.filter((s, idx) =>
            s.team10p ? s.team10p === 'blue' : idx < half
          );
          const redStats = stats.filter((s, idx) =>
            s.team10p ? s.team10p === 'red' : idx >= half
          );

          if (rules.main.custom10pVariant === 'dual_212') {
            const blueRes = settle212Subset(
              blueStats,
              scoreMap,
              rules.metric.rankDirection,
              effectiveStake,
              rules.main.mode212VoidOnTie,
              '10人双边212(蓝方): '
            );
            const redRes = settle212Subset(
              redStats,
              scoreMap,
              rules.metric.rankDirection,
              effectiveStake,
              rules.main.mode212VoidOnTie,
              '10人双边212(红方): '
            );
            transfers.push(...blueRes.transfers, ...redRes.transfers);
            dual212Summary = {
              blue: blueRes.summary,
              red: redRes.summary,
            };
            if (blueRes.tiedVoided) mainAppliedReasons.push('蓝方212平局作废');
            if (redRes.tiedVoided) mainAppliedReasons.push('红方212平局作废');
          } else if (blueStats.length > 0 && redStats.length > 0) {
            let winnerSide: 'blue' | 'red' | 'tie' = 'tie';
            let modeLabel = '10人5v5内战';

            if (rules.main.custom10pVariant === 'team_5v5_win') {
              winnerSide = rules.main.custom10pWinnerSide;
              modeLabel = `10人5v5胜负(${winnerSide === 'blue' ? '蓝方胜' : '红方胜'})`;
            } else if (rules.main.custom10pVariant === 'team_5v5_damage') {
              const blueSum = blueStats.reduce(
                (acc, s) => acc + (scoreMap.get(s.playerId) ?? 0),
                0
              );
              const redSum = redStats.reduce(
                (acc, s) => acc + (scoreMap.get(s.playerId) ?? 0),
                0
              );
              const cmp = compareMetricScore(
                blueSum,
                redSum,
                rules.metric.rankDirection
              );
              winnerSide = cmp > 0 ? 'blue' : cmp < 0 ? 'red' : 'tie';
              modeLabel = `10人5v5总分(蓝${Math.round(blueSum)} vs 红${Math.round(redSum)})`;
            } else if (rules.main.custom10pVariant === 'escort_prince') {
              const bluePrince =
                blueStats.find((s) => s.isPrince) ?? blueStats[0];
              const redPrince =
                redStats.find((s) => s.isPrince) ?? redStats[0];
              const bScore = scoreMap.get(bluePrince.playerId) ?? 0;
              const rScore = scoreMap.get(redPrince.playerId) ?? 0;
              const cmp = compareMetricScore(
                bScore,
                rScore,
                rules.metric.rankDirection
              );
              winnerSide = cmp > 0 ? 'blue' : cmp < 0 ? 'red' : 'tie';
              modeLabel = `护送王子(蓝王子${Math.round(bScore)} vs 红王子${Math.round(rScore)})`;
            }

            if (winnerSide === 'tie') {
              mainAppliedReasons.push(`${modeLabel}平局作废`);
            } else {
              const winners = winnerSide === 'blue' ? blueStats : redStats;
              const losers = winnerSide === 'blue' ? redStats : blueStats;

              const isPrinceDouble =
                rules.main.custom10pVariant === 'escort_prince' &&
                rules.main.princeDoubleStake;

              const loserPrinceId = isPrinceDouble
                ? (losers.find((s) => s.isPrince) ?? losers[0]).playerId
                : null;
              const winnerPrinceId = isPrinceDouble
                ? (winners.find((s) => s.isPrince) ?? winners[0]).playerId
                : null;

              const payers = losers.map((l) => ({
                playerId: l.playerId,
                amountCents:
                  l.playerId === loserPrinceId
                    ? effectiveStake * 2
                    : effectiveStake,
              }));
              const totalPaid = payers.reduce((a, b) => a + b.amountCents, 0);

              // Distribute totalPaid to winners respecting prince double weight
              const winnerWeights = winners.map((w) =>
                w.playerId === winnerPrinceId ? 2 : 1
              );
              const totalWeight = winnerWeights.reduce((a, b) => a + b, 0);
              const unitPool = Math.floor(totalPaid / totalWeight);
              let rem = totalPaid - unitPool * totalWeight;
              const receivers = winners.map((w, idx) => ({
                playerId: w.playerId,
                amountCents: unitPool * winnerWeights[idx],
              }));
              let rIdx = 0;
              while (rem > 0 && receivers.length > 0) {
                receivers[rIdx % receivers.length].amountCents += 1;
                rem--;
                rIdx++;
              }

              transfers.push(
                ...emitPoolTransfers(payers, receivers, 'main', modeLabel)
              );
            }
          }
          break;
        }

        case 'vote_culprit': {
          if (rules.main.voteUndercoverMode) {
            const undercovers = stats.filter((s) => s.isUndercover);
            const innocents = stats.filter((s) => !s.isUndercover);
            if (undercovers.length > 0 && innocents.length > 0) {
              if (rules.main.undercoverCaught) {
                for (const u of undercovers) {
                  for (const inn of innocents) {
                    transfers.push({
                      fromPlayerId: u.playerId,
                      toPlayerId: inn.playerId,
                      amountCents: effectiveStake,
                      category: 'main',
                      note: '抓卧底成功(卧底让分)',
                    });
                  }
                }
              } else {
                for (const inn of innocents) {
                  for (const u of undercovers) {
                    transfers.push({
                      fromPlayerId: inn.playerId,
                      toPlayerId: u.playerId,
                      amountCents: effectiveStake,
                      category: 'main',
                      note: '卧底逃脱胜利(全队让分)',
                    });
                  }
                }
              }
            }
          } else {
            const maxVotes = Math.max(
              ...stats.map((s) => Math.max(0, Math.floor(s.votesReceived ?? 0)))
            );
            const culprits =
              maxVotes > 0
                ? stats.filter(
                    (s) => Math.max(0, Math.floor(s.votesReceived ?? 0)) === maxVotes
                  )
                : [stats.find((s) => s.playerId === ranked[ranked.length - 1].playerId)!];
            const culpritSet = new Set(culprits.map((c) => c.playerId));
            const others = stats.filter((s) => !culpritSet.has(s.playerId));
            if (others.length > 0 && culprits.length > 0) {
              const totalPot = effectiveStake * others.length;
              const payerShares = splitEvenCents(totalPot, culprits.length);
              transfers.push(
                ...emitPoolTransfers(
                  culprits.map((c, idx) => ({
                    playerId: c.playerId,
                    amountCents: payerShares[idx],
                  })),
                  others.map((o) => ({
                    playerId: o.playerId,
                    amountCents: effectiveStake,
                  })),
                  'main',
                  `暗投战犯让分(${maxVotes > 0 ? `${maxVotes}票` : '垫底'})`
                )
              );
            }
          }
          break;
        }
      }
    }
  }

  // =========================================================
  // 2. PERSISTENT HOOKS (把挂) — Settled even if main_only voided!
  //    Prefer frozen persistentHooksSnapshot inside RuleSnapshot for immutability.
  // =========================================================
  const statsPlayerSet = new Set(stats.map((s) => s.playerId));
  const hookEntryMap = new Map(
    input.persistentHookEntries.map((e) => [e.hookId, e])
  );
  const persistentHookResults: PersistentHookResult[] = [];
  const effectiveHooks: PersistentHook[] = Array.isArray(
    rules.persistentHooksSnapshot
  )
    ? rules.persistentHooksSnapshot
    : persistentHooks;

  // Lazy raw (non-handicap) score cache for hooks that compare raw damage/metric directly
  let cachedRawScoreMap: Map<string, number> | null = null;
  const getRawScoreMap = (): Map<string, number> => {
    if (!rules.metric.applyHandicap) return scoreMap;
    if (!cachedRawScoreMap) {
      cachedRawScoreMap = computeMetricScores(stats, playersById, {
        ...rules.metric,
        applyHandicap: false,
      });
    }
    return cachedRawScoreMap;
  };

  for (const hook of effectiveHooks) {
    if (!statsPlayerSet.has(hook.playerAId) || !statsPlayerSet.has(hook.playerBId)) {
      continue;
    }
    const entry = hookEntryMap.get(hook.id);
    const enabled = entry ? entry.enabled : hook.active;
    if (!enabled) continue;

    let hookScoreMap = scoreMap;
    let hookDirection = rules.metric.rankDirection;
    const needsCustomMetric =
      hook.metric !== 'inherit' && hook.metric !== rules.metric.metricType;
    const ignoreHandicap = Boolean(hook.ignoreHandicap);
    if (needsCustomMetric) {
      hookScoreMap = computeMetricScores(stats, playersById, {
        ...rules.metric,
        metricType: hook.metric as Exclude<typeof hook.metric, 'inherit'>,
        applyHandicap: ignoreHandicap ? false : rules.metric.applyHandicap,
      });
      hookDirection = hook.metric === 'deaths_most' ? 'lower_wins' : 'higher_wins';
    } else if (ignoreHandicap && rules.metric.applyHandicap) {
      hookScoreMap = getRawScoreMap();
    }

    const scoreA = hookScoreMap.get(hook.playerAId) ?? 0;
    const scoreB = hookScoreMap.get(hook.playerBId) ?? 0;
    const scoreRatioA = normalizeHookRatio(hook.scoreRatioA);
    const scoreRatioB = normalizeHookRatio(hook.scoreRatioB);
    const payoutRatioA = normalizeHookRatio(hook.payoutRatioA);
    const payoutRatioB = normalizeHookRatio(hook.payoutRatioB);

    const exactWeightedA = scoreA * scoreRatioA;
    const exactWeightedB = scoreB * scoreRatioB;
    const weightedScoreA = Math.round(exactWeightedA * 100) / 100;
    const weightedScoreB = Math.round(exactWeightedB * 100) / 100;
    // Exact integer-hundredths cross-product avoids IEEE 754 drift (e.g. 1.15 * 10000)
    const intRatioA = Math.round(scoreRatioA * 100);
    const intRatioB = Math.round(scoreRatioB * 100);

    let winnerId: string | 'draw' = 'draw';
    if (entry && entry.overrideWinner !== 'auto') {
      winnerId = entry.overrideWinner;
    } else {
      const cmp = compareMetricScore(
        scoreA * intRatioA,
        scoreB * intRatioB,
        hookDirection
      );
      if (cmp > 0) winnerId = hook.playerAId;
      else if (cmp < 0) winnerId = hook.playerBId;
    }

    const baseStake = Math.max(0, Math.round(hook.stakeCents));
    // Payout ratio A : B means A puts up payoutRatioA shares vs B puts up payoutRatioB shares:
    // If A wins, B pays A round(baseStake * payoutRatioB); if B wins, A pays B round(baseStake * payoutRatioA).
    const payoutCents =
      winnerId === hook.playerAId
        ? Math.round(baseStake * payoutRatioB)
        : winnerId === hook.playerBId
        ? Math.round(baseStake * payoutRatioA)
        : 0;

    const hasScoreRatio = scoreRatioA !== 1 || scoreRatioB !== 1;
    const hasPayoutRatio = payoutRatioA !== 1 || payoutRatioB !== 1;
    const effectiveMetric = needsCustomMetric ? hook.metric : rules.metric.metricType;
    const rawBasisLabel =
      effectiveMetric === 'damage' ? '原始伤害直比(不含个人系数)' : '原始指标直比(不含个人系数)';
    const noteParts: string[] = [];
    if (ignoreHandicap && rules.metric.applyHandicap) {
      noteParts.push(rawBasisLabel);
    }
    if (hasScoreRatio) {
      const needRatio =
        scoreRatioB > scoreRatioA
          ? `A需超B的${formatHookRatioNum(scoreRatioB / scoreRatioA)}倍`
          : `B需超A的${formatHookRatioNum(scoreRatioA / scoreRatioB)}倍`;
      noteParts.push(
        `伤害比 ${formatHookRatioLabel(scoreRatioA, scoreRatioB)} (${needRatio} · ${Math.round(scoreA)}×${formatHookRatioNum(scoreRatioA)}=${Math.round(weightedScoreA)} vs ${Math.round(scoreB)}×${formatHookRatioNum(scoreRatioB)}=${Math.round(weightedScoreB)})`
      );
    }
    if (hasPayoutRatio) {
      noteParts.push(
        `系数比 ${formatHookRatioLabel(payoutRatioA, payoutRatioB)} (A胜收${formatHookRatioNum(payoutRatioB)}份/B胜收${formatHookRatioNum(payoutRatioA)}份)`
      );
    }
    const formulaNote = noteParts.length > 0 ? noteParts.join(' · ') : undefined;

    persistentHookResults.push({
      hookId: hook.id,
      playerAId: hook.playerAId,
      playerBId: hook.playerBId,
      winnerId,
      stakeCents: baseStake,
      scoreA,
      scoreB,
      settled: winnerId !== 'draw' && payoutCents > 0,
      scoreRatioA,
      scoreRatioB,
      weightedScoreA,
      weightedScoreB,
      payoutRatioA,
      payoutRatioB,
      payoutCents,
      formulaNote,
    });

    if (winnerId !== 'draw' && payoutCents > 0) {
      const loserId =
        winnerId === hook.playerAId ? hook.playerBId : hook.playerAId;
      const ratioTag = hasScoreRatio || hasPayoutRatio
        ? `[${hasScoreRatio ? `伤害${formatHookRatioLabel(scoreRatioA, scoreRatioB)}` : ''}${hasScoreRatio && hasPayoutRatio ? '/' : ''}${hasPayoutRatio ? `系数${formatHookRatioLabel(payoutRatioA, payoutRatioB)}` : ''}]`
        : '';
      transfers.push({
        fromPlayerId: loserId,
        toPlayerId: winnerId,
        amountCents: payoutCents,
        category: 'persistent_hook',
        note: `宿敌把挂${ratioTag}${hook.note ? `(${hook.note})` : ''}`,
      });
    }
  }

  // =========================================================
  // 3. AD-HOC HOOKS (临挂 / 单挂 / 1v4 / Solo)
  // =========================================================
  for (const adhoc of input.adhocHooks) {
    const baseStake = Math.max(0, Math.round(adhoc.stakePerOpponentCents));
    if (baseStake <= 0 || !adhoc.challengerId) continue;
    const adhocIgnoreHandicap = Boolean(adhoc.ignoreHandicap);
    const adhocScoreMap =
      adhocIgnoreHandicap && rules.metric.applyHandicap
        ? getRawScoreMap()
        : scoreMap;
    const challengerScore = adhocScoreMap.get(adhoc.challengerId) ?? 0;
    const srA = normalizeHookRatio(adhoc.scoreRatioA);
    const srB = normalizeHookRatio(adhoc.scoreRatioB);
    const prA = normalizeHookRatio(adhoc.payoutRatioA);
    const prB = normalizeHookRatio(adhoc.payoutRatioB);
    const ratioNoteParts: string[] = [];
    if (adhocIgnoreHandicap && rules.metric.applyHandicap) {
      ratioNoteParts.push(rules.metric.metricType === 'damage' ? '原始伤害' : '原始指标');
    }
    if (srA !== 1 || srB !== 1) {
      ratioNoteParts.push(`伤害${formatHookRatioLabel(srA, srB)}`);
    }
    if (prA !== 1 || prB !== 1) {
      ratioNoteParts.push(`系数${formatHookRatioLabel(prA, prB)}`);
    }
    const ratioNote = ratioNoteParts.join(' ');

    for (const oppId of adhoc.opponentIds) {
      if (!oppId || oppId === adhoc.challengerId) continue;
      let outcome: 'challenger_win' | 'challenger_lose' | 'draw' = 'draw';
      if (adhoc.resolution === 'manual_challenger_win') {
        outcome = 'challenger_win';
      } else if (adhoc.resolution === 'manual_challenger_lose') {
        outcome = 'challenger_lose';
      } else if (adhoc.resolution === 'metric') {
        const oppScore = adhocScoreMap.get(oppId) ?? 0;
        const cmp = compareMetricScore(
          challengerScore * Math.round(srA * 100),
          oppScore * Math.round(srB * 100),
          rules.metric.rankDirection
        );
        if (cmp > 0) outcome = 'challenger_win';
        else if (cmp < 0) outcome = 'challenger_lose';
      }

      if (outcome === 'challenger_win') {
        const payout = Math.round(baseStake * prB);
        if (payout > 0) {
          transfers.push({
            fromPlayerId: oppId,
            toPlayerId: adhoc.challengerId,
            amountCents: payout,
            category: 'adhoc_hook',
            note: `临挂(${adhoc.label || '单局单挑'}${ratioNote ? ` · ${ratioNote}` : ''})`,
          });
        }
      } else if (outcome === 'challenger_lose') {
        const payout = Math.round(baseStake * prA);
        if (payout > 0) {
          transfers.push({
            fromPlayerId: adhoc.challengerId,
            toPlayerId: oppId,
            amountCents: payout,
            category: 'adhoc_hook',
            note: `临挂(${adhoc.label || '单局单挑'}${ratioNote ? ` · ${ratioNote}` : ''})`,
          });
        }
      }
    }
  }

  // =========================================================
  // 4. DAMAGE DIGIT TEN-SUM (5位数伤害凑十)
  // =========================================================
  const niuniuParticipants =
    rules.niuniu.participantIds && rules.niuniu.participantIds.length > 0
      ? stats.filter((s) => rules.niuniu.participantIds!.includes(s.playerId))
      : stats;
  const niuniuSettled = settleNiuNiu(
    niuniuParticipants.map((s) => ({ playerId: s.playerId, rawDamage: s.damage })),
    rules.niuniu
  );
  transfers.push(...niuniuSettled.transfers);

  // =========================================================
  // 5. DAMAGE LAST-3 DIGITS (伤害末三位比拼)
  // =========================================================
  const jinhuaParticipants =
    rules.jinhua.participantIds && rules.jinhua.participantIds.length > 0
      ? stats.filter((s) => rules.jinhua.participantIds!.includes(s.playerId))
      : stats;
  const jinhuaSettled = settleJinhua(
    jinhuaParticipants.map((s) => ({ playerId: s.playerId, rawDamage: s.damage })),
    rules.jinhua
  );
  transfers.push(...jinhuaSettled.transfers);

  // =========================================================
  // 6. DAMAGE DIFFERENCE SCORING (伤害差额换算)
  // =========================================================
  if (
    rules.damageDiff.enabled &&
    rules.damageDiff.stepDamage > 0 &&
    rules.damageDiff.ratePerStepCents > 0
  ) {
    const diffParticipants =
      rules.damageDiff.participantIds &&
      rules.damageDiff.participantIds.length > 0
        ? stats.filter((s) =>
            rules.damageDiff.participantIds!.includes(s.playerId)
          )
        : stats;

    if (diffParticipants.length >= 2) {
      const computeDiffTransfer = (dmgHigh: number, dmgLow: number): number => {
        const diff = Math.max(0, dmgHigh - dmgLow);
        const steps = Math.floor(diff / rules.damageDiff.stepDamage);
        let amt = Math.round(steps * rules.damageDiff.ratePerStepCents);
        if (rules.damageDiff.capCents > 0) {
          amt = Math.min(amt, Math.round(rules.damageDiff.capCents));
        }
        return amt;
      };

      if (rules.damageDiff.mode === 'last_vs_first') {
        const sortedByDmg = [...diffParticipants].sort(
          (a, b) => b.damage - a.damage
        );
        const top = sortedByDmg[0];
        const bot = sortedByDmg[sortedByDmg.length - 1];
        const amt = computeDiffTransfer(top.damage, bot.damage);
        if (amt > 0 && top.playerId !== bot.playerId) {
          transfers.push({
            fromPlayerId: bot.playerId,
            toPlayerId: top.playerId,
            amountCents: amt,
            category: 'damage_diff',
            note: `伤害差额换算(差${Math.round(top.damage - bot.damage)})`,
          });
        }
      } else {
        for (let i = 0; i < diffParticipants.length; i++) {
          for (let j = i + 1; j < diffParticipants.length; j++) {
            const a = diffParticipants[i];
            const b = diffParticipants[j];
            if (a.damage === b.damage) continue;
            const high = a.damage > b.damage ? a : b;
            const low = a.damage > b.damage ? b : a;
            const amt = computeDiffTransfer(high.damage, low.damage);
            if (amt > 0) {
              transfers.push({
                fromPlayerId: low.playerId,
                toPlayerId: high.playerId,
                amountCents: amt,
                category: 'damage_diff',
                note: `伤害差额两两换算(差${Math.round(high.damage - low.damage)})`,
              });
            }
          }
        }
      }
    }
  }

  // =========================================================
  // 7. PENTAKILL HIGHLIGHTS (五杀高光加分)
  // =========================================================
  const pentaBounty = Math.max(
    0,
    Math.round(rules.pentakill.bountyPerTeammateCents)
  );
  if (pentaBounty > 0) {
    for (const s of stats) {
      const count = Math.max(0, Math.floor(s.pentakills || 0));
      if (count <= 0) continue;
      const amountPerOther = count * pentaBounty;
      for (const other of stats) {
        if (other.playerId === s.playerId) continue;
        transfers.push({
          fromPlayerId: other.playerId,
          toPlayerId: s.playerId,
          amountCents: amountPerOther,
          category: 'pentakill',
          note: count > 1 ? `五杀高光加分×${count}` : '五杀高光加分',
        });
      }
    }
  }

  // =========================================================
  // 8. BONUS / HEXTECH DISCIPLINE FINES / MANUAL ENTRIES
  // =========================================================
  for (const item of input.bonusFines) {
    const amt = Math.max(0, Math.round(item.amountPerPersonCents));
    if (amt <= 0 || !item.actorId) continue;

    if (item.pattern === 'direct') {
      const targetId = item.targetIds[0];
      if (targetId && targetId !== item.actorId) {
        transfers.push({
          fromPlayerId: item.actorId,
          toPlayerId: targetId,
          amountCents: amt,
          category: 'bonus_fine',
          note: item.label || '定向加扣分/手动补记',
        });
      }
    } else {
      const targets =
        item.targetIds.length > 0
          ? item.targetIds.filter((id) => id !== item.actorId)
          : stats
              .map((s) => s.playerId)
              .filter((id) => id !== item.actorId);

      for (const tId of targets) {
        if (item.pattern === 'one_pays_others') {
          transfers.push({
            fromPlayerId: item.actorId,
            toPlayerId: tId,
            amountCents: amt,
            category: 'bonus_fine',
            note: item.label || '规则扣分事件',
          });
        } else {
          transfers.push({
            fromPlayerId: tId,
            toPlayerId: item.actorId,
            amountCents: amt,
            category: 'bonus_fine',
            note: item.label || '单局高光加分',
          });
        }
      }
    }
  }

  // =========================================================
  // 9. SPECTATOR INTERACTION BONUS (观战互动加分)
  // =========================================================
  for (const bet of input.sideBets) {
    const amt = Math.max(0, Math.round(bet.amountCents));
    if (
      amt <= 0 ||
      !bet.fromPlayerId ||
      !bet.toPlayerId ||
      bet.fromPlayerId === bet.toPlayerId
    ) {
      continue;
    }
    transfers.push({
      fromPlayerId: bet.fromPlayerId,
      toPlayerId: bet.toPlayerId,
      amountCents: amt,
      category: 'side_bet',
      note: `观战互动${bet.label ? `(${bet.label})` : ''}`,
    });
  }

  // =========================================================
  // 10. AGGREGATE BREAKDOWNS & VERIFY ZERO-SUM INVARIANT
  // =========================================================
  const involvedIds = new Set<string>(stats.map((s) => s.playerId));
  for (const t of transfers) {
    involvedIds.add(t.fromPlayerId);
    involvedIds.add(t.toPlayerId);
  }

  const breakdownMap = new Map<string, RoundBreakdownByPlayer>();
  for (const pid of involvedIds) {
    breakdownMap.set(pid, {
      playerId: pid,
      effectiveScore: scoreMap.get(pid) ?? 0,
      rank: rankByPlayerId.get(pid) ?? 0,
      mainCents: 0,
      persistentHookCents: 0,
      adhocHookCents: 0,
      niuniuCents: 0,
      jinhuaCents: 0,
      damageDiffCents: 0,
      pentakillCents: 0,
      bonusFineCents: 0,
      sideBetCents: 0,
      totalCents: 0,
    });
  }

  const addDelta = (
    pid: string,
    category: LedgerTransfer['category'],
    delta: number
  ) => {
    const b = breakdownMap.get(pid)!;
    switch (category) {
      case 'main':
        b.mainCents += delta;
        break;
      case 'persistent_hook':
        b.persistentHookCents += delta;
        break;
      case 'adhoc_hook':
        b.adhocHookCents += delta;
        break;
      case 'niuniu':
        b.niuniuCents += delta;
        break;
      case 'jinhua':
        b.jinhuaCents += delta;
        break;
      case 'damage_diff':
        b.damageDiffCents += delta;
        break;
      case 'pentakill':
        b.pentakillCents += delta;
        break;
      case 'bonus_fine':
        b.bonusFineCents += delta;
        break;
      case 'side_bet':
        b.sideBetCents += delta;
        break;
    }
    b.totalCents += delta;
  };

  for (const t of transfers) {
    const safeAmt = Math.round(t.amountCents);
    if (safeAmt <= 0 || t.fromPlayerId === t.toPlayerId) continue;
    addDelta(t.fromPlayerId, t.category, -safeAmt);
    addDelta(t.toPlayerId, t.category, +safeAmt);
  }

  const playerBreakdowns = [...breakdownMap.values()].sort((a, b) => {
    if (a.rank > 0 && b.rank > 0) return a.rank - b.rank;
    if (a.rank > 0) return -1;
    if (b.rank > 0) return 1;
    return b.totalCents - a.totalCents;
  });

  const zeroSumCheckCents = playerBreakdowns.reduce(
    (acc, b) => acc + b.totalCents,
    0
  );

  return {
    transfers,
    playerBreakdowns,
    mainAppliedMultiplier,
    mainAppliedReasons,
    luckySplits,
    niuniuResults: niuniuSettled.results,
    jinhuaResults: jinhuaSettled.results,
    persistentHookResults,
    team212Summary,
    dual212Summary,
    zeroSumCheckCents,
  };
}
