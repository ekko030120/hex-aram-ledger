import {
  PersistentHook,
  Player,
  Room,
  SettlementPayment,
} from './types';

export interface PlayerLedgerSummary {
  playerId: string;
  name: string;
  role: Player['role'];
  active: boolean;
  seat: number;
  avatarColor: string;
  /** Historical total P&L across all non-void rounds */
  gameNetCents: number;
  /** Total paid out via mid-game/partial SettlementPayments */
  settledOutCents: number;
  /** Total received via mid-game/partial SettlementPayments */
  settledInCents: number;
  /** Remaining unsettled balance = gameNetCents + settledOutCents - settledInCents */
  unsettledCents: number;
  roundsPlayed: number;
  firstPlaceCount: number;
  lastPlaceCount: number;
  pentakills: number;
  totalDamage: number;
  avgDamage: number;
  totalMainCents: number;
  totalHookCents: number;
  totalSideCents: number;
}

export interface PersistentHookStats {
  hook: PersistentHook;
  winsA: number;
  winsB: number;
  draws: number;
  /** Positive means A is ahead of B (B paid A net) */
  netAtoBCents: number;
  roundsSettled: number;
}

export interface RoomLedgerSummary {
  players: PlayerLedgerSummary[];
  hookStats: PersistentHookStats[];
  totalRounds: number;
  validRounds: number;
  voidedRounds: number;
  totalGameVolumeCents: number;
  gameNetZeroSumCents: number;
  unsettledZeroSumCents: number;
}

