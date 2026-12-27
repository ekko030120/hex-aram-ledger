import { formatAmount, formatNumeric, formatRanch } from './currency';
import {
  createDefaultHouseRuleProfiles,
  validateHouseRuleProfile,
} from './houseRules';
import { normalizeHookRatio } from './roundEngine';
import { computeRoomLedger, solveMinimalTransfers } from './settlement';
import {
  AppStateV1,
  DisplayCurrencyMode,
  HouseRuleProfile,
  Room,
} from './types';

export function generateWeChatReport(
  room: Room,
  displayMode: DisplayCurrencyMode
): string {
  const ledger = computeRoomLedger(room);
  const balanceMap: Record<string, number> = {};
  for (const p of ledger.players) {
    balanceMap[p.playerId] = p.unsettledCents;
  }
  const plan =
    ledger.unsettledZeroSumCents === 0
      ? solveMinimalTransfers(balanceMap)
      : {
          transfers: [],
          algorithm: 'exact_bitmask_dp' as const,
          nonZeroPlayers: 0,
          zeroSumSubsetsFound: 0,
          naiveUpperBound: 0,
        };
  const nameOf = (id: string) =>
    room.players.find((p) => p.id === id)?.name ?? id;

  const unitLegend = [...room.unitPreset.units]
    .sort((a, b) => a.valueCents - b.valueCents)
    .map((u) => `1${u.name}=${formatNumeric(u.valueCents)}`)
    .join(' / ');

  const lines: string[] = [];
  lines.push(`🏆 【${room.name}】海克斯大乱斗牧场算分战报`);
  lines.push(
    `📅 ${new Date().toLocaleDateString('zh-CN')} · 共 ${ledger.totalRounds} 局（有效 ${ledger.validRounds} / 流局 ${ledger.voidedRounds}）`
  );
  lines.push(`🐮 单位换算：${unitLegend}`);
  lines.push(`──────────────────`);
  lines.push(`📊 总战绩排行（累计净积分）：`);

  ledger.players.forEach((p, idx) => {
    const medal = idx === 0 ? '🥇' : idx === 1 ? '🥈' : idx === 2 ? '🥉' : `${idx + 1}.`;
    const gameStr = formatAmount(p.gameNetCents, room.unitPreset, displayMode, {
      showSign: true,
      withEmoji: false,
    });
    const statusTag = !p.active
      ? ' [已下桌]'
      : p.role === 'spectator'
      ? ' [观战]'
      : '';
    const extraTags: string[] = [];
    if (p.pentakills > 0) extraTags.push(`五杀×${p.pentakills}`);
    if (p.lastPlaceCount > 0) extraTags.push(`垫底×${p.lastPlaceCount}`);
    const extra = extraTags.length > 0 ? ` (${extraTags.join('·')})` : '';
    lines.push(`${medal} ${p.name}${statusTag}：${gameStr}${extra}`);
  });

  const activeHooks = ledger.hookStats.filter((h) => h.roundsSettled > 0);
  if (activeHooks.length > 0) {
    lines.push(`──────────────────`);
    lines.push(`🔗 把挂宿敌大比分：`);
    for (const hs of activeHooks) {
      const nA = nameOf(hs.hook.playerAId);
      const nB = nameOf(hs.hook.playerBId);
      const netStr = formatAmount(
        hs.netAtoBCents,
        room.unitPreset,
        displayMode,
        { showSign: true, withEmoji: false }
      );
      const ratioParts: string[] = [];
      if (hs.hook.ignoreHandicap) {
        ratioParts.push('原始伤害');
      }
      if ((hs.hook.scoreRatioA ?? 1) !== 1 || (hs.hook.scoreRatioB ?? 1) !== 1) {
        ratioParts.push(`伤害${hs.hook.scoreRatioA ?? 1}:${hs.hook.scoreRatioB ?? 1}`);
      }
      if ((hs.hook.payoutRatioA ?? 1) !== 1 || (hs.hook.payoutRatioB ?? 1) !== 1) {
        ratioParts.push(`系数${hs.hook.payoutRatioA ?? 1}:${hs.hook.payoutRatioB ?? 1}`);
      }
      const ratioTag = ratioParts.length > 0 ? `[${ratioParts.join('/')}]` : '';
      lines.push(
        `• ${nA} vs ${nB}${ratioTag}：${hs.winsA}-${hs.winsB}${
          hs.draws > 0 ? `(${hs.draws}平)` : ''
        }（${nA}净${netStr}）`
      );
    }
  }

  if (room.settlementPayments.length > 0) {
    lines.push(`──────────────────`);
    lines.push(`✅ 已记录中途下桌清分（${room.settlementPayments.length}步）：`);
    for (const sp of room.settlementPayments) {
      lines.push(
        `• ${nameOf(sp.fromPlayerId)} → ${nameOf(sp.toPlayerId)}：${formatAmount(
          sp.amountCents,
          room.unitPreset,
          displayMode,
          { withEmoji: false }
        )}（${sp.note}）`
      );
    }
  }

  lines.push(`──────────────────`);
  if (plan.transfers.length === 0) {
    lines.push(`🎉 所有待清积分已全部归零，无需清分！`);
  } else {
    lines.push(`✨ 散场清分方案（最少 ${plan.transfers.length} 步）：`);
    plan.transfers.forEach((t, idx) => {
      const amtRanch = formatRanch(t.amountCents, room.unitPreset, {
        withEmoji: false,
      });
      const amtNum = formatNumeric(t.amountCents);
      lines.push(
        `${idx + 1}. ${nameOf(t.fromPlayerId)} ──▶ ${nameOf(
          t.toPlayerId
        )}：${amtRanch} (${amtNum})`
      );
    });
  }

  lines.push(`──────────────────`);
  const balanceNote =
    ledger.unsettledZeroSumCents === 0
      ? '分数已对平'
      : `分数差 ${ledger.unsettledZeroSumCents}，请核对`;
  lines.push(`※ 免费开源大乱斗伤害统计与纯虚拟趣味算分工具，全部数值无现实财产属性，非游戏官方产品，${balanceNote} · hd.thewzy.com`);

  return lines.join('\n');
}

