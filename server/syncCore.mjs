import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';

const ROOM_CODE_ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZ23456789';
const ROOM_CODE_REGEX = /^[A-Z0-9]{4,16}$/;
const SAFE_HOST_REGEX = /^[a-zA-Z0-9.-]+(?::\d{1,5})?$/;

const AVATAR_COLORS = [
  '#f59e0b',
  '#06b6d4',
  '#10b981',
  '#ec4899',
  '#8b5cf6',
  '#f97316',
  '#3b82f6',
  '#84cc16',
  '#ef4444',
  '#14b8a6',
];

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.wasm': 'application/wasm',
  '.woff2': 'font/woff2',
  '.exe': 'application/vnd.microsoft.portable-executable',
  '.zip': 'application/zip',
  '.mp4': 'video/mp4',
  '.sha256': 'text/plain; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
};

const SAFE_DOWNLOAD_NAME_REGEX = /^[A-Za-z0-9._-]{1,128}$/;

const COMPRESSIBLE_EXTS = new Set(['.html', '.js', '.mjs', '.css', '.svg', '.json']);

const SECURITY_HEADERS = {
  'X-Content-Type-Options': 'nosniff',
  'Referrer-Policy': 'no-referrer',
  'X-Frame-Options': 'SAMEORIGIN',
};

export function normalizeRoomCode(raw) {
  if (typeof raw !== 'string') return '';
  return raw.trim().toUpperCase();
}

export function isValidRoomCode(code) {
  return ROOM_CODE_REGEX.test(code);
}

export function generateRoomCode(existingSet = new Set()) {
  for (let attempt = 0; attempt < 100; attempt++) {
    const bytes = crypto.randomBytes(6);
    let code = '';
    for (let i = 0; i < 6; i++) {
      code += ROOM_CODE_ALPHABET[bytes[i] % ROOM_CODE_ALPHABET.length];
    }
    if (!existingSet.has(code)) return code;
  }
  return `R${Date.now().toString(36).toUpperCase().slice(-7)}`;
}

function hashPin(pin, salt) {
  return crypto
    .createHash('sha256')
    .update(`${salt}:${pin}`)
    .digest('hex');
}

function verifyPin(pin, record) {
  if (!record.pinHash) return true;
  if (typeof pin !== 'string' || !pin.trim()) return false;
  const candidate = hashPin(pin.trim(), record.pinSalt || '');
  const a = Buffer.from(candidate, 'hex');
  const b = Buffer.from(record.pinHash, 'hex');
  if (a.length !== b.length) return false;
  return crypto.timingSafeEqual(a, b);
}

function verifyHostToken(candidate, record) {
  if (!record.hostToken || typeof candidate !== 'string') return false;
  const clean = candidate.trim();
  if (!clean) return false;
  const a = Buffer.from(clean, 'utf8');
  const b = Buffer.from(record.hostToken, 'utf8');
  if (a.length !== b.length) return false;
  return crypto.timingSafeEqual(a, b);
}

export function parsePositiveInt(val, fallback, min = 1) {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  const floored = Math.floor(n);
  return floored >= min ? floored : fallback;
}

export function parseNonNegInt(val, fallback) {
  const n = Number(val);
  if (!Number.isFinite(n) || n < 0) return fallback;
  return Math.floor(n);
}

const SEMVER_REGEX = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;

export function normalizeSemver(raw) {
  if (typeof raw !== 'string') return '';
  const trimmed = raw.trim();
  const m = trimmed.match(SEMVER_REGEX);
  if (!m) return '';
  const base = `${Number(m[1])}.${Number(m[2])}.${Number(m[3])}`;
  return m[4] ? `${base}-${m[4]}` : base;
}

export function compareSemver(a, b) {
  const ma = typeof a === 'string' ? a.trim().match(SEMVER_REGEX) : null;
  const mb = typeof b === 'string' ? b.trim().match(SEMVER_REGEX) : null;
  if (!ma && !mb) return 0;
  if (!ma) return -1;
  if (!mb) return 1;
  for (let i = 1; i <= 3; i++) {
    const na = Number(ma[i]);
    const nb = Number(mb[i]);
    if (na !== nb) return na > nb ? 1 : -1;
  }
  const preA = ma[4] || '';
  const preB = mb[4] || '';
  if (!preA && !preB) return 0;
  if (!preA) return 1; // stable release > prerelease
  if (!preB) return -1;
  const partsA = preA.split('.');
  const partsB = preB.split('.');
  const len = Math.max(partsA.length, partsB.length);
  for (let i = 0; i < len; i++) {
    const pa = partsA[i];
    const pb = partsB[i];
    if (pa === undefined) return -1;
    if (pb === undefined) return 1;
    const isNumA = /^\d+$/.test(pa);
    const isNumB = /^\d+$/.test(pb);
    if (isNumA && isNumB) {
      const na = Number(pa);
      const nb = Number(pb);
      if (na !== nb) return na > nb ? 1 : -1;
    } else if (isNumA !== isNumB) {
      return isNumA ? -1 : 1;
    } else if (pa !== pb) {
      return pa > pb ? 1 : -1;
    }
  }
  return 0;
}

export function isPrivateOrLoopbackHost(hostWithOptionalPort) {
  if (!hostWithOptionalPort || typeof hostWithOptionalPort !== 'string') return true;
  const raw = hostWithOptionalPort.trim().toLowerCase();
  const host = raw.startsWith('[')
    ? raw.slice(1, raw.indexOf(']') > 0 ? raw.indexOf(']') : raw.length)
    : raw.split(':')[0];
  if (
    !host ||
    host === 'localhost' ||
    host === '127.0.0.1' ||
    host === '::1' ||
    host === '0.0.0.0' ||
    host.endsWith('.local')
  ) {
    return true;
  }
  if (
    host.startsWith('192.168.') ||
    host.startsWith('10.') ||
    host.startsWith('169.254.') ||
    /^172\.(1[6-9]|2\d|3[01])\./.test(host) ||
    /^100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\./.test(host)
  ) {
    return true;
  }
  return false;
}

export function normalizePublicOrigin(raw) {
  if (!raw || typeof raw !== 'string') return null;
  const trimmed = raw.trim().replace(/\/+$/, '');
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    return `${parsed.protocol}//${parsed.host}`;
  } catch {
    return null;
  }
}

export function resolveRequestPublicOrigin(req, configuredPublicOrigin, trustProxy) {
  const explicit = normalizePublicOrigin(configuredPublicOrigin);
  if (explicit) return explicit;

  const headers = req?.headers || {};
  let candidateHost = '';
  let candidateProto = 'http';

  if (trustProxy) {
    const xfHost = typeof headers['x-forwarded-host'] === 'string'
      ? headers['x-forwarded-host'].split(',')[0].trim()
      : '';
    if (xfHost && SAFE_HOST_REGEX.test(xfHost)) {
      candidateHost = xfHost;
    }

    const xfProto = typeof headers['x-forwarded-proto'] === 'string'
      ? headers['x-forwarded-proto'].split(',')[0].trim().toLowerCase()
      : '';
    if (xfProto === 'https' || xfProto === 'http') {
      candidateProto = xfProto;
    } else if (typeof headers['cf-visitor'] === 'string') {
      try {
        const cf = JSON.parse(headers['cf-visitor']);
        if (cf?.scheme === 'https' || cf?.scheme === 'http') {
          candidateProto = cf.scheme;
        }
      } catch {
        // ignore invalid cf-visitor
      }
    }
  }

  if (!candidateHost) {
    const hostHeader = typeof headers.host === 'string' ? headers.host.trim() : '';
    if (hostHeader && SAFE_HOST_REGEX.test(hostHeader)) {
      candidateHost = hostHeader;
    }
  }

  if (!candidateHost || isPrivateOrLoopbackHost(candidateHost)) {
    return null;
  }

  // Strip default port if present
  const cleanHost = candidateHost.replace(
    candidateProto === 'https' ? /:443$/ : /:80$/,
    ''
  );
  return `${candidateProto}://${cleanHost}`;
}

export function getClientIp(req, trustProxy) {
  const headers = req?.headers || {};
  if (trustProxy) {
    const cfIp = typeof headers['cf-connecting-ip'] === 'string'
      ? headers['cf-connecting-ip'].trim()
      : '';
    if (cfIp) return cfIp;
    const xff = typeof headers['x-forwarded-for'] === 'string'
      ? headers['x-forwarded-for'].split(',')[0].trim()
      : '';
    if (xff) return xff;
  }
  return req?.socket?.remoteAddress || 'unknown';
}

function createSlidingWindowLimiter() {
  /** @type {Map<string, number[]>} */
  const buckets = new Map();

  function checkAndRecord(key, limit, windowMs, now = Date.now(), record = true) {
    if (!limit || limit <= 0) return { allowed: true, remaining: Infinity };
    const cutoff = now - windowMs;
    const prev = buckets.get(key) || [];
    const recent = prev.filter((ts) => ts > cutoff);
    if (recent.length >= limit) {
      buckets.set(key, recent);
      return { allowed: false, remaining: 0 };
    }
    if (record) {
      recent.push(now);
    }
    if (recent.length > 0) {
      buckets.set(key, recent);
    } else {
      buckets.delete(key);
    }
    return { allowed: true, remaining: Math.max(0, limit - recent.length) };
  }

  function recordOnly(key, windowMs, now = Date.now()) {
    const cutoff = now - windowMs;
    const prev = buckets.get(key) || [];
    const recent = prev.filter((ts) => ts > cutoff);
    recent.push(now);
    buckets.set(key, recent);
  }

  function isBlocked(key, limit, windowMs, now = Date.now()) {
    if (!limit || limit <= 0) return false;
    const cutoff = now - windowMs;
    const prev = buckets.get(key) || [];
    const recent = prev.filter((ts) => ts > cutoff);
    if (recent.length === 0) {
      buckets.delete(key);
      return false;
    }
    buckets.set(key, recent);
    return recent.length >= limit;
  }

  function clearKey(key) {
    buckets.delete(key);
  }

  function prune(maxWindowMs = 3_600_000, now = Date.now()) {
    const cutoff = now - maxWindowMs;
    for (const [k, list] of buckets.entries()) {
      const kept = list.filter((ts) => ts > cutoff);
      if (kept.length === 0) buckets.delete(k);
      else buckets.set(k, kept);
    }
  }

  return { checkAndRecord, recordOnly, isBlocked, clearKey, prune };
}

export function validateRoomPayload(room) {
  if (!room || typeof room !== 'object') {
    return { ok: false, error: '房间对象不能为空。' };
  }
  if (
    typeof room.id !== 'string' ||
    !room.id.trim() ||
    room.id.length > 120 ||
    typeof room.name !== 'string' ||
    room.name.length > 120 ||
    !Array.isArray(room.players) ||
    !Array.isArray(room.rounds) ||
    !Array.isArray(room.persistentHooks) ||
    !Array.isArray(room.settlementPayments) ||
    !room.unitPreset ||
    !Array.isArray(room.unitPreset.units) ||
    room.unitPreset.units.length === 0 ||
    !room.defaultRules ||
    typeof room.defaultRules !== 'object' ||
    !room.defaultRules.main ||
    typeof room.defaultRules.main !== 'object' ||
    !room.defaultRules.metric ||
    typeof room.defaultRules.metric !== 'object'
  ) {
    return { ok: false, error: '房间数据结构不完整，拒绝同步。' };
  }
  if (room.players.length > 50) {
    return { ok: false, error: '房间玩家数量超出系统上限，拒绝同步。' };
  }
  for (const p of room.players) {
    if (
      !p ||
      typeof p !== 'object' ||
      typeof p.id !== 'string' ||
      !p.id.trim() ||
      typeof p.name !== 'string' ||
      !p.name.trim() ||
      p.name.length > 64
    ) {
      return { ok: false, error: '房间包含损坏的玩家座位数据，拒绝同步。' };
    }
  }
  for (const u of room.unitPreset.units) {
    if (!u || !Number.isFinite(u.valueCents) || u.valueCents <= 0) {
      return { ok: false, error: '房间牧场单位换算配置异常，拒绝同步。' };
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
      return { ok: false, error: '房间包含损坏的对局记录，拒绝同步。' };
    }
    if (rd.voidScope !== 'all') {
      let sum = 0;
      for (const bd of rd.result.playerBreakdowns) {
        if (!bd || typeof bd !== 'object' || !Number.isFinite(bd.totalCents)) {
          return {
            ok: false,
            error: `第 ${rd.roundNumber} 局存在非法分值，拒绝同步。`,
          };
        }
        sum += Math.round(bd.totalCents);
      }
      if (sum !== 0) {
        return {
          ok: false,
          error: `第 ${rd.roundNumber} 局未满足零和守恒（偏差 ${sum} 分），拒绝同步。`,
        };
      }
    }
  }
  for (const pay of room.settlementPayments) {
    if (!pay || !Number.isFinite(pay.amountCents) || pay.amountCents < 0) {
      return { ok: false, error: '房间存在非法清分记录，拒绝同步。' };
    }
  }
  return { ok: true };
}

function safeNonNegInt(val) {
  const n = Number(val);
  if (!Number.isFinite(n) || n < 0) return 0;
  return Math.round(n);
}

function clampMaxSeats(raw, room) {
  const parsed = Number(raw);
  if (Number.isInteger(parsed) && parsed >= 2 && parsed <= 20) {
    return parsed;
  }
  const is10p = room?.defaultRules?.main?.mode === 'custom_10p';
  const playerCount = Array.isArray(room?.players)
    ? room.players.filter((p) => p && p.role !== 'spectator').length
    : 0;
  return Math.min(20, Math.max(is10p ? 10 : 5, playerCount || 5));
}

function normalizeVisibility(raw) {
  return raw === 'public' ? 'public' : 'private';
}

function normalizeTableStatus(raw) {
  return raw === 'settled' ? 'settled' : 'open';
}

// --- Desktop assistant (EXE) mode / grouping mirror ---------------------------------------
export const ASSISTANT_MODES = ['2+2+1', '2+2', 'solo', 'custom10'];
const ASSISTANT_MODE_LABELS = {
  '2+2+1': '2+2+1',
  '2+2': '2+2',
  solo: '个人赛',
  custom10: '十人自定义',
};
const ASSISTANT_GROUP_IDS = new Set(['A', 'B', 'C', 'OUT', 'BLUE', 'RED']);

function clampText(val, maxLen) {
  if (typeof val !== 'string') return '';
  return val.trim().slice(0, maxLen);
}

function clampIntInRange(val, min, max, fallback) {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.min(max, Math.max(min, Math.round(n)));
}

function normalizeAssistantGroup(val) {
  const g = typeof val === 'string' ? val.trim().toUpperCase() : '';
  return ASSISTANT_GROUP_IDS.has(g) ? g : '';
}

