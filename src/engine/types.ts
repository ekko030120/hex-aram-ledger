export const AMOUNT_SCALE = 100; // 1 display unit = 100 integer minor units (cents)

export const AVATAR_COLORS = [
  '#f59e0b',
  '#06b6d4',
  '#10b981',
  '#ec4899',
  '#8b5cf6',
  '#ef4444',
  '#3b82f6',
  '#84cc16',
  '#f97316',
  '#14b8a6',
];

export type DisplayCurrencyMode = 'ranch' | 'numeric' | 'both';

export interface RanchUnit {
  id: string;
  name: string;
  emoji: string;
  /** Value of 1 unit in integer minor units (cents). e.g. 100 yuan = 10000 cents */
  valueCents: number;
}

export interface UnitPreset {
  id: string;
  name: string;
  description: string;
  baseUnitName: string; // e.g. "积分" / "馒头"
  units: RanchUnit[];
}

export const DEFAULT_UNIT_PRESETS: UnitPreset[] = [
  {
    id: 'streamer',
    name: '大比分档 (100 / 1000 / 10000)',
    description: '海克斯牧场经典大比分口径：1鸡=100、1羊=1,000、1牛=10,000',
    baseUnitName: '馒头',
    units: [
      { id: 'cow', name: '牛', emoji: '🐂', valueCents: 10000 * AMOUNT_SCALE },
      { id: 'sheep', name: '羊', emoji: '🐑', valueCents: 1000 * AMOUNT_SCALE },
      { id: 'chicken', name: '鸡', emoji: '🐔', valueCents: 100 * AMOUNT_SCALE },
    ],
  },
  {
    id: 'friends_dec',
    name: '亲友十进制 (10 / 100 / 1000)',
    description: '熟人开黑常用：1鸡=10、1羊=100、1牛=1,000',
    baseUnitName: '积分',
    units: [
      { id: 'cow', name: '牛', emoji: '🐂', valueCents: 1000 * AMOUNT_SCALE },
      { id: 'sheep', name: '羊', emoji: '🐑', valueCents: 100 * AMOUNT_SCALE },
      { id: 'chicken', name: '鸡', emoji: '🐔', valueCents: 10 * AMOUNT_SCALE },
    ],
  },
  {
    id: 'friends_1510',
    name: '亲友 1:5:10 (10 / 50 / 100)',
    description: '轻度娱乐档：1鸡=10、1羊=50、1牛=100',
    baseUnitName: '积分',
    units: [
      { id: 'cow', name: '牛', emoji: '🐂', valueCents: 100 * AMOUNT_SCALE },
      { id: 'sheep', name: '羊', emoji: '🐑', valueCents: 50 * AMOUNT_SCALE },
      { id: 'chicken', name: '鸡', emoji: '🐔', valueCents: 10 * AMOUNT_SCALE },
    ],
  },
  {
    id: 'mini',
    name: '迷你档 (1 / 10 / 100)',
    description: '超轻量积分档：1鸡=1、1羊=10、1牛=100',
    baseUnitName: '积分',
    units: [
      { id: 'cow', name: '牛', emoji: '🐂', valueCents: 100 * AMOUNT_SCALE },
      { id: 'sheep', name: '羊', emoji: '🐑', valueCents: 10 * AMOUNT_SCALE },
      { id: 'chicken', name: '鸡', emoji: '🐔', valueCents: 1 * AMOUNT_SCALE },
    ],
  },
];

export interface BannedAugmentInfo {
  id: number;
  apiName: string;
  cnName: string;
  tier: '银色' | '金色' | '棱彩';
  reason: string;
}

export const BANNED_HEXTECH_AUGMENTS: BannedAugmentInfo[] = [
  {
    id: 1025,
    apiName: 'ARAM_DiveBomber',
    cnName: '俯冲轰炸',
    tier: '银色',
    reason: '阵亡自爆产生巨额真实伤害，严重破坏伤害榜公平性（俗称“炸”之一）',
  },
  {
    id: 1310,
    apiName: 'ARAM_ClownCollege',
    cnName: '小丑学院',
    tier: '棱彩',
    reason: '隐身背刺+死亡自爆伤害极高，极易靠送死刷榜（“禁炸局”核心禁用海克斯）',
  },
  {
    id: 2032,
    apiName: 'FishBait',
    cnName: '鲨鱼诱饵',
    tier: '金色',
    reason: '阵亡召唤鲨鱼大范围巨额AOE伤害，禁炸局三禁之一',
  },
];

