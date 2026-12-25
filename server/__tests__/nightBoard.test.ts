import fs from 'node:fs';
import http from 'node:http';
import type { AddressInfo } from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { createDemoRoom, createFreshRoom } from '../../src/engine/demoData';
import { fetchRemoteRoom, isRoomGone } from '../../src/sync/syncClient';
import type { NightBoard } from '../../src/sync/types';
import { createSyncServer, SyncServerInstance, validateNightBoardPayload } from '../syncCore.mjs';

const running: SyncServerInstance[] = [];
const dirs: string[] = [];

afterEach(async () => {
  await Promise.all(running.splice(0).map((s) => s.closeAll()));
  for (const d of dirs.splice(0)) fs.rmSync(d, { recursive: true, force: true });
});

async function start(options: Parameters<typeof createSyncServer>[0] = {}) {
  const inst = createSyncServer({ dataDir: null, staticDir: null, downloadsDir: null, ...options });
  running.push(inst);
  await new Promise<void>((resolve) => inst.server.listen(0, '127.0.0.1', () => resolve()));
  return { inst, base: `http://127.0.0.1:${(inst.server.address() as AddressInfo).port}` };
}

const json = (body: unknown, pin?: string) => ({
  method: 'POST',
  headers: { 'Content-Type': 'application/json', ...(pin ? { 'X-Room-Pin': pin } : {}) },
  body: JSON.stringify(body),
});

async function openRoom(base: string, extra: Record<string, unknown> = {}) {
  const res = await fetch(`${base}/api/rooms`, json({ room: createDemoRoom(), roomCode: 'NIGHT1', ...extra }));
  expect(res.status).toBe(201);
  return (await res.json()) as { roomCode: string; hostToken: string; nightBoard: NightBoard | null };
}

function game(no: number) {
  return {
    no,
    gameId: `G${no}`,
    time: '21:35',
    durationSec: 900,
    mode: 'solo',
    queueName: '海克斯大乱斗',
    winners: ['阿乐'],
    players: [
      { name: '阿乐', champion: '杰斯', damage: 30000, net: 100, win: true },
      { name: '老陈', champion: '泽丽', damage: 12000, net: -100 },
    ],
  };
}

function board(games: number, over: Record<string, unknown> = {}) {
  return {
    source: 'pc-one',
    date: '2026-12-22',
    unit: '鸡',
    rounds: games,
    lastGameAtMs: 1_700_000_000_000 + games * 60_000,
    people: [
      { name: '阿乐', games, wins: games, lasts: 0, net: 100 * games, avgDamage: 30000, maxDamage: 30000 },
      { name: '老陈', games, wins: 0, lasts: games, net: -100 * games, avgDamage: 12000, maxDamage: 12000 },
    ],
    transfers: [{ from: '老陈', to: '阿乐', amount: 100 * games }],
    games: Array.from({ length: games }, (_, i) => game(i + 1)),
    text: '今晚结果',
    ...over,
  };
}

const push = (base: string, body: unknown, pin?: string) =>
  fetch(`${base}/api/rooms/NIGHT1/night-board`, json(body, pin));

const read = async (base: string) =>
  ((await (await fetch(`${base}/api/rooms/NIGHT1`)).json()) as { nightBoard: NightBoard | null }).nightBoard;

