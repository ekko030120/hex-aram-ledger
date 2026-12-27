import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  Check,
  Copy,
  ExternalLink,
  Loader2,
  Lock,
  Monitor,
  QrCode,
  UserPlus,
  Zap,
} from 'lucide-react';
import {
  DISCLAIMER_STORAGE_KEY,
  DISCLAIMER_VERSION,
  DisclaimerModal,
} from './components/DisclaimerModal';
import { AppTabKey, HeaderBar } from './components/HeaderBar';
import { HistoryTab } from './components/HistoryTab';
import { LedgerSettlementTab } from './components/LedgerSettlementTab';
import { LiveSyncModal } from './components/LiveSyncModal';
import { CreateCloudTableRequest, LobbyTab } from './components/LobbyTab';
import {
  AutoScoreNotice,
  NightBoardGames,
  NightBoardSummary,
} from './components/NightBoardView';
import { RecordRoundTab } from './components/RecordRoundTab';
import { TableSealStrip } from './components/TableSealStrip';
import {
  ReleaseNotesModal,
  UpdateNoticeBanner,
} from './components/UpdateNoticeBanner';
import { AVATAR_COLORS, createFreshRoom } from './engine/demoData';
import { createRoomFromHouseRuleProfile } from './engine/houseRules';
import { RuleDocItem } from './engine/rulesData';
import { METRIC_META_MAP } from './engine/scoring';
import { computeRoomLedger } from './engine/settlement';
import { Room, RuleSnapshot, SettlementPayment, VoidScope } from './engine/types';
import { useLedgerStore } from './store/useLedgerStore';
import { isNightGame, isScoredByDesktop } from './sync/nightBoard';
import {
  loadDismissedDesktopVersion,
  loadDismissedNoticeIds,
  saveDismissedDesktopVersion,
  saveDismissedNoticeId,
} from './sync/releaseUtils';
import {
  buildHexAramConnectUri,
  buildInviteMessage,
  buildShareOriginCandidates,
  buildShareRoomUrl,
  normalizeBaseUrl,
  resolveLcuServerUrl,
} from './sync/syncClient';
import { SyncRole, TableStatus } from './sync/types';
import { useLiveRoomSync } from './sync/useLiveRoomSync';
import { copyTextToClipboard } from './utils/clipboard';

const RoomSettingsTab = lazy(() =>
  import('./components/RoomSettingsTab').then((m) => ({
    default: m.RoomSettingsTab,
  }))
);
const RulesEncyclopediaTab = lazy(() =>
  import('./components/RulesEncyclopediaTab').then((m) => ({
    default: m.RulesEncyclopediaTab,
  }))
);

type LedgerSubTab = 'summary' | 'history';
type SettingsSubTab = 'room' | 'rules';

