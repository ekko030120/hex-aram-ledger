import { describe, expect, it } from 'vitest';
import {
  createSeededRng,
  decomposeRanch,
  formatRanch,
  fromCents,
  splitEvenCents,
  splitLuckyRedPacketCents,
  toCents,
} from '../currency';
import { createDemoRoom } from '../demoData';
import {
  exportAppStateJson,
  generateWeChatReport,
  parseAndValidateImportJson,
} from '../export';
import { compareJinhua, evaluateJinhua, settleJinhua } from '../jinhua';
import {
  compareNiuNiuEvaluations,
  evaluateFiveDigits,
  evaluatePlayerNiuNiu,
  settleNiuNiu,
} from '../niuniu';
import { calculateRoundSettlement } from '../roundEngine';
import { createDefaultRules } from '../rulesData';
import { computeMetricScores, rankRoundPlayers } from '../scoring';
import {
  buildMidGameCheckoutPayments,
  computeRoomLedger,
  solveMinimalTransfers,
} from '../settlement';
import {
  AMOUNT_SCALE,
  DEFAULT_NIUNIU_MULTIPLIERS,
  DEFAULT_UNIT_PRESETS,
  PersistentHook,
  Player,
  RoundInput,
  RoundPlayerStats,
  RuleSnapshot,
} from '../types';

function makePlayers(count: number): Player[] {
  return Array.from({ length: count }, (_, i) => ({
    id: `p${i + 1}`,
    name: `玩家${i + 1}`,
    seat: i + 1,
    role: 'player',
    active: true,
    avatarColor: '#f59e0b',
    handicapMultiplier: 1,
    handicapBonus: 0,
  }));
}

function makeStats(
  damages: number[],
  overrides?: Partial<RoundPlayerStats>[]
): RoundPlayerStats[] {
  return damages.map((dmg, idx) => ({
    playerId: `p${idx + 1}`,
    damage: dmg,
    damageTaken: 20000,
    gold: 12000,
    kills: 8,
    deaths: 8,
    assists: 12,
    healing: 1000,
    heartsteelStacks: 100,
    customScore: 0,
    pentakills: 0,
    forcedBottom: false,
    ...(overrides?.[idx] ?? {}),
  }));
}

function makeRuleSnapshot(
  patch?: (r: RuleSnapshot) => void
): RuleSnapshot {
  const preset = DEFAULT_UNIT_PRESETS[0]; // streamer: 100/1000/10000
  const base: RuleSnapshot = {
    ...createDefaultRules(100 * AMOUNT_SCALE),
    unitPresetSnapshot: preset,
  };
  patch?.(base);
  return base;
}

describe('currency & virtual lucky red packets', () => {
  it('converts integer cents accurately without float drift', () => {
    expect(toCents(19.99)).toBe(1999);
    expect(fromCents(1999)).toBe(19.99);
    expect(toCents(0.1) + toCents(0.2)).toBe(toCents(0.3));
  });

  it('decomposes ranch units accurately for streamer and friend presets', () => {
    const streamer = DEFAULT_UNIT_PRESETS[0]; // 100 / 1000 / 10000
    expect(formatRanch(toCents(-1300), streamer, { withEmoji: false })).toBe(
      '-1羊 3鸡'
    );
    expect(
      formatRanch(toCents(12550), streamer, { showSign: true, withEmoji: false })
    ).toBe('+1牛 2羊 5鸡 50馒头');

    const friends1510 = DEFAULT_UNIT_PRESETS[2]; // 10 / 50 / 100
    const decomp = decomposeRanch(toCents(170), friends1510);
    expect(decomp.parts.map((p) => `${p.count}${p.unit.name}`)).toEqual([
      '1牛',
      '1羊',
      '2鸡',
    ]);
    expect(decomp.remainderCents).toBe(0);
  });

  it('splits even cents strictly zero-sum', () => {
    expect(splitEvenCents(10000, 3)).toEqual([3334, 3333, 3333]);
    expect(splitEvenCents(10000, 3).reduce((a, b) => a + b, 0)).toBe(10000);
    expect(splitEvenCents(0, 4)).toEqual([0, 0, 0, 0]);
    expect(splitEvenCents(500, 0)).toEqual([]);
  });

  it('splits virtual lucky red packets strictly zero-sum across 200 seeds and edge cases', () => {
    for (let seed = 1; seed <= 200; seed++) {
      const total = 10000 + seed * 17;
      const shares = splitLuckyRedPacketCents(total, 4, createSeededRng(seed));
      expect(shares).toHaveLength(4);
      expect(shares.every((s) => Number.isInteger(s) && s >= 1)).toBe(true);
      expect(shares.reduce((a, b) => a + b, 0)).toBe(total);
    }

    // Reproducibility with same seed
    const run1 = splitLuckyRedPacketCents(40000, 4, createSeededRng(999));
    const run2 = splitLuckyRedPacketCents(40000, 4, createSeededRng(999));
    expect(run1).toEqual(run2);

    // Edge case: totalCents < count
    const tiny = splitLuckyRedPacketCents(2, 5, createSeededRng(42));
    expect(tiny).toHaveLength(5);
    expect(tiny.reduce((a, b) => a + b, 0)).toBe(2);
    expect(tiny.every((s) => s >= 0 && s <= 1)).toBe(true);

    // Edge case: count === 1 and total === 0
    expect(splitLuckyRedPacketCents(1234, 1)).toEqual([1234]);
    expect(splitLuckyRedPacketCents(0, 4)).toEqual([0, 0, 0, 0]);
  });
});