describe('POST /api/rooms/:code/night-board', () => {
  it('shows the finished result to everyone in the room and never tells who sent it', async () => {
    const { base } = await start();
    expect((await openRoom(base)).nightBoard).toBeNull();

    const abort = new AbortController();
    const events = await fetch(`${base}/api/rooms/NIGHT1/events?clientId=phone&role=viewer`, {
      signal: abort.signal,
    });
    const reader = events.body!.getReader();
    const first = await push(base, board(1));
    expect(await first.json()).toEqual({ ok: true, changed: true });

    let seen = '';
    while (!seen.includes('event: night_board')) {
      const { value, done } = await reader.read();
      if (done) break;
      seen += new TextDecoder().decode(value);
    }
    abort.abort();
    expect(seen).toContain('老陈');
    expect(seen).not.toContain('pc-one');

    const shown = await read(base);
    expect(shown).toMatchObject({ unit: '鸡', rounds: 1, transfers: [{ from: '老陈', to: '阿乐', amount: 100 }] });
    expect(shown!.games[0].players.map((p) => p.net)).toEqual([100, -100]);
    expect(JSON.stringify(shown)).not.toContain('pc-one');

    // ruleLabel round-trips cleanly through /night-board and /assistant-setup
    expect(
      (await push(base, board(1, { ruleLabel: '三人场·2、3给1' }))).status
    ).toBe(200);
    expect((await read(base))!.ruleLabel).toBe('三人场·2、3给1');
    const setupRes = await fetch(
      `${base}/api/rooms/NIGHT1/assistant-setup`,
      json({
        active: true,
        mode: 'solo',
        modeLabel: '各自为战',
        ruleLabel: '三人场·1收2跑3出',
        soloPayout: 'head_tail',
        players: [
          { name: '阿乐', factorPct: 100 },
          { name: '老陈', factorPct: 100 },
          { name: '小宝', factorPct: 100 },
        ],
      })
    );
    expect(setupRes.status).toBe(200);
    const snapWithSetup = (await (await fetch(`${base}/api/rooms/NIGHT1`)).json()) as {
      assistantSetup: { ruleLabel?: string; soloPayout?: string } | null;
    };
    expect(snapWithSetup.assistantSetup?.ruleLabel).toBe('三人场·1收2跑3出');
    expect(snapWithSetup.assistantSetup?.soloPayout).toBe('head_tail');

    // Invalid soloPayout values are dropped safely
    const badPayoutRes = await fetch(
      `${base}/api/rooms/NIGHT1/assistant-setup`,
      json({
        active: true,
        mode: 'solo',
        modeLabel: '各自为战',
        soloPayout: 'unknown_mode',
        players: [{ name: '阿乐', factorPct: 100 }],
      })
    );
    expect(badPayoutRes.status).toBe(200);
    const snapBadPayout = (await (await fetch(`${base}/api/rooms/NIGHT1`)).json()) as {
      assistantSetup: { soloPayout?: string } | null;
    };
    expect(snapBadPayout.assistantSetup?.soloPayout).toBeUndefined();

    // 内容没变：不重复广播，也不改更新时间
    expect(await (await push(base, board(1, { ruleLabel: '三人场·2、3给1' }))).json()).toEqual({
      ok: true,
      changed: false,
    });
    const stableAt = (await read(base))!.updatedAt;
    expect(await (await push(base, board(1, { ruleLabel: '三人场·2、3给1' }))).json()).toEqual({
      ok: true,
      changed: false,
    });
    expect((await read(base))!.updatedAt).toBe(stableAt);
  });

  it('keeps the result after a server restart and after the computer says goodbye', async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-night-'));
    dirs.push(dir);
    const one = await start({ dataDir: dir });
    await openRoom(one.base);
    await push(one.base, board(2));
    await fetch(
      `${one.base}/api/rooms/NIGHT1/assistant-setup`,
      json({ active: false, disconnect: true, mode: 'solo', players: [] })
    );
    expect((await read(one.base))!.rounds).toBe(2);

    await one.inst.closeAll();
    const two = await start({ dataDir: dir });
    expect(await read(two.base)).toMatchObject({ rounds: 2, unit: '鸡' });
    // 重启后仍记得是哪台电脑在算分
    expect((await push(two.base, board(3, { source: 'pc-two' }))).status).toBe(409);
    expect((await push(two.base, board(3))).status).toBe(200);
  });

  it('follows one computer at a time', async () => {
    const { base } = await start({ nightBoardHoldMs: 150 });
    await openRoom(base);
    await push(base, board(2));

    const other = await push(base, board(3, { source: 'pc-two' }));
    expect(other.status).toBe(409);
    expect(await other.json()).toMatchObject({ error: 'another_computer' });
    expect((await read(base))!.rounds).toBe(2);

    // 点了「重新同步到网页」：以这台为准，原来那台退到一边
    expect((await push(base, board(3, { source: 'pc-two', takeOver: true }))).status).toBe(200);
    expect((await push(base, board(2))).status).toBe(409);

    // 正在算分的电脑安静下来之后，另一台打了更新的一局才自动接上；旧结果不行
    await new Promise((r) => setTimeout(r, 200));
    expect((await push(base, board(2))).status).toBe(409);
    expect((await push(base, board(4))).status).toBe(200);
    expect((await read(base))!.rounds).toBe(4);
  });

  it('clears the page only when the computer that keeps score deleted its last game', async () => {
    const { base } = await start();
    await openRoom(base);
    await push(base, board(1));
    expect((await push(base, { source: 'pc-two', cleared: true })).status).toBe(409);
    expect((await push(base, { source: 'pc-one', people: [], games: [] })).status).toBe(400);
    expect(await read(base)).not.toBeNull();
    expect(await (await push(base, { source: 'pc-one', cleared: true })).json()).toEqual({ ok: true, changed: true });
    expect(await read(base)).toBeNull();
  });

  it('needs the room PIN and stops after the table is settled', async () => {
    const { base } = await start();
    const { hostToken } = await openRoom(base, { pin: '2468' });
    expect((await push(base, board(1))).status).toBe(403);
    expect((await push(base, board(1), '2468')).status).toBe(200);
    const settled = await fetch(`${base}/api/rooms/NIGHT1/meta`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', 'X-Host-Token': hostToken, 'X-Room-Pin': '2468' },
      body: JSON.stringify({ status: 'settled' }),
    });
    expect(settled.status).toBe(200);
    const late = await push(base, board(2), '2468');
    expect(late.status).toBe(423);
    expect((await read(base))!.rounds).toBe(1);
  });

  it('never offers a game to fill in once the computer has scored it', async () => {
    const { base } = await start();
    await openRoom(base, { room: createFreshRoom('桌面自动桌') });
    const sendGame = (gameId: string) =>
      fetch(
        `${base}/api/rooms/NIGHT1/ingest`,
        json({
          source: 'lcu',
          gameId,
          queueName: '海克斯大乱斗',
          players: ['阿乐', '老陈'].map((summonerName) => ({ summonerName, damage: 20000 })),
        })
      );
    const waiting = async () =>
      (
        (await (await fetch(`${base}/api/rooms/NIGHT1`)).json()) as { pendingIngests: { gameId: string }[] }
      ).pendingIngests.map((i) => i.gameId);

    await push(base, board(2));
    for (const id of ['G1', 'G2', 'OTHER']) expect((await sendGame(id)).status).toBe(201);

    // 电脑上删掉第 2 局、之后又开了新的一晚：算过的局都不能回来变成「待填入」
    await push(base, board(1));
    expect(await waiting()).toEqual(['G1', 'OTHER']);
    await push(base, board(1, { date: '2026-12-23', games: [{ ...game(1), gameId: 'NEXT' }] }));
    expect(await waiting()).toEqual(['OTHER']);

    // 选了网页手记的桌要逐局填，待填入的局得留着
    const { room, version } = (await (await fetch(`${base}/api/rooms/NIGHT1`)).json()) as {
      room: Record<string, unknown>;
      version: number;
    };
    const saved = await fetch(`${base}/api/rooms/NIGHT1`, {
      ...json({ room: { ...room, scoreSource: 'web' }, baseVersion: version }),
      method: 'PUT',
    });
    expect(saved.status).toBe(200);
    expect((await sendGame('NEXT')).status).toBe(201);
    await push(base, { source: 'pc-one', cleared: true });
    expect(await waiting()).toEqual(['OTHER', 'NEXT']);
  });

  it('keeps pending ingests untouched on legacy web-manual rooms (scoreSource unset + existing rounds)', async () => {
    const { base } = await start();
    await openRoom(base); // createDemoRoom() has existing manual rounds and unset scoreSource
    const sendGame = (gameId: string) =>
      fetch(
        `${base}/api/rooms/NIGHT1/ingest`,
        json({
          source: 'lcu',
          gameId,
          queueName: '海克斯大乱斗',
          players: ['阿乐', '老陈'].map((summonerName) => ({ summonerName, damage: 20000 })),
        })
      );
    const waiting = async () =>
      (
        (await (await fetch(`${base}/api/rooms/NIGHT1`)).json()) as { pendingIngests: { gameId: string }[] }
      ).pendingIngests.map((i) => i.gameId);

    await push(base, board(2));
    for (const id of ['G1', 'G2']) expect((await sendGame(id)).status).toBe(201);
    await push(base, board(1));
    expect(await waiting()).toEqual(['G1', 'G2']);
  });

  it('reflects nightBoard counts in lobby summary for desktop-scored rooms and ignores fast-clock heartbeat drift', async () => {
    const { base } = await start();
    await openRoom(base, { room: createFreshRoom('公开自动桌'), visibility: 'public' });

    // Client clock 10 minutes ahead of server
    const futureMs = Date.now() + 600_000;
    const first = await push(base, board(2, { remakes: 1, lastGameAtMs: futureMs }));
    expect(await first.json()).toEqual({ ok: true, changed: true });
    const firstUpdatedAt = (await read(base))!.updatedAt;

    await new Promise((r) => setTimeout(r, 25));
    const heartbeat = await push(base, board(2, { remakes: 1, lastGameAtMs: futureMs }));
    expect(await heartbeat.json()).toEqual({ ok: true, changed: false });
    expect((await read(base))!.updatedAt).toBe(firstUpdatedAt);

    // Public lobby summary reflects nightBoard rounds/validRounds/playerCount/totalPlayers/unitLabel/updatedAt
    const lobbyRes = await fetch(`${base}/api/rooms`);
    expect(lobbyRes.status).toBe(200);
    const lobby = (await lobbyRes.json()) as {
      tables: Array<{
        roomCode: string;
        roundCount: number;
        validRounds: number;
        playerCount: number;
        totalPlayers: number;
        unitLabel: string;
        updatedAt: string;
      }>;
    };
    const row = lobby.tables.find((t) => t.roomCode === 'NIGHT1');
    expect(row).toMatchObject({
      roundCount: 3,
      validRounds: 2,
      playerCount: 2,
      totalPlayers: 2,
      unitLabel: '鸡',
      updatedAt: firstUpdatedAt,
    });
  });

  it('goes back to the previous result when the disk cannot be written', async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-night-'));
    dirs.push(dir);
    const { base } = await start({ dataDir: dir });
    await openRoom(base);
    await push(base, board(1));
    fs.rmSync(dir, { recursive: true, force: true });
    expect((await push(base, board(2))).status).toBe(500);
    const health = (await (await fetch(`${base}/api/health`)).json()) as {
      metrics: { errors5xx: number };
    };
    expect(health.metrics.errors5xx).toBeGreaterThanOrEqual(1);
    expect((await read(base))!.rounds).toBe(1);
    fs.mkdirSync(dir, { recursive: true });
    expect((await push(base, board(2))).status).toBe(200);
    expect((await read(base))!.rounds).toBe(2);
  });
});