export const VARIANT_TAG_PRESETS: string[] = [
  '禁炸局',
  '严苛随机禁换',
  '马喽局(下家选人)',
  '一条命生存局',
  '明牌伤害局',
  '叠钢局(心之钢)',
  '纯锻体/打铁局',
  '只刷伤害不拿头',
  '治疗量比拼局',
  '镜像出装局',
  '末位轮盘玩法',
  '护送王子',
];

export type PlayerRole = 'player' | 'spectator';

export interface Player {
  id: string;
  name: string;
  seat: number; // 1..10
  role: PlayerRole;
  active: boolean;
  avatarColor: string;
  handicapMultiplier: number; // 1.0 default, e.g. 0.5 ~ 5.0
  handicapBonus: number; // fixed offset added to metric score
  team10p?: Team10pSide; // optional default side for 10p custom rooms
}

export type MetricType =
  | 'damage'
  | 'classic_composite'
  | 'op_score'
  | 'healing'
  | 'heartsteel'
  | 'damage_taken'
  | 'deaths_most'
  | 'kills_least'
  | 'gold_least'
  | 'custom_score';

export type RankDirection = 'higher_wins' | 'lower_wins';

export interface MetricConfig {
  metricType: MetricType;
  rankDirection: RankDirection;
  applyHandicap: boolean;
  /** Optional penalty per kill for "只刷伤害不拿头局" */
  killPenaltyPerKill: number;
}

export type MainMode =
  | 'grab_1'
  | 'grab_2'
  | 'mode_212'
  | 'custom_10p'
  | 'vote_culprit'
  | 'none';

export type Grab1PayoutStyle = 'per_winner' | 'pool_equal' | 'pool_lucky';
export type Grab2Variant =
  | 'keep3_paired'
  | 'head_tail'
  | 'winner_takes_all'
  | 'keep3_pool_equal'
  | 'keep3_pool_lucky'
  | 'keep3_double_last'
  | 'full_ladder';

export type Custom10pVariant =
  | 'team_5v5_win'
  | 'team_5v5_damage'
  | 'escort_prince'
  | 'dual_212';

export type Team212Id = 'A' | 'B' | 'C' | 'OUT';
export type Team10pSide = 'blue' | 'red';

export interface WinLossRule {
  enabled: boolean;
  /** Multiplier applied to main pot stake on defeat (e.g. 2 means defeat 2x) */
  lossMultiplier: number;
  /** In grab_1 on defeat, optionally upgrade to grab 2 (last 2 pay) */
  lossExtraGrab: boolean;
}

export interface DamageGapCritRule {
  enabled: boolean;
  /** If bottom player raw damage < minDamageThreshold, multiply main pot */
  minDamageThreshold: number;
  /** If bottom player raw damage < firstPlaceDamage * ratioThreshold (e.g. 0.5), multiply main pot */
  halfOfFirstEnabled: boolean;
  ratioThreshold: number;
  multiplier: number;
}

export interface PentakillRule {
  bountyPerTeammateCents: number;
  exemptFromBottom: boolean;
  doubleMainStake: boolean;
}

// --- NiuNiu Types ---
export type NiuNiuDigitMode = 'best_5' | 'last_5' | 'first_5';
export type NiuNiuShortPolicy = 'pad_zero' | 'no_niu';
export type NiuNiuZeroMode = 'poker_ten' | 'pure_zero';
export type NiuNiuTieBreaker = 'max_digit' | 'total_damage' | 'draw';
export type NiuNiuTopology = 'round_robin' | 'banker' | 'winner_takes_all';

export type NiuNiuRankKey =
  | 'no_niu'
  | 'niu_1'
  | 'niu_2'
  | 'niu_3'
  | 'niu_4'
  | 'niu_5'
  | 'niu_6'
  | 'niu_7'
  | 'niu_8'
  | 'niu_9'
  | 'niu_niu'
  | 'straight_niu'
  | 'full_house_niu'
  | 'bomb_niu'
  | 'five_small_niu'
  | 'five_small_bomb'
  | 'five_of_a_kind';

export type NiuNiuMultipliers = Record<NiuNiuRankKey, number>;

export const DEFAULT_NIUNIU_MULTIPLIERS: NiuNiuMultipliers = {
  no_niu: 1,
  niu_1: 1,
  niu_2: 1,
  niu_3: 1,
  niu_4: 1,
  niu_5: 1,
  niu_6: 1,
  niu_7: 2,
  niu_8: 2,
  niu_9: 3,
  niu_niu: 4,
  straight_niu: 5,
  full_house_niu: 6,
  bomb_niu: 7,
  five_small_niu: 8,
  five_small_bomb: 15,
  five_of_a_kind: 20,
};

