import React, { useMemo, useState } from 'react';
import {
  Ban,
  ChevronDown,
  ChevronUp,
  Edit3,
  RotateCcw,
  Trash2,
} from 'lucide-react';
import { formatAmount } from '../engine/currency';
import { METRIC_META_MAP } from '../engine/scoring';
import {
  DisplayCurrencyMode,
  MainMode,
  Room,
  RoundRecord,
  VoidScope,
} from '../engine/types';
import { AmountBadge } from './AmountBadge';

interface HistoryTabProps {
  room: Room;
  displayMode: DisplayCurrencyMode;
  isReadOnlyView?: boolean;
  onEditRound: (round: RoundRecord) => void;
  onSetVoidScope: (
    roundId: string,
    scope: VoidScope,
    reason?: string
  ) => void;
  onDeleteRound: (roundId: string) => void;
}

const MODE_LABELS: Record<MainMode, string> = {
  grab_1: '4抓1',
  grab_2: '保三 / 2抓2',
  mode_212: '212 / 2v2',
  custom_10p: '10人内战',
  vote_culprit: '战犯 / 卧底',
  none: '仅互动玩法',
};

export const HistoryTab: React.FC<HistoryTabProps> = ({
  room,
  displayMode,
  isReadOnlyView = false,
  onEditRound,
  onSetVoidScope,
  onDeleteRound,
}) => {
  const [filterVoid, setFilterVoid] = useState<'all' | 'valid' | 'voided'>('all');
  const [filterTag, setFilterTag] = useState<string>('all');
  const [expandedIds, setExpandedIds] = useState<Set<string>>(
    () => new Set(room.rounds.slice(-1).map((r) => r.id))
  );
  const [armedDeleteId, setArmedDeleteId] = useState<string | null>(null);

  const nameOf = (id: string) =>
    room.players.find((p) => p.id === id)?.name ?? id;

  const allTags = useMemo(() => {
    const s = new Set<string>();
    for (const r of room.rounds) {
      for (const t of r.variantTags) s.add(t);
    }
    return [...s];
  }, [room.rounds]);

  const filtered = useMemo(() => {
    return [...room.rounds]
      .reverse()
      .filter((r) => {
        if (filterVoid === 'valid' && r.voidScope === 'all') return false;
        if (filterVoid === 'voided' && r.voidScope === 'none') return false;
        if (filterTag !== 'all' && !r.variantTags.includes(filterTag)) {
          return false;
        }
        return true;
      });
  }, [room.rounds, filterVoid, filterTag]);

  const toggleExpand = (id: string) => {
    setExpandedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  return (
    <div className="space-y-3.5">
      {/* Compact filter strip */}
      <div className="rounded-2xl surface-card p-3 flex flex-wrap items-center justify-between gap-2.5 text-xs">
        <div className="flex flex-wrap items-center gap-1.5">
          {(
            [
              { k: 'all', l: `全部 (${room.rounds.length})` },
              { k: 'valid', l: '有效局' },
              { k: 'voided', l: '含流局' },
            ] as const
          ).map((o) => (
            <button
              key={o.k}
              type="button"
              onClick={() => setFilterVoid(o.k)}
              className={`px-2.5 py-1 rounded-lg border transition-colors cursor-pointer ${
                filterVoid === o.k
                  ? 'bg-[#d8b56c]/16 border-[#d8b56c]/40 text-[#f2dfb0] font-medium'
                  : 'surface-recessed text-zinc-400 hover:text-zinc-200'
              }`}
            >
              {o.l}
            </button>
          ))}
        </div>

        {allTags.length > 0 && (
          <select
            aria-label="按标签筛选"
            value={filterTag}
            onChange={(e) => setFilterTag(e.target.value)}
            className="px-2.5 py-1 rounded-lg input-luxe text-zinc-200"
          >
            <option value="all">全部标签</option>
            {allTags.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        )}
      </div>

      {/* Round list */}
      {filtered.length === 0 ? (
        <div className="rounded-2xl surface-card p-8 text-center text-xs text-zinc-400 space-y-2.5">
          <div>
            {room.rounds.length === 0
              ? '暂无对局流水，去「记一局」记录第一把吧。'
              : '当前筛选条件下没有匹配的对局记录。'}
          </div>
          {room.rounds.length > 0 && (
            <button
              type="button"
              onClick={() => {
                setFilterVoid('all');
                setFilterTag('all');
              }}
              className="px-3 py-1 rounded-lg btn-ghost text-[#f2dfb0] cursor-pointer"
            >
              重置筛选
            </button>
          )}
        </div>
      ) : (
        <div className="space-y-2.5">
          {filtered.map((r) => {
            const expanded = expandedIds.has(r.id);
            const metricLabel =
              METRIC_META_MAP[r.ruleSnapshot.metric.metricType]?.shortLabel ??
              '计分';
            const isDeleteArmed = armedDeleteId === r.id;

            return (
              <article
                key={r.id}
                className={`rounded-2xl border overflow-hidden ${
                  r.voidScope === 'all'
                    ? 'surface-recessed border-rose-500/30 opacity-80'
                    : r.voidScope === 'main_only'
                    ? 'surface-card border-[#d8b56c]/35'
                    : 'surface-card'
                }`}
              >
                <div className="p-3.5 flex flex-wrap items-center justify-between gap-2.5">
                  <button
                    type="button"
                    onClick={() => toggleExpand(r.id)}
                    className="flex flex-wrap items-center gap-1.5 text-left cursor-pointer"
                  >
                    <span className="px-2 py-0.5 rounded-md bg-[#d8b56c]/16 border border-[#d8b56c]/35 text-[#e8cb8a] font-semibold text-xs tabular-nums">
                      第 {r.roundNumber} 局
                    </span>
                    <span className="px-2 py-0.5 rounded-md bg-white/[0.06] text-zinc-200 text-xs">
                      {MODE_LABELS[r.ruleSnapshot.main.mode]}
                    </span>
                    <span className="text-xs text-zinc-400">{metricLabel}</span>
                    <span
                      className={`px-1.5 py-0.5 rounded text-[11px] font-medium ${
                        r.matchOutcome === 'win'
                          ? 'bg-emerald-500/15 text-emerald-300'
                          : r.matchOutcome === 'loss'
                          ? 'bg-rose-500/15 text-rose-300'
                          : 'bg-white/[0.06] text-zinc-300'
                      }`}
                    >
                      {r.matchOutcome === 'win'
                        ? '胜'
                        : r.matchOutcome === 'loss'
                        ? '负'
                        : '内战'}
                    </span>

                    {r.voidScope === 'all' && (
                      <span className="px-2 py-0.5 rounded-md bg-rose-500/20 text-rose-200 text-[11px] font-semibold">
                        整局流局作废
                      </span>
                    )}
                    {r.voidScope === 'main_only' && (
                      <span className="px-2 py-0.5 rounded-md bg-[#d8b56c]/16 text-[#f2dfb0] text-[11px] font-semibold">
                        主局作废·把挂照结
                      </span>
                    )}
                  </button>

                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    {!isReadOnlyView && (
                      <>
                        <button
                          type="button"
                          onClick={() => onEditRound(r)}
                          className="px-2 py-1 rounded-lg btn-ghost text-zinc-200 inline-flex items-center gap-1 cursor-pointer"
                        >
                          <Edit3 className="w-3 h-3" aria-hidden="true" /> 编辑
                        </button>
                        {r.voidScope === 'none' ? (
                          <>
                            <button
                              type="button"
                              onClick={() =>
                                onSetVoidScope(r.id, 'main_only', '主局作废(保留把挂)')
                              }
                              className="px-2 py-1 rounded-lg btn-ghost border-[#d8b56c]/30 text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
                              title="仅作废主局，把挂与互动玩法照常结算"
                            >
                              <Ban className="w-3 h-3" aria-hidden="true" /> 废主局
                            </button>
                            <button
                              type="button"
                              onClick={() =>
                                onSetVoidScope(r.id, 'all', '手动标记流局作废')
                              }
                              className="px-2 py-1 rounded-lg bg-rose-500/12 hover:bg-rose-500/22 border border-rose-500/30 text-rose-200 inline-flex items-center gap-1 cursor-pointer"
                            >
                              <Ban className="w-3 h-3" aria-hidden="true" /> 整局流局
                            </button>
                          </>
                        ) : (
                          <button
                            type="button"
                            onClick={() => onSetVoidScope(r.id, 'none', '')}
                            className="px-2 py-1 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-200 inline-flex items-center gap-1 cursor-pointer"
                          >
                            <RotateCcw className="w-3 h-3" aria-hidden="true" /> 恢复
                          </button>
                        )}
                        <button
                          type="button"
                          aria-label={isDeleteArmed ? `确认删除第 ${r.roundNumber} 局` : `删除第 ${r.roundNumber} 局`}
                          onClick={() => {
                            if (!isDeleteArmed) {
                              setArmedDeleteId(r.id);
                              setTimeout(
                                () => setArmedDeleteId((cur) => (cur === r.id ? null : cur)),
                                3500
                              );
                              return;
                            }
                            setArmedDeleteId(null);
                            onDeleteRound(r.id);
                          }}
                          className={`px-2 py-1 rounded-lg border cursor-pointer transition-colors ${
                            isDeleteArmed
                              ? 'bg-rose-500/25 border-rose-400/50 text-rose-100 font-semibold'
                              : 'btn-ghost text-zinc-400 hover:text-rose-300'
                          }`}
                          title="删除对局"
                        >
                          {isDeleteArmed ? (
                            '确认删除?'
                          ) : (
                            <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                          )}
                        </button>
                      </>
                    )}
                    <button
                      type="button"
                      aria-label={expanded ? '收起本局明细' : '展开本局明细'}
                      onClick={() => toggleExpand(r.id)}
                      className="p-1.5 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
                    >
                      {expanded ? (
                        <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
                      ) : (
                        <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
                      )}
                    </button>
                  </div>
                </div>

                {r.note && (
                  <div className="px-3.5 pb-2 text-xs text-zinc-400">
                    备注：{r.note}
                  </div>
                )}

                {!expanded && (
                  <div className="px-3.5 pb-3 flex flex-wrap gap-1.5 text-xs">
                    {r.result.playerBreakdowns.map((b) => (
                      <span
                        key={b.playerId}
                        className="px-2 py-0.5 rounded-md surface-recessed"
                      >
                        <span className="text-zinc-300 mr-1">{nameOf(b.playerId)}</span>
                        <AmountBadge
                          cents={b.totalCents}
                          preset={room.unitPreset}
                          displayMode={displayMode}
                        />
                      </span>
                    ))}
                  </div>
                )}

                {expanded && (
                  <div className="px-3.5 pb-3.5 pt-2.5 border-t border-white/[0.08] space-y-2.5 text-xs">
                    {r.result.luckySplits.length > 0 && (
                      <div className="p-2 rounded-lg bg-rose-500/10 border border-rose-500/25 flex flex-wrap gap-1.5">
                        <span className="font-semibold text-rose-200">随机分池：</span>
                        {r.result.luckySplits.flatMap((ls, li) =>
                          ls.shares.map((sh) => (
                            <span key={`${li}_${sh.receiverId}`} className="text-zinc-200">
                              {nameOf(sh.receiverId)}{' '}
                              {formatAmount(sh.amountCents, room.unitPreset, displayMode, {
                                showSign: false,
                                withEmoji: false,
                              })}
                            </span>
                          ))
                        )}
                      </div>
                    )}

                    {r.result.team212Summary && r.result.team212Summary.length > 0 && (() => {
                      const outPlayers = r.playerStats.filter((s) => s.team212 === 'OUT');
                      return (
                        <div className="p-2 rounded-lg bg-white/[0.04] border border-white/[0.08] flex flex-wrap items-center gap-2 text-[11px]">
                          <span className="font-semibold text-zinc-300">
                            {r.result.team212Summary.length === 2 ? '2+2 分队总分：' : '212 分队总分：'}
                          </span>
                          {r.result.team212Summary.map((t, ti) => (
                            <span
                              key={t.team}
                              className={`px-2 py-0.5 rounded tabular-nums ${
                                ti === 0
                                  ? 'bg-emerald-500/15 text-emerald-200'
                                  : ti === r.result.team212Summary!.length - 1
                                  ? 'bg-rose-500/15 text-rose-200'
                                  : 'bg-white/[0.05] text-zinc-300'
                              }`}
                            >
                              {t.team}队{t.isSolo ? '(×2)' : ''} ({t.playerIds.map(nameOf).join('+')}) = {t.teamScore.toLocaleString()}
                            </span>
                          ))}
                          {outPlayers.length > 0 && (
                            <span className="px-2 py-0.5 rounded bg-amber-500/12 border border-dashed border-amber-400/35 text-amber-200">
                              场外把挂位：{outPlayers.map((op) => nameOf(op.playerId)).join('、')}
                            </span>
                          )}
                        </div>
                      );
                    })()}

                    {r.result.persistentHookResults.length > 0 && (
                      <div className="p-2 rounded-lg bg-[#d8b56c]/10 border border-[#d8b56c]/25 space-y-1">
                        <div className="font-semibold text-[#f2dfb0]">本局把挂明细</div>
                        {r.result.persistentHookResults.map((hr) => (
                          <div
                            key={hr.hookId}
                            className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-200"
                          >
                            <span>
                              {nameOf(hr.playerAId)} vs {nameOf(hr.playerBId)} ·{' '}
                              <strong className="text-emerald-300">
                                {hr.winnerId === 'draw' ? '平局' : `${nameOf(hr.winnerId)} 胜`}
                              </strong>
                              {hr.formulaNote && (
                                <span className="text-zinc-400 ml-1.5">({hr.formulaNote})</span>
                              )}
                            </span>
                            {hr.settled && (
                              <span className="text-[#f2dfb0] tabular-nums">
                                {formatAmount(
                                  hr.payoutCents ?? hr.stakeCents,
                                  room.unitPreset,
                                  displayMode,
                                  { showSign: false, withEmoji: false }
                                )}
                              </span>
                            )}
                          </div>
                        ))}
                      </div>
                    )}

                    {r.adhocHooks.length > 0 && (
                      <div className="p-2 rounded-lg bg-sky-500/10 border border-sky-500/25 space-y-1">
                        <div className="font-semibold text-sky-200">本局临挂明细</div>
                        {r.adhocHooks.map((ah) => {
                          const srA = ah.scoreRatioA ?? 1;
                          const srB = ah.scoreRatioB ?? 1;
                          const prA = ah.payoutRatioA ?? 1;
                          const prB = ah.payoutRatioB ?? 1;
                          const tags: string[] = [];
                          if (ah.ignoreHandicap) tags.push('原始伤害');
                          if (srA !== 1 || srB !== 1) tags.push(`伤害比 ${srA}:${srB}`);
                          if (prA !== 1 || prB !== 1) tags.push(`系数比 ${prA}:${prB}`);
                          return (
                            <div
                              key={ah.id}
                              className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-200"
                            >
                              <span>
                                {ah.label || '临挂'} · {nameOf(ah.challengerId)} 挂{' '}
                                {ah.opponentIds.map(nameOf).join('、')}
                                {tags.length > 0 && (
                                  <span className="text-zinc-400 ml-1.5">({tags.join(' · ')})</span>
                                )}
                              </span>
                              <span className="text-sky-200 tabular-nums">
                                基准分{' '}
                                {formatAmount(ah.stakePerOpponentCents, room.unitPreset, displayMode, {
                                  showSign: false,
                                  withEmoji: false,
                                })}
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    )}

                    <div className="overflow-x-auto">
                      <table className="w-full text-left border-collapse">
                        <thead>
                          <tr className="border-b border-white/[0.08] text-zinc-400">
                            <th className="py-1.5 pr-2">玩家</th>
                            <th className="py-1.5 px-2 text-right">计分</th>
                            <th className="py-1.5 px-2 text-right">主局</th>
                            <th className="py-1.5 px-2 text-right">互动/加分</th>
                            <th className="py-1.5 pl-2 text-right">本局合计</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-white/[0.06]">
                          {r.result.playerBreakdowns.map((b) => {
                            const stat = r.playerStats.find((s) => s.playerId === b.playerId);
                            const isOutSeat =
                              r.ruleSnapshot.main.mode === 'mode_212' &&
                              stat?.team212 === 'OUT';
                            const sideTotal =
                              b.persistentHookCents +
                              b.adhocHookCents +
                              b.niuniuCents +
                              b.jinhuaCents +
                              b.damageDiffCents +
                              b.pentakillCents +
                              b.bonusFineCents +
                              b.sideBetCents;
                            return (
                              <tr key={b.playerId}>
                                <td className="py-1.5 pr-2 font-medium text-zinc-200">
                                  {isOutSeat ? (
                                    <span className="mr-1 px-1 py-0.2 rounded bg-emerald-500/18 text-emerald-200 text-[10px]">
                                      场外
                                    </span>
                                  ) : b.rank > 0 ? (
                                    `#${b.rank} `
                                  ) : (
                                    ''
                                  )}
                                  {nameOf(b.playerId)}
                                </td>
                                <td className="py-1.5 px-2 text-right text-zinc-400 tabular-nums">
                                  {b.effectiveScore.toLocaleString()}
                                </td>
                                <td className="py-1.5 px-2 text-right">
                                  <AmountBadge
                                    cents={b.mainCents}
                                    preset={room.unitPreset}
                                    displayMode={displayMode}
                                  />
                                </td>
                                <td className="py-1.5 px-2 text-right">
                                  <AmountBadge
                                    cents={sideTotal}
                                    preset={room.unitPreset}
                                    displayMode={displayMode}
                                  />
                                </td>
                                <td className="py-1.5 pl-2 text-right font-semibold">
                                  <AmountBadge
                                    cents={b.totalCents}
                                    preset={room.unitPreset}
                                    displayMode={displayMode}
                                  />
                                </td>
                              </tr>
                            );
                          })}
                        </tbody>
                      </table>
                    </div>
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}
    </div>
  );
};
