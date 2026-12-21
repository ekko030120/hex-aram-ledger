import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  Image as ImageIcon,
  Lock,
  LogOut,
  RotateCcw,
  Share2,
  ShieldCheck,
  Unlock,
  Upload,
  X,
} from 'lucide-react';
import {
  formatAmount,
  formatNumeric,
  formatRanch,
} from '../engine/currency';
import {
  exportAppStateJson,
  generateWeChatReport,
  renderSettlementCardToCanvas,
} from '../engine/export';
import {
  formatHookRatioLabel,
  normalizeHookRatio,
} from '../engine/roundEngine';
import {
  buildMidGameCheckoutPayments,
  computeRoomLedger,
  solveMinimalTransfers,
} from '../engine/settlement';
import {
  AppStateV1,
  DisplayCurrencyMode,
  Room,
  SettlementPayment,
} from '../engine/types';
import { TableStatus } from '../sync/types';
import { copyTextToClipboard } from '../utils/clipboard';
import { AmountBadge } from './AmountBadge';

interface LedgerSettlementTabProps {
  state: AppStateV1;
  room: Room;
  displayMode: DisplayCurrencyMode;
  isReadOnlyView?: boolean;
  needsPinUnlock?: boolean;
  liveRoomCode?: string;
  tableStatus?: TableStatus;
  canToggleTableSettled?: boolean;
  onToggleTableSettled?: (nextStatus: TableStatus) => Promise<void>;
  onRecordCheckout: (
    payments: SettlementPayment[],
    deactivatePlayerId?: string
  ) => void;
  onDeletePayment: (paymentId: string) => void;
  onImportJson: (rawJson: string) => { ok: boolean; error?: string };
}