export interface NiuNiuConfig {
  enabled: boolean;
  baseStakeCents: number;
  digitMode: NiuNiuDigitMode;
  shortDigitPolicy: NiuNiuShortPolicy;
  zeroMode: NiuNiuZeroMode;
  tieBreaker: NiuNiuTieBreaker;
  topology: NiuNiuTopology;
  bankerPlayerId?: string;
  multipliers: NiuNiuMultipliers;
  participantIds?: string[]; // if omitted, all active round players participate
}

// --- Jinhua Types ---
export type JinhuaRankKey = 'high_card' | 'pair' | 'straight' | 'leopard';
export type JinhuaTopology = 'round_robin' | 'winner_takes_all' | 'loser_pays_all';

export interface JinhuaConfig {
  enabled: boolean;
  baseStakeCents: number;
  zeroMode: NiuNiuZeroMode;
  topology: JinhuaTopology;
  multipliers: Record<JinhuaRankKey, number>;
  participantIds?: string[];
}

export const DEFAULT_JINHUA_MULTIPLIERS: Record<JinhuaRankKey, number> = {
  high_card: 1,
  pair: 2,
  straight: 3,
  leopard: 5,
};

// --- Damage Diff Side Pot ---
export interface DamageDiffConfig {
  enabled: boolean;
  /** Per how much damage difference = 1 unit (e.g. 1000) */
  stepDamage: number;
  /** Amount per step in cents */
  ratePerStepCents: number;
  /** Max transfer per pair in cents (0 = uncapped) */
  capCents: number;
  /** Compare mode: pairwise between selected players or last-vs-first */
  mode: 'last_vs_first' | 'pairwise';
  participantIds?: string[];
}

// --- Persistent Hook (把挂) ---
export interface PersistentHook {
  id: string;
  playerAId: string;
  playerBId: string;
  stakeCents: number;
  metric: MetricType | 'inherit';
  active: boolean;
  createdAt: string;
  note?: string;
  /** Optional damage/score comparison ratio A : B (default 1 : 1, e.g. 1 : 1.5 => A*1 vs B*1.5) */
  scoreRatioA?: number;
  scoreRatioB?: number;
  /** Optional payout stake ratio A : B (default 1 : 1, e.g. 2 : 1 => A risks 2x, B risks 1x; A win gets 1x, B win gets 2x) */
  payoutRatioA?: number;
  payoutRatioB?: number;
  /** When true, compare raw metric score without personal handicap multiplier/bonus (matches desktop assistant default side hook). */
  ignoreHandicap?: boolean;
}

// --- Round-level Hook Overrides & AdHoc Hooks ---
export interface PersistentHookRoundEntry {
  hookId: string;
  enabled: boolean;
  /** Optional manual override winner ('auto' | playerId | 'draw') */
  overrideWinner: 'auto' | 'draw' | string;
}

export interface AdHocHook {
  id: string;
  label: string;
  challengerId: string;
  opponentIds: string[]; // 1 opponent for 1v1, or 4 opponents for 1v4
  stakePerOpponentCents: number;
  resolution: 'metric' | 'manual_challenger_win' | 'manual_challenger_lose' | 'draw';
  /** Optional score comparison ratio challenger : opponent (default 1 : 1) */
  scoreRatioA?: number;
  scoreRatioB?: number;
  /** Optional payout ratio challenger : opponent (default 1 : 1; challenger wins gets stake*B, loses pays stake*A) */
  payoutRatioA?: number;
  payoutRatioB?: number;
  /** When true, compare raw metric score without personal handicap multiplier/bonus. */
  ignoreHandicap?: boolean;
  /** Optional provenance tag (e.g. 'assistant' for single-round hooks synced from the desktop assistant). */
  source?: 'assistant';
}

export interface SideBet {
  id: string;
  label: string;
  fromPlayerId: string; // loser of bet
  toPlayerId: string; // winner of bet
  amountCents: number;
}

export type BonusFineCategory =
  | 'banned_augment'
  | 'steal_penta'
  | 'hit_nexus'
  | 'early_ff'
  | 'dice_fine'
  | 'first_blood'
  | 'quadra_kill'
  | 'legendary'
  | 'zero_death'
  | 'manual';

export interface BonusFineItem {
  id: string;
  category: BonusFineCategory;
  label: string;
  /** 'one_pays_others' (violator pays each recipient stakeCents), 'others_pay_one' (each payer pays recipient stakeCents), 'direct' (single payer -> single receiver) */
  pattern: 'one_pays_others' | 'others_pay_one' | 'direct';
  actorId: string; // violator or achiever or payer
  targetIds: string[]; // counterparties (if empty for one_pays_others/others_pay_one, defaults to all other round players)
  amountPerPersonCents: number;
  augmentId?: number;
  /** Optional metadata: indicates this fine also triggers forcedBottom on actorId */
  forceBottom?: boolean;
}