export function computeRoomLedger(room: Room): RoomLedgerSummary {
  const map = new Map<string, PlayerLedgerSummary>();

  for (const p of room.players) {
    map.set(p.id, {
      playerId: p.id,
      name: p.name,
      role: p.role,
      active: p.active,
      seat: p.seat,
      avatarColor: p.avatarColor,
      gameNetCents: 0,
      settledOutCents: 0,
      settledInCents: 0,
      unsettledCents: 0,
      roundsPlayed: 0,
      firstPlaceCount: 0,
      lastPlaceCount: 0,
      pentakills: 0,
      totalDamage: 0,
      avgDamage: 0,
      totalMainCents: 0,
      totalHookCents: 0,
      totalSideCents: 0,
    });
  }

  const ensureEntry = (playerId: string): PlayerLedgerSummary => {
    let entry = map.get(playerId);
    if (!entry) {
      entry = {
        playerId,
        name: `玩家(${playerId.slice(0, 4)})`,
        role: 'player',
        active: false,
        seat: 99,
        avatarColor: '#64748b',
        gameNetCents: 0,
        settledOutCents: 0,
        settledInCents: 0,
        unsettledCents: 0,
        roundsPlayed: 0,
        firstPlaceCount: 0,
        lastPlaceCount: 0,
        pentakills: 0,
        totalDamage: 0,
        avgDamage: 0,
        totalMainCents: 0,
        totalHookCents: 0,
        totalSideCents: 0,
      };
      map.set(playerId, entry);
    }
    return entry;
  };

  const canonicalPairKey = (a: string, b: string) =>
    a < b ? `${a}::${b}` : `${b}::${a}`;

  const hookStatsMap = new Map<string, PersistentHookStats>();
  const currentHookById = new Map<string, PersistentHook>();
  for (const h of room.persistentHooks) {
    currentHookById.set(h.id, h);
    const key = `${h.id}::${canonicalPairKey(h.playerAId, h.playerBId)}`;
    hookStatsMap.set(key, {
      hook: h,
      winsA: 0,
      winsB: 0,
      draws: 0,
      netAtoBCents: 0,
      roundsSettled: 0,
    });
  }

  let validRounds = 0;
  let voidedRounds = 0;
  let totalGameVolumeCents = 0;

  for (const round of room.rounds) {
    if (round.voidScope === 'all') {
      voidedRounds++;
      continue;
    }
    validRounds++;

    const statsById = new Map(round.playerStats.map((s) => [s.playerId, s]));
    const maxRank = Math.max(
      0,
      ...round.result.playerBreakdowns.map((b) => b.rank)
    );

    for (const b of round.result.playerBreakdowns) {
      const entry = ensureEntry(b.playerId);
      entry.gameNetCents += b.totalCents;
      entry.totalMainCents += b.mainCents;
      entry.totalHookCents += b.persistentHookCents + b.adhocHookCents;
      entry.totalSideCents +=
        b.niuniuCents +
        b.jinhuaCents +
        b.damageDiffCents +
        b.pentakillCents +
        b.bonusFineCents +
        b.sideBetCents;

      if (b.totalCents > 0) {
        totalGameVolumeCents += b.totalCents;
      }

      const pStat = statsById.get(b.playerId);
      if (pStat) {
        entry.roundsPlayed++;
        entry.pentakills += Math.max(0, Math.floor(pStat.pentakills || 0));
        entry.totalDamage += Math.max(0, pStat.damage || 0);
        // Only count 1st / last place finishes when the main pot was actually active and not voided
        if (round.voidScope === 'none' && round.ruleSnapshot.main.mode !== 'none') {
          if (b.rank === 1) entry.firstPlaceCount++;
          if (maxRank > 1 && b.rank === maxRank) entry.lastPlaceCount++;
        }
      }
    }

    for (const hr of round.result.persistentHookResults) {
      const hrPairKey = canonicalPairKey(hr.playerAId, hr.playerBId);
      const exactKey = `${hr.hookId}::${hrPairKey}`;
      let hs = hookStatsMap.get(exactKey);
      if (!hs) {
        // Also match if hookId matches a current hook with the same canonical pair (even after A<->B swap)
        const cur = currentHookById.get(hr.hookId);
        if (cur && canonicalPairKey(cur.playerAId, cur.playerBId) === hrPairKey) {
          hs = hookStatsMap.get(`${cur.id}::${hrPairKey}`);
        }
      }
      if (!hs) {
        // Preserve historical H2H stats even if the hook was deleted or its opponents were edited later
        const snapHook = round.ruleSnapshot.persistentHooksSnapshot?.find(
          (sh) =>
            sh.id === hr.hookId &&
            canonicalPairKey(sh.playerAId, sh.playerBId) === hrPairKey
        );
        hs = {
          hook: snapHook
            ? { ...snapHook, active: false }
            : {
                id: hr.hookId,
                playerAId: hr.playerAId,
                playerBId: hr.playerBId,
                stakeCents: hr.stakeCents,
                metric: 'inherit',
                active: false,
                createdAt: round.createdAt,
                note: '已归档历史把挂',
                scoreRatioA: hr.scoreRatioA,
                scoreRatioB: hr.scoreRatioB,
                payoutRatioA: hr.payoutRatioA,
                payoutRatioB: hr.payoutRatioB,
              },
          winsA: 0,
          winsB: 0,
          draws: 0,
          netAtoBCents: 0,
          roundsSettled: 0,
        };
        hookStatsMap.set(exactKey, hs);
      }
      hs.roundsSettled++;
      const actualPayout = hr.payoutCents ?? hr.stakeCents;
      // Always compare winnerId against hs.hook.playerAId / playerBId (NOT hr.playerAId!)
      // so clicking "⇄对调" NEVER inverts historical wins or net money to the wrong player!
      if (hr.winnerId === hs.hook.playerAId) {
        hs.winsA++;
        hs.netAtoBCents += actualPayout;
      } else if (hr.winnerId === hs.hook.playerBId) {
        hs.winsB++;
        hs.netAtoBCents -= actualPayout;
      } else {
        hs.draws++;
      }
    }
  }

  // Apply SettlementPayments (mid-game checkouts or partial payments)
  for (const pay of room.settlementPayments) {
    const amt = Math.max(0, Math.round(pay.amountCents));
    if (amt <= 0 || pay.fromPlayerId === pay.toPlayerId) continue;
    const fromEntry = ensureEntry(pay.fromPlayerId);
    const toEntry = ensureEntry(pay.toPlayerId);
    fromEntry.settledOutCents += amt;
    toEntry.settledInCents += amt;
  }

  const players: PlayerLedgerSummary[] = [];
  let gameNetZeroSumCents = 0;
  let unsettledZeroSumCents = 0;

  for (const entry of map.values()) {
    entry.unsettledCents =
      entry.gameNetCents + entry.settledOutCents - entry.settledInCents;
    entry.avgDamage =
      entry.roundsPlayed > 0
        ? Math.round(entry.totalDamage / entry.roundsPlayed)
        : 0;
    gameNetZeroSumCents += entry.gameNetCents;
    unsettledZeroSumCents += entry.unsettledCents;
    players.push(entry);
  }

  players.sort((a, b) => {
    if (b.gameNetCents !== a.gameNetCents) return b.gameNetCents - a.gameNetCents;
    return a.seat - b.seat;
  });

  return {
    players,
    hookStats: [...hookStatsMap.values()],
    totalRounds: room.rounds.length,
    validRounds,
    voidedRounds,
    totalGameVolumeCents,
    gameNetZeroSumCents,
    unsettledZeroSumCents,
  };
}

