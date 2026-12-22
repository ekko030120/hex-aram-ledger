import React from 'react';
import { BookOpen, ShieldAlert, Zap } from 'lucide-react';
import { RuleDocItem, RULES_ENCYCLOPEDIA } from '../engine/rulesData';
import {
  BANNED_HEXTECH_AUGMENTS,
  DEFAULT_UNIT_PRESETS,
} from '../engine/types';

type RulePatch = NonNullable<RuleDocItem['quickApply']>['patch'];

interface RulesEncyclopediaTabProps {
  isReadOnlyView?: boolean;
  /** 只看说明：看分的朋友改不了规则；助手自动算分的桌，在网页改规则也不起作用 */
  guideOnly?: boolean;
  onQuickApplyRule: (patch: RulePatch) => void;
}

interface GuideCard {
  key: string;
  title: string;
  lines: string[];
  example?: string;
  note?: string;
  /** Quick-apply buttons, reusing the patches kept in rulesData by rule id. */
  actions: Array<{ ruleId: string; label: string }>;
}

const GUIDE_CARDS: GuideCard[] = [
  {
    key: 'grab1',
    title: '4抓1（垫底让分）',
    lines: ['每局伤害最低的人，给其他人各记 1 份。', '3~5 人都能玩。'],
    example: '5 人、每份 1 鸡：垫底记出 4 鸡，其余 4 人各加 1 鸡。',
    actions: [{ ruleId: 'main_grab1', label: '套用 4抓1' }],
  },
  {
    key: '212',
    title: '212 分队',
    lines: [
      '按选人界面：1、2 楼一队，3 楼单人一队（分数 ×2），4、5 楼一队。',
      '三队比分，最低队给最高队记分，中间队不输不赢。4 人时就是 2v2。',
    ],
    example: '每队 2 鸡：1、2 楼最高、3 楼最低 → 3 楼记出 2 鸡，1、2 楼各加 1 鸡。',
    actions: [{ ruleId: 'main_212', label: '套用 212' }],
  },
  {
    key: 'hooks',
    title: '把挂 / 单挑',
    lines: [
      '两个人约好每局单独比伤害，低的给高的记 1 份；一个人可以同时挂好几家。',
      '主局作废（流局）时，把挂照样算。',
    ],
    note: '在「记一局」点「把挂 / 单挑」临时加，或在「设置 → 把挂管理器」长期绑定。',
    actions: [],
  },
  {
    key: 'digits',
    title: '凑十 / 末三位（数字小游戏）',
    lines: [
      '不看伤害高低，只看伤害数字，可以和主玩法一起开。',
      '凑十：用伤害的 5 位数字凑 10 的倍数，组合越少见倍数越高（比如 21111 是 15 倍）。',
      '末三位：比伤害最后三位，三个一样（如 888）最大，其次三连号、两个一样。',
    ],
    actions: [
      { ruleId: 'side_niuniu', label: '开启凑十' },
      { ruleId: 'side_jinhua', label: '开启末三位' },
    ],
  },
];

function findRulePatch(ruleId: string): RulePatch | undefined {
  return RULES_ENCYCLOPEDIA.find((r) => r.id === ruleId)?.quickApply?.patch;
}

