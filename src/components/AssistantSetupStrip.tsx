import { Monitor, RefreshCw } from 'lucide-react';
import { Grab2Variant, MainMode } from '../engine/types';
import {
  ASSISTANT_MODE_LABELS,
  assistantSetupToWebMainRule,
  formatFactorPct,
  formatWebMainRuleLabel,
  groupAssistantSetup,
} from '../sync/assistantSetup';
import { AssistantSetupPayload } from '../sync/types';

interface AssistantSetupStripProps {
  setup: AssistantSetupPayload;
  webMode: MainMode;
  webGrab2Variant?: Grab2Variant;
  playerCount?: number;
  canAlign: boolean;
  alignNote?: string | null;
  onAlign?: () => void;
  /** 桌面助手自动算分的桌：网页不另外计算，不用提示两边模式是否一致 */
  autoScored?: boolean;
}

/**
 * Shows, live, the mode and groups the host just picked in the desktop assistant (EXE),
 * so everybody's phone shows exactly the same 2+2+1 / 2+2 / 个人赛 / 十人 setup.
 */
export function AssistantSetupStrip({
  setup,
  webMode,
  webGrab2Variant = 'keep3_paired',
  playerCount,
  canAlign,
  alignNote,
  onAlign,
  autoScored = false,
}: AssistantSetupStripProps) {
  const sections = groupAssistantSetup(setup);
  const targetWebRule = assistantSetupToWebMainRule(setup, webMode, webGrab2Variant);
  const modeMismatch =
    targetWebRule.mode !== webMode ||
    (targetWebRule.mode === 'grab_2' && targetWebRule.grab2Variant !== webGrab2Variant);
  const modeLabel = ASSISTANT_MODE_LABELS[setup.mode] || setup.modeLabel || setup.mode;
  const setupDescLabel =
    setup.mode === 'solo' && setup.ruleLabel ? `${modeLabel}（${setup.ruleLabel}）` : modeLabel;
  const webRuleLabel = formatWebMainRuleLabel(
    { mode: webMode, grab2Variant: webGrab2Variant },
    playerCount
  );

  return (
    <section
      aria-label="电脑助手当前分组"
      className="p-3.5 rounded-2xl surface-hero border-[#d8b56c]/35 space-y-2.5 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full bg-[#d8b56c]/18 border border-[#d8b56c]/45 text-[#f5e3b3] font-semibold text-[11px]">
            <Monitor className="w-3 h-3" aria-hidden="true" />
            电脑助手 · {modeLabel}
          </span>
          {setup.mode === 'solo' && setup.ruleLabel && (
            <span className="px-2 py-0.5 rounded-full text-[11px] font-medium bg-emerald-500/15 border border-emerald-400/40 text-emerald-200">
              口径：{setup.ruleLabel}
            </span>
          )}
          {setup.mode !== 'solo' && (
            <span
              className={`px-2 py-0.5 rounded-full text-[11px] font-medium ${
                setup.groupsLocked || setup.floorOrdered
                  ? 'bg-emerald-500/15 border border-emerald-400/40 text-emerald-200'
                  : 'bg-white/[0.05] border border-white/[0.1] text-zinc-300'
              }`}
            >
              {setup.groupsLocked
                ? '已锁定分队'
                : setup.floorOrdered
                ? '已按选人楼层自动分组'
                : '待选队 / 抽签'}
            </span>
          )}
          {setup.senderName && (
            <span className="text-[11px] text-zinc-400">来自 {setup.senderName}</span>
          )}
        </div>
        <span className="text-[11px] text-zinc-400">
          计分：对英雄伤害 × 个人系数{setup.mode === '2+2+1' ? '，单人组 ×2' : ''}
        </span>
      </div>

      <div
        className={`grid gap-1.5 ${
          sections.length <= 1
            ? 'grid-cols-1'
            : sections.length === 2
            ? 'grid-cols-1 sm:grid-cols-2'
            : sections.length === 3
            ? 'grid-cols-1 sm:grid-cols-3'
            : 'grid-cols-1 sm:grid-cols-2 lg:grid-cols-4'
        }`}
      >
        {sections.map((sec) => (
          <div
            key={sec.key}
            className={`px-2.5 py-2 rounded-xl border space-y-1 ${
              sec.key === 'EXCLUDED' || sec.key === 'OUT'
                ? 'bg-[#0c0f16]/70 border-white/[0.06] text-zinc-400'
                : 'bg-[#0c0f16]/90 border-white/[0.08]'
            }`}
          >
            <div className="font-semibold text-[#e5c886]">{sec.label}</div>
            <div className="flex flex-wrap gap-1">
              {sec.players.map((p, idx) => (
                <span
                  key={`${p.name}_${idx}`}
                  className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md bg-white/[0.05] text-zinc-100"
                  title={p.gameName && p.gameName !== p.name ? `游戏ID：${p.gameName}` : undefined}
                >
                  {p.floor && p.floor >= 1 && p.floor <= 5 ? (
                    <span className="text-[10px] font-mono text-emerald-300">{p.floor}F</span>
                  ) : null}
                  {p.isHost && <span aria-label="房主">👑</span>}
                  {p.name}
                  {p.factorPct && p.factorPct !== 100 ? (
                    <span className="text-[10px] text-[#e5c886]">×{formatFactorPct(p.factorPct)}</span>
                  ) : null}
                </span>
              ))}
            </div>
          </div>
        ))}
      </div>

      {setup.hooks.length > 0 && (
        <div className="flex flex-wrap gap-1.5 text-[11px] text-zinc-300">
          {setup.hooks
            .filter((h) => h.active)
            .map((h, idx) => (
              <span
                key={`${h.playerA}_${h.playerB}_${idx}`}
                className="px-2 py-0.5 rounded-md bg-white/[0.05] border border-white/[0.08]"
              >
                {h.singleRound ? '⚔️ 单局单挑' : '⚔️ 把挂'} {h.playerA} vs {h.playerB}（{h.ratioLabel}
                {h.usePersonalFactor ? ' · 含个人系数' : ' · 原始伤害'}）
              </span>
            ))}
        </div>
      )}

      {!autoScored && (modeMismatch || canAlign || alignNote) && (
        <div className="flex flex-wrap items-center justify-between gap-2 pt-1 border-t border-white/[0.06]">
          <span className={`text-[11px] ${modeMismatch ? 'text-amber-200' : 'text-zinc-400'}`}>
            {modeMismatch
              ? `网页本局当前是「${webRuleLabel}」，和助手的「${setupDescLabel}」不一致`
              : alignNote || `网页本局按「${webRuleLabel}」计算，赛后导入会自动按以上分组`}
          </span>
          {canAlign && onAlign && (
            <button
              type="button"
              onClick={onAlign}
              className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-[#d8b56c]/18 border border-[#d8b56c]/45 text-[#f5e3b3] font-semibold hover:bg-[#d8b56c]/26 cursor-pointer"
            >
              <RefreshCw className="w-3 h-3" aria-hidden="true" />
              {setup.hooks.some((h) => h.active)
                ? '网页本局按此模式、分组与把挂'
                : '网页本局按此模式和分组'}
            </button>
          )}
        </div>
      )}
    </section>
  );
}
