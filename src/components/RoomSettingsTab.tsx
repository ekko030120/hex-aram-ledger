import React, { useMemo, useState } from 'react';
import {
  ChevronDown,
  ChevronUp,
  Link2,
  Pause,
  Play,
  Plus,
  Sparkles,
  Trash2,
  UserPlus,
  Users,
  Zap,
} from 'lucide-react';
import {
  formatRanch,
  fromCents,
  toCents,
} from '../engine/currency';
import { AVATAR_COLORS } from '../engine/demoData';
import {
  formatHookRatioLabel,
  normalizeHookRatio,
} from '../engine/roundEngine';
import { computeRoomLedger } from '../engine/settlement';
import {
  DEFAULT_UNIT_PRESETS,
  DisplayCurrencyMode,
  HouseRuleProfile,
  MetricType,
  PersistentHook,
  Player,
  PlayerRole,
  RanchUnit,
  Room,
  SpecialPenaltyPreset,
  UnitPreset,
} from '../engine/types';
import {
  buildBatchHooksForChallenger,
  hasActiveHookForPair,
} from '../store/ledgerHelpers';
import { defaultPerMemberStakeCents } from '../sync/assistantSetup';
import { AmountBadge } from './AmountBadge';
import { HouseRulesSection } from './HouseRulesSection';

interface RoomSettingsTabProps {
  room: Room;
  rooms: Room[];
  displayMode: DisplayCurrencyMode;
  /** 牧场 / 积分 / 双显 switch (moved here from the header). */
  onDisplayModeChange?: (mode: DisplayCurrencyMode) => void;
  isReadOnlyView?: boolean;
  /** 桌面助手自动算分：网页这里的名单、换算、把挂和家规都不起作用，收起来 */
  autoScored?: boolean;
  onRenameRoom: (name: string) => void;
  onDeleteRoom: (id: string) => void;
  onLoadDemoRoom: () => void;
  onUpdateUnitPreset: (preset: UnitPreset) => void;
  onUpsertPlayer: (player: Player) => void;
  onRemovePlayer: (playerId: string) => void;
  onAddHook: (hook: PersistentHook) => void;
  onAddHooks?: (hooks: PersistentHook[]) => void;
  onUpdateHook: (hookId: string, patch: Partial<PersistentHook>) => void;
  onDeleteHook: (hookId: string) => void;
  houseRuleProfiles?: HouseRuleProfile[];
  defaultHouseRuleProfileId?: string;
  onUpsertHouseRuleProfile?: (profile: HouseRuleProfile) => void;
  onDeleteHouseRuleProfile?: (profileId: string) => void;
  onSetDefaultHouseRuleProfile?: (profileId: string) => void;
  onApplyHouseRuleProfile?: (
    profileId: string,
    options?: { applyRosterIfEmpty?: boolean }
  ) => void;
  onCreateRoomFromProfile?: (name: string, profileId: string) => void;
  onUpdateRoomPenalties?: (presets: SpecialPenaltyPreset[]) => void;
}