describe('5-digit NiuNiu engine edge cases', () => {
  it('identifies 21111 as five_small_bomb (神龙炸弹) in both zero modes', () => {
    const poker = evaluateFiveDigits('21111', 'poker_ten', DEFAULT_NIUNIU_MULTIPLIERS);
    expect(poker.rankKey).toBe('five_small_bomb');
    expect(poker.multiplier).toBe(15);

    const pure = evaluateFiveDigits('21111', 'pure_zero', DEFAULT_NIUNIU_MULTIPLIERS);
    expect(pure.rankKey).toBe('five_small_bomb');
  });

  it('identifies 11111 as five_of_a_kind + five small flag', () => {
    const res = evaluateFiveDigits('11111', 'poker_ten', DEFAULT_NIUNIU_MULTIPLIERS);
    expect(res.rankKey).toBe('five_of_a_kind');
    expect(res.isFiveSmallAndFiveKind).toBe(true);
  });

  it('distinguishes 0=10 (poker_ten) vs 0=0 (pure_zero) for five_small and straights', () => {
    const pokerZero = evaluateFiveDigits('01231', 'poker_ten', DEFAULT_NIUNIU_MULTIPLIERS);
    expect(pokerZero.rankKey).not.toBe('five_small_niu');

    const pureZero = evaluateFiveDigits('01231', 'pure_zero', DEFAULT_NIUNIU_MULTIPLIERS);
    expect(pureZero.rankKey).toBe('five_small_niu');

    // 67890 straight in poker_ten (6-7-8-9-10), not in pure_zero
    expect(
      evaluateFiveDigits('67890', 'poker_ten', DEFAULT_NIUNIU_MULTIPLIERS).rankKey
    ).toBe('straight_niu');
    expect(
      evaluateFiveDigits('67890', 'pure_zero', DEFAULT_NIUNIU_MULTIPLIERS).rankKey
    ).not.toBe('straight_niu');

    // 01234 straight in pure_zero (and wait: sum = 10 & all <=4 => five_small_niu outranks straight_niu!)
    expect(
      evaluateFiveDigits('01234', 'pure_zero', DEFAULT_NIUNIU_MULTIPLIERS).rankKey
    ).toBe('five_small_niu');
    // 12345 is straight (sum=15 > 10, max=5 > 4) in both modes
    expect(
      evaluateFiveDigits('12345', 'poker_ten', DEFAULT_NIUNIU_MULTIPLIERS).rankKey
    ).toBe('straight_niu');
  });

  it('enumerates all C(n,5) subsequences for 6/7-digit damages in best_5 mode', () => {
    // 7 digits: 9821111 -> C(7,5) = 21 candidates, unique subset includes 21111 -> five_small_bomb!
    const eval7 = evaluatePlayerNiuNiu('p1', 9821111, {
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'poker_ten',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    });
    expect(eval7.result.chosenDigits).toBe('21111');
    expect(eval7.result.rankKey).toBe('five_small_bomb');

    // Compare first_5 on 9821111 -> 98211 (not five_small_bomb)
    const evalFirst = evaluatePlayerNiuNiu('p1', 9821111, {
      digitMode: 'first_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'poker_ten',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    });
    expect(evalFirst.result.chosenDigits).toBe('98211');
    expect(evalFirst.result.rankKey).toBe('niu_1'); // 9+1+... actually 8+2=10? wait 8+1+1=10 -> 9+2=11 -> niu_1!

    // 4-digit handling: pad_zero vs no_niu
    const padPure = evaluatePlayerNiuNiu('p1', 1111, {
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'pure_zero',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    });
    expect(padPure.result.chosenDigits).toBe('01111');
    expect(padPure.result.rankKey).toBe('five_small_bomb');

    const padPoker = evaluatePlayerNiuNiu('p1', 1111, {
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'poker_ten',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    });
    expect(padPoker.result.rankKey).toBe('bomb_niu');

    const noNiuShort = evaluatePlayerNiuNiu('p1', 1111, {
      digitMode: 'best_5',
      shortDigitPolicy: 'no_niu',
      zeroMode: 'poker_ten',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    });
    expect(noNiuShort.result.rankKey).toBe('no_niu');
  });

  it('respects tie-breaker switches and settles zero-sum across all 3 topologies', () => {
    const a = evaluatePlayerNiuNiu('p1', 55091, {
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'poker_ten',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    }); // 5+5+0=10, 9+1=10 -> niu_niu
    const b = evaluatePlayerNiuNiu('p2', 46082, {
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'poker_ten',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    }); // 4+6+0=10, 8+2=10 -> niu_niu
    expect(a.result.rankKey).toBe('niu_niu');
    expect(b.result.rankKey).toBe('niu_niu');
    expect(compareNiuNiuEvaluations(a, b, 'draw')).toBe(0);
    expect(compareNiuNiuEvaluations(a, b, 'max_digit')).toBeGreaterThan(0); // 10,9 vs 10,8
    expect(compareNiuNiuEvaluations(a, b, 'total_damage')).toBeGreaterThan(0);

    for (const topology of ['round_robin', 'banker', 'winner_takes_all'] as const) {
      const settled = settleNiuNiu(
        [
          { playerId: 'p1', rawDamage: 21111 },
          { playerId: 'p2', rawDamage: 55091 },
          { playerId: 'p3', rawDamage: 12347 },
        ],
        {
          enabled: true,
          baseStakeCents: 10000,
          digitMode: 'best_5',
          shortDigitPolicy: 'pad_zero',
          zeroMode: 'poker_ten',
          tieBreaker: 'max_digit',
          topology,
          bankerPlayerId: 'p2',
          multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
        }
      );
      const net = new Map<string, number>();
      for (const t of settled.transfers) {
        net.set(t.fromPlayerId, (net.get(t.fromPlayerId) ?? 0) - t.amountCents);
        net.set(t.toPlayerId, (net.get(t.toPlayerId) ?? 0) + t.amountCents);
      }
      const sum = [...net.values()].reduce((acc, v) => acc + v, 0);
      expect(sum).toBe(0);
      expect(settled.transfers.length).toBeGreaterThan(0);
    }
  });
});

describe('Jinhua evaluator', () => {
  it('ranks leopard > straight > pair > high_card accurately', () => {
    const mult = { high_card: 1, pair: 2, straight: 3, leopard: 5 };
    expect(evaluateJinhua('p1', 12888, 'poker_ten', mult).result.rankKey).toBe('leopard');
    expect(evaluateJinhua('p2', 45890, 'poker_ten', mult).result.rankKey).toBe('straight');
    expect(evaluateJinhua('p3', 45012, 'pure_zero', mult).result.rankKey).toBe('straight');
    expect(evaluateJinhua('p4', 12331, 'poker_ten', mult).result.rankKey).toBe('pair');
    expect(evaluateJinhua('p5', 12941, 'poker_ten', mult).result.rankKey).toBe('high_card');

    const settled = settleJinhua(
      [
        { playerId: 'p1', rawDamage: 12331 }, // pair 3s
        { playerId: 'p2', rawDamage: 12229 }, // pair 2s
      ],
      {
        enabled: true,
        baseStakeCents: 5000,
        zeroMode: 'poker_ten',
        topology: 'round_robin',
        multipliers: mult,
      }
    );
    expect(settled.transfers).toHaveLength(1);
    expect(settled.transfers[0].toPlayerId).toBe('p1');
    expect(settled.transfers[0].amountCents).toBe(10000);
  });
});

describe('scoring formulas & exemptions', () => {
  it('handles OP score safely on all-zero stats without NaN and clamps [0, 10]', () => {
    const players = makePlayers(3);
    const pMap = new Map(players.map((p) => [p.id, p]));
    const zeroStats = makeStats([0, 0, 0], [
      { damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0 },
      { damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0 },
      { damageTaken: 0, gold: 0, kills: 0, deaths: 0, assists: 0 },
    ]);
    const scores = computeMetricScores(zeroStats, pMap, {
      metricType: 'op_score',
      rankDirection: 'higher_wins',
      applyHandicap: false,
      killPenaltyPerKill: 0,
    });
    for (const val of scores.values()) {
      expect(Number.isFinite(val)).toBe(true);
      expect(val).toBeGreaterThanOrEqual(0);
      expect(val).toBeLessThanOrEqual(10);
    }
  });

  it('exempts pentakill achiever from bottom rank when enabled', () => {
    const players = makePlayers(4);
    const pMap = new Map(players.map((p) => [p.id, p]));
    const stats = makeStats([50000, 40000, 30000, 15000], [
      {},
      {},
      {},
      { pentakills: 1 }, // lowest damage, but got pentakill!
    ]);
    const scores = computeMetricScores(stats, pMap, {
      metricType: 'damage',
      rankDirection: 'higher_wins',
      applyHandicap: false,
      killPenaltyPerKill: 0,
    });
    const ranked = rankRoundPlayers(stats, scores, 'higher_wins', true);
    expect(ranked[ranked.length - 1].playerId).toBe('p3'); // p3 becomes bottom instead of p4!
    // Crucial: p4 must only escape last place (become 3rd), NOT vault into 1st place!
    expect(ranked.map((r) => r.playerId)).toEqual(['p1', 'p2', 'p4', 'p3']);

    // Multiple consecutive exempt players at bottom: demote worst non-exempt (p2) without vaulting past p1
    const statsTwoExempt = makeStats([50000, 40000, 20000, 15000], [
      {},
      {},
      { pentakills: 1 },
      { pentakills: 1 },
    ]);
    const scoresTwo = computeMetricScores(statsTwoExempt, pMap, {
      metricType: 'damage',
      rankDirection: 'higher_wins',
      applyHandicap: false,
      killPenaltyPerKill: 0,
    });
    const rankedTwo = rankRoundPlayers(statsTwoExempt, scoresTwo, 'higher_wins', true);
    expect(rankedTwo.map((r) => r.playerId)).toEqual(['p1', 'p3', 'p4', 'p2']);

    // All players exempt: keep original score order cleanly
    const statsAllExempt = makeStats([50000, 40000], [{ pentakills: 1 }, { pentakills: 1 }]);
    const scoresAll = computeMetricScores(statsAllExempt, pMap, {
      metricType: 'damage',
      rankDirection: 'higher_wins',
      applyHandicap: false,
      killPenaltyPerKill: 0,
    });
    expect(
      rankRoundPlayers(statsAllExempt, scoresAll, 'higher_wins', true).map((r) => r.playerId)
    ).toEqual(['p1', 'p2']);
  });
});

describe('round engine across all main modes & side pots', () => {
  it('settles 212 mode with 3F solo x2 score and 2x financial stake/reward', () => {
    const players = makePlayers(5);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'mode_212';
      r.main.baseStakeCents = 40000; // teamTransfer = 400 (duo=200 each, 3F solo=400!)
      r.metric.metricType = 'classic_composite'; // dmg + taken/2; solo x2 = dmg*2 + taken
    });

    // Team A (1+2F): (30000+10000) + (32000+10000) = 82000
    // Team B (3F solo): (45000+10000)*2 = 110000 -> HIGHEST!
    // Team C (4+5F): (20000+10000) + (22000+10000) = 62000 -> LOWEST!
    const input: RoundInput = {
      id: 'r212',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win',
      variantTags: [],
      note: '',
      voidScope: 'none',
      luckySeed: 1,
      ruleSnapshot: rules,
      playerStats: makeStats([30000, 32000, 45000, 20000, 22000], [
        { team212: 'A', damageTaken: 20000 },
        { team212: 'A', damageTaken: 20000 },
        { team212: 'B', damageTaken: 20000 },
        { team212: 'C', damageTaken: 20000 },
        { team212: 'C', damageTaken: 20000 },
      ]),
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };

    const res = calculateRoundSettlement(input, players, []);
    expect(res.zeroSumCheckCents).toBe(0);

    const byId = new Map(res.playerBreakdowns.map((b) => [b.playerId, b.totalCents]));
    expect(byId.get('p3')).toBe(40000); // 3F solo wins FULL 400!
    expect(byId.get('p1')).toBe(0); // middle team A breaks even
    expect(byId.get('p2')).toBe(0);
    expect(byId.get('p4')).toBe(-20000); // Team C duo each pay HALF (200)
    expect(byId.get('p5')).toBe(-20000);
  });

  it('voids 212 main pot when top/bottom teams tie and mode212VoidOnTie is true', () => {
    const players = makePlayers(5);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'mode_212';
      r.main.baseStakeCents = 40000;
      r.main.mode212VoidOnTie = true;
    });
    const input: RoundInput = {
      id: 'r212_tie',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win',
      variantTags: [],
      note: '',
      voidScope: 'none',
      luckySeed: 1,
      ruleSnapshot: rules,
      // A=60000, B=30000*2=60000 (top tie!), C=40000
      playerStats: makeStats([30000, 30000, 30000, 20000, 20000], [
        { team212: 'A' },
        { team212: 'A' },
        { team212: 'B' },
        { team212: 'C' },
        { team212: 'C' },
      ]),
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };
    const res = calculateRoundSettlement(input, players, []);
    expect(res.transfers).toHaveLength(0);
    expect(res.zeroSumCheckCents).toBe(0);
  });

  it('settles persistent hooks even when voidScope is main_only', () => {
    const players = makePlayers(5);
    const hooks: PersistentHook[] = [
      {
        id: 'h1',
        playerAId: 'p1',
        playerBId: 'p2',
        stakeCents: 15000,
        metric: 'damage',
        active: true,
        createdAt: new Date().toISOString(),
      },
    ];
    const input: RoundInput = {
      id: 'r_main_void',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'loss',
      variantTags: [],
      note: '',
      voidScope: 'main_only',
      voidReason: '怨恨锁链',
      luckySeed: 1,
      ruleSnapshot: makeRuleSnapshot(),
      playerStats: makeStats([50000, 30000, 40000, 35000, 10000]),
      persistentHookEntries: [{ hookId: 'h1', enabled: true, overrideWinner: 'auto' }],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };
    const res = calculateRoundSettlement(input, players, hooks);
    expect(res.zeroSumCheckCents).toBe(0);
    const byId = new Map(res.playerBreakdowns.map((b) => [b.playerId, b]));
    expect(byId.get('p5')!.mainCents).toBe(0); // main pot voided!
    expect(byId.get('p1')!.persistentHookCents).toBe(15000); // hook settled!
    expect(byId.get('p2')!.persistentHookCents).toBe(-15000);
  });

  it('settles 10p Escort the Prince solely by Prince scores with optional prince double stake', () => {
    const players = makePlayers(10);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'custom_10p';
      r.main.custom10pVariant = 'escort_prince';
      r.main.baseStakeCents = 10000;
      r.main.princeDoubleStake = true;
    });
    // Blue team has lower total team damage, EXCEPT Blue Prince (p1) beats Red Prince (p6)!
    const input: RoundInput = {
      id: 'r_prince',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win',
      variantTags: ['护送王子'],
      note: '',
      voidScope: 'none',
      luckySeed: 1,
      ruleSnapshot: rules,
      playerStats: makeStats(
        [55000, 10000, 10000, 10000, 10000, 48000, 40000, 40000, 40000, 40000],
        [
          { team10p: 'blue', isPrince: true },
          { team10p: 'blue' },
          { team10p: 'blue' },
          { team10p: 'blue' },
          { team10p: 'blue' },
          { team10p: 'red', isPrince: true },
          { team10p: 'red' },
          { team10p: 'red' },
          { team10p: 'red' },
          { team10p: 'red' },
        ]
      ),
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };

    const res = calculateRoundSettlement(input, players, []);
    expect(res.zeroSumCheckCents).toBe(0);
    const byId = new Map(res.playerBreakdowns.map((b) => [b.playerId, b.totalCents]));
    expect(byId.get('p1')).toBe(20000); // Blue prince wins 2x!
    expect(byId.get('p2')).toBe(10000);
    expect(byId.get('p6')).toBe(-20000); // Red prince loses 2x!
    expect(byId.get('p7')).toBe(-10000);
  });

  it('settles grab_2 keep3_paired, keep3_pool_lucky, keep3_double_last, and full_ladder zero-sum', () => {
    const players = makePlayers(5);
    for (const variant of [
      'keep3_paired',
      'keep3_pool_equal',
      'keep3_pool_lucky',
      'keep3_double_last',
      'full_ladder',
    ] as const) {
      const rules = makeRuleSnapshot((r) => {
        r.main.mode = 'grab_2';
        r.main.grab2Variant = variant;
        r.main.baseStakeCents = 10000;
      });
      const res = calculateRoundSettlement(
        {
          id: `r_${variant}`,
          roundNumber: 1,
          createdAt: new Date().toISOString(),
          matchOutcome: 'win',
          variantTags: [],
          note: '',
          voidScope: 'none',
          luckySeed: 777,
          ruleSnapshot: rules,
          playerStats: makeStats([50000, 40000, 30000, 20000, 10000]),
          persistentHookEntries: [],
          adhocHooks: [],
          bonusFines: [],
          sideBets: [],
        },
        players,
        []
      );
      expect(res.zeroSumCheckCents).toBe(0);
      const byId = new Map(res.playerBreakdowns.map((b) => [b.playerId, b.totalCents]));
      // In all 5-player variants above, 3rd place (p3) breaks even = 0!
      expect(byId.get('p3')).toBe(0);
      if (variant === 'keep3_double_last' || variant === 'full_ladder') {
        expect(byId.get('p1')).toBe(20000);
        expect(byId.get('p5')).toBe(-20000);
      }
    }
  });

  it('settles head_tail (1收2跑3出 / 首尾对决) and winner_takes_all (三人场 2、3→1) with strict tie voiding', () => {
    const players3 = makePlayers(3);
    const run = (
      variant: 'head_tail' | 'winner_takes_all' | 'keep3_paired',
      damages: number[],
      count = damages.length
    ) => {
      const players = count === 3 ? players3 : makePlayers(count);
      const rules = makeRuleSnapshot((r) => {
        r.main.mode = 'grab_2';
        r.main.grab2Variant = variant;
        r.main.baseStakeCents = 10000;
      });
      return calculateRoundSettlement(
        {
          id: `r_${variant}_${count}`,
          roundNumber: 1,
          createdAt: new Date().toISOString(),
          matchOutcome: 'win',
          variantTags: [],
          note: '',
          voidScope: 'none',
          luckySeed: 42,
          ruleSnapshot: rules,
          playerStats: makeStats(damages),
          persistentHookEntries: [],
          adhocHooks: [],
          bonusFines: [],
          sideBets: [],
        },
        players,
        []
      );
    };

    // 3p head_tail (1收2跑3出): +1, 0, -1
    const r3ht = run('head_tail', [40000, 25000, 10000]);
    expect(r3ht.zeroSumCheckCents).toBe(0);
    expect(r3ht.playerBreakdowns.map((b) => b.totalCents)).toEqual([10000, 0, -10000]);

    // 5p head_tail (首尾对决): +1, 0, 0, 0, -1
    const r5ht = run('head_tail', [50000, 40000, 30000, 20000, 10000], 5);
    expect(r5ht.zeroSumCheckCents).toBe(0);
    expect(r5ht.playerBreakdowns.map((b) => b.totalCents)).toEqual([10000, 0, 0, 0, -10000]);

    // 3p winner_takes_all (2、3给1): +2, -1, -1
    const r3wta = run('winner_takes_all', [40000, 25000, 10000]);
    expect(r3wta.zeroSumCheckCents).toBe(0);
    expect(r3wta.playerBreakdowns.map((b) => b.totalCents)).toEqual([20000, -10000, -10000]);

    // 4p winner_takes_all: +3, -1, -1, -1
    const r4wta = run('winner_takes_all', [40000, 30000, 20000, 10000], 4);
    expect(r4wta.zeroSumCheckCents).toBe(0);
    expect(r4wta.playerBreakdowns.map((b) => b.totalCents)).toEqual([30000, -10000, -10000, -10000]);

    // Tie checks:
    // head_tail top tie & bottom tie both void
    expect(run('head_tail', [40000, 40000, 10000]).transfers).toHaveLength(0);
    expect(run('head_tail', [40000, 10000, 10000]).transfers).toHaveLength(0);
    // head_tail middle tie (4p) stays valid
    expect(run('head_tail', [40000, 25000, 25000, 10000], 4).playerBreakdowns.map((b) => b.totalCents)).toEqual([
      10000, 0, 0, -10000,
    ]);
    // winner_takes_all top tie voids, bottom tie (#2==#3) stays valid
    expect(run('winner_takes_all', [40000, 40000, 10000]).transfers).toHaveLength(0);
    expect(run('winner_takes_all', [40000, 20000, 20000]).playerBreakdowns.map((b) => b.totalCents)).toEqual([
      20000, -10000, -10000,
    ]);
    // 3p keep3_paired fallback also voids ties instead of arbitrary playerId tiebreak (BUG #3 fix)
    expect(run('keep3_paired', [40000, 40000, 10000]).transfers).toHaveLength(0);
    expect(run('keep3_paired', [40000, 10000, 10000]).transfers).toHaveLength(0);

    // Pentakill exemptFromBottom splices non-exempt players past exempt players; tie detection must
    // still scan across the full ranked list rather than only adjacent indices.
    const runCustom = (
      variant: 'head_tail' | 'winner_takes_all' | 'keep3_paired',
      damages: number[],
      opts: {
        pentakillIdx?: number;
        forcedBottomIdxs?: number[];
        lossMultiplier?: number;
        matchOutcome?: 'win' | 'loss';
        gapCrit?: boolean;
      } = {}
    ) => {
      const players = makePlayers(damages.length);
      const stats = makeStats(damages);
      if (opts.pentakillIdx !== undefined) {
        stats[opts.pentakillIdx].pentakills = 1;
      }
      for (const idx of opts.forcedBottomIdxs ?? []) {
        stats[idx].forcedBottom = true;
      }
      const rules = makeRuleSnapshot((r) => {
        r.main.mode = 'grab_2';
        r.main.grab2Variant = variant;
        r.main.baseStakeCents = 10000;
        r.pentakill.exemptFromBottom = opts.pentakillIdx !== undefined;
        if (opts.lossMultiplier) {
          r.winLoss.enabled = true;
          r.winLoss.lossMultiplier = opts.lossMultiplier;
        }
        if (opts.gapCrit) {
          r.damageGapCrit.enabled = true;
          r.damageGapCrit.halfOfFirstEnabled = true;
          r.damageGapCrit.ratioThreshold = 0.5;
          r.damageGapCrit.multiplier = 2;
        }
      });
      return calculateRoundSettlement(
        {
          id: `r_custom_${variant}`,
          roundNumber: 1,
          createdAt: new Date().toISOString(),
          matchOutcome: opts.matchOutcome ?? 'win',
          variantTags: [],
          note: '',
          voidScope: 'none',
          luckySeed: 7,
          ruleSnapshot: rules,
          playerStats: stats,
          persistentHookEntries: [],
          adhocHooks: [],
          bonusFines: [],
          sideBets: [],
        },
        players,
        []
      );
    };

    // 3p [20k, 20k, 10k(pentakill)]: P1 & P2 tied at 20k -> MAIN pot MUST void in head_tail, winner_takes_all, keep3_paired
    const mainOf = (res: ReturnType<typeof runCustom>) =>
      res.transfers.filter((t) => t.category === 'main');
    expect(mainOf(runCustom('head_tail', [20000, 20000, 10000], { pentakillIdx: 2 }))).toHaveLength(0);
    expect(mainOf(runCustom('winner_takes_all', [20000, 20000, 10000], { pentakillIdx: 2 }))).toHaveLength(0);
    expect(mainOf(runCustom('keep3_paired', [20000, 20000, 10000], { pentakillIdx: 2 }))).toHaveLength(0);

    // 4p [40k, 20k, 20k, 10k(pentakill)]: P2 & P3 tied for worst non-exempt -> head_tail MAIN pot MUST void
    expect(mainOf(runCustom('head_tail', [40000, 20000, 20000, 10000], { pentakillIdx: 3 }))).toHaveLength(0);
    // Same 4p under winner_takes_all: unique #1 (40k) still collects from all 3
    expect(
      runCustom('winner_takes_all', [40000, 20000, 20000, 10000], { pentakillIdx: 3 }).playerBreakdowns.map(
        (b) => b.mainCents
      )
    ).toEqual([30000, -10000, -10000, -10000]);

    // 3p [20k, 10k, 10k(pentakill)]: P3 escapes bottom cleanly -> P2 pays P1 in main pot
    const rExemptValid = runCustom('head_tail', [20000, 10000, 10000], { pentakillIdx: 2 });
    expect(rExemptValid.zeroSumCheckCents).toBe(0);
    expect(
      Object.fromEntries(rExemptValid.playerBreakdowns.map((b) => [b.playerId, b.mainCents]))
    ).toEqual({ p1: 10000, p2: -10000, p3: 0 });

    // Multi-forcedBottom in head_tail: P2 & P3 both forcedBottom -> co-split effectiveStake to P1 (no tie-void escape)
    const rMultiFB = runCustom('head_tail', [40000, 20000, 20000], { forcedBottomIdxs: [1, 2] });
    expect(rMultiFB.zeroSumCheckCents).toBe(0);
    expect(rMultiFB.playerBreakdowns.map((b) => b.totalCents)).toEqual([10000, -5000, -5000]);

    // All players forcedBottom -> voids cleanly in both head_tail and winner_takes_all
    expect(runCustom('head_tail', [40000, 25000, 10000], { forcedBottomIdxs: [0, 1, 2] }).transfers).toHaveLength(0);
    expect(runCustom('winner_takes_all', [40000, 25000, 10000], { forcedBottomIdxs: [0, 1, 2] }).transfers).toHaveLength(
      0
    );

    // Combined lossMultiplier (2x) + damageGapCrit (2x -> 4x total) with winner_takes_all (3p)
    const rMult = runCustom('winner_takes_all', [40000, 25000, 10000], {
      lossMultiplier: 2,
      matchOutcome: 'loss',
      gapCrit: true,
    });
    expect(rMult.zeroSumCheckCents).toBe(0);
    expect(rMult.mainAppliedMultiplier).toBe(4);
    expect(rMult.playerBreakdowns.map((b) => b.totalCents)).toEqual([80000, -40000, -40000]);
  });
});