export function App() {
  const cloudSyncedRoomIdRef = useRef<string | null>(null);
  const store = useLedgerStore({ cloudSyncedRoomIdRef });
  const { state, activeRoom } = store;

  const [activeTab, setActiveTab] = useState<AppTabKey>('lobby');
  const [ledgerSubTab, setLedgerSubTab] = useState<LedgerSubTab>('summary');
  const [settingsSubTab, setSettingsSubTab] = useState<SettingsSubTab>('room');

  const [editingRoundId, setEditingRoundId] = useState<string | null>(null);
  const editingRound = useMemo(
    () =>
      editingRoundId
        ? activeRoom.rounds.find((r) => r.id === editingRoundId) ?? null
        : null,
    [activeRoom.rounds, editingRoundId]
  );
  const [ruleApplySeq, setRuleApplySeq] = useState<number>(0);
  const [pendingVariantTag, setPendingVariantTag] = useState<string | undefined>(
    undefined
  );
  const [globalToast, setGlobalToast] = useState<{
    text: string;
    tone: 'success' | 'error';
  } | null>(null);
  const [liveSyncOpen, setLiveSyncOpen] = useState(false);
  const [releaseNotesOpen, setReleaseNotesOpen] = useState(false);
  const [dismissedDesktopVersion, setDismissedDesktopVersion] = useState<string>(() =>
    loadDismissedDesktopVersion()
  );
  const [dismissedNoticeIds, setDismissedNoticeIds] = useState<string[]>(() =>
    loadDismissedNoticeIds()
  );

  // Inline PIN verification state for PIN-protected rooms
  const [inlinePinDraft, setInlinePinDraft] = useState('');
  const [inlinePinBusy, setInlinePinBusy] = useState(false);
  const [inlinePinError, setInlinePinError] = useState<string | null>(null);

  // Quick remote seat join popover state inside active cloud table
  const [seatPanelOpen, setSeatPanelOpen] = useState(false);
  const [seatNameDraft, setSeatNameDraft] = useState('');
  const [seatPinDraft, setSeatPinDraft] = useState('');
  const [seatReplaceId, setSeatReplaceId] = useState('');
  const [seatRole, setSeatRole] = useState<'player' | 'spectator'>('player');
  const [seatBusy, setSeatBusy] = useState(false);
  const [seatError, setSeatError] = useState<string | null>(null);
  const [inviteCopied, setInviteCopied] = useState(false);
  const [disclaimerModalOpen, setDisclaimerModalOpen] = useState<boolean>(() => {
    try {
      return (
        typeof window !== 'undefined' &&
        window.localStorage.getItem(DISCLAIMER_STORAGE_KEY) !== DISCLAIMER_VERSION
      );
    } catch {
      return false;
    }
  });
  const [disclaimerCanDismiss, setDisclaimerCanDismiss] = useState(false);

  const handleAcceptDisclaimer = useCallback(() => {
    try {
      if (typeof window !== 'undefined') {
        window.localStorage.setItem(DISCLAIMER_STORAGE_KEY, DISCLAIMER_VERSION);
      }
    } catch {
      // Ignore storage errors
    }
    setDisclaimerModalOpen(false);
  }, []);

  const showToast = useCallback((msg: string, tone?: 'success' | 'error') => {
    const resolvedTone: 'success' | 'error' =
      tone ??
      (/(失败|被拒|冲突|错误|无法|拒绝)/.test(msg) ? 'error' : 'success');
    setGlobalToast({ text: msg, tone: resolvedTone });
    setTimeout(
      () => setGlobalToast((cur) => (cur?.text === msg ? null : cur)),
      3500
    );
  }, []);

  const handleTabChange = useCallback((tab: AppTabKey) => {
    if (tab === 'history') {
      setActiveTab('ledger');
      setLedgerSubTab('history');
      return;
    }
    if (tab === 'rules') {
      setActiveTab('settings');
      setSettingsSubTab('rules');
      return;
    }
    if (tab === 'ledger' && activeTab !== 'ledger') {
      setLedgerSubTab('summary');
    }
    if (tab === 'settings' && activeTab !== 'settings') {
      setSettingsSubTab('room');
    }
    setActiveTab(tab);
  }, [activeTab]);

  // Friends who only watch (view-only link), open a finished table or join a table the desktop
  // assistant scores by itself want the scores, not the entry form: send them straight to 结算.
  const handleAutoJoinSuccess = useCallback(
    (info: {
      roomCode: string;
      status: TableStatus;
      role: SyncRole;
      autoScored: boolean;
    }) => {
      setEditingRoundId(null);
      if (info.status === 'settled' || info.role === 'viewer' || info.autoScored) {
        setActiveTab('ledger');
        setLedgerSubTab('summary');
      } else {
        setActiveTab('record');
      }
    },
    []
  );

  // 旧链接打不开，或正看着的房间没了：要一直写在页面上，不能只弹几秒提示
  const [lostRoom, setLostRoom] = useState<{ roomCode: string; gone: boolean } | null>(null);

  const handleCloseLiveSync = useCallback(() => setLiveSyncOpen(false), []);

  const handleGoToLobby = useCallback(() => {
    setEditingRoundId(null);
    setActiveTab('lobby');
  }, []);

  const handleOpenCreateTable = useCallback(() => {
    setEditingRoundId(null);
    setActiveTab('lobby');
    setTimeout(() => {
      document
        .getElementById('create-table')
        ?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }, 60);
  }, []);

  const liveSync = useLiveRoomSync({
    activeRoom,
    onApplyRemoteRoom: store.upsertSyncedRoom,
    onNotify: showToast,
    onAutoJoinSuccess: handleAutoJoinSuccess,
    onRoomUnavailable: setLostRoom,
  });
  const visibleLostRoom = liveSync.session ? null : lostRoom;

  useEffect(() => {
    cloudSyncedRoomIdRef.current = liveSync.session?.localRoomId ?? null;
  }, [liveSync.session?.localRoomId]);

  const buildRoomFromRequest = useCallback(
    (req: CreateCloudTableRequest): Room => {
      let newRoom: Room;
      let hasExplicitProfileRoster = false;
      const isFromProfile = req.templateKey.startsWith('profile:');
      if (isFromProfile) {
        const profileId = req.templateKey.slice(8);
        const profile =
          store.houseRuleProfiles.find((p) => p.id === profileId) ??
          store.houseRuleProfiles[0];
        hasExplicitProfileRoster = Boolean(
          profile?.rosterDefaults && profile.rosterDefaults.length >= 2
        );
        newRoom = profile
          ? createRoomFromHouseRuleProfile(req.name, profile)
          : createFreshRoom(req.name, 'friends_dec');
      } else {
        const unitId = req.templateKey.startsWith('unit:')
          ? req.templateKey.slice(5)
          : 'friends_dec';
        newRoom = createFreshRoom(req.name, unitId);
      }

      const hostName = liveSync.nickname.trim();
      const hasCustomHostNick =
        hostName.length > 0 &&
        hostName !== '桌长' &&
        hostName !== '队友' &&
        hostName !== '手机玩家';

      if (req.rosterMode === 'wait_remote') {
        newRoom = {
          ...newRoom,
          players: [
            {
              id: `${newRoom.id}_host`,
              name: hostName || '桌长',
              seat: 1,
              role: 'player',
              active: true,
              avatarColor: AVATAR_COLORS[0],
              handicapMultiplier: 1,
              handicapBonus: 0,
              ...(newRoom.defaultRules.main.mode === 'custom_10p'
                ? { team10p: 'blue' as const }
                : {}),
            },
          ],
        };
      } else if (hasCustomHostNick && newRoom.players.length > 0 && !hasExplicitProfileRoster) {
        newRoom = {
          ...newRoom,
          players: newRoom.players.map((p, idx) =>
            idx === 0 ? { ...p, name: hostName } : p
          ),
        };
      }

      return newRoom;
    },
    [liveSync.nickname, store.houseRuleProfiles]
  );

  const handleCreateCloudTable = useCallback(
    async (req: CreateCloudTableRequest) => {
      const newRoom = buildRoomFromRequest(req);
      const res = await liveSync.hostCurrentRoom({
        room: newRoom,
        pin: req.pin,
        customRoomCode: req.customRoomCode,
        visibility: req.visibility,
        maxSeats: req.maxSeats,
      });
      if (res.ok) {
        store.upsertSyncedRoom(newRoom, { select: true });
        setEditingRoundId(null);
        setActiveTab('record');
      }
      return res;
    },
    [buildRoomFromRequest, liveSync, store]
  );

  const handleCreateLocalTable = useCallback(
    (req: CreateCloudTableRequest) => {
      const newRoom = buildRoomFromRequest({ ...req, rosterMode: 'preset_roster' });
      store.upsertSyncedRoom(newRoom, { select: true });
      setEditingRoundId(null);
      setActiveTab('record');
      showToast(`已创建本地房间「${newRoom.name}」`);
    },
    [buildRoomFromRequest, showToast, store]
  );

  const handleJoinFromLobby = useCallback(
    async (opts: {
      roomCode: string;
      role: SyncRole;
      pin?: string;
      baseUrl?: string;
    }) => {
      setEditingRoundId(null);
      const res = await liveSync.joinRoom(opts);
      if (res.ok) {
        if (res.status === 'settled' || opts.role === 'viewer' || res.autoScored) {
          setActiveTab('ledger');
          setLedgerSubTab('summary');
        } else {
          setActiveTab('record');
        }
      }
      return res;
    },
    [liveSync]
  );

  const handleSaveRulesAsRoomDefault = useCallback(
    (rules: RuleSnapshot, variantTags: string[]) => {
      const nextDefault = JSON.parse(JSON.stringify(rules)) as Partial<RuleSnapshot>;
      delete nextDefault.unitPresetSnapshot;
      delete nextDefault.persistentHooksSnapshot;
      store.updateDefaultRules(() => nextDefault as Room['defaultRules']);
      store.updateActiveRoomDefaultVariantTags(variantTags);
      showToast('已保存为本桌默认规则');
    },
    [showToast, store]
  );

  // 桌面助手算好的今晚结果。默认以它为准；房主改成「网页手记」后，全桌跟着看手记。
  const nightBoard = liveSync.isActiveRoomSynced ? liveSync.nightBoard : null;
  const autoScored =
    liveSync.isActiveRoomSynced &&
    isScoredByDesktop(activeRoom, liveSync.nightBoard, liveSync.assistantSetup);
  // 用看分链接进来的朋友：不摆他改不了的东西
  const isWatching = liveSync.isActiveRoomSynced && liveSync.session?.role === 'viewer';
  const canPickSource =
    nightBoard !== null && (activeRoom.rounds.length > 0 || !autoScored);
  const [pickedSource, setPickedSource] = useState<{
    roomId: string;
    source: 'desktop' | 'web';
  } | null>(null);
  const shownSource =
    canPickSource && pickedSource?.roomId === activeRoom.id
      ? pickedSource.source
      : autoScored
      ? 'desktop'
      : 'web';
  const shownBoard = shownSource === 'desktop' ? nightBoard : null;
  const hasGames = shownBoard !== null || activeRoom.rounds.length > 0;
  // 桌面助手已经算进总分的局不用再填一遍
  const openIngests = useMemo(() => {
    if (!liveSync.isActiveRoomSynced) return [];
    return autoScored
      ? liveSync.pendingIngests.filter((i) => !isNightGame(nightBoard, i.gameId))
      : liveSync.pendingIngests;
  }, [autoScored, liveSync.isActiveRoomSynced, liveSync.pendingIngests, nightBoard]);

  const handleChangeScoreSource = useCallback(
    (source: 'desktop' | 'web') => {
      setPickedSource(null);
      store.setActiveRoomScoreSource(source);
      showToast(
        source === 'web'
          ? '已改用网页手记，桌面助手推来的局可以逐局填入'
          : '已改回桌面助手自动算分'
      );
    },
    [showToast, store]
  );

  const ledgerSummary = useMemo(
    () => computeRoomLedger(activeRoom),
    [activeRoom]
  );

  const zeroSumOk =
    ledgerSummary.gameNetZeroSumCents === 0 &&
    ledgerSummary.unsettledZeroSumCents === 0;

  const syncedRoom = useMemo(
    () =>
      liveSync.session
        ? state.rooms.find((r) => r.id === liveSync.session!.localRoomId) ?? activeRoom
        : activeRoom,
    [activeRoom, liveSync.session, state.rooms]
  );
  // 联机的那一桌不一定是正在看的这一桌
  const sessionAutoScored =
    liveSync.session !== null &&
    isScoredByDesktop(syncedRoom, liveSync.nightBoard, liveSync.assistantSetup);
  // 不用谁来帮忙填分时，邀请只发看分链接；想让人一起改，分享弹窗里另有协作链接
  const inviteViewOnly = sessionAutoScored || liveSync.session?.role === 'viewer';

  const primaryShareOrigin = useMemo(() => {
    const curOrigin =
      typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1:8787';
    const curPort =
      typeof window !== 'undefined' && window.location.port ? window.location.port : '';
    const candidates = buildShareOriginCandidates({
      currentOrigin: curOrigin,
      currentPort: curPort,
      networkInfo: liveSync.networkInfo,
    });
    return candidates[0]?.origin ?? curOrigin;
  }, [liveSync.networkInfo]);

  const activeShareUrl = useMemo(() => {
    if (!liveSync.session) return '';
    return buildShareRoomUrl({
      origin: primaryShareOrigin,
      roomCode: liveSync.session.roomCode,
      role: inviteViewOnly ? 'viewer' : 'editor',
      syncServer: normalizeBaseUrl(liveSync.session.serverBaseUrl) || undefined,
    });
  }, [inviteViewOnly, liveSync.session, primaryShareOrigin]);

  const handleCopyActiveInvite = useCallback(async () => {
    if (!liveSync.session || !activeShareUrl) return;
    const text = buildInviteMessage({
      roomName: syncedRoom.name,
      roomCode: liveSync.session.roomCode,
      shareUrl: activeShareUrl,
      hasPin: liveSync.session.hasPin,
      viewOnly: inviteViewOnly,
    });
    const ok = await copyTextToClipboard(text);
    if (ok) {
      setInviteCopied(true);
      showToast(
        inviteViewOnly
          ? '已复制看分链接，发到群里朋友点开就能看'
          : `已复制房号 ${liveSync.session.roomCode} 邀请文案`
      );
      setTimeout(() => setInviteCopied(false), 2000);
    } else {
      setLiveSyncOpen(true);
    }
  }, [activeShareUrl, inviteViewOnly, liveSync.session, showToast, syncedRoom.name]);

  const handleQuickAddPlayer = useCallback(
    async (rawName: string): Promise<{ ok: boolean; error?: string }> => {
      const cleanName = rawName.trim();
      if (!cleanName) return { ok: false, error: '请输入玩家昵称。' };
      if (liveSync.session && liveSync.isActiveRoomSynced) {
        const res = await liveSync.joinSeat({ name: cleanName, role: 'player' });
        return res.ok ? { ok: true } : { ok: false, error: res.error };
      }
      const exists = activeRoom.players.some(
        (p) => p.name.trim().toLowerCase() === cleanName.toLowerCase()
      );
      if (exists) return { ok: false, error: `「${cleanName}」已在桌内。` };
      const nextSeat =
        activeRoom.players.reduce((m, p) => Math.max(m, p.seat), 0) + 1;
      store.upsertPlayer({
        id: `p_${Date.now()}_${Math.random().toString(36).slice(2, 5)}`,
        name: cleanName,
        seat: nextSeat,
        role: 'player',
        active: true,
        avatarColor:
          AVATAR_COLORS[activeRoom.players.length % AVATAR_COLORS.length],
        handicapMultiplier: 1,
        handicapBonus: 0,
      });
      showToast(`已添加「${cleanName}」上桌`);
      return { ok: true };
    },
    [activeRoom.players, liveSync, showToast, store]
  );

  const handleQuickFillFiveSeats = useCallback(async () => {
    const targetCount = Math.min(10, Math.max(5, liveSync.session?.maxSeats ?? 5));
    const currentActive = activeRoom.players.filter(
      (p) => p.role === 'player' && p.active
    );
    const needed = Math.max(0, targetCount - currentActive.length);
    if (needed === 0) return;

    const existingNames = new Set(
      activeRoom.players.map((p) => p.name.trim().toLowerCase())
    );
    const namesToAdd: string[] = [];
    for (let seatNum = 1; namesToAdd.length < needed && seatNum <= 20; seatNum++) {
      const candidate = `${seatNum}号玩家`;
      if (!existingNames.has(candidate.toLowerCase())) {
        existingNames.add(candidate.toLowerCase());
        namesToAdd.push(candidate);
      }
    }

    if (liveSync.session && liveSync.isActiveRoomSynced) {
      let added = 0;
      for (const name of namesToAdd) {
        const res = await liveSync.joinSeat({ name, role: 'player' });
        if (!res.ok) {
          if (liveSync.session.hasPin && !liveSync.session.pin) {
            setLiveSyncOpen(true);
          }
          break;
        }
        added += 1;
      }
      if (added > 0) {
        showToast(`已补齐 ${added} 个座位，现在可直接录伤害`);
      }
    } else {
      let nextSeat =
        activeRoom.players.reduce((m, p) => Math.max(m, p.seat), 0) + 1;
      namesToAdd.forEach((name, idx) => {
        store.upsertPlayer({
          id: `p_${Date.now()}_${idx}_${Math.random().toString(36).slice(2, 5)}`,
          name,
          seat: nextSeat++,
          role: 'player',
          active: true,
          avatarColor:
            AVATAR_COLORS[(activeRoom.players.length + idx) % AVATAR_COLORS.length],
          handicapMultiplier: 1,
          handicapBonus: 0,
        });
      });
      showToast(`已补齐 ${namesToAdd.length} 个默认座位`);
    }
  }, [activeRoom.players, liveSync, showToast, store]);

  const handleQuickSeatSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const finalName = seatNameDraft.trim();
    if (!finalName) {
      setSeatError('请输入你的游戏昵称。');
      return;
    }
    setSeatBusy(true);
    setSeatError(null);
    const res = await liveSync.joinSeat({
      name: finalName,
      role: seatRole,
      replacePlayerId: seatReplaceId || undefined,
      pin: seatPinDraft.trim() || undefined,
    });
    setSeatBusy(false);
    if (res.ok) {
      liveSync.setNickname(finalName);
      setSeatPanelOpen(false);
      setSeatReplaceId('');
      setSeatPinDraft('');
      setSeatError(null);
    } else {
      setSeatError(res.error);
    }
  };

  const handleQuickApplyRule = useCallback(
    (patch: NonNullable<RuleDocItem['quickApply']>['patch']) => {
      if (liveSync.isEffectiveReadOnly) {
        showToast(
          liveSync.needsPinVerification
            ? '请先验证本桌编辑口令 PIN 后再修改规则'
            : '当前为只读/归档模式，无法修改本桌规则',
          'error'
        );
        return;
      }
      store.updateDefaultRules((prev) => {
        const next = JSON.parse(JSON.stringify(prev)) as typeof prev;
        if (patch.mode) next.main.mode = patch.mode;
        if (patch.grab1PayoutStyle)
          next.main.grab1PayoutStyle = patch.grab1PayoutStyle;
        if (patch.grab2Variant) next.main.grab2Variant = patch.grab2Variant;
        if (patch.custom10pVariant)
          next.main.custom10pVariant = patch.custom10pVariant;
        if (patch.metricType) {
          next.metric.metricType = patch.metricType;
          next.metric.rankDirection =
            METRIC_META_MAP[patch.metricType].defaultDirection;
        }
        if (typeof patch.killPenaltyPerKill === 'number') {
          next.metric.killPenaltyPerKill = patch.killPenaltyPerKill;
        }
        if (patch.enableNiuniu) next.niuniu.enabled = true;
        if (patch.enableJinhua) next.jinhua.enabled = true;
        if (patch.enableDamageDiff) next.damageDiff.enabled = true;
        return next;
      });
      setEditingRoundId(null);
      setPendingVariantTag(patch.variantTag);
      setRuleApplySeq((v) => v + 1);
      setActiveTab('record');
      showToast('已套用该玩法规则并切换到算分页');
    },
    [liveSync.isEffectiveReadOnly, liveSync.needsPinVerification, showToast, store]
  );

  const handleLoadDemoRoom = useCallback(() => {
    setEditingRoundId(null);
    store.loadDemoRoom();
    setActiveTab('ledger');
    setLedgerSubTab('summary');
    showToast('已打开示例桌（4 局示例数据），用完可在「设置」里删掉');
  }, [showToast, store]);

  const handleDeleteRoomSafe = useCallback(
    (roomId: string) => {
      if (liveSync.session && liveSync.session.localRoomId === roomId) {
        liveSync.disconnect();
      }
      store.deleteRoom(roomId);
      setEditingRoundId(null);
      showToast('已删除房间');
    },
    [liveSync, showToast, store]
  );

  const handleImportJsonSafe = useCallback(
    (rawJson: string) => {
      const res = store.importFullState(rawJson);
      if (res.ok && liveSync.session) {
        liveSync.disconnect();
      }
      return res;
    },
    [liveSync, store]
  );

  const handleRecordCheckoutWithToast = useCallback(
    (payments: SettlementPayment[], deactivatePlayerId?: string) => {
      store.recordCheckoutPayments(payments, deactivatePlayerId);
      showToast('已登记提前清分记录');
    },
    [showToast, store]
  );

  const handleDeletePaymentWithToast = useCallback(
    (paymentId: string) => {
      store.deleteSettlementPayment(paymentId);
      showToast('已撤销该步清分记录');
    },
    [showToast, store]
  );

  const handleSetVoidScopeWithToast = useCallback(
    (roundId: string, scope: VoidScope, reason?: string) => {
      store.setRoundVoidScope(roundId, scope, reason);
      showToast(
        scope === 'none'
          ? '已恢复该局正常结算'
          : scope === 'main_only'
          ? '已标记主局作废（保留把挂与互动玩法）'
          : '已标记整局流局作废'
      );
    },
    [showToast, store]
  );

  const handleDeleteRoundWithToast = useCallback(
    (roundId: string) => {
      if (editingRoundId === roundId) setEditingRoundId(null);
      store.deleteRound(roundId);
      showToast('已删除该局记录并重算总分');
    },
    [editingRoundId, showToast, store]
  );

  const handleInlinePinUnlock = async (e: React.FormEvent) => {
    e.preventDefault();
    const candidate = inlinePinDraft.trim();
    if (!candidate) return;
    setInlinePinBusy(true);
    setInlinePinError(null);
    const res = await liveSync.verifyAndSetSessionPin(candidate);
    setInlinePinBusy(false);
    if (res.ok) {
      setInlinePinDraft('');
      setInlinePinError(null);
    } else {
      setInlinePinError(res.error || '编辑口令错误，请重试。');
    }
  };

  const activePlayerCount = activeRoom.players.filter(
    (p) => p.active && p.role === 'player'
  ).length;
  const isNicknameAlreadySeated = activeRoom.players.some(
    (p) => p.name.trim().toLowerCase() === liveSync.nickname.trim().toLowerCase()
  );

  const isViewingSyncedRoom = !liveSync.session || liveSync.isActiveRoomSynced;
  const isSessionAssistantConnected = Boolean(
    liveSync.session &&
      (liveSync.assistantClient ||
        liveSync.assistantSetup?.active ||
        liveSync.liveTelemetry?.active)
  );
  const activeAssistantClient = liveSync.isActiveRoomSynced
    ? liveSync.assistantClient
    : null;
  const isAssistantConnected = Boolean(
    liveSync.isActiveRoomSynced && isSessionAssistantConnected
  );
  // 助手连着但这桌选了网页手记：第一局之前也要能改回来
  const switchedToWeb = isAssistantConnected && activeRoom.scoreSource === 'web';
  const activeConnectUri = useMemo(() => {
    if (!liveSync.session || !liveSync.isActiveRoomSynced) return '';
    const srv = resolveLcuServerUrl({
      syncServerBaseUrl: liveSync.session.serverBaseUrl || liveSync.serverBaseUrl,
      publicOrigin: liveSync.networkInfo?.publicOrigin,
      windowOrigin:
        typeof window !== 'undefined' ? window.location.origin : undefined,
      windowPort:
        typeof window !== 'undefined' && window.location.port
          ? window.location.port
          : undefined,
      serverPort: liveSync.networkInfo?.port,
    });
    return buildHexAramConnectUri({
      serverUrl: srv,
      roomCode: liveSync.session.roomCode,
      pin: liveSync.session.pin,
    });
  }, [
    liveSync.isActiveRoomSynced,
    liveSync.networkInfo?.port,
    liveSync.networkInfo?.publicOrigin,
    liveSync.serverBaseUrl,
    liveSync.session,
  ]);

  const tableSeal = {
    liveRoomCode: liveSync.isActiveRoomSynced ? liveSync.session?.roomCode : undefined,
    tableStatus: liveSync.isActiveRoomSynced ? liveSync.session?.status : undefined,
    canToggleTableSettled: Boolean(
      liveSync.isActiveRoomSynced &&
        liveSync.session?.role === 'editor' &&
        (!liveSync.needsPinVerification || liveSync.session?.hostToken) &&
        // 桌面助手每晚自己换新，手动归档只会让后面的局进不来；已经归档的仍能重新开启
        (!autoScored || liveSync.isTableSettled)
    ),
    onToggleTableSettled: async (nextStatus: TableStatus) => {
      await liveSync.updateTableMeta({ status: nextStatus });
    },
  };

  return (
    <div className="min-h-screen flex flex-col">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:px-3 focus:py-1.5 focus:rounded-lg focus:bg-[#d8b56c] focus:text-[#0b0d12] focus:font-semibold"
      >
        跳转到主内容
      </a>

      <HeaderBar
        activeTab={activeTab}
        onTabChange={handleTabChange}
        rooms={state.rooms}
        activeRoom={activeRoom}
        onSelectRoom={(id) => {
          setEditingRoundId(null);
          store.selectRoom(id);
        }}
        onNewTable={handleOpenCreateTable}
        zeroSumOk={zeroSumOk}
        roundCount={shownBoard ? shownBoard.rounds : activeRoom.rounds.length}
        pendingIngestCount={liveSync.isEffectiveReadOnly ? 0 : openIngests.length}
        liveSyncStatus={liveSync.status}
        liveRoomCode={liveSync.session?.roomCode}
        liveOnlineCount={liveSync.participants.length}
        liveRole={liveSync.session?.role}
        liveTableSettled={liveSync.isTableSettled}
        isViewingSyncedRoom={isViewingSyncedRoom}
        tabLabels={{
          ...(autoScored || isWatching ? { record: '本局' } : {}),
          ...(isWatching ? { settings: '玩法' } : {}),
        }}
        onOpenLiveSync={() => setLiveSyncOpen(true)}
        downloadArtifacts={liveSync.downloadArtifacts}
        desktopRelease={liveSync.releaseInfo?.desktop ?? null}
        serverBaseUrl={liveSync.serverBaseUrl}
      />

      <main
        id="main-content"
        className="flex-1 max-w-5xl w-full mx-auto px-3.5 sm:px-5 py-4 sm:py-5"
      >
        <UpdateNoticeBanner
          webUpdateAvailable={liveSync.webUpdateAvailable}
          desktopRelease={liveSync.releaseInfo?.desktop ?? null}
          notice={liveSync.releaseInfo?.notice ?? null}
          dismissedNoticeIds={dismissedNoticeIds}
          onDismissNotice={(id) => setDismissedNoticeIds(saveDismissedNoticeId(id))}
          downloadArtifacts={liveSync.downloadArtifacts}
          serverBaseUrl={liveSync.serverBaseUrl}
          assistantClient={liveSync.assistantClient}
          isViewingSyncedRoom={isViewingSyncedRoom}
          dismissedDesktopVersion={dismissedDesktopVersion}
          onDismissDesktopVersion={(ver) => {
            saveDismissedDesktopVersion(ver);
            setDismissedDesktopVersion(ver);
          }}
          onOpenReleaseNotes={() => setReleaseNotesOpen(true)}
          onNotify={(msg) => showToast(msg)}
          hideGeneralDesktopRelease={
            activeTab === 'lobby' ||
            Boolean(liveSync.assistantClient && !liveSync.assistantClient.outdated)
          }
        />
        {!liveSync.isEffectiveReadOnly &&
          activeTab !== 'record' &&
          openIngests.length > 0 && (
            <div
              role="status"
              className="mb-3.5 px-3.5 py-2.5 rounded-xl bg-emerald-500/12 border border-emerald-400/40 text-emerald-100 text-xs flex flex-wrap items-center justify-between gap-2"
            >
              <span className="inline-flex items-center gap-1.5 font-medium">
                <Zap className="w-4 h-4 text-emerald-300 shrink-0" aria-hidden="true" />
                收到桌面助手推来的 {openIngests.length} 局战绩待填入
              </span>
              <button
                type="button"
                onClick={() => setActiveTab('record')}
                className="px-3 py-1 rounded-lg btn-gold font-semibold cursor-pointer"
              >
                去「记一局」填入
              </button>
            </div>
          )}
        {liveSync.status === 'connecting' && !liveSync.session && (
          <div
            role="status"
            aria-live="polite"
            className="mb-4 px-4 py-2.5 rounded-xl surface-hero text-[#f2dfb0] text-xs font-medium flex items-center gap-2"
          >
            <Loader2 className="w-4 h-4 text-[#e5c886] animate-spin shrink-0" aria-hidden="true" />
            <span>正在连接云端房间…</span>
          </div>
        )}
        {visibleLostRoom && (
          <div
            role="alert"
            className="mb-4 px-4 py-3 rounded-xl bg-[#d8b56c]/12 border border-[#d8b56c]/40 text-[#f5e3b3] text-xs flex flex-wrap items-center justify-between gap-2"
          >
            <span className="font-medium">
              {visibleLostRoom.gone
                ? `房间 ${visibleLostRoom.roomCode} 已过期或被解散，要请开桌的人重新开一间、再发一次链接。`
                : `暂时连不上房间 ${visibleLostRoom.roomCode}，可能是网络不好，稍后再试。`}
            </span>
            <button
              type="button"
              onClick={() =>
                visibleLostRoom.gone ? setLostRoom(null) : window.location.reload()
              }
              className="px-3 py-1 rounded-lg btn-gold font-semibold cursor-pointer"
            >
              {visibleLostRoom.gone ? '知道了' : '重试'}
            </button>
          </div>
        )}

        {/* Floating non-jumping toast rendered near the bottom */}

        {/* Inline PIN Verification Banner (1-click unlock without opening modal) */}
        {liveSync.needsPinVerification && (
          <form
            onSubmit={(e) => void handleInlinePinUnlock(e)}
            role="alert"
            className="mb-3.5 px-3.5 py-2.5 rounded-xl bg-[#d8b56c]/12 border border-[#d8b56c]/40 text-[#f5e3b3] text-xs space-y-2"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 font-medium">
                <Lock className="w-3.5 h-3.5 text-[#e5c886] shrink-0" aria-hidden="true" />
                <span>本桌已设编辑口令，验证 PIN 后即可协作算分（当前仅实时同步查看）</span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <input
                  type="password"
                  name="inlineRoomPin"
                  autoComplete="off"
                  maxLength={16}
                  value={inlinePinDraft}
                  onChange={(e) => {
                    setInlinePinDraft(e.target.value);
                    setInlinePinError(null);
                  }}
                  placeholder="输入口令 PIN…"
                  aria-label="输入本桌编辑口令 PIN"
                  className="w-32 px-2.5 py-1 rounded-lg input-luxe text-[#f2dfb0]"
                />
                <button
                  type="submit"
                  disabled={inlinePinBusy || !inlinePinDraft.trim()}
                  className="px-3 py-1 rounded-lg btn-gold disabled:opacity-40 font-semibold cursor-pointer"
                >
                  {inlinePinBusy ? '验证中…' : '解锁协作'}
                </button>
                <button
                  type="button"
                  onClick={() => liveSync.switchSessionRole('viewer')}
                  className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
                >
                  仅观战
                </button>
              </div>
            </div>
            {inlinePinError && (
              <div className="text-rose-300 text-[11px]">{inlinePinError}</div>
            )}
          </form>
        )}

        {/* Sync Conflict / Error Alert */}
        {liveSync.session &&
          liveSync.isActiveRoomSynced &&
          !liveSync.needsPinVerification &&
          (liveSync.status === 'conflict' || liveSync.status === 'error') && (
            <div
              role="alert"
              className="mb-3.5 px-4 py-2.5 rounded-xl bg-rose-500/12 border border-rose-400/35 text-rose-100 text-xs flex flex-wrap items-center justify-between gap-2"
            >
              <span>
                {liveSync.status === 'conflict'
                  ? `多人同步冲突（服务器 v${liveSync.conflict?.latestVersion ?? ''}），请选择保留方案。`
                  : liveSync.errorMessage || '云端同步异常，请点击右侧处理。'}
              </span>
              <button
                type="button"
                onClick={() => setLiveSyncOpen(true)}
                className="px-3 py-1 rounded-lg btn-gold font-semibold cursor-pointer"
              >
                立即处理
              </button>
            </div>
          )}

        {/* Sleek Cloud Quick Actions Strip (outside Lobby, no duplicate room-code chrome) */}
        {liveSync.session &&
          liveSync.isActiveRoomSynced &&
          activeTab !== 'lobby' && (
            <div className="mb-3.5 px-3 py-2 rounded-xl surface-card border-[#d8b56c]/20 text-xs space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2 text-zinc-400 tabular-nums">
                  <span>
                    {liveSync.status === 'reconnecting'
                      ? '连接断了，正在自动重连…'
                      : liveSync.isTableSettled
                      ? '已清分归档'
                      : '云端协作中'}
                    {!autoScored && (
                      <>
                        {' '}
                        · <strong className="text-zinc-200">{activePlayerCount}</strong>人上桌
                      </>
                    )}
                  </span>
                  {isAssistantConnected ? (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-emerald-500/12 border border-emerald-400/30 text-emerald-200">
                      {liveSync.liveTelemetry?.active ? (
                        <Activity className="w-3 h-3 animate-pulse shrink-0" aria-hidden="true" />
                      ) : (
                        <Monitor className="w-3 h-3 shrink-0" aria-hidden="true" />
                      )}
                      桌面助手已连
                      {activeAssistantClient?.version && !activeAssistantClient.isLegacy
                        ? ` v${activeAssistantClient.version}`
                        : ''}
                      {liveSync.liveTelemetry?.active
                        ? liveSync.liveTelemetry.phase === 'ChampSelect'
                          ? ' · 选人中'
                          : ' · 对局中'
                        : ''}
                    </span>
                  ) : (
                    !liveSync.isEffectiveReadOnly &&
                    !liveSync.isTableSettled &&
                    activeConnectUri && (
                      <a
                        href={activeConnectUri}
                        className="hidden sm:inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-[#d8b56c]/12 border border-[#d8b56c]/35 text-[#f2dfb0] hover:bg-[#d8b56c]/22 transition-colors"
                        title="已安装 Windows 桌面助手时，点击即可自动拉起并绑定本桌"
                      >
                        <ExternalLink className="w-3 h-3 shrink-0" aria-hidden="true" />
                        一键连桌面助手
                      </a>
                    )
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  {!liveSync.isEffectiveReadOnly && !autoScored && (
                    <button
                      type="button"
                      onClick={() => {
                        const defaultNick = liveSync.nickname.trim();
                        setSeatNameDraft(
                          defaultNick === '队友' || defaultNick === '手机玩家'
                            ? ''
                            : defaultNick
                        );
                        setSeatError(null);
                        setSeatPanelOpen((v) => !v);
                      }}
                      className={`px-2.5 py-1 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer transition-colors ${
                        !isNicknameAlreadySeated && activePlayerCount < 2
                          ? 'btn-gold'
                          : 'btn-ghost text-emerald-200 border-emerald-500/30'
                      }`}
                    >
                      <UserPlus className="w-3.5 h-3.5" aria-hidden="true" />
                      {!isNicknameAlreadySeated ? '入座/认领' : '加人/改名'}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => void handleCopyActiveInvite()}
                    className="px-2.5 py-1 rounded-lg btn-ghost text-[#f2dfb0] border-[#d8b56c]/30 font-medium inline-flex items-center gap-1 cursor-pointer"
                  >
                    {inviteCopied ? (
                      <Check className="w-3.5 h-3.5 text-emerald-300" aria-hidden="true" />
                    ) : (
                      <Copy className="w-3.5 h-3.5" aria-hidden="true" />
                    )}
                    {inviteCopied ? '已复制' : '复制邀请'}
                  </button>
                  <button
                    type="button"
                    onClick={() => setLiveSyncOpen(true)}
                    className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer"
                  >
                    <QrCode className="w-3.5 h-3.5" aria-hidden="true" />
                    二维码
                  </button>
                </div>
              </div>

              {seatPanelOpen && !liveSync.isEffectiveReadOnly && !autoScored && (
                <form
                  onSubmit={handleQuickSeatSubmit}
                  className="pt-2.5 border-t border-white/[0.08] space-y-2"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <input
                      type="text"
                      name="seatNickname"
                      autoComplete="off"
                      spellCheck={false}
                      required
                      maxLength={24}
                      value={seatNameDraft}
                      onChange={(e) => setSeatNameDraft(e.target.value)}
                      placeholder="输入你的游戏昵称…"
                      className="px-2.5 py-1.5 rounded-lg input-luxe w-40"
                    />
                    {liveSync.session.hasPin && !liveSync.session.pin && (
                      <input
                        type="password"
                        name="seatPin"
                        autoComplete="off"
                        required
                        maxLength={16}
                        value={seatPinDraft}
                        onChange={(e) => setSeatPinDraft(e.target.value)}
                        placeholder="本桌口令 PIN…"
                        aria-label="入座口令 PIN"
                        className="px-2.5 py-1.5 rounded-lg input-luxe border-[#d8b56c]/40 text-[#f2dfb0] w-32"
                      />
                    )}
                    <select
                      aria-label="入座身份"
                      value={seatRole}
                      onChange={(e) =>
                        setSeatRole(e.target.value as 'player' | 'spectator')
                      }
                      className="px-2 py-1.5 rounded-lg input-luxe"
                    >
                      <option value="player">参战</option>
                      <option value="spectator">观战</option>
                    </select>
                    <select
                      aria-label="座位方式"
                      value={seatReplaceId}
                      onChange={(e) => setSeatReplaceId(e.target.value)}
                      className="px-2 py-1.5 rounded-lg input-luxe text-zinc-300"
                    >
                      <option value="">新增座位</option>
                      {activeRoom.players.map((p) => (
                        <option key={p.id} value={p.id}>
                          认领/改名：{p.name}
                        </option>
                      ))}
                    </select>
                    <button
                      type="submit"
                      disabled={seatBusy || !seatNameDraft.trim()}
                      className="px-3 py-1.5 rounded-lg btn-gold disabled:opacity-40 font-semibold cursor-pointer"
                    >
                      {seatBusy ? '提交中…' : '确认'}
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setSeatPanelOpen(false);
                        setSeatError(null);
                      }}
                      className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
                    >
                      取消
                    </button>
                  </div>
                  {seatError && (
                    <div role="alert" className="text-rose-300 text-[11px]">
                      {seatError}
                    </div>
                  )}
                </form>
              )}
            </div>
          )}

        {/* TAB 1: LOBBY */}
        {activeTab === 'lobby' && (
          <LobbyTab
            nickname={liveSync.nickname}
            onNicknameChange={liveSync.setNickname}
            onNicknameBlur={liveSync.commitNickname}
            serverOnline={liveSync.serverOnline}
            networkInfo={liveSync.networkInfo}
            session={liveSync.session}
            activeRoom={activeRoom}
            syncedRoom={syncedRoom}
            syncedRoundCount={
              sessionAutoScored && liveSync.nightBoard
                ? liveSync.nightBoard.rounds
                : syncedRoom.rounds.length
            }
            inviteViewOnly={inviteViewOnly}
            participantsCount={liveSync.participants.length}
            recentTables={liveSync.recentTables}
            houseRuleProfiles={store.houseRuleProfiles}
            defaultHouseRuleProfileId={store.defaultHouseRuleProfileId}
            onProbeServer={() => liveSync.probeServer()}
            onCreateCloudTable={handleCreateCloudTable}
            onCreateLocalTable={handleCreateLocalTable}
            onJoinTable={handleJoinFromLobby}
            onRemoveRecentTable={liveSync.removeRecentTable}
            onDisconnect={liveSync.disconnect}
            onGoToTable={(tab) => {
              if (liveSync.session) {
                store.selectRoom(liveSync.session.localRoomId);
              }
              if (tab === 'ledger') {
                setActiveTab('ledger');
                setLedgerSubTab('summary');
              } else {
                setActiveTab('record');
              }
            }}
            onOpenLiveSyncModal={() => setLiveSyncOpen(true)}
            onLoadDemo={handleLoadDemoRoom}
            downloadArtifacts={liveSync.downloadArtifacts}
            desktopRelease={liveSync.releaseInfo?.desktop ?? null}
            assistantClient={liveSync.assistantClient}
            assistantConnected={isSessionAssistantConnected}
            serverBaseUrl={liveSync.serverBaseUrl}
            onOpenReleaseNotes={() => setReleaseNotesOpen(true)}
          />
        )}

        {/* TAB 2: RECORD ROUND */}
        {activeTab === 'record' &&
          (autoScored || (!isWatching && (nightBoard !== null || switchedToWeb))) && (
          <AutoScoreNotice
            rounds={nightBoard?.rounds ?? 0}
            autoScored={autoScored}
            canEdit={!liveSync.isEffectiveReadOnly}
            pendingCount={!isWatching ? openIngests.length : 0}
            onOpenLedger={() => {
              setPickedSource(null);
              setActiveTab('ledger');
              setLedgerSubTab('summary');
            }}
            onChangeSource={handleChangeScoreSource}
          />
        )}
        {activeTab === 'record' && (
          <RecordRoundTab
            key={`${activeRoom.id}_${editingRound?.id ?? 'new'}_${ruleApplySeq}`}
            room={activeRoom}
            displayMode={state.displayMode}
            editingRound={editingRound}
            initialVariantTag={pendingVariantTag}
            onCancelEdit={() => setEditingRoundId(null)}
            onSaveRound={(input) => {
              const wasEdit = Boolean(editingRound);
              setPendingVariantTag(undefined);
              store.saveRound(input);
              showToast(
                wasEdit
                  ? `第 ${input.roundNumber} 局已更新并重算总分`
                  : `第 ${input.roundNumber} 局已计入总榜`
              );
            }}
            isReadOnlyView={liveSync.isEffectiveReadOnly}
            needsPinUnlock={liveSync.needsPinVerification}
            liveRoomCode={liveSync.isActiveRoomSynced ? liveSync.session?.roomCode : undefined}
            syncServerBaseUrl={liveSync.serverBaseUrl}
            publicOrigin={liveSync.networkInfo?.publicOrigin}
            livePin={liveSync.isActiveRoomSynced ? liveSync.session?.pin : undefined}
            shareUrl={liveSync.isActiveRoomSynced ? activeShareUrl : undefined}
            inviteCopied={inviteCopied}
            onCopyInvite={
              liveSync.isActiveRoomSynced
                ? () => void handleCopyActiveInvite()
                : undefined
            }
            onOpenLiveSync={() => setLiveSyncOpen(true)}
            onQuickAddPlayer={handleQuickAddPlayer}
            onQuickFillFiveSeats={handleQuickFillFiveSeats}
            onRenamePlayer={(playerId, newName, options) => {
              const target = activeRoom.players.find((p) => p.id === playerId);
              const clean = newName.trim().slice(0, 24);
              if (!target || !clean) return;
              const dup = activeRoom.players.some(
                (p) =>
                  p.id !== playerId &&
                  p.name.trim().toLowerCase() === clean.toLowerCase()
              );
              if (dup) {
                if (!options?.silent) {
                  showToast(`昵称「${clean}」与同桌其他玩家重复，请换一个名称`);
                }
                return;
              }
              store.upsertPlayer({ ...target, name: clean });
              if (!options?.silent) {
                showToast(`已改名为「${clean}」`);
              }
            }}
            onAddHook={store.addPersistentHook}
            onUpdateHook={store.updatePersistentHook}
            onDeleteHook={store.deletePersistentHook}
            pendingIngests={openIngests}
            liveTelemetry={liveSync.isActiveRoomSynced ? liveSync.liveTelemetry : null}
            assistantSetup={liveSync.isActiveRoomSynced ? liveSync.assistantSetup : null}
            autoScored={autoScored && openIngests.length === 0}
            watchOnly={isWatching}
            assistantConnected={isAssistantConnected}
            downloadArtifacts={liveSync.downloadArtifacts}
            onDismissIngest={
              liveSync.isActiveRoomSynced
                ? (id) => void liveSync.dismissPendingIngest(id)
                : undefined
            }
            onSaveRulesAsRoomDefault={handleSaveRulesAsRoomDefault}
          />
        )}

        {/* TAB 3: SETTLEMENT + INTEGRATED ROUND HISTORY */}
        {activeTab === 'ledger' && (
          <div className="space-y-4">
            {nightBoard && canPickSource && (
              <div
                role="group"
                aria-label="看哪一份记录"
                className="flex flex-wrap items-center gap-2 text-xs"
              >
                {(
                  [
                    { source: 'desktop', label: `桌面自动 ${nightBoard.rounds} 局` },
                    { source: 'web', label: `网页手记 ${activeRoom.rounds.length} 局` },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.source}
                    type="button"
                    aria-pressed={shownSource === opt.source}
                    onClick={() =>
                      setPickedSource({ roomId: activeRoom.id, source: opt.source })
                    }
                    className={`px-3 py-1.5 rounded-lg border font-medium tabular-nums cursor-pointer transition-colors ${
                      shownSource === opt.source
                        ? 'bg-emerald-500/14 border-emerald-400/40 text-emerald-100'
                        : 'border-white/[0.1] text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
                <span className="text-[11px] text-zinc-500">两份记录各算各的，不会相加</span>
              </div>
            )}
            {hasGames && (
              <div className="inline-flex rounded-xl bg-[#12151d] p-1 border border-white/[0.08] text-xs">
                <button
                  type="button"
                  onClick={() => setLedgerSubTab('summary')}
                  className={`px-3.5 py-1.5 rounded-lg font-medium transition-colors cursor-pointer ${
                    ledgerSubTab === 'summary'
                      ? 'bg-[#d8b56c]/18 text-[#f5e3b3]'
                      : 'text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  总分与清分
                </button>
                <button
                  type="button"
                  onClick={() => setLedgerSubTab('history')}
                  className={`px-3.5 py-1.5 rounded-lg font-medium transition-colors cursor-pointer ${
                    ledgerSubTab === 'history'
                      ? 'bg-[#d8b56c]/18 text-[#f5e3b3]'
                      : 'text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  对局流水 ({shownBoard ? shownBoard.games.length : activeRoom.rounds.length})
                </button>
              </div>
            )}

            {shownBoard ? (
              ledgerSubTab === 'summary' ? (
                <>
                  <TableSealStrip {...tableSeal} />
                  <NightBoardSummary
                    board={shownBoard}
                    canEdit={!liveSync.isEffectiveReadOnly}
                  />
                </>
              ) : (
                <NightBoardGames board={shownBoard} />
              )
            ) : ledgerSubTab === 'summary' || !hasGames ? (
              <LedgerSettlementTab
                state={state}
                room={activeRoom}
                displayMode={state.displayMode}
                isReadOnlyView={liveSync.isEffectiveReadOnly}
                needsPinUnlock={liveSync.needsPinVerification}
                autoScored={autoScored}
                watchOnly={isWatching}
                {...tableSeal}
                onRecordCheckout={handleRecordCheckoutWithToast}
                onDeletePayment={handleDeletePaymentWithToast}
                onImportJson={handleImportJsonSafe}
              />
            ) : (
              <HistoryTab
                room={activeRoom}
                displayMode={state.displayMode}
                isReadOnlyView={liveSync.isEffectiveReadOnly}
                onEditRound={(round) => {
                  setEditingRoundId(round.id);
                  setActiveTab('record');
                }}
                onSetVoidScope={handleSetVoidScopeWithToast}
                onDeleteRound={handleDeleteRoundWithToast}
              />
            )}
          </div>
        )}

        {/* TAB 4: SETTINGS + TOOLS + RULES */}
        {activeTab === 'settings' && (
          <div className="space-y-4">
            {!isWatching && (
              <div className="inline-flex rounded-xl bg-[#12151d] p-1 border border-white/[0.08] text-xs">
                {(
                  [
                    { key: 'room', label: '房间与玩家' },
                    { key: 'rules', label: '玩法说明' },
                  ] as Array<{ key: SettingsSubTab; label: string }>
                ).map((sub) => (
                  <button
                    key={sub.key}
                    type="button"
                    onClick={() => setSettingsSubTab(sub.key)}
                    className={`px-3.5 py-1.5 rounded-lg font-medium transition-colors cursor-pointer ${
                      settingsSubTab === sub.key
                        ? 'bg-[#d8b56c]/18 text-[#f5e3b3]'
                        : 'text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    {sub.label}
                  </button>
                ))}
              </div>
            )}

            {settingsSubTab === 'room' && !isWatching && (
              <Suspense
                fallback={
                  <div className="p-8 rounded-2xl surface-card text-center text-xs text-zinc-400">
                    正在加载房间配置…
                  </div>
                }
              >
                <RoomSettingsTab
                  room={activeRoom}
                  rooms={state.rooms}
                  displayMode={state.displayMode}
                  onDisplayModeChange={store.setDisplayMode}
                  isReadOnlyView={liveSync.isEffectiveReadOnly}
                  autoScored={autoScored}
                  onRenameRoom={(name) => {
                    store.renameActiveRoom(name);
                    showToast(`已改名为「${name}」`);
                  }}
                  onDeleteRoom={handleDeleteRoomSafe}
                  onLoadDemoRoom={handleLoadDemoRoom}
                  onUpdateUnitPreset={store.updateUnitPreset}
                  onUpsertPlayer={store.upsertPlayer}
                  onRemovePlayer={store.removePlayer}
                  onAddHook={store.addPersistentHook}
                  onAddHooks={store.addPersistentHooks}
                  onUpdateHook={store.updatePersistentHook}
                  onDeleteHook={store.deletePersistentHook}
                  houseRuleProfiles={store.houseRuleProfiles}
                  defaultHouseRuleProfileId={store.defaultHouseRuleProfileId}
                  onUpsertHouseRuleProfile={store.upsertHouseRuleProfile}
                  onDeleteHouseRuleProfile={store.deleteHouseRuleProfile}
                  onSetDefaultHouseRuleProfile={store.setDefaultHouseRuleProfile}
                  onApplyHouseRuleProfile={(profileId, opts) => {
                    store.applyHouseRuleProfileToActiveRoom(profileId, opts);
                    setRuleApplySeq((v) => v + 1);
                  }}
                  onCreateRoomFromProfile={(name, profileId) => {
                    setEditingRoundId(null);
                    store.addRoomFromHouseRuleProfile(name, profileId);
                    setActiveTab('record');
                    showToast(`已按家规创建房间「${name}」`);
                  }}
                  onUpdateRoomPenalties={store.updateActiveRoomCustomPenalties}
                />
              </Suspense>
            )}

            {(settingsSubTab === 'rules' || isWatching) && (
              <Suspense
                fallback={
                  <div className="p-8 rounded-2xl surface-card text-center text-xs text-zinc-400">
                    正在加载玩法说明…
                  </div>
                }
              >
                <RulesEncyclopediaTab
                  isReadOnlyView={liveSync.isEffectiveReadOnly}
                  guideOnly={autoScored || isWatching}
                  onQuickApplyRule={handleQuickApplyRule}
                />
              </Suspense>
            )}
          </div>
        )}
      </main>

      <LiveSyncModal
        open={liveSyncOpen}
        onClose={handleCloseLiveSync}
        onGoToLobby={handleGoToLobby}
        activeRoomName={liveSync.session ? syncedRoom.name : activeRoom.name}
        nickname={liveSync.nickname}
        onNicknameChange={liveSync.setNickname}
        serverBaseUrl={liveSync.serverBaseUrl}
        onServerBaseUrlChange={liveSync.setServerBaseUrl}
        serverOnline={liveSync.serverOnline}
        serverHealth={liveSync.serverHealth}
        networkInfo={liveSync.networkInfo}
        session={liveSync.session}
        status={liveSync.status}
        errorMessage={liveSync.errorMessage}
        participants={liveSync.participants}
        conflict={liveSync.conflict}
        lastSyncedAt={liveSync.lastSyncedAt}
        isViewingSyncedRoom={isViewingSyncedRoom}
        assistantClient={liveSync.assistantClient}
        assistantConnected={isSessionAssistantConnected}
        autoScored={sessionAutoScored}
        inviteViewOnly={inviteViewOnly}
        onSwitchToSyncedRoom={() => {
          if (liveSync.session) {
            setEditingRoundId(null);
            store.selectRoom(liveSync.session.localRoomId);
            setActiveTab('record');
          }
        }}
        onProbeServer={liveSync.probeServer}
        onHostRoom={liveSync.hostCurrentRoom}
        onDisconnect={liveSync.disconnect}
        onResolveConflictKeepRemote={liveSync.resolveConflictKeepRemote}
        onResolveConflictForceLocal={liveSync.resolveConflictForceLocal}
        onUpdateSessionPin={liveSync.updateSessionPin}
        onVerifySessionPin={liveSync.verifyAndSetSessionPin}
        onRetryPushSync={liveSync.retryPushSync}
        onCommitNickname={liveSync.commitNickname}
        onSwitchSessionRole={liveSync.switchSessionRole}
        onUpdateTableMeta={liveSync.updateTableMeta}
        onDeleteRoom={liveSync.deleteCurrentRoom}
      />

      <ReleaseNotesModal
        open={releaseNotesOpen}
        onClose={() => setReleaseNotesOpen(false)}
        desktopRelease={liveSync.releaseInfo?.desktop ?? null}
        notice={liveSync.releaseInfo?.notice ?? null}
        downloadArtifacts={liveSync.downloadArtifacts}
        serverBaseUrl={liveSync.serverBaseUrl}
        onNotify={(msg) => showToast(msg)}
      />

      <DisclaimerModal
        open={disclaimerModalOpen}
        canDismiss={disclaimerCanDismiss}
        onAccept={handleAcceptDisclaimer}
        onClose={() => setDisclaimerModalOpen(false)}
      />

      {globalToast && (
        <div
          role={globalToast.tone === 'error' ? 'alert' : 'status'}
          aria-live="polite"
          className={`pointer-events-none fixed bottom-5 left-1/2 -translate-x-1/2 z-40 w-max max-w-[calc(100vw-2rem)] px-4 py-2.5 rounded-xl border text-xs sm:text-sm font-medium flex items-center gap-2 shadow-2xl backdrop-blur-md ${
            globalToast.tone === 'error'
              ? 'bg-[#2a1218]/95 border-rose-400/45 text-rose-100'
              : 'bg-[#0f221b]/95 border-emerald-400/45 text-emerald-100'
          }`}
        >
          {globalToast.tone === 'error' ? (
            <AlertTriangle className="w-4 h-4 shrink-0 text-rose-300" aria-hidden="true" />
          ) : (
            <Check className="w-4 h-4 shrink-0 text-emerald-300" aria-hidden="true" />
          )}
          <span className="line-clamp-2 break-words">{globalToast.text}</span>
        </div>
      )}

      <footer className="border-t border-white/[0.06] py-4 px-4 mt-8">
        <div className="max-w-5xl mx-auto text-center text-[11px] text-zinc-500 space-y-1">
          <div>
            免费开源社区工具（MIT）· 仅作大乱斗对局伤害统计与纯虚拟趣味计分，数值无现实财产属性，请合法合规使用并自行承担相关责任 ·{' '}
            <button
              type="button"
              onClick={() => {
                setDisclaimerCanDismiss(true);
                setDisclaimerModalOpen(true);
              }}
              className="text-[#e8cb8a] hover:underline cursor-pointer"
            >
              完整免责声明
            </button>
          </div>
          <div className="text-[10.5px] text-zinc-600">
            Not endorsed by Riot Games. League of Legends and Riot Games are trademarks or registered trademarks of Riot Games, Inc.
          </div>
        </div>
      </footer>
    </div>
  );
}

export default App;
