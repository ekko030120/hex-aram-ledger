import React, { useState } from 'react';
import {
  BookmarkPlus,
  Check,
  Copy,
  Edit3,
  Plus,
  ShieldAlert,
  Sparkles,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { formatRanch, fromCents, toCents } from '../engine/currency';
import { buildHouseRuleProfileFromRoom } from '../engine/houseRules';
import { METRIC_META_MAP } from '../engine/scoring';
import {
  BonusFineCategory,
  DEFAULT_UNIT_PRESETS,
  HouseRuleProfile,
  HouseRuleRosterMember,
  MainMode,
  MetricType,
  RanchUnit,
  Room,
  SpecialPenaltyPreset,
  VARIANT_TAG_PRESETS,
} from '../engine/types';

interface HouseRulesSectionProps {
  room: Room;
  profiles: HouseRuleProfile[];
  defaultProfileId: string;
  isReadOnlyView?: boolean;
  onUpsertProfile: (profile: HouseRuleProfile) => void;
  onDeleteProfile: (profileId: string) => void;
  onSetDefaultProfile: (profileId: string) => void;
  onApplyProfileToRoom: (
    profileId: string,
    options?: { applyRosterIfEmpty?: boolean }
  ) => void;
  onCreateRoomFromProfile?: (name: string, profileId: string) => void;
  onUpdateRoomPenalties?: (presets: SpecialPenaltyPreset[]) => void;
}

const MAIN_MODE_LABELS: Record<MainMode, string> = {
  grab_1: '41 / 4抓1',
  grab_2: '保三 / 2抓2 / 阶梯',
  mode_212: '212楼层 / 2v2',
  custom_10p: '10人内战 / 护送王子',
  vote_culprit: '暗投战犯 / 抓卧底',
  none: '无主局(仅互动玩法)',
};

const PENALTY_CATEGORY_OPTIONS: Array<{ key: BonusFineCategory; label: string }> = [
  { key: 'banned_augment', label: '禁炸海克斯违约' },
  { key: 'hit_nexus', label: '点水晶 / 早投违约' },
  { key: 'steal_penta', label: '抢五杀扣分' },
  { key: 'dice_fine', label: '禁骰/Ban英雄扣分' },
  { key: 'first_blood', label: '一血加分' },
  { key: 'quadra_kill', label: '四杀加分' },
  { key: 'zero_death', label: '0死/超神加分' },
  { key: 'manual', label: '自定义特殊家规' },
];

export const HouseRulesSection: React.FC<HouseRulesSectionProps> = ({
  room,
  profiles,
  defaultProfileId,
  isReadOnlyView = false,
  onUpsertProfile,
  onDeleteProfile,
  onSetDefaultProfile,
  onApplyProfileToRoom,
  onCreateRoomFromProfile,
  onUpdateRoomPenalties,
}) => {
  const [editingProfile, setEditingProfile] = useState<HouseRuleProfile | null>(
    null
  );
  const [feedback, setFeedback] = useState<string | null>(null);
  const [applyRosterOpt, setApplyRosterOpt] = useState(false);
  const [armedDeleteProfileId, setArmedDeleteProfileId] = useState<string | null>(null);

  const isStrictlyEmptyRoom =
    room.rounds.length === 0 &&
    room.settlementPayments.length === 0 &&
    room.persistentHooks.length === 0;

  const showMsg = (msg: string) => {
    setFeedback(msg);
    setTimeout(() => setFeedback((cur) => (cur === msg ? null : cur)), 3200);
  };

  const handleStartNewFromCurrentRoom = () => {
    const draft = buildHouseRuleProfileFromRoom(room, {
      name: `${room.name} · 车队家规`,
      description: '从当前房间的鸡/羊/牛比例、基准分、主/互动规则与特殊扣加分保存',
      includeRoster: true,
    });
    setEditingProfile(draft);
  };

  const handleCloneProfile = (prof: HouseRuleProfile) => {
    const copy: HouseRuleProfile = {
      ...JSON.parse(JSON.stringify(prof)),
      id: `house_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
      name: `${prof.name} (副本)`,
      isBuiltin: false,
      createdAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    };
    setEditingProfile(copy);
  };

  const handleSaveEditor = (e: React.FormEvent) => {
    e.preventDefault();
    if (!editingProfile || !editingProfile.name.trim()) return;
    const saved: HouseRuleProfile = {
      ...editingProfile,
      name: editingProfile.name.trim(),
      description: editingProfile.description.trim(),
      updatedAt: new Date().toISOString(),
    };
    onUpsertProfile(saved);
    if (
      !isReadOnlyView &&
      onUpdateRoomPenalties &&
      room.houseRuleProfileId === saved.id
    ) {
      onUpdateRoomPenalties(saved.specialPenaltyPresets);
    }
    showMsg(`车队家规模板「${saved.name}」已保存！`);
    setEditingProfile(null);
  };

  const updateEditUnit = (idx: number, patch: Partial<RanchUnit>) => {
    if (!editingProfile) return;
    setEditingProfile({
      ...editingProfile,
      unitPreset: {
        ...editingProfile.unitPreset,
        id: 'custom',
        name: '自定义车队比例',
        units: editingProfile.unitPreset.units.map((u, i) =>
          i === idx ? { ...u, ...patch } : u
        ),
      },
    });
  };

  const addEditPenalty = () => {
    if (!editingProfile) return;
    const baseStake = Math.max(
      100,
      editingProfile.defaultRules.main.baseStakeCents
    );
    const nextItem: SpecialPenaltyPreset = {
      id: `sp_${Date.now()}_${Math.random().toString(36).slice(2, 5)}`,
      category: 'manual',
      label: '新特殊规则 (如: 选禁英雄让1鸡)',
      pattern: 'one_pays_others',
      amountPerPersonCents: baseStake,
      forceBottom: false,
    };
    setEditingProfile({
      ...editingProfile,
      specialPenaltyPresets: [
        ...editingProfile.specialPenaltyPresets,
        nextItem,
      ],
    });
  };

  const updateEditPenalty = (
    id: string,
    patch: Partial<SpecialPenaltyPreset>
  ) => {
    if (!editingProfile) return;
    setEditingProfile({
      ...editingProfile,
      specialPenaltyPresets: editingProfile.specialPenaltyPresets.map((p) =>
        p.id === id ? { ...p, ...patch } : p
      ),
    });
  };

  const removeEditPenalty = (id: string) => {
    if (!editingProfile) return;
    setEditingProfile({
      ...editingProfile,
      specialPenaltyPresets: editingProfile.specialPenaltyPresets.filter(
        (p) => p.id !== id
      ),
    });
  };

  const addEditRosterMember = () => {
    if (!editingProfile) return;
    const current = editingProfile.rosterDefaults ?? [];
    const nextMember: HouseRuleRosterMember = {
      name: `${current.length + 1}楼·队友`,
      role: 'player',
      handicapMultiplier: 1,
      handicapBonus: 0,
    };
    setEditingProfile({
      ...editingProfile,
      rosterDefaults: [...current, nextMember],
    });
  };

  const updateEditRosterMember = (
    idx: number,
    patch: Partial<HouseRuleRosterMember>
  ) => {
    if (!editingProfile) return;
    const current = editingProfile.rosterDefaults ?? [];
    setEditingProfile({
      ...editingProfile,
      rosterDefaults: current.map((m, i) =>
        i === idx ? { ...m, ...patch } : m
      ),
    });
  };

  const removeEditRosterMember = (idx: number) => {
    if (!editingProfile) return;
    const current = editingProfile.rosterDefaults ?? [];
    setEditingProfile({
      ...editingProfile,
      rosterDefaults: current.filter((_, i) => i !== idx),
    });
  };

  const toggleEditTag = (tag: string) => {
    if (!editingProfile) return;
    const has = editingProfile.defaultVariantTags.includes(tag);
    setEditingProfile({
      ...editingProfile,
      defaultVariantTags: has
        ? editingProfile.defaultVariantTags.filter((t) => t !== tag)
        : [...editingProfile.defaultVariantTags, tag],
    });
  };

  return (
    <section className="rounded-2xl surface-hero p-4 space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-sm font-bold text-[#e8cb8a] flex items-center gap-1.5">
            <Sparkles className="w-4 h-4" />
            0. 车队专属家规默认值（鸡/羊/牛比例 · 基准分 · 主/互动玩法 · 特殊规则模板）
          </h2>
          <p className="text-xs text-zinc-400 mt-0.5">
            把你们车队常用的牧场换算、基准分、主/互动玩法开关、常驻名单与特殊规则保存成可复用家规；新建房间默认继承，特殊规则可在算分页一键触发。
          </p>
        </div>
        <button
          type="button"
          onClick={handleStartNewFromCurrentRoom}
          className="px-3 py-1.5 rounded-lg btn-gold text-xs font-bold flex items-center gap-1.5 cursor-pointer transition-colors"
        >
          <BookmarkPlus className="w-3.5 h-3.5" />
          从当前房间保存为车队家规
        </button>
      </div>

      {feedback && (
        <div className="px-3 py-2 rounded-xl bg-emerald-500/15 border border-emerald-400/40 text-xs text-emerald-200 flex items-center gap-1.5">
          <Check className="w-3.5 h-3.5" />
          {feedback}
        </div>
      )}

      {/* Profile cards grid */}
      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
        {profiles.map((prof) => {
          const isDefault = prof.id === defaultProfileId;
          const isApplied = room.houseRuleProfileId === prof.id;
          const unitSummary = [...prof.unitPreset.units]
            .sort((a, b) => a.valueCents - b.valueCents)
            .map((u) => `1${u.name}=${fromCents(u.valueCents)}`)
            .join(' / ');
          const sidePots: string[] = [];
          if (prof.defaultRules.niuniu.enabled) sidePots.push('伤害凑十');
          if (prof.defaultRules.jinhua.enabled) sidePots.push('末三位比拼');
          if (prof.defaultRules.damageDiff.enabled) sidePots.push('伤害差额');
          if (prof.defaultRules.winLoss.enabled) {
            sidePots.push(`输局×${prof.defaultRules.winLoss.lossMultiplier}`);
          }

          return (
            <div
              key={prof.id}
              className={`p-3.5 rounded-xl border flex flex-col justify-between gap-3 transition-all ${
                isDefault
                  ? 'bg-[#d8b56c]/16 border-[#d8b56c]/38'
                  : 'surface-recessed hover:border-white/[0.12]'
              }`}
            >
              <div className="space-y-2">
                <div className="flex items-start justify-between gap-2">
                  <div className="text-xs font-bold text-zinc-100 leading-snug">
                    {prof.name}
                  </div>
                  <div className="flex items-center gap-1 shrink-0">
                    {isDefault && (
                      <span className="px-1.5 py-0.5 rounded-full text-[10px] font-semibold bg-[#d8b56c]/16 text-[#f2dfb0] border border-[#d8b56c]/38">
                        默认新建
                      </span>
                    )}
                    {isApplied && (
                      <span className="px-1.5 py-0.5 rounded-full text-[10px] font-semibold bg-emerald-500/20 text-emerald-300 border border-emerald-500/30">
                        当前桌
                      </span>
                    )}
                  </div>
                </div>

                {prof.description && (
                  <p className="text-[11px] text-zinc-400 leading-relaxed">
                    {prof.description}
                  </p>
                )}

                <div className="space-y-1 text-[11px] text-zinc-300 pt-1 border-t border-white/[0.08]">
                  <div>
                    <span className="text-zinc-500">牧场比例：</span>
                    <span className="text-[#f2dfb0] font-medium">{unitSummary}</span>
                  </div>
                  <div>
                    <span className="text-zinc-500">主局 & 基准分：</span>
                    <span>
                      {MAIN_MODE_LABELS[prof.defaultRules.main.mode]} ·{' '}
                      <strong className="text-[#e8cb8a]">
                        {formatRanch(
                          prof.defaultRules.main.baseStakeCents,
                          prof.unitPreset
                        )}
                      </strong>{' '}
                      ({fromCents(prof.defaultRules.main.baseStakeCents)})
                    </span>
                  </div>
                  <div>
                    <span className="text-zinc-500">计分与互动：</span>
                    <span>
                      {METRIC_META_MAP[prof.defaultRules.metric.metricType]?.label}
                      {sidePots.length > 0 ? ` · ${sidePots.join(' / ')}` : ''}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1 pt-0.5">
                    <span className="text-zinc-500">特殊规则：</span>
                    <span className="px-1.5 py-0.2 rounded bg-rose-500/15 text-rose-300 border border-rose-500/30">
                      {prof.specialPenaltyPresets.length} 条预设
                    </span>
                    {prof.rosterDefaults && prof.rosterDefaults.length > 0 && (
                      <span className="px-1.5 py-0.2 rounded bg-[#d8b56c]/14 text-[#e8cb8a] border border-[#d8b56c]/35">
                        {prof.rosterDefaults.length}人默认名单
                      </span>
                    )}
                  </div>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-1.5 pt-2 border-t border-white/[0.08] text-[11px]">
                <button
                  type="button"
                  disabled={isReadOnlyView}
                  onClick={() => {
                    onApplyProfileToRoom(prof.id, {
                      applyRosterIfEmpty: isStrictlyEmptyRoom && applyRosterOpt,
                    });
                    showMsg(
                      `已将家规「${prof.name}」应用到当前房间（历史局快照不受影响）！`
                    );
                  }}
                  title={
                    isReadOnlyView
                      ? '只读观战模式已锁定房间配置修改'
                      : undefined
                  }
                  className="px-2.5 py-1 rounded-lg bg-emerald-500/20 hover:bg-emerald-500/30 disabled:opacity-40 border border-emerald-500/40 text-emerald-200 font-semibold cursor-pointer"
                >
                  应用到本桌
                </button>

                {onCreateRoomFromProfile && (
                  <button
                    type="button"
                    onClick={() => {
                      onCreateRoomFromProfile(
                        `${prof.name.slice(0, 12)} #${new Date().getMonth() + 1}/${new Date().getDate()}`,
                        prof.id
                      );
                      showMsg(`已按「${prof.name}」新建开黑房间！`);
                    }}
                    className="px-2 py-1 rounded-lg bg-[#d8b56c]/14 hover:bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#e8cb8a] cursor-pointer"
                  >
                    以此开新桌
                  </button>
                )}

                {!isDefault && (
                  <button
                    type="button"
                    onClick={() => {
                      onSetDefaultProfile(prof.id);
                      showMsg(`已将「${prof.name}」设为车队默认新建家规！`);
                    }}
                    className="px-2 py-1 rounded-lg btn-ghost text-[#f2dfb0] flex items-center gap-0.5 cursor-pointer"
                    title="设为新建房间默认模板"
                  >
                    <Star className="w-3 h-3" /> 设为默认
                  </button>
                )}

                <button
                  type="button"
                  aria-label={`编辑家规 ${prof.name}`}
                  onClick={() =>
                    setEditingProfile(JSON.parse(JSON.stringify(prof)))
                  }
                  className="p-1 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
                  title="编辑家规"
                >
                  <Edit3 className="w-3 h-3" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  aria-label={`复制家规 ${prof.name}`}
                  onClick={() => handleCloneProfile(prof)}
                  className="p-1 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
                  title="复制家规"
                >
                  <Copy className="w-3 h-3" aria-hidden="true" />
                </button>
                {profiles.length > 1 && (
                  <button
                    type="button"
                    aria-label={
                      armedDeleteProfileId === prof.id
                        ? `确认删除家规 ${prof.name}`
                        : `删除家规 ${prof.name}`
                    }
                    onClick={() => {
                      if (armedDeleteProfileId !== prof.id) {
                        setArmedDeleteProfileId(prof.id);
                        setTimeout(
                          () =>
                            setArmedDeleteProfileId((cur) =>
                              cur === prof.id ? null : cur
                            ),
                          3500
                        );
                        return;
                      }
                      setArmedDeleteProfileId(null);
                      onDeleteProfile(prof.id);
                      showMsg(`已删除家规模板「${prof.name}」。`);
                    }}
                    className={`px-1.5 py-1 rounded-lg border cursor-pointer ml-auto transition-colors ${
                      armedDeleteProfileId === prof.id
                        ? 'bg-rose-500/25 border-rose-400/50 text-rose-100 font-semibold'
                        : 'btn-ghost hover:bg-rose-500/18 hover:border-rose-400/35 text-rose-400'
                    }`}
                    title="删除家规"
                  >
                    {armedDeleteProfileId === prof.id ? (
                      '确认?'
                    ) : (
                      <Trash2 className="w-3 h-3" aria-hidden="true" />
                    )}
                  </button>
                )}
              </div>
            </div>
          );
        })}
      </div>

      {isStrictlyEmptyRoom && !isReadOnlyView && (
        <label className="inline-flex items-center gap-1.5 text-[11px] text-zinc-400 cursor-pointer">
          <input
            type="checkbox"
            checked={applyRosterOpt}
            onChange={(e) => setApplyRosterOpt(e.target.checked)}
          />
          当前为空房间（0局流水且无把挂/清分记录），应用家规时同时覆盖为家规里的车队常驻成员名单
        </label>
      )}

      {/* Inline Profile Editor */}
      {editingProfile && (
        <form
          onSubmit={handleSaveEditor}
          className="p-4 rounded-xl bg-[#0a0c11]/95 border border-[#d8b56c]/38 space-y-4 text-xs"
        >
          <div className="flex items-center justify-between border-b border-white/[0.08] pb-2">
            <span className="font-bold text-[#e8cb8a] text-sm">
              编辑车队专属家规模板
            </span>
            <button
              type="button"
              aria-label="关闭家规编辑器"
              onClick={() => setEditingProfile(null)}
              className="p-1 rounded hover:bg-white/[0.06] text-zinc-400 cursor-pointer"
            >
              <X className="w-4 h-4" aria-hidden="true" />
            </button>
          </div>

          {/* Basic Info */}
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
            <label className="space-y-1">
              <span className="text-zinc-400">家规模板名称</span>
              <input
                type="text"
                required
                value={editingProfile.name}
                onChange={(e) =>
                  setEditingProfile({ ...editingProfile, name: e.target.value })
                }
                placeholder="例如：周五固定5黑车队家规"
                className="w-full px-3 py-1.5 rounded-lg input-luxe text-zinc-100"
              />
            </label>
            <label className="space-y-1">
              <span className="text-zinc-400">简介 / 圈子约定备注</span>
              <input
                type="text"
                value={editingProfile.description}
                onChange={(e) =>
                  setEditingProfile({
                    ...editingProfile,
                    description: e.target.value,
                  })
                }
                placeholder="例如：1鸡=20 / 输局翻倍 / 禁炸三禁直接垫底"
                className="w-full px-3 py-1.5 rounded-lg input-luxe text-zinc-100"
              />
            </label>
          </div>

          {/* Unit Ratios */}
          <div className="p-3 rounded-xl surface-card space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-semibold text-[#f2dfb0]">
                1. 鸡 / 羊 / 牛 牧场换算默认值
              </span>
              <div className="flex flex-wrap gap-1">
                {DEFAULT_UNIT_PRESETS.map((up) => (
                  <button
                    key={up.id}
                    type="button"
                    onClick={() =>
                      setEditingProfile({
                        ...editingProfile,
                        unitPreset: JSON.parse(JSON.stringify(up)),
                      })
                    }
                    className="px-2 py-0.5 rounded btn-ghost text-[11px] text-zinc-200 cursor-pointer"
                  >
                    {up.name.split(' ')[0]}
                  </button>
                ))}
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-zinc-400">零头单位名:</span>
              <input
                type="text"
                value={editingProfile.unitPreset.baseUnitName}
                onChange={(e) =>
                  setEditingProfile({
                    ...editingProfile,
                    unitPreset: {
                      ...editingProfile.unitPreset,
                      baseUnitName: e.target.value,
                    },
                  })
                }
                className="w-24 px-2 py-1 rounded input-luxe"
              />
              {editingProfile.unitPreset.units.map((u, idx) => (
                <div
                  key={u.id}
                  className="flex items-center gap-1 px-2 py-1 rounded-lg surface-recessed"
                >
                  <input
                    type="text"
                    value={u.emoji}
                    onChange={(e) =>
                      updateEditUnit(idx, { emoji: e.target.value })
                    }
                    className="w-8 text-center bg-[#12151f] rounded border border-white/[0.12] py-0.5"
                    aria-label="家规单位图标"
                  />
                  <input
                    type="text"
                    value={u.name}
                    onChange={(e) =>
                      updateEditUnit(idx, { name: e.target.value })
                    }
                    className="w-12 bg-[#12151f] rounded border border-white/[0.12] px-1 py-0.5"
                    aria-label="家规单位名"
                  />
                  <span className="text-zinc-500">=</span>
                  <input
                    type="number"
                    min={0.01}
                    step="any"
                    value={fromCents(u.valueCents)}
                    onChange={(e) =>
                      updateEditUnit(idx, {
                        valueCents: Math.max(1, toCents(Number(e.target.value))),
                      })
                    }
                    className="w-20 bg-[#12151f] rounded border border-white/[0.12] px-1.5 py-0.5 text-[#f2dfb0] tabular-nums"
                    aria-label="家规单位值"
                  />
                </div>
              ))}
            </div>
          </div>

          {/* Default Main Mode, Stake, Metric, Multipliers & Side Pots */}
          <div className="p-3 rounded-xl surface-card space-y-3">
            <div className="font-semibold text-[#e8cb8a]">
              2. 默认主局玩法、基准分大小与互动开关
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5">
              <label className="space-y-1">
                <span className="text-zinc-400">默认主局玩法</span>
                <select
                  value={editingProfile.defaultRules.main.mode}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        main: {
                          ...editingProfile.defaultRules.main,
                          mode: e.target.value as MainMode,
                        },
                      },
                    })
                  }
                  className="w-full px-2 py-1.5 rounded input-luxe"
                >
                  {Object.entries(MAIN_MODE_LABELS).map(([k, lbl]) => (
                    <option key={k} value={k}>
                      {lbl}
                    </option>
                  ))}
                </select>
              </label>

              <label className="space-y-1">
                <span className="text-zinc-400">
                  主局默认基准分 (≈{' '}
                  {formatRanch(
                    editingProfile.defaultRules.main.baseStakeCents,
                    editingProfile.unitPreset
                  )}
                  )
                </span>
                <input
                  type="number"
                  min={0}
                  step="any"
                  value={fromCents(
                    editingProfile.defaultRules.main.baseStakeCents
                  )}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        main: {
                          ...editingProfile.defaultRules.main,
                          baseStakeCents: Math.max(
                            0,
                            toCents(Number(e.target.value))
                          ),
                        },
                      },
                    })
                  }
                  className="w-full px-2 py-1.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                />
              </label>

              <label className="space-y-1">
                <span className="text-zinc-400">默认计分指标</span>
                <select
                  value={editingProfile.defaultRules.metric.metricType}
                  onChange={(e) => {
                    const mt = e.target.value as MetricType;
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        metric: {
                          ...editingProfile.defaultRules.metric,
                          metricType: mt,
                          rankDirection: METRIC_META_MAP[mt].defaultDirection,
                        },
                      },
                    });
                  }}
                  className="w-full px-2 py-1.5 rounded input-luxe"
                >
                  {Object.values(METRIC_META_MAP).map((m) => (
                    <option key={m.type} value={m.type}>
                      {m.label}
                    </option>
                  ))}
                </select>
              </label>

              <label className="space-y-1">
                <span className="text-zinc-400">五杀高光加分/每人</span>
                <input
                  type="number"
                  min={0}
                  step="any"
                  value={fromCents(
                    editingProfile.defaultRules.pentakill.bountyPerTeammateCents
                  )}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        pentakill: {
                          ...editingProfile.defaultRules.pentakill,
                          bountyPerTeammateCents: Math.max(
                            0,
                            toCents(Number(e.target.value))
                          ),
                        },
                      },
                    })
                  }
                  className="w-full px-2 py-1.5 rounded input-luxe text-[#f2dfb0] tabular-nums"
                />
              </label>
            </div>

            <div className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-1">
              {editingProfile.defaultRules.main.mode === 'grab_1' && (
                <label className="inline-flex items-center gap-1.5">
                  <span className="text-zinc-400">抓1分配方式:</span>
                  <select
                    value={editingProfile.defaultRules.main.grab1PayoutStyle}
                    onChange={(e) =>
                      setEditingProfile({
                        ...editingProfile,
                        defaultRules: {
                          ...editingProfile.defaultRules,
                          main: {
                            ...editingProfile.defaultRules.main,
                            grab1PayoutStyle: e.target
                              .value as HouseRuleProfile['defaultRules']['main']['grab1PayoutStyle'],
                          },
                        },
                      })
                    }
                    className="px-2 py-0.5 rounded input-luxe"
                  >
                    <option value="per_winner">每人固定1份</option>
                    <option value="pool_equal">分池平分</option>
                    <option value="pool_lucky">趣味随机分池</option>
                  </select>
                </label>
              )}

              {editingProfile.defaultRules.main.mode === 'grab_2' && (
                <label className="inline-flex items-center gap-1.5">
                  <span className="text-zinc-400">保三/抓2变体:</span>
                  <select
                    value={editingProfile.defaultRules.main.grab2Variant}
                    onChange={(e) =>
                      setEditingProfile({
                        ...editingProfile,
                        defaultRules: {
                          ...editingProfile.defaultRules,
                          main: {
                            ...editingProfile.defaultRules.main,
                            grab2Variant: e.target
                              .value as HouseRuleProfile['defaultRules']['main']['grab2Variant'],
                          },
                        },
                      })
                    }
                    className="px-2 py-0.5 rounded input-luxe"
                  >
                    <option value="keep3_paired">保三对位 (3人 1收2跑3出)</option>
                    <option value="head_tail">1收2跑3出 / 首尾对决</option>
                    <option value="winner_takes_all">首位独收 (3人即 2、3→1)</option>
                    <option value="keep3_pool_equal">分池平分</option>
                    <option value="keep3_pool_lucky">分池随机分配</option>
                    <option value="keep3_double_last">保三加重</option>
                    <option value="full_ladder">全梯度排位</option>
                  </select>
                </label>
              )}

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.pentakill.exemptFromBottom}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        pentakill: {
                          ...editingProfile.defaultRules.pentakill,
                          exemptFromBottom: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>五杀免垫底</span>
              </label>

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.pentakill.doubleMainStake}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        pentakill: {
                          ...editingProfile.defaultRules.pentakill,
                          doubleMainStake: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>五杀主局×2</span>
              </label>

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.winLoss.enabled}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        winLoss: {
                          ...editingProfile.defaultRules.winLoss,
                          enabled: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>输局倍率</span>
                <input
                  type="number"
                  min={1}
                  max={10}
                  step={0.5}
                  value={editingProfile.defaultRules.winLoss.lossMultiplier}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        winLoss: {
                          ...editingProfile.defaultRules.winLoss,
                          lossMultiplier: Math.max(
                            1,
                            Number(e.target.value) || 1
                          ),
                        },
                      },
                    })
                  }
                  className="w-12 px-1 py-0.5 rounded input-luxe tabular-nums"
                />
                ×
              </label>

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.damageGapCrit.enabled}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        damageGapCrit: {
                          ...editingProfile.defaultRules.damageGapCrit,
                          enabled: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>默认开断层暴击</span>
              </label>

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.niuniu.enabled}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        niuniu: {
                          ...editingProfile.defaultRules.niuniu,
                          enabled: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>默认开伤害凑十 (基准分:</span>
                <input
                  type="number"
                  min={0}
                  step="any"
                  value={fromCents(
                    editingProfile.defaultRules.niuniu.baseStakeCents
                  )}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        niuniu: {
                          ...editingProfile.defaultRules.niuniu,
                          baseStakeCents: Math.max(
                            0,
                            toCents(Number(e.target.value))
                          ),
                        },
                      },
                    })
                  }
                  className="w-16 px-1 py-0.5 rounded input-luxe tabular-nums"
                />
                <span>)</span>
              </label>

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.jinhua.enabled}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        jinhua: {
                          ...editingProfile.defaultRules.jinhua,
                          enabled: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>默认开末三位比拼 (基准分:</span>
                <input
                  type="number"
                  min={0}
                  step="any"
                  value={fromCents(
                    editingProfile.defaultRules.jinhua.baseStakeCents
                  )}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        jinhua: {
                          ...editingProfile.defaultRules.jinhua,
                          baseStakeCents: Math.max(
                            0,
                            toCents(Number(e.target.value))
                          ),
                        },
                      },
                    })
                  }
                  className="w-16 px-1 py-0.5 rounded input-luxe tabular-nums"
                />
                <span>)</span>
              </label>

              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingProfile.defaultRules.damageDiff.enabled}
                  onChange={(e) =>
                    setEditingProfile({
                      ...editingProfile,
                      defaultRules: {
                        ...editingProfile.defaultRules,
                        damageDiff: {
                          ...editingProfile.defaultRules.damageDiff,
                          enabled: e.target.checked,
                        },
                      },
                    })
                  }
                />
                <span>默认开伤害差额换算</span>
              </label>
            </div>

            {/* Default variant tags */}
            <div className="flex flex-wrap items-center gap-1.5 pt-2 border-t border-white/[0.08]">
              <span className="text-zinc-400">默认对局标签:</span>
              {VARIANT_TAG_PRESETS.map((tag) => {
                const active = editingProfile.defaultVariantTags.includes(tag);
                return (
                  <button
                    key={tag}
                    type="button"
                    onClick={() => toggleEditTag(tag)}
                    className={`px-2 py-0.5 rounded-full text-[11px] border cursor-pointer ${
                      active
                        ? 'bg-[#d8b56c]/14 border-[#d8b56c]/35 text-[#e8cb8a]'
                        : 'surface-recessed text-zinc-500'
                    }`}
                  >
                    {active ? '✓ ' : '+ '}
                    {tag}
                  </button>
                );
              })}
            </div>
          </div>

          {/* Special Penalty Presets */}
          <div className="p-3 rounded-xl bg-[#12151f] border border-rose-500/25 space-y-2.5">
            <div className="flex items-center justify-between">
              <span className="font-semibold text-rose-300 flex items-center gap-1">
                <ShieldAlert className="w-3.5 h-3.5" />
                3. 车队特殊规则 / 专属加扣分一键预设（算分页可直接点击触发）
              </span>
              <button
                type="button"
                onClick={addEditPenalty}
                className="px-2.5 py-1 rounded-lg bg-rose-500/20 hover:bg-rose-500/30 border border-rose-500/40 text-rose-200 flex items-center gap-1 cursor-pointer"
              >
                <Plus className="w-3 h-3" /> 添加一条特殊规则
              </button>
            </div>

            {editingProfile.specialPenaltyPresets.length === 0 ? (
              <div className="text-zinc-500 text-center py-2">
                暂无特殊规则，点击右上角添加（如：禁炸扣分、偷点水晶让2鸡、选特定英雄加分等）。
              </div>
            ) : (
              <div className="space-y-2">
                {editingProfile.specialPenaltyPresets.map((sp) => (
                  <div
                    key={sp.id}
                    className="flex flex-wrap items-center gap-2 p-2 rounded-lg surface-recessed"
                  >
                    <input
                      type="text"
                      value={sp.label}
                      onChange={(e) =>
                        updateEditPenalty(sp.id, { label: e.target.value })
                      }
                      placeholder="规则名称"
                      className="flex-1 min-w-[160px] px-2 py-1 rounded input-luxe"
                    />
                    <select
                      value={sp.category}
                      onChange={(e) =>
                        updateEditPenalty(sp.id, {
                          category: e.target.value as BonusFineCategory,
                        })
                      }
                      className="px-2 py-1 rounded input-luxe"
                    >
                      {PENALTY_CATEGORY_OPTIONS.map((opt) => (
                        <option key={opt.key} value={opt.key}>
                          {opt.label}
                        </option>
                      ))}
                    </select>
                    <select
                      value={sp.pattern}
                      onChange={(e) =>
                        updateEditPenalty(sp.id, {
                          pattern: e.target
                            .value as SpecialPenaltyPreset['pattern'],
                        })
                      }
                      className="px-2 py-1 rounded input-luxe"
                    >
                      <option value="one_pays_others">1人让其余所有人</option>
                      <option value="others_pay_one">其余所有人给1人加分</option>
                      <option value="direct">定向单笔 A→B</option>
                    </select>
                    <input
                      type="number"
                      min={0}
                      step="any"
                      value={fromCents(sp.amountPerPersonCents)}
                      onChange={(e) =>
                        updateEditPenalty(sp.id, {
                          amountPerPersonCents: Math.max(
                            0,
                            toCents(Number(e.target.value))
                          ),
                        })
                      }
                      className="w-20 px-2 py-1 rounded input-luxe text-[#f2dfb0] tabular-nums"
                      aria-label="特殊规则每人分值"
                    />
                    <span className="text-zinc-500">/人</span>
                    <label className="inline-flex items-center gap-1 text-[11px] text-rose-300 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={Boolean(sp.forceBottom)}
                        onChange={(e) =>
                          updateEditPenalty(sp.id, {
                            forceBottom: e.target.checked,
                          })
                        }
                      />
                      同步强制垫底
                    </label>
                    <button
                      type="button"
                      aria-label={`删除规则 ${sp.label}`}
                      onClick={() => removeEditPenalty(sp.id)}
                      className="p-1 text-rose-400 hover:bg-rose-500/20 rounded cursor-pointer"
                    >
                      <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Optional Default Squad Roster */}
          <div className="p-3 rounded-xl surface-card space-y-2">
            <div className="flex items-center justify-between">
              <span className="font-semibold text-emerald-300">
                4. 可选：车队常驻固定名单（按此家规开新桌时自动填入）
              </span>
              <button
                type="button"
                onClick={addEditRosterMember}
                className="px-2 py-1 rounded btn-ghost text-emerald-200 flex items-center gap-1 cursor-pointer"
              >
                <Plus className="w-3 h-3" /> 添加常驻队友
              </button>
            </div>
            {(editingProfile.rosterDefaults ?? []).length > 0 && (
              <div className="flex flex-wrap gap-2">
                {(editingProfile.rosterDefaults ?? []).map((m, idx) => (
                  <div
                    key={idx}
                    className="flex items-center gap-1.5 px-2 py-1 rounded-lg surface-recessed"
                  >
                    <input
                      type="text"
                      value={m.name}
                      onChange={(e) =>
                        updateEditRosterMember(idx, { name: e.target.value })
                      }
                      className="w-24 px-1.5 py-0.5 rounded input-luxe"
                    />
                    <select
                      value={m.role}
                      onChange={(e) =>
                        updateEditRosterMember(idx, {
                          role: e.target.value as 'player' | 'spectator',
                        })
                      }
                      className="px-1 py-0.5 rounded input-luxe text-[11px]"
                    >
                      <option value="player">上场</option>
                      <option value="spectator">观战</option>
                    </select>
                    <button
                      type="button"
                      aria-label={`移除常驻队友 ${m.name}`}
                      onClick={() => removeEditRosterMember(idx)}
                      className="text-rose-400 hover:text-rose-300 cursor-pointer"
                    >
                      <X className="w-3 h-3" aria-hidden="true" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="flex items-center justify-end gap-2 pt-2 border-t border-white/[0.08]">
            <button
              type="button"
              onClick={() => setEditingProfile(null)}
              className="px-3.5 py-1.5 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={!editingProfile.name.trim()}
              className="px-4 py-1.5 rounded-lg btn-gold disabled:opacity-40 font-bold cursor-pointer"
            >
              保存车队家规模板
            </button>
          </div>
        </form>
      )}
    </section>
  );
};
