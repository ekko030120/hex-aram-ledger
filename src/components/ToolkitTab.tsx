import React, { useMemo, useState } from 'react';
import { Dices, RefreshCw, Shuffle } from 'lucide-react';
import {
  formatNumeric,
  formatRanch,
  splitLuckyRedPacketCents,
  toCents,
} from '../engine/currency';
import { compareJinhua, evaluateJinhua } from '../engine/jinhua';
import { evaluatePlayerNiuNiu, settleNiuNiu } from '../engine/niuniu';
import {
  DEFAULT_JINHUA_MULTIPLIERS,
  DEFAULT_NIUNIU_MULTIPLIERS,
  NiuNiuDigitMode,
  NiuNiuShortPolicy,
  NiuNiuTieBreaker,
  NiuNiuTopology,
  NiuNiuZeroMode,
  Room,
} from '../engine/types';

interface ToolkitTabProps {
  room: Room;
}

export const ToolkitTab: React.FC<ToolkitTabProps> = ({ room }) => {
  // 1. NiuNiu Sandbox state
  const [niuInputs, setNiuInputs] = useState<
    Array<{ id: string; name: string; damage: number }>
  >([
    { id: 't1', name: '玩家A (21111五小四同示例)', damage: 21111 },
    { id: 't2', name: '玩家B (7位选最优示例)', damage: 1921111 },
    { id: 't3', name: '玩家C (0口径差异示例)', damage: 10231 },
    { id: 't4', name: '玩家D (4位数示例)', damage: 8520 },
    { id: 't5', name: '玩家E (五连顺/满十示例)', damage: 67890 },
  ]);
  const [digitMode, setDigitMode] = useState<NiuNiuDigitMode>('best_5');
  const [zeroMode, setZeroMode] = useState<NiuNiuZeroMode>('poker_ten');
  const [shortPolicy, setShortPolicy] = useState<NiuNiuShortPolicy>('pad_zero');
  const [tieBreaker, setTieBreaker] = useState<NiuNiuTieBreaker>('max_digit');
  const [topology, setTopology] = useState<NiuNiuTopology>('round_robin');
  const [niuBaseStake, setNiuBaseStake] = useState<number>(100);

  const niuDetails = useMemo(() => {
    return niuInputs.map((item) => ({
      item,
      evalRes: evaluatePlayerNiuNiu(item.id, item.damage, {
        digitMode,
        shortDigitPolicy: shortPolicy,
        zeroMode,
        multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
      }),
    }));
  }, [niuInputs, digitMode, shortPolicy, zeroMode]);

  const niuSettlement = useMemo(() => {
    const settled = settleNiuNiu(
      niuInputs.map((i) => ({ playerId: i.id, rawDamage: i.damage })),
      {
        enabled: true,
        baseStakeCents: toCents(niuBaseStake),
        digitMode,
        shortDigitPolicy: shortPolicy,
        zeroMode,
        tieBreaker,
        topology,
        bankerPlayerId: niuInputs[0]?.id,
        multipliers: DEFAULT_NIUNIU_MULTIPLIERS,
      }
    );
    const netById = new Map<string, number>();
    for (const i of niuInputs) netById.set(i.id, 0);
    for (const t of settled.transfers) {
      netById.set(t.fromPlayerId, (netById.get(t.fromPlayerId) ?? 0) - t.amountCents);
      netById.set(t.toPlayerId, (netById.get(t.toPlayerId) ?? 0) + t.amountCents);
    }
    return { settled, netById };
  }, [niuInputs, niuBaseStake, digitMode, shortPolicy, zeroMode, tieBreaker, topology]);

  // 2. Jinhua quick test
  const [jinhuaDamages, setJinhuaDamages] = useState<string>(
    '54888, 39890, 41229, 28331, 19472'
  );
  const jinhuaHands = useMemo(() => {
    return jinhuaDamages
      .split(/[,，\s]+/)
      .map((s) => s.trim())
      .filter(Boolean)
      .map((s, idx) =>
        evaluateJinhua(
          `玩家${idx + 1}`,
          Number(s) || 0,
          zeroMode,
          DEFAULT_JINHUA_MULTIPLIERS
        )
      )
      .sort((a, b) => compareJinhua(b, a));
  }, [jinhuaDamages, zeroMode]);

  // 3. Lucky Red Packet simulator
  const [luckyTotal, setLuckyTotal] = useState(400);
  const [luckyCount, setLuckyCount] = useState(4);
  const [luckyShares, setLuckyShares] = useState<number[]>(() =>
    splitLuckyRedPacketCents(toCents(400), 4)
  );

  // 4. Random 212 & Malou ring generator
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
  } | null>(null);
  const [malouRing, setMalouRing] = useState<string[] | null>(null);

  const roll212 = () => {
    const pool = [...(activeNames.length >= 4 ? activeNames : ['1楼', '2楼', '3楼', '4楼', '5楼'])];
    for (let i = pool.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [pool[i], pool[j]] = [pool[j], pool[i]];
    }
    if (pool.length === 4) {
      setDrawn212({ A: pool.slice(0, 2), B: pool.slice(2, 4), C: [] });
    } else {
      setDrawn212({ A: pool.slice(0, 2), B: pool.slice(2, 3), C: pool.slice(3, 5) });
    }
  };

  const rollMalou = () => {
    const pool = [...(activeNames.length >= 2 ? activeNames : ['1楼', '2楼', '3楼', '4楼', '5楼'])];
    for (let i = pool.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [pool[i], pool[j]] = [pool[j], pool[i]];
    }
    setMalouRing(pool);
  };

  return (
    <div className="space-y-5">
      {/* TOOL 1: NIUNIU CALCULATOR */}
      <section className="rounded-2xl surface-hero p-4 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-base font-semibold text-[#f5efe0]">
              5位数伤害凑十实时实验台（支持 C(n,5) 最优枚举 &amp; 21111 五小四同）
            </h2>
            <p className="text-xs text-zinc-400 mt-0.5">
              即时验证任意 4~7 位数伤害数字组合，直观对比「0=10 进位口径」与「0=0 纯数字口径」的差异。
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <select
              aria-label="伤害凑十取位模式"
              value={digitMode}
              onChange={(e) => setDigitMode(e.target.value as NiuNiuDigitMode)}
              className="px-2.5 py-1.5 rounded-lg input-luxe"
            >
              <option value="best_5">6/7位自由选最优5位 C(n,5)</option>
              <option value="last_5">固定取末5位</option>
              <option value="first_5">固定取前5位</option>
            </select>
            <select
              aria-label="伤害凑十0口径"
              value={zeroMode}
              onChange={(e) => setZeroMode(e.target.value as NiuNiuZeroMode)}
              className="px-2.5 py-1.5 rounded-lg input-luxe"
            >
              <option value="poker_ten">进位口径 (0 = 10)</option>
              <option value="pure_zero">纯数字口径 (0 = 0)</option>
            </select>
            <select
              aria-label="四位数处理规则"
              value={shortPolicy}
              onChange={(e) =>
                setShortPolicy(e.target.value as NiuNiuShortPolicy)
              }
              className="px-2.5 py-1.5 rounded-lg input-luxe"
            >
              <option value="pad_zero">4位数高位补0</option>
              <option value="no_niu">4位数判无凑十</option>
            </select>
            <select
              aria-label="平局判定规则"
              value={tieBreaker}
              onChange={(e) =>
                setTieBreaker(e.target.value as NiuNiuTieBreaker)
              }
              className="px-2.5 py-1.5 rounded-lg input-luxe"
            >
              <option value="max_digit">平局比最大数字</option>
              <option value="total_damage">平局比总伤害</option>
              <option value="draw">平局和局</option>
            </select>
            <select
              aria-label="伤害凑十对比方式"
              value={topology}
              onChange={(e) => setTopology(e.target.value as NiuNiuTopology)}
              className="px-2.5 py-1.5 rounded-lg input-luxe"
            >
              <option value="round_robin">两两对比 C(N,2)</option>
              <option value="banker">擂主挑战制 (A为擂主)</option>
              <option value="winner_takes_all">榜首独揽</option>
            </select>
            <label className="flex items-center gap-1">
              <span className="text-zinc-400">基准分:</span>
              <input
                type="number"
                value={niuBaseStake}
                onChange={(e) =>
                  setNiuBaseStake(Math.max(0, Number(e.target.value) || 0))
                }
                className="w-16 px-2 py-1 rounded-lg input-luxe text-[#f2dfb0] tabular-nums"
              />
            </label>
          </div>
        </div>

        <div className="space-y-2.5">
          {niuDetails.map(({ item, evalRes }, idx) => {
            const net = niuSettlement.netById.get(item.id) ?? 0;
            return (
              <div
                key={item.id}
                className="p-3 rounded-xl surface-recessed flex flex-wrap items-center justify-between gap-3 text-xs"
              >
                <div className="flex flex-wrap items-center gap-2.5">
                  <input
                    type="text"
                    value={item.name}
                    onChange={(e) =>
                      setNiuInputs((prev) =>
                        prev.map((x, i) =>
                          i === idx ? { ...x, name: e.target.value } : x
                        )
                      )
                    }
                    className="w-40 px-2.5 py-1.5 rounded-lg input-luxe text-zinc-200"
                  />
                  <input
                    type="number"
                    min={0}
                    value={item.damage}
                    onChange={(e) =>
                      setNiuInputs((prev) =>
                        prev.map((x, i) =>
                          i === idx
                            ? { ...x, damage: Math.max(0, Number(e.target.value) || 0) }
                            : x
                        )
                      )
                    }
                    className="w-28 px-2.5 py-1.5 rounded-lg input-luxe text-[#f2dfb0] font-bold tabular-nums"
                  />
                  <span className="font-mono px-2 py-1 rounded bg-[#12151f] text-[#e8cb8a] border border-white/[0.08]">
                    最优5位: {evalRes.result.chosenDigits}
                  </span>
                  <span
                    className={`px-2.5 py-1 rounded-lg font-bold ${
                      evalRes.result.rankOrder >= 14
                        ? 'bg-[#d8b56c]/16 border border-[#d8b56c]/38 text-[#f2dfb0]'
                        : evalRes.result.rankOrder >= 10
                        ? 'bg-emerald-500/20 text-emerald-300'
                        : 'bg-white/[0.06] text-zinc-300'
                    }`}
                  >
                    {evalRes.result.rankLabel} ({evalRes.result.multiplier}×)
                  </span>
                </div>

                <div className="flex items-center gap-3">
                  <span className="text-zinc-400 hidden xl:inline">
                    {evalRes.result.detailNote}
                  </span>
                  <span
                    className={`font-bold tabular-nums text-sm ${
                      net > 0
                        ? 'text-emerald-400'
                        : net < 0
                        ? 'text-rose-400'
                        : 'text-zinc-400'
                    }`}
                  >
                    {formatNumeric(net, { showSign: true })}
                  </span>
                </div>

                {/* Show top C(n,5) candidates when >1 candidate exists */}
                {evalRes.allCandidates.length > 1 && (
                  <div className="w-full pt-1.5 border-t border-white/[0.08] flex flex-wrap items-center gap-1.5 text-[11px] text-zinc-400">
                    <span>
                      枚举全部 {evalRes.allCandidates.length} 组候选 (Top 5):
                    </span>
                    {evalRes.allCandidates.slice(0, 5).map((c, ci) => (
                      <span
                        key={ci}
                        className={`px-1.5 py-0.5 rounded font-mono ${
                          ci === 0
                            ? 'bg-[#d8b56c]/16 text-[#f2dfb0] font-bold'
                            : 'bg-[#12151f] text-zinc-400'
                        }`}
                      >
                        {c.digits}({c.rankLabel})
                      </span>
                    ))}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </section>

      {/* TOOL 2 & 3: JINHUA + VIRTUAL LUCKY RED PACKET */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {/* Jinhua */}
        <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
          <h3 className="text-sm font-semibold text-[#f5efe0]">
            伤害末三位数字快速比拼（三连同 &gt; 三连号 &gt; 双同号 &gt; 单数）
          </h3>
          <input
            type="text"
            value={jinhuaDamages}
            onChange={(e) => setJinhuaDamages(e.target.value)}
            placeholder="用逗号或空格分隔输入多个伤害数字"
            className="w-full px-3 py-2 rounded-lg input-luxe text-zinc-100 font-mono"
          />
          <div className="space-y-1.5">
            {jinhuaHands.map((h, i) => (
              <div
                key={i}
                className="flex items-center justify-between px-3 py-2 rounded-lg surface-recessed"
              >
                <span>
                  <strong className="text-zinc-200">{h.result.playerId}</strong>{' '}
                  <span className="text-zinc-500">
                    ({h.result.rawDamage.toLocaleString()})
                  </span>
                </span>
                <div className="flex items-center gap-2">
                  <span className="font-mono text-[#e8cb8a]">
                    尾数 [{h.result.last3Digits}]
                  </span>
                  <span className="px-2 py-0.5 rounded bg-[#d8b56c]/14 text-[#e8cb8a] font-bold">
                    {h.result.rankLabel} {h.result.multiplier}×
                  </span>
                </div>
              </div>
            ))}
          </div>
        </section>

        {/* Virtual Lucky Red Packet Simulator */}
        <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
          <h3 className="text-sm font-semibold text-[#f5efe0]">
            趣味随机分池模拟器（二倍均值法 · 整数严格零和）
          </h3>
          <div className="flex flex-wrap items-center gap-2">
            <label className="flex items-center gap-1.5">
              <span className="text-zinc-400">分池总分:</span>
              <input
                type="number"
                min={1}
                step="any"
                value={luckyTotal}
                onChange={(e) => {
                  const nextTotal = Math.max(1, Number(e.target.value) || 1);
                  setLuckyTotal(nextTotal);
                  setLuckyShares(splitLuckyRedPacketCents(toCents(nextTotal), luckyCount));
                }}
                className="w-24 px-2 py-1.5 rounded-lg input-luxe text-[#f2dfb0] font-bold tabular-nums"
              />
            </label>
            <label className="flex items-center gap-1.5">
              <span className="text-zinc-400">拆给人数:</span>
              <input
                type="number"
                min={2}
                max={20}
                value={luckyCount}
                onChange={(e) => {
                  const nextCount = Math.min(20, Math.max(2, Number(e.target.value) || 2));
                  setLuckyCount(nextCount);
                  setLuckyShares(splitLuckyRedPacketCents(toCents(luckyTotal), nextCount));
                }}
                className="w-16 px-2 py-1.5 rounded-lg input-luxe tabular-nums"
              />
            </label>
            <button
              type="button"
              onClick={() =>
                setLuckyShares(
                  splitLuckyRedPacketCents(toCents(luckyTotal), luckyCount)
                )
              }
              className="px-3.5 py-1.5 rounded-lg btn-gold font-semibold flex items-center gap-1 cursor-pointer"
            >
              <RefreshCw className="w-3.5 h-3.5" aria-hidden="true" /> 生成随机分配
            </button>
          </div>

          <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
            {luckyShares.map((sh, idx) => {
              const isBest = sh === Math.max(...luckyShares);
              return (
                <div
                  key={idx}
                  className={`p-2.5 rounded-xl border text-center ${
                    isBest
                      ? 'bg-[#d8b56c]/16 border-[#d8b56c]/38 text-[#f2dfb0]'
                      : 'surface-recessed text-zinc-200'
                  }`}
                >
                  <div className="text-[11px] text-zinc-400">
                    第 {idx + 1} 份 {isBest ? '· 最高分' : ''}
                  </div>
                  <div className="text-sm font-bold tabular-nums mt-0.5">
                    {formatNumeric(sh)}
                  </div>
                  <div className="text-[10px] text-zinc-400 mt-0.5">
                    {formatRanch(sh, room.unitPreset, { withEmoji: false })}
                  </div>
                </div>
              );
            })}
          </div>
          <div className="text-[11px] text-emerald-400">
            ✓ 拆分总和校验：
            {formatNumeric(luckyShares.reduce((a, b) => a + b, 0))}（与分池总分完全一致）
          </div>
        </section>
      </div>

      {/* TOOL 4: RANDOM 212 & MALOU PICK ORDER */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-bold text-[#e8cb8a] flex items-center gap-1.5">
              <Shuffle className="w-4 h-4" />
              212 随机抽签分组器
            </h3>
            <button
              type="button"
              onClick={roll212}
              className="px-3 py-1.5 rounded-lg bg-[#d8b56c]/16 hover:bg-[#d8b56c]/16 border border-[#d8b56c]/38 text-[#f2dfb0] font-semibold cursor-pointer"
            >
              随机抽取 2+2+1
            </button>
          </div>
          {drawn212 ? (
            <div className="grid grid-cols-3 gap-2">
              <div className="p-2.5 rounded-xl bg-[#0a0c11] border border-[#d8b56c]/35">
                <div className="text-[#e8cb8a] font-bold">A 队 (双人)</div>
                <div className="mt-1 text-zinc-200">
                  {drawn212.A.join(' + ')}
                </div>
              </div>
              <div className="p-2.5 rounded-xl bg-[#0a0c11] border border-[#d8b56c]/38">
                <div className="text-[#e8cb8a] font-bold">
                  B 队 ({drawn212.B.length === 1 ? '单人×2' : '双人'})
                </div>
                <div className="mt-1 text-zinc-200">
                  {drawn212.B.join(' + ')}
                </div>
              </div>
              {drawn212.C.length > 0 && (
                <div className="p-2.5 rounded-xl bg-[#0a0c11] border border-purple-500/30">
                  <div className="text-purple-300 font-bold">C 队 (双人)</div>
                  <div className="mt-1 text-zinc-200">
                    {drawn212.C.join(' + ')}
                  </div>
                </div>
              )}
            </div>
          ) : (
            <div className="text-zinc-500">
              点击按钮，直接用当前房间在桌玩家（{activeNames.join('、') || '默认5人'}）随机抽出 2+2+1 分队！
            </div>
          )}
        </section>

        <section className="rounded-2xl surface-card p-4 space-y-3 text-xs">
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold text-[#f5efe0] flex items-center gap-1.5">
              <Dices className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
              马喽局（给下家选英雄）环状顺位生成器
            </h3>
            <button
              type="button"
              onClick={rollMalou}
              className="px-3 py-1.5 rounded-lg bg-emerald-500/20 hover:bg-emerald-500/30 border border-emerald-400/40 text-emerald-200 font-semibold cursor-pointer"
            >
              随机排马喽链
            </button>
          </div>
          {malouRing ? (
            <div className="flex flex-wrap items-center gap-2 p-2.5 rounded-xl surface-recessed">
              {malouRing.map((name, idx) => (
                <span key={idx} className="inline-flex items-center gap-1.5">
                  <span className="px-2.5 py-1 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-200 font-semibold">
                    {name}
                  </span>
                  <span className="text-zinc-500">给→</span>
                  {idx === malouRing.length - 1 && (
                    <span className="px-2 py-0.5 rounded bg-white/[0.06] text-[#e8cb8a]">
                      {malouRing[0]} (成环)
                    </span>
                  )}
                </span>
              ))}
            </div>
          ) : (
            <div className="text-zinc-500">
              随机打乱选人顺位，生成 1→2→3→4→5→1 给下家挑英雄的环状链条！
            </div>
          )}
        </section>
      </div>
    </div>
  );
};