export function drawRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number
) {
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.lineTo(x + w - r, y);
  ctx.quadraticCurveTo(x + w, y, x + w, y + r);
  ctx.lineTo(x + w, y + h - r);
  ctx.quadraticCurveTo(x + w, y + h, x + w - r, y + h);
  ctx.lineTo(x + r, y + h);
  ctx.quadraticCurveTo(x, y + h, x, y + h - r);
  ctx.lineTo(x, y + r);
  ctx.quadraticCurveTo(x, y, x + r, y);
  ctx.closePath();
}

export function fitText(
  ctx: CanvasRenderingContext2D,
  text: string,
  maxWidth: number
): string {
  if (ctx.measureText(text).width <= maxWidth) return text;
  const ellipsis = '…';
  const ellW = ctx.measureText(ellipsis).width;
  if (maxWidth <= ellW) return ellipsis;
  let lo = 0;
  let hi = text.length;
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    if (ctx.measureText(text.slice(0, mid)).width + ellW <= maxWidth) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  return text.slice(0, lo) + ellipsis;
}

export function renderSettlementCardToCanvas(
  canvas: HTMLCanvasElement,
  room: Room,
  displayMode: DisplayCurrencyMode
): void {
  const ledger = computeRoomLedger(room);
  const balanceMap: Record<string, number> = {};
  for (const p of ledger.players) {
    balanceMap[p.playerId] = p.unsettledCents;
  }
  const plan =
    ledger.unsettledZeroSumCents === 0
      ? solveMinimalTransfers(balanceMap)
      : {
          transfers: [],
          algorithm: 'exact_bitmask_dp' as const,
          nonZeroPlayers: 0,
          zeroSumSubsetsFound: 0,
          naiveUpperBound: 0,
        };
  const nameOf = (id: string) =>
    room.players.find((p) => p.id === id)?.name ?? id;

  const activeHooks = ledger.hookStats.filter((h) => h.roundsSettled > 0);

  const width = 1040;
  const headerH = 148;
  const leaderboardH = 74 + ledger.players.length * 46;
  const hooksH = activeHooks.length > 0 ? 64 + activeHooks.length * 36 : 0;
  const transferRows = Math.max(1, plan.transfers.length);
  const transferH = 76 + transferRows * 46;
  const footerH = 66;
  const padding = 32;
  const gap = 20;
  const innerRight = width - padding;
  const totalHeight =
    padding * 2 +
    headerH +
    gap +
    leaderboardH +
    (hooksH > 0 ? gap + hooksH : 0) +
    gap +
    transferH +
    footerH;

  const dpr = 2;
  canvas.width = width * dpr;
  canvas.height = totalHeight * dpr;
  canvas.style.width = `${width}px`;
  canvas.style.height = `${totalHeight}px`;

  const ctx = canvas.getContext('2d');
  if (!ctx) return;
  ctx.scale(dpr, dpr);

  // Background gradient (Obsidian Velvet & Brushed Champagne Gold)
  const bgGrad = ctx.createLinearGradient(0, 0, width, totalHeight);
  bgGrad.addColorStop(0, '#08090d');
  bgGrad.addColorStop(0.5, '#0e1017');
  bgGrad.addColorStop(1, '#07080c');
  ctx.fillStyle = bgGrad;
  ctx.fillRect(0, 0, width, totalHeight);

  // Subtle champagne-gold hairline frame
  drawRoundedRect(ctx, 12, 12, width - 24, totalHeight - 24, 20);
  ctx.strokeStyle = 'rgba(216, 181, 108, 0.34)';
  ctx.lineWidth = 1.5;
  ctx.stroke();

  let y = padding;

  // Header card
  drawRoundedRect(ctx, padding, y, width - padding * 2, headerH, 16);
  const headGrad = ctx.createLinearGradient(padding, y, innerRight, y + headerH);
  headGrad.addColorStop(0, 'rgba(216, 181, 108, 0.16)');
  headGrad.addColorStop(1, 'rgba(22, 25, 36, 0.92)');
  ctx.fillStyle = headGrad;
  ctx.fill();
  ctx.strokeStyle = 'rgba(216, 181, 108, 0.38)';
  ctx.lineWidth = 1.2;
  ctx.stroke();

  const fontSans =
    '-apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif';
  const headerMaxW = width - padding * 2 - 48;

  ctx.textAlign = 'left';
  ctx.fillStyle = '#e8cb8a';
  ctx.font = `700 26px ${fontSans}`;
  ctx.fillText(
    fitText(ctx, `海克斯大乱斗 · ${room.name}`, headerMaxW),
    padding + 24,
    y + 46,
    headerMaxW
  );

  ctx.fillStyle = '#cbd5e1';
  ctx.font = `500 15px ${fontSans}`;
  ctx.fillText(
    fitText(
      ctx,
      `结算日期：${new Date().toLocaleDateString('zh-CN')}   |   总对局：${ledger.totalRounds} 局（有效 ${ledger.validRounds} · 流局 ${ledger.voidedRounds}）`,
      headerMaxW
    ),
    padding + 24,
    y + 84,
    headerMaxW
  );

  const unitLegend = [...room.unitPreset.units]
    .sort((a, b) => a.valueCents - b.valueCents)
    .map((u) => `1${u.name}=${formatNumeric(u.valueCents)}`)
    .join('  ·  ');
  const zeroSumText =
    ledger.unsettledZeroSumCents === 0 && ledger.gameNetZeroSumCents === 0
      ? '已对平'
      : `差 ${ledger.unsettledZeroSumCents}，请核对`;
  ctx.fillStyle = '#94a3b8';
  ctx.font = `400 14px ${fontSans}`;
  ctx.fillText(
    fitText(ctx, `牧场换算：${unitLegend}   |   分数：${zeroSumText}`, headerMaxW),
    padding + 24,
    y + 116,
    headerMaxW
  );

  y += headerH + gap;

  // Leaderboard card (976px inner width: left cols + right-aligned amount cols, zero overlap)
  drawRoundedRect(ctx, padding, y, width - padding * 2, leaderboardH, 14);
  ctx.fillStyle = 'rgba(17, 19, 26, 0.94)';
  ctx.fill();
  ctx.strokeStyle = 'rgba(255, 255, 255, 0.08)';
  ctx.lineWidth = 1;
  ctx.stroke();

  const colPlayerX = padding + 22;
  const colPlayerMaxW = 204;
  const colStatsX = padding + 236;
  const colStatsMaxW = 148;
  const colGameNetRightX = padding + 690;
  const colGameNetMaxW = 284;
  const colUnsettledRightX = innerRight - 22;
  const colUnsettledMaxW = 244;

  ctx.textAlign = 'left';
  ctx.fillStyle = '#f8fafc';
  ctx.font = `700 18px ${fontSans}`;
  ctx.fillText('总战绩排行榜（累计净积分 / 待清积分）', padding + 22, y + 36);

  ctx.fillStyle = '#64748b';
  ctx.font = `500 13px ${fontSans}`;
  ctx.fillText('玩家', colPlayerX, y + 60);
  ctx.fillText('对局 / 垫底 / 五杀', colStatsX, y + 60);
  ctx.textAlign = 'right';
  ctx.fillText('累计净积分', colGameNetRightX, y + 60);
  ctx.fillText('当前待清', colUnsettledRightX, y + 60);

  let rowY = y + 72;
  ledger.players.forEach((p, idx) => {
    if (idx % 2 === 0) {
      ctx.fillStyle = 'rgba(255, 255, 255, 0.03)';
      ctx.fillRect(padding + 12, rowY, width - padding * 2 - 24, 40);
    }

    ctx.textAlign = 'left';
    ctx.fillStyle = idx === 0 ? '#e8cb8a' : '#e4e4e7';
    ctx.font = `600 15px ${fontSans}`;
    const label = `${idx + 1}. ${p.name}${!p.active ? ' (已下桌)' : ''}`;
    ctx.fillText(fitText(ctx, label, colPlayerMaxW), colPlayerX, rowY + 25, colPlayerMaxW);

    ctx.fillStyle = '#94a3b8';
    ctx.font = `400 13px ${fontSans}`;
    const statText = `${p.roundsPlayed}局 / 垫${p.lastPlaceCount} / 五杀${p.pentakills}`;
    ctx.fillText(fitText(ctx, statText, colStatsMaxW), colStatsX, rowY + 25, colStatsMaxW);

    ctx.textAlign = 'right';
    ctx.fillStyle =
      p.gameNetCents > 0
        ? '#34d399'
        : p.gameNetCents < 0
        ? '#fb7185'
        : '#94a3b8';
    ctx.font = `700 14px ${fontSans}`;
    const gameNetStr = formatAmount(p.gameNetCents, room.unitPreset, displayMode, {
      showSign: true,
      withEmoji: false,
    });
    ctx.fillText(
      fitText(ctx, gameNetStr, colGameNetMaxW),
      colGameNetRightX,
      rowY + 25,
      colGameNetMaxW
    );

    ctx.fillStyle =
      p.unsettledCents > 0
        ? '#38bdf8'
        : p.unsettledCents < 0
        ? '#f59e0b'
        : '#64748b';
    ctx.font = `600 14px ${fontSans}`;
    const unsettledStr =
      p.unsettledCents === 0
        ? '已清零'
        : formatAmount(p.unsettledCents, room.unitPreset, displayMode, {
            showSign: true,
            withEmoji: false,
          });
    ctx.fillText(
      fitText(ctx, unsettledStr, colUnsettledMaxW),
      colUnsettledRightX,
      rowY + 25,
      colUnsettledMaxW
    );

    rowY += 46;
  });

  ctx.textAlign = 'left';
  y += leaderboardH + gap;

  // Hooks card if any
  if (hooksH > 0) {
    drawRoundedRect(ctx, padding, y, width - padding * 2, hooksH, 14);
    ctx.fillStyle = 'rgba(15, 23, 42, 0.85)';
    ctx.fill();
    ctx.strokeStyle = 'rgba(148, 163, 184, 0.2)';
    ctx.lineWidth = 1;
    ctx.stroke();

    ctx.textAlign = 'left';
    ctx.fillStyle = '#38bdf8';
    ctx.font = `700 17px ${fontSans}`;
    ctx.fillText('把挂宿敌大比分', padding + 22, y + 34);

    let hy = y + 60;
    for (const hs of activeHooks) {
      const nA = nameOf(hs.hook.playerAId);
      const nB = nameOf(hs.hook.playerBId);
      const srA = normalizeHookRatio(hs.hook.scoreRatioA);
      const srB = normalizeHookRatio(hs.hook.scoreRatioB);
      const prA = normalizeHookRatio(hs.hook.payoutRatioA);
      const prB = normalizeHookRatio(hs.hook.payoutRatioB);
      const ratioBits: string[] = [];
      if (hs.hook.ignoreHandicap) ratioBits.push('原始伤害');
      if (srA !== 1 || srB !== 1) ratioBits.push(`伤害${srA}:${srB}`);
      if (prA !== 1 || prB !== 1) ratioBits.push(`系数${prA}:${prB}`);
      const ratioTag = ratioBits.length > 0 ? ` [${ratioBits.join('/')}]` : '';
      ctx.textAlign = 'left';
      ctx.fillStyle = '#e2e8f0';
      ctx.font = `500 14px ${fontSans}`;
      const leftHookText = `${nA}  vs  ${nB}${ratioTag}   |   比分 ${hs.winsA} - ${hs.winsB}${
        hs.draws > 0 ? ` (${hs.draws}平)` : ''
      }`;
      ctx.fillText(fitText(ctx, leftHookText, 530), padding + 22, hy, 530);

      ctx.textAlign = 'right';
      ctx.fillStyle = hs.netAtoBCents >= 0 ? '#34d399' : '#fb7185';
      ctx.font = `600 14px ${fontSans}`;
      const rightHookText = `${nA} 净 ${formatAmount(
        hs.netAtoBCents,
        room.unitPreset,
        displayMode,
        {
          showSign: true,
          withEmoji: false,
        }
      )}`;
      ctx.fillText(fitText(ctx, rightHookText, 380), innerRight - 22, hy, 380);
      hy += 36;
    }

    ctx.textAlign = 'left';
    y += hooksH + gap;
  }

  // Optimal transfer card
  drawRoundedRect(ctx, padding, y, width - padding * 2, transferH, 14);
  ctx.fillStyle = 'rgba(17, 19, 26, 0.96)';
  ctx.fill();
  ctx.strokeStyle = 'rgba(216, 181, 108, 0.36)';
  ctx.lineWidth = 1.2;
  ctx.stroke();

  ctx.textAlign = 'left';
  ctx.fillStyle = '#e8cb8a';
  ctx.font = `700 18px ${fontSans}`;
  const transferTitle =
    ledger.unsettledZeroSumCents !== 0
      ? '散场清分方案（分数没对平，请核对对局流水）'
      : `散场清分方案（${
          plan.transfers.length === 0 ? '全部已清零' : `最少 ${plan.transfers.length} 步`
        }）`;
  ctx.fillText(fitText(ctx, transferTitle, headerMaxW), padding + 22, y + 36, headerMaxW);

  let ty = y + 62;
  if (plan.transfers.length === 0) {
    ctx.fillStyle = ledger.unsettledZeroSumCents === 0 ? '#34d399' : '#fb7185';
    ctx.font = `600 16px ${fontSans}`;
    ctx.fillText(
      ledger.unsettledZeroSumCents === 0
        ? '所有玩家待清积分均为 0，本桌完美清分！'
        : `分数没对平（差 ${ledger.unsettledZeroSumCents}），暂时出不了清分方案。`,
      padding + 24,
      ty + 20
    );
  } else {
    plan.transfers.forEach((t, idx) => {
      drawRoundedRect(ctx, padding + 18, ty, width - padding * 2 - 36, 38, 8);
      ctx.fillStyle = 'rgba(255, 255, 255, 0.035)';
      ctx.fill();

      ctx.textAlign = 'left';
      ctx.fillStyle = '#fb7185';
      ctx.font = `700 15px ${fontSans}`;
      const fromLabel = `${idx + 1}. ${nameOf(t.fromPlayerId)}`;
      ctx.fillText(fitText(ctx, fromLabel, 210), padding + 32, ty + 24, 210);

      ctx.fillStyle = '#94a3b8';
      ctx.font = `500 14px ${fontSans}`;
      ctx.fillText('──────▶', padding + 258, ty + 24);

      ctx.fillStyle = '#34d399';
      ctx.font = `700 15px ${fontSans}`;
      const toLabel = nameOf(t.toPlayerId);
      ctx.fillText(fitText(ctx, toLabel, 210), padding + 360, ty + 24, 210);

      ctx.textAlign = 'right';
      ctx.fillStyle = '#fbbf24';
      ctx.font = `700 15px ${fontSans}`;
      const ranch = formatRanch(t.amountCents, room.unitPreset, {
        withEmoji: false,
      });
      const num = formatNumeric(t.amountCents);
      const amtLabel = `${ranch}  (${num})`;
      ctx.fillText(fitText(ctx, amtLabel, 380), innerRight - 32, ty + 24, 380);

      ty += 46;
    });
  }

  // Footer compliance notice
  ctx.textAlign = 'left';
  y += transferH + 26;
  ctx.fillStyle = '#71717a';
  ctx.font = `400 13px ${fontSans}`;
  ctx.fillText(
    '说明：免费开源大乱斗伤害统计与纯虚拟趣味计分工具，全部数值无现实财产属性 · 非游戏官方产品 · hd.thewzy.com',
    padding,
    y + 16
  );
}