export interface RoundPlayerStats {
  playerId: string;
  damage: number;
  damageTaken: number;
  gold: number;
  kills: number;
  deaths: number;
  assists: number;
  healing: number;
  heartsteelStacks: number;
  customScore: number;
  pentakills: number;
  /** Forced last place due to violation (e.g. banned augment / hit nexus) */
  forcedBottom: boolean;
  /** Snapshot of player's personal handicap multiplier for this round */
  handicapMultiplier?: number;
  /** Snapshot of player's personal fixed handicap bonus for this round */
  handicapBonus?: number;
  /** For 212 / 2v2 grouping */
  team212?: Team212Id;
  /** For 10p custom games */
  team10p?: Team10pSide;
  /** For 10p Escort the Prince */
  isPrince?: boolean;
  /** For vote_culprit / undercover */
  votesReceived?: number;
  isUndercover?: boolean;
}

export interface MainRuleConfig {
  mode: MainMode;
  /** Base stake in cents. Interpretation depends on mode:
   * - grab_1: per-winner stake (if per_winner) or total packet (if pool_*)
   * - grab_2: per-unit stake
   * - mode_212: full team transfer amount (duo member pays/receives half, 3F solo pays/receives full)
   * - custom_10p: per-player stake (or per-team transfer for dual_212)
   * - vote_culprit: per-winner stake paid by culprit
   */
  baseStakeCents: number;
  grab1PayoutStyle: Grab1PayoutStyle;
  grab1TiePolicy: 'void' | 'split_losers';
  grab2Variant: Grab2Variant;
  /** Optional custom ladder weights summing to 0 (e.g. [2,1,0,-1,-2]) */
  ladderWeights: number[];
  mode212VoidOnTie: boolean;
  custom10pVariant: Custom10pVariant;
  /** Winner side for 5v5 win mode ('blue' | 'red' | 'auto_damage') */
  custom10pWinnerSide: 'blue' | 'red';
  /** In escort_prince, optionally multiply prince's personal stake */
  princeDoubleStake: boolean;
  /** In vote_culprit, undercover mode toggles special outcome */
  voteUndercoverMode: boolean;
  undercoverCaught: boolean;
}

export interface RuleSnapshot {
  main: MainRuleConfig;
  metric: MetricConfig;
  winLoss: WinLossRule;
  damageGapCrit: DamageGapCritRule;
  pentakill: PentakillRule;
  niuniu: NiuNiuConfig;
  jinhua: JinhuaConfig;
  damageDiff: DamageDiffConfig;
  unitPresetSnapshot: UnitPreset;
  /** Frozen copy of PersistentHook definitions at the time this round was played */
  persistentHooksSnapshot?: PersistentHook[];
}

export type MatchOutcome = 'win' | 'loss' | 'custom';
export type VoidScope = 'none' | 'all' | 'main_only';

export interface LedgerTransfer {
  fromPlayerId: string;
  toPlayerId: string;
  amountCents: number;
  category:
    | 'main'
    | 'persistent_hook'
    | 'adhoc_hook'
    | 'niuniu'
    | 'jinhua'
    | 'damage_diff'
    | 'pentakill'
    | 'bonus_fine'
    | 'side_bet';
  note: string;
}

export interface LuckySplitRecord {
  payerId: string;
  totalCents: number;
  shares: Array<{ receiverId: string; amountCents: number }>;
  seed?: number;
}

export interface NiuNiuPlayerResult {
  playerId: string;
  rawDamage: number;
  chosenDigits: string; // e.g. "21111"
  rankKey: NiuNiuRankKey;
  rankLabel: string;
  rankOrder: number;
  multiplier: number;
  isFiveSmallAndFiveKind?: boolean;
  totalCandidates: number;
  detailNote: string;
}

export interface JinhuaPlayerResult {
  playerId: string;
  rawDamage: number;
  last3Digits: string;
  rankKey: JinhuaRankKey;
  rankLabel: string;
  rankOrder: number;
  multiplier: number;
}

export interface PersistentHookResult {
  hookId: string;
  playerAId: string;
  playerBId: string;
  winnerId: string | 'draw';
  stakeCents: number;
  scoreA: number;
  scoreB: number;
  settled: boolean;
  scoreRatioA?: number;
  scoreRatioB?: number;
  weightedScoreA?: number;
  weightedScoreB?: number;
  payoutRatioA?: number;
  payoutRatioB?: number;
  payoutCents?: number;
  formulaNote?: string;
}