describe('Bitmask DP minimal transfers & mid-game checkout', () => {
  function verifyTransfersClearBalances(
    balances: Record<string, number>,
    transfers: Array<{ fromPlayerId: string; toPlayerId: string; amountCents: number }>
  ) {
    const remaining = { ...balances };
    for (const t of transfers) {
      expect(t.amountCents).toBeGreaterThan(0);
      expect(Number.isInteger(t.amountCents)).toBe(true);
      remaining[t.fromPlayerId] = (remaining[t.fromPlayerId] ?? 0) + t.amountCents;
      remaining[t.toPlayerId] = (remaining[t.toPlayerId] ?? 0) - t.amountCents;
    }
    for (const bal of Object.values(remaining)) {
      expect(bal).toBe(0);
    }
  }

  it('strictly beats naive greedy via Bitmask DP on adversarial 6-player zero-sum partition', () => {
    // {A:-600, D:+300, E:+300} (2 transfers) + {B:-500, C:-400, F:+900} (2 transfers) = 4 transfers!
    // Naive greedy (matching -600 with +900) produces 5 transfers.
    const balances = {
      A: -600,
      B: -500,
      C: -400,
      D: 300,
      E: 300,
      F: 900,
    };
    const plan = solveMinimalTransfers(balances);
    expect(plan.algorithm).toBe('exact_bitmask_dp');
    expect(plan.zeroSumSubsetsFound).toBe(2);
    expect(plan.transfers).toHaveLength(4);
    verifyTransfersClearBalances(balances, plan.transfers);
  });

  it('solves 14-player Bitmask DP quickly and accurately', () => {
    // 7 disjoint pairs of exact cancels => optimal is 7 transfers!
    const balances: Record<string, number> = {};
    for (let i = 1; i <= 7; i++) {
      balances[`d${i}`] = -i * 10000;
      balances[`c${i}`] = i * 10000;
    }
    const start = Date.now();
    const plan = solveMinimalTransfers(balances);
    const elapsed = Date.now() - start;
    expect(plan.algorithm).toBe('exact_bitmask_dp');
    expect(plan.transfers).toHaveLength(7);
    expect(elapsed).toBeLessThan(2000);
    verifyTransfersClearBalances(balances, plan.transfers);
  });

  it('falls back cleanly to pair-cancel + greedy when M > 14', () => {
    const balances: Record<string, number> = {};
    let sum = 0;
    for (let i = 1; i <= 15; i++) {
      const val = i % 2 === 0 ? i * 500 : -i * 400;
      balances[`u${i}`] = val;
      sum += val;
    }
    balances['u16'] = -sum;
    const plan = solveMinimalTransfers(balances);
    expect(plan.algorithm).toBe('pair_cancel_greedy');
    verifyTransfersClearBalances(balances, plan.transfers);
  });

  it('executes mid-game checkout without disturbing historical P&L or zero-sum invariant', () => {
    const room = createDemoRoom();
    const before = computeRoomLedger(room);
    expect(before.gameNetZeroSumCents).toBe(0);
    expect(before.unsettledZeroSumCents).toBe(0);

    // Pick a player with non-zero balance to check out mid-game
    const departing = before.players.find((p) => p.unsettledCents !== 0)!;
    const origGameNet = departing.gameNetCents;

    const checkoutPayments = buildMidGameCheckoutPayments(room, departing.playerId);
    expect(checkoutPayments.length).toBeGreaterThan(0);

    room.settlementPayments.push(...checkoutPayments);
    const pObj = room.players.find((p) => p.id === departing.playerId)!;
    pObj.active = false;

    const after = computeRoomLedger(room);
    expect(after.gameNetZeroSumCents).toBe(0);
    expect(after.unsettledZeroSumCents).toBe(0);

    const afterDeparting = after.players.find(
      (p) => p.playerId === departing.playerId
    )!;
    expect(afterDeparting.unsettledCents).toBe(0); // completely cleared!
    expect(afterDeparting.gameNetCents).toBe(origGameNet); // historical score preserved!

    // Optimal final settlement transfers must NOT involve departing player at all!
    const balMap: Record<string, number> = {};
    for (const p of after.players) balMap[p.playerId] = p.unsettledCents;
    const plan = solveMinimalTransfers(balMap);
    for (const t of plan.transfers) {
      expect(t.fromPlayerId).not.toBe(departing.playerId);
      expect(t.toPlayerId).not.toBe(departing.playerId);
    }
    verifyTransfersClearBalances(balMap, plan.transfers);
  });
});

