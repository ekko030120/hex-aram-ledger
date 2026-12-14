import React, { useMemo, useState } from 'react';
import { BookOpen, Search, ShieldAlert, Zap } from 'lucide-react';
import {
  RULE_DIMENSIONS,
  RuleDocItem,
  RULES_ENCYCLOPEDIA,
} from '../engine/rulesData';
import {
  BANNED_HEXTECH_AUGMENTS,
  DEFAULT_UNIT_PRESETS,
} from '../engine/types';

interface RulesEncyclopediaTabProps {
  isReadOnlyView?: boolean;
  onQuickApplyRule: (patch: NonNullable<RuleDocItem['quickApply']>['patch']) => void;
}

export const RulesEncyclopediaTab: React.FC<RulesEncyclopediaTabProps> = ({
  isReadOnlyView = false,
  onQuickApplyRule,
}) => {
  const [selectedDim, setSelectedDim] = useState<
    RuleDocItem['dimension'] | 'all'
  >('all');
  const [query, setQuery] = useState('');

  const filteredRules = useMemo(() => {
    const q = query.trim().toLowerCase();
    return RULES_ENCYCLOPEDIA.filter((item) => {
      if (selectedDim !== 'all' && item.dimension !== selectedDim) return false;
      if (!q) return true;
      const haystack = [
        item.title,
        item.summary,
        ...item.aliases,
        ...item.details,
        ...item.tags,
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [selectedDim, query]);

  return (
    <div className="space-y-5">
      {/* HERO REFERENCE STRIP: Ranch units + 3 Banned Hextech Augments */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {/* 鸡/羊/牛/馒头速查卡 */}
        <section className="rounded-2xl surface-hero p-5 space-y-3">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-[#f5efe0]">
              鸡 / 羊 / 牛 / 馒头 牧场单位速查表
            </h2>
            <span className="text-[11px] px-2.5 py-0.5 rounded-full bg-[#d8b56c]/16 border border-[#d8b56c]/35 text-[#f2dfb0]">
              实证口径
            </span>
          </div>
          <div className="grid grid-cols-2 gap-2.5 text-xs">
            {DEFAULT_UNIT_PRESETS.map((p) => (
              <div
                key={p.id}
                className="p-3 rounded-xl surface-recessed"
              >
                <div className="font-semibold text-zinc-100">{p.name}</div>
                <div className="text-[11px] text-[#e8cb8a] mt-1 tabular-nums">
                  {[...p.units]
                    .sort((a, b) => a.valueCents - b.valueCents)
                    .map((u) => `1${u.name}=${u.valueCents / 100}`)
                    .join(' · ')}
                </div>
              </div>
            ))}
          </div>
          <p className="text-[11px] text-zinc-400 leading-relaxed">
            注：主播大桌（炫神/龙神牧场）实证为 <strong className="text-[#f2dfb0]">1鸡=100、1羊=1,000、1牛=10,000</strong>，馒头指基础筹码零头；亲友局可在顶部或「房间配置」中任意缩放或自定义名称。
          </p>
        </section>

        {/* 海克斯“禁炸局”精确三禁红牌榜 */}
        <section className="rounded-2xl surface-card border-rose-500/25 p-5 space-y-3">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-rose-200 flex items-center gap-1.5">
              <ShieldAlert className="w-4 h-4 text-rose-400" aria-hidden="true" />
              海克斯“禁炸局”精确三禁海克斯名单
            </h2>
            <span className="text-[11px] px-2.5 py-0.5 rounded-full bg-rose-500/12 border border-rose-400/25 text-rose-200">
              违约判垫底 / 罚款 / 流局
            </span>
          </div>
          <div className="space-y-2 text-xs">
            {BANNED_HEXTECH_AUGMENTS.map((aug) => (
              <div
                key={aug.id}
                className="p-3 rounded-xl surface-recessed border-rose-500/20 flex items-start justify-between gap-2"
              >
                <div>
                  <div className="font-semibold text-rose-200">
                    {aug.cnName}{' '}
                    <span className="font-mono text-[11px] text-zinc-400 font-normal">
                      ({aug.apiName} · ID {aug.id})
                    </span>
                  </div>
                  <div className="text-[11px] text-zinc-400 mt-0.5">
                    {aug.reason}
                  </div>
                </div>
                <span
                  className={`px-2 py-0.5 rounded text-[11px] font-semibold shrink-0 ${
                    aug.tier === '棱彩'
                      ? 'bg-fuchsia-500/18 text-fuchsia-200 border border-fuchsia-400/35'
                      : aug.tier === '金色'
                      ? 'bg-[#d8b56c]/18 text-[#f2dfb0] border border-[#d8b56c]/35'
                      : 'bg-white/[0.06] text-zinc-200 border border-white/[0.12]'
                  }`}
                >
                  {aug.tier}
                </span>
              </div>
            ))}
          </div>
        </section>
      </div>

      {/* SEARCH & 6-DIMENSION FILTER */}
      <section className="rounded-2xl surface-card p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2 text-sm font-bold text-zinc-100">
            <BookOpen className="w-4 h-4 text-[#e8cb8a]" />
            海克斯大乱斗红包局 6 大正交维度玩法全集（共 {RULES_ENCYCLOPEDIA.length} 类）
          </div>
          <div className="relative w-full sm:w-72">
            <Search className="w-4 h-4 text-zinc-500 absolute left-3 top-1/2 -translate-y-1/2" />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索玩法：212 / 牛牛 / 马喽 / 护送王子..."
              className="w-full pl-9 pr-3 py-1.5 rounded-xl input-luxe text-xs text-zinc-100 focus:outline-none focus:border-[#d8b56c]/65"
            />
          </div>
        </div>

        <div className="flex flex-wrap gap-1.5">
          {RULE_DIMENSIONS.map((d) => {
            const active = selectedDim === d.key;
            return (
              <button
                key={d.key}
                type="button"
                onClick={() => setSelectedDim(d.key)}
                className={`px-3 py-1.5 rounded-xl text-xs font-medium border transition-all cursor-pointer ${
                  active
                    ? 'bg-[#d8b56c]/16 border-[#d8b56c]/38 text-[#f2dfb0]'
                    : 'surface-recessed text-zinc-400 hover:text-zinc-200'
                }`}
              >
                {d.label}
              </button>
            );
          })}
        </div>
      </section>

      {/* RULE CARDS */}
      {filteredRules.length === 0 ? (
        <div className="rounded-2xl surface-card p-8 text-center text-xs text-zinc-400 space-y-2.5">
          <div>没有找到匹配「{query.trim() || selectedDim}」的玩法说明。</div>
          <button
            type="button"
            onClick={() => {
              setQuery('');
              setSelectedDim('all');
            }}
            className="px-3 py-1 rounded-lg btn-ghost text-[#f2dfb0] cursor-pointer"
          >
            清空筛选
          </button>
        </div>
      ) : (
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
          {filteredRules.map((rule) => (
            <article
              key={rule.id}
              className="rounded-2xl surface-card hover:border-[#d8b56c]/38 transition-colors p-4 flex flex-col justify-between gap-3"
            >
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="px-2 py-0.5 rounded-md bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#e8cb8a] text-[11px] font-medium">
                    {rule.dimensionLabel}
                  </span>
                  <span className="text-[11px] text-zinc-400">
                    适用人数：{rule.playerCount}
                  </span>
                </div>

                <h3 className="text-sm sm:text-base font-bold text-[#f2dfb0]">
                  {rule.title}
                </h3>

                <p className="text-xs text-zinc-300 leading-relaxed">
                  {rule.summary}
                </p>

                <ul className="space-y-1.5 text-xs text-zinc-300/90 list-disc pl-4">
                  {rule.details.map((line, i) => (
                    <li key={i} className="leading-relaxed">
                      {line}
                    </li>
                  ))}
                </ul>

                {rule.example && (
                  <div className="p-2.5 rounded-xl surface-recessed text-[11px] text-[#f2dfb0]">
                    <strong className="text-[#e8cb8a]">实战示例：</strong>
                    {rule.example}
                  </div>
                )}
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-white/[0.08]">
                <div className="flex flex-wrap gap-1">
                  {rule.tags.map((t) => (
                    <span
                      key={t}
                      className="px-2 py-0.5 rounded-full surface-recessed text-[10px] text-zinc-400"
                    >
                      #{t}
                    </span>
                  ))}
                </div>

                {rule.quickApply && (
                  <button
                    type="button"
                    disabled={isReadOnlyView}
                    title={isReadOnlyView ? '只读/封账模式下不可修改房间规则' : undefined}
                    onClick={() => onQuickApplyRule(rule.quickApply!.patch)}
                    className="px-3 py-1 rounded-lg bg-[#d8b56c]/16 hover:bg-[#d8b56c]/24 disabled:opacity-40 border border-[#d8b56c]/38 text-[#f2dfb0] text-xs font-semibold flex items-center gap-1 cursor-pointer"
                  >
                    <Zap className="w-3.5 h-3.5" aria-hidden="true" />
                    {rule.quickApply.label}
                  </button>
                )}
              </div>
            </article>
          ))}
        </div>
      )}
    </div>
  );
};