export const RulesEncyclopediaTab: React.FC<RulesEncyclopediaTabProps> = ({
  isReadOnlyView = false,
  guideOnly = false,
  onQuickApplyRule,
}) => {
  const renderApplyButton = (ruleId: string, label: string) => {
    const patch = guideOnly ? undefined : findRulePatch(ruleId);
    if (!patch) return null;
    return (
      <button
        key={ruleId}
        type="button"
        disabled={isReadOnlyView}
        title={isReadOnlyView ? '只读/归档模式下不可修改房间规则' : undefined}
        onClick={() => onQuickApplyRule(patch)}
        className="px-3 py-1 rounded-lg bg-[#d8b56c]/16 hover:bg-[#d8b56c]/24 disabled:opacity-40 border border-[#d8b56c]/38 text-[#f2dfb0] text-xs font-semibold inline-flex items-center gap-1 cursor-pointer"
      >
        <Zap className="w-3.5 h-3.5" aria-hidden="true" />
        {label}
      </button>
    );
  };

  return (
    <div className="space-y-4">
      <section className="rounded-2xl surface-hero p-4 sm:p-5 space-y-1.5">
        <h2 className="text-sm sm:text-base font-semibold text-[#f5efe0] flex items-center gap-1.5">
          <BookOpen className="w-4 h-4 text-[#e8cb8a]" aria-hidden="true" />
          玩法说明
        </h2>
        <p className="text-xs text-zinc-400 leading-relaxed">
          最常用的几种玩法。
          {!guideOnly
            ? '点「套用」会把当前桌改成这个玩法，并跳到「记一局」。'
            : isReadOnlyView
            ? ''
            : '换玩法、加把挂都在桌面助手里点，网页会自动跟着更新；凑十、末三位要改用网页手记才能算。'}
        </p>
      </section>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
        {GUIDE_CARDS.map((card) => (
          <article
            key={card.key}
            className="rounded-2xl surface-card p-4 flex flex-col justify-between gap-3 text-xs"
          >
            <div className="space-y-2">
              <h3 className="text-sm font-semibold text-[#f2dfb0]">{card.title}</h3>
              <ul className="space-y-1 text-zinc-300 list-disc pl-4">
                {card.lines.map((line) => (
                  <li key={line} className="leading-relaxed">
                    {line}
                  </li>
                ))}
              </ul>
              {card.example && (
                <div className="p-2.5 rounded-xl surface-recessed text-[11px] text-[#f2dfb0]">
                  例：{card.example}
                </div>
              )}
              {card.note && !guideOnly && (
                <p className="text-[11px] text-zinc-500">{card.note}</p>
              )}
            </div>
            {card.actions.length > 0 && !guideOnly && (
              <div className="flex flex-wrap gap-1.5 pt-2 border-t border-white/[0.08]">
                {card.actions.map((a) => renderApplyButton(a.ruleId, a.label))}
              </div>
            )}
          </article>
        ))}
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-3">
        {/* 禁炸 list */}
        <section className="rounded-2xl surface-card border-rose-500/25 p-4 space-y-2.5 text-xs">
          <h2 className="text-sm font-semibold text-rose-200 flex items-center gap-1.5">
            <ShieldAlert className="w-4 h-4 text-rose-400" aria-hidden="true" />
            禁炸局：约定不选这 {BANNED_HEXTECH_AUGMENTS.length} 个海克斯
          </h2>
          <div className="space-y-1.5">
            {BANNED_HEXTECH_AUGMENTS.map((aug) => (
              <div
                key={aug.id}
                className="px-3 py-2 rounded-xl surface-recessed border-rose-500/20 flex items-start justify-between gap-2"
              >
                <div>
                  <div className="font-semibold text-rose-200">{aug.cnName}</div>
                  <div className="text-[11px] text-zinc-400 mt-0.5">{aug.reason}</div>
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
          <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
            <span className="text-zinc-400">选了的人：可以判垫底、给队友扣分，或本局作废。</span>
            {renderApplyButton('bounty_banned_augments', '给当前桌标记禁炸局')}
          </div>
        </section>

        {/* 鸡 / 羊 / 牛 conversion */}
        <section className="rounded-2xl surface-card p-4 space-y-2.5 text-xs">
          <h2 className="text-sm font-semibold text-[#f5efe0]">鸡 / 羊 / 牛 换算</h2>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            {DEFAULT_UNIT_PRESETS.map((p) => (
              <div key={p.id} className="px-3 py-2 rounded-xl surface-recessed">
                <div className="font-semibold text-zinc-100">{p.name}</div>
                <div className="text-[11px] text-[#e8cb8a] mt-0.5 tabular-nums">
                  {[...p.units]
                    .sort((a, b) => a.valueCents - b.valueCents)
                    .map((u) => `1${u.name}=${u.valueCents / 100}`)
                    .join(' · ')}
                </div>
              </div>
            ))}
          </div>
          {!guideOnly && (
            <p className="text-[11px] text-zinc-500">
              在「设置 → 房间与玩家」里可以改换算，也能选只显示积分数字。
            </p>
          )}
        </section>
      </div>
    </div>
  );
};