export interface RoundBreakdownByPlayer {
  playerId: string;
  effectiveScore: number;
  rank: number;
  mainCents: number;
  persistentHookCents: number;
  adhocHookCents: number;
  niuniuCents: number;
  jinhuaCents: number;
  damageDiffCents: number;
  pentakillCents: number;
  bonusFineCents: number;
  sideBetCents: number;
  totalCents: number;
}

export interface Team212SummaryItem {
  team: Team212Id;
  playerIds: string[];
  teamScore: number;
  isSolo: boolean;
}

export interface RoundSettlementResult {
  transfers: LedgerTransfer[];
  playerBreakdowns: RoundBreakdownByPlayer[];
  mainAppliedMultiplier: number;
  mainAppliedReasons: string[];
  luckySplits: LuckySplitRecord[];
  niuniuResults: NiuNiuPlayerResult[];
  jinhuaResults: JinhuaPlayerResult[];
  persistentHookResults: PersistentHookResult[];
  team212Summary?: Team212SummaryItem[];
  dual212Summary?: {
    blue: Team212SummaryItem[];
    red: Team212SummaryItem[];
  };
  zeroSumCheckCents: number;
}

export interface RoundInput {
  id: string;
  roundNumber: number;
  createdAt: string;
  matchOutcome: MatchOutcome;
  variantTags: string[];
  note: string;
  voidScope: VoidScope;
  voidReason?: string;
  /** Deterministic seed for lucky packet splits so edits/replays are reproducible */
  luckySeed: number;
  playerStats: RoundPlayerStats[];
  ruleSnapshot: RuleSnapshot;
  persistentHookEntries: PersistentHookRoundEntry[];
  adhocHooks: AdHocHook[];
  bonusFines: BonusFineItem[];
  sideBets: SideBet[];
}

export interface RoundRecord extends RoundInput {
  result: RoundSettlementResult;
}

export interface SettlementPayment {
  id: string;
  createdAt: string;
  fromPlayerId: string;
  toPlayerId: string;
  amountCents: number;
  note: string;
  /** Optional tag indicating mid-game checkout for a specific player */
  checkoutPlayerId?: string;
}

export interface SpecialPenaltyPreset {
  id: string;
  category: BonusFineCategory;
  label: string;
  pattern: BonusFineItem['pattern'];
  amountPerPersonCents: number;
  /** Optional flag: triggering this penalty also marks the actor as forcedBottom */
  forceBottom?: boolean;
  augmentId?: number;
  note?: string;
}

export interface HouseRuleRosterMember {
  name: string;
  role: PlayerRole;
  handicapMultiplier: number;
  handicapBonus: number;
}

export interface HouseRuleProfile {
  id: string;
  name: string;
  description: string;
  isBuiltin?: boolean;
  createdAt: string;
  updatedAt: string;
  unitPreset: UnitPreset;
  defaultRules: Omit<RuleSnapshot, 'unitPresetSnapshot' | 'persistentHooksSnapshot'>;
  defaultVariantTags: string[];
  specialPenaltyPresets: SpecialPenaltyPreset[];
  rosterDefaults?: HouseRuleRosterMember[];
}

export interface Room {
  id: string;
  name: string;
  createdAt: string;
  updatedAt: string;
  unitPreset: UnitPreset;
  defaultRules: Omit<RuleSnapshot, 'unitPresetSnapshot'>;
  players: Player[];
  persistentHooks: PersistentHook[];
  rounds: RoundRecord[];
  settlementPayments: SettlementPayment[];
  /** Optional squad house-rule profile ID applied to this room */
  houseRuleProfileId?: string;
  /** Default variant tags automatically pre-selected when starting a new round */
  defaultVariantTags?: string[];
  /** Squad custom special penalty/bounty 1-click presets available during round entry */
  customPenaltyPresets?: SpecialPenaltyPreset[];
  /**
   * 这桌以谁的分数为准，同桌所有人一致。'desktop' = 桌面助手（助手开的房自带这个标记）；
   * 'web' = 房主选了网页手记（比如要用网页独有的玩法）；不填 = 有助手的结果就用助手的。
   */
  scoreSource?: 'desktop' | 'web';
}

export interface AppStateV1 {
  schemaVersion: 1;
  activeRoomId: string;
  displayMode: DisplayCurrencyMode;
  rooms: Room[];
  /** Reusable squad custom house-rule default profiles */
  houseRuleProfiles?: HouseRuleProfile[];
  /** Default house-rule profile ID preselected when creating new rooms */
  defaultHouseRuleProfileId?: string;
}