export function exportAppStateJson(state: AppStateV1): string {
  return JSON.stringify(state, null, 2);
}

export function parseAndValidateImportJson(
  rawJson: string
): { ok: true; state: AppStateV1 } | { ok: false; error: string } {
  try {
    const parsed = JSON.parse(rawJson) as Partial<AppStateV1>;
    if (!parsed || typeof parsed !== 'object') {
      return { ok: false, error: 'JSON 根节点必须是对象。' };
    }
    if (parsed.schemaVersion !== 1) {
      return {
        ok: false,
        error: `不支持的备份版本（期望 schemaVersion=1，实际为 ${String(
          parsed.schemaVersion
        )}）。`,
      };
    }
    if (!Array.isArray(parsed.rooms) || parsed.rooms.length === 0) {
      return { ok: false, error: '备份文件中缺少有效的房间列表 (rooms)。' };
    }
    for (const room of parsed.rooms) {
      if (
        !room ||
        typeof room.id !== 'string' ||
        typeof room.name !== 'string' ||
        !Array.isArray(room.players) ||
        !Array.isArray(room.rounds) ||
        !Array.isArray(room.persistentHooks) ||
        !Array.isArray(room.settlementPayments) ||
        !room.unitPreset ||
        !Array.isArray(room.unitPreset.units) ||
        room.unitPreset.units.length === 0 ||
        !room.defaultRules ||
        !room.defaultRules.main ||
        !room.defaultRules.metric
      ) {
        return {
          ok: false,
          error: `房间 "${String(room?.name ?? '未知')}" 的数据结构不完整，拒绝导入。`,
        };
      }
      for (const u of room.unitPreset.units) {
        if (!u || !Number.isFinite(u.valueCents) || u.valueCents <= 0) {
          return {
            ok: false,
            error: `房间 "${room.name}" 的牧场单位配置异常，拒绝导入。`,
          };
        }
      }
      for (const rd of room.rounds) {
        if (
          !rd ||
          !Array.isArray(rd.playerStats) ||
          !rd.ruleSnapshot ||
          !rd.ruleSnapshot.main ||
          !rd.result ||
          !Array.isArray(rd.result.playerBreakdowns)
        ) {
          return {
            ok: false,
            error: `房间 "${room.name}" 存在损坏的对局记录，拒绝导入。`,
          };
        }
        if (rd.voidScope !== 'all') {
          let roundSum = 0;
          for (const bd of rd.result.playerBreakdowns) {
            if (!bd || typeof bd !== 'object' || !Number.isFinite(bd.totalCents)) {
              return {
                ok: false,
                error: `房间 "${room.name}" 第 ${rd.roundNumber} 局存在非法分值，拒绝导入。`,
              };
            }
            roundSum += Math.round(bd.totalCents);
          }
          if (roundSum !== 0) {
            return {
              ok: false,
              error: `房间 "${room.name}" 第 ${rd.roundNumber} 局积分未满足零和守恒（偏差 ${roundSum} 分），拒绝导入！`,
            };
          }
        }
      }
      for (const pay of room.settlementPayments) {
        if (!pay || !Number.isFinite(pay.amountCents) || pay.amountCents < 0) {
          return {
            ok: false,
            error: `房间 "${room.name}" 存在非法的清分记录，拒绝导入。`,
          };
        }
      }
      if (room.customPenaltyPresets !== undefined) {
        if (!Array.isArray(room.customPenaltyPresets)) {
          return {
            ok: false,
            error: `房间 "${room.name}" 的特殊规则配置格式非法，拒绝导入。`,
          };
        }
        for (const sp of room.customPenaltyPresets) {
          if (
            !sp ||
            typeof sp.id !== 'string' ||
            typeof sp.label !== 'string' ||
            !Number.isFinite(sp.amountPerPersonCents) ||
            sp.amountPerPersonCents < 0
          ) {
            return {
              ok: false,
              error: `房间 "${room.name}" 包含非法的特殊规则条目，拒绝导入。`,
            };
          }
        }
      }
    }

    let validatedProfiles: HouseRuleProfile[];
    if (parsed.houseRuleProfiles !== undefined) {
      if (!Array.isArray(parsed.houseRuleProfiles)) {
        return { ok: false, error: '家规模板列表 (houseRuleProfiles) 格式非法，拒绝导入。' };
      }
      validatedProfiles = [];
      for (const rawProf of parsed.houseRuleProfiles) {
        const res = validateHouseRuleProfile(rawProf);
        if (!res.ok) {
          return { ok: false, error: res.error };
        }
        validatedProfiles.push(res.profile);
      }
    } else {
      validatedProfiles = createDefaultHouseRuleProfiles();
    }

    const defaultHouseRuleProfileId =
      typeof parsed.defaultHouseRuleProfileId === 'string' &&
      validatedProfiles.some((p) => p.id === parsed.defaultHouseRuleProfileId)
        ? parsed.defaultHouseRuleProfileId
        : validatedProfiles[0]?.id;

    const activeRoomId =
      typeof parsed.activeRoomId === 'string' &&
      parsed.rooms.some((r) => r.id === parsed.activeRoomId)
        ? parsed.activeRoomId
        : parsed.rooms[0].id;
    const displayMode: DisplayCurrencyMode =
      parsed.displayMode === 'ranch' ||
      parsed.displayMode === 'numeric' ||
      parsed.displayMode === 'both'
        ? parsed.displayMode
        : 'both';

    return {
      ok: true,
      state: {
        schemaVersion: 1,
        activeRoomId,
        displayMode,
        rooms: parsed.rooms,
        houseRuleProfiles: validatedProfiles,
        defaultHouseRuleProfileId,
      },
    };
  } catch (err) {
    return {
      ok: false,
      error: `JSON 解析失败：${err instanceof Error ? err.message : String(err)}`,
    };
  }
}