describe('demo room, WeChat report, and JSON import/export', () => {
  it('validates demo room zero-sum, exports WeChat report & round-trips JSON safely', () => {
    const room = createDemoRoom();
    const ledger = computeRoomLedger(room);
    expect(ledger.totalRounds).toBe(4);
    expect(ledger.gameNetZeroSumCents).toBe(0);
    expect(ledger.unsettledZeroSumCents).toBe(0);

    // Verify demo round 1 hit 21111 five_small_bomb
    const r1Niu = room.rounds[0].result.niuniuResults.find(
      (r) => r.playerId === 'demo_p3'
    );
    expect(r1Niu?.rankKey).toBe('five_small_bomb');

    // Verify WeChat report generation
    const report = generateWeChatReport(room, 'both');
    expect(report).toContain(room.name);
    expect(report).toContain('散场清分方案');

    // Verify JSON export + import roundtrip
    const json = exportAppStateJson({
      schemaVersion: 1,
      activeRoomId: room.id,
      displayMode: 'both',
      rooms: [room],
    });
    const imported = parseAndValidateImportJson(json);
    expect(imported.ok).toBe(true);

    // Reject malformed JSON
    expect(parseAndValidateImportJson('{bad json').ok).toBe(false);
    expect(parseAndValidateImportJson('{"schemaVersion":99,"rooms":[]}').ok).toBe(false);
  });
});