export interface OptimalTransfer {
  fromPlayerId: string;
  toPlayerId: string;
  amountCents: number;
}

export interface OptimalSettlementPlan {
  transfers: OptimalTransfer[];
  algorithm: 'exact_bitmask_dp' | 'pair_cancel_greedy';
  nonZeroPlayers: number;
  zeroSumSubsetsFound: number;
  naiveUpperBound: number;
}

function greedySettleGroup(
  items: Array<{ playerId: string; balance: number }>
): OptimalTransfer[] {
  const debtors = items
    .filter((x) => x.balance < 0)
    .map((x) => ({ playerId: x.playerId, rem: -x.balance }))
    .sort((a, b) => b.rem - a.rem);
  const creditors = items
    .filter((x) => x.balance > 0)
    .map((x) => ({ playerId: x.playerId, rem: x.balance }))
    .sort((a, b) => b.rem - a.rem);

  const transfers: OptimalTransfer[] = [];
  let di = 0;
  let ci = 0;
  while (di < debtors.length && ci < creditors.length) {
    const d = debtors[di];
    const c = creditors[ci];
    const amt = Math.min(d.rem, c.rem);
    if (amt > 0) {
      transfers.push({
        fromPlayerId: d.playerId,
        toPlayerId: c.playerId,
        amountCents: amt,
      });
    }
    d.rem -= amt;
    c.rem -= amt;
    if (d.rem === 0) di++;
    if (c.rem === 0) ci++;
  }
  return transfers;
}

/**
 * Computes the minimum number of transfers required to clear all non-zero balances.
 * - For M <= 14 non-zero players: Exact Bitmask DP partitioning into the maximum number k
 *   of disjoint zero-sum subsets, producing the mathematically proven global optimum (M - k) transfers.
 * - For M > 14 non-zero players: Exact 1-to-1 pair cancellation followed by largest-first greedy matching.
 */
export function solveMinimalTransfers(
  balanceByPlayerId: Record<string, number>
): OptimalSettlementPlan {
  const items = Object.entries(balanceByPlayerId)
    .map(([playerId, bal]) => ({ playerId, balance: Math.round(bal) }))
    .filter((x) => x.balance !== 0);

  const M = items.length;
  if (M <= 1) {
    return {
      transfers: [],
      algorithm: 'exact_bitmask_dp',
      nonZeroPlayers: M,
      zeroSumSubsetsFound: 0,
      naiveUpperBound: 0,
    };
  }

  const totalSum = items.reduce((acc, x) => acc + x.balance, 0);
  if (totalSum !== 0) {
    throw new Error(
      `Cannot solve minimal transfers: balances are not zero-sum (sum=${totalSum})`
    );
  }

  const naiveUpperBound = M - 1;

  if (M <= 14) {
    const totalMasks = 1 << M;
    // Float64Array stores exact integers up to 2^53 - 1 (safe for huge streamer amounts in cents)
    const subsetSum = new Float64Array(totalMasks);

    for (let mask = 1; mask < totalMasks; mask++) {
      const lsb = mask & -mask;
      const bitIndex = 31 - Math.clz32(lsb);
      subsetSum[mask] = subsetSum[mask ^ lsb] + items[bitIndex].balance;
    }

    const dp = new Int16Array(totalMasks);
    const splitChoice = new Int32Array(totalMasks);

    for (let mask = 1; mask < totalMasks; mask++) {
      if (subsetSum[mask] !== 0) continue;

      dp[mask] = 1;
      splitChoice[mask] = mask;

      const lsb = mask & -mask;
      const rest = mask ^ lsb;

      // Enumerate proper non-empty submasks of `rest` so `sub = lsb | subRest` is a proper submask of `mask`
      for (let subRest = (rest - 1) & rest; subRest > 0; subRest = (subRest - 1) & rest) {
        const sub = lsb | subRest;
        if (subsetSum[sub] === 0) {
          const other = mask ^ sub;
          const cand = dp[sub] + dp[other];
          if (cand > dp[mask]) {
            dp[mask] = cand;
            splitChoice[mask] = sub;
          }
        }
      }
    }

    const fullMask = totalMasks - 1;
    const atomicMasks: number[] = [];

    const extractAtoms = (mask: number) => {
      if (mask === 0) return;
      const choice = splitChoice[mask];
      if (choice === mask || choice === 0) {
        atomicMasks.push(mask);
      } else {
        extractAtoms(choice);
        extractAtoms(mask ^ choice);
      }
    };
    extractAtoms(fullMask);

    const transfers: OptimalTransfer[] = [];
    for (const atom of atomicMasks) {
      const group: Array<{ playerId: string; balance: number }> = [];
      for (let i = 0; i < M; i++) {
        if ((atom & (1 << i)) !== 0) {
          group.push(items[i]);
        }
      }
      transfers.push(...greedySettleGroup(group));
    }

    return {
      transfers,
      algorithm: 'exact_bitmask_dp',
      nonZeroPlayers: M,
      zeroSumSubsetsFound: atomicMasks.length,
      naiveUpperBound,
    };
  }

  // Fallback for M > 14: Exact 1-to-1 pair cancellation + greedy
  const transfers: OptimalTransfer[] = [];
  const used = new Set<number>();

  // Step 1: exact 1-to-1 cancellation
  for (let i = 0; i < M; i++) {
    if (used.has(i) || items[i].balance >= 0) continue;
    for (let j = 0; j < M; j++) {
      if (used.has(j) || items[j].balance <= 0) continue;
      if (items[i].balance + items[j].balance === 0) {
        transfers.push({
          fromPlayerId: items[i].playerId,
          toPlayerId: items[j].playerId,
          amountCents: items[j].balance,
        });
        used.add(i);
        used.add(j);
        break;
      }
    }
  }

  // Step 2: greedy on remaining
  const remaining = items.filter((_, idx) => !used.has(idx));
  transfers.push(...greedySettleGroup(remaining));

  return {
    transfers,
    algorithm: 'pair_cancel_greedy',
    nonZeroPlayers: M,
    zeroSumSubsetsFound: M - transfers.length,
    naiveUpperBound,
  };
}

