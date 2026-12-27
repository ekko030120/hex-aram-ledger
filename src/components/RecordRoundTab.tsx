import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  BookmarkCheck,
  Camera,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Eraser,
  Eye,
  Pencil,
  Plus,
  QrCode,
  RefreshCw,
  Save,
  ShieldAlert,
  Shuffle,
  SlidersHorizontal,
  Sparkles,
  Tag,
  Trash2,
  UserPlus,
  Users,
  X,
  Zap,
} from 'lucide-react';
import {
  formatAmount,
  formatRanch,
  fromCents,
  toCents,
} from '../engine/currency';
import { materializePenaltyPresetToBonusFine } from '../engine/houseRules';
import {
  calculateRoundSettlement,
  formatHookRatioLabel,
  normalizeHookRatio,
} from '../engine/roundEngine';
import { METRIC_META_MAP } from '../engine/scoring';
import {
  AdHocHook,
  BANNED_HEXTECH_AUGMENTS,
  BonusFineCategory,
  BonusFineItem,
  DisplayCurrencyMode,
  MainMode,
  MatchOutcome,
  MetricType,
  PersistentHook,
  PersistentHookRoundEntry,
  Room,
  RoundInput,
  RoundPlayerStats,
  RoundRecord,
  RuleSnapshot,
  SideBet,
  SpecialPenaltyPreset,
  Team10pSide,
  Team212Id,
  VARIANT_TAG_PRESETS,
  VoidScope,
} from '../engine/types';
import {
  applyMappedRowsToRoundStats,
  loadSavedSummonerBindings,
} from '../ocr/scoreboardParser';
import { hasActiveHookForPair } from '../store/ledgerHelpers';
import { MappedPlayerImportRow } from '../ocr/types';
import {
  AssistantSetupPayload,
  DownloadArtifactInfo,
  LiveTelemetryPayload,
  MatchIngestPayload,
} from '../sync/types';
import {
  ASSISTANT_MODE_LABELS,
  adjustBaseStakeForModeSwitch,
  alignStatsWithAssistantSetup,
  assistantMetric,
  assistantSetupSignature,
  assistantSetupToWebMainRule,
  computePlaceholderRenamesFromSetup,
  defaultPerMemberStakeCents,
  formatWebMainRuleLabel,
  isPlaceholderSeatName,
  isPristineDraftStats,
  matchAssistantHooksToRoomPlayers,
  reconcileAssistantHooksWithWebState,
} from '../sync/assistantSetup';
import { AmountBadge } from './AmountBadge';
import { AssistantSetupStrip } from './AssistantSetupStrip';
import { AutoEntryModal, AutoEntryTab } from './AutoEntryModal';
import { ToolkitTab } from './ToolkitTab';

interface RecordRoundTabProps {
  room: Room;
  displayMode: DisplayCurrencyMode;
  editingRound: RoundRecord | null;
  initialVariantTag?: string;
  onCancelEdit: () => void;
  onSaveRound: (input: RoundInput) => void;
  isReadOnlyView?: boolean;
  needsPinUnlock?: boolean;
  liveRoomCode?: string;
  syncServerBaseUrl?: string;
  publicOrigin?: string | null;
  livePin?: string;
  shareUrl?: string;
  inviteCopied?: boolean;
  onCopyInvite?: () => void;
  onOpenLiveSync?: () => void;
  onQuickAddPlayer?: (name: string) => Promise<{ ok: boolean; error?: string }>;
  onQuickFillFiveSeats?: () => Promise<void>;
  onRenamePlayer?: (
    playerId: string,
    newName: string,
    options?: { silent?: boolean }
  ) => void;
  onAddHook?: (hook: PersistentHook) => void;
  onUpdateHook?: (hookId: string, patch: Partial<PersistentHook>) => void;
  onDeleteHook?: (hookId: string) => void;
  pendingIngests?: MatchIngestPayload[];
  liveTelemetry?: LiveTelemetryPayload | null;
  /** Mode / groups the host currently picked in the desktop assistant (EXE). */
  assistantSetup?: AssistantSetupPayload | null;
  /** 桌面助手已经在给这桌自动算分：只显示当前分队和实时对局，不出录入表 */
  autoScored?: boolean;
  /** 用看分链接进来的朋友：同样不出录入表，他填不了 */
  watchOnly?: boolean;
  /** Whether a desktop assistant client is currently linked to this cloud room. */
  assistantConnected?: boolean;
  downloadArtifacts?: DownloadArtifactInfo[];
  onDismissIngest?: (ingestId: string) => void;
  onSaveRulesAsRoomDefault?: (
    rules: RuleSnapshot,
    variantTags: string[]
  ) => void;
}

const MAIN_MODE_OPTIONS: Array<{
  key: MainMode;
  label: string;
  desc: string;
}> = [
  { key: 'grab_1', label: '4抓1', desc: '末位向其余人让分' },
  { key: 'grab_2', label: '保三 / 排位 / 3人', desc: '1收2跑3出·2/3给1·保三·梯度' },
  { key: 'mode_212', label: '212 / 2v2', desc: '3楼单人×2分与2×积分' },
  { key: 'custom_10p', label: '10人内战', desc: '5v5胜负/伤害/护送王子' },
  { key: 'vote_culprit', label: '战犯 / 卧底', desc: '投票定扣分或抓卧底' },
  { key: 'none', label: '仅互动玩法', desc: '只算把挂/凑十/加扣分' },
];

function default212TeamForIndex(idx: number, groupLen: number): Team212Id {
  if (groupLen === 5) return idx < 2 ? 'A' : idx === 2 ? 'B' : 'C';
  if (groupLen === 4) return idx < 2 ? 'A' : 'B';
  return idx === 0 ? 'A' : idx === 1 ? 'B' : 'C';
}

function buildInitialPlayerStats(room: Room, mode: MainMode): RoundPlayerStats[] {
  const activePlayers = room.players
    .filter((p) => p.role === 'player' && p.active)
    .sort((a, b) => a.seat - b.seat);
  const selected =
    activePlayers.length > 0 ? activePlayers : room.players.slice(0, 5);
  const half = Math.ceil(selected.length / 2);

  return selected.map((p, idx) => {
    const team10p: Team10pSide = idx < half ? 'blue' : 'red';
    const team212: Team212Id =
      selected.length > 5
        ? default212TeamForIndex(
            idx < half ? idx : idx - half,
            idx < half ? half : selected.length - half
          )
        : default212TeamForIndex(idx, selected.length);

    return {
      playerId: p.id,
      damage: 0,
      damageTaken: 0,
      gold: 0,
      kills: 0,
      deaths: 0,
      assists: 0,
      healing: 0,
      heartsteelStacks: 0,
      customScore: 0,
      pentakills: 0,
      forcedBottom: false,
      handicapMultiplier: p.handicapMultiplier,
      handicapBonus: p.handicapBonus,
      team212,
      team10p,
      isPrince: mode === 'custom_10p' && (idx === 0 || idx === half),
      votesReceived: 0,
      isUndercover: false,
    };
  });
}

function normalizeEscortPrinces(stats: RoundPlayerStats[]): RoundPlayerStats[] {
  const half = Math.ceil(stats.length / 2);
  const withSides = stats.map((s, idx) => ({
    ...s,
    team10p: (s.team10p ?? (idx < half ? 'blue' : 'red')) as Team10pSide,
  }));
  const firstBluePrince =
    withSides.find((s) => s.team10p === 'blue' && s.isPrince)?.playerId ??
    withSides.find((s) => s.team10p === 'blue')?.playerId;
  const firstRedPrince =
    withSides.find((s) => s.team10p === 'red' && s.isPrince)?.playerId ??
    withSides.find((s) => s.team10p === 'red')?.playerId;

  return withSides.map((s) => ({
    ...s,
    isPrince: s.playerId === firstBluePrince || s.playerId === firstRedPrince,
  }));
}

/**
 * Re-arranges a draft to the desktop assistant's current setup: same main mode, damage × personal
 * factor scoring, and the same groups for every table player that can be matched by name.
 */
function applyAssistantSetupToRoundInput(
  prev: RoundInput,
  setup: AssistantSetupPayload,
  roomPlayers: Room['players'],
  bindings: Record<string, string>
): { draft: RoundInput; matchedCount: number; unmatchedNames: string[] } {
  const prevMode = prev.ruleSnapshot.main.mode;
  const mappedRule = assistantSetupToWebMainRule(
    setup,
    prevMode,
    prev.ruleSnapshot.main.grab2Variant
  );
  const nextMode = mappedRule.mode;
  const nextBaseStake = adjustBaseStakeForModeSwitch(
    prev.ruleSnapshot.main.baseStakeCents,
    prevMode,
    nextMode,
    prev.ruleSnapshot.main.grab1PayoutStyle,
    prev.ruleSnapshot.main.custom10pVariant
  );
  const hasFactors = setup.players.some(
    (p) => !p.excluded && p.factorPct > 0 && p.factorPct !== 100
  );
  const aligned = alignStatsWithAssistantSetup(prev.playerStats, setup, roomPlayers, bindings);
  const nextRules: RuleSnapshot = {
    ...prev.ruleSnapshot,
    main: {
      ...prev.ruleSnapshot.main,
      mode: nextMode,
      grab2Variant: mappedRule.grab2Variant,
      baseStakeCents: nextBaseStake,
    },
    metric: assistantMetric(prev.ruleSnapshot.metric, hasFactors),
  };
  let nextStats = aligned.playerStats;
  if (nextMode === 'custom_10p' && nextRules.main.custom10pVariant === 'escort_prince') {
    nextStats = normalizeEscortPrinces(nextStats);
  }
  return {
    draft: { ...prev, ruleSnapshot: nextRules, playerStats: nextStats },
    matchedCount: aligned.matchedCount,
    unmatchedNames: aligned.unmatchedNames,
  };
}