describe('a friend whose room cannot be read', () => {
  const goneAccordingTo = async (base: string) => {
    const res = await fetchRemoteRoom(base, 'NIGHT1');
    expect(res.ok).toBe(false);
    return !res.ok && isRoomGone(res);
  };

  it('is told that the room is gone only when our server says so, not a proxy while it restarts', async () => {
    const { base } = await start();
    expect(await goneAccordingTo(base)).toBe(true);

    let status = 404;
    const proxy = http.createServer((_req, res) => {
      res.writeHead(status, { 'Content-Type': 'text/html' });
      res.end('<html>page not found</html>');
    });
    await new Promise<void>((resolve) => proxy.listen(0, '127.0.0.1', () => resolve()));
    const proxyBase = `http://127.0.0.1:${(proxy.address() as AddressInfo).port}`;
    try {
      expect(await goneAccordingTo(proxyBase)).toBe(false);
      status = 502;
      expect(await goneAccordingTo(proxyBase)).toBe(false);
    } finally {
      proxy.closeAllConnections();
      await new Promise((resolve) => proxy.close(resolve));
    }
    expect(await goneAccordingTo(proxyBase)).toBe(false); // nobody answers at all
  });
});

describe('validateNightBoardPayload', () => {
  it('cleans single bad values instead of refusing the whole night', () => {
    const res = validateNightBoardPayload({
      ...board(1),
      source: ' pc one!<script> ',
      date: 'tonight',
      unit: '',
      lastGameAtMs: Date.now() + 9e9,
      people: [{ name: '  ' }, null, { name: '阿乐', net: 'x', games: -4 }],
      transfers: [{ from: 'a', to: 'b', amount: -5 }, { from: '', to: 'b', amount: 5 }],
      games: [
        { ...game(1), gameId: 5050, mode: '???', players: [{ name: '阿乐', group: 'A', net: 1e99, puuid: 'secret' }] },
        { no: 2, mode: '2+2', remake: true, players: [{ name: '阿乐' }] },
      ],
    });
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.source).toBe('pconescript');
    expect(res.board.date).toBe('');
    expect(res.board.unit).toBe('分');
    expect(res.board.lastGameAtMs).toBeLessThanOrEqual(Date.now());
    expect(res.board.people).toEqual([
      { name: '阿乐', games: 0, wins: 0, lasts: 0, net: 0, avgDamage: 0, maxDamage: 0 },
    ]);
    expect(res.board.transfers).toEqual([]);
    expect(res.board.games[0]).toMatchObject({ gameId: '5050', mode: 'solo' });
    expect(res.board.games[0].players[0]).toMatchObject({ group: '', net: 1_000_000_000 });
    expect(res.board.games[1]).toMatchObject({ mode: '2+2', remake: true, players: [] });
    expect(JSON.stringify(res.board)).not.toContain('secret');
  });

  it('refuses what is not a result at all', () => {
    for (const bad of [null, [], 'x', {}, { source: '!!!', games: [game(1)] }, { source: 'pc' }]) {
      expect(validateNightBoardPayload(bad).ok).toBe(false);
    }
  });
});