describe('additional edge cases & adversarial checks', () => {
  it('treats 0 damage in NiuNiu and Jinhua as no_niu / no-hand rather than 00000/000 leopard', () => {
    const niuZero = evaluatePlayerNiuNiu('p1', 0, {
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'pure_zero',
      multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
    });
    expect(niuZero.result.rankKey).toBe('no_niu');
    expect(niuZero.result.multiplier).toBe(1);

    const jinhuaZero = evaluateJinhua('p1', 0, 'pure_zero', {
      high_card: 1,
      pair: 2,
      straight: 3,
      leopard: 5,
    });
    expect(jinhuaZero.result.rankKey).toBe('high_card');
    expect(jinhuaZero.result.rankOrder).toBe(-1);
  });

  it('handles grab_1 win/loss multiplier, extra grab, damage gap crit, and tie split_losers', () => {
    const players = makePlayers(5);
    // Test lossMultiplier x2 + damageGapCrit x2 (< 10000) => effective 4x!
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'grab_1';
      r.main.baseStakeCents = 10000;
      r.winLoss.enabled = true;
      r.winLoss.lossMultiplier = 2;
      r.damageGapCrit.enabled = true;
      r.damageGapCrit.minDamageThreshold = 10000;
      r.damageGapCrit.multiplier = 2;
    });
    const res = calculateRoundSettlement(
      {
        id: 'r_crit',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'loss',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rules,
        playerStats: makeStats([50000, 40000, 30000, 20000, 8000]),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      },
      players,
      []
    );
    expect(res.zeroSumCheckCents).toBe(0);
    expect(res.mainAppliedMultiplier).toBe(4);
    const byId = new Map(res.playerBreakdowns.map((b) => [b.playerId, b.totalCents]));
    expect(byId.get('p1')).toBe(40000);
    expect(byId.get('p5')).toBe(-160000);

    // Test grab_1 tie split_losers
    const rulesTie = makeRuleSnapshot((r) => {
      r.main.mode = 'grab_1';
      r.main.baseStakeCents = 10000;
      r.main.grab1TiePolicy = 'split_losers';
    });
    const resTie = calculateRoundSettlement(
      {
        id: 'r_tie_split',
        roundNumber: 2,
        createdAt: new Date().toISOString(),
        matchOutcome: 'win',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rulesTie,
        playerStats: makeStats([50000, 40000, 30000, 15000, 15000]),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      },
      players,
      []
    );
    expect(resTie.zeroSumCheckCents).toBe(0);
    const byTie = new Map(resTie.playerBreakdowns.map((b) => [b.playerId, b.totalCents]));
    expect(byTie.get('p1')).toBe(10000);
    expect(byTie.get('p4')).toBe(-15000);
    expect(byTie.get('p5')).toBe(-15000);
  });

  it('voids grab_2 cleanly when all players have identical score (e.g. all 0)', () => {
    const players = makePlayers(5);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'grab_2';
      r.main.grab2Variant = 'keep3_paired';
      r.main.baseStakeCents = 10000;
    });
    const res = calculateRoundSettlement(
      {
        id: 'r_all_zero',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'win',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rules,
        playerStats: makeStats([0, 0, 0, 0, 0]),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      },
      players,
      []
    );
    expect(res.transfers).toHaveLength(0);
    expect(res.zeroSumCheckCents).toBe(0);
  });

  it('settles vote_culprit (undercover caught & escaped), dual_212, 1v4 adhoc, damageDiff with cap, and multi-pentakill', () => {
    const players = makePlayers(5);
    // Undercover escaped: 4 innocents each pay undercover 10000
    const rulesUc = makeRuleSnapshot((r) => {
      r.main.mode = 'vote_culprit';
      r.main.voteUndercoverMode = true;
      r.main.undercoverCaught = false;
      r.main.baseStakeCents = 10000;
      r.damageDiff.enabled = true;
      r.damageDiff.stepDamage = 1000;
      r.damageDiff.ratePerStepCents = 500;
      r.damageDiff.capCents = 5000;
      r.damageDiff.mode = 'last_vs_first';
      r.pentakill.bountyPerTeammateCents = 2500;
    });
    const res = calculateRoundSettlement(
      {
        id: 'r_combo',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'loss',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rulesUc,
        playerStats: makeStats([60000, 40000, 30000, 20000, 10000], [
          { pentakills: 2 },
          { isUndercover: true },
          {},
          {},
          {},
        ]),
        persistentHookEntries: [],
        adhocHooks: [
          {
            id: 'ah1',
            label: '1v4',
            challengerId: 'p1',
            opponentIds: ['p2', 'p3', 'p4', 'p5'],
            stakePerOpponentCents: 2000,
            resolution: 'metric',
          },
        ],
        bonusFines: [
          {
            id: 'bf1',
            category: 'manual',
            label: '抢五杀罚款',
            pattern: 'direct',
            actorId: 'p3',
            targetIds: ['p1'],
            amountPerPersonCents: 3000,
          },
        ],
        sideBets: [],
      },
      players,
      []
    );
    expect(res.zeroSumCheckCents).toBe(0);
    const byId = new Map(res.playerBreakdowns.map((b) => [b.playerId, b]));
    // p2 (undercover escaped) gets +40000 main
    expect(byId.get('p2')!.mainCents).toBe(40000);
    // p1 gets 2 pentakills * 2500 * 4 teammates = +20000 pentakill
    expect(byId.get('p1')!.pentakillCents).toBe(20000);
    // p1 gets +5000 capped damage diff from p5
    expect(byId.get('p1')!.damageDiffCents).toBe(5000);
    expect(byId.get('p5')!.damageDiffCents).toBe(-5000);
    // p1 wins 1v4 adhoc against 4 opponents = +8000
    expect(byId.get('p1')!.adhocHookCents).toBe(8000);
    // p3 -> p1 manual 3000
    expect(byId.get('p1')!.bonusFineCents).toBe(3000);
    expect(byId.get('p3')!.bonusFineCents).toBe(-3000);

    // Test 10p dual_212
    const p10 = makePlayers(10);
    const rulesDual = makeRuleSnapshot((r) => {
      r.main.mode = 'custom_10p';
      r.main.custom10pVariant = 'dual_212';
      r.main.baseStakeCents = 20000;
    });
    const resDual = calculateRoundSettlement(
      {
        id: 'r_dual212',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'custom',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rulesDual,
        playerStats: makeStats(
          [30000, 30000, 40000, 15000, 15000, 20000, 20000, 10000, 35000, 35000],
          [
            { team10p: 'blue', team212: 'A' },
            { team10p: 'blue', team212: 'A' },
            { team10p: 'blue', team212: 'B' }, // 40000*2=80000 (win)
            { team10p: 'blue', team212: 'C' }, // 30000 (lose)
            { team10p: 'blue', team212: 'C' },
            { team10p: 'red', team212: 'A' }, // 40000 (mid)
            { team10p: 'red', team212: 'A' },
            { team10p: 'red', team212: 'B' }, // 10000*2=20000 (lose)
            { team10p: 'red', team212: 'C' }, // 70000 (win)
            { team10p: 'red', team212: 'C' },
          ]
        ),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      },
      p10,
      []
    );
    expect(resDual.zeroSumCheckCents).toBe(0);
    const dMap = new Map(resDual.playerBreakdowns.map((b) => [b.playerId, b.totalCents]));
    expect(dMap.get('p3')).toBe(20000); // blue 3F solo wins full 20000
    expect(dMap.get('p8')).toBe(-20000); // red 3F solo loses full 20000
  });

  it('supports single-proxy host mid-game checkout and maintains exact zero-sum', () => {
    const room = createDemoRoom();
    const before = computeRoomLedger(room);
    const leaver = before.players.find((p) => p.unsettledCents !== 0)!;
    const proxy = before.players.find((p) => p.playerId !== leaver.playerId)!;

    const payments = buildMidGameCheckoutPayments(room, leaver.playerId, {
      proxyPlayerId: proxy.playerId,
    });
    expect(payments).toHaveLength(1);
    room.settlementPayments.push(...payments);

    const after = computeRoomLedger(room);
    expect(after.unsettledZeroSumCents).toBe(0);
    expect(after.players.find((p) => p.playerId === leaver.playerId)!.unsettledCents).toBe(0);

    // Final optimal transfer plan clears every remaining balance cleanly
    const balMap: Record<string, number> = {};
    for (const p of after.players) balMap[p.playerId] = p.unsettledCents;
    const plan = solveMinimalTransfers(balMap);
    for (const t of plan.transfers) {
      expect(t.fromPlayerId).not.toBe(leaver.playerId);
      expect(t.toPlayerId).not.toBe(leaver.playerId);
    }
  });

  it('preserves historical round immutability via persistentHooksSnapshot and per-round handicap snapshot', () => {
    const players = makePlayers(5);
    players[4].handicapMultiplier = 2.0; // p5 gets 2x handicap during Round 1

    const origHook: PersistentHook = {
      id: 'h_snap',
      playerAId: 'p1',
      playerBId: 'p2',
      stakeCents: 20000,
      metric: 'damage',
      active: true,
      createdAt: new Date().toISOString(),
      note: '原把挂',
    };

    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'grab_1';
      r.main.baseStakeCents = 10000;
      r.metric.applyHandicap = true;
      r.persistentHooksSnapshot = [JSON.parse(JSON.stringify(origHook))];
    });

    const roundInput: RoundInput = {
      id: 'r_snap',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win',
      variantTags: [],
      note: '',
      voidScope: 'none',
      luckySeed: 1,
      ruleSnapshot: rules,
      playerStats: makeStats([50000, 40000, 30000, 25000, 20000], [
        { handicapMultiplier: 1, handicapBonus: 0 },
        { handicapMultiplier: 1, handicapBonus: 0 },
        { handicapMultiplier: 1, handicapBonus: 0 },
        { handicapMultiplier: 1, handicapBonus: 0 },
        { handicapMultiplier: 2.0, handicapBonus: 0 }, // 20000 * 2 = 40000!
      ]),
      persistentHookEntries: [{ hookId: 'h_snap', enabled: true, overrideWinner: 'auto' }],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };

    const resBefore = calculateRoundSettlement(roundInput, players, [origHook]);
    expect(resBefore.zeroSumCheckCents).toBe(0);
    // p5 score is 40000 (not bottom!), p4 (25000) is bottom!
    const bdBefore = new Map(resBefore.playerBreakdowns.map((b) => [b.playerId, b]));
    expect(bdBefore.get('p5')!.effectiveScore).toBe(40000);
    expect(bdBefore.get('p4')!.mainCents).toBe(-40000);
    expect(bdBefore.get('p1')!.persistentHookCents).toBe(20000);

    // Now mutate room players (reset p5 handicap to 1.0) and DELETE the hook from room.persistentHooks!
    players[4].handicapMultiplier = 1.0;
    const resAfterMutation = calculateRoundSettlement(roundInput, players, []);
    const bdAfter = new Map(resAfterMutation.playerBreakdowns.map((b) => [b.playerId, b]));
    expect(bdAfter.get('p5')!.effectiveScore).toBe(40000);
    expect(bdAfter.get('p4')!.mainCents).toBe(-40000);
    expect(bdAfter.get('p1')!.persistentHookCents).toBe(20000);

    // Also verify computeRoomLedger preserves historical H2H stats even when room.persistentHooks is empty
    const room = createDemoRoom();
    room.persistentHooks = []; // deleted all room hooks!
    const ledger = computeRoomLedger(room);
    expect(ledger.hookStats.length).toBeGreaterThan(0);
    expect(ledger.hookStats[0].winsA).toBe(2);
    expect(ledger.hookStats[0].winsB).toBe(2);
    // Demo Round 4 is main_only void -> p5 (小胖) must have 2 last-place finishes (R1, R2), NOT 3!
    const p5Ledger = ledger.players.find((p) => p.playerId === 'demo_p5')!;
    expect(p5Ledger.lastPlaceCount).toBe(2);
  });

  it('voids grab_1 lossExtraGrab when all players are tied and skips damageGapCrit on zero-damage rounds', () => {
    const players = makePlayers(5);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'grab_1';
      r.main.baseStakeCents = 10000;
      r.winLoss.enabled = true;
      r.winLoss.lossExtraGrab = true;
      r.damageGapCrit.enabled = true;
      r.damageGapCrit.minDamageThreshold = 10000;
      r.damageGapCrit.multiplier = 2;
    });
    const res = calculateRoundSettlement(
      {
        id: 'r_extra_zero',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'loss',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rules,
        playerStats: makeStats([0, 0, 0, 0, 0]),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      },
      players,
      []
    );
    expect(res.transfers).toHaveLength(0);
    // lossMultiplier=2 applies (so 2x), NOT damageGapCrit (which would make it 4x on 0 damage!)
    expect(res.mainAppliedMultiplier).toBe(2);
    expect(res.mainAppliedReasons.some((r) => r.includes('伤害断层暴击'))).toBe(false);
    expect(res.mainAppliedReasons).toContain('全员同分主局作废');
  });

  it('compares equal-rank Jinhua hands by tieVector, preserves Mini preset sub-1 stakes, and rejects tampered JSON', () => {
    const mult = { high_card: 1, pair: 2, straight: 3, leopard: 5 };
    const pair9 = evaluateJinhua('p1', 12991, 'poker_ten', mult);
    const pair2 = evaluateJinhua('p2', 12229, 'poker_ten', mult);
    expect(compareJinhua(pair9, pair2)).toBeGreaterThan(0);

    // Mini preset (1 chicken = 100 cents) default side-pot stakes must not be forced up to 100
    const miniRules = createDefaultRules(100);
    expect(miniRules.niuniu.baseStakeCents).toBe(50);
    expect(miniRules.jinhua.baseStakeCents).toBe(50);
    expect(miniRules.damageDiff.ratePerStepCents).toBe(10);

    // Tampered non-zero-sum JSON must be rejected cleanly by parseAndValidateImportJson
    const room = createDemoRoom();
    const stateJson = exportAppStateJson({
      schemaVersion: 1,
      activeRoomId: room.id,
      displayMode: 'both',
      rooms: [room],
    });
    const tampered = JSON.parse(stateJson);
    tampered.rooms[0].rounds[0].result.playerBreakdowns[0].totalCents += 500;
    const check = parseAndValidateImportJson(JSON.stringify(tampered));
    expect(check.ok).toBe(false);
    if (!check.ok) {
      expect(check.error).toContain('零和守恒');
    }
  });

  it('solves worst-case dense 14-player Bitmask DP (7x -100, 7x +100) quickly and populates dual212Summary', () => {
    const dense: Record<string, number> = {};
    for (let i = 1; i <= 7; i++) {
      dense[`d${i}`] = -10000;
      dense[`c${i}`] = 10000;
    }
    const t0 = Date.now();
    const plan = solveMinimalTransfers(dense);
    expect(Date.now() - t0).toBeLessThan(500);
    expect(plan.algorithm).toBe('exact_bitmask_dp');
    expect(plan.transfers).toHaveLength(7);

    // Verify dual212Summary is populated on 10p dual_212
    const p10 = makePlayers(10);
    const rulesDual = makeRuleSnapshot((r) => {
      r.main.mode = 'custom_10p';
      r.main.custom10pVariant = 'dual_212';
      r.main.baseStakeCents = 20000;
    });
    const resDual = calculateRoundSettlement(
      {
        id: 'r_dual_sum',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'custom',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rulesDual,
        playerStats: makeStats(
          [30000, 30000, 40000, 15000, 15000, 20000, 20000, 10000, 35000, 35000],
          [
            { team10p: 'blue', team212: 'A' },
            { team10p: 'blue', team212: 'A' },
            { team10p: 'blue', team212: 'B' },
            { team10p: 'blue', team212: 'C' },
            { team10p: 'blue', team212: 'C' },
            { team10p: 'red', team212: 'A' },
            { team10p: 'red', team212: 'A' },
            { team10p: 'red', team212: 'B' },
            { team10p: 'red', team212: 'C' },
            { team10p: 'red', team212: 'C' },
          ]
        ),
        persistentHookEntries: [],
        adhocHooks: [],
        bonusFines: [],
        sideBets: [],
      },
      p10,
      []
    );
    expect(resDual.dual212Summary).toBeDefined();
    expect(resDual.dual212Summary!.blue).toHaveLength(3);
    expect(resDual.dual212Summary!.red).toHaveLength(3);
  });

  it('settles 2+2 with OUT outside side-hook seat and asymmetric score/payout ratios with strict zero-sum', () => {
    const players = makePlayers(5);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'mode_212';
      r.main.baseStakeCents = 20000; // A(2) vs B(2), losing duo splits 20000 -> 10000 each
    });
    const hooks: PersistentHook[] = [
      {
        id: 'hk_out_ratio',
        playerAId: 'p5', // OUT bench player
        playerBId: 'p1', // Team A player
        stakeCents: 10000,
        metric: 'inherit',
        active: true,
        createdAt: new Date().toISOString(),
        note: '场外把挂',
        scoreRatioA: 1,
        scoreRatioB: 1.5, // p5*1 vs p1*1.5 -> p5 must beat p1*1.5
        payoutRatioA: 2, // p5 puts up 2x (loses 20000)
        payoutRatioB: 1, // p1 puts up 1x (loses 10000)
      },
    ];

    // Round 1:
    // A = p1(40,000) + p2(35,000) = 75,000 vs B = p3(42,000) + p4(38,000) = 80,000 -> B wins main (+10,000 each, A -10,000 each)
    // p5 (OUT) = 61,000 -> MUST have mainCents === 0!
    // Hook: p5 61,000*1 = 61,000 vs p1 40,000*1.5 = 60,000 -> p5 wins! p1 pays p5 round(10000 * 1) = 10,000!
    const round1Input = {
      id: 'r_22_out_1',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win' as const,
      variantTags: [],
      note: '',
      voidScope: 'none' as const,
      luckySeed: 7,
      ruleSnapshot: { ...rules, persistentHooksSnapshot: hooks },
      playerStats: makeStats(
        [40000, 35000, 42000, 38000, 61000],
        [
          { team212: 'A' },
          { team212: 'A' },
          { team212: 'B' },
          { team212: 'B' },
          { team212: 'OUT' },
        ]
      ),
      persistentHookEntries: [],
      adhocHooks: [
        {
          id: 'ah_ratio',
          label: '临挂让伤',
          challengerId: 'p2',
          opponentIds: ['p3'],
          stakePerOpponentCents: 10000,
          resolution: 'metric' as const,
          scoreRatioA: 1.5, // p2 35,000 * 1.5 = 52,500 > p3 42,000 * 1 -> p2 wins!
          scoreRatioB: 1,
          payoutRatioA: 1,
          payoutRatioB: 2, // p3 pays p2 round(10000 * 2) = 20,000
        },
      ],
      bonusFines: [],
      sideBets: [],
    };
    const r1 = calculateRoundSettlement(round1Input, players, hooks);
    expect(r1.zeroSumCheckCents).toBe(0);
    expect(r1.team212Summary).toHaveLength(2); // Strictly A & B; OUT is outside main!
    const bdById = new Map(r1.playerBreakdowns.map((b) => [b.playerId, b]));
    expect(bdById.get('p5')?.mainCents).toBe(0);
    expect(bdById.get('p5')?.persistentHookCents).toBe(10000);
    expect(bdById.get('p1')?.mainCents).toBe(-10000);
    expect(bdById.get('p1')?.persistentHookCents).toBe(-10000);
    expect(bdById.get('p2')?.adhocHookCents).toBe(20000);
    expect(bdById.get('p3')?.adhocHookCents).toBe(-20000);
    expect(r1.persistentHookResults[0].winnerId).toBe('p5');
    expect(r1.persistentHookResults[0].payoutCents).toBe(10000);
    expect(r1.persistentHookResults[0].formulaNote).toContain('伤害比 1 : 1.5');
    expect(r1.persistentHookResults[0].formulaNote).toContain('系数比 2 : 1');

    // Round 2: p1 wins hook (45,000*1.5 = 67,500 > 60,000*1) -> p5 pays p1 round(10000 * 2) = 20,000!
    const round2Input = {
      ...round1Input,
      id: 'r_22_out_2',
      roundNumber: 2,
      adhocHooks: [],
      playerStats: makeStats(
        [45000, 35000, 30000, 30000, 60000],
        [
          { team212: 'A' },
          { team212: 'A' },
          { team212: 'B' },
          { team212: 'B' },
          { team212: 'OUT' },
        ]
      ),
    };
    const r2 = calculateRoundSettlement(round2Input, players, hooks);
    expect(r2.zeroSumCheckCents).toBe(0);
    expect(r2.persistentHookResults[0].winnerId).toBe('p1');
    expect(r2.persistentHookResults[0].payoutCents).toBe(20000);

    // Room ledger must reflect asymmetric payout net accurately: p5 won +10,000 in R1 and lost -20,000 in R2 => netAtoBCents = -10,000!
    const room = createDemoRoom();
    room.players = players;
    room.persistentHooks = hooks;
    room.settlementPayments = [];
    room.rounds = [
      { ...round1Input, result: r1 },
      { ...round2Input, result: r2 },
    ];
    const ledger = computeRoomLedger(room);
    expect(ledger.gameNetZeroSumCents).toBe(0);
    expect(ledger.hookStats[0].winsA).toBe(1);
    expect(ledger.hookStats[0].winsB).toBe(1);
    expect(ledger.hookStats[0].netAtoBCents).toBe(-10000);

    const report = generateWeChatReport(room, 'both');
    expect(report).toContain('伤害1:1.5/系数2:1');
  });

  it('preserves historical hook wins and net money after swapping A<->B or editing opponents', () => {
    const players = makePlayers(4);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'none';
    });
    const hookOrig: PersistentHook = {
      id: 'hk_swap_test',
      playerAId: 'p1',
      playerBId: 'p2',
      stakeCents: 10000,
      metric: 'inherit',
      active: true,
      createdAt: new Date().toISOString(),
      payoutRatioA: 2,
      payoutRatioB: 1,
    };
    // Round 1: p1 beats p2 -> p2 pays p1 10,000 (p1 +10,000, p2 -10,000)
    const r1In = {
      id: 'r_swap_1',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win' as const,
      variantTags: [],
      note: '',
      voidScope: 'none' as const,
      luckySeed: 1,
      ruleSnapshot: { ...rules, persistentHooksSnapshot: [hookOrig] },
      playerStats: makeStats([50000, 30000, 20000, 10000]),
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };
    const r1 = calculateRoundSettlement(r1In, players, [hookOrig]);

    // User clicks "⇄对调" AFTER Round 1 (now playerAId = p2, playerBId = p1)
    const hookSwapped: PersistentHook = {
      ...hookOrig,
      playerAId: 'p2',
      playerBId: 'p1',
      payoutRatioA: 1,
      payoutRatioB: 2,
    };
    const room = createDemoRoom();
    room.players = players;
    room.persistentHooks = [hookSwapped];
    room.settlementPayments = [];
    room.rounds = [{ ...r1In, result: r1 }];

    const ledgerAfterSwap = computeRoomLedger(room);
    expect(ledgerAfterSwap.hookStats).toHaveLength(1);
    // p2 is now playerA, p1 is now playerB -> p1's win MUST be winsB=1, winsA=0, netAtoBCents=-10000!
    expect(ledgerAfterSwap.hookStats[0].hook.playerAId).toBe('p2');
    expect(ledgerAfterSwap.hookStats[0].winsA).toBe(0);
    expect(ledgerAfterSwap.hookStats[0].winsB).toBe(1);
    expect(ledgerAfterSwap.hookStats[0].netAtoBCents).toBe(-10000);

    // Now user edits the same hook to a totally different matchup (p1 vs p3) -> historical p1 vs p2 MUST NOT turn into a draw!
    const hookEditedOpp: PersistentHook = {
      ...hookOrig,
      playerAId: 'p1',
      playerBId: 'p3',
    };
    room.persistentHooks = [hookEditedOpp];
    const ledgerAfterEdit = computeRoomLedger(room);
    expect(ledgerAfterEdit.hookStats).toHaveLength(2);
    const archived = ledgerAfterEdit.hookStats.find(
      (s) => s.hook.playerAId === 'p1' && s.hook.playerBId === 'p2'
    );
    expect(archived).toBeDefined();
    expect(archived?.winsA).toBe(1);
    expect(archived?.draws).toBe(0);
    expect(archived?.netAtoBCents).toBe(10000);
  });

  it('excludes mode_212 OUT bench seat from main ranking, damageGapCrit, and 1st/last counts while using exact integer-hundredths hook ratio', () => {
    const players = makePlayers(5);
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'mode_212';
      r.main.baseStakeCents = 20000;
      r.damageGapCrit.enabled = true;
      r.damageGapCrit.minDamageThreshold = 10000;
      r.damageGapCrit.halfOfFirstEnabled = true;
      r.damageGapCrit.ratioThreshold = 0.5;
      r.damageGapCrit.multiplier = 2;
    });
    const exactTieHook: PersistentHook = {
      id: 'hk_exact_tie',
      playerAId: 'p1',
      playerBId: 'p5',
      stakeCents: 10000,
      metric: 'inherit',
      active: true,
      createdAt: new Date().toISOString(),
      scoreRatioA: 1.15, // 10000 * 1.15 = 11500 vs 11500 * 1 -> exact tie (no IEEE 754 drift)
      scoreRatioB: 1,
    };
    // Main players A=[p1(40k), p2(35k)], B=[p3(38k), p4(32k)] -> NONE below 10k or half of 40k!
    // OUT player p5 dealt only 2,000 (far below 10,000!) -> MUST NOT trigger damageGapCrit ×2!
    const rIn = {
      id: 'r_out_nocrit',
      roundNumber: 1,
      createdAt: new Date().toISOString(),
      matchOutcome: 'win' as const,
      variantTags: [],
      note: '',
      voidScope: 'none' as const,
      luckySeed: 1,
      ruleSnapshot: { ...rules, persistentHooksSnapshot: [exactTieHook] },
      playerStats: makeStats(
        [40000, 35000, 38000, 32000, 2000],
        [
          { team212: 'A' },
          { team212: 'A' },
          { team212: 'B' },
          { team212: 'B' },
          { team212: 'OUT' },
        ]
      ),
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };
    const res = calculateRoundSettlement(rIn, players, [exactTieHook]);
    expect(res.zeroSumCheckCents).toBe(0);
    expect(res.mainAppliedMultiplier).toBe(1); // NOT 2!
    const bdP5 = res.playerBreakdowns.find((b) => b.playerId === 'p5');
    expect(bdP5?.rank).toBe(0); // OUT seat has rank 0
    expect(bdP5?.mainCents).toBe(0);

    // Check computeRoomLedger: p5 (OUT) must NOT be counted as lastPlaceCount!
    const room = createDemoRoom();
    room.players = players;
    room.persistentHooks = [exactTieHook];
    room.settlementPayments = [];
    room.rounds = [{ ...rIn, result: res }];
    const ledger = computeRoomLedger(room);
    const lp5 = ledger.players.find((p) => p.playerId === 'p5');
    const lp4 = ledger.players.find((p) => p.playerId === 'p4');
    expect(lp5?.lastPlaceCount).toBe(0);
    expect(lp4?.lastPlaceCount).toBe(1);

    // Exact IEEE-754 tie check: 10000 * 1.15 vs 11500 * 1 must be exact draw
    const tieRes = calculateRoundSettlement(
      {
        ...rIn,
        id: 'r_ieee_tie',
        playerStats: makeStats(
          [10000, 35000, 38000, 32000, 11500],
          [
            { team212: 'A' },
            { team212: 'A' },
            { team212: 'B' },
            { team212: 'B' },
            { team212: 'OUT' },
          ]
        ),
      },
      players,
      [exactTieHook]
    );
    expect(tieRes.persistentHookResults[0].winnerId).toBe('draw');
  });

  it('v2.5.9 Bug #1: supports ignoreHandicap on PersistentHook and AdHocHook for EXE <-> Web parity', () => {
    const players = makePlayers(5);
    // p1 has personal handicap 1.5x (30,000 raw -> 45,000 weighted), p2 has 1.0x (35,000 raw -> 35,000 weighted)
    players[0].handicapMultiplier = 1.5;
    const rules = makeRuleSnapshot((r) => {
      r.main.mode = 'grab_1';
      r.metric.metricType = 'damage';
      r.metric.applyHandicap = true;
    });
    const rawHook: PersistentHook = {
      id: 'hk_raw',
      playerAId: 'p1',
      playerBId: 'p2',
      stakeCents: 1000,
      metric: 'inherit',
      active: true,
      createdAt: new Date().toISOString(),
      ignoreHandicap: true,
    };
    const handicapHook: PersistentHook = {
      id: 'hk_weighted',
      playerAId: 'p1',
      playerBId: 'p3',
      stakeCents: 1000,
      metric: 'inherit',
      active: true,
      createdAt: new Date().toISOString(),
      ignoreHandicap: false,
    };

    const res = calculateRoundSettlement(
      {
        id: 'r_v259_hook_parity',
        roundNumber: 1,
        createdAt: new Date().toISOString(),
        matchOutcome: 'win',
        variantTags: [],
        note: '',
        voidScope: 'none',
        luckySeed: 1,
        ruleSnapshot: rules,
        playerStats: makeStats(
          [30000, 35000, 35000, 28000, 20000],
          [{ handicapMultiplier: 1.5 }, {}, {}, {}, {}]
        ),
        persistentHookEntries: [],
        adhocHooks: [
          {
            id: 'adhoc_raw',
            label: '单局单挑 (1 : 1)',
            challengerId: 'p1',
            opponentIds: ['p2'],
            stakePerOpponentCents: 500,
            resolution: 'metric',
            ignoreHandicap: true,
          },
          {
            id: 'adhoc_weighted',
            label: '单局单挑含系数',
            challengerId: 'p1',
            opponentIds: ['p3'],
            stakePerOpponentCents: 500,
            resolution: 'metric',
            ignoreHandicap: false,
          },
        ],
        bonusFines: [],
        sideBets: [],
      },
      players,
      [rawHook, handicapHook]
    );

    expect(res.zeroSumCheckCents).toBe(0);
    // Persistent raw hook: p1(30k raw) vs p2(35k raw) => p2 wins (matches EXE usePersonalFactor=false)
    const rawRes = res.persistentHookResults.find((h) => h.hookId === 'hk_raw')!;
    expect(rawRes.winnerId).toBe('p2');
    expect(rawRes.scoreA).toBe(30000);
    expect(rawRes.scoreB).toBe(35000);
    expect(rawRes.formulaNote).toContain('原始伤害直比');

    // Persistent handicap hook: p1(45k weighted) vs p3(35k weighted) => p1 wins
    const weightedRes = res.persistentHookResults.find((h) => h.hookId === 'hk_weighted')!;
    expect(weightedRes.winnerId).toBe('p1');
    expect(weightedRes.scoreA).toBe(45000);
    expect(weightedRes.scoreB).toBe(35000);

    // AdHoc raw hook: p1(30k) loses to p2(35k) -> p1 pays p2 500
    const adhocRawTx = res.transfers.find(
      (t) => t.category === 'adhoc_hook' && t.toPlayerId === 'p2' && t.fromPlayerId === 'p1'
    );
    expect(adhocRawTx?.amountCents).toBe(500);
    expect(adhocRawTx?.note).toContain('原始伤害');

    // AdHoc weighted hook: p1(45k) beats p3(35k) -> p3 pays p1 500
    const adhocWeightedTx = res.transfers.find(
      (t) => t.category === 'adhoc_hook' && t.toPlayerId === 'p1' && t.fromPlayerId === 'p3'
    );
    expect(adhocWeightedTx?.amountCents).toBe(500);
  });

  it('voids 4p/5p grab_2 keep3_* main pots on boundary ties (matching Desktop SoloPayoutKeepMid)', () => {
    const run = (
      variant: 'keep3_paired' | 'keep3_pool_equal' | 'keep3_pool_lucky' | 'keep3_double_last',
      damages: number[]
    ) => {
      const players = makePlayers(damages.length);
      const rules = makeRuleSnapshot((r) => {
        r.main.mode = 'grab_2';
        r.main.grab2Variant = variant;
        r.main.baseStakeCents = 10000;
      });
      return calculateRoundSettlement(
        {
          id: `r_tie_${variant}_${damages.length}`,
          roundNumber: 1,
          createdAt: new Date().toISOString(),
          matchOutcome: 'win',
          variantTags: [],
          note: '',
          voidScope: 'none',
          luckySeed: 42,
          ruleSnapshot: rules,
          playerStats: makeStats(damages),
          persistentHookEntries: [],
          adhocHooks: [],
          bonusFines: [],
          sideBets: [],
        },
        players,
        []
      );
    };

    for (const variant of ['keep3_paired', 'keep3_pool_equal', 'keep3_pool_lucky'] as const) {
      // 4p middle tie (#2 == #3) must void instead of arbitrary playerId tiebreak
      const r4MidTie = run(variant, [50000, 25000, 25000, 10000]);
      expect(r4MidTie.transfers).toHaveLength(0);
      expect(r4MidTie.mainAppliedReasons).toContain('关键名次并列主局作废');

      // 5p top-2 vs #3 tie (#2 == #3) and #3 vs bottom-2 tie (#3 == #4) must both void
      expect(run(variant, [50000, 30000, 30000, 20000, 10000]).transfers).toHaveLength(0);
      expect(run(variant, [50000, 40000, 20000, 20000, 10000]).transfers).toHaveLength(0);

      // 5p non-boundary ties (#1 == #2 or #4 == #5) stay valid because net payouts are identical
      const r5TopPair = run(variant, [50000, 50000, 30000, 20000, 10000]);
      expect(r5TopPair.transfers.length).toBeGreaterThan(0);
      expect(r5TopPair.zeroSumCheckCents).toBe(0);
    }

    // keep3_double_last has unequal payouts between #1(2x) vs #2(1x) and #5(-2x) vs #4(-1x),
    // so ties at (0,1) and (n-2,n-1) must ALSO void cleanly.
    expect(run('keep3_double_last', [50000, 50000, 30000, 20000, 10000]).transfers).toHaveLength(0);
    expect(run('keep3_double_last', [50000, 40000, 30000, 10000, 10000]).transfers).toHaveLength(0);
    expect(run('keep3_double_last', [50000, 40000, 30000, 20000, 10000]).transfers).toHaveLength(2);
  });
});