function generateDraftId(prefix: string): string {
  return `${prefix}_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
}

function createFreshDraft(room: Room, initialVariantTag?: string): RoundInput {
  const nextNum =
    room.rounds.reduce((max, r) => Math.max(max, r.roundNumber), 0) + 1;
  const rulesCopy: RuleSnapshot = JSON.parse(
    JSON.stringify({
      ...room.defaultRules,
      unitPresetSnapshot: room.unitPreset,
      persistentHooksSnapshot: room.persistentHooks,
    })
  );

  const baseTags = Array.isArray(room.defaultVariantTags)
    ? [...room.defaultVariantTags]
    : [];
  if (initialVariantTag && !baseTags.includes(initialVariantTag)) {
    baseTags.push(initialVariantTag);
  }

  return {
    id: generateDraftId('round'),
    roundNumber: nextNum,
    createdAt: new Date().toISOString(),
    matchOutcome: 'win',
    variantTags: baseTags,
    note: '',
    voidScope: 'none',
    voidReason: '',
    luckySeed: Math.floor(Math.random() * 1_000_000) + 1,
    playerStats: buildInitialPlayerStats(room, rulesCopy.main.mode),
    ruleSnapshot: rulesCopy,
    persistentHookEntries: [],
    adhocHooks: [],
    bonusFines: [],
    sideBets: [],
  };
}

type SidePanelKey =
  | 'hooks'
  | 'niuniu'
  | 'jinhua'
  | 'damageDiff'
  | 'fines'
  | 'sideBets';

export const RecordRoundTab: React.FC<RecordRoundTabProps> = ({
  room,
  displayMode,
  editingRound,
  initialVariantTag,
  onCancelEdit,
  onSaveRound,
  isReadOnlyView = false,
  needsPinUnlock = false,
  liveRoomCode,
  syncServerBaseUrl,
  publicOrigin,
  livePin,
  shareUrl,
  inviteCopied = false,
  onCopyInvite,
  onOpenLiveSync,
  onQuickAddPlayer,
  onQuickFillFiveSeats,
  onRenamePlayer,
  onAddHook,
  onUpdateHook,
  onDeleteHook,
  pendingIngests = [],
  liveTelemetry = null,
  assistantSetup = null,
  autoScored = false,
  watchOnly = false,
  assistantConnected = false,
  downloadArtifacts = [],
  onDismissIngest,
  onSaveRulesAsRoomDefault,
}) => {
  const [draft, setDraft] = useState<RoundInput>(() =>
    editingRound
      ? JSON.parse(JSON.stringify(editingRound))
      : createFreshDraft(room, initialVariantTag)
  );

  // Incrementally sync newly seated/removed active players without wiping typed stats
  const [prevActiveRosterIds, setPrevActiveRosterIds] = useState<string[]>(() =>
    room.players
      .filter((p) => p.role === 'player' && p.active)
      .map((p) => p.id)
  );
  const currentActiveRosterIds = room.players
    .filter((p) => p.role === 'player' && p.active)
    .map((p) => p.id);
  const rosterChanged =
    !editingRound &&
    (currentActiveRosterIds.length !== prevActiveRosterIds.length ||
      currentActiveRosterIds.some((id, idx) => id !== prevActiveRosterIds[idx]));

  if (rosterChanged) {
    setPrevActiveRosterIds(currentActiveRosterIds);
    const prevSet = new Set(prevActiveRosterIds);
    const addedIds = currentActiveRosterIds.filter((id) => !prevSet.has(id));
    setDraft((prev) => {
      let nextStats = prev.playerStats.filter((s) => {
        const pl = room.players.find((p) => p.id === s.playerId);
        return Boolean(pl && (pl.active || pl.role === 'spectator'));
      });
      for (const addedId of addedIds) {
        if (nextStats.some((s) => s.playerId === addedId)) continue;
        const pl = room.players.find((p) => p.id === addedId);
        if (!pl) continue;
        const blueCount = nextStats.filter((s) => s.team10p === 'blue').length;
        const redCount = nextStats.length - blueCount;
        const nextSide: Team10pSide =
          pl.team10p ?? (blueCount <= redCount ? 'blue' : 'red');
        const sameSideCount = nextSide === 'blue' ? blueCount : redCount;
        nextStats = [
          ...nextStats,
          {
            playerId: pl.id,
            damage: 0,
            damageTaken: 0,
            gold: 0,
            kills: 0,
            deaths: 0,
            assists: 0,
            healing: 0,
            heartsteelStacks: 0,
            customScore: 0,
            pentakills: 0,
            forcedBottom: false,
            handicapMultiplier: pl.handicapMultiplier,
            handicapBonus: pl.handicapBonus,
            team212:
              prev.ruleSnapshot.main.mode === 'custom_10p'
                ? default212TeamForIndex(sameSideCount, 5)
                : default212TeamForIndex(nextStats.length, nextStats.length + 1),
            team10p: nextSide,
            isPrince: false,
            votesReceived: 0,
            isUndercover: false,
          },
        ];
      }
      if (
        prev.ruleSnapshot.main.mode === 'custom_10p' &&
        prev.ruleSnapshot.main.custom10pVariant === 'escort_prince'
      ) {
        nextStats = normalizeEscortPrinces(nextStats);
      }
      return { ...prev, playerStats: nextStats };
    });
  }

  const [openSidePanel, setOpenSidePanel] = useState<SidePanelKey | null>(null);
  const [showAllSidePots, setShowAllSidePots] = useState<boolean>(false);
  const [showRosterPicker, setShowRosterPicker] = useState<boolean>(false);
  const [showRuleEditor, setShowRuleEditor] = useState<boolean>(() =>
    Boolean(editingRound || initialVariantTag)
  );
  const [showRuleMultipliers, setShowRuleMultipliers] = useState<boolean>(false);
  const [showRoundExtras, setShowRoundExtras] = useState<boolean>(() =>
    Boolean(editingRound)
  );
  const [showAdvancedCols, setShowAdvancedCols] = useState<boolean>(() =>
    Boolean(editingRound)
  );
  const [showMoreTools, setShowMoreTools] = useState<boolean>(false);
  const [showDetailedBreakdown, setShowDetailedBreakdown] = useState<boolean>(false);
  const [autoEntryOpen, setAutoEntryOpen] = useState(false);
  const [autoEntryTab, setAutoEntryTab] = useState<AutoEntryTab>('ocr');
  const [autoEntryIngest, setAutoEntryIngest] =
    useState<MatchIngestPayload | null>(null);
  const [autoOpenOnIngest, setAutoOpenOnIngest] = useState<boolean>(() => {
    if (typeof window === 'undefined') return true;
    try {
      const saved = window.localStorage.getItem('hex_aram_auto_open_ingest_v1');
      return saved === null ? true : saved === '1';
    } catch {
      return true;
    }
  });
  const seenIngestIdsRef = useRef<Set<string>>(
    new Set(pendingIngests.map((i) => i.id))
  );
  const [importFeedback, setImportFeedback] = useState<string | null>(null);
  const [pendingConsumeIngestId, setPendingConsumeIngestId] = useState<string | null>(null);
  const [assistantAlignNote, setAssistantAlignNote] = useState<string | null>(null);
  const [zeroSaveArmed, setZeroSaveArmed] = useState(false);
  const hooksSectionRef = useRef<HTMLDivElement | null>(null);

  // Follow the desktop assistant: when the host switches 2+2+1 / 2+2 / 个人赛 / 十人, enters
  // ChampSelect (1F-5F floors), or redraws groups, re-arrange a still-empty draft the same way
  // (never touches typed numbers; on a fresh 0-round room with factory placeholders, also syncs seat names).
  const lastAutoAlignSigRef = useRef<string>('');
  useEffect(() => {
    if (!assistantSetup || isReadOnlyView || editingRound) return;
    const sig = assistantSetupSignature(assistantSetup);
    if (!sig || sig === lastAutoAlignSigRef.current) return;
    const pristine = isPristineDraftStats(draft.playerStats);
    const timer = setTimeout(() => {
      lastAutoAlignSigRef.current = sig;
      const label = ASSISTANT_MODE_LABELS[assistantSetup.mode];
      if (!pristine) {
        setAssistantAlignNote(
          `电脑助手已改为「${label}」；本局已经填了数据，没有自动调整，需要时点右侧按钮`
        );
        return;
      }
      const bindings = loadSavedSummonerBindings();
      let effectiveRoomPlayers = room.players;
      let renamedCount = 0;
      if (room.rounds.length === 0 && onRenamePlayer) {
        const renames = computePlaceholderRenamesFromSetup(assistantSetup, room.players);
        if (renames.length > 0) {
          const renameMap = new Map<string, string>();
          for (const r of renames) {
            onRenamePlayer(r.playerId, r.newName, { silent: true });
            renameMap.set(r.playerId, r.newName);
          }
          renamedCount = renameMap.size;
          effectiveRoomPlayers = room.players.map((p) =>
            renameMap.has(p.id) ? { ...p, name: renameMap.get(p.id)! } : p
          );
        }
      }
      const previewAlign = alignStatsWithAssistantSetup(
        draft.playerStats,
        assistantSetup,
        effectiveRoomPlayers,
        bindings
      );
      setDraft((prev) =>
        applyAssistantSetupToRoundInput(
          prev,
          assistantSetup,
          effectiveRoomPlayers,
          bindings
        ).draft
      );
      const floorPart = assistantSetup.floorOrdered ? '与选人楼层分组' : '和分组';
      const renameSuffix =
        renamedCount > 0 ? `（已同步 ${renamedCount} 个座位名）` : '';
      if (
        previewAlign.matchedCount > 0 &&
        previewAlign.unmatchedNames.length === 0
      ) {
        setAssistantAlignNote(
          `已自动跟随电脑助手的「${label}」模式${floorPart}${renameSuffix}`
        );
      } else if (previewAlign.matchedCount > 0) {
        setAssistantAlignNote(
          `已切到「${label}」并同步 ${previewAlign.matchedCount} 人${renameSuffix}；${previewAlign.unmatchedNames.join('、')} 待匹配`
        );
      } else {
        setAssistantAlignNote(
          `已切到「${label}」，当前座位名与助手不同，可点右侧按钮同步或赛后导入时自动匹配`
        );
      }
    }, 0);
    return () => clearTimeout(timer);
  }, [
    assistantSetup,
    draft.playerStats,
    editingRound,
    isReadOnlyView,
    onRenamePlayer,
    room.players,
    room.rounds.length,
  ]);

  const handleAlignWithAssistant = () => {
    if (!assistantSetup || isReadOnlyView) return;
    const bindings = loadSavedSummonerBindings();
    // 1. If web room still uses factory placeholder seat names (e.g. 1楼·大飞..5楼·小天), sync them to real summoner names
    const renames = onRenamePlayer
      ? computePlaceholderRenamesFromSetup(assistantSetup, room.players)
      : [];
    const renameMap = new Map<string, string>();
    for (const r of renames) {
      onRenamePlayer?.(r.playerId, r.newName, { silent: true });
      renameMap.set(r.playerId, r.newName);
    }
    const effectiveRoomPlayers =
      renameMap.size > 0
        ? room.players.map((p) =>
            renameMap.has(p.id) ? { ...p, name: renameMap.get(p.id)! } : p
          )
        : room.players;

    // 2. Align mode, groups, and personal factors
    const res = applyAssistantSetupToRoundInput(
      draft,
      assistantSetup,
      effectiveRoomPlayers,
      bindings
    );

    // 3. Also sync active desktop hooks (持续把挂 → persistentHooks, 单局单挑 → adhocHooks)
    const matchedHooks = matchAssistantHooksToRoomPlayers(
      assistantSetup,
      effectiveRoomPlayers,
      bindings
    );
    const baseStake = defaultPerMemberStakeCents(res.draft.ruleSnapshot.main);
    const hookPlan = reconcileAssistantHooksWithWebState(
      matchedHooks,
      room.persistentHooks,
      res.draft.adhocHooks,
      {
        baseStakeCents: baseStake,
        generateId: generateDraftId,
        allowPersistentCreate: Boolean(onAddHook),
        allowPersistentUpdate: Boolean(onUpdateHook),
      }
    );
    for (const created of hookPlan.persistentToAdd) {
      onAddHook?.(created);
    }
    for (const upd of hookPlan.persistentToUpdate) {
      onUpdateHook?.(upd.hookId, upd.patch);
    }
    const nextAdhocHooks = hookPlan.nextAdhocHooks;
    const syncedPersistHooks = hookPlan.syncedPersistCount;
    const syncedSingleRoundHooks = hookPlan.syncedSingleRoundCount;

    setDraft({
      ...res.draft,
      adhocHooks: nextAdhocHooks,
    });
    if (syncedPersistHooks > 0 || syncedSingleRoundHooks > 0) {
      setOpenSidePanel('hooks');
    }
    const label = ASSISTANT_MODE_LABELS[assistantSetup.mode];
    const extras: string[] = [];
    if (renames.length > 0) extras.push(`同步替换了 ${renames.length} 个占位座位名`);
    if (syncedPersistHooks + syncedSingleRoundHooks > 0) {
      extras.push(`同步 ${syncedPersistHooks + syncedSingleRoundHooks} 条把挂/单挑`);
    }
    const extraSuffix = extras.length > 0 ? `（${extras.join('，')}）` : '';
    setAssistantAlignNote(
      res.unmatchedNames.length > 0
        ? `已切到「${label}」并排好 ${res.matchedCount} 人${extraSuffix}；${res.unmatchedNames.join('、')} 在网页桌上没找到同名座位，赛后导入时会再按助手分组确认`
        : `已按电脑助手的「${label}」模式和分组排好本局${extraSuffix}`
    );
  };

  const handleToggleAutoOpenOnIngest = (next: boolean) => {
    setAutoOpenOnIngest(next);
    if (typeof window !== 'undefined') {
      try {
        window.localStorage.setItem('hex_aram_auto_open_ingest_v1', next ? '1' : '0');
      } catch {
        // ignore
      }
    }
  };

  useEffect(() => {
    if (!autoOpenOnIngest) {
      for (const ing of pendingIngests) {
        seenIngestIdsRef.current.add(ing.id);
      }
      return;
    }
    const newlyArrived = pendingIngests.filter(
      (ing) => !seenIngestIdsRef.current.has(ing.id)
    );
    if (
      newlyArrived.length === 0 ||
      isReadOnlyView ||
      editingRound ||
      autoEntryOpen
    ) {
      return;
    }
    const latest = newlyArrived[newlyArrived.length - 1];
    // Mark seen INSIDE timer callback so React 19 StrictMode cleanup does not swallow newly arrived ingests
    const timer = setTimeout(() => {
      for (const ing of newlyArrived) {
        seenIngestIdsRef.current.add(ing.id);
      }
      setAutoEntryTab('lcu');
      setAutoEntryIngest(latest);
      setAutoEntryOpen(true);
    }, 0);
    return () => clearTimeout(timer);
  }, [autoEntryOpen, autoOpenOnIngest, editingRound, isReadOnlyView, pendingIngests]);
  const [quickAddOpen, setQuickAddOpen] = useState(false);
  const [quickPlayerName, setQuickPlayerName] = useState('');
  const [quickAddBusy, setQuickAddBusy] = useState(false);
  const [quickAddError, setQuickAddError] = useState<string | null>(null);
  const [renamingPlayerId, setRenamingPlayerId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState('');
  const [quickHookOpen, setQuickHookOpen] = useState(false);
  const [qhPlayerA, setQhPlayerA] = useState('');
  const [qhPlayerB, setQhPlayerB] = useState('');
  const [qhStake, setQhStake] = useState('');
  const [qhScoreA, setQhScoreA] = useState('1');
  const [qhScoreB, setQhScoreB] = useState('1');
  const [qhPayoutA, setQhPayoutA] = useState('1');
  const [qhPayoutB, setQhPayoutB] = useState('1');
  const [qhIgnoreHandicap, setQhIgnoreHandicap] = useState(false);
  const [qhNote, setQhNote] = useState('');

  const startInlineRename = (playerId: string, currentName: string) => {
    if (isReadOnlyView || !onRenamePlayer) return;
    setRenamingPlayerId(playerId);
    setRenameDraft(currentName);
  };

  const commitInlineRename = (playerId: string) => {
    const clean = renameDraft.trim();
    if (clean && onRenamePlayer) {
      onRenamePlayer(playerId, clean);
    }
    setRenamingPlayerId(null);
    setRenameDraft('');
  };

  const assign22PlusOutside = () => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      playerStats: prev.playerStats.map((s, idx) => ({
        ...s,
        team212: idx < 2 ? 'A' : idx < 4 ? 'B' : 'OUT',
      })),
    }));
  };

  const scrollToHooksPanel = () => {
    setTimeout(() => {
      hooksSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }, 30);
  };

  const openQuickHookCreator = (preferPlayerId?: string) => {
    if (isReadOnlyView || draft.playerStats.length < 2) return;
    const outStat = draft.playerStats.find((s) => s.team212 === 'OUT');
    const aId = preferPlayerId || outStat?.playerId || draft.playerStats[0].playerId;
    const bId =
      draft.playerStats.find((s) => s.playerId !== aId)?.playerId ||
      draft.playerStats[0].playerId;
    setQhPlayerA(aId);
    setQhPlayerB(bId);
    setQhStake(String(fromCents(defaultPerMemberStakeCents(draft.ruleSnapshot.main))));
    setQhScoreA('1');
    setQhScoreB('1');
    setQhPayoutA('1');
    setQhPayoutB('1');
    setQhIgnoreHandicap(false);
    setQhNote(outStat && !preferPlayerId ? '场外把挂' : '');
    setQuickHookOpen(true);
    setOpenSidePanel('hooks');
    scrollToHooksPanel();
  };

  const isQuickHookPairAlreadyActive = useMemo(
    () =>
      Boolean(qhPlayerA && qhPlayerB && qhPlayerA !== qhPlayerB) &&
      hasActiveHookForPair(room.persistentHooks, qhPlayerA, qhPlayerB),
    [qhPlayerA, qhPlayerB, room.persistentHooks]
  );

  const handleSubmitQuickHook = (e: React.FormEvent) => {
    e.preventDefault();
    if (
      isReadOnlyView ||
      !onAddHook ||
      !qhPlayerA ||
      !qhPlayerB ||
      qhPlayerA === qhPlayerB ||
      isQuickHookPairAlreadyActive
    ) {
      return;
    }
    const stakeCents = Math.max(
      1,
      toCents(Number(qhStake) || fromCents(defaultPerMemberStakeCents(draft.ruleSnapshot.main)))
    );
    const srA = normalizeHookRatio(Number(qhScoreA));
    const srB = normalizeHookRatio(Number(qhScoreB));
    const prA = normalizeHookRatio(Number(qhPayoutA));
    const prB = normalizeHookRatio(Number(qhPayoutB));
    onAddHook({
      id: generateDraftId('hook'),
      playerAId: qhPlayerA,
      playerBId: qhPlayerB,
      stakeCents,
      metric: 'inherit',
      active: true,
      createdAt: new Date().toISOString(),
      note: qhNote.trim() || undefined,
      scoreRatioA: srA,
      scoreRatioB: srB,
      payoutRatioA: prA,
      payoutRatioB: prB,
      ...(qhIgnoreHandicap ? { ignoreHandicap: true } : {}),
    });
    setQuickHookOpen(false);
    setQhIgnoreHandicap(false);
    setQhNote('');
  };

  const handleQuickAddSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!onQuickAddPlayer || isReadOnlyView) return;
    const clean = quickPlayerName.trim();
    if (!clean) return;
    setQuickAddBusy(true);
    setQuickAddError(null);
    const res = await onQuickAddPlayer(clean);
    setQuickAddBusy(false);
    if (res.ok) {
      setQuickPlayerName('');
    } else {
      setQuickAddError(res.error || '添加队友失败，请稍后重试。');
    }
  };

  const playersById = useMemo(
    () => new Map(room.players.map((p) => [p.id, p])),
    [room.players]
  );

  const nameOf = (id: string) => playersById.get(id)?.name ?? id;

  const hooksForDraft = useMemo(
    () =>
      editingRound && Array.isArray(draft.ruleSnapshot.persistentHooksSnapshot)
        ? draft.ruleSnapshot.persistentHooksSnapshot
        : room.persistentHooks,
    [
      editingRound,
      draft.ruleSnapshot.persistentHooksSnapshot,
      room.persistentHooks,
    ]
  );

  const effectiveDraft = useMemo<RoundInput>(() => {
    if (editingRound) return draft;
    const nextRoundNumber =
      room.rounds.reduce((max, r) => Math.max(max, r.roundNumber), 0) + 1;
    const overrideMap = new Map(
      draft.persistentHookEntries.map((e) => [e.hookId, e])
    );
    const mergedHookEntries: PersistentHookRoundEntry[] = hooksForDraft.map(
      (h) =>
        overrideMap.get(h.id) ?? {
          hookId: h.id,
          enabled: h.active,
          overrideWinner: 'auto',
        }
    );
    const validStats = draft.playerStats.filter((s) =>
      playersById.has(s.playerId)
    );
    const safePlayerStats =
      validStats.length >= 2
        ? validStats
        : buildInitialPlayerStats(room, draft.ruleSnapshot.main.mode);
    return {
      ...draft,
      roundNumber: nextRoundNumber,
      playerStats: safePlayerStats,
      ruleSnapshot: {
        ...draft.ruleSnapshot,
        unitPresetSnapshot: room.unitPreset,
        persistentHooksSnapshot: hooksForDraft,
      },
      persistentHookEntries: mergedHookEntries,
    };
  }, [draft, editingRound, hooksForDraft, playersById, room]);

  const preview = useMemo(
    () => calculateRoundSettlement(effectiveDraft, room.players, hooksForDraft),
    [effectiveDraft, room.players, hooksForDraft]
  );

  const rules = draft.ruleSnapshot;
  const metricMeta = METRIC_META_MAP[rules.metric.metricType];
  const hasEnoughPlayers = effectiveDraft.playerStats.length >= 2;
  const hasEnoughRoomPlayers = room.players.length >= 2;

  const hasAnyTypedStats = useMemo(
    () =>
      draft.playerStats.some(
        (s) =>
          s.damage > 0 ||
          s.damageTaken > 0 ||
          s.gold > 0 ||
          s.kills > 0 ||
          s.deaths > 0 ||
          s.assists > 0 ||
          s.healing > 0 ||
          s.heartsteelStacks > 0 ||
          s.customScore !== 0 ||
          s.pentakills > 0 ||
          s.forcedBottom ||
          (s.votesReceived ?? 0) > 0 ||
          Boolean(s.isUndercover)
      ),
    [draft.playerStats]
  );

  const showAdvancedColumns = showAdvancedCols;

  const updateRules = (updater: (r: RuleSnapshot) => RuleSnapshot) => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      ruleSnapshot: updater(prev.ruleSnapshot),
    }));
  };

  const updatePlayerStat = (
    playerId: string,
    patch: Partial<RoundPlayerStats>
  ) => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      playerStats: prev.playerStats.map((s) =>
        s.playerId === playerId ? { ...s, ...patch } : s
      ),
    }));
  };

  const toggleParticipant = (playerId: string) => {
    if (isReadOnlyView) return;
    setDraft((prev) => {
      const exists = prev.playerStats.some((s) => s.playerId === playerId);
      if (exists) {
        if (prev.playerStats.length <= 2) return prev;
        const remaining = prev.playerStats.filter((s) => s.playerId !== playerId);
        return {
          ...prev,
          playerStats:
            prev.ruleSnapshot.main.mode === 'custom_10p' &&
            prev.ruleSnapshot.main.custom10pVariant === 'escort_prince'
              ? normalizeEscortPrinces(remaining)
              : remaining,
        };
      }
      const pl = playersById.get(playerId);
      const nextIdx = prev.playerStats.length;
      const blueCount = prev.playerStats.filter((s) => s.team10p === 'blue').length;
      const redCount = prev.playerStats.length - blueCount;
      const nextSide: Team10pSide = blueCount <= redCount ? 'blue' : 'red';
      const sameSideCount = nextSide === 'blue' ? blueCount : redCount;
      const newStat: RoundPlayerStats = {
        playerId,
        damage: 0,
        damageTaken: 0,
        gold: 0,
        kills: 0,
        deaths: 0,
        assists: 0,
        healing: 0,
        heartsteelStacks: 0,
        customScore: 0,
        pentakills: 0,
        forcedBottom: false,
        handicapMultiplier: pl?.handicapMultiplier ?? 1,
        handicapBonus: pl?.handicapBonus ?? 0,
        team212:
          prev.ruleSnapshot.main.mode === 'custom_10p'
            ? default212TeamForIndex(sameSideCount, 5)
            : default212TeamForIndex(nextIdx, nextIdx + 1),
        team10p: nextSide,
        isPrince: false,
        votesReceived: 0,
        isUndercover: false,
      };
      const added = [...prev.playerStats, newStat];
      return {
        ...prev,
        playerStats:
          prev.ruleSnapshot.main.mode === 'custom_10p' &&
          prev.ruleSnapshot.main.custom10pVariant === 'escort_prince'
            ? normalizeEscortPrinces(added)
            : added,
      };
    });
  };

  const assignDual212BySeat = () => {
    if (isReadOnlyView) return;
    setDraft((prev) => {
      const half = Math.ceil(prev.playerStats.length / 2);
      const blueIds = prev.playerStats
        .filter((s, i) => (s.team10p ? s.team10p === 'blue' : i < half))
        .map((s) => s.playerId);
      const redIds = prev.playerStats
        .filter((s, i) => (s.team10p ? s.team10p === 'red' : i >= half))
        .map((s) => s.playerId);
      return {
        ...prev,
        playerStats: prev.playerStats.map((s) => {
          const bIdx = blueIds.indexOf(s.playerId);
          if (bIdx >= 0) {
            return {
              ...s,
              team10p: 'blue',
              team212: default212TeamForIndex(bIdx, blueIds.length),
            };
          }
          const rIdx = redIds.indexOf(s.playerId);
          return {
            ...s,
            team10p: 'red',
            team212: default212TeamForIndex(Math.max(0, rIdx), redIds.length),
          };
        }),
      };
    });
  };

  const randomizeDual212Teams = () => {
    if (isReadOnlyView) return;
    const makeSlots = (n: number): Team212Id[] => {
      const slots: Team212Id[] =
        n === 4
          ? ['A', 'A', 'B', 'B']
          : n === 5
          ? ['A', 'A', 'B', 'C', 'C']
          : Array.from({ length: n }, (_, i) =>
              i % 3 === 0 ? 'A' : i % 3 === 1 ? 'B' : 'C'
            );
      for (let i = slots.length - 1; i > 0; i--) {
        const j = Math.floor(Math.random() * (i + 1));
        [slots[i], slots[j]] = [slots[j], slots[i]];
      }
      return slots;
    };
    setDraft((prev) => {
      const half = Math.ceil(prev.playerStats.length / 2);
      const blueIds = prev.playerStats
        .filter((s, i) => (s.team10p ? s.team10p === 'blue' : i < half))
        .map((s) => s.playerId);
      const redIds = prev.playerStats
        .filter((s, i) => (s.team10p ? s.team10p === 'red' : i >= half))
        .map((s) => s.playerId);
      const blueSlots = makeSlots(blueIds.length);
      const redSlots = makeSlots(redIds.length);
      return {
        ...prev,
        playerStats: prev.playerStats.map((s) => {
          const bIdx = blueIds.indexOf(s.playerId);
          if (bIdx >= 0) return { ...s, team10p: 'blue', team212: blueSlots[bIdx] };
          const rIdx = redIds.indexOf(s.playerId);
          return { ...s, team10p: 'red', team212: redSlots[Math.max(0, rIdx)] };
        }),
      };
    });
  };

  const selectSidePrince = (playerId: string) => {
    if (isReadOnlyView) return;
    setDraft((prev) => {
      const target = prev.playerStats.find((s) => s.playerId === playerId);
      if (!target) return prev;
      const targetSide = target.team10p ?? 'blue';
      return {
        ...prev,
        playerStats: prev.playerStats.map((s) => {
          const side = s.team10p ?? 'blue';
          if (side !== targetSide) return s;
          return { ...s, isPrince: s.playerId === playerId };
        }),
      };
    });
  };

  const assign212BySeat = () => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      playerStats: prev.playerStats.map((s, idx) => ({
        ...s,
        team212:
          prev.playerStats.length === 4
            ? idx < 2
              ? 'A'
              : 'B'
            : idx < 2
            ? 'A'
            : idx === 2
            ? 'B'
            : 'C',
      })),
    }));
  };

  const randomize212Teams = () => {
    if (isReadOnlyView) return;
    setDraft((prev) => {
      const n = prev.playerStats.length;
      const slots: Team212Id[] =
        n === 4
          ? ['A', 'A', 'B', 'B']
          : n === 5
          ? ['A', 'A', 'B', 'C', 'C']
          : prev.playerStats.map((_, i) =>
              i % 3 === 0 ? 'A' : i % 3 === 1 ? 'B' : 'C'
            );
      for (let i = slots.length - 1; i > 0; i--) {
        const j = Math.floor(Math.random() * (i + 1));
        [slots[i], slots[j]] = [slots[j], slots[i]];
      }
      return {
        ...prev,
        playerStats: prev.playerStats.map((s, idx) => ({
          ...s,
          team212: slots[idx],
        })),
      };
    });
  };

  const fillSimulatedData = () => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      luckySeed: Math.floor(Math.random() * 1_000_000) + 1,
      playerStats: prev.playerStats.map((s) => ({
        ...s,
        damage: Math.floor(18000 + Math.random() * 48000),
        damageTaken: Math.floor(16000 + Math.random() * 34000),
        gold: Math.floor(11000 + Math.random() * 6500),
        kills: Math.floor(3 + Math.random() * 15),
        deaths: Math.floor(3 + Math.random() * 11),
        assists: Math.floor(8 + Math.random() * 20),
        healing: Math.floor(500 + Math.random() * 12000),
        heartsteelStacks: Math.floor(150 + Math.random() * 700),
        customScore: Math.floor(1 + Math.random() * 12),
      })),
    }));
  };

  const clearTypedStats = () => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      playerStats: prev.playerStats.map((s) => ({
        ...s,
        damage: 0,
        damageTaken: 0,
        gold: 0,
        kills: 0,
        deaths: 0,
        assists: 0,
        healing: 0,
        heartsteelStacks: 0,
        customScore: 0,
        pentakills: 0,
        forcedBottom: false,
        votesReceived: 0,
        isUndercover: false,
      })),
    }));
  };

  const toggleVariantTag = (tag: string) => {
    if (isReadOnlyView) return;
    setDraft((prev) => ({
      ...prev,
      variantTags: prev.variantTags.includes(tag)
        ? prev.variantTags.filter((t) => t !== tag)
        : [...prev.variantTags, tag],
    }));
  };

  const addQuickBannedAugmentFine = (augmentId: number) => {
    if (isReadOnlyView || !hasEnoughPlayers) return;
    const aug = BANNED_HEXTECH_AUGMENTS.find((a) => a.id === augmentId);
    if (!aug || draft.playerStats.length === 0) return;
    const defaultActor = draft.playerStats[0].playerId;
    const fine: BonusFineItem = {
      id: generateDraftId('fine'),
      category: 'banned_augment',
      label: `禁炸违约：${aug.cnName}(${aug.id} ${aug.tier})`,
      pattern: 'one_pays_others',
      actorId: defaultActor,
      targetIds: [],
      amountPerPersonCents: defaultPerMemberStakeCents(rules.main),
      augmentId: aug.id,
    };
    setDraft((prev) => ({
      ...prev,
      variantTags: prev.variantTags.includes('禁炸局')
        ? prev.variantTags
        : [...prev.variantTags, '禁炸局'],
      bonusFines: [...prev.bonusFines, fine],
    }));
    setOpenSidePanel('fines');
  };

  const addQuickFineOrBonus = (
    category: BonusFineCategory,
    label: string,
    pattern: BonusFineItem['pattern']
  ) => {
    if (isReadOnlyView || draft.playerStats.length < 2) return;
    const item: BonusFineItem = {
      id: generateDraftId('bf'),
      category,
      label,
      pattern,
      actorId: draft.playerStats[0].playerId,
      targetIds: pattern === 'direct' ? [draft.playerStats[1].playerId] : [],
      amountPerPersonCents: defaultPerMemberStakeCents(rules.main),
    };
    setDraft((prev) => ({
      ...prev,
      bonusFines: [...prev.bonusFines, item],
    }));
  };

  const addCustomPenaltyPreset = (preset: SpecialPenaltyPreset) => {
    if (isReadOnlyView || draft.playerStats.length < 2) return;
    const actorId = draft.playerStats[0].playerId;
    const fallbackTarget = draft.playerStats[1]?.playerId;
    const item = materializePenaltyPresetToBonusFine(
      preset,
      actorId,
      fallbackTarget
    );
    setDraft((prev) => ({
      ...prev,
      bonusFines: [...prev.bonusFines, item],
      playerStats: preset.forceBottom
        ? prev.playerStats.map((s) =>
            s.playerId === actorId ? { ...s, forcedBottom: true } : s
          )
        : prev.playerStats,
    }));
    setOpenSidePanel('fines');
  };

  const handleConfirmAutoImport = (payload: {
    mappings: MappedPlayerImportRow[];
    matchOutcome: MatchOutcome | null;
    autoFlagBannedAugments: boolean;
    consumedIngestId?: string;
    renamePlaceholders?: boolean;
  }) => {
    if (isReadOnlyView) return;
    // Automatically replace factory placeholder seat names (e.g. 1楼·大飞..5楼·小天) with real summoner names when requested
    let renamedCount = 0;
    if (payload.renamePlaceholders && onRenamePlayer) {
      const taken = new Set(
        room.players
          .filter((p) => !isPlaceholderSeatName(p.name))
          .map((p) => p.name.trim().toLowerCase())
      );
      for (const row of payload.mappings) {
        if (!row.targetPlayerId) continue;
        const target = playersById.get(row.targetPlayerId);
        if (!target || !isPlaceholderSeatName(target.name)) continue;
        const clean = (row.displayName || row.sourceName.split('#')[0]).trim().slice(0, 24);
        if (!clean || isPlaceholderSeatName(clean) || taken.has(clean.toLowerCase())) {
          continue;
        }
        taken.add(clean.toLowerCase());
        onRenamePlayer(row.targetPlayerId, clean, { silent: true });
        renamedCount += 1;
      }
    }
    // A game pushed by the desktop assistant carries the mode and groups the host settled it with:
    // record it on the web the same way (2+2+1 / 2+2 → 212, 十人 → 10人内战, damage × 个人系数).
    const sourceIngest = payload.consumedIngestId
      ? pendingIngests.find((i) => i.id === payload.consumedIngestId) ??
        (autoEntryIngest?.id === payload.consumedIngestId ? autoEntryIngest : null)
      : null;
    const assistantMode = sourceIngest?.assistantMode;
    const assistantSoloPayout =
      sourceIngest?.assistantSoloPayout ??
      (assistantMode === 'solo' && assistantSetup?.mode === 'solo'
        ? assistantSetup.soloPayout
        : undefined);
    const mappedMainRule = assistantMode
      ? assistantSetupToWebMainRule(
          { mode: assistantMode, soloPayout: assistantSoloPayout },
          rules.main.mode,
          rules.main.grab2Variant
        )
      : { mode: rules.main.mode, grab2Variant: rules.main.grab2Variant };
    const targetMode = mappedMainRule.mode;
    const targetGrab2Variant = mappedMainRule.grab2Variant;
    const hasAssistantFactors = payload.mappings.some(
      (m) => m.targetPlayerId && m.assistantFactorPct && m.assistantFactorPct !== 100
    );
    const postSwitchBaseStake = assistantMode
      ? adjustBaseStakeForModeSwitch(
          rules.main.baseStakeCents,
          rules.main.mode,
          targetMode,
          rules.main.grab1PayoutStyle,
          rules.main.custom10pVariant
        )
      : rules.main.baseStakeCents;
    const defaultFineCents = defaultPerMemberStakeCents({
      mode: targetMode,
      baseStakeCents: postSwitchBaseStake,
      custom10pVariant: rules.main.custom10pVariant,
    });
    const applied = applyMappedRowsToRoundStats(
      draft.playerStats,
      payload.mappings,
      room.players,
      {
        matchOutcome: payload.matchOutcome,
        defaultFineCents,
        autoFlagBannedAugments: payload.autoFlagBannedAugments,
        applyFloorTo212: targetMode === 'mode_212',
        useAssistantGroups: Boolean(assistantMode),
        excludeUnmappedSeats: true,
      }
    );
    setDraft((prev) => {
      let nextRules = prev.ruleSnapshot;
      let nextStats = applied.playerStats;
      if (assistantMode) {
        const nextBaseStake = adjustBaseStakeForModeSwitch(
          prev.ruleSnapshot.main.baseStakeCents,
          prev.ruleSnapshot.main.mode,
          targetMode,
          prev.ruleSnapshot.main.grab1PayoutStyle,
          prev.ruleSnapshot.main.custom10pVariant
        );
        nextRules = {
          ...prev.ruleSnapshot,
          main: {
            ...prev.ruleSnapshot.main,
            mode: targetMode,
            grab2Variant: targetGrab2Variant,
            baseStakeCents: nextBaseStake,
          },
          metric: assistantMetric(prev.ruleSnapshot.metric, hasAssistantFactors),
        };
        if (targetMode === 'custom_10p' && nextRules.main.custom10pVariant === 'escort_prince') {
          nextStats = normalizeEscortPrinces(nextStats);
        }
      }
      return {
        ...prev,
        ruleSnapshot: nextRules,
        matchOutcome: applied.matchOutcome ?? prev.matchOutcome,
        playerStats: nextStats,
        bonusFines:
          applied.suggestedFines.length > 0
            ? [...prev.bonusFines, ...applied.suggestedFines]
            : prev.bonusFines,
        variantTags:
          applied.suggestedFines.length > 0 && !prev.variantTags.includes('禁炸局')
            ? [...prev.variantTags, '禁炸局']
            : prev.variantTags,
      };
    });
    if (applied.suggestedFines.length > 0) {
      setOpenSidePanel('fines');
    }
    // Defer marking the cloud ingest consumed until the user actually clicks "保存第 N 局",
    // so navigating away or refreshing before saving never permanently loses the pushed match.
    setPendingConsumeIngestId(payload.consumedIngestId ?? null);
    const winnerNote =
      assistantMode && sourceIngest?.winnerLabels && sourceIngest.winnerLabels.length > 0
        ? `（助手判定胜出：${sourceIngest.winnerLabels.join(' / ')}）`
        : '';
    const renameNote = renamedCount > 0 ? `，已同步更新 ${renamedCount} 个座位昵称` : '';
    // 截图没识别全时，漏掉的人会让垫底算错：把名字说出来，方便一眼发现
    const leftOut = draft.playerStats
      .filter((s) => !applied.playerStats.some((a) => a.playerId === s.playerId))
      .map((s) => playersById.get(s.playerId)?.name ?? '')
      .filter((name) => name && !isPlaceholderSeatName(name));
    const leftOutNote =
      leftOut.length > 0
        ? `。注意：战绩里没有 ${leftOut.join('、')}，这局先不算；其实上场了，就在下面「点选本局上场」点名字补回来`
        : '';
    if (leftOut.length > 0) setShowRosterPicker(true);
    setImportFeedback(
      `${
        assistantMode
          ? `已按电脑助手的「${ASSISTANT_MODE_LABELS[assistantMode]}」模式和分组填入`
          : '已填入'
      } ${applied.importedCount} 名队友战绩${winnerNote}${renameNote}${
        applied.suggestedFines.length > 0
          ? `，检出 ${applied.suggestedFines.length} 条禁炸扣分`
          : ''
      }${leftOutNote} — 核对无误后点右侧或底部「保存第 ${effectiveDraft.roundNumber} 局」即可正式计入。`
    );
    setZeroSaveArmed(false);
  };

  const addAdHocHook = (is1v4: boolean) => {
    if (isReadOnlyView || draft.playerStats.length < 2) return;
    const challengerId = draft.playerStats[0].playerId;
    const opponentIds = is1v4
      ? draft.playerStats.slice(1).map((s) => s.playerId)
      : [draft.playerStats[1].playerId];
    const item: AdHocHook = {
      id: generateDraftId('adhoc'),
      label: is1v4 ? '1v4 围剿单挑' : '单局单挑 1v1',
      challengerId,
      opponentIds,
      stakePerOpponentCents: defaultPerMemberStakeCents(rules.main),
      resolution: 'metric',
    };
    setDraft((prev) => ({
      ...prev,
      adhocHooks: [...prev.adhocHooks, item],
    }));
  };

  const addSideBet = () => {
    if (isReadOnlyView || room.players.length < 2) return;
    const spec = room.players.find((p) => p.role === 'spectator');
    const p1 = room.players[0];
    const p2 = spec && spec.id !== p1.id ? spec : room.players[1];
    const bet: SideBet = {
      id: generateDraftId('bet'),
      label: '观战互动加分',
      fromPlayerId: p1.id,
      toPlayerId: p2.id,
      amountCents: defaultPerMemberStakeCents(rules.main),
    };
    setDraft((prev) => ({
      ...prev,
      sideBets: [...prev.sideBets, bet],
    }));
  };

  const isLikelyEmptyRound =
    !editingRound &&
    rules.main.mode !== 'vote_culprit' &&
    draft.voidScope === 'none' &&
    !hasAnyTypedStats &&
    draft.bonusFines.length === 0 &&
    draft.sideBets.length === 0;

  const handleSave = () => {
    if (isReadOnlyView) return;
    if (!editingRound && effectiveDraft.playerStats.length < 2) return;
    if (isLikelyEmptyRound && !zeroSaveArmed) {
      setZeroSaveArmed(true);
      return;
    }
    setZeroSaveArmed(false);
    const roundToSave: RoundInput = {
      ...effectiveDraft,
      ruleSnapshot: {
        ...effectiveDraft.ruleSnapshot,
        unitPresetSnapshot: JSON.parse(
          JSON.stringify(effectiveDraft.ruleSnapshot.unitPresetSnapshot)
        ),
        persistentHooksSnapshot: JSON.parse(JSON.stringify(hooksForDraft)),
      },
    };
    onSaveRound(roundToSave);
    if (pendingConsumeIngestId && onDismissIngest) {
      onDismissIngest(pendingConsumeIngestId);
    }
    setPendingConsumeIngestId(null);
    setImportFeedback(null);

    if (editingRound) {
      onCancelEdit();
    } else {
      lastAutoAlignSigRef.current = '';
      const nextDraft = createFreshDraft({
        ...room,
        rounds: [...room.rounds, { ...roundToSave, result: preview }],
      });
      nextDraft.ruleSnapshot = {
        ...JSON.parse(JSON.stringify(draft.ruleSnapshot)),
        unitPresetSnapshot: JSON.parse(JSON.stringify(room.unitPreset)),
        persistentHooksSnapshot: JSON.parse(JSON.stringify(room.persistentHooks)),
      };
      nextDraft.variantTags = [...draft.variantTags];
      nextDraft.playerStats = effectiveDraft.playerStats.map((s) => {
        const pl = playersById.get(s.playerId);
        return {
          ...s,
          damage: 0,
          damageTaken: 0,
          gold: 0,
          kills: 0,
          deaths: 0,
          assists: 0,
          healing: 0,
          heartsteelStacks: 0,
          customScore: 0,
          pentakills: 0,
          forcedBottom: false,
          handicapMultiplier: pl?.handicapMultiplier ?? 1,
          handicapBonus: pl?.handicapBonus ?? 0,
          votesReceived: 0,
          isUndercover: false,
        };
      });
      setDraft(nextDraft);
    }
  };

  const activeHookList = hooksForDraft.filter((h) => {
    const ids = new Set(draft.playerStats.map((s) => s.playerId));
    return ids.has(h.playerAId) && ids.has(h.playerBId);
  });

  const breakdownByPlayerId = useMemo(
    () => new Map(preview.playerBreakdowns.map((b) => [b.playerId, b])),
    [preview.playerBreakdowns]
  );

  const hasSidePotActivity =
    activeHookList.length > 0 ||
    draft.adhocHooks.length > 0 ||
    rules.niuniu.enabled ||
    rules.jinhua.enabled ||
    rules.damageDiff.enabled ||
    draft.bonusFines.length > 0 ||
    draft.sideBets.length > 0;

  const showDamageCol =
    metricMeta.needsDamage ||
    rules.niuniu.enabled ||
    rules.jinhua.enabled ||
    rules.damageDiff.enabled ||
    rules.damageGapCrit.enabled ||
    rules.metric.metricType === 'damage';

  const liveStrips = (
    <>
      {/* Desktop assistant's current mode & groups (mirrored live from the EXE) */}
      {assistantSetup && assistantSetup.active && !editingRound && (
        <AssistantSetupStrip
          setup={assistantSetup}
          webMode={rules.main.mode}
          webGrab2Variant={rules.main.grab2Variant}
          playerCount={draft.playerStats.length}
          canAlign={!isReadOnlyView && !autoScored}
          alignNote={assistantAlignNote}
          autoScored={autoScored || watchOnly}
          onAlign={handleAlignWithAssistant}
        />
      )}

      {/* Live In-Game Telemetry Strip (shown only when desktop assistant streams active match data) */}
      {liveTelemetry && liveTelemetry.active && (
        <section
          aria-label="实时对局状态"
          className="p-3.5 rounded-2xl surface-hero border-[#d8b56c]/35 space-y-2.5 text-xs"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full bg-emerald-500/18 border border-emerald-400/40 text-emerald-200 font-semibold text-[11px]">
                <Activity className="w-3 h-3 animate-pulse" aria-hidden="true" />
                {liveTelemetry.isDemo ? '演示模拟 · ' : ''}
                {liveTelemetry.phase === 'ChampSelect'
                  ? '选人阶段 · 1F-5F 楼层已捕获'
                  : `对局进行中 ${String(Math.floor(liveTelemetry.gameTimeSec / 60)).padStart(2, '0')}:${String(liveTelemetry.gameTimeSec % 60).padStart(2, '0')}`}
              </span>
              <span className="text-zinc-300 font-medium">
                {liveTelemetry.mapName || '极地大乱斗'}
              </span>
              {liveTelemetry.recentEvents.length > 0 && (
                <span className="px-2 py-0.5 rounded-md bg-[#d8b56c]/16 text-[#f2dfb0] text-[11px] font-medium">
                  {liveTelemetry.recentEvents[liveTelemetry.recentEvents.length - 1].summary}
                </span>
              )}
            </div>
            <span className="text-[11px] text-zinc-400">
              {liveTelemetry.damageAvailable
                ? '本地只读接口实时同步'
                : '本地只读实时 KDA/装备经济 · 局末自动读取精准伤害'}
            </span>
          </div>

          {liveTelemetry.players.length > 0 && (
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-1.5">
              {liveTelemetry.players.slice(0, 10).map((pl, idx) => (
                <div
                  key={`${pl.summonerName}_${idx}`}
                  className="px-2.5 py-2 rounded-xl bg-[#0c0f16]/90 border border-white/[0.07] space-y-1"
                >
                  <div className="flex items-center justify-between gap-1">
                    <span className="font-semibold text-zinc-100 truncate">
                      {pl.floor ? (
                        <span className="text-[#e5c886] mr-1">{pl.floor}F</span>
                      ) : null}
                      {pl.summonerName.split('#')[0]}
                    </span>
                    {liveTelemetry.phase === 'ChampSelect' ? (
                      <span className="text-[10px] text-[#e5c886] shrink-0">已锁楼层</span>
                    ) : pl.pentakills > 0 ? (
                      <span className="px-1.5 py-0.2 rounded bg-[#d8b56c]/22 text-[#f5e3b3] text-[10px] font-bold shrink-0">
                        五杀×{pl.pentakills}
                      </span>
                    ) : pl.isDead ? (
                      <span className="text-[10px] text-rose-300 tabular-nums shrink-0">
                        复活 {Math.ceil(pl.respawnTimerSec)}s
                      </span>
                    ) : (
                      <span className="text-[10px] text-emerald-300 shrink-0">存活</span>
                    )}
                  </div>
                  {liveTelemetry.phase === 'ChampSelect' ? (
                    <div className="flex items-center justify-between text-[11px] text-zinc-400">
                      <span className="truncate">{pl.championName || '选人中'}</span>
                      <span className="text-[10px] text-zinc-500">等待进入游戏</span>
                    </div>
                  ) : (
                    <>
                      <div className="flex items-center justify-between text-[11px] text-zinc-400 tabular-nums">
                        <span className="truncate">{pl.championName || '-'}</span>
                        <span className="text-zinc-200 font-medium">
                          {pl.kills}/{pl.deaths}/{pl.assists}
                        </span>
                      </div>
                      <div className="flex items-center justify-between text-[10px] text-zinc-500 tabular-nums">
                        <span>
                          {liveTelemetry.damageAvailable &&
                          typeof pl.damageDealtToChampions === 'number'
                            ? '实时伤害'
                            : '实时装备经济'}
                        </span>
                        <span className="text-[#e5c886] font-semibold">
                          {liveTelemetry.damageAvailable &&
                          typeof pl.damageDealtToChampions === 'number'
                            ? pl.damageDealtToChampions.toLocaleString()
                            : `${pl.itemGold.toLocaleString()}g`}
                        </span>
                      </div>
                    </>
                  )}
                </div>
              ))}
            </div>
          )}
        </section>
      )}
    </>
  );

  // The desktop assistant scores this table by itself, or this friend only watches: show the live
  // teams and game, no form.
  if ((autoScored || watchOnly) && !editingRound) {
    return (
      <div className="space-y-4">
        {liveStrips}
        {(!autoScored || (!assistantSetup?.active && !liveTelemetry?.active)) && (
          <p className="px-4 py-6 rounded-2xl surface-card text-center text-xs text-zinc-400">
            {!autoScored
              ? '分数由开桌的人来记。每记完一局，「结算」里的总分会自动更新。'
              : assistantConnected
              ? '还没认出一起打的人。电脑上进了组队房间，名单和分组会自动出现在这里。'
              : '桌面助手现在没连着。开桌的人在电脑上打开它，就会接着自动算分。'}
          </p>
        )}
      </div>
    );
  }

  return (
    <div className="space-y-4">
      {/* Read-only viewer notice (omit when inline PIN unlock banner is already shown above) */}
      {isReadOnlyView && !needsPinUnlock && (
        <div className="flex items-center gap-2 px-3.5 py-2.5 rounded-xl bg-white/[0.04] border border-white/[0.12] text-zinc-200 text-xs">
          <Eye className="w-4 h-4 shrink-0 text-[#e5c886]" aria-hidden="true" />
          <span>
            当前为只读同步模式：实时同步查看算分明细，增改与保存已锁定。
          </span>
        </div>
      )}

      {/* Waiting-for-squad card when < 2 players seated */}
      {!editingRound && effectiveDraft.playerStats.length < 2 && (
        <section className="p-4 rounded-2xl surface-hero space-y-3 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div>
              <div className="text-sm font-semibold text-[#f5efe0] flex items-center gap-1.5">
                <Users className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
                还差队友入座（当前 {effectiveDraft.playerStats.length} 人）
              </div>
              <p className="text-zinc-400 mt-0.5">
                可点下方补齐 5 人直接录数，或发链接给队友自己报名。
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {onCopyInvite && (
                <button
                  type="button"
                  onClick={onCopyInvite}
                  className="px-3 py-1.5 rounded-lg btn-gold font-semibold flex items-center gap-1 cursor-pointer"
                >
                  {inviteCopied ? (
                    <Check className="w-3.5 h-3.5" aria-hidden="true" />
                  ) : (
                    <Copy className="w-3.5 h-3.5" aria-hidden="true" />
                  )}
                  {inviteCopied ? '已复制邀请' : '复制邀请'}
                </button>
              )}
              {onOpenLiveSync && liveRoomCode && (
                <button
                  type="button"
                  onClick={onOpenLiveSync}
                  className="px-2.5 py-1.5 rounded-lg btn-ghost text-[#f2dfb0] border-[#d8b56c]/30 flex items-center gap-1 cursor-pointer"
                >
                  <QrCode className="w-3.5 h-3.5" aria-hidden="true" />
                  扫码
                </button>
              )}
              {!isReadOnlyView && onQuickFillFiveSeats && (
                <button
                  type="button"
                  disabled={quickAddBusy}
                  onClick={async () => {
                    setQuickAddBusy(true);
                    await onQuickFillFiveSeats();
                    setQuickAddBusy(false);
                  }}
                  className="px-3 py-1.5 rounded-lg btn-ghost text-zinc-100 disabled:opacity-40 cursor-pointer"
                >
                  一键补齐 5 人
                </button>
              )}
            </div>
          </div>

          {shareUrl && (
            <div className="px-3 py-1.5 rounded-lg surface-recessed text-[11px] text-zinc-400 truncate">
              链接：
              <code translate="no" className="text-[#e8cb8a]">
                {shareUrl}
              </code>
            </div>
          )}

          {!isReadOnlyView && onQuickAddPlayer && (
            <form
              onSubmit={(e) => void handleQuickAddSubmit(e)}
              className="flex flex-wrap items-center gap-2 pt-2 border-t border-white/[0.08]"
            >
              <input
                type="text"
                name="quickAddPlayer"
                autoComplete="off"
                spellCheck={false}
                maxLength={24}
                value={quickPlayerName}
                onChange={(e) => setQuickPlayerName(e.target.value)}
                placeholder="输入队友昵称回车添加…"
                aria-label="快速添加队友昵称"
                className="flex-1 min-w-[160px] max-w-xs px-3 py-1.5 rounded-lg input-luxe focus:outline-none"
              />
              <button
                type="submit"
                disabled={quickAddBusy || !quickPlayerName.trim()}
                className="px-3 py-1.5 rounded-lg btn-ghost text-[#f2dfb0] border-[#d8b56c]/35 disabled:opacity-40 font-medium flex items-center gap-1 cursor-pointer"
              >
                <UserPlus className="w-3.5 h-3.5" aria-hidden="true" />
                {quickAddBusy ? '添加中…' : '添加入座'}
              </button>
              {quickAddError && (
                <span role="alert" className="text-rose-300 text-[11px]">
                  {quickAddError}
                </span>
              )}
            </form>
          )}
        </section>
      )}

      {liveStrips}

      {/* Incoming match pushed by the desktop assistant */}
      {pendingIngests.length > 0 && (
        <div className="p-3 rounded-xl bg-emerald-500/12 border border-emerald-400/40 text-emerald-100 flex flex-wrap items-center justify-between gap-2.5 text-xs">
          <div className="flex items-center gap-2">
            <Zap className="w-4 h-4 text-emerald-300 shrink-0" aria-hidden="true" />
            <span>
              <strong>收到桌面助手推来的战绩</strong>：
              {pendingIngests[pendingIngests.length - 1].queueName}（
              {pendingIngests[pendingIngests.length - 1].players.length}人）
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={isReadOnlyView}
              onClick={() => {
                setAutoEntryTab('lcu');
                setAutoEntryIngest(pendingIngests[pendingIngests.length - 1]);
                setAutoEntryOpen(true);
              }}
              className="px-3 py-1 rounded-lg btn-gold disabled:opacity-40 font-semibold cursor-pointer"
            >
              填入本局
            </button>
            {onDismissIngest && !isReadOnlyView && (
              <button
                type="button"
                onClick={() => {
                  const id = pendingIngests[pendingIngests.length - 1].id;
                  if (pendingConsumeIngestId === id) setPendingConsumeIngestId(null);
                  onDismissIngest(id);
                }}
                className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
              >
                忽略
              </button>
            )}
          </div>
        </div>
      )}

      {importFeedback && (
        <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 rounded-xl bg-[#d8b56c]/14 border border-[#d8b56c]/40 text-[#e8cb8a] text-xs">
          <span>✓ {importFeedback}</span>
          <div className="flex items-center gap-1.5 shrink-0">
            {!isReadOnlyView && !editingRound && hasEnoughPlayers && hasAnyTypedStats && (
              <button
                type="button"
                onClick={handleSave}
                className="px-3 py-1 rounded-lg btn-gold font-semibold text-xs inline-flex items-center gap-1 cursor-pointer"
              >
                <Save className="w-3.5 h-3.5" aria-hidden="true" />
                立即保存第 {effectiveDraft.roundNumber} 局
              </button>
            )}
            <button
              type="button"
              aria-label="关闭提示"
              onClick={() => setImportFeedback(null)}
              className="text-zinc-400 hover:text-zinc-200 cursor-pointer"
            >
              <X className="w-3.5 h-3.5" aria-hidden="true" />
            </button>
          </div>
        </div>
      )}

      {/* Editing indicator banner */}
      {editingRound && (
        <div className="flex items-center justify-between gap-3 px-4 py-2.5 rounded-xl bg-[#d8b56c]/16 border border-[#d8b56c]/38 text-[#f2dfb0] text-xs">
          <div className="flex items-center gap-2 font-medium">
            <AlertTriangle className="w-4 h-4 shrink-0" aria-hidden="true" />
            <span>
              正在编辑历史第 <strong>{editingRound.roundNumber}</strong> 局（保存后自动重算总分）
            </span>
          </div>
          <button
            type="button"
            onClick={onCancelEdit}
            className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-200 flex items-center gap-1 cursor-pointer"
          >
            <X className="w-3.5 h-3.5" aria-hidden="true" />
            取消编辑
          </button>
        </div>
      )}

      {/* CARD 1: MERGED ROUND HEADER + MAIN RULE SUMMARY */}
      <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="px-2.5 py-1 rounded-lg bg-[#d8b56c]/18 border border-[#d8b56c]/35 text-[#f2dfb0] font-semibold text-sm tabular-nums">
              第 {effectiveDraft.roundNumber} 局
            </span>

            {/* Match outcome */}
            <div className="inline-flex rounded-lg bg-[#0d1016] p-0.5 border border-white/[0.08]">
              {(
                [
                  { k: 'win', label: '赢局' },
                  { k: 'loss', label: '输局' },
                  { k: 'custom', label: '内战' },
                ] as Array<{ k: MatchOutcome; label: string }>
              ).map((o) => (
                <button
                  key={o.k}
                  type="button"
                  disabled={isReadOnlyView}
                  onClick={() => setDraft((p) => ({ ...p, matchOutcome: o.k }))}
                  className={`px-2.5 py-1 rounded-md font-medium transition-colors cursor-pointer disabled:opacity-60 ${
                    draft.matchOutcome === o.k
                      ? o.k === 'win'
                        ? 'bg-emerald-500/20 text-emerald-200'
                        : o.k === 'loss'
                        ? 'bg-rose-500/20 text-rose-200'
                        : 'bg-[#d8b56c]/20 text-[#f2dfb0]'
                      : 'text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  {o.label}
                </button>
              ))}
            </div>

            <span className="text-zinc-500 hidden sm:inline">·</span>
            <span className="text-zinc-400">本局主局玩法：</span>
            <span className="px-2 py-0.5 rounded-md bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#f2dfb0] font-medium">
              {formatWebMainRuleLabel(rules.main, draft.playerStats.length)}
            </span>
            <span className="px-2 py-0.5 rounded-md bg-white/[0.05] text-zinc-300">
              {metricMeta.shortLabel}
            </span>
            {rules.main.mode !== 'none' && (
              <span className="px-2 py-0.5 rounded-md bg-white/[0.05] text-zinc-200 tabular-nums">
                {rules.main.mode === 'mode_212' ||
                (rules.main.mode === 'custom_10p' && rules.main.custom10pVariant === 'dual_212')
                  ? `每队 ${formatRanch(rules.main.baseStakeCents, room.unitPreset, { withEmoji: false })}`
                  : `每局 ${formatRanch(rules.main.baseStakeCents, room.unitPreset, { withEmoji: false })}`}
              </span>
            )}
            {draft.voidScope !== 'none' && (
              <span className="px-2 py-0.5 rounded-md bg-rose-500/15 border border-rose-400/35 text-rose-200">
                {draft.voidScope === 'all' ? '整局流局' : '仅主局流局'}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              onClick={() => setShowRuleEditor((v) => !v)}
              className={`px-2.5 py-1.5 rounded-lg font-medium flex items-center gap-1 cursor-pointer transition-colors ${
                showRuleEditor
                  ? 'bg-[#d8b56c]/18 border border-[#d8b56c]/40 text-[#f5e3b3]'
                  : 'btn-ghost text-[#e5c886] border-[#d8b56c]/25'
              }`}
            >
              <SlidersHorizontal className="w-3.5 h-3.5" aria-hidden="true" />
              {showRuleEditor ? '收起规则' : '改规则'}
            </button>
            <button
              type="button"
              onClick={() => setShowRoundExtras((v) => !v)}
              className={`px-2.5 py-1.5 rounded-lg flex items-center gap-1 cursor-pointer transition-colors ${
                showRoundExtras || draft.voidScope !== 'none' || draft.note
                  ? 'bg-white/[0.1] border border-white/[0.18] text-zinc-100'
                  : 'btn-ghost text-zinc-300'
              }`}
            >
              <Tag className="w-3.5 h-3.5" aria-hidden="true" />
              备注 / 流局
            </button>
          </div>
        </div>

        {/* Applied reasons chips (only after user enters stats or marks void) */}
        {(hasAnyTypedStats || draft.voidScope !== 'none') &&
          preview.mainAppliedReasons.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {preview.mainAppliedReasons.map((r, i) => (
              <span
                key={i}
                className={`px-2 py-0.5 rounded-full text-[11px] border ${
                  r.includes('作废') || r.includes('流局')
                    ? 'bg-white/[0.04] border-white/[0.1] text-zinc-400'
                    : 'bg-emerald-500/12 border-emerald-400/30 text-emerald-200'
                }`}
              >
                {r}
              </span>
            ))}
          </div>
        )}

        {/* Collapsible Extras: Void scope, Note, Variant Tags */}
        {showRoundExtras && (
          <fieldset
            disabled={isReadOnlyView}
            className="space-y-2.5 pt-3 border-t border-white/[0.07] border-x-0 border-b-0 m-0 p-0 min-w-0 disabled:opacity-60"
          >
            <div className="flex flex-wrap items-center gap-2">
              <select
                aria-label="流局状态"
                value={draft.voidScope}
                onChange={(e) =>
                  setDraft((p) => ({
                    ...p,
                    voidScope: e.target.value as VoidScope,
                  }))
                }
                className={`px-2.5 py-1.5 rounded-lg font-medium border cursor-pointer ${
                  draft.voidScope === 'none'
                    ? 'input-luxe text-zinc-200'
                    : 'bg-rose-500/15 border-rose-400/45 text-rose-200'
                }`}
              >
                <option value="none">正常结算</option>
                <option value="main_only">仅主局流局 (保留把挂/互动)</option>
                <option value="all">整局流局作废 (全流水归0)</option>
              </select>

              {draft.voidScope !== 'none' && (
                <input
                  type="text"
                  value={draft.voidReason || ''}
                  onChange={(e) =>
                    setDraft((p) => ({ ...p, voidReason: e.target.value }))
                  }
                  placeholder="流局原因（如：怨恨锁链）…"
                  aria-label="流局原因"
                  className="px-3 py-1.5 rounded-lg input-luxe border-rose-500/40 text-rose-100 w-48"
                />
              )}

              <input
                type="text"
                value={draft.note}
                onChange={(e) => setDraft((p) => ({ ...p, note: e.target.value }))}
                placeholder="本局备注（可选）…"
                aria-label="本局备注"
                className="flex-1 min-w-[180px] px-3 py-1.5 rounded-lg input-luxe text-zinc-200 focus:outline-none"
              />
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] text-zinc-500">标签：</span>
              {VARIANT_TAG_PRESETS.map((tag) => {
                const active = draft.variantTags.includes(tag);
                return (
                  <button
                    key={tag}
                    type="button"
                    onClick={() => toggleVariantTag(tag)}
                    className={`px-2 py-0.5 rounded-full text-[11px] border transition-colors cursor-pointer ${
                      active
                        ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f2dfb0]'
                        : 'surface-recessed text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    {active ? '✓ ' : '+ '}
                    {tag}
                  </button>
                );
              })}
            </div>
          </fieldset>
        )}

        {/* Collapsible Main Rule Editor */}
        {showRuleEditor && (
          <div className="space-y-3 pt-3 border-t border-white/[0.07]">
            <fieldset
              disabled={isReadOnlyView}
              className="space-y-3 border-0 m-0 p-0 min-w-0 disabled:opacity-65"
            >
            {/* Mode buttons */}
            <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2">
              {MAIN_MODE_OPTIONS.map((m) => {
                const active = rules.main.mode === m.key;
                return (
                  <button
                    key={m.key}
                    type="button"
                    onClick={() =>
                      setDraft((prev) => {
                        const nextRules = {
                          ...prev.ruleSnapshot,
                          main: { ...prev.ruleSnapshot.main, mode: m.key },
                        };
                        let nextStats = prev.playerStats;
                        if (
                          m.key === 'custom_10p' &&
                          nextRules.main.custom10pVariant === 'escort_prince'
                        ) {
                          nextStats = normalizeEscortPrinces(nextStats);
                        }
                        return {
                          ...prev,
                          ruleSnapshot: nextRules,
                          playerStats: nextStats,
                        };
                      })
                    }
                    className={`text-left p-2.5 rounded-xl border transition-colors cursor-pointer ${
                      active
                        ? 'bg-[#d8b56c]/16 border-[#d8b56c]/45 text-[#f5e3b3]'
                        : 'surface-recessed text-zinc-300 hover:border-white/[0.15]'
                    }`}
                  >
                    <div className="font-semibold">{m.label}</div>
                    <div className="text-[11px] text-zinc-400 mt-0.5 leading-snug">
                      {m.desc}
                    </div>
                  </button>
                );
              })}
            </div>

            {/* Quick 3-player scoring rule pills when 3 players are seated */}
            {draft.playerStats.length === 3 &&
              (rules.main.mode === 'grab_1' || rules.main.mode === 'grab_2') && (
                <div className="flex flex-wrap items-center gap-1.5 px-3 py-2 rounded-xl bg-[#d8b56c]/10 border border-[#d8b56c]/30">
                  <span className="text-[#f2dfb0] font-medium mr-1">三人场快捷口径：</span>
                  {(
                    [
                      {
                        label: '3给1、2 (+1/+1/-2)',
                        active: rules.main.mode === 'grab_1',
                        apply: () =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, mode: 'grab_1' },
                          })),
                      },
                      {
                        label: '1收2跑3出 (+1/0/-1)',
                        active:
                          rules.main.mode === 'grab_2' &&
                          (rules.main.grab2Variant === 'head_tail' ||
                            rules.main.grab2Variant === 'keep3_paired'),
                        apply: () =>
                          updateRules((r) => ({
                            ...r,
                            main: {
                              ...r.main,
                              mode: 'grab_2',
                              grab2Variant: 'head_tail',
                            },
                          })),
                      },
                      {
                        label: '2、3给1 (+2/-1/-1)',
                        active:
                          rules.main.mode === 'grab_2' &&
                          rules.main.grab2Variant === 'winner_takes_all',
                        apply: () =>
                          updateRules((r) => ({
                            ...r,
                            main: {
                              ...r.main,
                              mode: 'grab_2',
                              grab2Variant: 'winner_takes_all',
                            },
                          })),
                      },
                    ] as const
                  ).map((item) => (
                    <button
                      key={item.label}
                      type="button"
                      onClick={item.apply}
                      className={`px-2.5 py-1 rounded-full border text-[11px] font-medium transition-colors cursor-pointer ${
                        item.active
                          ? 'bg-[#d8b56c]/24 border-[#d8b56c]/55 text-[#f7e7bf]'
                          : 'surface-card text-zinc-300 hover:border-white/[0.2]'
                      }`}
                    >
                      {item.label}
                    </button>
                  ))}
                </div>
              )}

            {/* Stake + Mode sub-option + Metric */}
            <div className="grid grid-cols-1 md:grid-cols-3 gap-2.5">
              {rules.main.mode !== 'none' && (
                <div className="p-3 rounded-xl surface-recessed space-y-1.5">
                  <div className="flex items-center justify-between">
                    <span className="text-zinc-300 font-medium">
                      {rules.main.mode === 'mode_212' ||
                      (rules.main.mode === 'custom_10p' && rules.main.custom10pVariant === 'dual_212')
                        ? '每队基准分'
                        : rules.main.mode === 'grab_1' &&
                          rules.main.grab1PayoutStyle !== 'per_winner'
                        ? '分池总分'
                        : '基础基准分'}
                    </span>
                    <span className="text-[11px] text-[#e8cb8a] tabular-nums">
                      ≈ {formatRanch(rules.main.baseStakeCents, room.unitPreset, { withEmoji: false })}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <input
                      type="number"
                      min={0}
                      step="any"
                      aria-label="主局基准分"
                      value={fromCents(rules.main.baseStakeCents)}
                      onChange={(e) =>
                        updateRules((r) => ({
                          ...r,
                          main: {
                            ...r.main,
                            baseStakeCents: Math.max(0, toCents(Number(e.target.value))),
                          },
                        }))
                      }
                      className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-sm font-semibold text-[#f2dfb0] tabular-nums"
                    />
                    {[...room.unitPreset.units]
                      .sort((a, b) => a.valueCents - b.valueCents)
                      .slice(0, 2)
                      .map((u) => (
                        <button
                          key={u.id}
                          type="button"
                          onClick={() =>
                            updateRules((r) => ({
                              ...r,
                              main: { ...r.main, baseStakeCents: u.valueCents },
                            }))
                          }
                          className="px-2 py-1.5 rounded-lg btn-ghost text-zinc-200 whitespace-nowrap cursor-pointer"
                        >
                          1{u.name}
                        </button>
                      ))}
                  </div>
                </div>
              )}

              {/* Mode-specific controls */}
              {rules.main.mode === 'grab_1' && (
                <div className="p-3 rounded-xl surface-recessed space-y-2">
                  <span className="text-zinc-300 font-medium block">分配方式与平局</span>
                  <div className="flex flex-wrap gap-1.5">
                    {(
                      [
                        { k: 'per_winner', l: '每人1份' },
                        { k: 'pool_equal', l: '分池平分' },
                        { k: 'pool_lucky', l: '随机分池' },
                      ] as const
                    ).map((o) => (
                      <button
                        key={o.k}
                        type="button"
                        onClick={() =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, grab1PayoutStyle: o.k },
                          }))
                        }
                        className={`px-2 py-1 rounded-lg border cursor-pointer ${
                          rules.main.grab1PayoutStyle === o.k
                            ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f2dfb0]'
                            : 'surface-card text-zinc-400'
                        }`}
                      >
                        {o.l}
                      </button>
                    ))}
                    {rules.main.grab1PayoutStyle === 'pool_lucky' && (
                      <button
                        type="button"
                        onClick={() =>
                          setDraft((p) => ({
                            ...p,
                            luckySeed: Math.floor(Math.random() * 1_000_000) + 1,
                          }))
                        }
                        className="px-2 py-1 rounded-lg bg-rose-500/20 border border-rose-400/40 text-rose-200 flex items-center gap-1 cursor-pointer"
                      >
                        <RefreshCw className="w-3 h-3" aria-hidden="true" />
                        重抽
                      </button>
                    )}
                  </div>
                  <div className="flex items-center gap-3 text-[11px] text-zinc-400">
                    <span>并列垫底:</span>
                    <label className="inline-flex items-center gap-1 cursor-pointer">
                      <input
                        type="radio"
                        checked={rules.main.grab1TiePolicy === 'void'}
                        onChange={() =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, grab1TiePolicy: 'void' },
                          }))
                        }
                      />
                      作废
                    </label>
                    <label className="inline-flex items-center gap-1 cursor-pointer">
                      <input
                        type="radio"
                        checked={rules.main.grab1TiePolicy === 'split_losers'}
                        onChange={() =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, grab1TiePolicy: 'split_losers' },
                          }))
                        }
                      />
                      平摊
                    </label>
                  </div>
                </div>
              )}

              {rules.main.mode === 'grab_2' && (
                <div className="p-3 rounded-xl surface-recessed space-y-2">
                  <span className="text-zinc-300 font-medium block">保三 / 排位 / 3人记分口径</span>
                  <select
                    aria-label="保三变体"
                    value={rules.main.grab2Variant}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        main: {
                          ...r.main,
                          grab2Variant: e.target.value as RuleSnapshot['main']['grab2Variant'],
                        },
                      }))
                    }
                    className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100"
                  >
                    <option value="keep3_paired">保三对位 (5人第5→1、第4→2、第3持平；3人 1收2跑3出)</option>
                    <option value="head_tail">1收2跑3出 / 首尾对决 (末位→第1，中间名次全部持平)</option>
                    <option value="winner_takes_all">首位独收 (其余每人→第1；3人即 2、3→1)</option>
                    <option value="keep3_pool_equal">后2合入分池 → 前2平分</option>
                    <option value="keep3_pool_lucky">后2合入分池 → 前2随机分池</option>
                    <option value="keep3_double_last">保三加重 (第5出2×→1, 第4出1×→2)</option>
                    <option value="full_ladder">全梯度排位 (+2, +1, 0, -1, -2)</option>
                  </select>
                  {rules.main.grab2Variant === 'keep3_pool_lucky' && (
                    <button
                      type="button"
                      onClick={() =>
                        setDraft((p) => ({
                          ...p,
                          luckySeed: Math.floor(Math.random() * 1_000_000) + 1,
                        }))
                      }
                      className="px-2 py-1 rounded-lg bg-rose-500/20 border border-rose-400/40 text-rose-200 inline-flex items-center gap-1 cursor-pointer"
                    >
                      <RefreshCw className="w-3 h-3" aria-hidden="true" />
                      重新随机
                    </button>
                  )}
                  {rules.main.grab2Variant === 'full_ladder' &&
                    (() => {
                      const n = draft.playerStats.length;
                      const currentWeights =
                        rules.main.ladderWeights.length === n
                          ? rules.main.ladderWeights
                          : n === 5
                          ? [2, 1, 0, -1, -2]
                          : n === 4
                          ? [2, 1, -1, -2]
                          : n === 3
                          ? [1, 0, -1]
                          : Array.from({ length: n }, (_, i) => n - 1 - 2 * i);
                      const wSum = currentWeights.reduce((a, b) => a + b, 0);
                      return (
                        <div className="space-y-1">
                          <div className="flex items-center justify-between text-[11px]">
                            <span className="text-zinc-400">名次权重 (之和=0):</span>
                            <span
                              className={
                                Math.abs(wSum) < 1e-6 ? 'text-emerald-400' : 'text-rose-400'
                              }
                            >
                              和={wSum}
                              {Math.abs(wSum) >= 1e-6 ? '（≠0 将按默认阶梯）' : ''}
                            </span>
                          </div>
                          <div className="flex flex-wrap gap-1">
                            {currentWeights.map((w, idx) => (
                              <label key={idx} className="inline-flex items-center gap-0.5 text-[11px] text-zinc-400">
                                <span>#{idx + 1}</span>
                                <input
                                  type="number"
                                  step={0.5}
                                  value={w}
                                  onChange={(e) => {
                                    const next = [...currentWeights];
                                    next[idx] = Number(e.target.value) || 0;
                                    updateRules((r) => ({
                                      ...r,
                                      main: { ...r.main, ladderWeights: next },
                                    }));
                                  }}
                                  className="w-11 px-1 py-0.5 rounded input-luxe text-[#f2dfb0] text-center tabular-nums"
                                />
                              </label>
                            ))}
                          </div>
                        </div>
                      );
                    })()}
                </div>
              )}

              {rules.main.mode === 'mode_212' && (
                <div className="p-3 rounded-xl surface-recessed space-y-2">
                  <span className="text-zinc-300 font-medium block">212 / 2+2+场外分队（单人×2，外位不计主局）</span>
                  <div className="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      onClick={assign212BySeat}
                      className="px-2 py-1 rounded-lg btn-ghost text-zinc-200 cursor-pointer"
                    >
                      按楼层 1+2 / 3 / 4+5
                    </button>
                    {draft.playerStats.length >= 5 && (
                      <button
                        type="button"
                        onClick={assign22PlusOutside}
                        className="px-2 py-1 rounded-lg bg-emerald-500/12 border border-emerald-400/35 text-emerald-200 cursor-pointer"
                      >
                        2+2 + 场外把挂
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={randomize212Teams}
                      className="px-2 py-1 rounded-lg bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#e8cb8a] inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Shuffle className="w-3 h-3" aria-hidden="true" />
                      随机分队
                    </button>
                  </div>
                  <label className="inline-flex items-center gap-1.5 text-[11px] text-zinc-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={rules.main.mode212VoidOnTie}
                      onChange={(e) =>
                        updateRules((r) => ({
                          ...r,
                          main: { ...r.main, mode212VoidOnTie: e.target.checked },
                        }))
                      }
                    />
                    极值并列平局作废
                  </label>
                </div>
              )}

              {rules.main.mode === 'custom_10p' && (
                <div className="p-3 rounded-xl surface-recessed space-y-2">
                  <span className="text-zinc-300 font-medium block">10人内战子模式</span>
                  <select
                    aria-label="10人内战子模式"
                    value={rules.main.custom10pVariant}
                    onChange={(e) => {
                      const nextVar = e.target.value as RuleSnapshot['main']['custom10pVariant'];
                      setDraft((prev) => ({
                        ...prev,
                        ruleSnapshot: {
                          ...prev.ruleSnapshot,
                          main: { ...prev.ruleSnapshot.main, custom10pVariant: nextVar },
                        },
                        playerStats:
                          nextVar === 'escort_prince'
                            ? normalizeEscortPrinces(prev.playerStats)
                            : prev.playerStats,
                      }));
                    }}
                    className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100"
                  >
                    <option value="team_5v5_win">5v5 胜负内战</option>
                    <option value="team_5v5_damage">5v5 团队总伤害</option>
                    <option value="escort_prince">护送王子 (比双方王子)</option>
                    <option value="dual_212">双边独立 212</option>
                  </select>
                  {rules.main.custom10pVariant === 'team_5v5_win' && (
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, custom10pWinnerSide: 'blue' },
                          }))
                        }
                        className={`flex-1 py-1 rounded border cursor-pointer ${
                          rules.main.custom10pWinnerSide === 'blue'
                            ? 'bg-sky-500/25 border-sky-400 text-sky-200'
                            : 'input-luxe text-zinc-400'
                        }`}
                      >
                        蓝方胜
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, custom10pWinnerSide: 'red' },
                          }))
                        }
                        className={`flex-1 py-1 rounded border cursor-pointer ${
                          rules.main.custom10pWinnerSide === 'red'
                            ? 'bg-rose-500/25 border-rose-400 text-rose-200'
                            : 'input-luxe text-zinc-400'
                        }`}
                      >
                        红方胜
                      </button>
                    </div>
                  )}
                  {rules.main.custom10pVariant === 'escort_prince' && (
                    <label className="inline-flex items-center gap-1.5 text-[11px] text-[#f2dfb0] cursor-pointer">
                      <input
                        type="checkbox"
                        checked={rules.main.princeDoubleStake}
                        onChange={(e) =>
                          updateRules((r) => ({
                            ...r,
                            main: { ...r.main, princeDoubleStake: e.target.checked },
                          }))
                        }
                      />
                      双方王子双倍积分 (2×)
                    </label>
                  )}
                  {rules.main.custom10pVariant === 'dual_212' && (
                    <div className="flex flex-wrap gap-1.5">
                      <button
                        type="button"
                        onClick={assignDual212BySeat}
                        className="px-2 py-1 rounded-lg btn-ghost text-[11px] text-zinc-200 cursor-pointer"
                      >
                        双边按楼层
                      </button>
                      <button
                        type="button"
                        onClick={randomizeDual212Teams}
                        className="px-2 py-1 rounded-lg bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[11px] text-[#e8cb8a] inline-flex items-center gap-1 cursor-pointer"
                      >
                        <Shuffle className="w-3 h-3" aria-hidden="true" />
                        双边随机
                      </button>
                    </div>
                  )}
                </div>
              )}

              {rules.main.mode === 'vote_culprit' && (
                <div className="p-3 rounded-xl surface-recessed space-y-2">
                  <span className="text-zinc-300 font-medium block">投票模式</span>
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() =>
                        updateRules((r) => ({
                          ...r,
                          main: { ...r.main, voteUndercoverMode: false },
                        }))
                      }
                      className={`flex-1 py-1 rounded border cursor-pointer ${
                        !rules.main.voteUndercoverMode
                          ? 'bg-[#d8b56c]/16 border-[#d8b56c]/45 text-[#f2dfb0]'
                          : 'input-luxe text-zinc-400'
                      }`}
                    >
                      暗投战犯
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        updateRules((r) => ({
                          ...r,
                          main: { ...r.main, voteUndercoverMode: true },
                        }))
                      }
                      className={`flex-1 py-1 rounded border cursor-pointer ${
                        rules.main.voteUndercoverMode
                          ? 'bg-purple-500/20 border-purple-400 text-purple-200'
                          : 'input-luxe text-zinc-400'
                      }`}
                    >
                      抓卧底
                    </button>
                  </div>
                  {rules.main.voteUndercoverMode && (
                    <div className="flex items-center gap-3 text-[11px]">
                      <label className="inline-flex items-center gap-1 text-emerald-300 cursor-pointer">
                        <input
                          type="radio"
                          checked={rules.main.undercoverCaught}
                          onChange={() =>
                            updateRules((r) => ({
                              ...r,
                              main: { ...r.main, undercoverCaught: true },
                            }))
                          }
                        />
                        卧底被抓
                      </label>
                      <label className="inline-flex items-center gap-1 text-rose-300 cursor-pointer">
                        <input
                          type="radio"
                          checked={!rules.main.undercoverCaught}
                          onChange={() =>
                            updateRules((r) => ({
                              ...r,
                              main: { ...r.main, undercoverCaught: false },
                            }))
                          }
                        />
                        卧底逃脱
                      </label>
                    </div>
                  )}
                </div>
              )}

              {/* Metric selector */}
              <div className="p-3 rounded-xl surface-recessed space-y-1.5">
                <div className="flex items-center justify-between">
                  <span className="text-zinc-300 font-medium">计分指标</span>
                  <button
                    type="button"
                    onClick={() =>
                      updateRules((r) => ({
                        ...r,
                        metric: {
                          ...r.metric,
                          rankDirection:
                            r.metric.rankDirection === 'higher_wins'
                              ? 'lower_wins'
                              : 'higher_wins',
                        },
                      }))
                    }
                    className="text-[11px] px-2 py-0.5 rounded btn-ghost text-[#e8cb8a] cursor-pointer"
                  >
                    {rules.metric.rankDirection === 'higher_wins' ? '高分胜' : '低分胜'}
                  </button>
                </div>
                <select
                  aria-label="计分指标"
                  value={rules.metric.metricType}
                  onChange={(e) => {
                    const nextType = e.target.value as MetricType;
                    updateRules((r) => ({
                      ...r,
                      metric: {
                        ...r.metric,
                        metricType: nextType,
                        rankDirection: METRIC_META_MAP[nextType].defaultDirection,
                      },
                    }));
                  }}
                  className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100"
                >
                  {Object.values(METRIC_META_MAP).map((m) => (
                    <option key={m.type} value={m.type}>
                      {m.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            </fieldset>

            {/* Inner collapsible: Multipliers & Compensation (toggle always usable even in read-only view) */}
            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              <button
                type="button"
                onClick={() => setShowRuleMultipliers((v) => !v)}
                className="text-[11px] text-zinc-400 hover:text-[#e8cb8a] inline-flex items-center gap-1 cursor-pointer"
              >
                {showRuleMultipliers ? (
                  <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
                ) : (
                  <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
                )}
                进阶倍率与补偿（输局翻倍 / 断层暴击 / 五杀高光加分 / 让分）
              </button>
              {onSaveRulesAsRoomDefault && !isReadOnlyView && (
                <button
                  type="button"
                  onClick={() =>
                    onSaveRulesAsRoomDefault(draft.ruleSnapshot, draft.variantTags)
                  }
                  className="px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/30 text-[#f2dfb0] text-[11px] inline-flex items-center gap-1 cursor-pointer"
                >
                  <BookmarkCheck className="w-3.5 h-3.5" aria-hidden="true" />
                  存为本桌默认
                </button>
              )}
            </div>

            {showRuleMultipliers && (
              <fieldset
                disabled={isReadOnlyView}
                className="p-3 rounded-xl surface-recessed flex flex-wrap items-center gap-x-5 gap-y-2.5 border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
              >
                <label className="inline-flex items-center gap-1.5 text-zinc-300 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={rules.winLoss.enabled}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        winLoss: { ...r.winLoss, enabled: e.target.checked },
                      }))
                    }
                  />
                  <span>输局翻倍</span>
                  {rules.winLoss.enabled && (
                    <>
                      <input
                        type="number"
                        min={1}
                        max={10}
                        step={0.5}
                        aria-label="输局倍率"
                        value={rules.winLoss.lossMultiplier}
                        onChange={(e) =>
                          updateRules((r) => ({
                            ...r,
                            winLoss: {
                              ...r.winLoss,
                              lossMultiplier: Math.max(1, Number(e.target.value) || 1),
                            },
                          }))
                        }
                        className="w-12 px-1 py-0.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                      />
                      <span>×</span>
                      {rules.main.mode === 'grab_1' && (
                        <label className="inline-flex items-center gap-1 text-[#e8cb8a] ml-1 cursor-pointer">
                          <input
                            type="checkbox"
                            checked={rules.winLoss.lossExtraGrab}
                            onChange={(e) =>
                              updateRules((r) => ({
                                ...r,
                                winLoss: { ...r.winLoss, lossExtraGrab: e.target.checked },
                              }))
                            }
                          />
                          加抓1人
                        </label>
                      )}
                    </>
                  )}
                </label>

                <label className="inline-flex items-center gap-1.5 text-zinc-300 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={rules.damageGapCrit.enabled}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        damageGapCrit: { ...r.damageGapCrit, enabled: e.target.checked },
                      }))
                    }
                  />
                  <span>断层暴击</span>
                  {rules.damageGapCrit.enabled && (
                    <span className="inline-flex items-center gap-1 text-[11px] text-zinc-400">
                      ×
                      <input
                        type="number"
                        min={1.5}
                        max={10}
                        step={0.5}
                        aria-label="断层暴击倍率"
                        value={rules.damageGapCrit.multiplier}
                        onChange={(e) =>
                          updateRules((r) => ({
                            ...r,
                            damageGapCrit: {
                              ...r.damageGapCrit,
                              multiplier: Math.max(1, Number(e.target.value) || 2),
                            },
                          }))
                        }
                        className="w-12 px-1 py-0.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                      />
                      (&lt;
                      <input
                        type="number"
                        min={0}
                        step={1000}
                        aria-label="保底伤害红线"
                        value={rules.damageGapCrit.minDamageThreshold}
                        onChange={(e) =>
                          updateRules((r) => ({
                            ...r,
                            damageGapCrit: {
                              ...r.damageGapCrit,
                              minDamageThreshold: Math.max(0, Number(e.target.value) || 0),
                            },
                          }))
                        }
                        className="w-16 px-1 py-0.5 rounded input-luxe text-zinc-200 tabular-nums"
                      />
                      )
                    </span>
                  )}
                </label>

                <div className="inline-flex items-center gap-1.5 text-zinc-300">
                  <span>五杀加分/人:</span>
                  <input
                    type="number"
                    min={0}
                    step="any"
                    aria-label="五杀加分"
                    value={fromCents(rules.pentakill.bountyPerTeammateCents)}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        pentakill: {
                          ...r.pentakill,
                          bountyPerTeammateCents: Math.max(0, toCents(Number(e.target.value))),
                        },
                      }))
                    }
                    className="w-14 px-1.5 py-0.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                  />
                  <label className="inline-flex items-center gap-1 text-[11px] text-zinc-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={rules.pentakill.exemptFromBottom}
                      onChange={(e) =>
                        updateRules((r) => ({
                          ...r,
                          pentakill: { ...r.pentakill, exemptFromBottom: e.target.checked },
                        }))
                      }
                    />
                    免垫底
                  </label>
                  <label className="inline-flex items-center gap-1 text-[11px] text-zinc-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={rules.pentakill.doubleMainStake}
                      onChange={(e) =>
                        updateRules((r) => ({
                          ...r,
                          pentakill: { ...r.pentakill, doubleMainStake: e.target.checked },
                        }))
                      }
                    />
                    主局×2
                  </label>
                </div>

                <label className="inline-flex items-center gap-1 text-zinc-300 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={rules.metric.applyHandicap}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        metric: { ...r.metric, applyHandicap: e.target.checked },
                      }))
                    }
                  />
                  启用让分系数
                </label>

                <label className="inline-flex items-center gap-1 text-zinc-300">
                  <span>拿头扣分:</span>
                  <input
                    type="number"
                    min={0}
                    step={500}
                    aria-label="拿头扣分"
                    value={rules.metric.killPenaltyPerKill}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        metric: {
                          ...r.metric,
                          killPenaltyPerKill: Math.max(0, Number(e.target.value) || 0),
                        },
                      }))
                    }
                    className="w-16 px-1.5 py-0.5 rounded input-luxe text-zinc-200 tabular-nums"
                  />
                </label>
              </fieldset>
            )}
          </div>
        )}
      </section>

      {/* CARD 2: UNIFIED PLAYER STATS & LIVE RESULT TABLE */}
      <section className="rounded-2xl surface-card p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <h2 className="text-sm font-semibold text-[#f5efe0] mr-1">
              参战战绩（{draft.playerStats.length}人）
            </h2>
            <button
              type="button"
              onClick={() => setShowRosterPicker((v) => !v)}
              className={`px-2.5 py-1 rounded-lg border transition-colors inline-flex items-center gap-1 cursor-pointer ${
                showRosterPicker
                  ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f5e3b3] font-medium'
                  : 'surface-recessed text-zinc-300 hover:text-[#f2dfb0]'
              }`}
            >
              <Users className="w-3 h-3" aria-hidden="true" />
              换人 / 调座
              {showRosterPicker ? (
                <ChevronUp className="w-3 h-3" aria-hidden="true" />
              ) : (
                <ChevronDown className="w-3 h-3" aria-hidden="true" />
              )}
            </button>
            {!isReadOnlyView && onQuickAddPlayer && (
              <button
                type="button"
                onClick={() => {
                  setQuickAddOpen((v) => !v);
                  setQuickAddError(null);
                }}
                className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 hover:text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
              >
                <Plus className="w-3 h-3" aria-hidden="true" />
                加队友
              </button>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <button
              type="button"
              disabled={isReadOnlyView}
              onClick={() => {
                setAutoEntryTab('lcu');
                setAutoEntryIngest(pendingIngests[pendingIngests.length - 1] ?? null);
                setAutoEntryOpen(true);
              }}
              className="px-2.5 py-1.5 rounded-lg bg-[#d8b56c]/14 hover:bg-[#d8b56c]/22 border border-[#d8b56c]/35 text-[#f2dfb0] font-medium inline-flex items-center gap-1 cursor-pointer disabled:opacity-40"
              title="查看桌面助手每局自动推来的战绩"
            >
              {assistantConnected && pendingIngests.length === 0 && (
                <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 shrink-0" aria-hidden="true" />
              )}
              <Zap className="w-3.5 h-3.5" aria-hidden="true" />
              桌面助手
              {pendingIngests.length > 0 && (
                <span className="px-1.5 rounded-full bg-emerald-400 text-[#0b0d12] text-[10px] font-bold">
                  {pendingIngests.length}
                </span>
              )}
            </button>
            <button
              type="button"
              aria-expanded={showMoreTools}
              onClick={() => setShowMoreTools((v) => !v)}
              className={`px-2.5 py-1.5 rounded-lg border inline-flex items-center gap-1 cursor-pointer transition-colors ${
                showMoreTools
                  ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f5e3b3] font-medium'
                  : 'btn-ghost text-zinc-300'
              }`}
              title="截图识别、试算、清空、五杀列、212 抽签、马喽局"
            >
              <SlidersHorizontal className="w-3.5 h-3.5" aria-hidden="true" />
              更多
              {showMoreTools ? (
                <ChevronUp className="w-3 h-3" aria-hidden="true" />
              ) : (
                <ChevronDown className="w-3 h-3" aria-hidden="true" />
              )}
            </button>
          </div>
        </div>

        {/* Less-used tools, one tap away */}
        {showMoreTools && (
          <div className="p-3 rounded-xl surface-recessed space-y-3 text-xs">
            <div className="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                disabled={isReadOnlyView}
                onClick={() => {
                  setAutoEntryTab('ocr');
                  setAutoEntryIngest(null);
                  setAutoEntryOpen(true);
                }}
                className="px-2.5 py-1.5 rounded-lg bg-emerald-500/12 hover:bg-emerald-500/20 border border-emerald-400/35 text-emerald-200 font-medium inline-flex items-center gap-1 cursor-pointer disabled:opacity-40"
                title="上传结算截图，自动识别每人伤害"
              >
                <Camera className="w-3.5 h-3.5" aria-hidden="true" />
                截图识别伤害
              </button>
              <button
                type="button"
                disabled={isReadOnlyView}
                onClick={fillSimulatedData}
                className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer disabled:opacity-40"
                title="填入随机伤害，看看怎么算分（不会自动保存）"
              >
                <Sparkles className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
                试算（随机填伤害）
              </button>
              <button
                type="button"
                disabled={isReadOnlyView || !hasAnyTypedStats}
                onClick={clearTypedStats}
                className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-400 hover:text-zinc-200 inline-flex items-center gap-1 cursor-pointer disabled:opacity-35"
                title="清空本局已填数字"
              >
                <Eraser className="w-3.5 h-3.5" aria-hidden="true" />
                清空本局数字
              </button>
              <button
                type="button"
                onClick={() => setShowAdvancedCols((v) => !v)}
                aria-pressed={showAdvancedColumns}
                className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer"
              >
                {showAdvancedColumns ? '收起五杀 / 判垫底列' : '显示五杀 / 判垫底列'}
              </button>
            </div>
            <ToolkitTab room={room} />
          </div>
        )}

        {showRosterPicker && (
          <div className="flex flex-wrap items-center gap-1.5 p-2.5 rounded-xl surface-recessed text-xs">
            <span className="text-[11px] text-zinc-500 mr-1">点选本局上场：</span>
            {room.players.map((p) => {
              const inRound = draft.playerStats.some((s) => s.playerId === p.id);
              const cannotUncheck = inRound && draft.playerStats.length <= 2;
              return (
                <button
                  key={p.id}
                  type="button"
                  disabled={isReadOnlyView || cannotUncheck}
                  title={cannotUncheck ? '每局至少需要 2 名参战玩家' : undefined}
                  onClick={() => toggleParticipant(p.id)}
                  className={`px-2.5 py-1 rounded-lg border transition-colors cursor-pointer disabled:opacity-60 ${
                    inRound
                      ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f5e3b3] font-medium'
                      : 'surface-card text-zinc-500 hover:text-zinc-200'
                  }`}
                >
                  {p.name}
                  {p.role === 'spectator' ? '(观战)' : ''}
                </button>
              );
            })}
          </div>
        )}

        {quickAddOpen && !isReadOnlyView && onQuickAddPlayer && (
          <form
            onSubmit={(e) => void handleQuickAddSubmit(e)}
            className="flex flex-wrap items-center gap-2 p-2.5 rounded-xl surface-recessed text-xs"
          >
            <input
              type="text"
              name="inlineNewPlayer"
              autoComplete="off"
              spellCheck={false}
              maxLength={24}
              value={quickPlayerName}
              onChange={(e) => setQuickPlayerName(e.target.value)}
              placeholder="输入新队友昵称…"
              aria-label="新增上桌队友昵称"
              className="w-44 px-2.5 py-1.5 rounded-lg input-luxe focus:outline-none"
            />
            <button
              type="submit"
              disabled={quickAddBusy || !quickPlayerName.trim()}
              className="px-3 py-1.5 rounded-lg btn-gold disabled:opacity-40 font-semibold cursor-pointer"
            >
              {quickAddBusy ? '添加中…' : '添加'}
            </button>
            <button
              type="button"
              onClick={() => setQuickAddOpen(false)}
              className="px-2 py-1.5 rounded-lg btn-ghost text-zinc-400 cursor-pointer"
            >
              收起
            </button>
            {quickAddError && (
              <span role="alert" className="text-rose-300 text-[11px]">
                {quickAddError}
              </span>
            )}
          </form>
        )}

        {/* Mode live team banners (212 / 2+2+OUT / dual_212 / escort_prince) */}
        {rules.main.mode === 'mode_212' && preview.team212Summary && (
          <div className="space-y-2 text-xs">
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
              {preview.team212Summary.map((t, idx) => (
                <div
                  key={t.team}
                  className={`px-3 py-2 rounded-xl border flex items-center justify-between ${
                    idx === 0
                      ? 'bg-emerald-500/10 border-emerald-500/35 text-emerald-200'
                      : idx === preview.team212Summary!.length - 1
                      ? 'bg-rose-500/10 border-rose-500/35 text-rose-200'
                      : 'surface-recessed text-zinc-300'
                  }`}
                >
                  <span>
                    <strong>{t.team}队{t.isSolo ? '(×2)' : ''}</strong>{' '}
                    <span className="text-zinc-400">{t.playerIds.map(nameOf).join('+')}</span>
                  </span>
                  <span className="font-bold tabular-nums">{t.teamScore.toLocaleString()}</span>
                </div>
              ))}
            </div>
            {(() => {
              const outPlayers = draft.playerStats.filter((s) => s.team212 === 'OUT');
              if (outPlayers.length === 0) return null;
              return (
                <div className="px-3 py-2 rounded-xl border border-dashed border-[#d8b56c]/40 surface-recessed flex flex-wrap items-center justify-between gap-2">
                  <span className="text-zinc-300">
                    <strong className="text-[#f2dfb0]">场外把挂位（不计 2+2 主局）：</strong>
                    {outPlayers.map((op) => nameOf(op.playerId)).join('、')}
                  </span>
                  {!isReadOnlyView && onAddHook && (
                    <button
                      type="button"
                      onClick={() => openQuickHookCreator(outPlayers[0].playerId)}
                      className="px-2 py-0.5 rounded-lg bg-[#d8b56c]/16 border border-[#d8b56c]/35 text-[#f2dfb0] text-[11px] font-medium cursor-pointer"
                    >
                      + 为其绑把挂 (几比几)
                    </button>
                  )}
                </div>
              );
            })()}
          </div>
        )}

        {rules.main.mode === 'custom_10p' &&
          rules.main.custom10pVariant === 'dual_212' &&
          preview.dual212Summary && (
            <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5 text-xs">
              {(
                [
                  { label: '蓝方 212', list: preview.dual212Summary.blue, color: 'text-sky-300' },
                  { label: '红方 212', list: preview.dual212Summary.red, color: 'text-rose-300' },
                ] as const
              ).map((side) => (
                <div key={side.label} className="p-2.5 rounded-xl surface-recessed space-y-1">
                  <div className={`font-semibold ${side.color}`}>{side.label}</div>
                  {side.list.map((t, idx) => (
                    <div key={t.team} className="flex items-center justify-between text-[11px]">
                      <span>
                        <strong>{t.team}队{t.isSolo ? '(×2)' : ''}</strong>{' '}
                        <span className="text-zinc-400">{t.playerIds.map(nameOf).join('+')}</span>
                      </span>
                      <span
                        className={`font-bold tabular-nums ${
                          idx === 0
                            ? 'text-emerald-300'
                            : idx === side.list.length - 1
                            ? 'text-rose-300'
                            : 'text-zinc-300'
                        }`}
                      >
                        {t.teamScore.toLocaleString()}
                      </span>
                    </div>
                  ))}
                </div>
              ))}
            </div>
          )}

        {rules.main.mode === 'custom_10p' &&
          rules.main.custom10pVariant === 'escort_prince' &&
          (() => {
            const half = Math.ceil(draft.playerStats.length / 2);
            const blueP =
              draft.playerStats.find((s, i) => (s.team10p ? s.team10p === 'blue' : i < half) && s.isPrince) ??
              draft.playerStats.find((s, i) => (s.team10p ? s.team10p === 'blue' : i < half));
            const redP =
              draft.playerStats.find((s, i) => (s.team10p ? s.team10p === 'red' : i >= half) && s.isPrince) ??
              draft.playerStats.find((s, i) => (s.team10p ? s.team10p === 'red' : i >= half));
            const bScore = blueP ? breakdownByPlayerId.get(blueP.playerId)?.effectiveScore ?? 0 : 0;
            const rScore = redP ? breakdownByPlayerId.get(redP.playerId)?.effectiveScore ?? 0 : 0;
            return (
              <div className="px-3 py-2 rounded-xl bg-[#d8b56c]/14 border border-[#d8b56c]/35 flex flex-wrap items-center justify-between gap-2 text-xs">
                <span className="font-semibold text-[#f2dfb0]">护送王子对决</span>
                <div className="flex items-center gap-2.5 tabular-nums">
                  <span className="text-sky-300 font-semibold">
                    蓝王子 {blueP ? nameOf(blueP.playerId) : '-'} ({bScore.toLocaleString()})
                  </span>
                  <span className="text-zinc-500">VS</span>
                  <span className="text-rose-300 font-semibold">
                    红王子 {redP ? nameOf(redP.playerId) : '-'} ({rScore.toLocaleString()})
                  </span>
                </div>
              </div>
            );
          })()}

        {/* UNIFIED STATS & LIVE PROFIT/LOSS TABLE */}
        <div className="overflow-x-auto">
          <table className="w-full text-left border-collapse text-xs">
            <thead>
              <tr className="border-b border-white/[0.08] text-zinc-400">
                <th className="py-2 pr-2 font-medium">玩家</th>
                {rules.main.mode === 'mode_212' && <th className="py-2 px-2 font-medium">分队</th>}
                {rules.main.mode === 'custom_10p' && <th className="py-2 px-2 font-medium">阵营</th>}
                {showDamageCol && (
                  <th className="py-2 px-2 font-medium text-[#e8cb8a]">对英雄伤害</th>
                )}
                {metricMeta.needsTaken && <th className="py-2 px-2 font-medium">承伤</th>}
                {metricMeta.needsGold && <th className="py-2 px-2 font-medium">经济</th>}
                {(metricMeta.needsKda || rules.metric.killPenaltyPerKill > 0) && (
                  <th className="py-2 px-2 font-medium">K / D / A</th>
                )}
                {metricMeta.needsHealing && <th className="py-2 px-2 font-medium">治疗</th>}
                {metricMeta.needsHeartsteel && <th className="py-2 px-2 font-medium">心之钢</th>}
                {metricMeta.needsCustom && <th className="py-2 px-2 font-medium">自定义分</th>}
                {rules.main.mode === 'vote_culprit' && (
                  <th className="py-2 px-2 font-medium">
                    {rules.main.voteUndercoverMode ? '卧底' : '得票'}
                  </th>
                )}
                {showAdvancedColumns && (
                  <>
                    <th className="py-2 px-2 font-medium">五杀</th>
                    <th className="py-2 px-2 font-medium">违约垫底</th>
                  </>
                )}
                <th className="py-2 pl-2 text-right font-medium text-[#f2dfb0] whitespace-nowrap">
                  <span className="hidden sm:inline">名次 / 本局净分</span>
                  <span className="sm:hidden">名次 / 净分</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-white/[0.06]">
              {draft.playerStats.map((s) => {
                const p = playersById.get(s.playerId);
                const bd = breakdownByPlayerId.get(s.playerId);

                return (
                  <tr
                    key={s.playerId}
                    className={`hover:bg-white/[0.03] ${s.forcedBottom ? 'bg-rose-500/10' : ''}`}
                  >
                    <td className="py-2 pr-2 whitespace-nowrap">
                      <div className="flex items-center gap-2">
                        <span
                          className="w-2.5 h-2.5 rounded-full shrink-0"
                          style={{ backgroundColor: p?.avatarColor || '#64748b' }}
                        />
                        <div>
                          {renamingPlayerId === s.playerId ? (
                            <div className="flex items-center gap-1">
                              <input
                                type="text"
                                autoFocus
                                maxLength={24}
                                value={renameDraft}
                                aria-label="修改玩家昵称"
                                onChange={(e) => setRenameDraft(e.target.value)}
                                onKeyDown={(e) => {
                                  if (e.key === 'Enter') {
                                    e.preventDefault();
                                    commitInlineRename(s.playerId);
                                  } else if (e.key === 'Escape') {
                                    setRenamingPlayerId(null);
                                  }
                                }}
                                className="w-24 px-1.5 py-0.5 rounded input-luxe text-zinc-100 text-xs"
                              />
                              <button
                                type="button"
                                onClick={() => commitInlineRename(s.playerId)}
                                className="px-1.5 py-0.5 rounded btn-gold text-[10px] font-semibold cursor-pointer"
                              >
                                保存
                              </button>
                              <button
                                type="button"
                                onClick={() => setRenamingPlayerId(null)}
                                className="p-0.5 text-zinc-400 hover:text-zinc-200 cursor-pointer"
                                aria-label="取消改名"
                              >
                                <X className="w-3 h-3" aria-hidden="true" />
                              </button>
                            </div>
                          ) : (
                            <div className="flex items-center gap-1">
                              <span className="font-semibold text-zinc-100">
                                {p?.name || s.playerId}
                              </span>
                              {!isReadOnlyView && onRenamePlayer && (
                                <button
                                  type="button"
                                  onClick={() => startInlineRename(s.playerId, p?.name || s.playerId)}
                                  title="自定义主播/好友昵称"
                                  aria-label={`修改 ${p?.name || s.playerId} 昵称`}
                                  className="p-0.5 rounded text-zinc-500 hover:text-[#e8cb8a] cursor-pointer"
                                >
                                  <Pencil className="w-3 h-3" aria-hidden="true" />
                                </button>
                              )}
                              {!isReadOnlyView && onAddHook && draft.playerStats.length >= 2 && (
                                <button
                                  type="button"
                                  onClick={() => openQuickHookCreator(s.playerId)}
                                  title={`为 ${p?.name || s.playerId} 快速新建把挂或单局单挑`}
                                  aria-label={`为 ${p?.name || s.playerId} 挂把挂或单挑`}
                                  className="px-1 py-0.2 rounded bg-[#d8b56c]/14 hover:bg-[#d8b56c]/28 border border-[#d8b56c]/30 text-[#f2dfb0] text-[10px] font-semibold cursor-pointer"
                                >
                                  挂
                                </button>
                              )}
                              {!isReadOnlyView && draft.playerStats.length > 2 && (
                                <button
                                  type="button"
                                  onClick={() => toggleParticipant(s.playerId)}
                                  title="移出本局（如 4 人排到路人不算）"
                                  aria-label={`移出本局 ${p?.name || s.playerId}`}
                                  className="p-0.5 rounded text-zinc-600 hover:text-rose-300 cursor-pointer"
                                >
                                  <X className="w-3 h-3" aria-hidden="true" />
                                </button>
                              )}
                              {!showAdvancedColumns &&
                                rules.metric.applyHandicap &&
                                (s.handicapMultiplier ?? p?.handicapMultiplier ?? 1) !== 1 && (
                                  <span
                                    className="px-1.5 py-0.2 rounded bg-[#d8b56c]/16 border border-[#d8b56c]/30 text-[#e8cb8a] text-[10px] tabular-nums"
                                    title="个人让分系数已生效"
                                  >
                                    ×{Number((s.handicapMultiplier ?? p?.handicapMultiplier ?? 1).toFixed(2))}
                                  </span>
                                )}
                              {!showAdvancedColumns && s.pentakills > 0 && (
                                <span className="px-1.5 py-0.2 rounded bg-[#d8b56c]/16 text-[#f2dfb0] text-[10px]">
                                  五杀×{s.pentakills}
                                </span>
                              )}
                              {!showAdvancedColumns && s.forcedBottom && (
                                <span className="px-1.5 py-0.2 rounded bg-rose-500/20 text-rose-200 text-[10px]">
                                  垫底
                                </span>
                              )}
                            </div>
                          )}
                          {rules.metric.applyHandicap && showAdvancedColumns && (
                            <div className="flex items-center gap-1 mt-1 text-[10px] text-[#e5c886]">
                              <span>×</span>
                              <input
                                type="number"
                                disabled={isReadOnlyView}
                                min={0.5}
                                max={5}
                                step={0.1}
                                value={s.handicapMultiplier ?? p?.handicapMultiplier ?? 1}
                                onChange={(e) =>
                                  updatePlayerStat(s.playerId, {
                                    handicapMultiplier: Math.min(
                                      5,
                                      Math.max(0.5, Number(e.target.value) || 1)
                                    ),
                                  })
                                }
                                aria-label={`${p?.name || s.playerId} 让分系数`}
                                className="w-11 px-1 py-0.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                              />
                              <span>+</span>
                              <input
                                type="number"
                                disabled={isReadOnlyView}
                                step={1000}
                                value={s.handicapBonus ?? p?.handicapBonus ?? 0}
                                onChange={(e) =>
                                  updatePlayerStat(s.playerId, {
                                    handicapBonus: Number(e.target.value) || 0,
                                  })
                                }
                                aria-label={`${p?.name || s.playerId} 固定让伤`}
                                className="w-14 px-1 py-0.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                              />
                            </div>
                          )}
                        </div>
                      </div>
                    </td>

                    {rules.main.mode === 'mode_212' && (
                      <td className="py-2 px-2">
                        <div className="inline-flex rounded surface-recessed p-0.5">
                          {(['A', 'B', 'C', 'OUT'] as Team212Id[]).map((tid) => (
                            <button
                              key={tid}
                              type="button"
                              disabled={isReadOnlyView}
                              title={tid === 'OUT' ? '场外把挂位：不计 2+2 主局，自由参与把挂' : `${tid}队`}
                              onClick={() => updatePlayerStat(s.playerId, { team212: tid })}
                              className={`px-1.5 py-0.5 rounded text-[11px] font-bold cursor-pointer disabled:opacity-50 ${
                                s.team212 === tid
                                  ? tid === 'OUT'
                                    ? 'bg-emerald-500/20 text-emerald-200'
                                    : 'bg-[#d8b56c]/20 text-[#f2dfb0]'
                                  : 'text-zinc-500'
                              }`}
                            >
                              {tid === 'OUT' ? '外' : tid}
                            </button>
                          ))}
                        </div>
                      </td>
                    )}

                    {rules.main.mode === 'custom_10p' && (
                      <td className="py-2 px-2 whitespace-nowrap">
                        <div className="flex items-center gap-1">
                          <button
                            type="button"
                            disabled={isReadOnlyView}
                            onClick={() =>
                              setDraft((prev) => {
                                const toggled = prev.playerStats.map((st) =>
                                  st.playerId === s.playerId
                                    ? {
                                        ...st,
                                        team10p: (st.team10p === 'blue'
                                          ? 'red'
                                          : 'blue') as Team10pSide,
                                      }
                                    : st
                                );
                                return {
                                  ...prev,
                                  playerStats:
                                    prev.ruleSnapshot.main.custom10pVariant === 'escort_prince'
                                      ? normalizeEscortPrinces(toggled)
                                      : toggled,
                                };
                              })
                            }
                            className={`px-2 py-0.5 rounded text-[11px] font-semibold cursor-pointer disabled:opacity-50 ${
                              s.team10p === 'blue'
                                ? 'bg-sky-500/20 text-sky-200 border border-sky-400/35'
                                : 'bg-rose-500/20 text-rose-200 border border-rose-400/35'
                            }`}
                          >
                            {s.team10p === 'blue' ? '蓝方' : '红方'}
                          </button>
                          {rules.main.custom10pVariant === 'escort_prince' && (
                            <button
                              type="button"
                              disabled={isReadOnlyView}
                              onClick={() => selectSidePrince(s.playerId)}
                              className={`px-1.5 py-0.5 rounded text-[11px] cursor-pointer disabled:opacity-50 ${
                                s.isPrince
                                  ? 'bg-[#d8b56c]/20 text-[#f2dfb0] border border-[#d8b56c]/40'
                                  : 'surface-recessed text-zinc-500'
                              }`}
                            >
                              王子
                            </button>
                          )}
                          {rules.main.custom10pVariant === 'dual_212' && (
                            <select
                              disabled={isReadOnlyView}
                              aria-label={`${p?.name || s.playerId} 分队`}
                              value={s.team212 || 'A'}
                              onChange={(e) =>
                                updatePlayerStat(s.playerId, {
                                  team212: e.target.value as Team212Id,
                                })
                              }
                              className="input-luxe rounded px-1 py-0.5 text-[11px]"
                            >
                              <option value="A">A</option>
                              <option value="B">B</option>
                              <option value="C">C</option>
                            </select>
                          )}
                        </div>
                      </td>
                    )}

                    {showDamageCol && (
                      <td className="py-2 px-2">
                        <input
                          type="number"
                          inputMode="numeric"
                          disabled={isReadOnlyView}
                          min={0}
                          value={s.damage || ''}
                          placeholder="0"
                          aria-label={`${p?.name || s.playerId} 对英雄伤害`}
                          onChange={(e) =>
                            updatePlayerStat(s.playerId, {
                              damage: Math.max(0, Number(e.target.value) || 0),
                            })
                          }
                          className="w-24 sm:w-32 px-2 sm:px-2.5 py-1.5 rounded-lg input-luxe text-sm text-[#f2dfb0] font-semibold tabular-nums focus:outline-none disabled:opacity-60"
                        />
                      </td>
                    )}

                    {metricMeta.needsTaken && (
                      <td className="py-2 px-2">
                        <input
                          type="number"
                          inputMode="numeric"
                          disabled={isReadOnlyView}
                          min={0}
                          value={s.damageTaken || ''}
                          placeholder="0"
                          aria-label={`${p?.name || s.playerId} 承伤`}
                          onChange={(e) =>
                            updatePlayerStat(s.playerId, {
                              damageTaken: Math.max(0, Number(e.target.value) || 0),
                            })
                          }
                          className="w-24 px-2 py-1.5 rounded-lg input-luxe text-zinc-200 tabular-nums disabled:opacity-60"
                        />
                      </td>
                    )}

                    {metricMeta.needsGold && (
                      <td className="py-2 px-2">
                        <input
                          type="number"
                          inputMode="numeric"
                          disabled={isReadOnlyView}
                          min={0}
                          value={s.gold || ''}
                          placeholder="0"
                          aria-label={`${p?.name || s.playerId} 经济`}
                          onChange={(e) =>
                            updatePlayerStat(s.playerId, {
                              gold: Math.max(0, Number(e.target.value) || 0),
                            })
                          }
                          className="w-20 px-2 py-1.5 rounded-lg input-luxe text-zinc-200 tabular-nums disabled:opacity-60"
                        />
                      </td>
                    )}

                    {(metricMeta.needsKda || rules.metric.killPenaltyPerKill > 0) && (
                      <td className="py-2 px-2 whitespace-nowrap">
                        <div className="flex items-center gap-1">
                          <input
                            type="number"
                            disabled={isReadOnlyView}
                            min={0}
                            value={s.kills}
                            onChange={(e) =>
                              updatePlayerStat(s.playerId, {
                                kills: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            aria-label="击杀"
                            className="w-11 px-1 py-1 rounded input-luxe text-center tabular-nums"
                          />
                          <span className="text-zinc-600">/</span>
                          <input
                            type="number"
                            disabled={isReadOnlyView}
                            min={0}
                            value={s.deaths}
                            onChange={(e) =>
                              updatePlayerStat(s.playerId, {
                                deaths: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            aria-label="死亡"
                            className="w-11 px-1 py-1 rounded input-luxe text-center tabular-nums"
                          />
                          <span className="text-zinc-600">/</span>
                          <input
                            type="number"
                            disabled={isReadOnlyView}
                            min={0}
                            value={s.assists}
                            onChange={(e) =>
                              updatePlayerStat(s.playerId, {
                                assists: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            aria-label="助攻"
                            className="w-11 px-1 py-1 rounded input-luxe text-center tabular-nums"
                          />
                        </div>
                      </td>
                    )}

                    {metricMeta.needsHealing && (
                      <td className="py-2 px-2">
                        <input
                          type="number"
                          disabled={isReadOnlyView}
                          min={0}
                          value={s.healing || ''}
                          placeholder="0"
                          aria-label={`${p?.name || s.playerId} 治疗量`}
                          onChange={(e) =>
                            updatePlayerStat(s.playerId, {
                              healing: Math.max(0, Number(e.target.value) || 0),
                            })
                          }
                          className="w-24 px-2 py-1.5 rounded-lg input-luxe text-emerald-300 tabular-nums"
                        />
                      </td>
                    )}

                    {metricMeta.needsHeartsteel && (
                      <td className="py-2 px-2">
                        <input
                          type="number"
                          disabled={isReadOnlyView}
                          min={0}
                          value={s.heartsteelStacks || ''}
                          placeholder="0"
                          aria-label={`${p?.name || s.playerId} 心之钢层数`}
                          onChange={(e) =>
                            updatePlayerStat(s.playerId, {
                              heartsteelStacks: Math.max(0, Number(e.target.value) || 0),
                            })
                          }
                          className="w-20 px-2 py-1.5 rounded-lg input-luxe text-rose-300 tabular-nums"
                        />
                      </td>
                    )}

                    {metricMeta.needsCustom && (
                      <td className="py-2 px-2">
                        <input
                          type="number"
                          disabled={isReadOnlyView}
                          value={s.customScore || ''}
                          placeholder="0"
                          aria-label={`${p?.name || s.playerId} 自定义分`}
                          onChange={(e) =>
                            updatePlayerStat(s.playerId, {
                              customScore: Number(e.target.value) || 0,
                            })
                          }
                          className="w-20 px-2 py-1.5 rounded-lg input-luxe text-zinc-200 tabular-nums"
                        />
                      </td>
                    )}

                    {rules.main.mode === 'vote_culprit' && (
                      <td className="py-2 px-2">
                        {rules.main.voteUndercoverMode ? (
                          <label className="inline-flex items-center gap-1 cursor-pointer text-purple-300">
                            <input
                              type="checkbox"
                              disabled={isReadOnlyView}
                              checked={Boolean(s.isUndercover)}
                              onChange={(e) =>
                                updatePlayerStat(s.playerId, {
                                  isUndercover: e.target.checked,
                                })
                              }
                            />
                            卧底
                          </label>
                        ) : (
                          <input
                            type="number"
                            disabled={isReadOnlyView}
                            min={0}
                            value={s.votesReceived ?? 0}
                            aria-label={`${p?.name || s.playerId} 得票数`}
                            onChange={(e) =>
                              updatePlayerStat(s.playerId, {
                                votesReceived: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            className="w-14 px-2 py-1 rounded input-luxe text-center tabular-nums"
                          />
                        )}
                      </td>
                    )}

                    {showAdvancedColumns && (
                      <>
                        <td className="py-2 px-2">
                          <input
                            type="number"
                            disabled={isReadOnlyView}
                            min={0}
                            max={9}
                            value={s.pentakills}
                            onChange={(e) =>
                              updatePlayerStat(s.playerId, {
                                pentakills: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            aria-label="五杀次数"
                            className="w-12 px-1 py-1 rounded input-luxe text-center text-[#e8cb8a] tabular-nums"
                          />
                        </td>
                        <td className="py-2 px-2 whitespace-nowrap">
                          <label className="inline-flex items-center gap-1 cursor-pointer text-rose-300">
                            <input
                              type="checkbox"
                              disabled={isReadOnlyView}
                              checked={s.forcedBottom}
                              onChange={(e) =>
                                updatePlayerStat(s.playerId, {
                                  forcedBottom: e.target.checked,
                                })
                              }
                            />
                            <span className="text-[11px]">垫底</span>
                          </label>
                        </td>
                      </>
                    )}

                    <td className="py-2 pl-2 text-right whitespace-nowrap">
                      <div className="flex items-center justify-end gap-2">
                        {rules.main.mode === 'mode_212' && s.team212 === 'OUT' ? (
                          <span className="px-1.5 py-0.2 rounded bg-emerald-500/18 text-emerald-200 text-[10px] font-semibold">
                            场外
                          </span>
                        ) : (
                          bd &&
                          bd.rank > 0 && (
                            <span className="text-[11px] text-zinc-500 tabular-nums">
                              #{bd.rank}
                            </span>
                          )
                        )}
                        <AmountBadge
                          cents={bd?.totalCents ?? 0}
                          preset={room.unitPreset}
                          displayMode={displayMode}
                          className="text-sm"
                        />
                      </div>
                      {rules.metric.metricType !== 'damage' && bd && (
                        <div className="text-[10px] text-zinc-500 tabular-nums">
                          分 {bd.effectiveScore.toLocaleString()}
                        </div>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>

        {/* Excluded / Dropped Players Restore Strip (e.g. 4 friends drop 1 matched stranger) */}
        {(() => {
          const inRoundIds = new Set(draft.playerStats.map((s) => s.playerId));
          const droppedPlayers = room.players.filter(
            (p) => p.role === 'player' && p.active && !inRoundIds.has(p.id)
          );
          if (droppedPlayers.length === 0) return null;
          return (
            <div className="px-3 py-2 rounded-xl border border-dashed border-amber-400/35 bg-amber-500/8 flex flex-wrap items-center gap-1.5 text-xs">
              <span className="text-amber-200 font-medium">
                已移出本局（路人不算）：
              </span>
              {droppedPlayers.map((dp) => (
                <button
                  key={dp.id}
                  type="button"
                  disabled={isReadOnlyView}
                  onClick={() => toggleParticipant(dp.id)}
                  title={`点击恢复「${dp.name}」参与本局`}
                  className="px-2 py-0.5 rounded-lg bg-white/[0.06] hover:bg-white/[0.12] border border-white/[0.12] text-zinc-200 text-[11px] inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
                >
                  <span>{dp.name}</span>
                  <span className="text-[#f2dfb0]">↺ 恢复</span>
                </button>
              ))}
            </div>
          );
        })()}

        {/* Compact Optional Side Pots Toggle Strip */}
        <div
          ref={hooksSectionRef}
          className="pt-3 border-t border-white/[0.07] space-y-2.5"
        >
          {(() => {
            const sidePotDefs: Array<{
              key: SidePanelKey;
              label: string;
              activeFlag: boolean;
              alwaysVisible?: boolean;
            }> = [
              {
                key: 'hooks',
                label: `⚔️ 把挂 / 单挑${
                  activeHookList.length + draft.adhocHooks.length > 0
                    ? ` (${activeHookList.length + draft.adhocHooks.length})`
                    : ''
                }`,
                activeFlag: activeHookList.length > 0 || draft.adhocHooks.length > 0,
                alwaysVisible: true,
              },
              {
                key: 'niuniu',
                label: `伤害凑十${rules.niuniu.enabled ? ' · 开' : ''}`,
                activeFlag: rules.niuniu.enabled,
              },
              {
                key: 'jinhua',
                label: `末三位比拼${rules.jinhua.enabled ? ' · 开' : ''}`,
                activeFlag: rules.jinhua.enabled,
              },
              {
                key: 'damageDiff',
                label: `伤害差额${rules.damageDiff.enabled ? ' · 开' : ''}`,
                activeFlag: rules.damageDiff.enabled,
              },
              {
                key: 'fines',
                label: `禁炸/加扣分${
                  draft.bonusFines.length > 0 ? ` (${draft.bonusFines.length})` : ''
                }`,
                activeFlag: draft.bonusFines.length > 0,
              },
              {
                key: 'sideBets',
                label: `观战互动${
                  draft.sideBets.length > 0 ? ` (${draft.sideBets.length})` : ''
                }`,
                activeFlag: draft.sideBets.length > 0,
              },
            ];
            const visibleSidePots = showAllSidePots
              ? sidePotDefs
              : sidePotDefs.filter((sp) => sp.alwaysVisible || sp.activeFlag || openSidePanel === sp.key);
            return (
              <div className="flex flex-wrap items-center gap-1.5 text-xs">
                {visibleSidePots.map((sp) => (
                  <button
                    key={sp.key}
                    type="button"
                    onClick={() =>
                      setOpenSidePanel((cur) => (cur === sp.key ? null : sp.key))
                    }
                    className={`px-2.5 py-1 rounded-lg border transition-colors cursor-pointer ${
                      openSidePanel === sp.key
                        ? 'bg-[#d8b56c]/18 border-[#d8b56c]/45 text-[#f5e3b3] font-semibold'
                        : sp.activeFlag
                        ? 'bg-emerald-500/12 border-emerald-400/35 text-emerald-200 font-medium'
                        : sp.alwaysVisible
                        ? 'bg-[#d8b56c]/10 border-[#d8b56c]/30 text-[#f2dfb0] hover:bg-[#d8b56c]/18 font-medium'
                        : 'surface-recessed text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    {sp.label}
                  </button>
                ))}
                <button
                  type="button"
                  onClick={() => setShowAllSidePots((v) => !v)}
                  className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 hover:text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
                >
                  <Plus className="w-3 h-3" aria-hidden="true" />
                  {showAllSidePots ? '收起附加玩法' : '附加玩法（凑十/末三位/加扣分/互动）'}
                </button>
              </div>
            );
          })()}

          {/* Side Panel: Hooks */}
          {openSidePanel === 'hooks' && (
            <fieldset
              disabled={isReadOnlyView}
              className="p-3 rounded-xl surface-recessed space-y-3 text-xs border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
            >
              <div className="space-y-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="font-medium text-[#e8cb8a]">① 持续把挂（跨局每局自动结算 · 累计大比分 · 支持几比几）</div>
                  {!isReadOnlyView && onAddHook && draft.playerStats.length >= 2 && (
                    <button
                      type="button"
                      onClick={() =>
                        quickHookOpen ? setQuickHookOpen(false) : openQuickHookCreator()
                      }
                      className="px-2.5 py-1 rounded-lg btn-gold text-[11px] font-semibold inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Plus className="w-3 h-3" aria-hidden="true" />
                      {quickHookOpen ? '收起新建' : '快速新增把挂'}
                    </button>
                  )}
                </div>

                {quickHookOpen && !isReadOnlyView && onAddHook && (
                  <form
                    onSubmit={handleSubmitQuickHook}
                    className="p-2.5 rounded-xl surface-card border border-[#d8b56c]/35 space-y-2"
                  >
                    <div className="flex flex-wrap items-center gap-1.5">
                      <select
                        aria-label="新把挂玩家A"
                        value={qhPlayerA}
                        onChange={(e) => setQhPlayerA(e.target.value)}
                        className="px-2 py-1 rounded input-luxe text-zinc-100"
                      >
                        {draft.playerStats.map((s) => (
                          <option key={s.playerId} value={s.playerId}>
                            {nameOf(s.playerId)}{s.team212 === 'OUT' ? '(场外)' : ''}
                          </option>
                        ))}
                      </select>
                      <span className="text-[#e8cb8a] font-bold">VS</span>
                      <select
                        aria-label="新把挂玩家B"
                        value={qhPlayerB}
                        onChange={(e) => setQhPlayerB(e.target.value)}
                        className="px-2 py-1 rounded input-luxe text-zinc-100"
                      >
                        {draft.playerStats.map((s) => (
                          <option key={s.playerId} value={s.playerId}>
                            {nameOf(s.playerId)}{s.team212 === 'OUT' ? '(场外)' : ''}
                          </option>
                        ))}
                      </select>
                      <label className="inline-flex items-center gap-1">
                        <span className="text-zinc-400">基准分:</span>
                        <input
                          type="number"
                          min={0.01}
                          step="any"
                          value={qhStake}
                          onChange={(e) => setQhStake(e.target.value)}
                          className="w-16 px-1.5 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                        />
                      </label>
                      <input
                        type="text"
                        value={qhNote}
                        onChange={(e) => setQhNote(e.target.value)}
                        placeholder="备注(可选)"
                        className="w-24 px-2 py-1 rounded input-luxe"
                      />
                    </div>
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11px]">
                      <div className="inline-flex items-center gap-1">
                        <span className="text-zinc-400">伤害比:</span>
                        <input
                          type="number"
                          min={0.1}
                          max={10}
                          step={0.1}
                          aria-label="伤害比A"
                          value={qhScoreA}
                          onChange={(e) => setQhScoreA(e.target.value)}
                          className="w-12 px-1 py-0.5 rounded input-luxe text-center text-[#f2dfb0] tabular-nums"
                        />
                        <span>:</span>
                        <input
                          type="number"
                          min={0.1}
                          max={10}
                          step={0.1}
                          aria-label="伤害比B"
                          value={qhScoreB}
                          onChange={(e) => setQhScoreB(e.target.value)}
                          className="w-12 px-1 py-0.5 rounded input-luxe text-center text-[#f2dfb0] tabular-nums"
                        />
                        {([['1', '1'], ['1', '1.5'], ['1', '2'], ['2', '1']] as const).map(([a, b]) => (
                          <button
                            key={`sr_${a}_${b}`}
                            type="button"
                            onClick={() => {
                              setQhScoreA(a);
                              setQhScoreB(b);
                            }}
                            className="px-1.5 py-0.5 rounded btn-ghost text-[10px] text-zinc-300 cursor-pointer"
                          >
                            {a}:{b}
                          </button>
                        ))}
                      </div>
                      <div className="inline-flex items-center gap-1">
                        <span className="text-zinc-400">积分系数比:</span>
                        <input
                          type="number"
                          min={0.1}
                          max={10}
                          step={0.1}
                          aria-label="系数比A"
                          value={qhPayoutA}
                          onChange={(e) => setQhPayoutA(e.target.value)}
                          className="w-12 px-1 py-0.5 rounded input-luxe text-center text-emerald-300 tabular-nums"
                        />
                        <span>:</span>
                        <input
                          type="number"
                          min={0.1}
                          max={10}
                          step={0.1}
                          aria-label="系数比B"
                          value={qhPayoutB}
                          onChange={(e) => setQhPayoutB(e.target.value)}
                          className="w-12 px-1 py-0.5 rounded input-luxe text-center text-emerald-300 tabular-nums"
                        />
                      </div>
                      <label
                        className="inline-flex items-center gap-1 text-sky-200/90 cursor-pointer"
                        title="勾选后按原始伤害直比，不乘个人系数"
                      >
                        <input
                          type="checkbox"
                          checked={qhIgnoreHandicap}
                          onChange={(e) => setQhIgnoreHandicap(e.target.checked)}
                        />
                        原始伤害直比(不含个人系数)
                      </label>
                    </div>
                    {(() => {
                      const srA = normalizeHookRatio(Number(qhScoreA));
                      const srB = normalizeHookRatio(Number(qhScoreB));
                      const prA = normalizeHookRatio(Number(qhPayoutA));
                      const prB = normalizeHookRatio(Number(qhPayoutB));
                      const base = Math.max(
                        1,
                        toCents(Number(qhStake) || fromCents(defaultPerMemberStakeCents(rules.main)))
                      );
                      const aWinGet = formatRanch(Math.round(base * prB), room.unitPreset, { withEmoji: false });
                      const bWinGet = formatRanch(Math.round(base * prA), room.unitPreset, { withEmoji: false });
                      const equivHint =
                        srA === srB
                          ? '双方 1:1 伤害直比'
                          : srB > srA
                          ? `等价于 ${nameOf(qhPlayerA)} 需超 ${nameOf(qhPlayerB)} 的 ${Math.round((srB / srA) * 100) / 100} 倍才胜`
                          : `等价于 ${nameOf(qhPlayerB)} 需超 ${nameOf(qhPlayerA)} 的 ${Math.round((srA / srB) * 100) / 100} 倍才胜`;
                      return (
                        <div className="px-2 py-1.5 rounded-lg bg-[#d8b56c]/10 border border-dashed border-[#d8b56c]/30 text-[11px] text-zinc-200 space-y-0.5">
                          <div>
                            口径预览：{nameOf(qhPlayerA)}(伤×{srA}) vs {nameOf(qhPlayerB)}(伤×{srB})（{equivHint}）
                          </div>
                          <div>
                            积分系数比 {formatHookRatioLabel(prA, prB)}：{nameOf(qhPlayerA)}胜得 <strong>{aWinGet}</strong> / {nameOf(qhPlayerB)}胜得 <strong>{bWinGet}</strong>
                          </div>
                        </div>
                      );
                    })()}
                    <div className="flex justify-end gap-1.5">
                      <button
                        type="button"
                        onClick={() => setQuickHookOpen(false)}
                        className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-400 cursor-pointer"
                      >
                        取消
                      </button>
                      <button
                        type="submit"
                        disabled={
                          !qhPlayerA ||
                          !qhPlayerB ||
                          qhPlayerA === qhPlayerB ||
                          isQuickHookPairAlreadyActive
                        }
                        title={isQuickHookPairAlreadyActive ? '这对玩家已有生效把挂' : undefined}
                        className="px-3 py-1 rounded-lg btn-gold disabled:opacity-40 font-semibold cursor-pointer"
                      >
                        {isQuickHookPairAlreadyActive ? '已绑定把挂' : '确认绑定'}
                      </button>
                    </div>
                  </form>
                )}

                {activeHookList.length === 0 ? (
                  <div className="text-zinc-500">
                    暂无长期把挂，可点上方「快速新增把挂」或使用下方临挂。
                  </div>
                ) : (
                  activeHookList.map((hook) => {
                    const entry = effectiveDraft.persistentHookEntries.find(
                      (e) => e.hookId === hook.id
                    ) ?? { hookId: hook.id, enabled: hook.active, overrideWinner: 'auto' };
                    const hRes = preview.persistentHookResults.find(
                      (r) => r.hookId === hook.id
                    );
                    const hasSR = normalizeHookRatio(hook.scoreRatioA) !== 1 || normalizeHookRatio(hook.scoreRatioB) !== 1;
                    const hasPR = normalizeHookRatio(hook.payoutRatioA) !== 1 || normalizeHookRatio(hook.payoutRatioB) !== 1;
                    return (
                      <div
                        key={hook.id}
                        className="p-2 rounded-lg surface-card space-y-1"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <label className="inline-flex flex-wrap items-center gap-1.5 cursor-pointer">
                            <input
                              type="checkbox"
                              checked={entry.enabled}
                              onChange={(e) => {
                                const checked = e.target.checked;
                                setDraft((prev) => ({
                                  ...prev,
                                  persistentHookEntries: prev.persistentHookEntries.some(
                                    (x) => x.hookId === hook.id
                                  )
                                    ? prev.persistentHookEntries.map((x) =>
                                        x.hookId === hook.id ? { ...x, enabled: checked } : x
                                      )
                                    : [
                                        ...prev.persistentHookEntries,
                                        { hookId: hook.id, enabled: checked, overrideWinner: 'auto' },
                                      ],
                                }));
                              }}
                            />
                            <span className="font-semibold text-zinc-100">
                              {nameOf(hook.playerAId)} vs {nameOf(hook.playerBId)}
                            </span>
                            <span className="text-[#e8cb8a]">
                              ({formatRanch(hook.stakeCents, room.unitPreset, { withEmoji: false })})
                            </span>
                            {hasSR && (
                              <span className="px-1.5 py-0.2 rounded bg-[#d8b56c]/16 text-[#f2dfb0] text-[10px] font-semibold tabular-nums">
                                伤害 {formatHookRatioLabel(hook.scoreRatioA, hook.scoreRatioB)}
                              </span>
                            )}
                            {hasPR && (
                              <span className="px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-200 text-[10px] font-semibold tabular-nums">
                                系数 {formatHookRatioLabel(hook.payoutRatioA, hook.payoutRatioB)}
                              </span>
                            )}
                            {hook.ignoreHandicap && (
                              <span
                                className="px-1.5 py-0.2 rounded bg-sky-500/15 text-sky-200 text-[10px] font-semibold"
                                title="按原始伤害直比，不乘个人系数"
                              >
                                原始伤害
                              </span>
                            )}
                          </label>
                          <div className="flex items-center gap-1.5">
                            {hRes && (
                              <span className="text-emerald-300 font-medium">
                                {hRes.winnerId === 'draw' ? '平局' : `${nameOf(hRes.winnerId)} 胜`}
                              </span>
                            )}
                            {!isReadOnlyView && onUpdateHook && (hook.ignoreHandicap || rules.metric.applyHandicap) && (
                              <button
                                type="button"
                                title={
                                  hook.ignoreHandicap
                                    ? '当前按原始伤害直比，点击切换为含个人系数'
                                    : '当前含个人系数，点击切换为按原始伤害直比'
                                }
                                onClick={() =>
                                  onUpdateHook(hook.id, {
                                    ignoreHandicap: !hook.ignoreHandicap,
                                  })
                                }
                                className={`px-1.5 py-0.5 rounded text-[10px] cursor-pointer ${
                                  hook.ignoreHandicap
                                    ? 'bg-sky-500/18 border border-sky-400/35 text-sky-200'
                                    : 'btn-ghost text-zinc-300'
                                }`}
                              >
                                {hook.ignoreHandicap ? '切含系数' : '切原始伤害'}
                              </button>
                            )}
                            {!isReadOnlyView && onUpdateHook && (
                              <button
                                type="button"
                                title="对调把挂双方与比例"
                                onClick={() =>
                                  onUpdateHook(hook.id, {
                                    playerAId: hook.playerBId,
                                    playerBId: hook.playerAId,
                                    scoreRatioA: hook.scoreRatioB ?? 1,
                                    scoreRatioB: hook.scoreRatioA ?? 1,
                                    payoutRatioA: hook.payoutRatioB ?? 1,
                                    payoutRatioB: hook.payoutRatioA ?? 1,
                                  })
                                }
                                className="px-1.5 py-0.5 rounded btn-ghost text-[10px] text-zinc-300 cursor-pointer"
                              >
                                ⇄对调
                              </button>
                            )}
                            <select
                              aria-label="把挂胜负判定"
                              value={entry.overrideWinner}
                              onChange={(e) => {
                                const val = e.target.value;
                                setDraft((prev) => ({
                                  ...prev,
                                  persistentHookEntries: prev.persistentHookEntries.some(
                                    (x) => x.hookId === hook.id
                                  )
                                    ? prev.persistentHookEntries.map((x) =>
                                        x.hookId === hook.id ? { ...x, overrideWinner: val } : x
                                      )
                                    : [
                                        ...prev.persistentHookEntries,
                                        { hookId: hook.id, enabled: entry.enabled, overrideWinner: val },
                                      ],
                                }));
                              }}
                              className="px-2 py-1 rounded input-luxe text-zinc-200"
                            >
                              <option value="auto">按数据自动判</option>
                              <option value={hook.playerAId}>{nameOf(hook.playerAId)} 胜</option>
                              <option value={hook.playerBId}>{nameOf(hook.playerBId)} 胜</option>
                              <option value="draw">平局不结</option>
                            </select>
                            {!isReadOnlyView && onDeleteHook && (
                              <button
                                type="button"
                                aria-label="删除此把挂"
                                onClick={() => onDeleteHook(hook.id)}
                                className="p-1 text-zinc-500 hover:text-rose-300 cursor-pointer"
                              >
                                <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                              </button>
                            )}
                          </div>
                        </div>
                        {hRes?.formulaNote && (
                          <div className="text-[11px] text-zinc-400 pl-5 tabular-nums">
                            {hRes.formulaNote}
                          </div>
                        )}
                      </div>
                    );
                  })
                )}
              </div>

              <div className="pt-2 border-t border-white/[0.08] space-y-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium text-[#e8cb8a]">② 单局单挑 / 临挂（只算本局 · 1v1 单挑或 1v4 围剿单挑）</span>
                  <div className="flex gap-1.5">
                    <button
                      type="button"
                      disabled={!hasEnoughPlayers}
                      title={!hasEnoughPlayers ? '至少需要 2 名参战玩家' : undefined}
                      onClick={() => addAdHocHook(false)}
                      className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-200 disabled:opacity-40 inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Plus className="w-3 h-3" aria-hidden="true" /> 单局单挑 1v1
                    </button>
                    <button
                      type="button"
                      disabled={!hasEnoughPlayers}
                      title={!hasEnoughPlayers ? '至少需要 2 名参战玩家' : undefined}
                      onClick={() => addAdHocHook(true)}
                      className="px-2.5 py-1 rounded-lg bg-[#d8b56c]/16 border border-[#d8b56c]/35 text-[#f2dfb0] disabled:opacity-40 inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Plus className="w-3 h-3" aria-hidden="true" /> 1v4 围剿单挑
                    </button>
                  </div>
                </div>

                {draft.adhocHooks.map((ah) => (
                  <div
                    key={ah.id}
                    className="flex flex-wrap items-center gap-1.5 p-2 rounded-lg surface-card"
                  >
                    <input
                      type="text"
                      value={ah.label}
                      aria-label="临挂名称"
                      onChange={(e) =>
                        setDraft((prev) => ({
                          ...prev,
                          adhocHooks: prev.adhocHooks.map((x) =>
                            x.id === ah.id ? { ...x, label: e.target.value } : x
                          ),
                        }))
                      }
                      className="w-24 px-2 py-1 rounded input-luxe"
                    />
                    <select
                      aria-label="临挂挑战者"
                      value={ah.challengerId}
                      onChange={(e) => {
                        const cid = e.target.value;
                        setDraft((prev) => ({
                          ...prev,
                          adhocHooks: prev.adhocHooks.map((x) =>
                            x.id === ah.id
                              ? {
                                  ...x,
                                  challengerId: cid,
                                  opponentIds: x.opponentIds.filter((oid) => oid !== cid),
                                }
                              : x
                          ),
                        }));
                      }}
                      className="px-2 py-1 rounded input-luxe"
                    >
                      {draft.playerStats.map((s) => (
                        <option key={s.playerId} value={s.playerId}>
                          {nameOf(s.playerId)}
                        </option>
                      ))}
                    </select>
                    <span className="text-zinc-500">挂</span>
                    <div className="flex flex-wrap gap-1">
                      {draft.playerStats
                        .filter((s) => s.playerId !== ah.challengerId)
                        .map((s) => {
                          const checked = ah.opponentIds.includes(s.playerId);
                          return (
                            <button
                              key={s.playerId}
                              type="button"
                              onClick={() =>
                                setDraft((prev) => ({
                                  ...prev,
                                  adhocHooks: prev.adhocHooks.map((x) =>
                                    x.id === ah.id
                                      ? {
                                          ...x,
                                          opponentIds: checked
                                            ? x.opponentIds.filter((id) => id !== s.playerId)
                                            : [...x.opponentIds, s.playerId],
                                        }
                                      : x
                                  ),
                                }))
                              }
                              className={`px-2 py-0.5 rounded border cursor-pointer ${
                                checked
                                  ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#e8cb8a]'
                                  : 'surface-recessed text-zinc-500'
                              }`}
                            >
                              {nameOf(s.playerId)}
                            </button>
                          );
                        })}
                    </div>
                    <input
                      type="number"
                      min={0}
                      step="any"
                      aria-label="临挂每家分值"
                      value={fromCents(ah.stakePerOpponentCents)}
                      onChange={(e) =>
                        setDraft((prev) => ({
                          ...prev,
                          adhocHooks: prev.adhocHooks.map((x) =>
                            x.id === ah.id
                              ? {
                                  ...x,
                                  stakePerOpponentCents: Math.max(0, toCents(Number(e.target.value))),
                                }
                              : x
                          ),
                        }))
                      }
                      className="w-16 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                    />
                    <span className="inline-flex items-center gap-0.5 text-[11px] text-zinc-400" title="伤害比（挑战者 : 对手）">
                      伤
                      <input
                        type="number"
                        min={0.1}
                        max={10}
                        step={0.1}
                        aria-label="临挂伤害比A"
                        value={ah.scoreRatioA ?? 1}
                        onChange={(e) =>
                          setDraft((prev) => ({
                            ...prev,
                            adhocHooks: prev.adhocHooks.map((x) =>
                              x.id === ah.id
                                ? { ...x, scoreRatioA: normalizeHookRatio(Number(e.target.value)) }
                                : x
                            ),
                          }))
                        }
                        className="w-11 px-1 py-0.5 rounded input-luxe text-center text-[#f2dfb0] tabular-nums"
                      />
                      :
                      <input
                        type="number"
                        min={0.1}
                        max={10}
                        step={0.1}
                        aria-label="临挂伤害比B"
                        value={ah.scoreRatioB ?? 1}
                        onChange={(e) =>
                          setDraft((prev) => ({
                            ...prev,
                            adhocHooks: prev.adhocHooks.map((x) =>
                              x.id === ah.id
                                ? { ...x, scoreRatioB: normalizeHookRatio(Number(e.target.value)) }
                                : x
                            ),
                          }))
                        }
                        className="w-11 px-1 py-0.5 rounded input-luxe text-center text-[#f2dfb0] tabular-nums"
                      />
                    </span>
                    <span className="inline-flex items-center gap-0.5 text-[11px] text-zinc-400" title="积分系数比（挑战者 : 对手）">
                      系
                      <input
                        type="number"
                        min={0.1}
                        max={10}
                        step={0.1}
                        aria-label="临挂系数比A"
                        value={ah.payoutRatioA ?? 1}
                        onChange={(e) =>
                          setDraft((prev) => ({
                            ...prev,
                            adhocHooks: prev.adhocHooks.map((x) =>
                              x.id === ah.id
                                ? { ...x, payoutRatioA: normalizeHookRatio(Number(e.target.value)) }
                                : x
                            ),
                          }))
                        }
                        className="w-11 px-1 py-0.5 rounded input-luxe text-center text-emerald-300 tabular-nums"
                      />
                      :
                      <input
                        type="number"
                        min={0.1}
                        max={10}
                        step={0.1}
                        aria-label="临挂系数比B"
                        value={ah.payoutRatioB ?? 1}
                        onChange={(e) =>
                          setDraft((prev) => ({
                            ...prev,
                            adhocHooks: prev.adhocHooks.map((x) =>
                              x.id === ah.id
                                ? { ...x, payoutRatioB: normalizeHookRatio(Number(e.target.value)) }
                                : x
                            ),
                          }))
                        }
                        className="w-11 px-1 py-0.5 rounded input-luxe text-center text-emerald-300 tabular-nums"
                      />
                    </span>
                    <select
                      aria-label="临挂判胜方式"
                      value={ah.resolution}
                      onChange={(e) =>
                        setDraft((prev) => ({
                          ...prev,
                          adhocHooks: prev.adhocHooks.map((x) =>
                            x.id === ah.id
                              ? { ...x, resolution: e.target.value as AdHocHook['resolution'] }
                              : x
                          ),
                        }))
                      }
                      className="px-2 py-1 rounded input-luxe"
                    >
                      <option value="metric">按指标</option>
                      <option value="manual_challenger_win">挑战者胜</option>
                      <option value="manual_challenger_lose">挑战者败</option>
                      <option value="draw">平局</option>
                    </select>
                    {ah.resolution === 'metric' && (
                      <label
                        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-sky-500/12 border border-sky-400/25 text-[10px] text-sky-200 cursor-pointer"
                        title="勾选后按原始伤害直比，不乘个人系数"
                      >
                        <input
                          type="checkbox"
                          checked={Boolean(ah.ignoreHandicap)}
                          onChange={(e) =>
                            setDraft((prev) => ({
                              ...prev,
                              adhocHooks: prev.adhocHooks.map((x) =>
                                x.id === ah.id
                                  ? { ...x, ignoreHandicap: e.target.checked }
                                  : x
                              ),
                            }))
                          }
                        />
                        原始伤害
                      </label>
                    )}
                    <button
                      type="button"
                      aria-label="删除临挂"
                      onClick={() =>
                        setDraft((prev) => ({
                          ...prev,
                          adhocHooks: prev.adhocHooks.filter((x) => x.id !== ah.id),
                        }))
                      }
                      className="p-1 text-rose-400 hover:text-rose-300 cursor-pointer"
                    >
                      <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                    </button>
                    {(() => {
                      const srA = normalizeHookRatio(ah.scoreRatioA);
                      const srB = normalizeHookRatio(ah.scoreRatioB);
                      const prA = normalizeHookRatio(ah.payoutRatioA);
                      const prB = normalizeHookRatio(ah.payoutRatioB);
                      if (!ah.ignoreHandicap && srA === 1 && srB === 1 && prA === 1 && prB === 1) return null;
                      const cName = nameOf(ah.challengerId);
                      const cWin = formatRanch(Math.round(ah.stakePerOpponentCents * prB), room.unitPreset, { withEmoji: false });
                      const cLose = formatRanch(Math.round(ah.stakePerOpponentCents * prA), room.unitPreset, { withEmoji: false });
                      return (
                        <div className="w-full text-[11px] text-zinc-400 pl-1">
                          口径：{ah.ignoreHandicap ? '原始伤害直比(不含个人系数) · ' : ''}{cName}(伤×{srA}) vs 对手(伤×{srB}) · 每家 {cName}胜得 {cWin} / 败让 {cLose}
                        </div>
                      );
                    })()}
                  </div>
                ))}
              </div>
            </fieldset>
          )}

          {/* Side Panel: NiuNiu */}
          {openSidePanel === 'niuniu' && (
            <fieldset
              disabled={isReadOnlyView}
              className="p-3 rounded-xl surface-recessed space-y-2.5 text-xs border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
            >
              <div className="flex flex-wrap items-center gap-2.5">
                <label className="inline-flex items-center gap-1.5 font-semibold text-[#e8cb8a] cursor-pointer">
                  <input
                    type="checkbox"
                    checked={rules.niuniu.enabled}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        niuniu: { ...r.niuniu, enabled: e.target.checked },
                      }))
                    }
                  />
                  启用伤害凑十
                </label>
                <label className="inline-flex items-center gap-1">
                  <span className="text-zinc-400">基准分:</span>
                  <input
                    type="number"
                    min={0}
                    step="any"
                    value={fromCents(rules.niuniu.baseStakeCents)}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        niuniu: {
                          ...r.niuniu,
                          baseStakeCents: Math.max(0, toCents(Number(e.target.value))),
                        },
                      }))
                    }
                    className="w-16 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                  />
                </label>
                <select
                  aria-label="伤害凑十取位方式"
                  value={rules.niuniu.digitMode}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      niuniu: {
                        ...r.niuniu,
                        digitMode: e.target.value as RuleSnapshot['niuniu']['digitMode'],
                      },
                    }))
                  }
                  className="px-2 py-1 rounded input-luxe"
                >
                  <option value="best_5">选最优5位</option>
                  <option value="last_5">取末5位</option>
                  <option value="first_5">取前5位</option>
                </select>
                <select
                  aria-label="伤害凑十0口径"
                  value={rules.niuniu.zeroMode}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      niuniu: {
                        ...r.niuniu,
                        zeroMode: e.target.value as RuleSnapshot['niuniu']['zeroMode'],
                      },
                    }))
                  }
                  className="px-2 py-1 rounded input-luxe"
                >
                  <option value="poker_ten">0=10 (进位)</option>
                  <option value="pure_zero">0=0 (可五小数)</option>
                </select>
                <select
                  aria-label="伤害凑十对比方式"
                  value={rules.niuniu.topology}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      niuniu: {
                        ...r.niuniu,
                        topology: e.target.value as RuleSnapshot['niuniu']['topology'],
                      },
                    }))
                  }
                  className="px-2 py-1 rounded input-luxe"
                >
                  <option value="round_robin">两两对比</option>
                  <option value="banker">擂主挑战制</option>
                  <option value="winner_takes_all">榜首独揽</option>
                </select>
                {rules.niuniu.topology === 'banker' && (
                  <select
                    aria-label="伤害凑十擂主"
                    value={rules.niuniu.bankerPlayerId || draft.playerStats[0]?.playerId || ''}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        niuniu: { ...r.niuniu, bankerPlayerId: e.target.value },
                      }))
                    }
                    className="px-2 py-1 rounded input-luxe text-[#f2dfb0]"
                  >
                    {draft.playerStats.map((s) => (
                      <option key={s.playerId} value={s.playerId}>
                        擂主: {nameOf(s.playerId)}
                      </option>
                    ))}
                  </select>
                )}
              </div>
              {preview.niuniuResults.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {preview.niuniuResults.map((nr) => (
                    <span
                      key={nr.playerId}
                      className="px-2.5 py-1 rounded-lg surface-card text-zinc-200"
                    >
                      {nameOf(nr.playerId)} [{nr.chosenDigits}]{' '}
                      <strong className="text-[#e8cb8a]">
                        {nr.rankLabel} {nr.multiplier}×
                      </strong>
                    </span>
                  ))}
                </div>
              )}
            </fieldset>
          )}

          {/* Side Panel: Jinhua */}
          {openSidePanel === 'jinhua' && (
            <fieldset
              disabled={isReadOnlyView}
              className="p-3 rounded-xl surface-recessed space-y-2.5 text-xs border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
            >
              <div className="flex flex-wrap items-center gap-2.5">
                <label className="inline-flex items-center gap-1.5 font-semibold text-[#e8cb8a] cursor-pointer">
                  <input
                    type="checkbox"
                    checked={rules.jinhua.enabled}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        jinhua: { ...r.jinhua, enabled: e.target.checked },
                      }))
                    }
                  />
                  启用末三位比拼（末3位）
                </label>
                <label className="inline-flex items-center gap-1">
                  <span className="text-zinc-400">基准分:</span>
                  <input
                    type="number"
                    min={0}
                    step="any"
                    value={fromCents(rules.jinhua.baseStakeCents)}
                    onChange={(e) =>
                      updateRules((r) => ({
                        ...r,
                        jinhua: {
                          ...r.jinhua,
                          baseStakeCents: Math.max(0, toCents(Number(e.target.value))),
                        },
                      }))
                    }
                    className="w-16 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                  />
                </label>
                <select
                  aria-label="末三位比拼方式"
                  value={rules.jinhua.topology}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      jinhua: {
                        ...r.jinhua,
                        topology: e.target.value as RuleSnapshot['jinhua']['topology'],
                      },
                    }))
                  }
                  className="px-2 py-1 rounded input-luxe"
                >
                  <option value="round_robin">两两对比</option>
                  <option value="winner_takes_all">榜首独揽</option>
                  <option value="loser_pays_all">末位让分</option>
                </select>
              </div>
              {preview.jinhuaResults.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {preview.jinhuaResults.map((jr) => (
                    <span
                      key={jr.playerId}
                      className="px-2.5 py-1 rounded-lg surface-card text-zinc-200"
                    >
                      {nameOf(jr.playerId)} [{jr.last3Digits}]{' '}
                      <strong className="text-[#e8cb8a]">
                        {jr.rankLabel} {jr.multiplier}×
                      </strong>
                    </span>
                  ))}
                </div>
              )}
            </fieldset>
          )}

          {/* Side Panel: Damage Diff */}
          {openSidePanel === 'damageDiff' && (
            <fieldset
              disabled={isReadOnlyView}
              className="p-3 rounded-xl surface-recessed flex flex-wrap items-center gap-2.5 text-xs border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
            >
              <label className="inline-flex items-center gap-1.5 font-semibold text-[#e8cb8a] cursor-pointer">
                <input
                  type="checkbox"
                  checked={rules.damageDiff.enabled}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      damageDiff: { ...r.damageDiff, enabled: e.target.checked },
                    }))
                  }
                />
                启用伤害差额
              </label>
              <label className="inline-flex items-center gap-1">
                <span className="text-zinc-400">每差</span>
                <input
                  type="number"
                  min={100}
                  step={500}
                  value={rules.damageDiff.stepDamage}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      damageDiff: {
                        ...r.damageDiff,
                        stepDamage: Math.max(1, Number(e.target.value) || 1000),
                      },
                    }))
                  }
                  className="w-20 px-2 py-1 rounded input-luxe tabular-nums"
                />
                <span className="text-zinc-400">=</span>
                <input
                  type="number"
                  min={0}
                  step="any"
                  value={fromCents(rules.damageDiff.ratePerStepCents)}
                  onChange={(e) =>
                    updateRules((r) => ({
                      ...r,
                      damageDiff: {
                        ...r.damageDiff,
                        ratePerStepCents: Math.max(0, toCents(Number(e.target.value))),
                      },
                    }))
                  }
                  className="w-16 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                />
              </label>
              <select
                aria-label="差额结算模式"
                value={rules.damageDiff.mode}
                onChange={(e) =>
                  updateRules((r) => ({
                    ...r,
                    damageDiff: {
                      ...r.damageDiff,
                      mode: e.target.value as RuleSnapshot['damageDiff']['mode'],
                    },
                  }))
                }
                className="px-2 py-1 rounded input-luxe"
              >
                <option value="last_vs_first">末位让首位</option>
                <option value="pairwise">全员两两结</option>
              </select>
            </fieldset>
          )}

          {/* Side Panel: Fines / Bounties */}
          {openSidePanel === 'fines' && (
            <fieldset
              disabled={isReadOnlyView}
              className="p-3 rounded-xl surface-recessed space-y-2.5 text-xs border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
            >
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-rose-300 font-medium inline-flex items-center gap-1">
                  <ShieldAlert className="w-3.5 h-3.5" aria-hidden="true" />
                  禁炸三禁：
                </span>
                {BANNED_HEXTECH_AUGMENTS.map((aug) => (
                  <button
                    key={aug.id}
                    type="button"
                    disabled={!hasEnoughPlayers}
                    title={!hasEnoughPlayers ? '至少需要 2 名参战玩家' : `${aug.apiName} (${aug.tier})`}
                    onClick={() => addQuickBannedAugmentFine(aug.id)}
                    className="px-2 py-1 rounded-lg bg-rose-500/15 hover:bg-rose-500/25 border border-rose-500/35 text-rose-200 disabled:opacity-40 cursor-pointer"
                  >
                    {aug.cnName}
                  </button>
                ))}
              </div>

              {room.customPenaltyPresets && room.customPenaltyPresets.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5 pt-2 border-t border-white/[0.07]">
                  <span className="text-[#e8cb8a] font-medium">车队预设：</span>
                  {room.customPenaltyPresets.map((preset) => (
                    <button
                      key={preset.id}
                      type="button"
                      disabled={!hasEnoughPlayers}
                      onClick={() => addCustomPenaltyPreset(preset)}
                      className="px-2 py-1 rounded-lg btn-ghost text-[#f2dfb0] border-[#d8b56c]/30 disabled:opacity-40 cursor-pointer"
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              )}

              <div className="flex flex-wrap gap-1.5 pt-2 border-t border-white/[0.07]">
                <button
                  type="button"
                  disabled={!hasEnoughPlayers}
                  onClick={() => addQuickFineOrBonus('steal_penta', '抢五杀扣分', 'direct')}
                  className="px-2 py-1 rounded-lg btn-ghost text-zinc-200 disabled:opacity-40 cursor-pointer"
                >
                  + 抢五杀扣分
                </button>
                <button
                  type="button"
                  disabled={!hasEnoughPlayers}
                  onClick={() => addQuickFineOrBonus('hit_nexus', '点水晶扣分', 'one_pays_others')}
                  className="px-2 py-1 rounded-lg btn-ghost text-zinc-200 disabled:opacity-40 cursor-pointer"
                >
                  + 点水晶扣分
                </button>
                <button
                  type="button"
                  disabled={!hasEnoughPlayers}
                  onClick={() => addQuickFineOrBonus('first_blood', '高光加分', 'others_pay_one')}
                  className="px-2 py-1 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-200 disabled:opacity-40 cursor-pointer"
                >
                  + 高光加分 (队友给1人)
                </button>
                <button
                  type="button"
                  disabled={!hasEnoughPlayers}
                  onClick={() => addQuickFineOrBonus('manual', '手动补记', 'direct')}
                  className="px-2 py-1 rounded-lg bg-[#d8b56c]/15 border border-[#d8b56c]/35 text-[#f2dfb0] disabled:opacity-40 cursor-pointer"
                >
                  + 手动记一笔
                </button>
              </div>

              {draft.bonusFines.map((bf) => (
                <div
                  key={bf.id}
                  className="flex flex-wrap items-center gap-1.5 p-2 rounded-lg surface-card"
                >
                  <input
                    type="text"
                    value={bf.label}
                    aria-label="加扣分名称"
                    onChange={(e) =>
                      setDraft((prev) => ({
                        ...prev,
                        bonusFines: prev.bonusFines.map((x) =>
                          x.id === bf.id ? { ...x, label: e.target.value } : x
                        ),
                      }))
                    }
                    className="w-36 px-2 py-1 rounded input-luxe"
                  />
                  <select
                    aria-label="加扣分方向"
                    value={bf.pattern}
                    onChange={(e) => {
                      const pat = e.target.value as BonusFineItem['pattern'];
                      setDraft((prev) => ({
                        ...prev,
                        bonusFines: prev.bonusFines.map((x) =>
                          x.id === bf.id
                            ? {
                                ...x,
                                pattern: pat,
                                targetIds:
                                  pat === 'direct'
                                    ? [
                                        draft.playerStats.find((s) => s.playerId !== x.actorId)
                                          ?.playerId || '',
                                      ].filter(Boolean)
                                    : [],
                              }
                            : x
                        ),
                      }));
                    }}
                    className="px-2 py-1 rounded input-luxe"
                  >
                    <option value="one_pays_others">1人让其余人</option>
                    <option value="others_pay_one">其余人给1人加分</option>
                    <option value="direct">A → B</option>
                  </select>
                  <select
                    aria-label="发起玩家"
                    value={bf.actorId}
                    onChange={(e) => {
                      const nextActor = e.target.value;
                      setDraft((prev) => {
                        const prevActor = bf.actorId;
                        const nextFines = prev.bonusFines.map((x) => {
                          if (x.id !== bf.id) return x;
                          let nextTargets = x.targetIds;
                          if (x.pattern === 'direct' && x.targetIds[0] === nextActor) {
                            const fallback = room.players.find((p) => p.id !== nextActor)?.id;
                            nextTargets = fallback ? [fallback] : [];
                          }
                          return { ...x, actorId: nextActor, targetIds: nextTargets };
                        });
                        if (!bf.forceBottom) {
                          return { ...prev, bonusFines: nextFines };
                        }
                        const stillForcedOnPrev = nextFines.some(
                          (x) => x.forceBottom && x.actorId === prevActor
                        );
                        return {
                          ...prev,
                          bonusFines: nextFines,
                          playerStats: prev.playerStats.map((s) => {
                            if (s.playerId === nextActor) return { ...s, forcedBottom: true };
                            if (s.playerId === prevActor && !stillForcedOnPrev) {
                              return { ...s, forcedBottom: false };
                            }
                            return s;
                          }),
                        };
                      });
                    }}
                    className="px-2 py-1 rounded input-luxe"
                  >
                    {room.players.map((p) => (
                      <option key={p.id} value={p.id}>
                        {bf.pattern === 'others_pay_one' ? '得:' : '出:'} {p.name}
                      </option>
                    ))}
                  </select>
                  {bf.pattern === 'direct' && (
                    <select
                      aria-label="得分玩家"
                      value={bf.targetIds[0] || ''}
                      onChange={(e) =>
                        setDraft((prev) => ({
                          ...prev,
                          bonusFines: prev.bonusFines.map((x) =>
                            x.id === bf.id ? { ...x, targetIds: [e.target.value] } : x
                          ),
                        }))
                      }
                      className="px-2 py-1 rounded input-luxe"
                    >
                      {room.players
                        .filter((p) => p.id !== bf.actorId)
                        .map((p) => (
                          <option key={p.id} value={p.id}>
                            → {p.name}
                          </option>
                        ))}
                    </select>
                  )}
                  <input
                    type="number"
                    min={0}
                    step="any"
                    aria-label="每人分值"
                    value={fromCents(bf.amountPerPersonCents)}
                    onChange={(e) =>
                      setDraft((prev) => ({
                        ...prev,
                        bonusFines: prev.bonusFines.map((x) =>
                          x.id === bf.id
                            ? {
                                ...x,
                                amountPerPersonCents: Math.max(0, toCents(Number(e.target.value))),
                              }
                            : x
                        ),
                      }))
                    }
                    className="w-16 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                  />
                  <span className="text-zinc-500">/人</span>
                  <button
                    type="button"
                    aria-label="删除加扣分"
                    onClick={() =>
                      setDraft((prev) => {
                        const nextFines = prev.bonusFines.filter((x) => x.id !== bf.id);
                        if (!bf.forceBottom) return { ...prev, bonusFines: nextFines };
                        const stillForced = nextFines.some(
                          (x) => x.forceBottom && x.actorId === bf.actorId
                        );
                        return {
                          ...prev,
                          bonusFines: nextFines,
                          playerStats: stillForced
                            ? prev.playerStats
                            : prev.playerStats.map((s) =>
                                s.playerId === bf.actorId ? { ...s, forcedBottom: false } : s
                              ),
                        };
                      })
                    }
                    className="p-1 text-rose-400 hover:text-rose-300 cursor-pointer"
                  >
                    <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                  </button>
                </div>
              ))}
            </fieldset>
          )}

          {/* Side Panel: Side Bets */}
          {openSidePanel === 'sideBets' && (
            <fieldset
              disabled={isReadOnlyView}
              className="p-3 rounded-xl surface-recessed space-y-2 text-xs border-white/[0.08] m-0 min-w-0 disabled:opacity-65"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="text-zinc-400">观战与场上玩家自定义互动加分</span>
                <button
                  type="button"
                  disabled={!hasEnoughRoomPlayers}
                  title={!hasEnoughRoomPlayers ? '至少需要 2 名成员' : undefined}
                  onClick={addSideBet}
                  className="px-2.5 py-1 rounded-lg bg-[#d8b56c]/15 border border-[#d8b56c]/35 text-[#f2dfb0] disabled:opacity-40 inline-flex items-center gap-1 cursor-pointer"
                >
                  <Plus className="w-3 h-3" aria-hidden="true" /> 添加互动加分
                </button>
              </div>
              {draft.sideBets.map((bet) => (
                <div
                  key={bet.id}
                  className="flex flex-wrap items-center gap-1.5 p-2 rounded-lg surface-card"
                >
                  <input
                    type="text"
                    value={bet.label}
                    aria-label="互动备注"
                    onChange={(e) =>
                      setDraft((prev) => ({
                        ...prev,
                        sideBets: prev.sideBets.map((x) =>
                          x.id === bet.id ? { ...x, label: e.target.value } : x
                        ),
                      }))
                    }
                    className="w-28 px-2 py-1 rounded input-luxe"
                  />
                  <select
                    aria-label="让分玩家"
                    value={bet.fromPlayerId}
                    onChange={(e) => {
                      const nextFrom = e.target.value;
                      setDraft((prev) => ({
                        ...prev,
                        sideBets: prev.sideBets.map((x) =>
                          x.id === bet.id
                            ? nextFrom === x.toPlayerId
                              ? { ...x, fromPlayerId: nextFrom, toPlayerId: x.fromPlayerId }
                              : { ...x, fromPlayerId: nextFrom }
                            : x
                        ),
                      }));
                    }}
                    className="px-2 py-1 rounded input-luxe text-rose-300"
                  >
                    {room.players.map((p) => (
                      <option key={p.id} value={p.id}>
                        出: {p.name}
                      </option>
                    ))}
                  </select>
                  <span className="text-zinc-500">→</span>
                  <select
                    aria-label="得分玩家"
                    value={bet.toPlayerId}
                    onChange={(e) => {
                      const nextTo = e.target.value;
                      setDraft((prev) => ({
                        ...prev,
                        sideBets: prev.sideBets.map((x) =>
                          x.id === bet.id
                            ? nextTo === x.fromPlayerId
                              ? { ...x, fromPlayerId: x.toPlayerId, toPlayerId: nextTo }
                              : { ...x, toPlayerId: nextTo }
                            : x
                        ),
                      }));
                    }}
                    className="px-2 py-1 rounded input-luxe text-emerald-300"
                  >
                    {room.players.map((p) => (
                      <option key={p.id} value={p.id}>
                        得: {p.name}
                      </option>
                    ))}
                  </select>
                  <input
                    type="number"
                    min={0}
                    step="any"
                    aria-label="互动分值"
                    value={fromCents(bet.amountCents)}
                    onChange={(e) =>
                      setDraft((prev) => ({
                        ...prev,
                        sideBets: prev.sideBets.map((x) =>
                          x.id === bet.id
                            ? { ...x, amountCents: Math.max(0, toCents(Number(e.target.value))) }
                            : x
                        ),
                      }))
                    }
                    className="w-16 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                  />
                  <button
                    type="button"
                    aria-label="删除互动项"
                    onClick={() =>
                      setDraft((prev) => ({
                        ...prev,
                        sideBets: prev.sideBets.filter((x) => x.id !== bet.id),
                      }))
                    }
                    className="p-1 text-rose-400 hover:text-rose-300 cursor-pointer"
                  >
                    <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                  </button>
                </div>
              ))}
            </fieldset>
          )}
        </div>
      </section>

      {/* CARD 3: CLEAN SAVE BAR + ON-DEMAND ITEMIZED BREAKDOWN */}
      <section className="rounded-2xl surface-hero p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-3 text-xs">
            {preview.zeroSumCheckCents === 0 ? (
              <span
                className="inline-flex items-center gap-1 text-emerald-300"
                title="本局所有人的得分加起来正好是 0"
              >
                <Check className="w-3.5 h-3.5" aria-hidden="true" />
                分数已对平
              </span>
            ) : (
              <span className="inline-flex items-center gap-1 text-rose-300">
                <AlertTriangle className="w-3.5 h-3.5" aria-hidden="true" />
                分数没对平（差{' '}
                <strong className="tabular-nums">{preview.zeroSumCheckCents}</strong>
                ），请检查
              </span>
            )}
            {hasSidePotActivity && (
              <button
                type="button"
                onClick={() => setShowDetailedBreakdown((v) => !v)}
                className="text-[#e8cb8a] hover:underline cursor-pointer"
              >
                {showDetailedBreakdown ? '收起分项明细' : '查看分项明细'}
              </button>
            )}
          </div>

          {zeroSaveArmed && isLikelyEmptyRound && (
            <div
              role="alert"
              className="w-full px-3 py-2 rounded-xl bg-amber-500/12 border border-amber-400/40 text-amber-200 text-xs flex flex-wrap items-center justify-between gap-2"
            >
              <span>
                当前全员伤害/数据均为 0：请先在上方填写伤害，或点上方「桌面助手」（或在「更多」里截图识别）填入战绩；若确实要记录 0 分空局，请再点一次右侧确认。
              </span>
              <button
                type="button"
                onClick={() => setZeroSaveArmed(false)}
                className="px-2 py-0.5 rounded btn-ghost text-zinc-200 text-[11px] cursor-pointer"
              >
                取消
              </button>
            </div>
          )}

          <button
            type="button"
            disabled={isReadOnlyView || (!editingRound && !hasEnoughPlayers)}
            onClick={handleSave}
            title={
              needsPinUnlock
                ? '请先在顶部验证编辑口令 PIN 后保存'
                : isReadOnlyView
                ? '只读模式已锁定保存'
                : !editingRound && !hasEnoughPlayers
                ? '至少需要 2 名参战玩家入座后方可保存'
                : undefined
            }
            className="w-full sm:w-auto px-6 py-2.5 rounded-xl btn-gold disabled:opacity-40 font-semibold text-sm flex items-center justify-center gap-2 cursor-pointer"
          >
            <Save className="w-4 h-4" aria-hidden="true" />
            {needsPinUnlock
              ? '请先验证口令 PIN 后保存'
              : isReadOnlyView
              ? '只读模式（已锁定保存）'
              : !editingRound && !hasEnoughPlayers
              ? '等待至少 2 人入座后保存'
              : editingRound
              ? '保存修改并重算总分'
              : zeroSaveArmed && isLikelyEmptyRound
              ? `仍要保存 0 分第 ${effectiveDraft.roundNumber} 局`
              : `确认保存第 ${effectiveDraft.roundNumber} 局`}
          </button>
        </div>

        {/* Lucky random split preview (shown only when lucky mode active) */}
        {preview.luckySplits.length > 0 && (
          <div className="p-2.5 rounded-xl bg-rose-500/10 border border-rose-500/25 text-xs space-y-1">
            <div className="font-semibold text-rose-200">随机分池结果</div>
            {preview.luckySplits.map((ls, idx) => {
              const best = Math.max(...ls.shares.map((s) => s.amountCents));
              return (
                <div key={idx} className="flex flex-wrap items-center gap-1.5">
                  {ls.shares.map((sh) => (
                    <span
                      key={sh.receiverId}
                      className={`px-2 py-0.5 rounded border ${
                        sh.amountCents === best
                          ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f2dfb0] font-semibold'
                          : 'surface-recessed text-zinc-200'
                      }`}
                    >
                      {nameOf(sh.receiverId)}{' '}
                      {formatAmount(sh.amountCents, room.unitPreset, displayMode, {
                        showSign: false,
                        withEmoji: false,
                      })}
                      {sh.amountCents === best ? ' (最高分)' : ''}
                    </span>
                  ))}
                </div>
              );
            })}
          </div>
        )}

        {/* Optional full 6-column breakdown (only when user expands it) */}
        {showDetailedBreakdown && (
          <div className="overflow-x-auto pt-2 border-t border-white/[0.08]">
            <table className="w-full text-left border-collapse text-xs">
              <thead>
                <tr className="border-b border-white/[0.08] text-zinc-400">
                  <th className="py-1.5 pr-2">玩家</th>
                  <th className="py-1.5 px-2 text-right">主局</th>
                  <th className="py-1.5 px-2 text-right">把挂/单挑</th>
                  <th className="py-1.5 px-2 text-right">凑十/末三位/差额</th>
                  <th className="py-1.5 px-2 text-right">加扣分/互动</th>
                  <th className="py-1.5 pl-2 text-right font-semibold text-[#f2dfb0]">合计</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-white/[0.06]">
                {preview.playerBreakdowns.map((b) => (
                  <tr key={b.playerId}>
                    <td className="py-1.5 pr-2 font-medium text-zinc-100">
                      {nameOf(b.playerId)}
                    </td>
                    <td className="py-1.5 px-2 text-right">
                      <AmountBadge cents={b.mainCents} preset={room.unitPreset} displayMode={displayMode} />
                    </td>
                    <td className="py-1.5 px-2 text-right">
                      <AmountBadge
                        cents={b.persistentHookCents + b.adhocHookCents}
                        preset={room.unitPreset}
                        displayMode={displayMode}
                      />
                    </td>
                    <td className="py-1.5 px-2 text-right">
                      <AmountBadge
                        cents={b.niuniuCents + b.jinhuaCents + b.damageDiffCents}
                        preset={room.unitPreset}
                        displayMode={displayMode}
                      />
                    </td>
                    <td className="py-1.5 px-2 text-right">
                      <AmountBadge
                        cents={b.pentakillCents + b.bonusFineCents + b.sideBetCents}
                        preset={room.unitPreset}
                        displayMode={displayMode}
                      />
                    </td>
                    <td className="py-1.5 pl-2 text-right">
                      <AmountBadge cents={b.totalCents} preset={room.unitPreset} displayMode={displayMode} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <AutoEntryModal
        open={autoEntryOpen}
        initialTab={autoEntryTab}
        initialIngest={autoEntryIngest}
        onClose={() => setAutoEntryOpen(false)}
        roomPlayers={room.players}
        liveRoomCode={liveRoomCode}
        syncServerBaseUrl={syncServerBaseUrl}
        publicOrigin={publicOrigin}
        livePin={livePin}
        pendingIngests={pendingIngests}
        downloadArtifacts={downloadArtifacts}
        autoOpenOnIngest={autoOpenOnIngest}
        onToggleAutoOpenOnIngest={handleToggleAutoOpenOnIngest}
        onDismissIngest={onDismissIngest}
        onConfirmImport={handleConfirmAutoImport}
      />
    </div>
  );
};