function normalizeAssistantMode(val) {
  const m = typeof val === 'string' ? val.trim() : '';
  return ASSISTANT_MODES.includes(m) ? m : '';
}

export function validateAssistantSetupPayload(raw) {
  if (!raw || typeof raw !== 'object') {
    return { ok: false, error: '分组同步载荷必须为 JSON 对象。' };
  }
  const mode = normalizeAssistantMode(raw.mode);
  if (!mode) {
    return { ok: false, error: '未知的助手对局模式。' };
  }
  const rawPlayers = Array.isArray(raw.players) ? raw.players : [];
  if (rawPlayers.length > 20) {
    return { ok: false, error: '单次分组同步玩家数量超出上限 (20)。' };
  }
  const players = [];
  for (const p of rawPlayers) {
    if (!p || typeof p !== 'object') continue;
    const name = clampText(p.name, 40);
    if (!name) continue;
    const group = mode === 'solo' ? '' : normalizeAssistantGroup(p.group);
    players.push({
      name,
      gameName: clampText(p.gameName, 40) || undefined,
      tagLine: clampText(p.tagLine, 16) || undefined,
      profileIconId: clampIntInRange(p.profileIconId, 0, 1_000_000, 0) || undefined,
      group: group || undefined,
      groupLabel: clampText(p.groupLabel, 24) || undefined,
      floor: clampIntInRange(p.floor, 0, 10, 0) || undefined,
      multiplier: clampIntInRange(p.multiplier, 1, 5, 1),
      factorPct: clampIntInRange(p.factorPct, 10, 1000, 100),
      isHost: p.isHost === true,
      excluded: p.excluded === true,
    });
  }
  const rawHooks = Array.isArray(raw.hooks) ? raw.hooks.slice(0, 20) : [];
  const hooks = [];
  for (const h of rawHooks) {
    if (!h || typeof h !== 'object') continue;
    const playerA = clampText(h.playerA, 40);
    const playerB = clampText(h.playerB, 40);
    if (!playerA || !playerB) continue;
    hooks.push({
      playerA,
      playerB,
      ratioA: clampIntInRange(h.ratioA, 10, 1000, 100),
      ratioB: clampIntInRange(h.ratioB, 10, 1000, 100),
      ratioLabel: clampText(h.ratioLabel, 24),
      usePersonalFactor: h.usePersonalFactor === true,
      singleRound: h.singleRound === true,
      active: h.active !== false,
    });
  }
  const active = raw.active === true && players.length > 0;
  const rawSoloPayout =
    typeof raw.soloPayout === 'string' ? raw.soloPayout.trim().toLowerCase() : '';
  const soloPayout =
    active &&
    mode === 'solo' &&
    (rawSoloPayout === 'grab_1' ||
      rawSoloPayout === 'head_tail' ||
      rawSoloPayout === 'winner_all' ||
      rawSoloPayout === 'keep_mid')
      ? rawSoloPayout
      : undefined;
  return {
    ok: true,
    setup: {
      active,
      mode,
      modeLabel: clampText(raw.modeLabel, 24) || ASSISTANT_MODE_LABELS[mode],
      ruleLabel: active ? clampText(raw.ruleLabel, 64) || undefined : undefined,
      soloPayout,
      formula: active ? clampText(raw.formula, 160) : '',
      groupsLocked: raw.groupsLocked === true,
      floorOrdered: raw.floorOrdered === true,
      rosterSource: clampText(raw.rosterSource, 16),
      // 新版桌面助手会把每局算好的总分推过来，网页从第一局开始就不用摆录入表
      autoScore: raw.autoScore === true,
      players: active ? players : [],
      hooks: active ? hooks : [],
      rev: safeNonNegInt(raw.rev),
      senderName: clampText(raw.senderName, 40),
      updatedAt: new Date().toISOString(),
    },
  };
}

const NIGHT_POINTS_LIMIT = 1_000_000_000;

/**
 * 桌面助手推来的「今晚结果」：每人总分、清分步骤和逐局明细，全部由桌面端算好，这里只做清洗。
 * 坏数据按条丢弃或收进合理范围，不整包拒收，避免一局异常让朋友整晚看不到总分。
 */
export function validateNightBoardPayload(raw, nowMs = Date.now()) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return { ok: false, error: '今晚结果必须为 JSON 对象。' };
  }
  const source = clampText(raw.source, 64).replace(/[^A-Za-z0-9_-]/g, '');
  if (!source) {
    return { ok: false, error: '今晚结果缺少来源标识 source。' };
  }
  const list = (val, max) =>
    (Array.isArray(val) ? val.slice(0, max) : []).filter((v) => v && typeof v === 'object');
  const count = (val) => clampIntInRange(val, 0, 1000, 0);
  const points = (val) => clampIntInRange(val, -NIGHT_POINTS_LIMIT, NIGHT_POINTS_LIMIT, 0);
  const damage = (val) => clampIntInRange(val, 0, 100_000_000, 0);

  const people = [];
  for (const p of list(raw.people, 40)) {
    const name = clampText(p.name, 40);
    if (!name) continue;
    people.push({
      name,
      games: count(p.games),
      wins: count(p.wins),
      lasts: count(p.lasts),
      net: points(p.net),
      avgDamage: damage(p.avgDamage),
      maxDamage: damage(p.maxDamage),
    });
  }
  const transfers = [];
  for (const t of list(raw.transfers, 60)) {
    const from = clampText(t.from, 40);
    const to = clampText(t.to, 40);
    const amount = points(t.amount);
    if (from && to && amount > 0) transfers.push({ from, to, amount });
  }
  const hooks = [];
  for (const h of list(raw.hooks, 60)) {
    const a = clampText(h.a, 40);
    const b = clampText(h.b, 40);
    if (!a || !b) continue;
    hooks.push({
      a,
      b,
      winsA: count(h.winsA),
      winsB: count(h.winsB),
      draws: count(h.draws),
      ratio: clampText(h.ratio, 24),
    });
  }
  const games = [];
  for (const g of list(raw.games, 100)) {
    const mode = normalizeAssistantMode(g.mode) || 'solo';
    const remake = g.remake === true;
    const players = [];
    for (const p of remake ? [] : list(g.players, 20)) {
      const name = clampText(p.name, 40);
      if (!name) continue;
      players.push({
        name,
        champion: clampText(p.champion, 24),
        group: mode === 'solo' ? '' : normalizeAssistantGroup(p.group),
        damage: damage(p.damage),
        score: damage(p.score) || undefined,
        net: points(p.net),
        hook: points(p.hook) || undefined,
        win: p.win === true,
      });
    }
    games.push({
      no: clampIntInRange(g.no, 1, 1000, games.length + 1),
      gameId: clampText(typeof g.gameId === 'number' ? String(g.gameId) : g.gameId, 40),
      time: clampText(g.time, 8),
      durationSec: clampIntInRange(g.durationSec, 0, 4 * 3600, 0),
      mode,
      queueName: clampText(g.queueName, 24),
      remake,
      winners: (Array.isArray(g.winners) ? g.winners.slice(0, 10) : [])
        .map((w) => clampText(w, 40))
        .filter(Boolean),
      note: clampText(g.note, 160),
      players,
    });
  }
  const cleared = raw.cleared === true;
  if (!cleared && games.length === 0) {
    return { ok: false, error: '今晚结果缺少对局。' };
  }
  const date = clampText(raw.date, 10);
  return {
    ok: true,
    source,
    cleared,
    takeOver: raw.takeOver === true,
    board: {
      date: /^\d{4}-\d{2}-\d{2}$/.test(date) ? date : '',
      unit: clampText(raw.unit, 12) || '分',
      ruleLabel: clampText(raw.ruleLabel, 64) || undefined,
      rounds: count(raw.rounds),
      remakes: count(raw.remakes),
      // 电脑时钟快了也不能一直占着「最新一局」
      lastGameAtMs: clampIntInRange(raw.lastGameAtMs, 0, nowMs, 0),
      people,
      transfers,
      hooks,
      games,
      text: clampText(raw.text, 6000),
      senderName: clampText(raw.senderName, 40),
    },
  };
}

export function validateMatchIngestPayload(raw) {
  if (!raw || typeof raw !== 'object') {
    return { ok: false, error: '推送战绩载荷必须为 JSON 对象。' };
  }
  if (!Array.isArray(raw.players) || raw.players.length === 0) {
    return { ok: false, error: '推送战绩缺少 players 列表。' };
  }
  if (raw.players.length > 20) {
    return { ok: false, error: '单次推送玩家数量超出上限 (20)。' };
  }

  const players = [];
  for (const p of raw.players) {
    if (!p || typeof p !== 'object') continue;
    const summonerName = String(
      p.summonerName ?? p.riotIdGameName ?? p.name ?? ''
    ).trim();
    const rawFloor = Number(p.floor);
    const floor =
      Number.isInteger(rawFloor) && rawFloor >= 1 && rawFloor <= 10
        ? rawFloor
        : undefined;
    players.push({
      summonerName: summonerName || `玩家${players.length + 1}`,
      championName:
        typeof p.championName === 'string' ? p.championName.trim() : undefined,
      championId: Number.isFinite(Number(p.championId))
        ? Number(p.championId)
        : undefined,
      floor,
      team10p:
        p.team10p === 'blue' || p.team10p === 'red'
          ? p.team10p
          : p.teamId === 100
          ? 'blue'
          : p.teamId === 200
          ? 'red'
          : undefined,
      damage: safeNonNegInt(p.damage ?? p.totalDamageDealtToChampions),
      damageTaken: safeNonNegInt(p.damageTaken ?? p.totalDamageTaken),
      gold: safeNonNegInt(p.gold ?? p.goldEarned),
      kills: safeNonNegInt(p.kills),
      deaths: safeNonNegInt(p.deaths),
      assists: safeNonNegInt(p.assists),
      healing: safeNonNegInt(p.healing ?? p.totalHeal),
      pentakills: safeNonNegInt(p.pentakills ?? p.pentaKills),
      augments: Array.isArray(p.augments)
        ? p.augments
            .map((a) => Number(a))
            .filter((a) => Number.isFinite(a) && a > 0)
        : [],
      // Optional: how the desktop assistant settled this player (nickname, group, factor).
      displayName: clampText(p.displayName, 40) || undefined,
      group: normalizeAssistantGroup(p.group) || undefined,
      groupMultiplier:
        p.groupMultiplier !== undefined ? clampIntInRange(p.groupMultiplier, 1, 5, 1) : undefined,
      factorPct:
        p.factorPct !== undefined ? clampIntInRange(p.factorPct, 10, 1000, 100) : undefined,
      excluded: p.excluded === true ? true : undefined,
    });
  }

  if (players.length === 0) {
    return { ok: false, error: '没有解析到有效的玩家数据。' };
  }

  const matchOutcome =
    raw.matchOutcome === 'win' ||
    raw.matchOutcome === 'loss' ||
    raw.matchOutcome === 'custom'
      ? raw.matchOutcome
      : 'win';

  const bannedAugmentsDetected = Array.isArray(raw.bannedAugmentsDetected)
    ? raw.bannedAugmentsDetected
        .filter(
          (item) =>
            item &&
            typeof item === 'object' &&
            Number.isFinite(Number(item.augmentId))
        )
        .map((item) => ({
          summonerName: String(item.summonerName || '').trim(),
          augmentId: Number(item.augmentId),
          cnName: String(item.cnName || ''),
        }))
    : [];

  const assistantMode = normalizeAssistantMode(raw.assistantMode) || undefined;
  const rawSoloPayout =
    typeof raw.assistantSoloPayout === 'string'
      ? raw.assistantSoloPayout.trim().toLowerCase()
      : '';
  const assistantSoloPayout =
    assistantMode === 'solo' &&
    (rawSoloPayout === 'grab_1' ||
      rawSoloPayout === 'head_tail' ||
      rawSoloPayout === 'winner_all' ||
      rawSoloPayout === 'keep_mid')
      ? rawSoloPayout
      : undefined;

  return {
    ok: true,
    ingest: {
      id: `ingest_${Date.now()}_${crypto.randomBytes(3).toString('hex')}`,
      source:
        raw.source === 'lcu' || raw.source === 'ocr' || raw.source === 'manual'
          ? raw.source
          : 'lcu',
      gameId: raw.gameId !== undefined && raw.gameId !== null ? String(raw.gameId).trim() : '',
      queueName: typeof raw.queueName === 'string' ? raw.queueName.trim() : '极地大乱斗',
      gameDurationSec: safeNonNegInt(raw.gameDurationSec),
      matchOutcome,
      createdAt: new Date().toISOString(),
      players,
      bannedAugmentsDetected,
      assistantMode,
      assistantModeLabel: clampText(raw.assistantModeLabel, 24) || undefined,
      assistantSoloPayout,
      winnerLabels: Array.isArray(raw.winnerLabels)
        ? raw.winnerLabels
            .slice(0, 10)
            .map((w) => clampText(w, 40))
            .filter(Boolean)
        : undefined,
      consumed: false,
    },
  };
}