export const RoomSettingsTab: React.FC<RoomSettingsTabProps> = ({
  room,
  rooms,
  displayMode,
  onDisplayModeChange,
  isReadOnlyView = false,
  autoScored = false,
  onRenameRoom,
  onDeleteRoom,
  onLoadDemoRoom,
  onUpdateUnitPreset,
  onUpsertPlayer,
  onRemovePlayer,
  onAddHook,
  onAddHooks,
  onUpdateHook,
  onDeleteHook,
  houseRuleProfiles,
  defaultHouseRuleProfileId,
  onUpsertHouseRuleProfile,
  onDeleteHouseRuleProfile,
  onSetDefaultHouseRuleProfile,
  onApplyHouseRuleProfile,
  onCreateRoomFromProfile,
  onUpdateRoomPenalties,
}) => {
  const ledger = useMemo(() => computeRoomLedger(room), [room]);
  const playerLedgerById = useMemo(
    () => new Map(ledger.players.map((p) => [p.playerId, p])),
    [ledger.players]
  );
  const hookStatsById = useMemo(
    () => new Map(ledger.hookStats.map((h) => [h.hook.id, h])),
    [ledger.hookStats]
  );

  // Accordion states: Players & Hooks visible; secondary tools start collapsed
  const [openUnits, setOpenUnits] = useState(false);
  const [openHooks, setOpenHooks] = useState(true);
  const [openHouseRules, setOpenHouseRules] = useState(false);
  const [showHandicapCols, setShowHandicapCols] = useState(false);
  const [armDeleteRoom, setArmDeleteRoom] = useState(false);

  // Buffered drafts so typing/backspacing never pushes empty player names or snaps numeric inputs mid-edit
  const [playerNameDrafts, setPlayerNameDrafts] = useState<Record<string, string>>({});
  const [hookRowStakeDrafts, setHookRowStakeDrafts] = useState<Record<string, string>>({});
  const [unitValueDrafts, setUnitValueDrafts] = useState<Record<string, string>>({});

  const showHandicaps = showHandicapCols;

  // Room rename
  const [roomTitleDraft, setRoomTitleDraft] = useState<{
    roomId: string;
    sourceName: string;
    value: string;
  } | null>(null);
  const roomTitle =
    roomTitleDraft &&
    roomTitleDraft.roomId === room.id &&
    roomTitleDraft.sourceName === room.name
      ? roomTitleDraft.value
      : room.name;

  // Add player state
  const [newPlayerName, setNewPlayerName] = useState('');
  const [newPlayerRole, setNewPlayerRole] = useState<PlayerRole>('player');

  // Add persistent hook state
  const activeOnTablePlayers = useMemo(
    () =>
      room.players
        .filter((p) => p.role === 'player' && p.active)
        .sort((a, b) => a.seat - b.seat),
    [room.players]
  );
  const fallbackHookPlayers = useMemo(() => {
    if (activeOnTablePlayers.length >= 2) return activeOnTablePlayers;
    const rolePlayers = room.players.filter((p) => p.role === 'player');
    return rolePlayers.length >= 2 ? rolePlayers : room.players;
  }, [activeOnTablePlayers, room.players]);

  const [selectedHookA, setSelectedHookA] = useState('');
  const [selectedHookB, setSelectedHookB] = useState('');

  const hookA = room.players.some((p) => p.id === selectedHookA)
    ? selectedHookA
    : fallbackHookPlayers[0]?.id ?? '';
  const hookB = room.players.some((p) => p.id === selectedHookB)
    ? selectedHookB
    : fallbackHookPlayers.find((p) => p.id !== hookA)?.id ??
      fallbackHookPlayers[1]?.id ??
      '';

  const defaultHookStake = fromCents(defaultPerMemberStakeCents(room.defaultRules.main));
  const [hookStakeDraft, setHookStakeDraft] = useState<{
    roomId: string;
    sourceStake: number;
    value: string;
  } | null>(null);
  const hookStakeInput =
    hookStakeDraft &&
    hookStakeDraft.roomId === room.id &&
    hookStakeDraft.sourceStake === defaultHookStake
      ? hookStakeDraft.value
      : String(defaultHookStake);
  const hookStakeCents = useMemo(() => {
    if (hookStakeInput.trim() === '') return 0;
    const parsed = Number(hookStakeInput);
    if (!Number.isFinite(parsed) || parsed <= 0) return 0;
    return toCents(parsed);
  }, [hookStakeInput]);

  const [hookMetric, setHookMetric] = useState<MetricType | 'inherit'>('inherit');
  const [hookScoreRatioA, setHookScoreRatioA] = useState('1');
  const [hookScoreRatioB, setHookScoreRatioB] = useState('1');
  const [hookPayoutRatioA, setHookPayoutRatioA] = useState('1');
  const [hookPayoutRatioB, setHookPayoutRatioB] = useState('1');
  const [hookIgnoreHandicap, setHookIgnoreHandicap] = useState(false);
  const [hookNote, setHookNote] = useState('');
  const [hookBatchFeedback, setHookBatchFeedback] = useState<{
    roomId: string;
    message: string;
  } | null>(null);

  const selectedChallenger = useMemo(
    () => room.players.find((p) => p.id === hookA) ?? null,
    [room.players, hookA]
  );

  const batchHookPreview = useMemo(() => {
    if (!selectedChallenger) {
      return {
        eligibleCount: 0,
        newCount: 0,
        skippedCount: 0,
        ineligibleReason: 'missing' as const,
      };
    }
    if (selectedChallenger.role !== 'player') {
      return {
        eligibleCount: 0,
        newCount: 0,
        skippedCount: 0,
        ineligibleReason: 'spectator' as const,
      };
    }
    if (!selectedChallenger.active) {
      return {
        eligibleCount: 0,
        newCount: 0,
        skippedCount: 0,
        ineligibleReason: 'inactive' as const,
      };
    }
    const eligible = activeOnTablePlayers.filter(
      (p) => p.id !== selectedChallenger.id
    );
    const skippedCount = eligible.filter((opp) =>
      hasActiveHookForPair(room.persistentHooks, selectedChallenger.id, opp.id)
    ).length;
    return {
      eligibleCount: eligible.length,
      newCount: eligible.length - skippedCount,
      skippedCount,
      ineligibleReason: null,
    };
  }, [selectedChallenger, activeOnTablePlayers, room.persistentHooks]);

  const [previewSampleNum, setPreviewSampleNum] = useState(12500);

  const nameOf = (id: string) =>
    room.players.find((p) => p.id === id)?.name ?? id;

  const handleAddPlayer = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = newPlayerName.trim();
    if (!trimmed || isReadOnlyView) return;
    const seat =
      room.players.reduce((max, p) => Math.max(max, p.seat), 0) + 1;
    onUpsertPlayer({
      id: `p_${Date.now()}_${Math.random().toString(36).slice(2, 5)}`,
      name: trimmed,
      seat,
      role: newPlayerRole,
      active: true,
      avatarColor: AVATAR_COLORS[room.players.length % AVATAR_COLORS.length],
      handicapMultiplier: 1,
      handicapBonus: 0,
    });
    setNewPlayerName('');
  };

  const isPairAlreadyHooked = useMemo(
    () =>
      Boolean(
        hookA &&
          hookB &&
          hookA !== hookB &&
          hasActiveHookForPair(room.persistentHooks, hookA, hookB)
      ),
    [hookA, hookB, room.persistentHooks]
  );

  const handleAddHook = (e: React.FormEvent) => {
    e.preventDefault();
    if (
      !hookA ||
      !hookB ||
      hookA === hookB ||
      hookStakeCents < 1 ||
      isPairAlreadyHooked
    ) {
      return;
    }
    const srA = normalizeHookRatio(Number(hookScoreRatioA));
    const srB = normalizeHookRatio(Number(hookScoreRatioB));
    const prA = normalizeHookRatio(Number(hookPayoutRatioA));
    const prB = normalizeHookRatio(Number(hookPayoutRatioB));
    onAddHook({
      id: `hook_${Date.now()}_${Math.random().toString(36).slice(2, 5)}`,
      playerAId: hookA,
      playerBId: hookB,
      stakeCents: hookStakeCents,
      metric: hookMetric,
      active: true,
      createdAt: new Date().toISOString(),
      note: hookNote.trim() || undefined,
      scoreRatioA: srA,
      scoreRatioB: srB,
      payoutRatioA: prA,
      payoutRatioB: prB,
      ...(hookIgnoreHandicap ? { ignoreHandicap: true } : {}),
    });
    setHookNote('');
    setHookBatchFeedback(null);
  };

  const handleBindAllActiveOpponents = () => {
    if (!hookA || hookStakeCents < 1) return;
    if (batchHookPreview.ineligibleReason === 'spectator') {
      setHookBatchFeedback({
        roomId: room.id,
        message: `「${nameOf(hookA)}」为观战席，无法绑定把挂。`,
      });
      return;
    }
    if (batchHookPreview.ineligibleReason === 'inactive') {
      setHookBatchFeedback({
        roomId: room.id,
        message: `「${nameOf(hookA)}」已下桌，恢复在桌后再挂全场。`,
      });
      return;
    }
    const { created, skippedOpponentIds, eligibleOpponentIds } =
      buildBatchHooksForChallenger(room, hookA, {
        stakeCents: hookStakeCents,
        metric: hookMetric,
        note: hookNote,
        scoreRatioA: normalizeHookRatio(Number(hookScoreRatioA)),
        scoreRatioB: normalizeHookRatio(Number(hookScoreRatioB)),
        payoutRatioA: normalizeHookRatio(Number(hookPayoutRatioA)),
        payoutRatioB: normalizeHookRatio(Number(hookPayoutRatioB)),
        ignoreHandicap: hookIgnoreHandicap,
      });

    if (created.length === 0) {
      setHookBatchFeedback({
        roomId: room.id,
        message:
          eligibleOpponentIds.length === 0
            ? '当前没有其他在场玩家可绑定。'
            : `「${nameOf(hookA)}」已与全部在场玩家绑定把挂。`,
      });
      return;
    }

    if (onAddHooks) {
      onAddHooks(created);
    } else {
      created.forEach((h) => onAddHook(h));
    }

    setHookNote('');
    setHookBatchFeedback({
      roomId: room.id,
      message: `已为「${nameOf(hookA)}」绑定 ${created.length} 条把挂${
        skippedOpponentIds.length > 0 ? `（跳过 ${skippedOpponentIds.length} 条重复）` : ''
      }。`,
    });
  };

  const updateCustomUnit = (idx: number, patch: Partial<RanchUnit>) => {
    const nextUnits = room.unitPreset.units.map((u, i) =>
      i === idx ? { ...u, ...patch } : u
    );
    onUpdateUnitPreset({
      ...room.unitPreset,
      id: 'custom',
      name: '自定义牧场单位',
      units: nextUnits,
    });
  };

  const addCustomUnit = () => {
    const nextUnits: RanchUnit[] = [
      ...room.unitPreset.units,
      {
        id: `unit_${Date.now()}`,
        name: '猪',
        emoji: '🐷',
        valueCents: toCents(500),
      },
    ];
    onUpdateUnitPreset({
      ...room.unitPreset,
      id: 'custom',
      name: '自定义牧场单位',
      units: nextUnits,
    });
  };

  const removeCustomUnit = (idx: number) => {
    if (room.unitPreset.units.length <= 1) return;
    onUpdateUnitPreset({
      ...room.unitPreset,
      id: 'custom',
      name: '自定义牧场单位',
      units: room.unitPreset.units.filter((_, i) => i !== idx),
    });
  };

  const commitPlayerName = (p: Player) => {
    const draft = playerNameDrafts[p.id];
    if (draft === undefined) return;
    const cleaned = draft.trim().slice(0, 24);
    setPlayerNameDrafts((prev) => {
      const next = { ...prev };
      delete next[p.id];
      return next;
    });
    if (cleaned && cleaned !== p.name) {
      onUpsertPlayer({ ...p, name: cleaned });
    }
  };

  const commitUnitValue = (idx: number, unitId: string) => {
    const raw = unitValueDrafts[unitId];
    if (raw === undefined) return;
    setUnitValueDrafts((prev) => {
      const next = { ...prev };
      delete next[unitId];
      return next;
    });
    const parsed = Number(raw);
    if (Number.isFinite(parsed) && parsed > 0) {
      const cents = toCents(parsed);
      if (cents >= 1) updateCustomUnit(idx, { valueCents: cents });
    }
  };

  const commitHookRowStake = (hookId: string) => {
    const raw = hookRowStakeDrafts[hookId];
    if (raw === undefined) return;
    setHookRowStakeDrafts((prev) => {
      const next = { ...prev };
      delete next[hookId];
      return next;
    });
    const parsed = Number(raw);
    if (Number.isFinite(parsed) && parsed > 0) {
      const cents = toCents(parsed);
      if (cents >= 1) onUpdateHook(hookId, { stakeCents: cents });
    }
  };

  const unitSummaryText = [...room.unitPreset.units]
    .sort((a, b) => a.valueCents - b.valueCents)
    .map((u) => `1${u.name}=${fromCents(u.valueCents)}`)
    .join(' / ');

  const activeHookCount = room.persistentHooks.filter((h) => h.active).length;

  return (
    <div className="space-y-4">
      {autoScored && (
        <section className="rounded-2xl surface-card p-4 text-xs text-zinc-300 leading-relaxed">
          <strong className="text-emerald-200">这桌由桌面助手自动算分。</strong>
          名单、分队、系数、把挂和每局记多少分，都在电脑上的助手里改，网页会自动跟着更新。
          {!isReadOnlyView && '想用网页独有的玩法（凑十、末三位）另算，到「本局」点「改用网页手记」。'}
        </section>
      )}
      <fieldset
        hidden={autoScored}
        disabled={isReadOnlyView}
        className="space-y-4 border-0 p-0 m-0 min-w-0 disabled:opacity-75"
      >
        {/* 1. PLAYERS ROSTER (Open by default — most common action) */}
        <section className="rounded-2xl surface-card p-4 space-y-3.5 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-sm font-semibold text-[#f5efe0] flex items-center gap-1.5">
              <Users className="w-4 h-4 text-emerald-400" aria-hidden="true" />
              玩家与观战席名单 ({room.players.length}人)
            </h2>
            <button
              type="button"
              onClick={() => setShowHandicapCols((v) => !v)}
              className="text-[11px] text-zinc-400 hover:text-[#e8cb8a] px-2 py-1 rounded hover:bg-white/[0.04] cursor-pointer"
            >
              {showHandicaps ? '隐藏让分列' : '设置个人让分'}
            </button>
          </div>

          <form onSubmit={handleAddPlayer} className="flex flex-wrap items-center gap-2">
            <input
              type="text"
              value={newPlayerName}
              onChange={(e) => setNewPlayerName(e.target.value)}
              placeholder="输入新玩家昵称…"
              aria-label="新玩家昵称"
              maxLength={24}
              className="flex-1 min-w-[150px] max-w-xs px-3 py-1.5 rounded-lg input-luxe text-zinc-100"
            />
            <select
              aria-label="新成员角色"
              value={newPlayerRole}
              onChange={(e) => setNewPlayerRole(e.target.value as PlayerRole)}
              className="px-2.5 py-1.5 rounded-lg input-luxe text-zinc-200"
            >
              <option value="player">场上玩家</option>
              <option value="spectator">观战席</option>
            </select>
            <button
              type="submit"
              disabled={!newPlayerName.trim()}
              className="px-3.5 py-1.5 rounded-lg btn-gold disabled:opacity-40 font-semibold inline-flex items-center gap-1 cursor-pointer"
            >
              <UserPlus className="w-3.5 h-3.5" aria-hidden="true" /> 添加成员
            </button>
          </form>

          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse">
              <thead>
                <tr className="border-b border-white/[0.08] text-zinc-400">
                  <th className="py-2 pr-2 font-medium whitespace-nowrap">楼层</th>
                  <th className="py-2 px-2 font-medium whitespace-nowrap">昵称</th>
                  <th className="py-2 px-2 font-medium whitespace-nowrap">角色</th>
                  <th className="py-2 px-2 font-medium whitespace-nowrap">状态</th>
                  {showHandicaps && (
                    <>
                      <th className="py-2 px-2 font-medium whitespace-nowrap">让分倍率</th>
                      <th className="py-2 px-2 font-medium whitespace-nowrap">固定让伤</th>
                    </>
                  )}
                  <th className="py-2 pl-2 text-right font-medium whitespace-nowrap">删除</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-white/[0.06]">
                {room.players.map((p) => {
                  const pl = playerLedgerById.get(p.id);
                  const hasHistory =
                    (pl?.roundsPlayed ?? 0) > 0 ||
                    (pl?.gameNetCents ?? 0) !== 0 ||
                    (pl?.unsettledCents ?? 0) !== 0;
                  return (
                    <tr key={p.id} className="hover:bg-white/[0.03]">
                      <td className="py-1.5 pr-2">
                        <input
                          type="number"
                          min={1}
                          max={20}
                          aria-label={`${p.name} 楼层`}
                          value={p.seat}
                          onChange={(e) =>
                            onUpsertPlayer({
                              ...p,
                              seat: Math.max(1, Number(e.target.value) || 1),
                            })
                          }
                          className="w-11 px-1 py-1 rounded input-luxe text-center tabular-nums"
                        />
                      </td>
                      <td className="py-1.5 px-2">
                        <div className="flex items-center gap-1.5">
                          <input
                            type="text"
                            aria-label="玩家昵称"
                            maxLength={24}
                            value={playerNameDrafts[p.id] ?? p.name}
                            onChange={(e) => {
                              const raw = e.target.value;
                              setPlayerNameDrafts((prev) => ({
                                ...prev,
                                [p.id]: raw,
                              }));
                              const cleaned = raw.trim().slice(0, 24);
                              if (cleaned && cleaned !== p.name) {
                                onUpsertPlayer({ ...p, name: cleaned });
                              }
                            }}
                            onBlur={() => commitPlayerName(p)}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter') {
                                e.preventDefault();
                                commitPlayerName(p);
                                e.currentTarget.blur();
                              }
                            }}
                            className="w-28 sm:w-36 px-2 py-1 rounded input-luxe text-zinc-100 font-medium"
                          />
                          {!showHandicaps &&
                            (p.handicapMultiplier !== 1 || p.handicapBonus !== 0) && (
                              <span className="px-1.5 py-0.5 rounded bg-[#d8b56c]/14 text-[#f2dfb0] text-[10px] tabular-nums whitespace-nowrap">
                                {p.handicapMultiplier !== 1 ? `×${p.handicapMultiplier}` : ''}
                                {p.handicapBonus !== 0
                                  ? `${p.handicapBonus > 0 ? '+' : ''}${p.handicapBonus}`
                                  : ''}
                              </span>
                            )}
                        </div>
                      </td>
                      <td className="py-1.5 px-2">
                        <select
                          aria-label={`${p.name} 角色`}
                          value={p.role}
                          onChange={(e) =>
                            onUpsertPlayer({
                              ...p,
                              role: e.target.value as PlayerRole,
                            })
                          }
                          className="px-2 py-1 rounded input-luxe"
                        >
                          <option value="player">上场</option>
                          <option value="spectator">观战</option>
                        </select>
                      </td>
                      <td className="py-1.5 px-2">
                        <button
                          type="button"
                          onClick={() =>
                            onUpsertPlayer({ ...p, active: !p.active })
                          }
                          className={`px-2 py-0.5 rounded-full text-[11px] font-medium whitespace-nowrap cursor-pointer ${
                            p.active
                              ? 'bg-emerald-500/18 text-emerald-300 border border-emerald-500/30'
                              : 'bg-white/[0.06] text-zinc-400 border border-white/[0.12]'
                          }`}
                        >
                          {p.active ? '在桌' : '已下桌'}
                        </button>
                      </td>
                      {showHandicaps && (
                        <>
                          <td className="py-1.5 px-2">
                            <input
                              type="number"
                              min={0.5}
                              max={5}
                              step={0.1}
                              aria-label={`${p.name} 让分倍率`}
                              value={p.handicapMultiplier}
                              onChange={(e) =>
                                onUpsertPlayer({
                                  ...p,
                                  handicapMultiplier: Math.min(
                                    5,
                                    Math.max(0.5, Number(e.target.value) || 1)
                                  ),
                                })
                              }
                              className="w-16 px-2 py-1 rounded input-luxe text-[#e8cb8a] tabular-nums"
                            />
                          </td>
                          <td className="py-1.5 px-2">
                            <input
                              type="number"
                              step={1000}
                              aria-label={`${p.name} 固定让伤`}
                              value={p.handicapBonus}
                              onChange={(e) =>
                                onUpsertPlayer({
                                  ...p,
                                  handicapBonus: Number(e.target.value) || 0,
                                })
                              }
                              className="w-20 px-2 py-1 rounded input-luxe text-[#e8cb8a] tabular-nums"
                            />
                          </td>
                        </>
                      )}
                      <td className="py-1.5 pl-2 text-right">
                        <button
                          type="button"
                          aria-label={`移除 ${p.name}`}
                          onClick={() => onRemovePlayer(p.id)}
                          disabled={room.players.length <= 2 || hasHistory}
                          className="p-1.5 text-rose-400 hover:bg-rose-500/20 rounded disabled:opacity-30 cursor-pointer"
                          title={
                            hasHistory
                              ? '已有历史对局，请点「在桌/已下桌」切换状态'
                              : room.players.length <= 2
                              ? '至少保留 2 名成员'
                              : '移除成员'
                          }
                        >
                          <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </section>

        {/* 2. RANCH CURRENCY CUSTOMIZATION (Collapsible summary card) */}
        <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
          <button
            type="button"
            onClick={() => setOpenUnits((v) => !v)}
            className="w-full flex flex-wrap items-center justify-between gap-2 text-left cursor-pointer"
          >
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-sm font-semibold text-[#e8cb8a]">
                鸡 / 羊 / 牛 牧场单位换算
              </h2>
              <span className="px-2 py-0.5 rounded-md surface-recessed text-zinc-300 tabular-nums">
                {unitSummaryText}
              </span>
            </div>
            <span className="text-zinc-400 inline-flex items-center gap-1">
              {openUnits ? '收起' : '修改换算'}
              {openUnits ? (
                <ChevronUp className="w-4 h-4" aria-hidden="true" />
              ) : (
                <ChevronDown className="w-4 h-4" aria-hidden="true" />
              )}
            </span>
          </button>

          {onDisplayModeChange && (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-zinc-400">分数显示成：</span>
              <div
                role="group"
                aria-label="单位显示模式"
                className="inline-flex rounded-lg bg-[#0a0c11] p-0.5 border border-white/[0.08]"
              >
                {(
                  [
                    { key: 'ranch', label: '牧场（鸡羊牛）' },
                    { key: 'numeric', label: '积分数字' },
                    { key: 'both', label: '两个都显示' },
                  ] as Array<{ key: DisplayCurrencyMode; label: string }>
                ).map((opt) => (
                  <button
                    key={opt.key}
                    type="button"
                    aria-pressed={displayMode === opt.key}
                    onClick={() => onDisplayModeChange(opt.key)}
                    className={`px-2.5 py-1 rounded-md cursor-pointer transition-colors ${
                      displayMode === opt.key
                        ? 'bg-[#d8b56c]/18 text-[#f5e3b3] font-semibold'
                        : 'text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          )}

          {openUnits && (
            <div className="space-y-3 pt-3 border-t border-white/[0.08]">
              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2">
                {DEFAULT_UNIT_PRESETS.map((preset) => {
                  const selected = room.unitPreset.id === preset.id;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      onClick={() => onUpdateUnitPreset(preset)}
                      className={`text-left p-2.5 rounded-xl border transition-colors cursor-pointer ${
                        selected
                          ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f5e3b3]'
                          : 'surface-recessed text-zinc-300 hover:border-white/[0.15]'
                      }`}
                    >
                      <div className="font-semibold">{preset.name}</div>
                      <div className="text-[11px] text-zinc-400 mt-0.5">
                        {preset.description}
                      </div>
                    </button>
                  );
                })}
              </div>

              <div className="grid grid-cols-1 lg:grid-cols-3 gap-3 pt-2 border-t border-white/[0.08]">
                <div className="lg:col-span-2 space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <label className="inline-flex items-center gap-2">
                      <span className="text-zinc-400">零头单位名:</span>
                      <input
                        type="text"
                        value={room.unitPreset.baseUnitName}
                        onChange={(e) =>
                          onUpdateUnitPreset({
                            ...room.unitPreset,
                            baseUnitName: e.target.value,
                          })
                        }
                        placeholder="馒头 / 积分…"
                        className="w-24 px-2 py-1 rounded input-luxe text-zinc-100"
                      />
                    </label>
                    <button
                      type="button"
                      onClick={addCustomUnit}
                      className="px-2.5 py-1 rounded-lg btn-ghost text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Plus className="w-3.5 h-3.5" aria-hidden="true" /> 新增单位
                    </button>
                  </div>

                  {room.unitPreset.units.map((u, idx) => (
                    <div
                      key={u.id}
                      className="flex flex-wrap items-center gap-2 p-2 rounded-lg surface-recessed"
                    >
                      <input
                        type="text"
                        value={u.emoji}
                        onChange={(e) => updateCustomUnit(idx, { emoji: e.target.value })}
                        aria-label="图标"
                        className="w-11 px-2 py-1 rounded input-luxe text-center"
                      />
                      <input
                        type="text"
                        value={u.name}
                        onChange={(e) => updateCustomUnit(idx, { name: e.target.value })}
                        aria-label="名称"
                        className="w-16 px-2 py-1 rounded input-luxe"
                      />
                      <span className="text-zinc-400">=</span>
                      <input
                        type="number"
                        min={0.01}
                        step="any"
                        value={unitValueDrafts[u.id] ?? String(fromCents(u.valueCents))}
                        onChange={(e) => {
                          const raw = e.target.value;
                          setUnitValueDrafts((prev) => ({ ...prev, [u.id]: raw }));
                          const parsed = Number(raw);
                          if (raw.trim() !== '' && Number.isFinite(parsed) && parsed > 0) {
                            const cents = toCents(parsed);
                            if (cents >= 1) updateCustomUnit(idx, { valueCents: cents });
                          }
                        }}
                        onBlur={() => commitUnitValue(idx, u.id)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') {
                            e.preventDefault();
                            commitUnitValue(idx, u.id);
                          }
                        }}
                        aria-label="换算值"
                        className="w-24 px-2 py-1 rounded input-luxe text-[#f2dfb0] font-semibold tabular-nums"
                      />
                      <span className="text-zinc-500">{room.unitPreset.baseUnitName}</span>
                      <button
                        type="button"
                        aria-label={`删除单位 ${u.name}`}
                        onClick={() => removeCustomUnit(idx)}
                        disabled={room.unitPreset.units.length <= 1}
                        className="ml-auto p-1 text-rose-400 disabled:opacity-30 cursor-pointer"
                      >
                        <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                      </button>
                    </div>
                  ))}
                </div>

                <div className="p-3 rounded-xl surface-recessed space-y-2">
                  <div className="font-medium text-[#e8cb8a]">换算预览</div>
                  <input
                    type="number"
                    aria-label="测试换算数值"
                    value={previewSampleNum}
                    onChange={(e) => setPreviewSampleNum(Number(e.target.value) || 0)}
                    className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-sm font-semibold text-zinc-100 tabular-nums"
                  />
                  <div className="text-base font-bold text-emerald-300 tabular-nums">
                    {formatRanch(toCents(previewSampleNum), room.unitPreset, {
                      showSign: true,
                    })}
                  </div>
                </div>
              </div>
            </div>
          )}
        </section>

        {/* 3. PERSISTENT HOOKS (Collapsible summary card) */}
        <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
          <button
            type="button"
            onClick={() => setOpenHooks((v) => !v)}
            className="w-full flex flex-wrap items-center justify-between gap-2 text-left cursor-pointer"
          >
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-sm font-semibold text-[#e8cb8a] flex items-center gap-1.5">
                <Link2 className="w-4 h-4" aria-hidden="true" />
                把挂管理器
              </h2>
              <span className="px-2 py-0.5 rounded-md surface-recessed text-zinc-300 tabular-nums">
                生效 {activeHookCount} 条 / 共 {room.persistentHooks.length} 条
              </span>
            </div>
            <span className="text-zinc-400 inline-flex items-center gap-1">
              {openHooks ? '收起' : '展开管理'}
              {openHooks ? (
                <ChevronUp className="w-4 h-4" aria-hidden="true" />
              ) : (
                <ChevronDown className="w-4 h-4" aria-hidden="true" />
              )}
            </span>
          </button>

          {openHooks && (
            <div className="space-y-3 pt-3 border-t border-white/[0.08]">
              <form
                onSubmit={handleAddHook}
                className="p-3 rounded-xl surface-recessed flex flex-wrap items-center gap-2"
              >
                <select
                  value={hookA}
                  onChange={(e) => {
                    setSelectedHookA(e.target.value);
                    setHookBatchFeedback(null);
                  }}
                  aria-label="把挂挑战方"
                  className="px-2.5 py-1.5 rounded-lg input-luxe"
                >
                  {room.players.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
                <span className="text-[#e8cb8a] font-bold">VS</span>
                <select
                  value={hookB}
                  onChange={(e) => setSelectedHookB(e.target.value)}
                  aria-label="把挂对手"
                  className="px-2.5 py-1.5 rounded-lg input-luxe"
                >
                  {room.players.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
                <label className="inline-flex items-center gap-1">
                  <span className="text-zinc-400">单局分值:</span>
                  <input
                    type="number"
                    min={0.01}
                    step="any"
                    value={hookStakeInput}
                    onChange={(e) =>
                      setHookStakeDraft({
                        roomId: room.id,
                        sourceStake: defaultHookStake,
                        value: e.target.value,
                      })
                    }
                    className="w-16 px-2 py-1.5 rounded-lg input-luxe text-[#f2dfb0] tabular-nums"
                  />
                </label>
                <select
                  aria-label="把挂计分指标"
                  value={hookMetric}
                  onChange={(e) => setHookMetric(e.target.value as MetricType | 'inherit')}
                  className="px-2 py-1.5 rounded-lg input-luxe"
                >
                  <option value="inherit">跟随当局限指标</option>
                  <option value="damage">固定纯伤害</option>
                  <option value="classic_composite">经典综合分</option>
                  <option value="op_score">OP综合分</option>
                </select>
                <input
                  type="text"
                  value={hookNote}
                  onChange={(e) => setHookNote(e.target.value)}
                  placeholder="备注(可选)…"
                  className="w-28 px-2 py-1.5 rounded-lg input-luxe"
                />
                <div className="w-full flex flex-wrap items-center gap-x-4 gap-y-1.5 pt-1 border-t border-white/[0.06] text-[11px]">
                  <span className="inline-flex items-center gap-1">
                    <span className="text-zinc-400">伤害比(几比几):</span>
                    <input
                      type="number"
                      min={0.1}
                      max={10}
                      step={0.1}
                      aria-label="设置伤害比A"
                      value={hookScoreRatioA}
                      onChange={(e) => setHookScoreRatioA(e.target.value)}
                      className="w-12 px-1 py-0.5 rounded input-luxe text-center text-[#f2dfb0] tabular-nums"
                    />
                    <span>:</span>
                    <input
                      type="number"
                      min={0.1}
                      max={10}
                      step={0.1}
                      aria-label="设置伤害比B"
                      value={hookScoreRatioB}
                      onChange={(e) => setHookScoreRatioB(e.target.value)}
                      className="w-12 px-1 py-0.5 rounded input-luxe text-center text-[#f2dfb0] tabular-nums"
                    />
                  </span>
                  <span className="inline-flex items-center gap-1">
                    <span className="text-zinc-400">系数比(A系数:B系数):</span>
                    <input
                      type="number"
                      min={0.1}
                      max={10}
                      step={0.1}
                      aria-label="设置系数比A"
                      value={hookPayoutRatioA}
                      onChange={(e) => setHookPayoutRatioA(e.target.value)}
                      className="w-12 px-1 py-0.5 rounded input-luxe text-center text-emerald-300 tabular-nums"
                    />
                    <span>:</span>
                    <input
                      type="number"
                      min={0.1}
                      max={10}
                      step={0.1}
                      aria-label="设置系数比B"
                      value={hookPayoutRatioB}
                      onChange={(e) => setHookPayoutRatioB(e.target.value)}
                      className="w-12 px-1 py-0.5 rounded input-luxe text-center text-emerald-300 tabular-nums"
                    />
                  </span>
                  <label
                    className="inline-flex items-center gap-1 text-sky-200/90 cursor-pointer"
                    title="勾选后按原始伤害直比，不乘个人系数"
                  >
                    <input
                      type="checkbox"
                      checked={hookIgnoreHandicap}
                      onChange={(e) => setHookIgnoreHandicap(e.target.checked)}
                    />
                    原始伤害直比(不含个人系数)
                  </label>
                  {hookA && hookB && hookStakeCents >= 1 && (() => {
                    const srA = normalizeHookRatio(Number(hookScoreRatioA));
                    const srB = normalizeHookRatio(Number(hookScoreRatioB));
                    const prA = normalizeHookRatio(Number(hookPayoutRatioA));
                    const prB = normalizeHookRatio(Number(hookPayoutRatioB));
                    const equiv =
                      srA === srB
                        ? '伤害 1:1 直比'
                        : srB > srA
                        ? `${nameOf(hookA)}需超${nameOf(hookB)}的${Math.round((srB / srA) * 100) / 100}倍才胜`
                        : `${nameOf(hookB)}需超${nameOf(hookA)}的${Math.round((srA / srB) * 100) / 100}倍才胜`;
                    return (
                      <span className="text-zinc-300">
                        ({nameOf(hookA)}×{srA} vs {nameOf(hookB)}×{srB} · {equiv} · {nameOf(hookA)}胜收{' '}
                        {formatRanch(
                          Math.round(hookStakeCents * prB),
                          room.unitPreset,
                          { withEmoji: false }
                        )}{' '}
                        / {nameOf(hookB)}胜收{' '}
                        {formatRanch(
                          Math.round(hookStakeCents * prA),
                          room.unitPreset,
                          { withEmoji: false }
                        )}
                        )
                      </span>
                    );
                  })()}
                </div>
                <button
                  type="submit"
                  disabled={
                    !hookA ||
                    !hookB ||
                    hookA === hookB ||
                    hookStakeCents < 1 ||
                    isPairAlreadyHooked
                  }
                  title={isPairAlreadyHooked ? '这对玩家已有生效把挂' : undefined}
                  className="px-3 py-1.5 rounded-lg btn-gold disabled:opacity-40 font-semibold inline-flex items-center gap-1 cursor-pointer"
                >
                  <Plus className="w-3.5 h-3.5" aria-hidden="true" />
                  {isPairAlreadyHooked ? '已绑定把挂' : '绑定把挂'}
                </button>
                <button
                  type="button"
                  onClick={handleBindAllActiveOpponents}
                  disabled={
                    !hookA ||
                    hookStakeCents < 1 ||
                    batchHookPreview.ineligibleReason !== null ||
                    batchHookPreview.newCount === 0
                  }
                  className="px-3 py-1.5 rounded-lg bg-[#d8b56c]/16 border border-[#d8b56c]/35 text-[#f2dfb0] disabled:opacity-40 font-medium inline-flex items-center gap-1 cursor-pointer"
                >
                  <Zap className="w-3.5 h-3.5" aria-hidden="true" />
                  {batchHookPreview.ineligibleReason === 'spectator'
                    ? '观战席不可挂全场'
                    : batchHookPreview.ineligibleReason === 'inactive'
                    ? '已下桌不可挂全场'
                    : batchHookPreview.eligibleCount === 4
                    ? batchHookPreview.newCount > 0
                      ? `一人挂四家 (+${batchHookPreview.newCount})`
                      : '一人挂四家 (已全挂)'
                    : batchHookPreview.eligibleCount > 0
                    ? batchHookPreview.newCount > 0
                      ? `一键挂其余在场 (+${batchHookPreview.newCount}/${batchHookPreview.eligibleCount})`
                      : `已全挂其余在场 (${batchHookPreview.eligibleCount})`
                    : '一键挂其余在场 (0)'}
                </button>
              </form>

              {hookBatchFeedback && hookBatchFeedback.roomId === room.id && (
                <div className="px-3 py-2 rounded-lg bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#e8cb8a]">
                  {hookBatchFeedback.message}
                </div>
              )}

              {room.persistentHooks.length === 0 ? (
                <div className="text-zinc-500 text-center py-2">
                  暂无长期把挂。
                </div>
              ) : (
                <div className="space-y-2">
                  {room.persistentHooks.map((h) => {
                    const hs = hookStatsById.get(h.id);
                    return (
                      <div
                        key={h.id}
                        className={`p-3 rounded-xl border flex flex-wrap items-center justify-between gap-2 ${
                          h.active
                            ? 'surface-recessed border-[#d8b56c]/30'
                            : 'surface-recessed opacity-60'
                        }`}
                      >
                        <div className="space-y-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-semibold text-zinc-100">
                              {nameOf(h.playerAId)} vs {nameOf(h.playerBId)}
                            </span>
                            {(normalizeHookRatio(h.scoreRatioA) !== 1 ||
                              normalizeHookRatio(h.scoreRatioB) !== 1) && (
                              <span className="px-1.5 py-0.2 rounded bg-[#d8b56c]/16 text-[#f2dfb0] text-[10px] font-semibold tabular-nums">
                                伤害 {formatHookRatioLabel(h.scoreRatioA, h.scoreRatioB)}
                              </span>
                            )}
                            {(normalizeHookRatio(h.payoutRatioA) !== 1 ||
                              normalizeHookRatio(h.payoutRatioB) !== 1) && (
                              <span className="px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-200 text-[10px] font-semibold tabular-nums">
                                系数比 {formatHookRatioLabel(h.payoutRatioA, h.payoutRatioB)}
                              </span>
                            )}
                            {h.ignoreHandicap && (
                              <span
                                className="px-1.5 py-0.2 rounded bg-sky-500/15 text-sky-200 text-[10px] font-semibold"
                                title="按原始伤害直比，不乘个人系数"
                              >
                                原始伤害
                              </span>
                            )}
                            <span className="text-zinc-400 tabular-nums">
                              比分 {hs ? `${hs.winsA}-${hs.winsB}` : '0-0'}
                            </span>
                            {hs && hs.roundsSettled > 0 && (
                              <AmountBadge
                                cents={hs.netAtoBCents}
                                preset={room.unitPreset}
                                displayMode={displayMode}
                              />
                            )}
                          </div>
                          <div className="flex items-center gap-2 text-zinc-400">
                            <span>单局分值：</span>
                            <input
                              type="number"
                              min={0.01}
                              step="any"
                              aria-label="编辑单局分值"
                              value={hookRowStakeDrafts[h.id] ?? String(fromCents(h.stakeCents))}
                              onChange={(e) => {
                                const raw = e.target.value;
                                setHookRowStakeDrafts((prev) => ({ ...prev, [h.id]: raw }));
                                const parsed = Number(raw);
                                if (raw.trim() !== '' && Number.isFinite(parsed) && parsed > 0) {
                                  const cents = toCents(parsed);
                                  if (cents >= 1) onUpdateHook(h.id, { stakeCents: cents });
                                }
                              }}
                              onBlur={() => commitHookRowStake(h.id)}
                              onKeyDown={(e) => {
                                if (e.key === 'Enter') {
                                  e.preventDefault();
                                  commitHookRowStake(h.id);
                                }
                              }}
                              className="w-16 px-1.5 py-0.5 rounded input-luxe text-[#e8cb8a] tabular-nums"
                            />
                            <span>
                              ({formatRanch(h.stakeCents, room.unitPreset, { withEmoji: false })})
                            </span>
                          </div>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() =>
                              onUpdateHook(h.id, { ignoreHandicap: !h.ignoreHandicap })
                            }
                            title={
                              h.ignoreHandicap
                                ? '当前按原始伤害直比，点击切换为含个人系数'
                                : '当前含个人系数，点击切换为按原始伤害直比'
                            }
                            className={`px-2 py-1 rounded-lg text-[11px] cursor-pointer ${
                              h.ignoreHandicap
                                ? 'bg-sky-500/18 border border-sky-400/35 text-sky-200'
                                : 'btn-ghost text-zinc-300'
                            }`}
                          >
                            {h.ignoreHandicap ? '切含系数' : '切原始伤害'}
                          </button>
                          {(() => {
                            const resumeBlocked =
                              !h.active &&
                              hasActiveHookForPair(
                                room.persistentHooks,
                                h.playerAId,
                                h.playerBId
                              );
                            return (
                              <button
                                type="button"
                                disabled={resumeBlocked}
                                title={
                                  resumeBlocked
                                    ? '该组玩家已有生效中的把挂，请先暂停或删除另一条'
                                    : undefined
                                }
                                onClick={() => onUpdateHook(h.id, { active: !h.active })}
                                className={`px-2.5 py-1 rounded-lg btn-ghost text-zinc-200 inline-flex items-center gap-1 ${
                                  resumeBlocked
                                    ? 'opacity-45 cursor-not-allowed'
                                    : 'cursor-pointer'
                                }`}
                              >
                                {h.active ? (
                                  <>
                                    <Pause className="w-3 h-3" aria-hidden="true" /> 暂停
                                  </>
                                ) : (
                                  <>
                                    <Play className="w-3 h-3" aria-hidden="true" /> 恢复
                                  </>
                                )}
                              </button>
                            );
                          })()}
                          <button
                            type="button"
                            aria-label="删除把挂"
                            onClick={() => onDeleteHook(h.id)}
                            className="p-1.5 rounded-lg btn-ghost hover:bg-rose-500/20 text-rose-400 cursor-pointer"
                          >
                            <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}
        </section>
      </fieldset>

      {/* 4. ROOM NAME (guarded) & LOCAL ROOM ACTIONS (always usable) */}
      <section className="rounded-2xl surface-card p-4 flex flex-wrap items-center justify-between gap-3 text-xs">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-zinc-400 font-medium">房间名:</span>
          <input
            type="text"
            disabled={isReadOnlyView}
            aria-label="当前房间名称"
            value={roomTitle}
            onChange={(e) =>
              setRoomTitleDraft({
                roomId: room.id,
                sourceName: room.name,
                value: e.target.value,
              })
            }
            className="px-3 py-1.5 rounded-lg input-luxe text-zinc-100 w-44 sm:w-56 disabled:opacity-50"
          />
          <button
            type="button"
            disabled={isReadOnlyView || !roomTitle.trim() || roomTitle.trim() === room.name}
            onClick={() => {
              onRenameRoom(roomTitle.trim());
              setRoomTitleDraft(null);
            }}
            className="px-3 py-1.5 rounded-lg btn-ghost disabled:opacity-40 text-zinc-200 cursor-pointer"
          >
            保存名称
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={onLoadDemoRoom}
            className="px-3 py-1.5 rounded-lg btn-ghost border-[#d8b56c]/35 text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
          >
            <Sparkles className="w-3.5 h-3.5" aria-hidden="true" /> 生成示例桌
          </button>
          <button
            type="button"
            disabled={rooms.length <= 1}
            title={rooms.length <= 1 ? '至少保留 1 个本地房间' : undefined}
            onClick={() => {
              if (!armDeleteRoom) {
                setArmDeleteRoom(true);
                setTimeout(() => setArmDeleteRoom(false), 3500);
                return;
              }
              setArmDeleteRoom(false);
              onDeleteRoom(room.id);
            }}
            className={`px-3 py-1.5 rounded-lg border disabled:opacity-35 cursor-pointer transition-colors ${
              armDeleteRoom
                ? 'bg-rose-500/30 border-rose-400 text-rose-100 font-semibold'
                : 'bg-rose-500/12 hover:bg-rose-500/22 border-rose-500/35 text-rose-200'
            }`}
          >
            {armDeleteRoom ? '再次点击确认删除' : '删除当前房间'}
          </button>
        </div>
      </section>

      {/* 5. SQUAD HOUSE-RULE DEFAULT PROFILES (Collapsible card outside read-only fieldset) */}
      {!autoScored &&
        houseRuleProfiles &&
        onUpsertHouseRuleProfile &&
        onDeleteHouseRuleProfile &&
        onSetDefaultHouseRuleProfile &&
        onApplyHouseRuleProfile && (
          <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
            <button
              type="button"
              onClick={() => setOpenHouseRules((v) => !v)}
              className="w-full flex flex-wrap items-center justify-between gap-2 text-left cursor-pointer"
            >
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-[#e8cb8a] flex items-center gap-1.5">
                  <Sparkles className="w-4 h-4" aria-hidden="true" />
                  车队专属家规默认值
                </h2>
                <span className="px-2 py-0.5 rounded-md surface-recessed text-zinc-300 tabular-nums">
                  {houseRuleProfiles.length} 套模板
                </span>
              </div>
              <span className="text-zinc-400 inline-flex items-center gap-1">
                {openHouseRules ? '收起' : '展开管理'}
                {openHouseRules ? (
                  <ChevronUp className="w-4 h-4" aria-hidden="true" />
                ) : (
                  <ChevronDown className="w-4 h-4" aria-hidden="true" />
                )}
              </span>
            </button>

            {openHouseRules && (
              <div className="pt-2">
                <HouseRulesSection
                  room={room}
                  profiles={houseRuleProfiles}
                  defaultProfileId={
                    defaultHouseRuleProfileId ?? houseRuleProfiles[0]?.id ?? ''
                  }
                  isReadOnlyView={isReadOnlyView}
                  onUpsertProfile={onUpsertHouseRuleProfile}
                  onDeleteProfile={onDeleteHouseRuleProfile}
                  onSetDefaultProfile={onSetDefaultHouseRuleProfile}
                  onApplyProfileToRoom={onApplyHouseRuleProfile}
                  onCreateRoomFromProfile={onCreateRoomFromProfile}
                  onUpdateRoomPenalties={onUpdateRoomPenalties}
                />
              </div>
            )}
          </section>
        )}

      {/* 5. About & Compliance Disclaimer */}
      <details className="rounded-2xl surface-card p-4 text-xs">
        <summary className="cursor-pointer select-none font-semibold text-zinc-200 flex items-center justify-between gap-2">
          <span>关于本项目与免责声明（MIT 开源 · 纯虚拟统计）</span>
          <span className="text-[11px] text-zinc-500">点击展开</span>
        </summary>
        <div className="pt-3 mt-3 border-t border-white/[0.08] space-y-2 text-zinc-400 leading-relaxed">
          <p>
            1. 本工具为基于 MIT 协议免费开源的社区软件，仅用于《英雄联盟》大乱斗伤害统计与好友间纯虚拟趣味计分，非 Riot Games 或腾讯游戏官方产品。
          </p>
          <p>
            2. 配套桌面端仅调用本机 <code>127.0.0.1</code> 只读接口（客户端本地 LCU + 官方 <code>127.0.0.1:2999</code>），零侵入、不改动客户端文件、不查陌生人战绩；因游戏版本与安全机制可能随时更新，不作绝对兼容或零风险保证，请自行评估后使用。
          </p>
          <p className="text-zinc-300">
            3. <strong>界面展示的全部数值与分值均为纯虚拟统计符号，无任何现实财产属性。请严格遵守所在地法律法规及游戏服务条款，因不当使用、恶意滥用或擅自修改分发引发的一切后果与法律责任，均由对应使用者或分发者自行承担。</strong>
          </p>
          <p>
            4. 在线房间同步为免费可选社区服务（默认活跃 14 天 / 归档 7 天自动清理），请勿在房名、昵称或备注中填写违规内容或个人敏感信息。
          </p>
          <p className="text-[11px] text-zinc-500">
            Not endorsed by Riot Games. League of Legends and Riot Games are trademarks or registered trademarks of Riot Games, Inc.{' '}
            <a
              href="https://github.com/ekko030120/hex-aram-ledger/blob/main/DISCLAIMER.md"
              target="_blank"
              rel="noopener noreferrer"
              className="text-[#e8cb8a] hover:underline ml-1"
            >
              查看完整 DISCLAIMER.md
            </a>
          </p>
        </div>
      </details>
    </div>
  );
};