export const LedgerSettlementTab: React.FC<LedgerSettlementTabProps> = ({
  state,
  room,
  displayMode,
  isReadOnlyView = false,
  needsPinUnlock = false,
  liveRoomCode,
  tableStatus,
  canToggleTableSettled = false,
  onToggleTableSettled,
  onRecordCheckout,
  onDeletePayment,
  onImportJson,
}) => {
  const ledger = useMemo(() => computeRoomLedger(room), [room]);

  const optimalPlan = useMemo(() => {
    if (ledger.unsettledZeroSumCents !== 0) {
      return {
        transfers: [],
        algorithm: 'exact_bitmask_dp' as const,
        nonZeroPlayers: 0,
        zeroSumSubsetsFound: 0,
        naiveUpperBound: 0,
      };
    }
    const balanceMap: Record<string, number> = {};
    for (const p of ledger.players) {
      balanceMap[p.playerId] = p.unsettledCents;
    }
    return solveMinimalTransfers(balanceMap);
  }, [ledger]);

  const nameOf = (id: string) =>
    room.players.find((p) => p.id === id)?.name ?? id;

  const hasMidGameCheckouts = room.settlementPayments.length > 0;

  // Mid-game checkout modal state
  const [checkoutTargetId, setCheckoutTargetId] = useState<string | null>(null);
  const [checkoutProxyId, setCheckoutProxyId] = useState<string>('');
  const [checkoutDeactivate, setCheckoutDeactivate] = useState<boolean>(true);

  const checkoutPreview = useMemo(() => {
    if (!checkoutTargetId) return [];
    return buildMidGameCheckoutPayments(room, checkoutTargetId, {
      proxyPlayerId: checkoutProxyId || undefined,
    });
  }, [room, checkoutTargetId, checkoutProxyId]);

  const checkoutActiveHookCount = useMemo(() => {
    if (!checkoutTargetId) return 0;
    return room.persistentHooks.filter(
      (h) =>
        h.active &&
        (h.playerAId === checkoutTargetId || h.playerBId === checkoutTargetId)
    ).length;
  }, [room.persistentHooks, checkoutTargetId]);

  // Share / Export states
  const [copiedReport, setCopiedReport] = useState(false);
  const [copyFallbackHint, setCopyFallbackHint] = useState(false);
  const [showReportPreview, setShowReportPreview] = useState(false);
  const [showCardModal, setShowCardModal] = useState(false);
  const [cardImageUrl, setCardImageUrl] = useState<string>('');
  const [importFeedback, setImportFeedback] = useState<{
    ok: boolean;
    msg: string;
  } | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const reportText = useMemo(
    () => generateWeChatReport(room, displayMode),
    [room, displayMode]
  );

  useEffect(() => {
    if (!showCardModal || typeof document === 'undefined') return;
    const canvas = document.createElement('canvas');
    renderSettlementCardToCanvas(canvas, room, displayMode);
    const timer = setTimeout(() => {
      try {
        setCardImageUrl(canvas.toDataURL('image/png'));
      } catch {
        setCardImageUrl('');
      }
    }, 0);
    return () => clearTimeout(timer);
  }, [showCardModal, room, displayMode]);

  useEffect(() => {
    if (!checkoutTargetId && !showCardModal) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setCheckoutTargetId(null);
        setShowCardModal(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [checkoutTargetId, showCardModal]);

  const handleCopyReport = async () => {
    const ok = await copyTextToClipboard(reportText);
    if (ok) {
      setCopiedReport(true);
      setCopyFallbackHint(false);
      setTimeout(() => setCopiedReport(false), 2500);
    } else {
      setShowReportPreview(true);
      setCopyFallbackHint(true);
    }
  };

  const handleDownloadCard = () => {
    if (!cardImageUrl) return;
    const link = document.createElement('a');
    link.download = `${room.name}_结算战报_${new Date()
      .toISOString()
      .slice(0, 10)}.png`;
    link.href = cardImageUrl;
    link.click();
  };

  const handleExportJson = () => {
    const json = exportAppStateJson(state);
    const blob = new Blob([json], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `hex-aram-ledger-backup-${new Date()
      .toISOString()
      .slice(0, 10)}.json`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const handleImportFile = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const content = typeof reader.result === 'string' ? reader.result : '';
      const res = onImportJson(content);
      setImportFeedback({
        ok: res.ok,
        msg: res.ok
          ? 'JSON 备份恢复成功！所有房间与对局流水已加载。'
          : res.error || '导入失败',
      });
      setTimeout(() => setImportFeedback(null), 5000);
    };
    reader.readAsText(file);
    e.target.value = '';
  };

  const handleConfirmCheckout = () => {
    if (!checkoutTargetId || checkoutPreview.length === 0) return;
    onRecordCheckout(
      checkoutPreview,
      checkoutDeactivate ? checkoutTargetId : undefined
    );
    setCheckoutTargetId(null);
    setCheckoutProxyId('');
  };

  const [settledBusy, setSettledBusy] = useState(false);

  const readOnlyCheckoutTitle = isReadOnlyView
    ? needsPinUnlock
      ? '请先验证本桌编辑口令 PIN 后再操作'
      : tableStatus === 'settled'
      ? '本桌已清分归档（只读视图），重新开启算分后可操作'
      : '只读观战模式已锁定清分操作'
    : undefined;

  return (
    <div className="space-y-4">
      {/* Cloud table seal / archive strip (shown when settled, or when user can seal the table) */}
      {liveRoomCode && (tableStatus === 'settled' || canToggleTableSettled) && (
        <div
          className={`p-3.5 sm:p-4 rounded-2xl border flex flex-wrap items-center justify-between gap-3 text-xs ${
            tableStatus === 'settled'
              ? 'surface-hero text-[#f5efe0]'
              : 'surface-card border-emerald-400/25 text-zinc-200'
          }`}
        >
          <div className="flex flex-wrap items-center gap-2 font-medium">
            {tableStatus === 'settled' ? (
              <>
                <CheckCircle2 className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
                <span>云端桌 {liveRoomCode} 已完成清分归档（只读视图）</span>
              </>
            ) : (
              <>
                <ShieldCheck className="w-4 h-4 text-emerald-400" aria-hidden="true" />
                <span>云端桌 {liveRoomCode} · 散场清分后可点右侧归档锁定</span>
              </>
            )}
          </div>

          {canToggleTableSettled && onToggleTableSettled && (
            <button
              type="button"
              disabled={settledBusy}
              onClick={async () => {
                setSettledBusy(true);
                try {
                  await onToggleTableSettled(
                    tableStatus === 'settled' ? 'open' : 'settled'
                  );
                } finally {
                  setSettledBusy(false);
                }
              }}
              className={`px-3.5 py-1.5 rounded-lg font-semibold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 ${
                tableStatus === 'settled'
                  ? 'btn-ghost border-[#d8b56c]/35 text-[#f2dfb0]'
                  : 'btn-gold'
              }`}
            >
              {tableStatus === 'settled' ? (
                <>
                  <Unlock className="w-3.5 h-3.5" aria-hidden="true" />
                  {settledBusy ? '处理中…' : '重新开启算分'}
                </>
              ) : (
                <>
                  <Lock className="w-3.5 h-3.5" aria-hidden="true" />
                  {settledBusy ? '归档中…' : '清分归档'}
                </>
              )}
            </button>
          )}
        </div>
      )}

      {/* 1. HERO: OPTIMAL MINIMAL TRANSFERS (Answer First!) */}
      <section className="rounded-2xl surface-hero p-4 sm:p-5 space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-base font-semibold text-[#f5efe0]">
              散场清分方案
            </h2>
            <span
              className="px-2 py-0.5 rounded-full text-[11px] bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#f2dfb0] tabular-nums"
              title="已按最少步数算好：谁给谁记多少，照着做一遍就全部清零"
            >
              最少 {optimalPlan.transfers.length} 步
            </span>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={handleCopyReport}
              className="px-3 py-1.5 rounded-lg btn-ghost border-emerald-400/30 text-emerald-200 text-xs font-medium flex items-center gap-1.5 cursor-pointer"
            >
              {copiedReport ? (
                <>
                  <Check className="w-3.5 h-3.5" aria-hidden="true" /> 已复制战报
                </>
              ) : (
                <>
                  <Copy className="w-3.5 h-3.5" aria-hidden="true" /> 复制群战报
                </>
              )}
            </button>
            <button
              type="button"
              onClick={() => setShowCardModal(true)}
              className="px-3.5 py-1.5 rounded-lg btn-gold text-xs font-semibold flex items-center gap-1.5 cursor-pointer"
            >
              <ImageIcon className="w-3.5 h-3.5" aria-hidden="true" /> 生成战报图
            </button>
          </div>
        </div>

        {ledger.unsettledZeroSumCents !== 0 ? (
          <div
            role="alert"
            className="p-4 rounded-xl bg-rose-500/12 border border-rose-500/35 text-center text-xs text-rose-200 font-medium"
          >
            分数没对平（差 {ledger.unsettledZeroSumCents}），先不出清分方案，请到「对局流水」检查最近几局。
          </div>
        ) : optimalPlan.transfers.length === 0 ? (
          <div className="p-5 rounded-xl surface-recessed text-center text-xs text-emerald-300 font-medium">
            {ledger.totalRounds === 0
              ? '还没有记录对局，去「记一局」录完战绩后这里会自动算出最少步数清分方案。'
              : '全员待清积分均为 0，无需清分。'}
          </div>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5">
            {optimalPlan.transfers.map((t, idx) => (
              <div
                key={idx}
                className="p-3.5 rounded-xl surface-recessed flex items-center justify-between gap-3"
              >
                <div className="flex items-center gap-2 min-w-0">
                  <span className="w-5 h-5 rounded-full bg-[#d8b56c]/16 border border-[#d8b56c]/30 text-[#f2dfb0] text-[11px] font-semibold flex items-center justify-center shrink-0 tabular-nums">
                    {idx + 1}
                  </span>
                  <span className="font-semibold text-rose-300 truncate text-sm">
                    {nameOf(t.fromPlayerId)}
                  </span>
                  <ArrowRight className="w-3.5 h-3.5 text-zinc-500 shrink-0" aria-hidden="true" />
                  <span className="font-semibold text-emerald-300 truncate text-sm">
                    {nameOf(t.toPlayerId)}
                  </span>
                </div>
                <div className="text-right shrink-0">
                  <div className="text-sm font-semibold text-[#e8cb8a] tabular-nums">
                    {formatRanch(t.amountCents, room.unitPreset, { withEmoji: false })}
                  </div>
                  <div className="text-[11px] text-zinc-400 tabular-nums">
                    {formatNumeric(t.amountCents)} {room.unitPreset.baseUnitName}
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}

        {/* Quiet 3-stat summary footer */}
        <div className="pt-2.5 border-t border-white/[0.07] flex flex-wrap items-center justify-between gap-2 text-xs text-zinc-400 tabular-nums">
          <div className="flex flex-wrap items-center gap-4">
            <span>
              共 <strong className="text-zinc-200">{ledger.totalRounds}</strong> 局
              {ledger.voidedRounds > 0 ? ` (流局 ${ledger.voidedRounds})` : ''}
            </span>
          </div>
          <span
            className={
              ledger.gameNetZeroSumCents === 0 && ledger.unsettledZeroSumCents === 0
                ? 'text-emerald-400 inline-flex items-center gap-1'
                : 'text-rose-400 inline-flex items-center gap-1'
            }
          >
            <ShieldCheck className="w-3.5 h-3.5" aria-hidden="true" />
            {ledger.gameNetZeroSumCents === 0 && ledger.unsettledZeroSumCents === 0
              ? '分数已对平'
              : `分数差 ${ledger.unsettledZeroSumCents}，请核对`}
          </span>
        </div>
      </section>

      {/* 2. LEADERBOARD & MID-GAME CHECKOUT */}
      <section className="rounded-2xl surface-card p-4 sm:p-5 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-semibold text-[#f5efe0]">全员战绩排行</h2>
          {!isReadOnlyView && (
            <span className="text-[11px] text-zinc-500">
              有人先走？点他那行的「提前清分」
            </span>
          )}
        </div>

        {/* Mobile cards */}
        <div className="sm:hidden space-y-2">
          {ledger.players.map((p, idx) => {
            const settledNet = p.settledOutCents - p.settledInCents;
            return (
              <div
                key={p.playerId}
                className="p-3 rounded-xl surface-recessed space-y-2 text-xs"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0">
                    <span className="w-5 h-5 rounded-full bg-white/[0.06] text-zinc-300 text-[11px] font-semibold flex items-center justify-center shrink-0 tabular-nums">
                      {idx + 1}
                    </span>
                    <span
                      className="w-2.5 h-2.5 rounded-full shrink-0"
                      style={{ backgroundColor: p.avatarColor }}
                    />
                    <span className="font-semibold text-zinc-100 truncate">{p.name}</span>
                    {!p.active && (
                      <span className="px-1.5 py-0.2 rounded text-[10px] bg-[#d8b56c]/14 text-[#f2dfb0] shrink-0">
                        已下桌
                      </span>
                    )}
                  </div>
                  <AmountBadge
                    cents={p.gameNetCents}
                    preset={room.unitPreset}
                    displayMode={displayMode}
                    className="text-sm shrink-0"
                  />
                </div>

                {hasMidGameCheckouts && (
                  <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] pt-1 border-t border-white/[0.06] text-zinc-400">
                    <span className="tabular-nums">
                      已清分：
                      {settledNet === 0
                        ? '-'
                        : formatAmount(settledNet, room.unitPreset, displayMode, {
                            showSign: true,
                            withEmoji: false,
                          })}
                    </span>
                    <span className="inline-flex items-center gap-1">
                      待清：
                      {p.unsettledCents === 0 ? (
                        <span className="text-emerald-300 font-medium">已清零</span>
                      ) : (
                        <AmountBadge
                          cents={p.unsettledCents}
                          preset={room.unitPreset}
                          displayMode={displayMode}
                        />
                      )}
                    </span>
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-400">
                  <span className="tabular-nums">
                    {p.roundsPlayed}局 · 第一{p.firstPlaceCount}次 · 垫底{p.lastPlaceCount}次
                    {p.avgDamage > 0 ? ` · 场均${p.avgDamage.toLocaleString()}` : ''}
                  </span>
                  {p.unsettledCents !== 0 && (
                    <button
                      type="button"
                      disabled={isReadOnlyView}
                      title={readOnlyCheckoutTitle}
                      onClick={() => {
                        setCheckoutTargetId(p.playerId);
                        setCheckoutProxyId('');
                        setCheckoutDeactivate(true);
                      }}
                      className="px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/30 text-[#f2dfb0] disabled:opacity-40 inline-flex items-center gap-1 cursor-pointer"
                    >
                      <LogOut className="w-3 h-3" aria-hidden="true" />
                      提前清分
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>

        {/* Desktop table */}
        <div className="hidden sm:block overflow-x-auto">
          <table className="w-full text-left border-collapse text-xs">
            <thead>
              <tr className="border-b border-white/[0.08] text-zinc-400">
                <th className="py-2 pr-2 font-medium">排名 / 玩家</th>
                <th className="py-2 px-2 text-right font-medium">牧场总积分</th>
                {hasMidGameCheckouts && (
                  <>
                    <th className="py-2 px-2 text-right font-medium">已清分</th>
                    <th className="py-2 px-2 text-right font-medium">当前待清</th>
                  </>
                )}
                <th className="py-2 px-2 text-right font-medium">局数 / 第一 / 垫底</th>
                <th className="py-2 px-2 text-right font-medium">场均伤害</th>
                <th className="py-2 pl-2 text-right font-medium">中途下桌</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-white/[0.06]">
              {ledger.players.map((p, idx) => {
                const settledNet = p.settledOutCents - p.settledInCents;
                return (
                  <tr key={p.playerId} className="hover:bg-white/[0.025]">
                    <td className="py-2.5 pr-2 whitespace-nowrap">
                      <div className="flex items-center gap-2">
                        <span className="w-5 text-zinc-500 font-semibold tabular-nums">
                          #{idx + 1}
                        </span>
                        <span
                          className="w-2.5 h-2.5 rounded-full shrink-0"
                          style={{ backgroundColor: p.avatarColor }}
                        />
                        <span className="font-semibold text-zinc-100">{p.name}</span>
                        {p.role === 'spectator' && (
                          <span className="px-1.5 py-0.2 rounded text-[10px] bg-white/[0.06] text-zinc-400">
                            观战
                          </span>
                        )}
                        {!p.active && (
                          <span className="px-1.5 py-0.2 rounded text-[10px] bg-[#d8b56c]/14 text-[#f2dfb0]">
                            已下桌
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="py-2.5 px-2 text-right text-sm whitespace-nowrap">
                      <AmountBadge
                        cents={p.gameNetCents}
                        preset={room.unitPreset}
                        displayMode={displayMode}
                      />
                    </td>
                    {hasMidGameCheckouts && (
                      <>
                        <td className="py-2.5 px-2 text-right text-zinc-400 tabular-nums whitespace-nowrap">
                          {settledNet === 0
                            ? '-'
                            : formatAmount(settledNet, room.unitPreset, displayMode, {
                                showSign: true,
                                withEmoji: false,
                              })}
                        </td>
                        <td className="py-2.5 px-2 text-right whitespace-nowrap">
                          {p.unsettledCents === 0 ? (
                            <span className="text-emerald-300 text-[11px]">已清零</span>
                          ) : (
                            <AmountBadge
                              cents={p.unsettledCents}
                              preset={room.unitPreset}
                              displayMode={displayMode}
                            />
                          )}
                        </td>
                      </>
                    )}
                    <td className="py-2.5 px-2 text-right text-zinc-300 tabular-nums whitespace-nowrap">
                      {p.roundsPlayed} / {p.firstPlaceCount} / {p.lastPlaceCount}
                    </td>
                    <td className="py-2.5 px-2 text-right text-zinc-300 tabular-nums">
                      {p.avgDamage > 0 ? p.avgDamage.toLocaleString() : '-'}
                    </td>
                    <td className="py-2.5 pl-2 text-right whitespace-nowrap">
                      {p.unsettledCents !== 0 ? (
                        <button
                          type="button"
                          disabled={isReadOnlyView}
                          title={readOnlyCheckoutTitle}
                          onClick={() => {
                            setCheckoutTargetId(p.playerId);
                            setCheckoutProxyId('');
                            setCheckoutDeactivate(true);
                          }}
                          className="px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/30 text-[#f2dfb0] disabled:opacity-40 text-[11px] font-medium inline-flex items-center gap-1 cursor-pointer"
                        >
                          <LogOut className="w-3 h-3" aria-hidden="true" />
                          提前清分
                        </button>
                      ) : (
                        <span className="text-[11px] text-zinc-600">-</span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>

      {/* 3. CONDITIONAL: HOOKS SCOREBOARD & MID-GAME PAYMENTS (Only when non-empty!) */}
      {(ledger.hookStats.length > 0 || hasMidGameCheckouts) && (
        <div
          className={`grid grid-cols-1 ${
            ledger.hookStats.length > 0 && hasMidGameCheckouts ? 'lg:grid-cols-2' : ''
          } gap-4`}
        >
          {ledger.hookStats.length > 0 && (
            <section className="rounded-2xl surface-card p-4 space-y-2.5">
              <h3 className="text-sm font-semibold text-[#f5efe0]">把挂大比分</h3>
              <div className="space-y-2">
                {ledger.hookStats.map((hs) => (
                  <div
                    key={hs.hook.id}
                    className="p-2.5 rounded-xl surface-recessed flex flex-wrap items-center justify-between gap-2 text-xs"
                  >
                    <div>
                      <div className="font-semibold text-zinc-100 flex flex-wrap items-center gap-1.5">
                        <span>{nameOf(hs.hook.playerAId)}</span>
                        <span className="text-[#e8cb8a] tabular-nums">
                          {hs.winsA} - {hs.winsB}
                        </span>
                        <span>{nameOf(hs.hook.playerBId)}</span>
                        {(normalizeHookRatio(hs.hook.scoreRatioA) !== 1 ||
                          normalizeHookRatio(hs.hook.scoreRatioB) !== 1) && (
                          <span className="px-1.5 py-0.2 rounded text-[10px] bg-[#d8b56c]/16 text-[#f2dfb0] tabular-nums">
                            伤害 {formatHookRatioLabel(hs.hook.scoreRatioA, hs.hook.scoreRatioB)}
                          </span>
                        )}
                        {(normalizeHookRatio(hs.hook.payoutRatioA) !== 1 ||
                          normalizeHookRatio(hs.hook.payoutRatioB) !== 1) && (
                          <span className="px-1.5 py-0.2 rounded text-[10px] bg-emerald-500/15 text-emerald-200 tabular-nums">
                            系数比 {formatHookRatioLabel(hs.hook.payoutRatioA, hs.hook.payoutRatioB)}
                          </span>
                        )}
                        {hs.hook.ignoreHandicap && (
                          <span
                            className="px-1.5 py-0.2 rounded text-[10px] bg-sky-500/15 text-sky-200 font-semibold"
                            title="按原始伤害直比，不乘个人系数"
                          >
                            原始伤害
                          </span>
                        )}
                        {!hs.hook.active && (
                          <span className="px-1.5 py-0.2 rounded text-[10px] bg-white/[0.06] text-zinc-400">
                            已暂停
                          </span>
                        )}
                      </div>
                      <div className="text-[11px] text-zinc-500 mt-0.5">
                        单局 {formatRanch(hs.hook.stakeCents, room.unitPreset, { withEmoji: false })}
                        {hs.draws > 0 ? ` · ${hs.draws}平` : ''}
                      </div>
                    </div>
                    <AmountBadge
                      cents={hs.netAtoBCents}
                      preset={room.unitPreset}
                      displayMode={displayMode}
                    />
                  </div>
                ))}
              </div>
            </section>
          )}

          {hasMidGameCheckouts && (
            <section className="rounded-2xl surface-card p-4 space-y-2.5">
              <h3 className="text-sm font-semibold text-[#f5efe0]">
                已登记中途清分 ({room.settlementPayments.length})
              </h3>
              <div className="space-y-2">
                {room.settlementPayments.map((sp) => (
                  <div
                    key={sp.id}
                    className="p-2.5 rounded-xl surface-recessed flex items-center justify-between gap-2 text-xs"
                  >
                    <div>
                      <div className="font-medium text-zinc-200">
                        <span className="text-rose-300">{nameOf(sp.fromPlayerId)}</span> →{' '}
                        <span className="text-emerald-300">{nameOf(sp.toPlayerId)}</span>{' '}
                        <span className="text-[#e8cb8a] font-semibold ml-1 tabular-nums">
                          {formatAmount(sp.amountCents, room.unitPreset, displayMode, {
                            showSign: false,
                            withEmoji: false,
                          })}
                        </span>
                      </div>
                      <div className="text-[11px] text-zinc-500">{sp.note}</div>
                    </div>
                    {!isReadOnlyView && (
                      <button
                        type="button"
                        aria-label="撤销这步清分记录"
                        onClick={() => onDeletePayment(sp.id)}
                        className="p-1.5 rounded-lg btn-ghost hover:bg-rose-500/18 text-zinc-400 hover:text-rose-300 cursor-pointer"
                        title="撤销清分记录"
                      >
                        <RotateCcw className="w-3.5 h-3.5" aria-hidden="true" />
                      </button>
                    )}
                  </div>
                ))}
              </div>
            </section>
          )}
        </div>
      )}

      {/* 4. COLLAPSIBLE: TEXT REPORT & JSON BACKUP */}
      <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <button
            type="button"
            onClick={() => {
              setShowReportPreview((v) => !v);
              setCopyFallbackHint(false);
            }}
            className="font-medium text-zinc-300 hover:text-[#f5efe0] flex items-center gap-1.5 cursor-pointer"
          >
            <Share2 className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
            <span>{showReportPreview ? '收起文字战报预览' : '战报文字预览 / 数据备份导入'}</span>
            {showReportPreview ? (
              <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
            ) : (
              <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
            )}
          </button>

          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              onClick={handleExportJson}
              className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer"
            >
              <Download className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
              导出备份
            </button>
            <button
              type="button"
              disabled={isReadOnlyView}
              onClick={() => fileInputRef.current?.click()}
              title={
                needsPinUnlock
                  ? '请先验证编辑口令 PIN 后再导入'
                  : isReadOnlyView
                  ? '只读/归档模式不可导入覆盖'
                  : undefined
              }
              className="px-2.5 py-1 rounded-lg btn-ghost disabled:opacity-40 text-[#f2dfb0] border-[#d8b56c]/30 inline-flex items-center gap-1 cursor-pointer"
            >
              <Upload className="w-3.5 h-3.5" aria-hidden="true" />
              导入恢复
            </button>
            <input
              ref={fileInputRef}
              type="file"
              accept=".json,application/json"
              onChange={handleImportFile}
              className="hidden"
            />
          </div>
        </div>

        {copyFallbackHint && (
          <div
            role="status"
            className="px-3 py-2 rounded-lg bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#f2dfb0]"
          >
            当前浏览器限制自动复制，请长按或全选下方战报文字复制发送至开黑群。
          </div>
        )}

        {importFeedback && (
          <div
            role="status"
            className={`px-3 py-2 rounded-lg border ${
              importFeedback.ok
                ? 'bg-emerald-500/12 border-emerald-400/35 text-emerald-200'
                : 'bg-rose-500/12 border-rose-400/35 text-rose-200'
            }`}
          >
            {importFeedback.msg}
          </div>
        )}

        {showReportPreview && (
          <pre className="p-3 rounded-xl surface-recessed text-zinc-300 whitespace-pre-wrap font-mono leading-relaxed overflow-x-auto select-all">
            {reportText}
          </pre>
        )}
      </section>

      {/* MID-GAME CHECKOUT MODAL */}
      {checkoutTargetId && (
        <div
          className="fixed inset-0 z-50 bg-black/80 backdrop-blur-sm flex items-center justify-center p-3 sm:p-4 overscroll-contain"
          role="dialog"
          aria-modal="true"
          aria-label="中途下桌单人清分"
        >
          <div className="w-full max-w-md max-h-[calc(100dvh-1.5rem)] sm:max-h-[90dvh] overflow-y-auto overscroll-contain rounded-2xl surface-card border-[#d8b56c]/35 p-4 sm:p-5 space-y-4">
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-[#f5efe0]">
                提前清分 · {nameOf(checkoutTargetId)}
              </h3>
              <button
                type="button"
                aria-label="关闭清分弹窗"
                onClick={() => setCheckoutTargetId(null)}
                className="p-1.5 rounded-lg hover:bg-white/[0.08] text-zinc-400 hover:text-zinc-100 cursor-pointer"
              >
                <X className="w-5 h-5" aria-hidden="true" />
              </button>
            </div>

            <div className="space-y-2.5 text-xs">
              <label className="block space-y-1">
                <span className="text-zinc-300 font-medium">清分对象</span>
                <select
                  value={checkoutProxyId}
                  onChange={(e) => setCheckoutProxyId(e.target.value)}
                  className="w-full px-3 py-2 rounded-xl input-luxe text-zinc-100"
                >
                  <option value="">自动匹配反向积分玩家（推荐）</option>
                  {room.players
                    .filter((p) => p.id !== checkoutTargetId)
                    .sort((a, b) => Number(b.active) - Number(a.active) || a.seat - b.seat)
                    .map((p) => (
                      <option key={p.id} value={p.id}>
                        指定由「{p.name}」代结下桌
                      </option>
                    ))}
                </select>
              </label>

              <label className="flex items-start gap-2 text-zinc-300 pt-1 cursor-pointer">
                <input
                  type="checkbox"
                  checked={checkoutDeactivate}
                  onChange={(e) => setCheckoutDeactivate(e.target.checked)}
                  className="mt-0.5"
                />
                <span>
                  清分后标记为「已下桌」，后续默认不上场
                  {checkoutActiveHookCount > 0
                    ? `并暂停 ${checkoutActiveHookCount} 条把挂`
                    : ''}
                </span>
              </label>
            </div>

            <div className="p-3 rounded-xl surface-recessed space-y-1.5 text-xs">
              {checkoutPreview.length === 0 ? (
                <div className="text-emerald-300 font-medium">当前待清积分已为 0。</div>
              ) : (
                checkoutPreview.map((cp) => (
                  <div
                    key={cp.id}
                    className="flex items-center justify-between py-1 border-b border-white/[0.06] last:border-0"
                  >
                    <span>
                      <strong className="text-rose-300">{nameOf(cp.fromPlayerId)}</strong> →{' '}
                      <strong className="text-emerald-300">{nameOf(cp.toPlayerId)}</strong>
                    </span>
                    <span className="font-semibold text-[#e8cb8a] tabular-nums">
                      {formatAmount(cp.amountCents, room.unitPreset, displayMode, {
                        showSign: false,
                        withEmoji: false,
                      })}
                    </span>
                  </div>
                ))
              )}
            </div>

            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setCheckoutTargetId(null)}
                className="px-4 py-2 rounded-xl btn-ghost text-xs text-zinc-200 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={checkoutPreview.length === 0}
                onClick={handleConfirmCheckout}
                className="px-4 py-2 rounded-xl btn-gold disabled:opacity-40 text-xs font-semibold cursor-pointer"
              >
                确认清分
              </button>
            </div>
          </div>
        </div>
      )}

      {/* CANVAS SETTLEMENT CARD IMAGE MODAL */}
      {showCardModal && (
        <div
          className="fixed inset-0 z-50 bg-black/80 backdrop-blur-sm flex items-center justify-center p-3 sm:p-4 overscroll-contain"
          role="dialog"
          aria-modal="true"
          aria-label="高清结算卡片图预览"
        >
          <div className="w-full max-w-4xl max-h-[calc(100dvh-1.5rem)] sm:max-h-[90dvh] flex flex-col rounded-2xl surface-card border-[#d8b56c]/35 overflow-hidden">
            <div className="shrink-0 flex items-center justify-between px-4 py-3 border-b border-white/[0.08] bg-[#12151d]">
              <h3 className="text-sm font-semibold text-[#f5efe0]">结算战报图</h3>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={handleDownloadCard}
                  className="px-3.5 py-1.5 rounded-lg btn-gold text-xs font-semibold flex items-center gap-1.5 cursor-pointer"
                >
                  <Download className="w-3.5 h-3.5" aria-hidden="true" /> 保存图片
                </button>
                <button
                  type="button"
                  aria-label="关闭战报卡预览"
                  onClick={() => setShowCardModal(false)}
                  className="p-1.5 rounded-lg hover:bg-white/[0.08] text-zinc-400 hover:text-zinc-100 cursor-pointer"
                >
                  <X className="w-5 h-5" aria-hidden="true" />
                </button>
              </div>
            </div>
            <div className="flex-1 min-h-0 p-4 overflow-auto overscroll-contain flex flex-col items-center gap-2.5 bg-[#0a0c10]">
              {cardImageUrl ? (
                <>
                  <img
                    src={cardImageUrl}
                    alt="结算战报卡片图"
                    className="max-w-full h-auto rounded-xl border border-white/[0.08]"
                  />
                  <p className="text-[11px] text-zinc-400">
                    手机端可直接长按图片保存或转发给好友
                  </p>
                </>
              ) : (
                <div className="py-12 text-xs text-zinc-400">正在渲染高清战报图…</div>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