export function validateLiveTelemetryPayload(raw) {
  if (!raw || typeof raw !== 'object') {
    return { ok: false, error: '实时对局遥测载荷必须为 JSON 对象。' };
  }

  const rawPlayers = Array.isArray(raw.players) ? raw.players : [];
  if (rawPlayers.length > 20) {
    return { ok: false, error: '单次实时遥测玩家数量超出上限 (20)。' };
  }

  const players = [];
  for (const p of rawPlayers) {
    if (!p || typeof p !== 'object') continue;
    const summonerName = String(
      p.summonerName ?? p.riotIdGameName ?? p.name ?? ''
    )
      .trim()
      .slice(0, 64);
    const rawFloor = Number(p.floor);
    const floor =
      Number.isInteger(rawFloor) && rawFloor >= 1 && rawFloor <= 10
        ? rawFloor
        : undefined;
    const rawRespawn = Number(p.respawnTimerSec ?? p.respawnTimer ?? 0);
    const respawnTimerSec =
      Number.isFinite(rawRespawn) && rawRespawn > 0
        ? Math.min(600, Math.round(rawRespawn * 10) / 10)
        : 0;

    // Optional future-ready passthrough: only set if explicitly numeric and non-negative
    const rawDmg = p.damageDealtToChampions ?? p.totalDamageDealtToChampions;
    const damageDealtToChampions =
      rawDmg !== undefined &&
      rawDmg !== null &&
      rawDmg !== '' &&
      Number.isFinite(Number(rawDmg)) &&
      Number(rawDmg) >= 0
        ? Math.round(Number(rawDmg))
        : undefined;

    players.push({
      summonerName: summonerName || `玩家${players.length + 1}`,
      championName:
        typeof p.championName === 'string' && p.championName.trim()
          ? p.championName.trim().slice(0, 48)
          : undefined,
      team10p:
        p.team10p === 'blue' || p.team10p === 'red'
          ? p.team10p
          : p.team === 'ORDER' || p.teamId === 100
          ? 'blue'
          : p.team === 'CHAOS' || p.teamId === 200
          ? 'red'
          : undefined,
      floor,
      level: Math.min(30, safeNonNegInt(p.level)),
      kills: safeNonNegInt(p.kills),
      deaths: safeNonNegInt(p.deaths),
      assists: safeNonNegInt(p.assists),
      cs: safeNonNegInt(p.cs ?? p.creepScore),
      itemGold: safeNonNegInt(p.itemGold),
      isDead: Boolean(p.isDead),
      respawnTimerSec,
      pentakills: safeNonNegInt(p.pentakills ?? p.pentaKills),
      ...(damageDealtToChampions !== undefined ? { damageDealtToChampions } : {}),
    });
  }

  const rawEvents = Array.isArray(raw.recentEvents) ? raw.recentEvents : [];
  const recentEvents = [];
  for (const ev of rawEvents.slice(-12)) {
    if (!ev || typeof ev !== 'object') continue;
    const summary = String(ev.summary || ev.eventName || '').trim().slice(0, 120);
    if (!summary) continue;
    const rawTime = Number(ev.eventTimeSec ?? ev.eventTime ?? 0);
    recentEvents.push({
      eventName: String(ev.eventName || 'Event').trim().slice(0, 40),
      eventTimeSec:
        Number.isFinite(rawTime) && rawTime >= 0 ? Math.round(rawTime) : 0,
      killerName:
        typeof ev.killerName === 'string' && ev.killerName.trim()
          ? ev.killerName.trim().slice(0, 64)
          : undefined,
      victimName:
        typeof ev.victimName === 'string' && ev.victimName.trim()
          ? ev.victimName.trim().slice(0, 64)
          : undefined,
      killStreak:
        Number.isFinite(Number(ev.killStreak)) && Number(ev.killStreak) > 0
          ? Math.round(Number(ev.killStreak))
          : undefined,
      summary,
    });
  }

  const active = raw.active !== undefined ? Boolean(raw.active) : players.length > 0;
  const phase =
    typeof raw.phase === 'string' && raw.phase.trim()
      ? raw.phase.trim().slice(0, 32)
      : active
      ? 'InProgress'
      : 'None';
  const source =
    raw.source === 'liveclient' || raw.source === 'lcu' || raw.source === 'demo'
      ? raw.source
      : 'liveclient';
  const rawGameTime = Number(raw.gameTimeSec ?? raw.gameTime ?? 0);
  const gameTimeSec =
    Number.isFinite(rawGameTime) && rawGameTime >= 0
      ? Math.round(rawGameTime)
      : 0;
  const damageAvailable = players.some(
    (p) => typeof p.damageDealtToChampions === 'number'
  );

  return {
    ok: true,
    telemetry: {
      active,
      phase,
      source,
      gameMode:
        typeof raw.gameMode === 'string'
          ? raw.gameMode.trim().slice(0, 40)
          : 'ARAM',
      mapName:
        typeof raw.mapName === 'string'
          ? raw.mapName.trim().slice(0, 64)
          : '嚎哭深渊',
      gameTimeSec,
      isDemo: Boolean(raw.isDemo) || source === 'demo',
      damageAvailable,
      activePlayerName:
        typeof raw.activePlayerName === 'string' && raw.activePlayerName.trim()
          ? raw.activePlayerName.trim().slice(0, 64)
          : undefined,
      senderName:
        typeof raw.senderName === 'string' && raw.senderName.trim()
          ? raw.senderName.trim().slice(0, 64)
          : undefined,
      updatedAt: new Date().toISOString(),
      players,
      recentEvents,
    },
  };
}

export function scoreLanInterface(name, address) {
  let score = 0;
  const lower = String(name || '').toLowerCase();
  if (/^(wlan|wi-fi|wifi|ethernet|以太网|en0|eth0)/.test(lower)) score += 50;
  if (/(vmware|vmnet|virtualbox|vbox|vethernet|wsl|hyper-v|docker|br-)/.test(lower)) {
    score -= 60;
  }
  if (/(tailscale|zerotier|wireguard)/.test(lower)) score += 10;
  if (address.startsWith('192.168.')) score += 30;
  else if (address.startsWith('10.')) score += 25;
  else if (/^172\.(1[6-9]|2\d|3[01])\./.test(address)) score += 15;
  return score;
}

export function getLanIpv4Addresses() {
  const interfaces = os.networkInterfaces();
  const addresses = [];
  for (const [name, entries] of Object.entries(interfaces)) {
    if (!entries) continue;
    for (const info of entries) {
      if (info.family === 'IPv4' && !info.internal) {
        if (info.address.startsWith('169.254.')) continue;
        addresses.push({
          name,
          address: info.address,
        });
      }
    }
  }
  addresses.sort(
    (a, b) =>
      scoreLanInterface(b.name, b.address) - scoreLanInterface(a.name, a.address)
  );
  return addresses;
}

function sendJson(res, statusCode, payload) {
  if (!res || res.writableEnded || res.destroyed || res.headersSent) return;
  const body = JSON.stringify(payload);
  res.writeHead(statusCode, {
    ...SECURITY_HEADERS,
    'Content-Type': 'application/json; charset=utf-8',
    'Cache-Control': 'no-store',
    'CDN-Cache-Control': 'no-store',
    'Access-Control-Allow-Origin': '*',
    'Access-Control-Allow-Methods': 'GET, POST, PUT, PATCH, DELETE, OPTIONS',
    'Access-Control-Allow-Headers': 'Content-Type, X-Room-Pin, X-Client-Id, X-Host-Token, X-Assistant-Version',
  });
  res.end(body);
}

function readJsonBody(req, maxBodyBytes) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    let settled = false;

    const finishResolve = (val) => {
      if (settled) return;
      settled = true;
      resolve(val);
    };
    const finishReject = (err) => {
      if (settled) return;
      settled = true;
      reject(err);
    };

    req.on('data', (chunk) => {
      if (settled) return;
      total += chunk.length;
      if (total > maxBodyBytes) {
        const err = new Error('PAYLOAD_TOO_LARGE');
        err.statusCode = 413;
        finishReject(err);
        req.resume();
        return;
      }
      chunks.push(chunk);
    });

    req.on('end', () => {
      if (settled) return;
      const text = Buffer.concat(chunks).toString('utf8').trim();
      if (!text) {
        finishResolve({});
        return;
      }
      try {
        finishResolve(JSON.parse(text));
      } catch {
        const err = new Error('INVALID_JSON');
        err.statusCode = 400;
        finishReject(err);
      }
    });

    req.on('error', (err) => {
      const clientErr =
        err instanceof Error ? err : new Error(String(err || 'CLIENT_ABORTED'));
      if (!clientErr.statusCode) {
        clientErr.statusCode = 400;
      }
      clientErr.clientAborted = true;
      finishReject(clientErr);
    });

    req.on('close', () => {
      if (!settled && !req.complete) {
        const err = new Error('CLIENT_ABORTED');
        err.statusCode = 400;
        err.clientAborted = true;
        finishReject(err);
      }
    });
  });
}

function writeSseEvent(res, eventName, data) {
  if (!res || res.writableEnded || res.destroyed) return false;
  try {
    res.write(`event: ${eventName}\ndata: ${JSON.stringify(data)}\n\n`);
    return true;
  } catch {
    return false;
  }
}

function formatUnitSummary(room) {
  const units = Array.isArray(room?.unitPreset?.units) ? room.unitPreset.units : [];
  if (units.length === 0) return '积分';
  const sorted = [...units].sort((a, b) => a.valueCents - b.valueCents);
  const smallest = sorted[0];
  const names = sorted.map((u) => u.name).join('/');
  const smallestVal = Math.round(smallest.valueCents) / 100;
  return `${names} (1${smallest.name}=${smallestVal})`;
}

export function normalizeReleaseNotice(raw, nowMs = Date.now()) {
  if (!raw || typeof raw !== 'object') return null;
  const id = typeof raw.id === 'string' ? raw.id.trim().slice(0, 80) : '';
  const title = typeof raw.title === 'string' ? raw.title.trim().slice(0, 120) : '';
  const body = typeof raw.body === 'string' ? raw.body.trim().slice(0, 600) : '';
  if (!id || (!title && !body)) return null;
  const rawLevel = typeof raw.level === 'string' ? raw.level.trim().toLowerCase() : 'info';
  const level = rawLevel === 'important' ? 'important' : 'info';
  const expiresAt = typeof raw.expiresAt === 'string' ? raw.expiresAt.trim() : '';
  if (expiresAt) {
    const parsed = Date.parse(expiresAt);
    if (!Number.isFinite(parsed) || parsed <= nowMs) return null;
  }
  return {
    id,
    level,
    title,
    body,
    ...(expiresAt ? { expiresAt } : {}),
  };
}

