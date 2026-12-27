import { drawRoundedRect, fitText } from '../engine/export';
import { formatNightPoints, nightDateLabel } from './nightBoard';
import { NightBoard } from './types';

const WIDTH = 720;
const PAD = 28;
const FONT = '-apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif';

const toneOf = (value: number) => (value > 0 ? '#34d399' : value < 0 ? '#fb7185' : '#94a3b8');

/** 桌面助手算好的今晚结果画成一张竖图，发到群里手机上也看得清。 */
export function renderNightBoardCard(canvas: HTMLCanvasElement, board: NightBoard): void {
  const hooks = Array.isArray(board.hooks) ? board.hooks : [];
  const transferRows = Math.max(1, board.transfers.length);
  const hookRows = hooks.length;
  const height =
    PAD +
    96 +
    (56 + board.people.length * 60) +
    20 +
    (56 + transferRows * 54) +
    (hookRows > 0 ? 20 + 56 + hookRows * 40 : 0) +
    56;

  const dpr = 2;
  canvas.width = WIDTH * dpr;
  canvas.height = height * dpr;
  const ctx = canvas.getContext('2d');
  if (!ctx) return;
  ctx.scale(dpr, dpr);
  ctx.fillStyle = '#0b0d13';
  ctx.fillRect(0, 0, WIDTH, height);

  const right = WIDTH - PAD;
  const text = (
    value: string,
    x: number,
    y: number,
    maxWidth: number,
    font: string,
    color: string,
    align: 'left' | 'right' = 'left'
  ) => {
    ctx.font = `${font} ${FONT}`;
    ctx.fillStyle = color;
    ctx.textAlign = align;
    ctx.fillText(fitText(ctx, value, maxWidth), x, y);
  };
  const panel = (y: number, h: number, title: string) => {
    drawRoundedRect(ctx, PAD, y, WIDTH - PAD * 2, h, 16);
    ctx.fillStyle = '#141824';
    ctx.fill();
    ctx.strokeStyle = 'rgba(216, 181, 108, 0.28)';
    ctx.lineWidth = 1;
    ctx.stroke();
    text(title, PAD + 20, y + 36, 480, '700 20px', '#e8cb8a');
  };

  let y = PAD;
  text('海克斯大乱斗 · 今晚总分', PAD, y + 34, WIDTH - PAD * 2, '700 30px', '#f5efe0');
  const facts = [
    nightDateLabel(board.date),
    `${board.rounds} 局`,
    `单位：${board.unit}`,
    board.ruleLabel ? `口径：${board.ruleLabel}` : '',
  ];
  text(facts.filter(Boolean).join('  ·  '), PAD, y + 68, WIDTH - PAD * 2, '500 18px', '#94a3b8');
  y += 96;

  const peopleH = 56 + board.people.length * 60;
  panel(y, peopleH, '排行');
  board.people.forEach((p, idx) => {
    const top = y + 52 + idx * 60;
    text(`${idx + 1}`, PAD + 20, top + 32, 30, '700 20px', idx === 0 ? '#e8cb8a' : '#94a3b8');
    text(p.name, PAD + 56, top + 24, 340, '600 21px', '#f4f4f5');
    text(
      `${p.games} 局 · 胜 ${p.wins} · 垫底 ${p.lasts} · 场均 ${p.avgDamage.toLocaleString('zh-CN')}`,
      PAD + 56,
      top + 47,
      400,
      '400 15px',
      '#94a3b8'
    );
    text(formatNightPoints(p.net, true), right - 20, top + 34, 190, '700 25px', toneOf(p.net), 'right');
  });
  y += peopleH + 20;

  const transferH = 56 + transferRows * 54;
  panel(y, transferH, board.transfers.length > 0 ? `清分 · 最少 ${board.transfers.length} 步` : '清分');
  if (board.transfers.length === 0) {
    text('大家持平，无需清分', PAD + 20, y + 84, 480, '600 19px', '#34d399');
  }
  board.transfers.forEach((t, idx) => {
    const line = y + 84 + idx * 54;
    text(t.from, PAD + 20, line, 200, '600 20px', '#fb7185');
    text('→', PAD + 232, line, 30, '600 20px', '#94a3b8');
    text(t.to, PAD + 272, line, 200, '600 20px', '#34d399');
    text(`${formatNightPoints(t.amount)} ${board.unit}`, right - 20, line, 160, '700 21px', '#e8cb8a', 'right');
  });
  y += transferH;

  if (hookRows > 0) {
    y += 20;
    panel(y, 56 + hookRows * 40, '把挂 / 单挑大比分');
    hooks.forEach((h, idx) => {
      const line = y + 74 + idx * 40;
      const score = `${h.winsA} : ${h.winsB}${h.draws > 0 ? `（平 ${h.draws}）` : ''}`;
      text(`${h.a}  vs  ${h.b}`, PAD + 20, line, 430, '500 18px', '#e4e4e7');
      text(score, right - 20, line, 170, '700 19px', '#e8cb8a', 'right');
    });
    y += 56 + hookRows * 40;
  }

  text(
    '纯虚拟趣味计分，数值无现实财产属性 · 非游戏官方产品 · hd.thewzy.com',
    PAD,
    y + 34,
    WIDTH - PAD * 2,
    '400 14px',
    '#71717a'
  );
}