/**
 * Generates SettlementPayment record(s) to clear a player's unsettled balance to 0 when leaving mid-game.
 * - If `proxyPlayerId` is provided: single settlement transfer between the departing player and the proxy/host.
 * - Otherwise: automatically settles against opposite-sign counterparties (preferring exact matches, then largest).
 */
export function buildMidGameCheckoutPayments(
  room: Room,
  checkoutPlayerId: string,
  options?: {
    proxyPlayerId?: string;
    note?: string;
    idPrefix?: string;
  }
): SettlementPayment[] {
  const ledger = computeRoomLedger(room);
  const target = ledger.players.find((p) => p.playerId === checkoutPlayerId);
  if (!target || target.unsettledCents === 0) {
    return [];
  }

  const now = new Date().toISOString();
  const idPrefix = options?.idPrefix ?? `pay_${Date.now()}`;
  const noteBase = options?.note || `${target.name} 中途下桌清分`;
  const balance = target.unsettledCents;

  if (options?.proxyPlayerId && options.proxyPlayerId !== checkoutPlayerId) {
    const absAmt = Math.abs(balance);
    return [
      {
        id: `${idPrefix}_0`,
        createdAt: now,
        fromPlayerId: balance < 0 ? checkoutPlayerId : options.proxyPlayerId,
        toPlayerId: balance < 0 ? options.proxyPlayerId : checkoutPlayerId,
        amountCents: absAmt,
        note: noteBase,
        checkoutPlayerId,
      },
    ];
  }

  // Auto-match against opposite-sign counterparties
  const counterparties = ledger.players
    .filter((p) => p.playerId !== checkoutPlayerId)
    .filter((p) => (balance < 0 ? p.unsettledCents > 0 : p.unsettledCents < 0))
    .map((p) => ({
      playerId: p.playerId,
      avail: Math.abs(p.unsettledCents),
    }))
    .sort((a, b) => {
      // Prefer exact match first, then largest magnitude
      const absBal = Math.abs(balance);
      if (a.avail === absBal && b.avail !== absBal) return -1;
      if (b.avail === absBal && a.avail !== absBal) return 1;
      return b.avail - a.avail;
    });

  const payments: SettlementPayment[] = [];
  let rem = Math.abs(balance);
  let idx = 0;

  for (const cp of counterparties) {
    if (rem <= 0) break;
    const amt = Math.min(rem, cp.avail);
    if (amt > 0) {
      payments.push({
        id: `${idPrefix}_${idx++}`,
        createdAt: now,
        fromPlayerId: balance < 0 ? checkoutPlayerId : cp.playerId,
        toPlayerId: balance < 0 ? cp.playerId : checkoutPlayerId,
        amountCents: amt,
        note: noteBase,
        checkoutPlayerId,
      });
      rem -= amt;
    }
  }

  return payments;
}