export function createSyncServer(options = {}) {
  const dataDir = options.dataDir ?? null;
  const staticDir = options.staticDir ? path.resolve(options.staticDir) : null;
  const downloadsDir = options.downloadsDir ? path.resolve(options.downloadsDir) : null;
  const maxBodyBytes = parsePositiveInt(options.maxBodyBytes, 2 * 1024 * 1024, 1024);
  const heartbeatMs = parsePositiveInt(options.heartbeatMs, 15_000, 1_000);
  const configuredPublicOrigin = normalizePublicOrigin(options.publicOrigin || null);
  const deployMode =
    options.deployMode === 'cloud' || Boolean(configuredPublicOrigin)
      ? 'cloud'
      : 'local';
  const trustProxy =
    options.trustProxy !== undefined
      ? Boolean(options.trustProxy)
      : deployMode === 'cloud';
  const maxRooms = parsePositiveInt(options.maxRooms, 500, 1);
  const roomTtlMs = parseNonNegInt(options.roomTtlMs, 14 * 24 * 60 * 60 * 1000);
  const settledRoomTtlMs = parseNonNegInt(
    options.settledRoomTtlMs,
    7 * 24 * 60 * 60 * 1000
  );
  const maxSseClientsPerRoom = parsePositiveInt(options.maxSseClientsPerRoom, 50, 1);
  const maxTotalSseClients = parsePositiveInt(options.maxTotalSseClients, 1000, 1);
  const assistantSetupKeepaliveMs = parsePositiveInt(
    options.assistantSetupKeepaliveMs,
    2 * 60_000,
    50
  );
  // 桌面助手每 5 分钟至少报到一次；超过两轮没来，才允许另一台电脑接着算分。
  const nightBoardHoldMs = parsePositiveInt(options.nightBoardHoldMs, 12 * 60_000);
  const assistantClientKeepaliveMs = parsePositiveInt(
    options.assistantClientKeepaliveMs,
    10 * 60_000,
    50
  );
  const rateLimitCfg = {
    disabled: Boolean(options.rateLimits?.disabled),
    createRoomPerHour: parseNonNegInt(options.rateLimits?.createRoomPerHour, 60),
    writePerMin: parseNonNegInt(options.rateLimits?.writePerMin, 240),
    telemetryPerMin: parseNonNegInt(options.rateLimits?.telemetryPerMin, 600),
    pinFailPer10Min: parseNonNegInt(options.rateLimits?.pinFailPer10Min, 20),
  };

  const startedAt = Date.now();
  const metrics = {
    roomsCreated: 0,
    ingestsReceived: 0,
    downloadsServed: 0,
    errors5xx: 0,
  };
  function noteRouteError(route, code, err) {
    if (code >= 500) {
      metrics.errors5xx += 1;
      console.error(`[sync-server] ${route} 5xx:`, err?.message || err);
    }
  }
  const limiter = createSlidingWindowLimiter();

  /** @type {Map<string, any>} */
  const rooms = new Map();
  /** @type {Map<string, any>} */
  const liveTelemetryByRoom = new Map();
  /** Latest mode / grouping mirrored from the host's desktop assistant (in memory, re-sent every 45s). */
  /** @type {Map<string, any>} */
  const assistantSetupByRoom = new Map();
  /** Last wall-clock ms when assistant_setup was broadcast over SSE for each room (keeps client 5m expiry fresh). */
  /** @type {Map<string, number>} */
  const assistantSetupLastBroadcastAtByRoom = new Map();
  /** Ephemeral connected desktop assistant version metadata per room (never persisted to disk). */
  /** @type {Map<string, { version: string, isLegacy: boolean, senderName: string, seenAt: string, lastBroadcastAtMs?: number, lastBroadcast?: { version: string, isLegacy: boolean, outdated: boolean, latestVersion: string } }>} */
  const assistantClientByRoom = new Map();
  /** @type {Map<string, Set<{ res: http.ServerResponse, clientId: string, nickname: string, role: string, connectedAt: string }>>} */
  const sseByRoom = new Map();
  /** @type {Map<string, { mtimeMs: number, size: number, gzip: Buffer }>} */
  const staticGzipCache = new Map();
  /** @type {Map<string, { mtimeMs: number, ctimeMs: number, ino: number, size: number, sha256: string }>} */
  const downloadShaCache = new Map();
  let releaseJsonCache = { path: '', mtimeMs: 0, ctimeMs: 0, ino: 0, size: 0, data: null };
  let webBuildCache = { path: '', mtimeMs: 0, ctimeMs: 0, ino: 0, size: 0, buildId: null, updatedAt: null };

  function getDownloadFileSha256(filePath, stat) {
    const cached = downloadShaCache.get(filePath);
    if (
      cached &&
      cached.mtimeMs === stat.mtimeMs &&
      cached.ctimeMs === stat.ctimeMs &&
      cached.ino === stat.ino &&
      cached.size === stat.size
    ) {
      return cached.sha256;
    }
    const hash = crypto.createHash('sha256');
    const fd = fs.openSync(filePath, 'r');
    try {
      const buf = Buffer.allocUnsafe(64 * 1024);
      let bytesRead = 0;
      while ((bytesRead = fs.readSync(fd, buf, 0, buf.length, null)) > 0) {
        hash.update(buf.subarray(0, bytesRead));
      }
    } finally {
      fs.closeSync(fd);
    }
    const sha256 = hash.digest('hex');
    if (downloadShaCache.size >= 32) {
      downloadShaCache.clear();
    }
    downloadShaCache.set(filePath, {
      mtimeMs: stat.mtimeMs,
      ctimeMs: stat.ctimeMs,
      ino: stat.ino,
      size: stat.size,
      sha256,
    });
    return sha256;
  }

  function readReleaseManifestFile() {
    if (!downloadsDir) return null;
    const manifestPath = path.join(downloadsDir, 'release.json');
    try {
      const stat = fs.statSync(manifestPath);
      if (!stat.isFile()) return null;
      if (
        releaseJsonCache.path === manifestPath &&
        releaseJsonCache.mtimeMs === stat.mtimeMs &&
        releaseJsonCache.ctimeMs === stat.ctimeMs &&
        releaseJsonCache.ino === stat.ino &&
        releaseJsonCache.size === stat.size
      ) {
        return releaseJsonCache.data;
      }
      const raw = fs.readFileSync(manifestPath, 'utf8').replace(/^\uFEFF/, '');
      const parsed = JSON.parse(raw);
      const data = parsed && typeof parsed === 'object' ? parsed : null;
      releaseJsonCache = {
        path: manifestPath,
        mtimeMs: stat.mtimeMs,
        ctimeMs: stat.ctimeMs,
        ino: stat.ino,
        size: stat.size,
        data,
      };
      return data;
    } catch {
      return null;
    }
  }

  function getWebBuildInfo() {
    if (!staticDir) return { buildId: null, updatedAt: null };
    const indexPath = path.join(staticDir, 'index.html');
    try {
      const stat = fs.statSync(indexPath);
      if (!stat.isFile()) return { buildId: null, updatedAt: null };
      if (
        webBuildCache.path === indexPath &&
        webBuildCache.mtimeMs === stat.mtimeMs &&
        webBuildCache.ctimeMs === stat.ctimeMs &&
        webBuildCache.ino === stat.ino &&
        webBuildCache.size === stat.size
      ) {
        return {
          buildId: webBuildCache.buildId,
          updatedAt: webBuildCache.updatedAt,
        };
      }
      const sha = getDownloadFileSha256(indexPath, stat);
      const buildId = sha.slice(0, 12);
      const updatedAt = new Date(stat.mtimeMs).toISOString();
      webBuildCache = {
        path: indexPath,
        mtimeMs: stat.mtimeMs,
        ctimeMs: stat.ctimeMs,
        ino: stat.ino,
        size: stat.size,
        buildId,
        updatedAt,
      };
      return { buildId, updatedAt };
    } catch {
      return { buildId: null, updatedAt: null };
    }
  }

  function getDesktopReleaseInfo(reqOrigin = null) {
    const manifest = readReleaseManifestFile();
    const preferredName =
      typeof manifest?.filename === 'string' && SAFE_DOWNLOAD_NAME_REGEX.test(manifest.filename)
        ? manifest.filename
        : 'HexAramAssistant.exe';

    let exePath = downloadsDir ? path.join(downloadsDir, preferredName) : '';
    let exeStat = null;
    if (exePath) {
      try {
        const st = fs.statSync(exePath);
        if (st.isFile()) exeStat = st;
      } catch {
        exeStat = null;
      }
    }

    if (!exeStat) {
      return {
        available: false,
        version: normalizeSemver(manifest?.version || ''),
        filename: preferredName,
        size: 0,
        sha256: '',
        publishedAt: typeof manifest?.publishedAt === 'string' ? manifest.publishedAt : '',
        updatedAt: '',
        url: '',
        downloadUrl: '',
        sha256Url: '',
        highlights: typeof manifest?.highlights === 'string' ? manifest.highlights.trim() : '',
        notes: Array.isArray(manifest?.notes)
          ? manifest.notes.filter((n) => typeof n === 'string' && n.trim()).map((n) => n.trim()).slice(0, 20)
          : [],
        releasePageUrl: typeof manifest?.releasePageUrl === 'string' ? manifest.releasePageUrl.trim() : '',
        mirrors: [],
        minAutoUpdateVersion: normalizeSemver(manifest?.minAutoUpdateVersion || '') || '2.2.0',
      };
    }

    const actualSha256 = getDownloadFileSha256(exePath, exeStat);
    const manifestSha =
      typeof manifest?.sha256 === 'string' ? manifest.sha256.trim().toLowerCase() : '';
    const shaMatchesManifest = !manifestSha || manifestSha === actualSha256;
    const version = normalizeSemver(manifest?.version || '');
    const relUrl = `/downloads/${encodeURIComponent(preferredName)}`;
    const cacheBustedRel = `${relUrl}?v=${actualSha256.slice(0, 12)}`;
    const downloadUrl = reqOrigin ? `${reqOrigin}${cacheBustedRel}` : cacheBustedRel;
    const shaFile = path.join(downloadsDir, `${preferredName}.sha256`);
    const sha256Url = fs.existsSync(shaFile)
      ? `/downloads/${encodeURIComponent(`${preferredName}.sha256`)}`
      : '';

    const mirrors =
      shaMatchesManifest && Array.isArray(manifest?.mirrors)
        ? manifest.mirrors
            .filter((u) => typeof u === 'string' && /^https:\/\//i.test(u.trim()))
            .map((u) => u.trim())
            .slice(0, 6)
        : [];

    return {
      available: true,
      version,
      filename: preferredName,
      size: exeStat.size,
      sha256: actualSha256,
      publishedAt:
        typeof manifest?.publishedAt === 'string' && manifest.publishedAt.trim()
          ? manifest.publishedAt.trim()
          : new Date(exeStat.mtimeMs).toISOString(),
      updatedAt: new Date(exeStat.mtimeMs).toISOString(),
      url: relUrl,
      downloadUrl,
      sha256Url,
      highlights: typeof manifest?.highlights === 'string' ? manifest.highlights.trim() : '',
      notes: Array.isArray(manifest?.notes)
        ? manifest.notes.filter((n) => typeof n === 'string' && n.trim()).map((n) => n.trim()).slice(0, 20)
        : [],
      releasePageUrl:
        typeof manifest?.releasePageUrl === 'string' ? manifest.releasePageUrl.trim() : '',
      mirrors,
      minAutoUpdateVersion: normalizeSemver(manifest?.minAutoUpdateVersion || '') || '2.2.0',
    };
  }

  function listDownloadArtifacts() {
    if (!downloadsDir || !fs.existsSync(downloadsDir)) return [];
    let entries;
    try {
      entries = fs.readdirSync(downloadsDir);
    } catch {
      return [];
    }
    const manifest = readReleaseManifestFile();
    const manifestVer = normalizeSemver(manifest?.version || '');
    const manifestHighlights =
      typeof manifest?.highlights === 'string' ? manifest.highlights.trim() : '';
    const manifestNotes = Array.isArray(manifest?.notes)
      ? manifest.notes.filter((n) => typeof n === 'string' && n.trim()).map((n) => n.trim()).slice(0, 20)
      : [];
    const manifestPublishedAt =
      typeof manifest?.publishedAt === 'string' ? manifest.publishedAt.trim() : '';

    const files = [];
    for (const name of entries) {
      if (
        name.startsWith('.') ||
        name.endsWith('.tmp') ||
        name.endsWith('.sha256') ||
        name.endsWith('.json') ||
        !SAFE_DOWNLOAD_NAME_REGEX.test(name)
      ) {
        continue;
      }
      const fullPath = path.join(downloadsDir, name);
      try {
        const stat = fs.statSync(fullPath);
        if (!stat.isFile()) continue;
        const sha256 = getDownloadFileSha256(fullPath, stat);
        const item = {
          filename: name,
          size: stat.size,
          sha256,
          updatedAt: new Date(stat.mtimeMs).toISOString(),
          url: `/downloads/${encodeURIComponent(name)}`,
        };
        if (name.toLowerCase().endsWith('.exe') && manifestVer) {
          item.version = manifestVer;
          if (manifestHighlights) item.highlights = manifestHighlights;
          if (manifestNotes.length > 0) item.notes = manifestNotes;
          if (manifestPublishedAt) item.publishedAt = manifestPublishedAt;
        }
        files.push(item);
      } catch {
        // ignore unreadable entries
      }
    }
    files.sort((a, b) => a.filename.localeCompare(b.filename));
    return files;
  }

  function parseSingleByteRange(rangeHeader, totalSize) {
    if (typeof rangeHeader !== 'string' || !rangeHeader.startsWith('bytes=')) {
      return null;
    }
    const spec = rangeHeader.slice(6).split(',')[0].trim();
    const m = spec.match(/^(\d*)-(\d*)$/);
    if (!m || (m[1] === '' && m[2] === '')) {
      return { invalid: true };
    }
    if (totalSize <= 0) {
      return { invalid: true };
    }
    let start;
    let end;
    if (m[1] === '') {
      const suffix = Number(m[2]);
      if (!Number.isSafeInteger(suffix) || suffix <= 0) return { invalid: true };
      start = Math.max(0, totalSize - suffix);
      end = totalSize - 1;
    } else if (m[2] === '') {
      start = Number(m[1]);
      end = totalSize - 1;
    } else {
      start = Number(m[1]);
      end = Number(m[2]);
    }
    if (
      !Number.isSafeInteger(start) ||
      !Number.isSafeInteger(end) ||
      start < 0 ||
      start >= totalSize ||
      end < start
    ) {
      return { invalid: true };
    }
    if (end >= totalSize) {
      end = totalSize - 1;
    }
    return { invalid: false, start, end };
  }

  function serveDownloadFile(req, res, filePath, filename, stat, method, inline = false) {
    const ext = path.extname(filename).toLowerCase();
    const contentType = MIME_TYPES[ext] || 'application/octet-stream';
    const sha256 = getDownloadFileSha256(filePath, stat);
    const etag = `"${sha256.slice(0, 16)}"`;
    const disposition = inline ? 'inline' : 'attachment';
    const baseHeaders = {
      ...SECURITY_HEADERS,
      'Content-Type': contentType,
      'Content-Disposition': `${disposition}; filename="${filename}"`,
      'Accept-Ranges': 'bytes',
      'Cache-Control': 'no-cache, must-revalidate',
      'CDN-Cache-Control': 'no-store',
      ETag: etag,
      'X-Content-Sha256': sha256,
    };

    const rangeHeader =
      typeof req.headers.range === 'string' ? req.headers.range.trim() : '';
    if (rangeHeader) {
      const parsedRange = parseSingleByteRange(rangeHeader, stat.size);
      if (parsedRange?.invalid) {
        res.writeHead(416, {
          ...SECURITY_HEADERS,
          'Content-Range': `bytes */${stat.size}`,
        });
        res.end();
        return;
      }
      if (parsedRange && !parsedRange.invalid) {
        const { start, end } = parsedRange;
        const chunkLen = end - start + 1;
        res.writeHead(206, {
          ...baseHeaders,
          'Content-Range': `bytes ${start}-${end}/${stat.size}`,
          'Content-Length': chunkLen,
        });
        if (method === 'HEAD') {
          res.end();
          return;
        }
        const stream = fs.createReadStream(filePath, { start, end });
        res.on('close', () => {
          if (!stream.destroyed) stream.destroy();
        });
        stream.on('error', () => {
          if (!res.headersSent) {
            sendJson(res, 500, { error: '下载文件读取失败。' });
          } else {
            res.destroy();
          }
        });
        stream.pipe(res);
        return;
      }
    }

    res.writeHead(200, {
      ...baseHeaders,
      'Content-Length': stat.size,
    });
    if (method === 'HEAD' || stat.size === 0) {
      res.end();
      return;
    }
    const stream = fs.createReadStream(filePath);
    res.on('close', () => {
      if (!stream.destroyed) stream.destroy();
    });
    stream.on('error', () => {
      if (!res.headersSent) {
        sendJson(res, 500, { error: '下载文件读取失败。' });
      } else {
        res.destroy();
      }
    });
    stream.pipe(res);
  }

  function serveStaticFile(req, res, filePath, stat, method, cacheControl) {
    const ext = path.extname(filePath).toLowerCase();
    const contentType = MIME_TYPES[ext] || 'application/octet-stream';
    const acceptEncoding =
      typeof req.headers['accept-encoding'] === 'string'
        ? req.headers['accept-encoding'].toLowerCase()
        : '';
    const canGzip =
      COMPRESSIBLE_EXTS.has(ext) &&
      stat.size >= 1024 &&
      stat.size <= 5 * 1024 * 1024 &&
      acceptEncoding.includes('gzip');

    if (canGzip) {
      try {
        let cached = staticGzipCache.get(filePath);
        if (!cached || cached.mtimeMs !== stat.mtimeMs || cached.size !== stat.size) {
          const raw = fs.readFileSync(filePath);
          const gzip = zlib.gzipSync(raw, { level: 6 });
          if (staticGzipCache.size >= 64) {
            staticGzipCache.clear();
          }
          cached = { mtimeMs: stat.mtimeMs, size: stat.size, gzip };
          staticGzipCache.set(filePath, cached);
        }
        res.writeHead(200, {
          ...SECURITY_HEADERS,
          'Content-Type': contentType,
          'Content-Encoding': 'gzip',
          'Content-Length': cached.gzip.length,
          Vary: 'Accept-Encoding',
          'Cache-Control': cacheControl,
        });
        res.end(method === 'HEAD' ? undefined : cached.gzip);
        return;
      } catch {
        // Fallback to raw streaming if compression fails
      }
    }

    const headers = {
      ...SECURITY_HEADERS,
      'Content-Type': contentType,
      'Content-Length': stat.size,
      'Cache-Control': cacheControl,
    };
    if (COMPRESSIBLE_EXTS.has(ext)) {
      headers.Vary = 'Accept-Encoding';
    }
    res.writeHead(200, headers);
    if (method === 'HEAD') {
      res.end();
    } else {
      const stream = fs.createReadStream(filePath);
      res.on('close', () => {
        if (!stream.destroyed) stream.destroy();
      });
      stream.on('error', () => {
        if (!res.headersSent) {
          sendJson(res, 500, { error: '静态文件读取失败。' });
        } else {
          res.destroy();
        }
      });
      stream.pipe(res);
    }
  }

  if (dataDir) {
    fs.mkdirSync(dataDir, { recursive: true });
    for (const file of fs.readdirSync(dataDir)) {
      // Remove leftover atomic tmp files from any prior abrupt crash
      if (file.endsWith('.tmp')) {
        try {
          fs.unlinkSync(path.join(dataDir, file));
        } catch {
          // ignore cleanup failure
        }
        continue;
      }
      if (!file.endsWith('.json')) continue;
      const code = normalizeRoomCode(file.slice(0, -5));
      if (!isValidRoomCode(code)) continue;
      try {
        const parsed = JSON.parse(
          fs.readFileSync(path.join(dataDir, file), 'utf8')
        );
        if (parsed && parsed.room && validateRoomPayload(parsed.room).ok) {
          const updatedAt = parsed.updatedAt || new Date().toISOString();
          rooms.set(code, {
            roomCode: code,
            version: Number.isInteger(parsed.version) ? parsed.version : 1,
            createdAt: parsed.createdAt || updatedAt,
            updatedAt,
            lastActiveAt: parsed.lastActiveAt || updatedAt,
            visibility: normalizeVisibility(parsed.visibility),
            status: normalizeTableStatus(parsed.status),
            settledAt: parsed.settledAt || null,
            hostNickname:
              typeof parsed.hostNickname === 'string'
                ? parsed.hostNickname.trim().slice(0, 24)
                : '',
            maxSeats: clampMaxSeats(parsed.maxSeats, parsed.room),
            hostToken:
              typeof parsed.hostToken === 'string' && parsed.hostToken.trim()
                ? parsed.hostToken.trim()
                : null,
            pinSalt: parsed.pinSalt || null,
            pinHash: parsed.pinHash || null,
            room: parsed.room,
            pendingIngests: Array.isArray(parsed.pendingIngests)
              ? parsed.pendingIngests
              : [],
            nightBoard: restoreNightBoard(parsed.nightBoard),
          });
        }
      } catch {
        // Ignore corrupted persisted room files safely
      }
    }
  }

  // { source, seenAt, updatedAt, board }：随房间落盘，主机电脑关机后朋友仍能看到今晚结果。
  function restoreNightBoard(saved) {
    if (!saved || typeof saved !== 'object') return null;
    const validated = validateNightBoardPayload({ ...saved.board, source: saved.source });
    if (!validated.ok) return null;
    const updatedAt = Number.isFinite(Date.parse(saved.updatedAt))
      ? saved.updatedAt
      : new Date().toISOString();
    return {
      source: validated.source,
      seenAt: Number.isFinite(Date.parse(saved.seenAt)) ? saved.seenAt : updatedAt,
      updatedAt,
      board: validated.board,
    };
  }

  function buildPublicNightBoard(record) {
    const held = record.nightBoard;
    return held ? { ...held.board, updatedAt: held.updatedAt } : null;
  }

  function persistRoom(record) {
    if (!dataDir) return;
    if (rooms.get(record.roomCode) !== record) return;
    const target = path.join(dataDir, `${record.roomCode}.json`);
    const tmp = `${target}.${process.pid}.${Date.now()}.${crypto.randomBytes(2).toString('hex')}.tmp`;
    try {
      fs.writeFileSync(tmp, JSON.stringify(record), 'utf8');
      fs.renameSync(tmp, target);
    } catch (err) {
      try {
        if (fs.existsSync(tmp)) fs.unlinkSync(tmp);
      } catch {
        // ignore cleanup error
      }
      throw err;
    }
  }

  function deletePersistedRoom(roomCode) {
    if (!dataDir) return;
    const target = path.join(dataDir, `${roomCode}.json`);
    try {
      if (fs.existsSync(target)) {
        fs.unlinkSync(target);
      }
    } catch {
      // ignore
    }
  }

  function getTotalSseClients() {
    let total = 0;
    for (const set of sseByRoom.values()) total += set.size;
    return total;
  }

  function getParticipants(roomCode) {
    const clients = sseByRoom.get(roomCode);
    if (!clients) return [];
    const byClientId = new Map();
    for (const c of clients) {
      byClientId.set(c.clientId, {
        clientId: c.clientId,
        nickname: c.nickname,
        role: c.role,
        connectedAt: c.connectedAt,
      });
    }
    return Array.from(byClientId.values());
  }

  function broadcast(roomCode, eventName, payload) {
    const clients = sseByRoom.get(roomCode);
    if (!clients || clients.size === 0) return;
    let removedDead = false;
    for (const c of Array.from(clients)) {
      const ok = writeSseEvent(c.res, eventName, payload);
      if (!ok) {
        clients.delete(c);
        removedDead = true;
      }
    }
    if (clients.size === 0) {
      sseByRoom.delete(roomCode);
    } else if (removedDead && eventName !== 'presence') {
      broadcast(roomCode, 'presence', {
        roomCode,
        participants: getParticipants(roomCode),
      });
    }
  }

  function getFreshLiveTelemetry(roomCode, nowMs = Date.now()) {
    const entry = liveTelemetryByRoom.get(roomCode);
    if (!entry) return null;
    const ts = Date.parse(entry.updatedAt || '');
    if (!entry.active || !Number.isFinite(ts) || nowMs - ts > 120_000) {
      liveTelemetryByRoom.delete(roomCode);
      return null;
    }
    return entry;
  }

  function getFreshAssistantSetup(roomCode, nowMs = Date.now()) {
    const entry = assistantSetupByRoom.get(roomCode);
    if (!entry) return null;
    const ts = Date.parse(entry.updatedAt || '');
    // The assistant re-sends its setup every 45s; 5 minutes of silence means it was closed.
    if (!entry.active || !Number.isFinite(ts) || nowMs - ts > 5 * 60_000) {
      assistantSetupByRoom.delete(roomCode);
      assistantSetupLastBroadcastAtByRoom.delete(roomCode);
      return null;
    }
    return entry;
  }

  function buildAssistantClientView(entry) {
    if (!entry) return null;
    const desktop = getDesktopReleaseInfo(null);
    const latestVersion = desktop.available ? desktop.version : '';
    const outdated =
      Boolean(latestVersion) &&
      (entry.isLegacy || compareSemver(entry.version, latestVersion) < 0);
    return {
      version: entry.version,
      isLegacy: entry.isLegacy,
      outdated,
      latestVersion,
      senderName: entry.senderName || '',
      seenAt: entry.seenAt,
    };
  }

  function getFreshAssistantClient(roomCode, nowMs = Date.now()) {
    const entry = assistantClientByRoom.get(roomCode);
    if (!entry) return null;
    const ts = Date.parse(entry.seenAt || '');
    if (!Number.isFinite(ts) || nowMs - ts > 30 * 60_000) {
      assistantClientByRoom.delete(roomCode);
      return null;
    }
    return buildAssistantClientView(entry);
  }

  function recordAssistantClientActivity(roomCode, req, body, senderName = '') {
    const rawHeaderVer =
      typeof req?.headers?.['x-assistant-version'] === 'string'
        ? req.headers['x-assistant-version'].trim()
        : '';
    const rawBodyVer =
      typeof body?.assistantVersion === 'string' ? body.assistantVersion.trim() : '';
    const ua =
      typeof req?.headers?.['user-agent'] === 'string' ? req.headers['user-agent'].trim() : '';

    let version = normalizeSemver(rawHeaderVer) || normalizeSemver(rawBodyVer);
    let isLegacy = false;
    if (!version) {
      const uaMatch = ua.match(/^HexAramAssistant\/([^\s(]+)/i);
      if (!uaMatch) {
        return; // Not a HexAramAssistant desktop client (e.g. web UI or Python bridge)
      }
      const uaVer = uaMatch[1];
      // Pre-2.2.0 desktop binaries all sent hardcoded "HexAramAssistant/1.0 (OfficialReadOnly)"
      const parsedUaVer = normalizeSemver(uaVer);
      if (parsedUaVer && compareSemver(parsedUaVer, '2.2.0') >= 0) {
        version = parsedUaVer;
      } else {
        version = 'legacy';
        isLegacy = true;
      }
    }

    const nowMs = Date.now();
    const prevEntry = assistantClientByRoom.get(roomCode) || null;
    const prevBroadcast = prevEntry?.lastBroadcast || null;
    const nextEntry = {
      version,
      isLegacy,
      senderName: clampText(senderName || body?.senderName || prevEntry?.senderName || '', 40),
      seenAt: new Date(nowMs).toISOString(),
      lastBroadcastAtMs: prevEntry?.lastBroadcastAtMs || 0,
    };
    const nextView = buildAssistantClientView(nextEntry);
    nextEntry.lastBroadcast = {
      version: nextView.version,
      isLegacy: nextView.isLegacy,
      outdated: nextView.outdated,
      latestVersion: nextView.latestVersion,
    };
    const changed =
      !prevBroadcast ||
      prevBroadcast.version !== nextView.version ||
      prevBroadcast.isLegacy !== nextView.isLegacy ||
      prevBroadcast.outdated !== nextView.outdated ||
      prevBroadcast.latestVersion !== nextView.latestVersion;
    const keepaliveDue = !prevEntry || nowMs - (prevEntry.lastBroadcastAtMs || 0) >= assistantClientKeepaliveMs;
    if (changed || keepaliveDue) {
      nextEntry.lastBroadcastAtMs = nowMs;
      assistantClientByRoom.set(roomCode, nextEntry);
      broadcast(roomCode, 'assistant_client', { roomCode, client: nextView });
    } else {
      assistantClientByRoom.set(roomCode, nextEntry);
    }
  }

  function buildPublicSnapshot(record) {
    return {
      roomCode: record.roomCode,
      version: record.version,
      hasPin: Boolean(record.pinHash),
      visibility: record.visibility,
      status: record.status,
      settledAt: record.settledAt,
      hostNickname: record.hostNickname,
      maxSeats: record.maxSeats,
      createdAt: record.createdAt,
      updatedAt: record.updatedAt,
      room: record.room,
      participants: getParticipants(record.roomCode),
      pendingIngests: record.pendingIngests.filter((i) => !i.consumed),
      nightBoard: buildPublicNightBoard(record),
      liveTelemetry: getFreshLiveTelemetry(record.roomCode),
      assistantSetup: getFreshAssistantSetup(record.roomCode),
      assistantClient: getFreshAssistantClient(record.roomCode),
    };
  }

  function isRoomScoredByDesktop(record) {
    const src = record.room?.scoreSource;
    if (src === 'desktop') return true;
    if (src === 'web') return false;
    const manualRounds = Array.isArray(record.room?.rounds) ? record.room.rounds.length : 0;
    return manualRounds === 0;
  }

  function buildLobbyTableSummary(record) {
    const players = Array.isArray(record.room?.players) ? record.room.players : [];
    const activePlayers = players.filter(
      (p) => p && p.active !== false && p.role !== 'spectator'
    );
    const rounds = Array.isArray(record.room?.rounds) ? record.room.rounds : [];
    const validRounds = rounds.filter((r) => r && r.voidScope !== 'all').length;
    const nb =
      record.nightBoard?.board && isRoomScoredByDesktop(record)
        ? record.nightBoard.board
        : null;
    const nbPlayers = nb && Array.isArray(nb.people) ? nb.people.length : 0;
    const nbRounds = nb && Number.isFinite(nb.rounds) ? nb.rounds : 0;
    const nbRemakes = nb && Number.isFinite(nb.remakes) ? nb.remakes : 0;
    const nbUpdatedAt = nb && record.nightBoard?.updatedAt ? record.nightBoard.updatedAt : null;
    const effectiveUpdatedAt =
      nbUpdatedAt && Date.parse(nbUpdatedAt) > Date.parse(record.updatedAt)
        ? nbUpdatedAt
        : record.updatedAt;
    return {
      roomCode: record.roomCode,
      name: String(record.room?.name || record.roomCode).slice(0, 80),
      hostNickname: record.hostNickname || '',
      status: record.status,
      settledAt: record.settledAt,
      visibility: record.visibility,
      hasPin: Boolean(record.pinHash),
      playerCount: nb && nbPlayers > 0 ? nbPlayers : activePlayers.length,
      totalPlayers: nb && nbPlayers > 0 ? nbPlayers : players.length,
      maxSeats: record.maxSeats,
      roundCount: nb ? nbRounds + nbRemakes : rounds.length,
      validRounds: nb ? nbRounds : validRounds,
      onlineCount: getParticipants(record.roomCode).length,
      unitLabel: nb?.unit || formatUnitSummary(record.room),
      mainMode: record.room?.defaultRules?.main?.mode || 'grab_1',
      createdAt: record.createdAt,
      updatedAt: effectiveUpdatedAt,
    };
  }

  function getRoomStats() {
    let openRooms = 0;
    let settledRooms = 0;
    let publicRooms = 0;
    for (const rec of rooms.values()) {
      if (rec.status === 'settled') settledRooms += 1;
      else openRooms += 1;
      if (rec.visibility === 'public') publicRooms += 1;
    }
    return {
      totalRooms: rooms.size,
      openRooms,
      settledRooms,
      publicRooms,
      onlineClients: getTotalSseClients(),
    };
  }

  function sweepExpiredRooms(nowMs = Date.now()) {
    let removed = 0;
    for (const [code, rec] of Array.from(rooms.entries())) {
      const clients = sseByRoom.get(code);
      if (clients && clients.size > 0) continue; // never evict a room with active viewers/editors
      const lastTs = Date.parse(rec.lastActiveAt || rec.updatedAt || rec.createdAt);
      if (!Number.isFinite(lastTs)) continue;
      const ttl = rec.status === 'settled' ? settledRoomTtlMs : roomTtlMs;
      if (ttl > 0 && nowMs - lastTs > ttl) {
        rooms.delete(code);
        liveTelemetryByRoom.delete(code);
        assistantSetupByRoom.delete(code);
        assistantSetupLastBroadcastAtByRoom.delete(code);
        assistantClientByRoom.delete(code);
        deletePersistedRoom(code);
        removed += 1;
      }
    }
    limiter.prune(3_600_000, nowMs);
    return removed;
  }

  function checkPinWithRateLimit(req, pin, record) {
    if (!record.pinHash) return { ok: true };
    const ip = getClientIp(req, trustProxy);
    const key = `pinfail:${ip}:${record.roomCode}`;
    if (
      !rateLimitCfg.disabled &&
      limiter.isBlocked(key, rateLimitCfg.pinFailPer10Min, 10 * 60 * 1000)
    ) {
      return {
        ok: false,
        status: 429,
        error: 'pin_rate_limited',
        message: '口令错误次数过多，请 10 分钟后再试。',
      };
    }
    if (!verifyPin(pin, record)) {
      if (!rateLimitCfg.disabled) {
        limiter.recordOnly(key, 10 * 60 * 1000);
      }
      return {
        ok: false,
        status: 403,
        error: 'invalid_pin',
        message: '编辑口令错误或缺失，请核对后重试。',
      };
    }
    limiter.clearKey(key);
    return { ok: true };
  }

  function checkWriteRateLimit(req) {
    if (rateLimitCfg.disabled) return true;
    const ip = getClientIp(req, trustProxy);
    return limiter.checkAndRecord(
      `write:${ip}`,
      rateLimitCfg.writePerMin,
      60 * 1000
    ).allowed;
  }

  function checkTelemetryRateLimit(req) {
    if (rateLimitCfg.disabled) return true;
    const ip = getClientIp(req, trustProxy);
    return limiter.checkAndRecord(
      `telemetry:${ip}`,
      rateLimitCfg.telemetryPerMin,
      60 * 1000
    ).allowed;
  }

  const heartbeatTimer = setInterval(() => {
    for (const [code, clients] of Array.from(sseByRoom.entries())) {
      let removedDead = false;
      for (const c of Array.from(clients)) {
        if (!c.res || c.res.writableEnded || c.res.destroyed) {
          clients.delete(c);
          removedDead = true;
          continue;
        }
        try {
          c.res.write(': keepalive\n\n');
        } catch {
          clients.delete(c);
          removedDead = true;
        }
      }
      if (clients.size === 0) {
        sseByRoom.delete(code);
      } else if (removedDead) {
        broadcast(code, 'presence', {
          roomCode: code,
          participants: getParticipants(code),
        });
      }
    }
  }, heartbeatMs);
  if (typeof heartbeatTimer.unref === 'function') {
    heartbeatTimer.unref();
  }

  const ttlTimer = setInterval(() => {
    sweepExpiredRooms();
  }, 30 * 60 * 1000);
  if (typeof ttlTimer.unref === 'function') {
    ttlTimer.unref();
  }

  const server = http.createServer(async (req, res) => {
    try {
      const method = (req.method || 'GET').toUpperCase();
      let parsedUrl;
      try {
        parsedUrl = new URL(req.url || '/', `http://${req.headers.host || 'localhost'}`);
      } catch {
        sendJson(res, 400, { error: '无效的请求 URL。' });
        return;
      }
      const pathname = parsedUrl.pathname;

      // Handle CORS preflight cleanly
      if (method === 'OPTIONS') {
        res.writeHead(204, {
          ...SECURITY_HEADERS,
          'Access-Control-Allow-Origin': '*',
          'Access-Control-Allow-Methods': 'GET, POST, PUT, PATCH, DELETE, OPTIONS',
          'Access-Control-Allow-Headers': 'Content-Type, X-Room-Pin, X-Client-Id, X-Host-Token, X-Assistant-Version',
        });
        res.end();
        return;
      }

      // 1. Health endpoint
      if (method === 'GET' && pathname === '/api/health') {
        const stats = getRoomStats();
        const reqPublicOrigin = resolveRequestPublicOrigin(
          req,
          configuredPublicOrigin,
          trustProxy
        );
        const effectiveMode =
          deployMode === 'cloud' || Boolean(reqPublicOrigin) ? 'cloud' : 'local';
        sendJson(res, 200, {
          ok: true,
          mode: effectiveMode,
          publicOrigin: reqPublicOrigin,
          activeRooms: stats.totalRooms,
          openRooms: stats.openRooms,
          settledRooms: stats.settledRooms,
          publicRooms: stats.publicRooms,
          sseClients: stats.onlineClients,
          maxRooms,
          uptimeSec: Math.floor((Date.now() - startedAt) / 1000),
          metrics,
        });
        return;
      }

      // 2. Network / server info endpoint (cloud-safe: never leaks ECS VPC/Docker IPs or hostname in cloud mode)
      if (
        method === 'GET' &&
        (pathname === '/api/network-info' || pathname === '/api/server-info')
      ) {
        const addr = server.address();
        const port = typeof addr === 'object' && addr ? addr.port : 8787;
        const reqPublicOrigin = resolveRequestPublicOrigin(
          req,
          configuredPublicOrigin,
          trustProxy
        );
        const isCloud = deployMode === 'cloud' || Boolean(reqPublicOrigin);

        if (isCloud) {
          sendJson(res, 200, {
            mode: 'cloud',
            publicOrigin: reqPublicOrigin,
            port,
            hostname: '',
            lanAddresses: [],
            suggestedOrigins: reqPublicOrigin ? [reqPublicOrigin] : [],
          });
          return;
        }

        const lanAddresses = getLanIpv4Addresses();
        sendJson(res, 200, {
          mode: 'local',
          publicOrigin: null,
          port,
          hostname: os.hostname(),
          lanAddresses,
          suggestedOrigins: lanAddresses.map((a) => `http://${a.address}:${port}`),
        });
        return;
      }

      // 2b. Downloadable desktop assistant artifacts manifest
      if (method === 'GET' && pathname === '/api/downloads') {
        sendJson(res, 200, {
          files: listDownloadArtifacts(),
        });
        return;
      }

      // 2c. Canonical desktop + web release manifest for auto-updater & web update notices
      if (method === 'GET' && pathname === '/api/release') {
        const reqPublicOrigin = resolveRequestPublicOrigin(
          req,
          configuredPublicOrigin,
          trustProxy
        );
        const manifest = readReleaseManifestFile();
        const notice = normalizeReleaseNotice(manifest?.notice);
        sendJson(res, 200, {
          ok: true,
          serverTime: new Date().toISOString(),
          web: getWebBuildInfo(),
          desktop: getDesktopReleaseInfo(reqPublicOrigin),
          ...(notice ? { notice } : {}),
        });
        return;
      }

      // 3. Public multi-table lobby list: GET /api/rooms
      if (method === 'GET' && pathname === '/api/rooms') {
        const statusFilter = (parsedUrl.searchParams.get('status') || 'all').toLowerCase();
        const queryText = (parsedUrl.searchParams.get('q') || '').trim().toLowerCase();
        const rawLimit = Number(parsedUrl.searchParams.get('limit') || 50);
        const limit = Number.isFinite(rawLimit)
          ? Math.min(100, Math.max(1, Math.floor(rawLimit)))
          : 50;

        const summaries = [];
        for (const rec of rooms.values()) {
          // Strict privacy boundary: NEVER list private tables in the public lobby
          if (rec.visibility !== 'public') continue;
          if (statusFilter === 'open' && rec.status !== 'open') continue;
          if (statusFilter === 'settled' && rec.status !== 'settled') continue;
          const summary = buildLobbyTableSummary(rec);
          if (queryText) {
            const haystack = `${summary.roomCode} ${summary.name} ${summary.hostNickname}`.toLowerCase();
            if (!haystack.includes(queryText)) continue;
          }
          summaries.push(summary);
        }

        summaries.sort((a, b) => {
          if (a.status !== b.status) return a.status === 'open' ? -1 : 1;
          if (a.onlineCount !== b.onlineCount) return b.onlineCount - a.onlineCount;
          return Date.parse(b.updatedAt) - Date.parse(a.updatedAt);
        });

        sendJson(res, 200, {
          tables: summaries.slice(0, limit),
          stats: getRoomStats(),
        });
        return;
      }

      // 4. Create hosted cloud table: POST /api/rooms
      if (method === 'POST' && pathname === '/api/rooms') {
        if (!rateLimitCfg.disabled) {
          const ip = getClientIp(req, trustProxy);
          const allowed = limiter.checkAndRecord(
            `create:${ip}`,
            rateLimitCfg.createRoomPerHour,
            60 * 60 * 1000
          ).allowed;
          if (!allowed) {
            sendJson(res, 429, {
              error: 'rate_limited',
              message: '开桌请求过于频繁，请稍后再试。',
            });
            return;
          }
        }

        if (rooms.size >= maxRooms) {
          sweepExpiredRooms();
        }
        if (rooms.size >= maxRooms) {
          sendJson(res, 503, {
            error: 'server_capacity_full',
            message: `当前云端活跃桌数已达上限（${maxRooms} 桌），请稍后再试或复用已有房间。`,
          });
          return;
        }

        try {
          const body = await readJsonBody(req, maxBodyBytes);
          const validation = validateRoomPayload(body.room);
          if (!validation.ok) {
            sendJson(res, 400, { error: validation.error });
            return;
          }

          let roomCode = body.roomCode ? normalizeRoomCode(body.roomCode) : '';
          if (roomCode) {
            if (!isValidRoomCode(roomCode)) {
              sendJson(res, 400, {
                error: '自定义房间码必须为 4~16 位大写字母或数字。',
              });
              return;
            }
            if (rooms.has(roomCode)) {
              sendJson(res, 409, { error: `房间码 ${roomCode} 已被占用，请更换。` });
              return;
            }
          } else {
            roomCode = generateRoomCode(rooms);
          }

          const rawPin = typeof body.pin === 'string' ? body.pin.trim() : '';
          const pinSalt = rawPin ? crypto.randomBytes(8).toString('hex') : null;
          const pinHash = rawPin ? hashPin(rawPin, pinSalt) : null;
          const hostToken = crypto.randomBytes(16).toString('hex');
          const now = new Date().toISOString();

          const record = {
            roomCode,
            version: 1,
            createdAt: now,
            updatedAt: now,
            lastActiveAt: now,
            visibility: normalizeVisibility(body.visibility),
            status: 'open',
            settledAt: null,
            hostNickname:
              typeof body.hostNickname === 'string'
                ? body.hostNickname.trim().slice(0, 24)
                : '',
            maxSeats: clampMaxSeats(body.maxSeats, body.room),
            hostToken,
            pinSalt,
            pinHash,
            room: body.room,
            pendingIngests: [],
            nightBoard: null,
          };
          rooms.set(roomCode, record);
          try {
            persistRoom(record);
          } catch (persistErr) {
            if (rooms.get(roomCode) === record) {
              rooms.delete(roomCode);
            }
            throw persistErr;
          }
          metrics.roomsCreated += 1;
          recordAssistantClientActivity(roomCode, req, body, record.hostNickname);

          sendJson(res, 201, { ...buildPublicSnapshot(record), hostToken });
        } catch (err) {
          const code = err?.statusCode || 500;
          noteRouteError('POST /api/rooms', code, err);
          sendJson(res, code, {
            error:
              code === 413
                ? '房间数据超出体积上限。'
                : code === 400
                ? '请求体不是合法 JSON。'
                : '创建联机房间失败。',
          });
        }
        return;
      }

      // Room-scoped routes: /api/rooms/:roomCode[...]
      const roomMatch = pathname.match(/^\/api\/rooms\/([^/]+)(?:\/(.*))?$/);
      if (roomMatch) {
        let decodedRoomParam;
        try {
          decodedRoomParam = decodeURIComponent(roomMatch[1]);
        } catch {
          sendJson(res, 400, { error: '无效的房间码 URL 编码。' });
          return;
        }
        const roomCode = normalizeRoomCode(decodedRoomParam);
        const subPath = roomMatch[2] || '';
        if (!isValidRoomCode(roomCode)) {
          sendJson(res, 400, { error: '无效的房间码格式。' });
          return;
        }
        const record = rooms.get(roomCode);
        if (!record) {
          sendJson(res, 404, { error: `未找到房间码为 ${roomCode} 的联机房间。` });
          return;
        }

        // GET /api/rooms/:roomCode
        if (method === 'GET' && subPath === '') {
          record.lastActiveAt = new Date().toISOString();
          // Detect legacy v2.0.0 desktop assistants immediately when they bind a no-PIN room in lobby
          // (v2.0.0 did not send /assistant-setup, so GET /api/rooms/:code is its first lobby contact).
          if (!record.pinHash) {
            recordAssistantClientActivity(roomCode, req, null, '');
          }
          sendJson(res, 200, buildPublicSnapshot(record));
          return;
        }

        // POST /api/rooms/:roomCode/verify-pin
        if (method === 'POST' && subPath === 'verify-pin') {
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { ok: false, error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                ok: false,
                error: check.error,
                message: check.message,
              });
              return;
            }
            recordAssistantClientActivity(roomCode, req, body, '');
            sendJson(res, 200, { ok: true, hasPin: Boolean(record.pinHash) });
          } catch (err) {
            const code = err?.statusCode || 400;
            sendJson(res, code, { ok: false, error: '口令校验请求无效。' });
          }
          return;
        }

        // POST /api/rooms/:roomCode/join-seat (Atomic multi-player remote seat signup!)
        if (method === 'POST' && subPath === 'join-seat') {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '操作过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message: check.message,
              });
              return;
            }
            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message: '本桌已标记清分归档，无法再报名入座。',
              });
              return;
            }

            const cleanName = typeof body.name === 'string' ? body.name.trim() : '';
            if (!cleanName || cleanName.length > 24) {
              sendJson(res, 400, {
                error: 'invalid_name',
                message: '游戏昵称长度需为 1~24 个字符。',
              });
              return;
            }

            const desiredRole = body.role === 'spectator' ? 'spectator' : 'player';
            const desiredTeam =
              body.team10p === 'blue' || body.team10p === 'red'
                ? body.team10p
                : undefined;
            const replacePlayerId =
              typeof body.replacePlayerId === 'string'
                ? body.replacePlayerId.trim()
                : '';

            const players = record.room.players;
            const prevPlayersSnapshot = players.map((p) => ({ ...p }));
            const prevVersion = record.version;
            const prevUpdatedAt = record.updatedAt;
            const prevLastActiveAt = record.lastActiveAt;
            const prevRoomUpdatedAt = record.room.updatedAt;
            let resultPlayer = null;
            let alreadySeated = false;
            let mutated = false;

            if (replacePlayerId) {
              const target = players.find((p) => p.id === replacePlayerId);
              if (!target) {
                sendJson(res, 404, { error: '未找到要认领的座位。' });
                return;
              }
              const duplicateOther = players.find(
                (p) =>
                  p.id !== replacePlayerId &&
                  p.name.trim().toLowerCase() === cleanName.toLowerCase()
              );
              if (duplicateOther) {
                sendJson(res, 409, {
                  error: 'duplicate_name',
                  message: `昵称「${cleanName}」已在桌内，请换一个昵称。`,
                });
                return;
              }
              target.name = cleanName;
              target.active = true;
              if (body.role === 'spectator' || body.role === 'player') {
                target.role = desiredRole;
              }
              if (desiredTeam) target.team10p = desiredTeam;
              resultPlayer = target;
              mutated = true;
            } else {
              const existing = players.find(
                (p) => p.name.trim().toLowerCase() === cleanName.toLowerCase()
              );
              if (existing) {
                alreadySeated = true;
                resultPlayer = existing;
                if (existing.active === false) {
                  existing.active = true;
                  mutated = true;
                }
                if (desiredTeam && existing.team10p !== desiredTeam) {
                  existing.team10p = desiredTeam;
                  mutated = true;
                }
              } else {
                if (players.length >= 20) {
                  sendJson(res, 400, {
                    error: 'table_full',
                    message: '本桌玩家名额已达系统上限（20人）。',
                  });
                  return;
                }
                const maxSeatNum = players.reduce(
                  (m, p) => (Number.isFinite(p.seat) ? Math.max(m, p.seat) : m),
                  0
                );
                let autoTeam = desiredTeam;
                if (
                  !autoTeam &&
                  desiredRole === 'player' &&
                  record.room?.defaultRules?.main?.mode === 'custom_10p'
                ) {
                  const blueCount = players.filter(
                    (p) => p.role === 'player' && p.team10p === 'blue'
                  ).length;
                  const redCount = players.filter(
                    (p) => p.role === 'player' && p.team10p === 'red'
                  ).length;
                  autoTeam = blueCount <= redCount ? 'blue' : 'red';
                }
                resultPlayer = {
                  id: `p_${Date.now().toString(36)}_${crypto.randomBytes(2).toString('hex')}`,
                  name: cleanName,
                  seat: maxSeatNum + 1,
                  role: desiredRole,
                  active: true,
                  avatarColor: AVATAR_COLORS[players.length % AVATAR_COLORS.length],
                  handicapMultiplier: 1,
                  handicapBonus: 0,
                  ...(autoTeam ? { team10p: autoTeam } : {}),
                };
                players.push(resultPlayer);
                mutated = true;
              }
            }

            const now = new Date().toISOString();
            record.lastActiveAt = now;
            if (mutated) {
              record.version += 1;
              record.updatedAt = now;
              record.room.updatedAt = now;
              try {
                persistRoom(record);
              } catch (persistErr) {
                record.room.players = prevPlayersSnapshot;
                record.version = prevVersion;
                record.updatedAt = prevUpdatedAt;
                record.lastActiveAt = prevLastActiveAt;
                record.room.updatedAt = prevRoomUpdatedAt;
                throw persistErr;
              }

              const updatedByClientId =
                typeof body.clientId === 'string'
                  ? body.clientId
                  : String(req.headers['x-client-id'] || '');
              const updatedByNickname =
                typeof body.nickname === 'string' && body.nickname.trim()
                  ? body.nickname.trim()
                  : cleanName;

              broadcast(roomCode, 'room_updated', {
                roomCode,
                version: record.version,
                updatedAt: record.updatedAt,
                updatedByClientId,
                updatedByNickname,
                room: record.room,
              });
            }

            sendJson(res, 200, {
              ok: true,
              alreadySeated,
              player: resultPlayer,
              version: record.version,
              updatedAt: record.updatedAt,
              room: record.room,
            });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('POST /join-seat', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的入座请求。' : '报名入座失败。',
            });
          }
          return;
        }

        // PATCH /api/rooms/:roomCode/meta (Update status open/settled, visibility private/public, maxSeats)
        if (method === 'PATCH' && subPath === 'meta') {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '操作过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const hostToken =
              typeof req.headers['x-host-token'] === 'string'
                ? req.headers['x-host-token']
                : body.hostToken;
            if (!verifyHostToken(hostToken, record)) {
              const pin =
                typeof req.headers['x-room-pin'] === 'string'
                  ? req.headers['x-room-pin']
                  : body.pin;
              const check = checkPinWithRateLimit(req, pin, record);
              if (!check.ok) {
                sendJson(res, check.status, {
                  error: check.error,
                  message: check.message,
                });
                return;
              }
            }

            const now = new Date().toISOString();
            const prevVisibility = record.visibility;
            const prevStatus = record.status;
            const prevSettledAt = record.settledAt;
            const prevMaxSeats = record.maxSeats;
            const prevHostNickname = record.hostNickname;
            const prevVersion = record.version;
            const prevUpdatedAt = record.updatedAt;
            const prevLastActiveAt = record.lastActiveAt;
            if (body.visibility === 'public' || body.visibility === 'private') {
              record.visibility = body.visibility;
            }
            if (body.status === 'settled' || body.status === 'open') {
              record.status = body.status;
              record.settledAt = body.status === 'settled' ? now : null;
            }
            if (body.maxSeats !== undefined) {
              record.maxSeats = clampMaxSeats(body.maxSeats, record.room);
            }
            if (typeof body.hostNickname === 'string') {
              record.hostNickname = body.hostNickname.trim().slice(0, 24);
            }

            record.version += 1;
            record.updatedAt = now;
            record.lastActiveAt = now;
            try {
              persistRoom(record);
            } catch (persistErr) {
              record.visibility = prevVisibility;
              record.status = prevStatus;
              record.settledAt = prevSettledAt;
              record.maxSeats = prevMaxSeats;
              record.hostNickname = prevHostNickname;
              record.version = prevVersion;
              record.updatedAt = prevUpdatedAt;
              record.lastActiveAt = prevLastActiveAt;
              throw persistErr;
            }

            broadcast(roomCode, 'meta_updated', {
              roomCode,
              version: record.version,
              visibility: record.visibility,
              status: record.status,
              settledAt: record.settledAt,
              hostNickname: record.hostNickname,
              maxSeats: record.maxSeats,
              updatedAt: record.updatedAt,
            });

            sendJson(res, 200, buildPublicSnapshot(record));
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('PATCH /meta', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的房间配置请求。' : '更新房间状态失败。',
            });
          }
          return;
        }

        // DELETE /api/rooms/:roomCode
        if (method === 'DELETE' && subPath === '') {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '操作过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const hostToken =
              typeof req.headers['x-host-token'] === 'string'
                ? req.headers['x-host-token']
                : body.hostToken;
            const hasValidHostToken = verifyHostToken(hostToken, record);
            if (!hasValidHostToken) {
              if (record.pinHash) {
                const pin =
                  typeof req.headers['x-room-pin'] === 'string'
                    ? req.headers['x-room-pin']
                    : body.pin;
                const check = checkPinWithRateLimit(req, pin, record);
                if (!check.ok) {
                  sendJson(res, check.status, {
                    error: check.error,
                    message: check.message,
                  });
                  return;
                }
              } else if (record.hostToken) {
                sendJson(res, 403, {
                  error: 'host_token_required',
                  message: '未设编辑口令的房间仅限开桌房主（持房主令牌）解散，防止误删。',
                });
                return;
              }
            }

            broadcast(roomCode, 'room_closed', { roomCode, reason: 'deleted' });
            const clients = sseByRoom.get(roomCode);
            if (clients) {
              for (const c of clients) {
                try {
                  c.res.end();
                } catch {
                  // ignore
                }
              }
              clients.clear();
              sseByRoom.delete(roomCode);
            }
            rooms.delete(roomCode);
            liveTelemetryByRoom.delete(roomCode);
            assistantSetupByRoom.delete(roomCode);
            assistantSetupLastBroadcastAtByRoom.delete(roomCode);
            assistantClientByRoom.delete(roomCode);
            deletePersistedRoom(roomCode);
            sendJson(res, 200, { ok: true, roomCode });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('DELETE /room', code, err);
            sendJson(res, code, { error: '删除云端房间失败。' });
          }
          return;
        }

        // PUT /api/rooms/:roomCode
        if (method === 'PUT' && subPath === '') {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '写入过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message:
                  check.status === 429
                    ? check.message
                    : '编辑口令错误或缺失，仅可只读查看。',
              });
              return;
            }

            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message:
                  '本桌已标记清分归档（只读视图）。如需补录或修改，请先点击「重新开启算分」。',
              });
              return;
            }

            const validation = validateRoomPayload(body.room);
            if (!validation.ok) {
              sendJson(res, 400, { error: validation.error });
              return;
            }

            const force = Boolean(body.force);
            const hasBaseVersion =
              body.baseVersion !== undefined &&
              body.baseVersion !== null &&
              Number.isInteger(Number(body.baseVersion)) &&
              Number(body.baseVersion) >= 1;
            if (!force) {
              if (!hasBaseVersion) {
                sendJson(res, 400, {
                  error: 'missing_base_version',
                  message: '缺少有效的乐观并发版本号 baseVersion。',
                });
                return;
              }
              const baseVersion = Number(body.baseVersion);
              if (baseVersion !== record.version) {
                sendJson(res, 409, {
                  error: 'version_conflict',
                  message: `版本冲突：服务器当前为 v${record.version}，本地基于 v${baseVersion}。`,
                  latestVersion: record.version,
                  updatedAt: record.updatedAt,
                  room: record.room,
                });
                return;
              }
            }

            const now = new Date().toISOString();
            const prevRoom = record.room;
            const prevVersion = record.version;
            const prevUpdatedAt = record.updatedAt;
            const prevLastActiveAt = record.lastActiveAt;
            record.room = body.room;
            record.version += 1;
            record.updatedAt = now;
            record.lastActiveAt = now;
            try {
              persistRoom(record);
            } catch (persistErr) {
              record.room = prevRoom;
              record.version = prevVersion;
              record.updatedAt = prevUpdatedAt;
              record.lastActiveAt = prevLastActiveAt;
              throw persistErr;
            }

            const updatedByClientId =
              typeof body.clientId === 'string'
                ? body.clientId
                : String(req.headers['x-client-id'] || '');
            const updatedByNickname =
              typeof body.nickname === 'string' ? body.nickname.trim() : '';

            broadcast(roomCode, 'room_updated', {
              roomCode,
              version: record.version,
              updatedAt: record.updatedAt,
              updatedByClientId,
              updatedByNickname,
              room: record.room,
            });

            sendJson(res, 200, {
              roomCode,
              version: record.version,
              updatedAt: record.updatedAt,
            });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('PUT /room', code, err);
            sendJson(res, code, {
              error:
                code === 413
                  ? '同步载荷过大。'
                  : code === 400
                  ? '无效的 JSON 请求。'
                  : '同步更新失败。',
            });
          }
          return;
        }

        // GET /api/rooms/:roomCode/events (SSE stream)
        if (method === 'GET' && subPath === 'events') {
          const existingRoomClients = sseByRoom.get(roomCode);
          if (
            (existingRoomClients && existingRoomClients.size >= maxSseClientsPerRoom) ||
            getTotalSseClients() >= maxTotalSseClients
          ) {
            sendJson(res, 503, {
              error: 'sse_capacity_full',
              message: '当前在线同步连接数已达服务器保护上限，请稍后重试。',
            });
            return;
          }

          const clientId =
            parsedUrl.searchParams.get('clientId')?.trim() ||
            `c_${crypto.randomBytes(4).toString('hex')}`;
          const nickname =
            parsedUrl.searchParams.get('nickname')?.trim().slice(0, 32) || '队友';
          const role =
            parsedUrl.searchParams.get('role') === 'viewer' ? 'viewer' : 'editor';

          record.lastActiveAt = new Date().toISOString();

          if (req.socket) {
            if (typeof req.socket.setTimeout === 'function') req.socket.setTimeout(0);
            if (typeof req.socket.setNoDelay === 'function') req.socket.setNoDelay(true);
          }

          res.writeHead(200, {
            ...SECURITY_HEADERS,
            'Content-Type': 'text/event-stream; charset=utf-8',
            'Cache-Control': 'no-cache, no-transform',
            Connection: 'keep-alive',
            'X-Accel-Buffering': 'no',
            'Access-Control-Allow-Origin': '*',
          });
          if (typeof res.flushHeaders === 'function') {
            res.flushHeaders();
          }

          if (!sseByRoom.has(roomCode)) {
            sseByRoom.set(roomCode, new Set());
          }
          const entry = {
            res,
            clientId,
            nickname,
            role,
            connectedAt: new Date().toISOString(),
          };
          const roomClients = sseByRoom.get(roomCode);
          roomClients.add(entry);

          writeSseEvent(res, 'snapshot', buildPublicSnapshot(record));
          broadcast(roomCode, 'presence', {
            roomCode,
            participants: getParticipants(roomCode),
          });

          let cleaned = false;
          const cleanupClient = () => {
            if (cleaned) return;
            cleaned = true;
            roomClients.delete(entry);
            const isCurrentSet = sseByRoom.get(roomCode) === roomClients;
            if (roomClients.size === 0 && isCurrentSet) {
              sseByRoom.delete(roomCode);
            }
            if (isCurrentSet && rooms.get(roomCode) === record) {
              broadcast(roomCode, 'presence', {
                roomCode,
                participants: getParticipants(roomCode),
              });
            }
          };
          res.on('close', cleanupClient);
          req.on('close', cleanupClient);
          return;
        }

        // POST /api/rooms/:roomCode/live-telemetry (ephemeral in-memory live match telemetry, independent rate limit)
        if (method === 'POST' && subPath === 'live-telemetry') {
          if (!checkTelemetryRateLimit(req)) {
            sendJson(res, 429, {
              error: 'telemetry_rate_limited',
              message: '实时对局推送频率过高，请稍后重试。',
            });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message:
                  check.status === 429 ? check.message : '推送口令错误或缺失。',
              });
              return;
            }
            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message: '本桌已清分归档，无法接收实时对局遥测。',
              });
              return;
            }

            const validated = validateLiveTelemetryPayload(body);
            if (!validated.ok) {
              sendJson(res, 400, { error: validated.error });
              return;
            }

            recordAssistantClientActivity(roomCode, req, body, validated.telemetry.senderName);
            record.lastActiveAt = validated.telemetry.updatedAt;
            if (!validated.telemetry.active) {
              liveTelemetryByRoom.delete(roomCode);
              broadcast(roomCode, 'live_telemetry', {
                roomCode,
                telemetry: null,
              });
              sendJson(res, 200, { ok: true, telemetry: null });
              return;
            }

            liveTelemetryByRoom.set(roomCode, validated.telemetry);
            broadcast(roomCode, 'live_telemetry', {
              roomCode,
              telemetry: validated.telemetry,
            });
            sendJson(res, 200, { ok: true, telemetry: validated.telemetry });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('POST /live-telemetry', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的实时遥测 JSON。' : '实时遥测推送失败。',
            });
          }
          return;
        }

        // POST /api/rooms/:roomCode/assistant-setup
        // The host's desktop assistant mirrors its current mode (2+2+1 / 2+2 / 个人赛 / 十人) and
        // groups here, so every phone sees exactly what was clicked on the PC.
        if (method === 'POST' && subPath === 'assistant-setup') {
          if (!checkTelemetryRateLimit(req)) {
            sendJson(res, 429, {
              error: 'setup_rate_limited',
              message: '分组同步过于频繁，请稍后重试。',
            });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message:
                  check.status === 429 ? check.message : '推送口令错误或缺失。',
              });
              return;
            }
            if (body && body.disconnect === true) {
              const hadClient = assistantClientByRoom.delete(roomCode);
              const hadSetup = assistantSetupByRoom.delete(roomCode);
              assistantSetupLastBroadcastAtByRoom.delete(roomCode);
              const hadTelemetry = liveTelemetryByRoom.delete(roomCode);
              if (hadClient) {
                broadcast(roomCode, 'assistant_client', { roomCode, client: null });
              }
              if (hadSetup) {
                broadcast(roomCode, 'assistant_setup', { roomCode, setup: null });
              }
              if (hadTelemetry) {
                broadcast(roomCode, 'live_telemetry', { roomCode, telemetry: null });
              }
              sendJson(res, 200, { ok: true, disconnected: true });
              return;
            }
            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message: '本桌已清分归档，无法接收分组同步。',
              });
              return;
            }
            const validated = validateAssistantSetupPayload(body);
            if (!validated.ok) {
              sendJson(res, 400, { error: validated.error });
              return;
            }
            recordAssistantClientActivity(roomCode, req, body, validated.setup.senderName);
            const setup = validated.setup.active ? validated.setup : null;
            const prev = assistantSetupByRoom.get(roomCode) || null;
            if (setup) {
              assistantSetupByRoom.set(roomCode, setup);
            } else {
              assistantSetupByRoom.delete(roomCode);
            }
            record.lastActiveAt = validated.setup.updatedAt;
            const strip = (v) => (v ? { ...v, updatedAt: '', rev: 0 } : null);
            const changed = JSON.stringify(strip(prev)) !== JSON.stringify(strip(setup));
            const nowMs = Date.now();
            const lastBcastMs = assistantSetupLastBroadcastAtByRoom.get(roomCode) || 0;
            const keepaliveDue = Boolean(setup) && nowMs - lastBcastMs >= assistantSetupKeepaliveMs;
            if (changed || keepaliveDue) {
              broadcast(roomCode, 'assistant_setup', { roomCode, setup });
              if (setup) {
                assistantSetupLastBroadcastAtByRoom.set(roomCode, nowMs);
              } else {
                assistantSetupLastBroadcastAtByRoom.delete(roomCode);
              }
            }
            sendJson(res, 200, { ok: true, setup, changed });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('POST /assistant-setup', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的分组同步 JSON。' : '分组同步失败。',
            });
          }
          return;
        }

        // POST /api/rooms/:roomCode/night-board
        // The desktop assistant sends tonight's finished result (totals, clearance, every game), so
        // friends see it without anyone filling in a game on the web.
        if (method === 'POST' && subPath === 'night-board') {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '推送过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message:
                  check.status === 429 ? check.message : '推送口令错误或缺失。',
              });
              return;
            }
            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message: '本桌已清分归档，不再更新今晚结果。',
              });
              return;
            }
            const nowMs = Date.now();
            const validated = validateNightBoardPayload(body, nowMs);
            if (!validated.ok) {
              sendJson(res, 400, { error: validated.error });
              return;
            }

            const held = record.nightBoard || null;
            if (held && held.source !== validated.source && !validated.takeOver) {
              // 两台电脑连着同一个房间时只认一台，否则总分会在两份结果之间来回跳。
              // 原来那台安静了一阵、这台又打了更新的一局，才自动换过来。
              const heldSeenMs = Date.parse(held.seenAt);
              const silent = !Number.isFinite(heldSeenMs) || nowMs - heldSeenMs > nightBoardHoldMs;
              const newer =
                !validated.cleared && validated.board.lastGameAtMs > held.board.lastGameAtMs;
              if (!silent || !newer) {
                sendJson(res, 409, {
                  error: 'another_computer',
                  message: '这个房间正由另一台电脑算分。',
                });
                return;
              }
            }

            recordAssistantClientActivity(roomCode, req, body, validated.board.senderName);
            const nowIso = new Date(nowMs).toISOString();
            const next = validated.cleared
              ? null
              : {
                  source: validated.source,
                  seenAt: nowIso,
                  updatedAt: nowIso,
                  board: validated.board,
                };
            const nightBoardContentSig = (b) =>
              b ? JSON.stringify({ ...b, lastGameAtMs: 0 }) : 'null';
            const changed =
              nightBoardContentSig(held?.board || null) !==
              nightBoardContentSig(next?.board || null);
            if (!changed && held?.source === next?.source) {
              if (held) held.seenAt = nowIso;
              record.lastActiveAt = nowIso;
              sendJson(res, 200, { ok: true, changed: false });
              return;
            }
            // 桌面助手算过、后来又离开今晚结果的局（开了新的一晚，或房主在电脑上删掉了）已经处理完，
            // 不能再回头变成「待填入」。选了网页手记、或已有网页手记对局的旧桌要逐局填，所以留着。
            const scored = new Set((held?.board.games || []).map((g) => g.gameId).filter(Boolean));
            for (const g of next?.board.games || []) scored.delete(g.gameId);
            const finished = !isRoomScoredByDesktop(record)
              ? []
              : record.pendingIngests.filter((i) => !i.consumed && scored.has(i.gameId));
            const prevLastActiveAt = record.lastActiveAt;
            record.nightBoard = next;
            record.lastActiveAt = nowIso;
            for (const i of finished) i.consumed = true;
            try {
              persistRoom(record);
            } catch (persistErr) {
              record.nightBoard = held;
              record.lastActiveAt = prevLastActiveAt;
              for (const i of finished) i.consumed = false;
              throw persistErr;
            }
            for (const i of finished) {
              broadcast(roomCode, 'ingest_consumed', { roomCode, ingestId: i.id });
            }
            if (changed) {
              broadcast(roomCode, 'night_board', {
                roomCode,
                nightBoard: buildPublicNightBoard(record),
              });
            }
            sendJson(res, 200, { ok: true, changed });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('POST /night-board', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的今晚结果 JSON。' : '今晚结果同步失败。',
            });
          }
          return;
        }

        // POST /api/rooms/:roomCode/ingest
        if (method === 'POST' && subPath === 'ingest') {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '推送过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message:
                  check.status === 429 ? check.message : '推送口令错误或缺失。',
              });
              return;
            }
            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message: '本桌已清分归档，无法接收新的自动战绩推送。',
              });
              return;
            }

            const validated = validateMatchIngestPayload(body);
            if (!validated.ok) {
              sendJson(res, 400, { error: validated.error });
              return;
            }

            recordAssistantClientActivity(roomCode, req, body, '');

            if (validated.ingest.gameId) {
              const existingIdx = record.pendingIngests.findIndex(
                (item) => item.gameId && item.gameId === validated.ingest.gameId
              );
              if (existingIdx >= 0) {
                const existing = record.pendingIngests[existingIdx];
                const shouldReplace =
                  body.forceRepush === true ||
                  (!existing.consumed &&
                    validated.ingest.assistantMode &&
                    (validated.ingest.assistantMode !== existing.assistantMode ||
                      validated.ingest.assistantSoloPayout !== existing.assistantSoloPayout));
                if (!shouldReplace) {
                  sendJson(res, 200, { ingest: existing, duplicate: true });
                  return;
                }
                const prevIngest = record.pendingIngests[existingIdx];
                const prevLastActiveAt = record.lastActiveAt;
                record.pendingIngests[existingIdx] = validated.ingest;
                record.lastActiveAt = new Date().toISOString();
                try {
                  persistRoom(record);
                } catch (persistErr) {
                  record.pendingIngests[existingIdx] = prevIngest;
                  record.lastActiveAt = prevLastActiveAt;
                  throw persistErr;
                }
                metrics.ingestsReceived += 1;
                if (liveTelemetryByRoom.has(roomCode)) {
                  liveTelemetryByRoom.delete(roomCode);
                  broadcast(roomCode, 'live_telemetry', {
                    roomCode,
                    telemetry: null,
                  });
                }
                broadcast(roomCode, 'match_ingested', {
                  roomCode,
                  ingest: validated.ingest,
                });
                sendJson(res, 200, {
                  ingest: validated.ingest,
                  duplicate: false,
                  updated: true,
                });
                return;
              }
            }

            const prevIngests = [...record.pendingIngests];
            const prevLastActiveAt = record.lastActiveAt;
            record.pendingIngests.push(validated.ingest);
            if (record.pendingIngests.length > 20) {
              record.pendingIngests = record.pendingIngests.slice(-20);
            }
            record.lastActiveAt = new Date().toISOString();
            try {
              persistRoom(record);
            } catch (persistErr) {
              record.pendingIngests = prevIngests;
              record.lastActiveAt = prevLastActiveAt;
              throw persistErr;
            }
            metrics.ingestsReceived += 1;

            if (liveTelemetryByRoom.has(roomCode)) {
              liveTelemetryByRoom.delete(roomCode);
              broadcast(roomCode, 'live_telemetry', {
                roomCode,
                telemetry: null,
              });
            }

            broadcast(roomCode, 'match_ingested', {
              roomCode,
              ingest: validated.ingest,
            });

            sendJson(res, 201, { ingest: validated.ingest, duplicate: false });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('POST /ingest', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的战绩 JSON。' : '战绩推送失败。',
            });
          }
          return;
        }

        // POST /api/rooms/:roomCode/ingest/:ingestId/consume
        const consumeMatch = subPath.match(/^ingest\/([^/]+)\/consume$/);
        if (method === 'POST' && consumeMatch) {
          if (!checkWriteRateLimit(req)) {
            sendJson(res, 429, { error: 'rate_limited', message: '操作过于频繁，请稍后再试。' });
            return;
          }
          try {
            const body = await readJsonBody(req, maxBodyBytes);
            if (rooms.get(roomCode) !== record) {
              sendJson(res, 404, { error: '房间已被解散或不存在。' });
              return;
            }
            const pin =
              typeof req.headers['x-room-pin'] === 'string'
                ? req.headers['x-room-pin']
                : body.pin;
            const check = checkPinWithRateLimit(req, pin, record);
            if (!check.ok) {
              sendJson(res, check.status, {
                error: check.error,
                message:
                  check.status === 429 ? check.message : '操作口令错误或缺失。',
              });
              return;
            }
            if (record.status === 'settled') {
              sendJson(res, 423, {
                error: 'table_settled',
                message: '本桌已清分归档，无法修改待处理战绩状态。',
              });
              return;
            }
            let ingestId;
            try {
              ingestId = decodeURIComponent(consumeMatch[1]);
            } catch {
              sendJson(res, 400, { error: '无效的战绩记录 ID。' });
              return;
            }
            const item = record.pendingIngests.find((x) => x.id === ingestId);
            if (!item) {
              sendJson(res, 404, { error: '未找到该条推送战绩记录。' });
              return;
            }
            const prevConsumed = item.consumed;
            const prevLastActiveAt = record.lastActiveAt;
            item.consumed = true;
            record.lastActiveAt = new Date().toISOString();
            try {
              persistRoom(record);
            } catch (persistErr) {
              item.consumed = prevConsumed;
              record.lastActiveAt = prevLastActiveAt;
              throw persistErr;
            }
            broadcast(roomCode, 'ingest_consumed', { roomCode, ingestId });
            sendJson(res, 200, { ok: true, ingestId });
          } catch (err) {
            const code = err?.statusCode || 500;
            noteRouteError('POST /ingest/consume', code, err);
            sendJson(res, code, {
              error: code === 400 ? '无效的请求体。' : '更新待导入战绩状态失败。',
            });
          }
          return;
        }

        sendJson(res, 404, { error: '未知的房间接口路径。' });
        return;
      }

      // 4b. Dedicated binary downloads hosting (/downloads/* — strictly outside dist/, Range + attachment)
      if ((method === 'GET' || method === 'HEAD') && pathname.startsWith('/downloads/')) {
        if (!downloadsDir) {
          sendJson(res, 404, { error: 'Download artifact not found' });
          return;
        }
        let decodedName;
        try {
          decodedName = decodeURIComponent(pathname.slice('/downloads/'.length));
        } catch {
          sendJson(res, 400, { error: '无效的下载文件名编码。' });
          return;
        }
        if (
          !SAFE_DOWNLOAD_NAME_REGEX.test(decodedName) ||
          decodedName.startsWith('.') ||
          decodedName.endsWith('.tmp')
        ) {
          sendJson(res, 404, { error: 'Download artifact not found' });
          return;
        }
        const resolved = path.resolve(downloadsDir, decodedName);
        const insideDownloads = resolved.startsWith(`${downloadsDir}${path.sep}`);
        if (!insideDownloads || !fs.existsSync(resolved)) {
          sendJson(res, 404, { error: 'Download artifact not found' });
          return;
        }
        const stat = fs.statSync(resolved);
        if (!stat.isFile()) {
          sendJson(res, 404, { error: 'Download artifact not found' });
          return;
        }
        const inline = parsedUrl.searchParams.get('inline') === '1';
        const isBinaryDownload = /\.(exe|zip|msi|dmg|tar\.gz)$/i.test(decodedName);
        if (method === 'GET' && !req.headers.range && isBinaryDownload) {
          metrics.downloadsServed += 1;
        }
        serveDownloadFile(req, res, resolved, decodedName, stat, method, inline);
        return;
      }

      // 5. Built frontend static serving (single-process SPA + API hosting)
      if (staticDir && (method === 'GET' || method === 'HEAD') && !pathname.startsWith('/api/')) {
        let decodedPath;
        try {
          decodedPath = decodeURIComponent(pathname);
        } catch {
          sendJson(res, 400, { error: '无效的静态路径编码。' });
          return;
        }
        const safeRel = decodedPath === '/' ? 'index.html' : decodedPath.replace(/^\/+/, '');
        const resolved = path.resolve(staticDir, safeRel);
        const insideRoot =
          resolved === staticDir || resolved.startsWith(`${staticDir}${path.sep}`);

        if (insideRoot && fs.existsSync(resolved)) {
          const stat = fs.statSync(resolved);
          if (stat.isFile()) {
            const ext = path.extname(resolved).toLowerCase();
            const isImmutableAsset =
              decodedPath.startsWith('/assets/') && ext !== '.html';
            const cacheControl =
              ext === '.html'
                ? 'no-cache'
                : isImmutableAsset
                ? 'public, max-age=31536000, immutable'
                : 'public, max-age=3600';
            serveStaticFile(req, res, resolved, stat, method, cacheControl);
            return;
          }
        }

        // Do not return index.html for missing hashed static assets (prevents MIME mismatch errors)
        if (decodedPath.startsWith('/assets/')) {
          sendJson(res, 404, { error: 'Static asset not found' });
          return;
        }

        // SPA fallback to index.html for client-side routes (e.g. /?join=CODE)
        const indexFile = path.join(staticDir, 'index.html');
        if (fs.existsSync(indexFile)) {
          const idxStat = fs.statSync(indexFile);
          serveStaticFile(req, res, indexFile, idxStat, method, 'no-cache');
          return;
        }
      }

      sendJson(res, 404, { error: 'Not Found' });
    } catch (err) {
      metrics.errors5xx += 1;
      console.error('[sync-server] unhandled request error:', err?.message || err);
      if (!res.headersSent) {
        sendJson(res, 500, { error: '服务器内部处理异常。' });
      } else {
        try {
          res.end();
        } catch {
          // ignore
        }
      }
    }
  });

  function closeAll() {
    clearInterval(heartbeatTimer);
    clearInterval(ttlTimer);
    for (const clients of sseByRoom.values()) {
      for (const c of clients) {
        try {
          c.res.end();
        } catch {
          // ignore
        }
      }
      clients.clear();
    }
    sseByRoom.clear();
    if (!server.listening) {
      return Promise.resolve();
    }
    return new Promise((resolve, reject) => {
      server.close((err) => {
        if (err && err.code !== 'ERR_SERVER_NOT_RUNNING') {
          reject(err);
        } else {
          resolve();
        }
      });
      if (typeof server.closeAllConnections === 'function') {
        server.closeAllConnections();
      }
    });
  }

  return {
    server,
    rooms,
    sweepExpiredRooms,
    closeAll,
  };
}
