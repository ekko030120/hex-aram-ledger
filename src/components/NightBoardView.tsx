import React, { useCallback, useState } from 'react';
import { ArrowRight, Check, Copy, Image as ImageIcon, Monitor } from 'lucide-react';
import {
  formatNightPoints,
  nightClock,
  nightDateLabel,
  nightGroupLabel,
  nightModeLabel,
} from '../sync/nightBoard';
import { renderNightBoardCard } from '../sync/nightBoardCard';
import { NightBoard, NightBoardGame } from '../sync/types';
import { copyTextToClipboard } from '../utils/clipboard';
import { ShareCardModal } from './ShareCardModal';

function pointsTone(value: number): string {
  if (value > 0) return 'text-emerald-400';
  return value < 0 ? 'text-rose-400' : 'text-zinc-500';
}

interface NightBoardSummaryProps {
  board: NightBoard;
  /** 能改这桌的人：告诉他去哪里改 */
  canEdit?: boolean;
}

/** 桌面助手算好的今晚总分与清分步骤。网页只显示，不重算，所以和主播电脑上看到的完全一致。 */
export const NightBoardSummary: React.FC<NightBoardSummaryProps> = ({ board, canEdit = false }) => {
  const [copied, setCopied] = useState(false);
  const [showText, setShowText] = useState(false);
  const [showCard, setShowCard] = useState(false);
  const drawCard = useCallback(
    (canvas: HTMLCanvasElement) => renderNightBoardCard(canvas, board),
    [board]
  );
  const closeCard = useCallback(() => setShowCard(false), []);

  const handleCopy = async () => {
    if (await copyTextToClipboard(board.text)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 2500);
    } else {
      setShowText(true);
    }
  };

  const facts = [
    nightDateLabel(board.date),
    board.rounds > 0
      ? `${board.rounds} 局${board.remakes > 0 ? `（另有重开 ${board.remakes} 局）` : ''}`
      : board.remakes > 0
      ? `重开 ${board.remakes} 局`
      : '0 局',
    board.ruleLabel && `口径：${board.ruleLabel}`,
    nightClock(board.updatedAt) && `${nightClock(board.updatedAt)} 更新`,
  ].filter(Boolean);

  return (
    <div className="space-y-4">
      <section className="rounded-2xl surface-hero p-4 sm:p-5 space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-semibold text-[#f5efe0]">散场清分方案</h2>
              {board.rounds > 0 && board.transfers.length > 0 && (
                <span
                  className="px-2 py-0.5 rounded-full text-[11px] bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#f2dfb0] tabular-nums"
                  title="已按最少步数算好：谁给谁记多少，照着做一遍就全部清零"
                >
                  最少 {board.transfers.length} 步
                </span>
              )}
            </div>
            <p className="text-[11px] text-zinc-400 tabular-nums flex items-center gap-1.5">
              <Monitor className="w-3.5 h-3.5 shrink-0 text-emerald-300" aria-hidden="true" />
              <span>桌面助手自动算分 · {facts.join(' · ')}</span>
            </p>
          </div>
          {board.rounds > 0 && (
            <div className="flex flex-wrap items-center gap-2">
              {board.text && (
                <button
                  type="button"
                  onClick={() => void handleCopy()}
                  className="px-3 py-1.5 rounded-lg btn-ghost border-emerald-400/30 text-emerald-200 text-xs font-medium flex items-center gap-1.5 cursor-pointer"
                >
                  {copied ? (
                    <Check className="w-3.5 h-3.5" aria-hidden="true" />
                  ) : (
                    <Copy className="w-3.5 h-3.5" aria-hidden="true" />
                  )}
                  {copied ? '已复制战报' : '复制群战报'}
                </button>
              )}
              <button
                type="button"
                onClick={() => setShowCard(true)}
                className="px-3.5 py-1.5 rounded-lg btn-gold text-xs font-semibold flex items-center gap-1.5 cursor-pointer"
              >
                <ImageIcon className="w-3.5 h-3.5" aria-hidden="true" /> 生成战报图
              </button>
            </div>
          )}
        </div>

        {board.transfers.length === 0 ? (
          <div className="p-5 rounded-xl surface-recessed text-center text-xs text-emerald-300 font-medium">
            {board.rounds === 0 ? '今晚还只有重开局，打完一局就有总分。' : '大家持平，无需清分。'}
          </div>
        ) : (
          <ul className="grid grid-cols-1 md:grid-cols-2 gap-2.5">
            {board.transfers.map((t, idx) => (
              <li
                key={`${t.from}_${t.to}_${idx}`}
                className="p-3.5 rounded-xl surface-recessed flex items-center justify-between gap-3"
              >
                <div className="flex items-center gap-2 min-w-0">
                  <span className="w-5 h-5 rounded-full bg-[#d8b56c]/16 border border-[#d8b56c]/30 text-[#f2dfb0] text-[11px] font-semibold flex items-center justify-center shrink-0 tabular-nums">
                    {idx + 1}
                  </span>
                  <span className="font-semibold text-rose-300 truncate text-sm">{t.from}</span>
                  <ArrowRight className="w-3.5 h-3.5 text-zinc-500 shrink-0" aria-label="给" />
                  <span className="font-semibold text-emerald-300 truncate text-sm">{t.to}</span>
                </div>
                <span className="text-sm font-semibold text-[#e8cb8a] tabular-nums shrink-0">
                  {formatNightPoints(t.amount)} {board.unit}
                </span>
              </li>
            ))}
          </ul>
        )}

        {showText && (
          <textarea
            readOnly
            aria-label="战报文字，长按可全选复制"
            value={board.text}
            rows={8}
            className="w-full p-3 rounded-xl input-luxe text-xs text-zinc-200"
          />
        )}
      </section>

      {(board.people.length > 0 || board.hooks.length > 0) && (
        <section className="rounded-2xl surface-card p-4 sm:p-5 space-y-3">
          <h2 className="text-sm font-semibold text-[#f5efe0]">今晚总分</h2>
          {board.people.length > 0 && (
            <ol className="space-y-2">
              {board.people.map((p, idx) => (
                <li
                  key={`${p.name}_${idx}`}
                  className="px-3 py-2.5 rounded-xl surface-recessed flex items-center justify-between gap-3"
                >
                  <div className="flex items-center gap-2.5 min-w-0">
                    <span className="w-5 h-5 rounded-full bg-white/[0.06] text-zinc-300 text-[11px] font-semibold flex items-center justify-center shrink-0 tabular-nums">
                      {idx + 1}
                    </span>
                    <div className="min-w-0">
                      <div className="text-sm font-semibold text-zinc-100 truncate">{p.name}</div>
                      <div className="text-[11px] text-zinc-400 tabular-nums">
                        {p.games} 局 · 胜 {p.wins} · 垫底 {p.lasts} · 场均{' '}
                        {p.avgDamage.toLocaleString('zh-CN')}
                      </div>
                    </div>
                  </div>
                  <strong className={`text-base tabular-nums shrink-0 ${pointsTone(p.net)}`}>
                    {formatNightPoints(p.net, true)}{' '}
                    <span className="text-xs font-medium">{board.unit}</span>
                  </strong>
                </li>
              ))}
            </ol>
          )}

          {board.hooks.length > 0 && (
            <div className="pt-3 border-t border-white/[0.07] space-y-2">
              <h3 className="text-xs font-semibold text-zinc-300">把挂 / 单挑大比分</h3>
              <ul className="flex flex-wrap gap-2 text-xs tabular-nums">
                {board.hooks.map((h, idx) => (
                  <li
                    key={`${h.a}_${h.b}_${idx}`}
                    className="px-2.5 py-1.5 rounded-lg surface-recessed text-zinc-300"
                  >
                    <span className="font-medium text-zinc-100">{h.a}</span>{' '}
                    <strong className="text-[#e8cb8a]">
                      {h.winsA} : {h.winsB}
                    </strong>{' '}
                    <span className="font-medium text-zinc-100">{h.b}</span>
                    {h.draws > 0 && <span className="text-zinc-500">（平 {h.draws}）</span>}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {canEdit && (
            <p className="text-[11px] text-zinc-500">
              要改分队、记分口径、系数或每局记多少分，在桌面助手里改，这里会自动跟着更新。
            </p>
          )}
        </section>
      )}

      {showCard && (
        <ShareCardModal
          draw={drawCard}
          fileName={board.date ? `大乱斗今晚总分_${board.date}` : '大乱斗今晚总分'}
          onClose={closeCard}
        />
      )}
    </div>
  );
};

interface AutoScoreNoticeProps {
  rounds: number;
  /** true = 以桌面助手为准；false = 房主改成了网页手记 */
  autoScored: boolean;
  canEdit: boolean;
  /** 桌面自动算分时，若有未计入总分的待填入战绩，提示可在下方处理 */
  pendingCount?: number;
  onOpenLedger: () => void;
  onChangeSource: (source: 'desktop' | 'web') => void;
}

/** 「记一局」顶部的说明：桌面助手已经在算分，不用在网页上重复填。 */
export const AutoScoreNotice: React.FC<AutoScoreNoticeProps> = ({
  rounds,
  autoScored,
  canEdit,
  pendingCount = 0,
  onOpenLedger,
  onChangeSource,
}) => (
  <div
    role="note"
    className="mb-3.5 px-3.5 py-3 rounded-xl bg-emerald-500/10 border border-emerald-400/30 text-emerald-100 text-xs flex flex-wrap items-center justify-between gap-2.5"
  >
    <span className="flex items-center gap-2 min-w-0">
      <Monitor className="w-4 h-4 text-emerald-300 shrink-0" aria-hidden="true" />
      <span>
        {autoScored ? (
          pendingCount > 0 ? (
            <>
              <strong>这桌由桌面助手自动算分</strong>，另有 {pendingCount} 局未计入总分的战绩
              {canEdit ? '，可在下方填入或忽略。' : '。'}
            </>
          ) : (
            <>
              <strong>这桌由桌面助手自动算分</strong>，
              {rounds > 0 ? `今晚 ${rounds} 局都在「结算」里` : '打完一局总分就会出现在「结算」里'}
              {canEdit ? '，这里不用再填。' : '。'}
            </>
          )
        ) : (
          <>
            <strong>这桌以网页手记为准</strong>。
            {canEdit && '桌面助手仍在自动算分，随时可以改回来。'}
          </>
        )}
      </span>
    </span>
    <span className="flex flex-wrap items-center gap-1.5">
      {canEdit && (
        <button
          type="button"
          onClick={() => onChangeSource(autoScored ? 'web' : 'desktop')}
          title={
            autoScored
              ? '想用网页独有的玩法另算时选它，同桌所有人都会改看手记'
              : '同桌所有人都会改看桌面助手算好的总分'
          }
          className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
        >
          {autoScored ? '改用网页手记' : '改回桌面自动'}
        </button>
      )}
      {autoScored && (
        <button
          type="button"
          onClick={onOpenLedger}
          className="px-3 py-1 rounded-lg btn-gold font-semibold cursor-pointer"
        >
          看总分
        </button>
      )}
    </span>
  </div>
);

const NightGameCard: React.FC<{ game: NightBoardGame; unit: string; open: boolean }> = ({
  game,
  unit,
  open,
}) => {
  const title = (
    <>
      <strong className="text-sm text-zinc-100">第 {game.no} 局</strong>
      <span className="text-[11px] text-zinc-400 tabular-nums">
        {[game.time, game.remake ? '' : nightModeLabel(game.mode)].filter(Boolean).join(' · ')}
      </span>
    </>
  );
  if (game.remake) {
    return (
      <div className="px-3.5 py-3 rounded-xl surface-card flex flex-wrap items-center gap-2 opacity-70">
        {title}
        <span className="text-[11px] text-zinc-400">重开，不计分</span>
      </div>
    );
  }
  return (
    <details open={open} className="rounded-xl surface-card">
      <summary className="px-3.5 py-3 cursor-pointer flex flex-wrap items-center gap-2">
        {title}
        <span className="ml-auto text-xs font-medium text-[#f2dfb0] truncate max-w-full">
          {game.winners.length > 0 ? `🏆 ${game.winners.join(' / ')}` : '未分胜负'}
        </span>
      </summary>
      <div className="px-3.5 pb-3 space-y-2">
        <ul className="divide-y divide-white/[0.06]">
          {game.players.map((p, idx) => (
            <li
              key={`${p.name}_${idx}`}
              className="py-2 flex items-center justify-between gap-3 tabular-nums"
            >
              <div className="min-w-0">
                <div className="text-sm font-medium text-zinc-100 truncate">{p.name}</div>
                <div className="text-[11px] text-zinc-400 truncate">
                  {[nightGroupLabel(game.mode, p.group), p.champion].filter(Boolean).join(' · ')}
                </div>
              </div>
              <div className="flex items-center gap-3 sm:gap-4 shrink-0 text-right">
                <div>
                  <div className="text-xs text-zinc-200">{p.damage.toLocaleString('zh-CN')}</div>
                  {p.score !== undefined && (
                    <div className="text-[11px] text-zinc-500">
                      计 {p.score.toLocaleString('zh-CN')}
                    </div>
                  )}
                </div>
                <div className="min-w-20 sm:min-w-24">
                  <strong className={`text-sm whitespace-nowrap ${pointsTone(p.net)}`}>
                    {formatNightPoints(p.net, true)}
                  </strong>
                  {p.hook !== undefined && p.hook !== 0 && (
                    <div className="text-[11px] text-zinc-500 whitespace-nowrap">
                      含单挑 {formatNightPoints(p.hook, true)}
                    </div>
                  )}
                </div>
              </div>
            </li>
          ))}
        </ul>
        <p className="text-[11px] text-zinc-500">
          左边是对英雄伤害，右边是本局得分（{unit}）
          {game.note ? ` · ${game.note}` : ''}
        </p>
      </div>
    </details>
  );
};

/** 逐局明细，最新一局在最上面并默认展开。 */
export const NightBoardGames: React.FC<{ board: NightBoard }> = ({ board }) => {
  const games = [...board.games].reverse();
  const firstPlayed = games.find((g) => !g.remake);
  return (
    <div className="space-y-2.5">
      {games.map((g, idx) => (
        <NightGameCard
          key={`${board.date}_${g.gameId || g.no}_${idx}`}
          game={g}
          unit={board.unit}
          open={g === firstPlayed}
        />
      ))}
    </div>
  );
};
