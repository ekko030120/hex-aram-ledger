import React, { useMemo, useState } from 'react';
import { Dices, Shuffle } from 'lucide-react';
import { Room } from '../engine/types';

interface ToolkitTabProps {
  room: Room;
}

const FALLBACK_NAMES = ['1楼', '2楼', '3楼', '4楼', '5楼'];

function shuffled<T>(items: T[]): T[] {
  const pool = [...items];
  for (let i = pool.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [pool[i], pool[j]] = [pool[j], pool[i]];
  }
  return pool;
}

/**
 * Two small random helpers shown under 记一局 → 更多:
 * a 212 team draw and the 马喽局 pick order (each player picks the next one's champion).
 */
export const ToolkitTab: React.FC<ToolkitTabProps> = ({ room }) => {
  const activeNames = useMemo(
    () =>
      room.players
        .filter((p) => p.role === 'player' && p.active)
        .map((p) => p.name),
    [room.players]
  );
  const [drawn212, setDrawn212] = useState<{
    A: string[];
    B: string[];
    C: string[];
    rest: string[];
  } | null>(null);
  const [malouRing, setMalouRing] = useState<string[] | null>(null);

  const roll212 = () => {
    const pool = shuffled(activeNames.length >= 4 ? activeNames : FALLBACK_NAMES);
    if (pool.length === 4) {
      setDrawn212({ A: pool.slice(0, 2), B: pool.slice(2, 4), C: [], rest: [] });
    } else {
      setDrawn212({
        A: pool.slice(0, 2),
        B: pool.slice(2, 3),
        C: pool.slice(3, 5),
        rest: pool.slice(5),
      });
    }
  };

  const rollMalou = () => {
    setMalouRing(shuffled(activeNames.length >= 2 ? activeNames : FALLBACK_NAMES));
  };

  return (
    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs">
      <section className="p-3 rounded-xl bg-[#0d1016] border border-white/[0.08] space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <h3 className="font-semibold text-[#e8cb8a] flex items-center gap-1.5">
            <Shuffle className="w-3.5 h-3.5" aria-hidden="true" />
            212 抽签分队
          </h3>
          <button
            type="button"
            onClick={roll212}
            className="px-2.5 py-1 rounded-lg bg-[#d8b56c]/16 hover:bg-[#d8b56c]/24 border border-[#d8b56c]/38 text-[#f2dfb0] font-semibold cursor-pointer"
          >
            {drawn212 ? '重抽' : '随机抽签'}
          </button>
        </div>
        {drawn212 ? (
          <div className="space-y-1.5">
            <div className="grid grid-cols-3 gap-1.5">
              <div className="p-2 rounded-lg bg-[#0a0c11] border border-[#d8b56c]/35">
                <div className="text-[#e8cb8a] font-semibold">A 队</div>
                <div className="mt-0.5 text-zinc-200 break-all">{drawn212.A.join(' + ')}</div>
              </div>
              <div className="p-2 rounded-lg bg-[#0a0c11] border border-[#d8b56c]/38">
                <div className="text-[#e8cb8a] font-semibold">
                  {drawn212.B.length === 1 ? 'B 单人 ×2' : 'B 队'}
                </div>
                <div className="mt-0.5 text-zinc-200 break-all">{drawn212.B.join(' + ')}</div>
              </div>
              {drawn212.C.length > 0 && (
                <div className="p-2 rounded-lg bg-[#0a0c11] border border-purple-500/30">
                  <div className="text-purple-300 font-semibold">C 队</div>
                  <div className="mt-0.5 text-zinc-200 break-all">{drawn212.C.join(' + ')}</div>
                </div>
              )}
            </div>
            {drawn212.rest.length > 0 && (
              <div className="text-zinc-500">本局轮空：{drawn212.rest.join('、')}</div>
            )}
          </div>
        ) : (
          <p className="text-zinc-500">
            用在桌的人（{activeNames.join('、') || '默认 5 人'}）随机分成 2 + 1 + 2，中间单人算双倍。
          </p>
        )}
      </section>

      <section className="p-3 rounded-xl bg-[#0d1016] border border-white/[0.08] space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <h3 className="font-semibold text-[#f5efe0] flex items-center gap-1.5">
            <Dices className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
            马喽局顺位
          </h3>
          <button
            type="button"
            onClick={rollMalou}
            className="px-2.5 py-1 rounded-lg bg-emerald-500/20 hover:bg-emerald-500/30 border border-emerald-400/40 text-emerald-200 font-semibold cursor-pointer"
          >
            {malouRing ? '重排' : '随机排顺序'}
          </button>
        </div>
        {malouRing ? (
          <div className="flex flex-wrap items-center gap-1.5">
            {malouRing.map((name, idx) => (
              <span key={`${name}_${idx}`} className="inline-flex items-center gap-1.5">
                <span className="px-2 py-0.5 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-200 font-semibold">
                  {name}
                </span>
                <span className="text-zinc-500">给→</span>
                {idx === malouRing.length - 1 && (
                  <span className="px-2 py-0.5 rounded bg-white/[0.06] text-[#e8cb8a]">
                    {malouRing[0]}（成环）
                  </span>
                )}
              </span>
            ))}
          </div>
        ) : (
          <p className="text-zinc-500">每人给下一个人选英雄，随机排出一圈顺序。</p>
        )}
      </section>
    </div>
  );
};
