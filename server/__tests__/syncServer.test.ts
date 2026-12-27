import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { afterEach, describe, expect, it } from 'vitest';
import { createDemoRoom } from '../../src/engine/demoData';
import {
  buildHexAramConnectUri,
  buildInviteMessage,
  buildShareOriginCandidates,
  buildShareRoomUrl,
  checkServerHealth,
  consumeRemoteIngest,
  createRemoteRoom,
  deleteRemoteRoom,
  extractJoinInfoFromInput,
  fetchDownloadsManifest,
  fetchLobbyTables,
  fetchNetworkInfo,
  fetchReleaseManifest,
  fetchRemoteRoom,
  generateQrCodeDataUrl,
  ingestMatchToRemoteRoom,
  joinRemoteSeat,
  parseJoinParamsFromSearch,
  parseSafeHttpOrigin,
  pushRemoteRoom,
  resolveLcuServerUrl,
  resolveShareSyncServer,
  updateRemoteTableMeta,
  verifyRoomPin,
} from '../../src/sync/syncClient';
import {
  createSyncServer,
  scoreLanInterface,
  SyncServerInstance,
} from '../syncCore.mjs';

interface SseReceivedEvent {
  event: string;
  data: unknown;
}

function connectSseClient(url: string): {
  events: SseReceivedEvent[];
  waitForEvent: (eventName: string, minCount?: number, timeoutMs?: number) => Promise<SseReceivedEvent>;
  close: () => void;
} {
  const events: SseReceivedEvent[] = [];
  const waiters: Array<() => void> = [];
  let buffer = '';

  const req = http.get(url, (res) => {
    res.setEncoding('utf8');
    res.on('data', (chunk: string) => {
      buffer += chunk;
      let sepIdx = buffer.indexOf('\n\n');
      while (sepIdx >= 0) {
        const block = buffer.slice(0, sepIdx);
        buffer = buffer.slice(sepIdx + 2);
        let eventName = 'message';
        const dataLines: string[] = [];
        for (const line of block.split('\n')) {
          if (line.startsWith('event:')) {
            eventName = line.slice(6).trim();
          } else if (line.startsWith('data:')) {
            dataLines.push(line.slice(5).trim());
          }
        }
        if (dataLines.length > 0) {
          try {
            events.push({
              event: eventName,
              data: JSON.parse(dataLines.join('\n')),
            });
          } catch {
            events.push({ event: eventName, data: dataLines.join('\n') });
          }
          for (const notify of waiters.splice(0)) notify();
        }
        sepIdx = buffer.indexOf('\n\n');
      }
    });
  });

  const waitForEvent = (
    eventName: string,
    minCount: number = 1,
    timeoutMs: number = 3000
  ): Promise<SseReceivedEvent> =>
    new Promise((resolve, reject) => {
      const check = () => {
        const matched = events.filter((e) => e.event === eventName);
        if (matched.length >= minCount) {
          resolve(matched[minCount - 1]);
          return true;
        }
        return false;
      };
      if (check()) return;
      const timer = setTimeout(() => {
        reject(new Error(`Timed out waiting for SSE event "${eventName}"`));
      }, timeoutMs);
      const onNotify = () => {
        if (check()) {
          clearTimeout(timer);
        } else {
          waiters.push(onNotify);
        }
      };
      waiters.push(onNotify);
    });

  return {
    events,
    waitForEvent,
    close: () => {
      req.destroy();
    },
  };
}

async function startTestServer(
  opts?: Parameters<typeof createSyncServer>[0]
): Promise<{ instance: SyncServerInstance; baseUrl: string }> {
  const instance = createSyncServer({
    dataDir: null,
    heartbeatMs: 60_000,
    ...opts,
  });
  await new Promise<void>((resolve) => {
    instance.server.listen(0, '127.0.0.1', () => resolve());
  });
  const addr = instance.server.address();
  const port = typeof addr === 'object' && addr ? addr.port : 0;
  return { instance, baseUrl: `http://127.0.0.1:${port}` };
}

const activeServers: SyncServerInstance[] = [];
const tempDirs: string[] = [];

afterEach(async () => {
  while (activeServers.length > 0) {
    const inst = activeServers.pop()!;
    await inst.closeAll();
  }
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop()!;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

describe('Multi-device real-time sync server (HTTP + SSE + persistence + PIN + ingest)', () => {
  it('supports health check, network-info, room creation, optimistic concurrency conflict, PIN enforcement, and real-time multi-client SSE sync', async () => {
    const { instance, baseUrl } = await startTestServer();
    activeServers.push(instance);

    // 1. Health & network info
    const health = await checkServerHealth(baseUrl);
    expect(health.online).toBe(true);
    const netInfo = await fetchNetworkInfo(baseUrl);
    expect(netInfo).not.toBeNull();
    expect(netInfo!.port).toBeGreaterThan(0);

    // 2. Create PIN-protected room
    const demo = createDemoRoom();
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      pin: '2468',
      roomCode: 'ARAM99',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;
    expect(created.snapshot.roomCode).toBe('ARAM99');
    expect(created.snapshot.version).toBe(1);
    expect(created.snapshot.hasPin).toBe(true);

    // Duplicate room code rejected with 409
    const dup = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'ARAM99',
    });
    expect(dup.ok).toBe(false);

    // Non-zero-sum corrupted room rejected with 400
    const corrupt = createDemoRoom();
    corrupt.rounds[0].result.playerBreakdowns[0].totalCents += 100;
    const badCreate = await createRemoteRoom(baseUrl, { room: corrupt });
    expect(badCreate.ok).toBe(false);

    // 3. Connect two SSE clients: Host PC + Mobile Teammate
    const hostSse = connectSseClient(
      `${baseUrl}/api/rooms/ARAM99/events?clientId=host_1&nickname=房主PC&role=editor`
    );
    const mobileSse = connectSseClient(
      `${baseUrl}/api/rooms/ARAM99/events?clientId=phone_2&nickname=手机队友&role=viewer`
    );

    try {
      const snapHost = await hostSse.waitForEvent('snapshot');
      expect((snapHost.data as { roomCode: string }).roomCode).toBe('ARAM99');

      const snapMobile = await mobileSse.waitForEvent('snapshot');
      expect((snapMobile.data as { version: number }).version).toBe(1);

      // Presence reflects both connected devices
      const pres = await hostSse.waitForEvent('presence', 2);
      const participants = (
        pres.data as { participants: Array<{ clientId: string; role: string }> }
      ).participants;
      expect(participants.map((p) => p.clientId).sort()).toEqual([
        'host_1',
        'phone_2',
      ]);

      // 4. Write without PIN or wrong PIN returns 403 forbidden
      const updatedRoom = { ...demo, name: '周五晚5黑联机桌' };
      const noPinPush = await pushRemoteRoom(baseUrl, 'ARAM99', {
        room: updatedRoom,
        baseVersion: 1,
        clientId: 'host_1',
        nickname: '房主PC',
      });
      expect(noPinPush.ok).toBe(false);
      if (!noPinPush.ok) expect(noPinPush.kind).toBe('forbidden');

      // 5. Valid PIN push succeeds -> v2 & broadcasts room_updated to mobile SSE client in real time!
      const okPush = await pushRemoteRoom(baseUrl, 'ARAM99', {
        room: updatedRoom,
        baseVersion: 1,
        clientId: 'host_1',
        nickname: '房主PC',
        pin: '2468',
      });
      expect(okPush.ok).toBe(true);
      if (okPush.ok) expect(okPush.version).toBe(2);

      const mobileUpdate = await mobileSse.waitForEvent('room_updated');
      const mobilePayload = mobileUpdate.data as {
        version: number;
        room: { name: string };
      };
      expect(mobilePayload.version).toBe(2);
      expect(mobilePayload.room.name).toBe('周五晚5黑联机桌');

      // 6. Stale baseVersion triggers 409 optimistic concurrency conflict without overwriting!
      const stalePush = await pushRemoteRoom(baseUrl, 'ARAM99', {
        room: { ...demo, name: '过期的旧版本写入' },
        baseVersion: 1,
        clientId: 'phone_2',
        nickname: '手机队友',
        pin: '2468',
      });
      expect(stalePush.ok).toBe(false);
      if (!stalePush.ok) {
        expect(stalePush.kind).toBe('conflict');
        if (stalePush.kind === 'conflict') {
          expect(stalePush.conflict.latestVersion).toBe(2);
          expect(stalePush.conflict.room.name).toBe('周五晚5黑联机桌');
        }
      }

      // 7. LCU companion script pushes a match -> broadcasts match_ingested & deduplicates gameId
      const ingestRes = await ingestMatchToRemoteRoom(
        baseUrl,
        'ARAM99',
        {
          source: 'lcu',
          gameId: '987654321',
          queueName: '海克斯大乱斗',
          gameDurationSec: 1080,
          matchOutcome: 'win',
          players: [
            {
              summonerName: '炫神',
              damage: 55000,
              damageTaken: 21000,
              gold: 15500,
              kills: 15,
              deaths: 5,
              assists: 18,
              healing: 1200,
              pentakills: 0,
              augments: [1025],
            },
          ],
          bannedAugmentsDetected: [
            { summonerName: '炫神', augmentId: 1025, cnName: '俯冲轰炸' },
          ],
        },
        '2468'
      );
      expect(ingestRes.ok).toBe(true);
      if (!ingestRes.ok) return;
      expect(ingestRes.duplicate).toBe(false);

      const sseIngest = await hostSse.waitForEvent('match_ingested');
      expect(
        (sseIngest.data as { ingest: { gameId: string } }).ingest.gameId
      ).toBe('987654321');

      // Duplicate gameId returns duplicate: true without adding a second copy
      const dupIngest = await ingestMatchToRemoteRoom(
        baseUrl,
        'ARAM99',
        {
          source: 'lcu',
          gameId: '987654321',
          queueName: '海克斯大乱斗',
          gameDurationSec: 1080,
          matchOutcome: 'win',
          players: [
            {
              summonerName: '炫神',
              damage: 55000,
              damageTaken: 21000,
              gold: 15500,
              kills: 15,
              deaths: 5,
              assists: 18,
              healing: 1200,
              pentakills: 0,
            },
          ],
          bannedAugmentsDetected: [],
        },
        '2468'
      );
      expect(dupIngest.ok).toBe(true);
      if (dupIngest.ok) expect(dupIngest.duplicate).toBe(true);

      // Consuming ingest removes it from pendingIngests and broadcasts ingest_consumed
      const consumeRes = await consumeRemoteIngest(
        baseUrl,
        'ARAM99',
        ingestRes.ingest.id,
        '2468'
      );
      expect(consumeRes.ok).toBe(true);
      await mobileSse.waitForEvent('ingest_consumed');

      const latestFetch = await fetchRemoteRoom(baseUrl, 'ARAM99');
      expect(latestFetch.ok).toBe(true);
      if (latestFetch.ok) {
        expect(latestFetch.snapshot.pendingIngests).toHaveLength(0);
      }
    } finally {
      hostSse.close();
      mobileSse.close();
    }
  });

  it('persists rooms, versions, PIN hashes, and pending ingests to disk across server restarts', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-sync-'));
    tempDirs.push(tmpDir);

    const demo = createDemoRoom();
    const s1 = await startTestServer({ dataDir: tmpDir });
    const created = await createRemoteRoom(s1.baseUrl, {
      room: demo,
      roomCode: 'DISK88',
      pin: '9999',
    });
    expect(created.ok).toBe(true);
    await pushRemoteRoom(s1.baseUrl, 'DISK88', {
      room: { ...demo, name: '重启后持久化测试桌' },
      baseVersion: 1,
      clientId: 'c1',
      nickname: '房主',
      pin: '9999',
    });
    await s1.instance.closeAll();

    // Restart a brand-new server pointing to the same dataDir
    const s2 = await startTestServer({ dataDir: tmpDir });
    activeServers.push(s2.instance);

    const fetched = await fetchRemoteRoom(s2.baseUrl, 'DISK88');
    expect(fetched.ok).toBe(true);
    if (fetched.ok) {
      expect(fetched.snapshot.version).toBe(2);
      expect(fetched.snapshot.hasPin).toBe(true);
      expect(fetched.snapshot.room.name).toBe('重启后持久化测试桌');
    }

    // Wrong PIN still rejected after restart
    const wrongPin = await pushRemoteRoom(s2.baseUrl, 'DISK88', {
      room: demo,
      baseVersion: 2,
      clientId: 'c2',
      nickname: '入侵者',
      pin: '0000',
    });
    expect(wrongPin.ok).toBe(false);
    if (!wrongPin.ok) expect(wrongPin.kind).toBe('forbidden');
  });

  it('serves built static SPA files and blocks path-traversal attempts', async () => {
    const staticDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-dist-'));
    tempDirs.push(staticDir);
    fs.writeFileSync(
      path.join(staticDir, 'index.html'),
      '<!doctype html><title>HEX-ARAM-SPA</title>',
      'utf8'
    );

    const { instance, baseUrl } = await startTestServer({ staticDir });
    activeServers.push(instance);

    // SPA route with ?join=CODE serves index.html
    const spaRes = await fetch(`${baseUrl}/?join=ARAM99`);
    expect(spaRes.status).toBe(200);
    expect(await spaRes.text()).toContain('HEX-ARAM-SPA');

    // Encoded path traversal must NOT leak files outside staticDir (falls back safely or 404, never leaks package.json)
    const travRes = await fetch(`${baseUrl}/..%2Fpackage.json`);
    const travBody = await travRes.text();
    expect(travBody).not.toContain('"vitest"');
  });

  it('builds & parses QR share URLs cleanly and generates valid base64 PNG QR codes offline', async () => {
    const editUrl = buildShareRoomUrl({
      origin: 'http://192.168.1.25:8787',
      roomCode: 'ab34cd',
      role: 'editor',
    });
    expect(editUrl).toBe('http://192.168.1.25:8787/?join=AB34CD');
    expect(parseJoinParamsFromSearch(new URL(editUrl).search)).toEqual({
      roomCode: 'AB34CD',
      role: 'editor',
      syncServer: '',
    });

    const viewUrl = buildShareRoomUrl({
      origin: 'https://aram.example.com',
      roomCode: 'AB34CD',
      role: 'viewer',
      syncServer: 'https://sync.example.com',
    });
    expect(parseJoinParamsFromSearch(new URL(viewUrl).search)).toEqual({
      roomCode: 'AB34CD',
      role: 'viewer',
      syncServer: 'https://sync.example.com',
    });

    const qrPng = await generateQrCodeDataUrl(editUrl);
    expect(qrPng.startsWith('data:image/png;base64,')).toBe(true);
    expect(qrPng.length).toBeGreaterThan(200);

    // Physical LAN adapters rank above overlay VPNs and virtual WSL/VMware adapters
    expect(scoreLanInterface('WLAN', '192.168.1.50')).toBeGreaterThan(
      scoreLanInterface('Tailscale', '100.95.1.2')
    );
    expect(scoreLanInterface('WLAN', '10.196.211.48')).toBeGreaterThan(
      scoreLanInterface('vEthernet (WSL)', '172.31.144.1')
    );

    // Loopback syncServer (localhost / 127.0.0.1) MUST NOT leak into LAN mobile QR URLs!
    expect(
      resolveShareSyncServer('http://192.168.1.25:8787', 'http://127.0.0.1:8787')
    ).toBeUndefined();
    expect(
      buildShareRoomUrl({
        origin: 'http://192.168.1.25:5173',
        roomCode: 'AB34CD',
        role: 'editor',
        syncServer: 'http://localhost:8787',
      })
    ).toBe('http://192.168.1.25:5173/?join=AB34CD');
  });

  it('handles malformed percent-encoding without crashing, rejects unversioned PUT overwrites, and validates PIN via /verify-pin', async () => {
    const { instance, baseUrl } = await startTestServer();
    activeServers.push(instance);

    // 1. Malformed URL encoding returns clean 400 instead of unhandled URIError crash
    const badUriRes = await fetch(`${baseUrl}/api/rooms/%E0%A4%A`);
    expect(badUriRes.status).toBe(400);

    // 2. Create PIN-protected room & test /verify-pin
    const demo = createDemoRoom();
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'SAFE01',
      pin: '4321',
    });
    expect(created.ok).toBe(true);

    const badPinCheck = await verifyRoomPin(baseUrl, 'SAFE01', '0000');
    expect(badPinCheck.ok).toBe(false);
    const okPinCheck = await verifyRoomPin(baseUrl, 'SAFE01', '4321');
    expect(okPinCheck.ok).toBe(true);

    // 3. PUT without baseVersion (and force=false) MUST be rejected with 400 (cannot bypass optimistic lock!)
    const noVerRes = await fetch(`${baseUrl}/api/rooms/SAFE01`, {
      method: 'PUT',
      headers: {
        'Content-Type': 'application/json',
        'X-Room-Pin': '4321',
      },
      body: JSON.stringify({ room: { ...demo, name: '未带版本号覆盖' } }),
    });
    expect(noVerRes.status).toBe(400);
    const checkRoom = await fetchRemoteRoom(baseUrl, 'SAFE01');
    expect(checkRoom.ok).toBe(true);
    if (checkRoom.ok) {
      expect(checkRoom.snapshot.version).toBe(1);
      expect(checkRoom.snapshot.room.name).toBe(demo.name);
    }
  });

  it('isolates multiple concurrent tables, hides private tables from lobby, and handles atomic concurrent join-seat + settlement locking', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-cloud-'));
    tempDirs.push(tmpDir);
    // Drop a stray .tmp file to verify startup cleanup
    fs.writeFileSync(path.join(tmpDir, 'OLDTMP.json.123.tmp'), '{}', 'utf8');

    const { instance, baseUrl } = await startTestServer({
      dataDir: tmpDir,
      deployMode: 'cloud',
      trustProxy: true,
    });
    activeServers.push(instance);

    expect(fs.existsSync(path.join(tmpDir, 'OLDTMP.json.123.tmp'))).toBe(false);

    // Create 3 concurrent tables: Public Open, Private Open, Public Settled
    const roomA = createDemoRoom();
    roomA.id = 'room_a';
    roomA.name = '北京上海5黑A桌';
    roomA.players = [roomA.players[0]]; // Start with only host for remote group-forming
    roomA.rounds = [];

    const roomB = createDemoRoom();
    roomB.id = 'room_b';
    roomB.name = '私密亲友B桌';

    const roomC = createDemoRoom();
    roomC.id = 'room_c';
    roomC.name = '昨晚已结算C桌';

    const cA = await createRemoteRoom(baseUrl, {
      room: roomA,
      roomCode: 'TABLEA',
      visibility: 'public',
      hostNickname: '大飞',
      maxSeats: 5,
    });
    const cB = await createRemoteRoom(baseUrl, {
      room: roomB,
      roomCode: 'TABLEB',
      visibility: 'private',
      pin: '7777',
      hostNickname: '隐身人',
    });
    const cC = await createRemoteRoom(baseUrl, {
      room: roomC,
      roomCode: 'TABLEC',
      visibility: 'public',
      hostNickname: '老陈',
    });
    expect(cA.ok && cB.ok && cC.ok).toBe(true);

    // Mark Table C as settled
    const settleC = await updateRemoteTableMeta(baseUrl, 'TABLEC', {
      status: 'settled',
    });
    expect(settleC.ok).toBe(true);

    // Lobby MUST expose ONLY public tables (TABLEA & TABLEC) and NEVER leak private TABLEB
    const lobbyAll = await fetchLobbyTables(baseUrl);
    expect(lobbyAll.ok).toBe(true);
    if (!lobbyAll.ok) return;
    expect(lobbyAll.data.tables.map((t) => t.roomCode)).toEqual(['TABLEA', 'TABLEC']);
    expect(lobbyAll.data.stats.totalRooms).toBe(3);
    expect(lobbyAll.data.stats.publicRooms).toBe(2);
    expect(lobbyAll.data.stats.openRooms).toBe(2);
    expect(lobbyAll.data.stats.settledRooms).toBe(1);

    // Filter by status=open and search query
    const lobbyOpen = await fetchLobbyTables(baseUrl, { status: 'open', q: '北京' });
    expect(lobbyOpen.ok).toBe(true);
    if (lobbyOpen.ok) {
      expect(lobbyOpen.data.tables.map((t) => t.roomCode)).toEqual(['TABLEA']);
    }

    // Connect SSE clients to Table A and Table B to verify strict cross-table isolation
    const sseA = connectSseClient(
      `${baseUrl}/api/rooms/TABLEA/events?clientId=a1&nickname=大飞&role=editor`
    );
    const sseB = connectSseClient(
      `${baseUrl}/api/rooms/TABLEB/events?clientId=b1&nickname=老王&role=editor`
    );

    try {
      await sseA.waitForEvent('snapshot');
      await sseB.waitForEvent('snapshot');

      // 4 remote friends join TABLEA concurrently — atomic /join-seat produces ZERO 409 conflicts!
      const joinResults = await Promise.all([
        joinRemoteSeat(baseUrl, 'TABLEA', { name: '上海阿水' }),
        joinRemoteSeat(baseUrl, 'TABLEA', { name: '深圳小虎' }),
        joinRemoteSeat(baseUrl, 'TABLEA', { name: '成都左手' }),
        joinRemoteSeat(baseUrl, 'TABLEA', { name: '武汉小天' }),
      ]);
      for (const jr of joinResults) {
        expect(jr.ok).toBe(true);
        if (jr.ok) expect(jr.alreadySeated).toBe(false);
      }

      // Duplicate join is idempotent
      const dupJoin = await joinRemoteSeat(baseUrl, 'TABLEA', { name: '上海阿水' });
      expect(dupJoin.ok).toBe(true);
      if (dupJoin.ok) expect(dupJoin.alreadySeated).toBe(true);

      const snapA = await fetchRemoteRoom(baseUrl, 'TABLEA');
      expect(snapA.ok).toBe(true);
      if (!snapA.ok) return;
      expect(snapA.snapshot.room.players).toHaveLength(5);
      expect(snapA.snapshot.version).toBe(5);

      // Table B SSE MUST NOT have received any room_updated events from Table A!
      expect(sseB.events.filter((e) => e.event === 'room_updated')).toHaveLength(0);

      // Settle Table A -> broadcasts meta_updated and locks writes with 423
      const settleA = await updateRemoteTableMeta(baseUrl, 'TABLEA', {
        status: 'settled',
      });
      expect(settleA.ok).toBe(true);
      const metaEv = await sseA.waitForEvent('meta_updated');
      expect((metaEv.data as { status: string }).status).toBe('settled');

      const lockedPut = await pushRemoteRoom(baseUrl, 'TABLEA', {
        room: snapA.snapshot.room,
        baseVersion: snapA.snapshot.version + 1,
        clientId: 'a1',
        nickname: '大飞',
      });
      expect(lockedPut.ok).toBe(false);
      if (!lockedPut.ok) expect(lockedPut.kind).toBe('locked');

      const lockedSeat = await joinRemoteSeat(baseUrl, 'TABLEA', { name: '迟到队友' });
      expect(lockedSeat.ok).toBe(false);

      // Reopen Table A -> mutations work again!
      const reopenA = await updateRemoteTableMeta(baseUrl, 'TABLEA', { status: 'open' });
      expect(reopenA.ok).toBe(true);
      const lateSeat = await joinRemoteSeat(baseUrl, 'TABLEA', {
        name: '观战老板',
        role: 'spectator',
      });
      expect(lateSeat.ok).toBe(true);

      // Delete Table B (requires PIN) -> broadcasts room_closed and deletes disk file
      const badDel = await deleteRemoteRoom(baseUrl, 'TABLEB', '0000');
      expect(badDel.ok).toBe(false);
      const okDel = await deleteRemoteRoom(baseUrl, 'TABLEB', '7777');
      expect(okDel.ok).toBe(true);
      await sseB.waitForEvent('room_closed');
      expect(fs.existsSync(path.join(tmpDir, 'TABLEB.json'))).toBe(false);
      const missingB = await fetchRemoteRoom(baseUrl, 'TABLEB');
      expect(missingB.ok).toBe(false);
    } finally {
      sseA.close();
      sseB.close();
    }

    // Verify cloud metadata (visibility, status, hostNickname, maxSeats) survives restart
    await instance.closeAll();
    const restarted = await startTestServer({ dataDir: tmpDir, deployMode: 'cloud' });
    activeServers.push(restarted.instance);
    const persistedC = await fetchRemoteRoom(restarted.baseUrl, 'TABLEC');
    expect(persistedC.ok).toBe(true);
    if (persistedC.ok) {
      expect(persistedC.snapshot.status).toBe('settled');
      expect(persistedC.snapshot.visibility).toBe('public');
      expect(persistedC.snapshot.hostNickname).toBe('老陈');
    }
  });

  it('protects cloud deployments: hides internal LAN IPs, resolves reverse-proxy domain, enforces rate limits, capacity caps, TTL sweep, and static asset 404s', async () => {
    const staticDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-cloud-dist-'));
    tempDirs.push(staticDir);
    fs.mkdirSync(path.join(staticDir, 'assets'), { recursive: true });
    fs.writeFileSync(path.join(staticDir, 'index.html'), '<title>CLOUD-APP</title>', 'utf8');
    fs.writeFileSync(path.join(staticDir, 'assets', 'main-123.js'), 'console.log(1);', 'utf8');

    const { instance, baseUrl } = await startTestServer({
      staticDir,
      deployMode: 'cloud',
      trustProxy: true,
      maxRooms: 2,
      roomTtlMs: 50,
      rateLimits: {
        createRoomPerHour: 10,
        writePerMin: 100,
        pinFailPer10Min: 2,
      },
    });
    activeServers.push(instance);

    // 1. Reverse-proxy cloud headers resolve public domain cleanly WITHOUT leaking server hostname or LAN IPs
    const netRes = await fetch(`${baseUrl}/api/network-info`, {
      headers: {
        'X-Forwarded-Proto': 'https',
        'X-Forwarded-Host': 'aram.example.com',
        'CF-Connecting-IP': '198.51.100.42',
      },
    });
    expect(netRes.status).toBe(200);
    expect(netRes.headers.get('x-content-type-options')).toBe('nosniff');
    const netJson = (await netRes.json()) as {
      mode: string;
      publicOrigin: string | null;
      hostname: string;
      lanAddresses: unknown[];
      suggestedOrigins: string[];
    };
    expect(netJson.mode).toBe('cloud');
    expect(netJson.publicOrigin).toBe('https://aram.example.com');
    expect(netJson.hostname).toBe('');
    expect(netJson.lanAddresses).toEqual([]);
    expect(netJson.suggestedOrigins).toEqual(['https://aram.example.com']);

    // Verify frontend origin/LCU helpers prioritize public HTTPS domain over loopback/LAN
    const cloudCandidates = buildShareOriginCandidates({
      currentOrigin: 'https://aram.example.com',
      networkInfo: {
        mode: 'cloud',
        publicOrigin: 'https://aram.example.com',
        port: 8787,
        hostname: '',
        lanAddresses: [],
        suggestedOrigins: ['https://aram.example.com'],
      },
    });
    expect(cloudCandidates).toHaveLength(1);
    expect(cloudCandidates[0].origin).toBe('https://aram.example.com');
    expect(
      resolveLcuServerUrl({
        windowOrigin: 'https://aram.example.com',
        windowPort: '',
      })
    ).toBe('https://aram.example.com');
    expect(
      buildInviteMessage({
        roomName: '周五A桌',
        roomCode: 'AB34CD',
        shareUrl: 'https://aram.example.com/?join=AB34CD',
      })
    ).toContain('https://aram.example.com/?join=AB34CD');
    // Partial/malformed origins typed mid-input must never throw
    expect(parseSafeHttpOrigin('https://')).toBeNull();
    expect(parseSafeHttpOrigin('https://bad host')).toBeNull();
    expect(parseSafeHttpOrigin('https://aram.example.com/some/path')).toBe(
      'https://aram.example.com'
    );
    expect(
      buildShareRoomUrl({ origin: 'https://', roomCode: 'AB34CD' })
    ).toBe('/?join=AB34CD');

    // 2. PIN brute-force rate limit triggers 429 after 2 failed attempts
    const demo = createDemoRoom();
    await createRemoteRoom(baseUrl, { room: demo, roomCode: 'PIN001', pin: '9876' });
    const f1 = await fetch(`${baseUrl}/api/rooms/PIN001/verify-pin`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '0000' },
      body: '{}',
    });
    const f2 = await fetch(`${baseUrl}/api/rooms/PIN001/verify-pin`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1111' },
      body: '{}',
    });
    const f3 = await fetch(`${baseUrl}/api/rooms/PIN001/verify-pin`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '9876' },
      body: '{}',
    });
    expect(f1.status).toBe(403);
    expect(f2.status).toBe(403);
    expect(f3.status).toBe(429);

    // 3. maxRooms capacity cap + TTL sweep (active SSE room protected from eviction)
    await createRemoteRoom(baseUrl, { room: demo, roomCode: 'CAP002' });
    const activeSse = connectSseClient(
      `${baseUrl}/api/rooms/PIN001/events?clientId=live1&nickname=桌长&role=editor`
    );
    try {
      await activeSse.waitForEvent('snapshot');
      // 3rd room rejected while both rooms are fresh
      const overflowRes = await fetch(`${baseUrl}/api/rooms`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ room: demo, roomCode: 'CAP003' }),
      });
      expect(overflowRes.status).toBe(503);

      // Advance time past TTL: sweep removes idle CAP002 but preserves SSE-active PIN001!
      const swept = instance.sweepExpiredRooms(Date.now() + 5000);
      expect(swept).toBe(1);
      expect(instance.rooms.has('PIN001')).toBe(true);
      expect(instance.rooms.has('CAP002')).toBe(false);

      // Now 3rd room succeeds cleanly!
      const retryCreate = await createRemoteRoom(baseUrl, { room: demo, roomCode: 'CAP003' });
      expect(retryCreate.ok).toBe(true);
    } finally {
      activeSse.close();
    }

    // 4. Static assets: existing hashed asset gets immutable cache; missing /assets/* returns 404 (not index.html)
    const assetOk = await fetch(`${baseUrl}/assets/main-123.js`);
    expect(assetOk.status).toBe(200);
    expect(assetOk.headers.get('cache-control')).toContain('immutable');
    const assetMissing = await fetch(`${baseUrl}/assets/stale-hash.js`);
    expect(assetMissing.status).toBe(404);
  });

  it('hardens cloud edge cases: NaN options fallback, malformed player validation, settled consume 423, hostToken DELETE guard, and WeChat invite parsing', async () => {
    // 1. NaN server options fall back safely instead of disabling maxRooms or spinning timers
    const { instance, baseUrl } = await startTestServer({
      deployMode: 'cloud',
      maxRooms: Number('not-a-number'),
      heartbeatMs: Number('bad'),
    });
    activeServers.push(instance);

    const health = await checkServerHealth(baseUrl);
    expect(health.online).toBe(true);
    if (health.online) {
      expect(health.health.maxRooms).toBe(500);
    }

    // 2. Malformed player object (missing name) rejected at POST /api/rooms with 400 (never crashes /join-seat with 500)
    const demo = createDemoRoom();
    const badPlayersRoom = {
      ...demo,
      players: [{ id: 'p_broken' } as unknown as (typeof demo.players)[number]],
    };
    const badCreate = await createRemoteRoom(baseUrl, {
      room: badPlayersRoom,
      roomCode: 'BADPLR',
    });
    expect(badCreate.ok).toBe(false);
    if (!badCreate.ok) {
      expect(badCreate.networkError).toBe(false);
      expect(badCreate.httpStatus).toBe(400);
    }

    // 3. No-PIN public room protects DELETE via hostToken (and never leaks hostToken on GET)
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'NOPIN1',
      visibility: 'public',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;
    expect(typeof created.snapshot.hostToken).toBe('string');
    expect((created.snapshot.hostToken || '').length).toBeGreaterThanOrEqual(16);

    const fetched = await fetchRemoteRoom(baseUrl, 'NOPIN1');
    expect(fetched.ok).toBe(true);
    if (fetched.ok) {
      expect(fetched.snapshot.hostToken).toBeUndefined();
    }

    // Ingest a match, then settle table -> /ingest/:id/consume MUST return 423 Locked!
    const ing = await ingestMatchToRemoteRoom(baseUrl, 'NOPIN1', {
      source: 'lcu',
      gameId: 'lock_test_1',
      queueName: '海克斯大乱斗',
      gameDurationSec: 900,
      matchOutcome: 'win',
      players: [
        {
          summonerName: '炫神',
          damage: 30000,
          damageTaken: 12000,
          gold: 11000,
          kills: 5,
          deaths: 5,
          assists: 10,
          healing: 500,
          pentakills: 0,
        },
      ],
      bannedAugmentsDetected: [],
    });
    expect(ing.ok).toBe(true);
    if (!ing.ok) return;

    const settled = await updateRemoteTableMeta(baseUrl, 'NOPIN1', { status: 'settled' });
    expect(settled.ok).toBe(true);

    const lockedConsume = await consumeRemoteIngest(baseUrl, 'NOPIN1', ing.ingest.id);
    expect(lockedConsume.ok).toBe(false);

    // Stranger without hostToken CANNOT delete a no-PIN public table (403)
    const strangerDel = await deleteRemoteRoom(baseUrl, 'NOPIN1');
    expect(strangerDel.ok).toBe(false);

    // Host with hostToken CAN cleanly delete it
    const hostDel = await deleteRemoteRoom(
      baseUrl,
      'NOPIN1',
      undefined,
      created.snapshot.hostToken
    );
    expect(hostDel.ok).toBe(true);

    // 4. WeChat invite parser handles trailing Chinese/ASCII punctuation & mode=view without producing fake domain codes
    expect(
      extractJoinInfoFromInput('快上桌 https://aram.example.com/?join=WIPETEST！')
    ).toEqual({
      roomCode: 'WIPETEST',
      role: undefined,
      syncServer: undefined,
    });
    expect(
      extractJoinInfoFromInput('观战链接：https://aram.example.com/?join=AB34CD&mode=view，速来')
    ).toEqual({
      roomCode: 'AB34CD',
      role: 'viewer',
      syncServer: undefined,
    });
    expect(extractJoinInfoFromInput('https://aram.example.com/no-code-here')).toEqual({
      roomCode: '',
    });
    expect(extractJoinInfoFromInput('房号：XY7890（需编辑口令）')).toEqual({
      roomCode: 'XY7890',
    });
  });

  it('serves gzip-compressed static JS/CSS assets with Vary header and accurate HEAD length', async () => {
    const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-gzip-'));
    tempDirs.push(tmpRoot);
    const staticDir = path.join(tmpRoot, 'dist');
    fs.mkdirSync(path.join(staticDir, 'assets'), { recursive: true });
    const bigJs = `console.log(${JSON.stringify('hex-aram-ledger-'.repeat(200))});`;
    fs.writeFileSync(path.join(staticDir, 'index.html'), '<!doctype html><html><body>OK</body></html>', 'utf8');
    fs.writeFileSync(path.join(staticDir, 'assets', 'bundle-abc.js'), bigJs, 'utf8');

    const { instance, baseUrl } = await startTestServer({
      deployMode: 'cloud',
      staticDir,
    });
    activeServers.push(instance);

    const getRaw = (method: 'GET' | 'HEAD', urlPath: string) =>
      new Promise<{ status: number; headers: Record<string, string | string[] | undefined>; body: Buffer }>((resolve, reject) => {
        const u = new URL(urlPath, baseUrl);
        const req = http.request(
          {
            hostname: u.hostname,
            port: u.port,
            path: u.pathname,
            method,
            headers: { 'Accept-Encoding': 'gzip, deflate' },
          },
          (res) => {
            const chunks: Buffer[] = [];
            res.on('data', (c) => chunks.push(Buffer.from(c)));
            res.on('end', () =>
              resolve({
                status: res.statusCode || 0,
                headers: res.headers,
                body: Buffer.concat(chunks),
              })
            );
          }
        );
        req.on('error', reject);
        req.end();
      });

    const gzRes = await getRaw('GET', '/assets/bundle-abc.js');
    expect(gzRes.status).toBe(200);
    expect(gzRes.headers['content-encoding']).toBe('gzip');
    expect(String(gzRes.headers['vary'] || '')).toContain('Accept-Encoding');
    expect(gzRes.body.length).toBeLessThan(Buffer.byteLength(bigJs));
    expect(zlib.gunzipSync(gzRes.body).toString('utf8')).toBe(bigJs);

    const headRes = await getRaw('HEAD', '/assets/bundle-abc.js');
    expect(headRes.status).toBe(200);
    expect(headRes.headers['content-encoding']).toBe('gzip');
    expect(Number(headRes.headers['content-length'])).toBe(gzRes.body.length);
    expect(headRes.body.length).toBe(0);
  });

  it('hosts /downloads/ outside dist/ with Content-Disposition, HTTP Range (206/416), SHA-256 manifest, and traversal protection', async () => {
    const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-dl-'));
    tempDirs.push(tmpRoot);
    const staticDir = path.join(tmpRoot, 'dist');
    const downloadsDir = path.join(tmpRoot, 'downloads');
    fs.mkdirSync(staticDir, { recursive: true });
    fs.mkdirSync(downloadsDir, { recursive: true });

    fs.writeFileSync(path.join(staticDir, 'index.html'), '<!doctype html><html>SPA</html>', 'utf8');
    fs.writeFileSync(path.join(tmpRoot, 'secret.txt'), 'TOP_SECRET', 'utf8');

    const fakeExeBytes = Buffer.from('MZ' + 'HEX-ARAM-BINARY-PAYLOAD-'.repeat(40), 'utf8');
    const expectedSha = crypto.createHash('sha256').update(fakeExeBytes).digest('hex');
    fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe'), fakeExeBytes);
    fs.writeFileSync(
      path.join(downloadsDir, 'HexAramAssistant.exe.sha256'),
      `${expectedSha}  HexAramAssistant.exe\n`,
      'utf8'
    );

    const { instance, baseUrl } = await startTestServer({
      deployMode: 'cloud',
      staticDir,
      downloadsDir,
    });
    activeServers.push(instance);

    // 1. Manifest lists binary with exact SHA-256 and skips .sha256 sidecar
    const manifest = await fetchDownloadsManifest(baseUrl);
    expect(manifest).toHaveLength(1);
    expect(manifest[0].filename).toBe('HexAramAssistant.exe');
    expect(manifest[0].size).toBe(fakeExeBytes.length);
    expect(manifest[0].sha256).toBe(expectedSha);
    expect(manifest[0].url).toBe('/downloads/HexAramAssistant.exe');

    // 2. Full GET with attachment header & no gzip
    const fullRes = await fetch(`${baseUrl}/downloads/HexAramAssistant.exe`, {
      headers: { 'Accept-Encoding': 'gzip' },
    });
    expect(fullRes.status).toBe(200);
    expect(fullRes.headers.get('content-disposition')).toBe(
      'attachment; filename="HexAramAssistant.exe"'
    );
    expect(fullRes.headers.get('accept-ranges')).toBe('bytes');
    expect(fullRes.headers.get('content-encoding')).toBeNull();
    expect(fullRes.headers.get('cdn-cache-control')).toBe('no-store');
    expect(fullRes.headers.get('x-content-sha256')).toBe(expectedSha);
    const fullBuf = Buffer.from(await fullRes.arrayBuffer());
    expect(fullBuf.equals(fakeExeBytes)).toBe(true);

    // 3. HEAD returns exact length and empty body
    const headRes = await fetch(`${baseUrl}/downloads/HexAramAssistant.exe`, {
      method: 'HEAD',
    });
    expect(headRes.status).toBe(200);
    expect(Number(headRes.headers.get('content-length'))).toBe(fakeExeBytes.length);
    expect((await headRes.arrayBuffer()).byteLength).toBe(0);

    // 4. HTTP Range 206 Partial Content
    const partialRes = await fetch(`${baseUrl}/downloads/HexAramAssistant.exe`, {
      headers: { Range: 'bytes=0-15' },
    });
    expect(partialRes.status).toBe(206);
    expect(partialRes.headers.get('content-range')).toBe(
      `bytes 0-15/${fakeExeBytes.length}`
    );
    const sliceBuf = Buffer.from(await partialRes.arrayBuffer());
    expect(sliceBuf.equals(fakeExeBytes.subarray(0, 16))).toBe(true);

    // 5. Unsatisfiable Range returns 416
    const badRange = await fetch(`${baseUrl}/downloads/HexAramAssistant.exe`, {
      headers: { Range: 'bytes=999999-' },
    });
    expect(badRange.status).toBe(416);
    expect(badRange.headers.get('content-range')).toBe(
      `bytes */${fakeExeBytes.length}`
    );

    // 6. Missing download & traversal NEVER fall back to SPA index.html
    const missing = await fetch(`${baseUrl}/downloads/missing.exe`);
    expect(missing.status).toBe(404);
    expect(await missing.text()).not.toContain('SPA');

    const traversal = await fetch(`${baseUrl}/downloads/..%2Fsecret.txt`);
    expect(traversal.status).toBe(404);
    expect(await traversal.text()).not.toContain('TOP_SECRET');
  });

  it('streams in-memory live-telemetry over SSE with independent rate limiting, floor preservation, optional damage passthrough, and zero disk writes', async () => {
    const tmpData = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-tel-'));
    tempDirs.push(tmpData);

    const { instance, baseUrl } = await startTestServer({
      dataDir: tmpData,
      rateLimits: {
        writePerMin: 3, // very low normal write bucket
        telemetryPerMin: 6, // independent telemetry bucket
      },
    });
    activeServers.push(instance);

    const demo = createDemoRoom();
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'LIVE01',
      pin: '1357',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;

    const sse = connectSseClient(
      `${baseUrl}/api/rooms/LIVE01/events?clientId=web_1&nickname=队友&role=editor`
    );

    try {
      await sse.waitForEvent('snapshot');

      // Wrong PIN rejected with 403
      const badPinRes = await fetch(`${baseUrl}/api/rooms/LIVE01/live-telemetry`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '9999' },
        body: JSON.stringify({ active: true, players: [] }),
      });
      expect(badPinRes.status).toBe(403);

      // Sending damageAvailable: true without numeric damageDealtToChampions MUST honestly normalize to false
      const spoofRes = await fetch(`${baseUrl}/api/rooms/LIVE01/live-telemetry`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1357' },
        body: JSON.stringify({
          active: true,
          damageAvailable: true,
          players: [{ summonerName: '炫神', kills: 5, deaths: 2, assists: 8, itemGold: 9000 }],
        }),
      });
      expect(spoofRes.status).toBe(200);
      const spoofJson = (await spoofRes.json()) as { telemetry: { damageAvailable: boolean } };
      expect(spoofJson.telemetry.damageAvailable).toBe(false);

      // Push live telemetry 4 times (exceeds writePerMin=3, proves independent bucket!)
      for (let i = 0; i < 4; i++) {
        const res = await fetch(`${baseUrl}/api/rooms/LIVE01/live-telemetry`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1357' },
          body: JSON.stringify({
            active: true,
            phase: 'InProgress',
            source: 'liveclient',
            gameMode: 'KIWI',
            mapName: '嚎哭深渊 · 海克斯大乱斗',
            gameTimeSec: 600 + i * 2,
            players: [
              {
                summonerName: '炫神',
                championName: '杰斯',
                floor: 1,
                level: 14,
                kills: 10 + i,
                deaths: 4,
                assists: 12,
                cs: 45,
                itemGold: 11200,
                isDead: false,
                respawnTimerSec: 0,
                pentakills: 0,
                // Future-ready optional passthrough tested on final tick
                ...(i === 3 ? { damageDealtToChampions: 36500 } : {}),
              },
            ],
            recentEvents: [
              { eventName: 'Multikill', eventTimeSec: 590, killerName: '炫神', killStreak: 5, summary: '🔥 五杀！炫神' },
            ],
          }),
        });
        expect(res.status).toBe(200);
      }

      const ev = await sse.waitForEvent('live_telemetry', 5);
      const tel = (ev.data as { telemetry: { damageAvailable: boolean; players: Array<{ floor?: number; damageDealtToChampions?: number }> } }).telemetry;
      expect(tel.damageAvailable).toBe(true);
      expect(tel.players[0].floor).toBe(1);
      expect(tel.players[0].damageDealtToChampions).toBe(36500);

      // Snapshot includes liveTelemetry, version stayed v1, and disk JSON has NO liveTelemetry persisted!
      const snapRes = await fetchRemoteRoom(baseUrl, 'LIVE01');
      expect(snapRes.ok).toBe(true);
      if (snapRes.ok) {
        expect(snapRes.snapshot.version).toBe(1);
        expect(snapRes.snapshot.liveTelemetry?.active).toBe(true);
        expect(snapRes.snapshot.liveTelemetry?.players[0].floor).toBe(1);
      }
      const persistedRaw = fs.readFileSync(path.join(tmpData, 'LIVE01.json'), 'utf8');
      expect(persistedRaw).not.toContain('liveTelemetry');
      expect(persistedRaw).not.toContain('36500');

      // Normal write bucket is STILL untouched -> post-game ingest with floor succeeds & clears liveTelemetry!
      const ingRes = await ingestMatchToRemoteRoom(
        baseUrl,
        'LIVE01',
        {
          source: 'lcu',
          gameId: 'g_floor_1',
          queueName: '海克斯大乱斗',
          gameDurationSec: 1000,
          matchOutcome: 'win',
          players: [
            {
              summonerName: '炫神',
              championName: '杰斯',
              floor: 1,
              damage: 55000,
              damageTaken: 20000,
              gold: 15000,
              kills: 15,
              deaths: 5,
              assists: 18,
              healing: 1500,
              pentakills: 1,
              augments: [],
            },
          ],
          bannedAugmentsDetected: [],
        },
        '1357'
      );
      expect(ingRes.ok).toBe(true);
      if (ingRes.ok) {
        expect(ingRes.ingest.players[0].floor).toBe(1);
      }

      const clearedEv = await sse.waitForEvent('live_telemetry', 6);
      expect((clearedEv.data as { telemetry: unknown }).telemetry).toBeNull();

      // Verify hexaram:// URI builder
      const uri = buildHexAramConnectUri({
        serverUrl: 'https://hd.thewzy.com/',
        roomCode: 'live01',
        pin: '1357',
      });
      expect(uri).toContain('hexaram://connect?');
      expect(uri).toContain('room=LIVE01');
      expect(uri).toContain('pin=1357');
    } finally {
      sse.close();
    }
  });

  it('mirrors the desktop assistant mode / groups live (assistant-setup) and passes assistant groups through post-game ingest', async () => {
    const tmpData = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-setup-'));
    tempDirs.push(tmpData);

    const { instance, baseUrl } = await startTestServer({ dataDir: tmpData });
    activeServers.push(instance);

    const created = await createRemoteRoom(baseUrl, {
      room: createDemoRoom(),
      roomCode: 'SETUP1',
      pin: '2468',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;

    const sse = connectSseClient(
      `${baseUrl}/api/rooms/SETUP1/events?clientId=phone_1&nickname=队友&role=viewer`
    );
    const postSetup = (body: unknown, pin = '2468') =>
      fetch(`${baseUrl}/api/rooms/SETUP1/assistant-setup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': pin },
        body: JSON.stringify(body),
      });
    const setup22 = {
      active: true,
      mode: '2+2',
      modeLabel: '2+2',
      formula: 'A/B 两人组对拼伤害，场外位只打把挂',
      groupsLocked: true,
      rosterSource: 'lcu',
      rev: 7,
      senderName: '房主',
      players: [
        { name: '主播一', gameName: '讨厌红楼梦', tagLine: '33507', puuid: 'secret-puuid', group: 'A', multiplier: 1, factorPct: 115, isHost: true },
        { name: '好友二', group: 'A', multiplier: 1, factorPct: 100 },
        { name: '好友三', group: 'B', multiplier: 1, factorPct: 100 },
        { name: '好友四', group: 'B', multiplier: 1, factorPct: 100 },
        { name: '好友五', group: 'OUT', multiplier: 1, factorPct: 100 },
        { name: '路人甲', factorPct: 100, excluded: true },
      ],
      hooks: [{ playerA: '好友五', playerB: '主播一', ratioA: 100, ratioB: 150, ratioLabel: '1 : 1.5', singleRound: true, active: true }],
    };

    try {
      await sse.waitForEvent('snapshot');

      // Wrong PIN is rejected; bad mode is rejected
      expect((await postSetup(setup22, '0000')).status).toBe(403);
      expect((await postSetup({ ...setup22, mode: '3+3' })).status).toBe(400);

      // Host clicks 2+2 in the EXE -> every viewer receives the same mode and groups
      const ok = await postSetup(setup22);
      expect(ok.status).toBe(200);
      const ev = await sse.waitForEvent('assistant_setup');
      const mirrored = (ev.data as { setup: { mode: string; players: Array<Record<string, unknown>>; hooks: unknown[] } }).setup;
      expect(mirrored.mode).toBe('2+2');
      expect(mirrored.players.map((p) => p.group ?? null)).toEqual(['A', 'A', 'B', 'B', 'OUT', null]);
      expect(mirrored.players[0].factorPct).toBe(115);
      expect(mirrored.players[0]).not.toHaveProperty('puuid');
      expect(mirrored.players[5].excluded).toBe(true);
      expect(mirrored.hooks).toHaveLength(1);
      expect((mirrored.hooks[0] as Record<string, unknown>).singleRound).toBe(true);

      // Same setup again (heartbeat) -> no duplicate broadcast
      const again = await postSetup(setup22);
      expect(((await again.json()) as { changed: boolean }).changed).toBe(false);

      // Snapshot for late joiners includes it, and it is never written to disk
      const snap = await fetchRemoteRoom(baseUrl, 'SETUP1');
      expect(snap.ok).toBe(true);
      if (snap.ok) {
        expect(snap.snapshot.assistantSetup?.mode).toBe('2+2');
        expect(snap.snapshot.version).toBe(1);
      }
      expect(fs.readFileSync(path.join(tmpData, 'SETUP1.json'), 'utf8')).not.toContain('assistantSetup');

      // Switching to demo data on the PC clears it for everyone
      expect((await postSetup({ active: false, mode: '2+2+1', players: [] })).status).toBe(200);
      const cleared = await sse.waitForEvent('assistant_setup', 2);
      expect((cleared.data as { setup: unknown }).setup).toBeNull();

      // Post-game ingest keeps the assistant's groups, nicknames, factors and verdict
      const ing = await ingestMatchToRemoteRoom(
        baseUrl,
        'SETUP1',
        {
          source: 'lcu',
          gameId: 'g_setup_1',
          queueName: '海克斯大乱斗',
          gameDurationSec: 1100,
          matchOutcome: 'win',
          assistantMode: '2+2',
          assistantModeLabel: '2+2',
          winnerLabels: ['A 组'],
          players: [
            { summonerName: '讨厌红楼梦#33507', displayName: '主播一', group: 'A', factorPct: 115, championName: '杰斯', damage: 50000, damageTaken: 1, gold: 1, kills: 1, deaths: 1, assists: 1, healing: 0, pentakills: 0 },
            { summonerName: '好友五', group: 'OUT', championName: '拉克丝', damage: 30000, damageTaken: 1, gold: 1, kills: 1, deaths: 1, assists: 1, healing: 0, pentakills: 0 },
            { summonerName: '路人甲', excluded: true, championName: '提莫', damage: 10000, damageTaken: 1, gold: 1, kills: 1, deaths: 1, assists: 1, healing: 0, pentakills: 0 },
          ],
          bannedAugmentsDetected: [],
        },
        '2468'
      );
      expect(ing.ok).toBe(true);
      if (ing.ok) {
        expect(ing.ingest.assistantMode).toBe('2+2');
        expect(ing.ingest.winnerLabels).toEqual(['A 组']);
        expect(ing.ingest.players[0].displayName).toBe('主播一');
        expect(ing.ingest.players[0].group).toBe('A');
        expect(ing.ingest.players[0].factorPct).toBe(115);
        expect(ing.ingest.players[1].group).toBe('OUT');
        expect(ing.ingest.players[2].excluded).toBe(true);
      }
    } finally {
      sse.close();
    }
  });

  it('serves .mp4 downloads with video/mp4 MIME, HTTP Range streaming, and optional ?inline=1 disposition', async () => {
    const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-mp4-'));
    tempDirs.push(tmpRoot);
    const downloadsDir = path.join(tmpRoot, 'downloads');
    fs.mkdirSync(downloadsDir, { recursive: true });
    const fakeMp4 = Buffer.from('00000018ftypmp4200000000mp42isom');
    fs.writeFileSync(path.join(downloadsDir, 'promo.mp4'), fakeMp4);

    const { instance, baseUrl } = await startTestServer({
      deployMode: 'cloud',
      downloadsDir,
    });
    activeServers.push(instance);

    // Default remains attachment
    const attachRes = await fetch(`${baseUrl}/downloads/promo.mp4`);
    expect(attachRes.status).toBe(200);
    expect(attachRes.headers.get('content-type')).toBe('video/mp4');
    expect(attachRes.headers.get('content-disposition')).toContain('attachment');

    // ?inline=1 switches to inline streaming with Range support
    const inlineRangeRes = await fetch(`${baseUrl}/downloads/promo.mp4?inline=1`, {
      headers: { Range: 'bytes=0-11' },
    });
    expect(inlineRangeRes.status).toBe(206);
    expect(inlineRangeRes.headers.get('content-type')).toBe('video/mp4');
    expect(inlineRangeRes.headers.get('content-disposition')).toBe('inline; filename="promo.mp4"');
    expect(inlineRangeRes.headers.get('content-range')).toBe(`bytes 0-11/${fakeMp4.length}`);
    expect(Buffer.from(await inlineRangeRes.arrayBuffer()).toString()).toBe(
      fakeMp4.subarray(0, 12).toString()
    );
  });

  it('supports forceRepush updating an existing gameId ingest and counts only binary downloads in /api/health metrics', async () => {
    const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-repush-'));
    tempDirs.push(tmpRoot);
    const downloadsDir = path.join(tmpRoot, 'downloads');
    fs.mkdirSync(downloadsDir, { recursive: true });
    fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe'), Buffer.from('MZfake-binary-content'));
    fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe.sha256'), 'deadbeef  HexAramAssistant.exe\n');

    const { instance, baseUrl } = await startTestServer({
      deployMode: 'cloud',
      downloadsDir,
    });
    activeServers.push(instance);

    // Fetching .sha256 must NOT inflate downloadsServed; fetching .exe MUST increment it by 1
    expect((await fetch(`${baseUrl}/downloads/HexAramAssistant.exe.sha256`)).status).toBe(200);
    let health = (await (await fetch(`${baseUrl}/api/health`)).json()) as {
      metrics: { downloadsServed: number };
    };
    expect(health.metrics.downloadsServed).toBe(0);

    expect((await fetch(`${baseUrl}/downloads/HexAramAssistant.exe`)).status).toBe(200);
    health = (await (await fetch(`${baseUrl}/api/health`)).json()) as {
      metrics: { downloadsServed: number };
    };
    expect(health.metrics.downloadsServed).toBe(1);

    // Create room and connect SSE
    const created = await createRemoteRoom(baseUrl, {
      room: createDemoRoom(),
      roomCode: 'REPU99',
      pin: '1357',
    });
    expect(created.ok).toBe(true);
    const sse = connectSseClient(`${baseUrl}/api/rooms/REPU99/events?clientId=c_repu`);
    try {
      await sse.waitForEvent('snapshot');
      const baseIngest = {
        source: 'lcu',
        gameId: 'G_REPU_99',
        queueName: '海克斯大乱斗',
        gameDurationSec: 900,
        matchOutcome: 'win',
        assistantMode: '2+2+1',
        assistantModeLabel: '2+2+1',
        winnerLabels: ['A 组'],
        players: [
          { summonerName: '炫神', group: 'A', damage: 45000, damageTaken: 1, gold: 1, kills: 1, deaths: 1, assists: 1, healing: 0, pentakills: 0 },
          { summonerName: '龙神', group: 'B', damage: 30000, damageTaken: 1, gold: 1, kills: 1, deaths: 1, assists: 1, healing: 0, pentakills: 0 },
        ],
        bannedAugmentsDetected: [],
      };
      const r1 = await fetch(`${baseUrl}/api/rooms/REPU99/ingest`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1357' },
        body: JSON.stringify(baseIngest),
      });
      expect(r1.status).toBe(201);
      const firstBody = (await r1.json()) as { ingest: { id: string; assistantMode: string }; duplicate: boolean };
      expect(firstBody.duplicate).toBe(false);
      await sse.waitForEvent('match_ingested', 1);

      // Consume it
      const cRes = await consumeRemoteIngest(baseUrl, 'REPU99', firstBody.ingest.id, '1357');
      expect(cRes.ok).toBe(true);

      // Duplicate auto-push (no forceRepush) stays deduplicated
      const dupRes = await fetch(`${baseUrl}/api/rooms/REPU99/ingest`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1357' },
        body: JSON.stringify(baseIngest),
      });
      expect(dupRes.status).toBe(200);
      expect(((await dupRes.json()) as { duplicate: boolean }).duplicate).toBe(true);

      // Explicit forceRepush with recomputed solo mode updates existing ingest, resets consumed=false, and broadcasts SSE!
      const repushRes = await fetch(`${baseUrl}/api/rooms/REPU99/ingest`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1357' },
        body: JSON.stringify({
          ...baseIngest,
          assistantMode: 'solo',
          assistantModeLabel: '个人赛',
          winnerLabels: ['炫神'],
          forceRepush: true,
        }),
      });
      expect(repushRes.status).toBe(200);
      const repushBody = (await repushRes.json()) as {
        duplicate: boolean;
        updated: boolean;
        ingest: { id: string; assistantMode: string; consumed: boolean; winnerLabels: string[] };
      };
      expect(repushBody.duplicate).toBe(false);
      expect(repushBody.updated).toBe(true);
      expect(repushBody.ingest.assistantMode).toBe('solo');
      expect(repushBody.ingest.consumed).toBe(false);
      expect(repushBody.ingest.winnerLabels).toEqual(['炫神']);

      const ev2 = await sse.waitForEvent('match_ingested', 2);
      expect((ev2.data as { ingest: { assistantMode: string } }).ingest.assistantMode).toBe('solo');
    } finally {
      sse.close();
    }
  });

  it('serves /api/release with authoritative on-disk SHA-256, tracks web buildId changes, hides release.json from /api/downloads, and detects legacy vs up-to-date desktop assistants via SSE', async () => {
    const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-release-'));
    tempDirs.push(tmpRoot);
    const downloadsDir = path.join(tmpRoot, 'downloads');
    const staticDir = path.join(tmpRoot, 'dist');
    const dataDir = path.join(tmpRoot, 'data');
    fs.mkdirSync(downloadsDir, { recursive: true });
    fs.mkdirSync(staticDir, { recursive: true });

    const exeBytes = Buffer.from('MZfake-v220-binary-content-1234567890');
    const exeSha = crypto.createHash('sha256').update(exeBytes).digest('hex');
    fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe'), exeBytes);
    fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe.sha256'), `${exeSha}  HexAramAssistant.exe\n`);
    fs.writeFileSync(
      path.join(downloadsDir, 'release.json'),
      JSON.stringify({
        version: '2.2.0',
        filename: 'HexAramAssistant.exe',
        size: exeBytes.length,
        sha256: exeSha,
        highlights: '内置自动更新',
        notes: ['一键自动更新'],
        mirrors: ['https://ghfast.top/https://github.com/ekko030120/hex-aram-ledger/releases/download/v2.2.0/HexAramAssistant.exe'],
      })
    );
    fs.writeFileSync(path.join(staticDir, 'index.html'), '<html><script src="/assets/index-AAA111.js"></script></html>');

    const { instance, baseUrl } = await startTestServer({
      deployMode: 'cloud',
      publicOrigin: 'https://hd.thewzy.com',
      downloadsDir,
      staticDir,
      dataDir,
    });
    activeServers.push(instance);

    // 1. /api/downloads hides release.json and enriches .exe with version metadata
    const artifacts = await fetchDownloadsManifest(baseUrl);
    expect(artifacts).toHaveLength(1);
    expect(artifacts[0].filename).toBe('HexAramAssistant.exe');
    expect(artifacts[0].version).toBe('2.2.0');
    expect(artifacts[0].sha256).toBe(exeSha);

    // 2. /api/release returns authoritative SHA-256, mirrors (since SHA matches), and web.buildId
    const rel1 = await fetchReleaseManifest(baseUrl);
    expect(rel1).not.toBeNull();
    expect(rel1!.desktop.available).toBe(true);
    expect(rel1!.desktop.version).toBe('2.2.0');
    expect(rel1!.desktop.sha256).toBe(exeSha);
    expect(rel1!.desktop.mirrors).toHaveLength(1);
    expect(rel1!.desktop.downloadUrl).toBe(`https://hd.thewzy.com/downloads/HexAramAssistant.exe?v=${exeSha.slice(0, 12)}`);
    expect(rel1!.web.buildId).toBeTruthy();

    // 3. Updating dist/index.html immediately changes web.buildId!
    fs.writeFileSync(path.join(staticDir, 'index.html'), '<html><script src="/assets/index-BBB222.js"></script></html>');
    const rel2 = await fetchReleaseManifest(baseUrl);
    expect(rel2!.web.buildId).not.toBe(rel1!.web.buildId);

    // 4. If release.json has a stale SHA-256 vs on-disk exe, server serves REAL on-disk SHA-256 and drops mismatched mirrors!
    fs.writeFileSync(
      path.join(downloadsDir, 'release.json'),
      JSON.stringify({
        version: '2.2.0',
        sha256: '0'.repeat(64),
        mirrors: ['https://ghfast.top/https://github.com/ekko030120/hex-aram-ledger/releases/download/v2.2.0/HexAramAssistant.exe'],
      })
    );
    const relStale = await fetchReleaseManifest(baseUrl);
    expect(relStale!.desktop.sha256).toBe(exeSha);
    expect(relStale!.desktop.mirrors).toEqual([]);

    // 5. Detect legacy v2.0.0/v2.1.0 desktop assistant (User-Agent: HexAramAssistant/1.0, no X-Assistant-Version)
    //    vs upgraded v2.2.0 desktop assistant in a live room via SSE!
    const created = await createRemoteRoom(baseUrl, {
      room: createDemoRoom(),
      roomCode: 'UPD123',
    });
    expect(created.ok).toBe(true);
    const sse = connectSseClient(`${baseUrl}/api/rooms/UPD123/events?clientId=phone_upd`);
    try {
      await sse.waitForEvent('snapshot');

      // Legacy v2.0.0/v2.1.0 sends live-telemetry with old hardcoded UA
      const legacyRes = await fetch(`${baseUrl}/api/rooms/UPD123/live-telemetry`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'User-Agent': 'HexAramAssistant/1.0 (OfficialReadOnly)',
        },
        body: JSON.stringify({
          active: true,
          senderName: '旧版房主',
          players: [{ summonerName: '炫神', kills: 1, deaths: 0, assists: 2, itemGold: 5000 }],
        }),
      });
      expect(legacyRes.status).toBe(200);

      const evLegacy = await sse.waitForEvent('assistant_client', 1);
      const legacyClient = (evLegacy.data as { client: { version: string; isLegacy: boolean; outdated: boolean; latestVersion: string } }).client;
      expect(legacyClient.version).toBe('legacy');
      expect(legacyClient.isLegacy).toBe(true);
      expect(legacyClient.outdated).toBe(true);
      expect(legacyClient.latestVersion).toBe('2.2.0');

      // Upgraded v2.2.0 connects with X-Assistant-Version header -> outdated flips to false immediately!
      const newRes = await fetch(`${baseUrl}/api/rooms/UPD123/assistant-setup`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'User-Agent': 'HexAramAssistant/2.2.0 (OfficialReadOnly)',
          'X-Assistant-Version': '2.2.0',
        },
        body: JSON.stringify({
          active: true,
          mode: '2+2+1',
          senderName: '新版房主',
          players: [{ name: '炫神', group: 'A', multiplier: 1, factorPct: 100 }],
        }),
      });
      expect(newRes.status).toBe(200);

      const evNew = await sse.waitForEvent('assistant_client', 2);
      const newClient = (evNew.data as { client: { version: string; isLegacy: boolean; outdated: boolean } }).client;
      expect(newClient.version).toBe('2.2.0');
      expect(newClient.isLegacy).toBe(false);
      expect(newClient.outdated).toBe(false);

      // Snapshot exposes assistantClient, and disk room JSON never persists ephemeral assistantClient!
      const snap = await fetchRemoteRoom(baseUrl, 'UPD123');
      expect(snap.ok).toBe(true);
      if (snap.ok) {
        expect(snap.snapshot.assistantClient?.version).toBe('2.2.0');
        expect(snap.snapshot.assistantClient?.outdated).toBe(false);
      }
      expect(fs.readFileSync(path.join(dataDir, 'UPD123.json'), 'utf8')).not.toContain('assistantClient');

      // 6. In-place release.json bump to v2.3.0 WITHOUT restarting server: next v2.2.0 heartbeat
      //    MUST broadcast assistant_client with outdated=true & latestVersion=2.3.0!
      const exeBytes230 = Buffer.from('MZfake-v230-binary-content-9876543210-longer');
      const exeSha230 = crypto.createHash('sha256').update(exeBytes230).digest('hex');
      fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe'), exeBytes230);
      fs.writeFileSync(
        path.join(downloadsDir, 'release.json'),
        JSON.stringify({
          version: '2.3.0',
          filename: 'HexAramAssistant.exe',
          size: exeBytes230.length,
          sha256: exeSha230,
          highlights: 'v2.3.0 新版',
          notes: ['测试新版广播'],
        })
      );
      const hbRes = await fetch(`${baseUrl}/api/rooms/UPD123/assistant-setup`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'User-Agent': 'HexAramAssistant/2.2.0 (OfficialReadOnly)',
          'X-Assistant-Version': '2.2.0',
        },
        body: JSON.stringify({
          active: true,
          mode: '2+2+1',
          senderName: '新版房主',
          players: [{ name: '炫神', group: 'A', multiplier: 1, factorPct: 100 }],
        }),
      });
      expect(hbRes.status).toBe(200);
      const evNowOutdated = await sse.waitForEvent('assistant_client', 3);
      const nowOutdatedClient = (evNowOutdated.data as { client: { version: string; outdated: boolean; latestVersion: string } }).client;
      expect(nowOutdatedClient.version).toBe('2.2.0');
      expect(nowOutdatedClient.outdated).toBe(true);
      expect(nowOutdatedClient.latestVersion).toBe('2.3.0');
    } finally {
      sse.close();
    }

    // 7. Early v2.0.0 legacy assistant (which had NO /assistant-setup endpoint) is detected
    //    IMMEDIATELY when binding a no-PIN room via GET /api/rooms/:code, AND for PIN rooms only
    //    after passing POST /api/rooms/:code/verify-pin (unauthenticated GET cannot spoof PIN rooms)!
    const noPinRoom = await createRemoteRoom(baseUrl, {
      room: createDemoRoom(),
      roomCode: 'LEG200',
    });
    expect(noPinRoom.ok).toBe(true);
    const sseNoPin = connectSseClient(`${baseUrl}/api/rooms/LEG200/events?clientId=web_nopin`);
    try {
      await sseNoPin.waitForEvent('snapshot');
      const v200Get = await fetch(`${baseUrl}/api/rooms/LEG200`, {
        headers: { 'User-Agent': 'HexAramAssistant/1.0 (OfficialReadOnly)' },
      });
      expect(v200Get.status).toBe(200);
      const evLobbyLegacy = await sseNoPin.waitForEvent('assistant_client', 1);
      const lc = (evLobbyLegacy.data as { client: { isLegacy: boolean; outdated: boolean; latestVersion: string } }).client;
      expect(lc.isLegacy).toBe(true);
      expect(lc.outdated).toBe(true);
      expect(lc.latestVersion).toBe('2.3.0');
    } finally {
      sseNoPin.close();
    }

    const pinRoom = await createRemoteRoom(baseUrl, {
      room: createDemoRoom(),
      roomCode: 'PIN200',
      pin: '8888',
    });
    expect(pinRoom.ok).toBe(true);
    // Unauthenticated GET on PIN room must NOT set assistantClient
    await fetch(`${baseUrl}/api/rooms/PIN200`, {
      headers: { 'User-Agent': 'HexAramAssistant/1.0 (OfficialReadOnly)' },
    });
    const beforePinSnap = await fetchRemoteRoom(baseUrl, 'PIN200');
    expect(beforePinSnap.ok && beforePinSnap.snapshot.assistantClient).toBeNull();
    // Valid verify-pin from legacy v2.0.0 DOES record legacy assistant immediately
    const verifyRes = await fetch(`${baseUrl}/api/rooms/PIN200/verify-pin`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'User-Agent': 'HexAramAssistant/1.0 (OfficialReadOnly)',
        'X-Room-Pin': '8888',
      },
      body: JSON.stringify({}),
    });
    expect(verifyRes.status).toBe(200);
    const afterPinSnap = await fetchRemoteRoom(baseUrl, 'PIN200');
    expect(afterPinSnap.ok && afterPinSnap.snapshot.assistantClient?.isLegacy).toBe(true);
    expect(afterPinSnap.ok && afterPinSnap.snapshot.assistantClient?.outdated).toBe(true);
  });

  it('serves optional /api/release notice cleanly and suppresses absent, malformed, or expired notices', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-notice-test-'));
    const downloadsDir = path.join(tmpDir, 'downloads');
    fs.mkdirSync(downloadsDir, { recursive: true });
    fs.writeFileSync(path.join(downloadsDir, 'HexAramAssistant.exe'), Buffer.from('MZ-fake-v250'));

    const writeManifest = (obj: Record<string, unknown>) => {
      fs.writeFileSync(path.join(downloadsDir, 'release.json'), JSON.stringify(obj), 'utf8');
    };

    const inst = createSyncServer({
      dataDir: path.join(tmpDir, 'data'),
      downloadsDir,
      deployMode: 'cloud',
      publicOrigin: 'https://hd.thewzy.com',
      rateLimits: { disabled: true },
    });
    const baseUrl = await new Promise<string>((resolve) => {
      inst.server.listen(0, '127.0.0.1', () => {
        const addr = inst.server.address() as { port: number };
        resolve(`http://127.0.0.1:${addr.port}`);
      });
    });

    try {
      // 1. Default release.json without notice -> notice omitted (0-pixel default)
      writeManifest({ version: '2.5.0', filename: 'HexAramAssistant.exe', notes: ['v2.5.0'] });
      const r1 = await (await fetch(`${baseUrl}/api/release`)).json() as Record<string, unknown>;
      expect(r1.ok).toBe(true);
      expect('notice' in r1).toBe(false);

      // 2. Active info notice -> returned cleanly
      writeManifest({
        version: '2.5.0',
        filename: 'HexAramAssistant.exe',
        notice: {
          id: 'n-info-1',
          level: 'info',
          title: '新功能提示',
          body: '仅在管理抽屉与版本弹窗内显示',
          expiresAt: new Date(Date.now() + 3600_000).toISOString(),
        },
      });
      const r2 = await (await fetch(`${baseUrl}/api/release`)).json() as { notice?: Record<string, unknown> };
      expect(r2.notice?.id).toBe('n-info-1');
      expect(r2.notice?.level).toBe('info');

      // 3. Active important notice -> returned cleanly
      writeManifest({
        version: '2.5.0',
        filename: 'HexAramAssistant.exe',
        notice: {
          id: 'n-imp-1',
          level: 'important',
          title: '服务维护通知',
          body: '今晚凌晨维护 3 分钟',
          expiresAt: new Date(Date.now() + 3600_000).toISOString(),
        },
      });
      const r3 = await (await fetch(`${baseUrl}/api/release`)).json() as { notice?: Record<string, unknown> };
      expect(r3.notice?.id).toBe('n-imp-1');
      expect(r3.notice?.level).toBe('important');

      // 4. Expired notice -> suppressed completely
      writeManifest({
        version: '2.5.0',
        filename: 'HexAramAssistant.exe',
        notice: {
          id: 'n-exp-1',
          level: 'important',
          title: '过期公告',
          body: '不应该返回',
          expiresAt: new Date(Date.now() - 60_000).toISOString(),
        },
      });
      const r4 = await (await fetch(`${baseUrl}/api/release`)).json() as Record<string, unknown>;
      expect('notice' in r4).toBe(false);

      // 5. Malformed notice (missing id) -> suppressed completely
      writeManifest({
        version: '2.5.0',
        filename: 'HexAramAssistant.exe',
        notice: { id: '   ', level: 'important', title: '无 ID', body: '忽略' },
      });
      const r5 = await (await fetch(`${baseUrl}/api/release`)).json() as Record<string, unknown>;
      expect('notice' in r5).toBe(false);
    } finally {
      await inst.closeAll();
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  });

  it('preserves floorOrdered and per-player ChampSelect floors on /assistant-setup', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-floor-'));
    const inst = createSyncServer({
      dataDir: path.join(tmpDir, 'data'),
      deployMode: 'cloud',
      publicOrigin: 'https://hd.thewzy.com',
      rateLimits: { disabled: true },
    });
    const baseUrl = await new Promise<string>((resolve) => {
      inst.server.listen(0, '127.0.0.1', () => {
        const addr = inst.server.address() as { port: number };
        resolve(`http://127.0.0.1:${addr.port}`);
      });
    });
    try {
      const createRes = await fetch(`${baseUrl}/api/rooms`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ room: createDemoRoom() }),
      });
      const created = (await createRes.json()) as { roomCode: string };
      const postRes = await fetch(`${baseUrl}/api/rooms/${created.roomCode}/assistant-setup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          active: true,
          mode: '2+2+1',
          modeLabel: '212',
          groupsLocked: false,
          floorOrdered: true,
          rosterSource: 'lcu',
          players: [
            { name: '炫神', group: 'A', floor: 1, multiplier: 1, factorPct: 100, isHost: true },
            { name: 'Deft', group: 'A', floor: 2, multiplier: 1, factorPct: 100 },
            { name: '任朝暮OwO', group: 'B', floor: 3, multiplier: 2, factorPct: 100 },
            { name: '41200002', group: 'C', floor: 4, multiplier: 1, factorPct: 100 },
            { name: '听细雨点点', group: 'C', floor: 5, multiplier: 1, factorPct: 100 },
          ],
          hooks: [],
        }),
      });
      expect(postRes.status).toBe(200);
      const body = (await postRes.json()) as {
        ok: boolean;
        setup: { floorOrdered: boolean; players: Array<{ name: string; floor?: number }> };
      };
      expect(body.ok).toBe(true);
      expect(body.setup.floorOrdered).toBe(true);
      expect(body.setup.players.map((p) => p.floor)).toEqual([1, 2, 3, 4, 5]);
    } finally {
      await inst.closeAll();
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  });

  it('records assistantClient on POST /api/rooms from desktop assistant, clears all presence on disconnect, and preserves custom loopback serverPort', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-sync-presence-'));
    const inst = createSyncServer({ dataDir: tmpDir, rateLimits: { disabled: true } });
    await new Promise<void>((resolve) => inst.server.listen(0, '127.0.0.1', resolve));
    const addr = inst.server.address() as { port: number };
    const baseUrl = `http://127.0.0.1:${addr.port}`;
    try {
      // 1. Browser POST /api/rooms does NOT populate assistantClient
      const webCreate = await fetch(`${baseUrl}/api/rooms`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'User-Agent': 'Mozilla/5.0' },
        body: JSON.stringify({ room: createDemoRoom() }),
      });
      const webSnap = (await webCreate.json()) as { roomCode: string; assistantClient: unknown };
      expect(webCreate.status).toBe(201);
      expect(webSnap.assistantClient).toBeNull();

      // 2. Desktop assistant POST /api/rooms records assistantClient immediately
      const exeCreate = await fetch(`${baseUrl}/api/rooms`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'User-Agent': 'HexAramAssistant/2.5.5 (OfficialReadOnly)',
          'X-Assistant-Version': '2.5.5',
        },
        body: JSON.stringify({ room: createDemoRoom(), pin: '2468', hostNickname: '桌长' }),
      });
      const exeSnap = (await exeCreate.json()) as {
        roomCode: string;
        assistantClient: { version: string; senderName: string } | null;
      };
      expect(exeCreate.status).toBe(201);
      expect(exeSnap.assistantClient?.version).toBe('2.5.5');
      expect(exeSnap.assistantClient?.senderName).toBe('桌长');

      // 3. Disconnect requires valid PIN when room has PIN, and clears client/setup/telemetry
      const badDisc = await fetch(`${baseUrl}/api/rooms/${exeSnap.roomCode}/assistant-setup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '0000' },
        body: JSON.stringify({ active: false, disconnect: true, mode: 'solo', players: [] }),
      });
      expect(badDisc.status).toBe(403);

      await fetch(`${baseUrl}/api/rooms/${exeSnap.roomCode}/assistant-setup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '2468', 'X-Assistant-Version': '2.5.5' },
        body: JSON.stringify({
          active: true,
          mode: 'solo',
          modeLabel: '各自为战',
          players: [{ name: '甲', multiplier: 1, factorPct: 100 }],
          hooks: [],
        }),
      });
      await fetch(`${baseUrl}/api/rooms/${exeSnap.roomCode}/live-telemetry`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '2468', 'X-Assistant-Version': '2.5.5' },
        body: JSON.stringify({ active: true, phase: 'InProgress', players: [{ summonerName: '甲' }] }),
      });

      const okDisc = await fetch(`${baseUrl}/api/rooms/${exeSnap.roomCode}/assistant-setup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '2468' },
        body: JSON.stringify({ active: false, disconnect: true, mode: 'solo', players: [] }),
      });
      expect(okDisc.status).toBe(200);

      const afterRes = await fetch(`${baseUrl}/api/rooms/${exeSnap.roomCode}`);
      const afterSnap = (await afterRes.json()) as {
        assistantClient: unknown;
        assistantSetup: unknown;
        liveTelemetry: unknown;
      };
      expect(afterSnap.assistantClient).toBeNull();
      expect(afterSnap.assistantSetup).toBeNull();
      expect(afterSnap.liveTelemetry).toBeNull();

      // 4. resolveLcuServerUrl preserves non-8787 loopback ports and falls back from Vite dev ports
      expect(
        resolveLcuServerUrl({
          windowOrigin: 'http://127.0.0.1:18787',
          windowPort: '18787',
          serverPort: 18787,
        })
      ).toBe('http://127.0.0.1:18787');
      expect(
        resolveLcuServerUrl({
          windowOrigin: 'http://localhost:5173',
          windowPort: '5173',
        })
      ).toBe('http://127.0.0.1:8787');
      expect(
        resolveLcuServerUrl({
          windowOrigin: 'http://localhost:5173',
          windowPort: '5173',
          serverPort: 18787,
        })
      ).toBe('http://127.0.0.1:18787');
    } finally {
      await inst.closeAll();
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  });

  it('v2.5.8 NEW-1: re-broadcasts assistant_setup and assistant_client keepalives after interval so web never expires mid-game', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-aram-keepalive-'));
    tempDirs.push(tmpDir);
    const { instance, baseUrl } = await startTestServer({
      dataDir: tmpDir,
      assistantSetupKeepaliveMs: 80,
      assistantClientKeepaliveMs: 80,
    } as Parameters<typeof startTestServer>[0]);
    activeServers.push(instance);

    const created = await createRemoteRoom(baseUrl, {
      room: createDemoRoom(),
      roomCode: 'KEEP01',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;

    const sse = connectSseClient(
      `${baseUrl}/api/rooms/KEEP01/events?clientId=web1&nickname=房主&role=editor`
    );
    const payload = {
      active: true,
      mode: '2+2+1',
      modeLabel: '212',
      groupsLocked: true,
      rosterSource: 'lcu',
      rev: 1,
      senderName: '房主',
      players: [
        { name: '甲', group: 'A', multiplier: 1, factorPct: 100, isHost: true },
        { name: '乙', group: 'A', multiplier: 1, factorPct: 100 },
        { name: '丙', group: 'B', multiplier: 2, factorPct: 100 },
        { name: '丁', group: 'C', multiplier: 1, factorPct: 100 },
        { name: '戊', group: 'C', multiplier: 1, factorPct: 100 },
      ],
      hooks: [],
    };
    const postSetup = () =>
      fetch(`${baseUrl}/api/rooms/KEEP01/assistant-setup`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-Assistant-Version': '2.5.8',
        },
        body: JSON.stringify(payload),
      });

    try {
      await sse.waitForEvent('snapshot');

      // 1. Initial push -> SSE #1
      expect((await postSetup()).status).toBe(200);
      const ev1 = await sse.waitForEvent('assistant_setup', 1);
      const cli1 = await sse.waitForEvent('assistant_client', 1);
      const ts1 = (ev1.data as { setup: { updatedAt: string } }).setup.updatedAt;
      const seen1 = (cli1.data as { client: { seenAt: string } }).client.seenAt;

      // 2. Immediate duplicate push (< keepaliveMs) -> changed=false, suppressed
      const dupRes = await postSetup();
      expect(((await dupRes.json()) as { changed: boolean }).changed).toBe(false);

      // 3. Heartbeat after keepaliveMs -> MUST re-broadcast assistant_setup & assistant_client with fresh timestamps!
      await new Promise((r) => setTimeout(r, 110));
      const hbRes = await postSetup();
      expect(((await hbRes.json()) as { changed: boolean }).changed).toBe(false);
      const ev2 = await sse.waitForEvent('assistant_setup', 2);
      const cli2 = await sse.waitForEvent('assistant_client', 2);
      const ts2 = (ev2.data as { setup: { updatedAt: string } }).setup.updatedAt;
      const seen2 = (cli2.data as { client: { seenAt: string } }).client.seenAt;
      expect(Date.parse(ts2)).toBeGreaterThan(Date.parse(ts1));
      expect(Date.parse(seen2)).toBeGreaterThan(Date.parse(seen1));
    } finally {
      sse.close();
    }
  });

  it('v2.5.9 Bug #3: in-flight PUT arriving across concurrent DELETE returns 404 and never resurrects deleted room on disk', async () => {
    const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-sync-race-'));
    tempDirs.push(dataDir);
    const { instance, baseUrl } = await startTestServer({ dataDir });
    activeServers.push(instance);

    const demo = createDemoRoom();
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'RACE99',
      pin: '1234',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;

    const diskFile = path.join(dataDir, 'RACE99.json');
    expect(fs.existsSync(diskFile)).toBe(true);

    // Start a chunked PUT whose headers arrive BEFORE DELETE (so rooms.get('RACE99') finds record),
    // then DELETE the room while PUT is still awaiting readJsonBody(), then finish sending PUT body.
    const url = new URL(`${baseUrl}/api/rooms/RACE99`);
    const payloadStr = JSON.stringify({
      room: { ...demo, name: 'Resurrected Ghost' },
      baseVersion: 1,
      pin: '1234',
    });
    const half = Math.floor(payloadStr.length / 2);

    const putStatusPromise = new Promise<number>((resolve, reject) => {
      const req = http.request(
        {
          hostname: url.hostname,
          port: Number(url.port),
          path: url.pathname,
          method: 'PUT',
          headers: {
            'Content-Type': 'application/json',
            'Transfer-Encoding': 'chunked',
          },
        },
        (res) => {
          res.resume();
          res.on('end', () => resolve(res.statusCode || 0));
        }
      );
      req.on('error', reject);
      req.write(payloadStr.slice(0, half));
      // Give the server time to pass rooms.get('RACE99') and block on readJsonBody
      setTimeout(async () => {
        try {
          const del = await deleteRemoteRoom(baseUrl, 'RACE99', '1234', created.hostToken);
          expect(del.ok).toBe(true);
          expect(fs.existsSync(diskFile)).toBe(false);
          // Now finish sending the PUT body
          req.end(payloadStr.slice(half));
        } catch (err) {
          req.destroy(err as Error);
          reject(err);
        }
      }, 60);
    });

    const putStatus = await putStatusPromise;
    expect(putStatus).toBe(404);
    expect(fs.existsSync(diskFile)).toBe(false);

    const fetched = await fetchRemoteRoom(baseUrl, 'RACE99');
    expect(fetched.ok).toBe(false);
  });

  it('v2.5.9 Bug #6: consumeRemoteIngest returns HTTP status (403/404/423) so UI can roll back rejected dismissals', async () => {
    const { instance, baseUrl } = await startTestServer();
    activeServers.push(instance);

    const demo = createDemoRoom();
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'ING403',
      pin: '7788',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;

    const ingested = await ingestMatchToRemoteRoom(baseUrl, 'ING403', {
      pin: '7788',
      gameId: 'g-consume-status-1',
      matchOutcome: 'win',
      players: [
        { summonerName: '炫神', damage: 40000, damageTaken: 20000, gold: 14000, kills: 10, deaths: 4, assists: 12, healing: 0, pentakills: 0 },
        { summonerName: '龙神', damage: 32000, damageTaken: 22000, gold: 13000, kills: 7, deaths: 6, assists: 15, healing: 0, pentakills: 0 },
      ],
    });
    expect(ingested.ok).toBe(true);
    if (!ingested.ok) return;
    const ingId = ingested.ingest.id;

    // Wrong PIN -> ok=false, status=403
    const badPin = await consumeRemoteIngest(baseUrl, 'ING403', ingId, '0000');
    expect(badPin.ok).toBe(false);
    expect(badPin.status).toBe(403);

    // Settled table -> ok=false, status=423
    const seal = await updateRemoteTableMeta(baseUrl, 'ING403', {
      status: 'settled',
      pin: '7788',
    });
    expect(seal.ok).toBe(true);
    const locked = await consumeRemoteIngest(baseUrl, 'ING403', ingId, '7788');
    expect(locked.ok).toBe(false);
    expect(locked.status).toBe(423);

    // Reopen & consume with right PIN -> ok=true, status=200
    await updateRemoteTableMeta(baseUrl, 'ING403', { status: 'open', pin: '7788' });
    const ok = await consumeRemoteIngest(baseUrl, 'ING403', ingId, '7788');
    expect(ok.ok).toBe(true);
    expect(ok.status).toBe(200);

    // Missing ingest -> ok=false, status=404
    const missing = await consumeRemoteIngest(baseUrl, 'ING403', 'nonexistent_id', '7788');
    expect(missing.ok).toBe(false);
    expect(missing.status).toBe(404);
  });

  it('v2.5.9 Review Fix: persistRoom disk failures roll back in-memory state across ALL write endpoints and return 500', async () => {
    const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-sync-diskerr-'));
    tempDirs.push(dataDir);
    const { instance, baseUrl } = await startTestServer({ dataDir });
    activeServers.push(instance);

    const demo = createDemoRoom();
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'DISK99',
      pin: '4321',
    });
    expect(created.ok).toBe(true);
    if (!created.ok) return;

    // Seed one ingest while disk is healthy so we can test consume rollback too
    const seededIngest = await ingestMatchToRemoteRoom(baseUrl, 'DISK99', {
      pin: '4321',
      gameId: 'g-disk-rollback-1',
      matchOutcome: 'win',
      players: [
        { summonerName: '炫神', damage: 38000, damageTaken: 18000, gold: 14000, kills: 9, deaths: 4, assists: 11, healing: 0, pentakills: 0 },
        { summonerName: '龙神', damage: 31000, damageTaken: 19000, gold: 13000, kills: 6, deaths: 5, assists: 14, healing: 0, pentakills: 0 },
      ],
    });
    expect(seededIngest.ok).toBe(true);
    if (!seededIngest.ok) return;
    const origIngestId = seededIngest.ingest.id;

    // Fault-inject: remove dataDir and place a regular file at that path so any fs.writeFileSync inside dataDir throws ENOTDIR/ENOENT!
    fs.rmSync(dataDir, { recursive: true, force: true });
    fs.writeFileSync(dataDir, 'fault-injected-blocker', 'utf8');

    try {
      // 1. POST /api/rooms fails with 500 and MUST NOT leave ghost room in memory
      const createRes = await fetch(`${baseUrl}/api/rooms`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ room: demo, roomCode: 'GHOST1' }),
      });
      expect(createRes.status).toBe(500);
      expect(instance.rooms.has('GHOST1')).toBe(false);

      // 2. PUT /api/rooms/:code fails with 500 and rolls back room & version
      const putRes = await fetch(`${baseUrl}/api/rooms/DISK99`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '4321' },
        body: JSON.stringify({
          room: { ...demo, name: 'Should Rollback' },
          baseVersion: 1,
        }),
      });
      expect(putRes.status).toBe(500);
      expect(instance.rooms.get('DISK99')?.version).toBe(1);
      expect(instance.rooms.get('DISK99')?.room.name).toBe(demo.name);

      // 3. POST /join-seat fails with 500 and rolls back players & version
      const origPlayerCount = instance.rooms.get('DISK99')!.room.players.length;
      const seatRes = await fetch(`${baseUrl}/api/rooms/DISK99/join-seat`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '4321' },
        body: JSON.stringify({ name: '故障回滚玩家' }),
      });
      expect(seatRes.status).toBe(500);
      expect(instance.rooms.get('DISK99')?.version).toBe(1);
      expect(instance.rooms.get('DISK99')?.room.players.length).toBe(origPlayerCount);

      // 4. PATCH /meta fails with 500 and rolls back status & visibility & version
      const metaRes = await fetch(`${baseUrl}/api/rooms/DISK99/meta`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '4321' },
        body: JSON.stringify({ status: 'settled', visibility: 'public' }),
      });
      expect(metaRes.status).toBe(500);
      expect(instance.rooms.get('DISK99')?.status).toBe('open');
      expect(instance.rooms.get('DISK99')?.visibility).toBe('private');
      expect(instance.rooms.get('DISK99')?.version).toBe(1);

      // 5. POST /ingest fails with 500 and rolls back pendingIngests
      const ingestRes = await fetch(`${baseUrl}/api/rooms/DISK99/ingest`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '4321' },
        body: JSON.stringify({
          gameId: 'g-disk-rollback-2',
          matchOutcome: 'win',
          players: [
            { summonerName: '炫神', damage: 41000, damageTaken: 18000, gold: 14000, kills: 9, deaths: 4, assists: 11, healing: 0, pentakills: 0 },
            { summonerName: '龙神', damage: 29000, damageTaken: 19000, gold: 13000, kills: 6, deaths: 5, assists: 14, healing: 0, pentakills: 0 },
          ],
        }),
      });
      expect(ingestRes.status).toBe(500);
      expect(instance.rooms.get('DISK99')?.pendingIngests.length).toBe(1);

      // 6. POST /ingest/:id/consume fails with 500 (NOT 400!) and rolls back item.consumed
      const consumeRes = await consumeRemoteIngest(baseUrl, 'DISK99', origIngestId, '4321');
      expect(consumeRes.ok).toBe(false);
      expect(consumeRes.status).toBe(500);
      expect(instance.rooms.get('DISK99')?.pendingIngests[0].consumed).toBe(false);
    } finally {
      // Restore temp path as a directory so afterEach cleanup works smoothly
      fs.rmSync(dataDir, { force: true });
      fs.mkdirSync(dataDir, { recursive: true });
    }
  });

  it('v2.5.9 Review Fix: concurrent chunked ingest/join-seat across DELETE return 404 and SSE close after delete+recreate never wipes new room subscribers', async () => {
    const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'hex-sync-race2-'));
    tempDirs.push(dataDir);
    const { instance, baseUrl } = await startTestServer({ dataDir });
    activeServers.push(instance);

    const demo = createDemoRoom();
    const created1 = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'RAC222',
      pin: '1234',
    });
    expect(created1.ok).toBe(true);
    if (!created1.ok) return;

    const diskFile = path.join(dataDir, 'RAC222.json');
    const oldSse = connectSseClient(`${baseUrl}/api/rooms/RAC222/events?clientId=old_c&nickname=Old`);
    await oldSse.waitForEvent('snapshot', 1);

    const sendChunkedAcrossDelete = (
      subPath: string,
      payloadObj: Record<string, unknown>,
      triggerDelete: boolean
    ) =>
      new Promise<number>((resolve, reject) => {
        const url = new URL(`${baseUrl}/api/rooms/RAC222/${subPath}`);
        const payloadStr = JSON.stringify(payloadObj);
        const half = Math.floor(payloadStr.length / 2);
        const req = http.request(
          {
            hostname: url.hostname,
            port: Number(url.port),
            path: url.pathname,
            method: 'POST',
            headers: {
              'Content-Type': 'application/json',
              'X-Room-Pin': '1234',
              'Transfer-Encoding': 'chunked',
            },
          },
          (res) => {
            res.resume();
            res.on('end', () => resolve(res.statusCode || 0));
          }
        );
        req.on('error', reject);
        req.write(payloadStr.slice(0, half));
        setTimeout(async () => {
          try {
            if (triggerDelete) {
              const del = await deleteRemoteRoom(baseUrl, 'RAC222', '1234', created1.hostToken);
              expect(del.ok).toBe(true);
            }
            req.end(payloadStr.slice(half));
          } catch (err) {
            req.destroy(err as Error);
            reject(err);
          }
        }, 60);
      });

    const [ingestStatus, seatStatus] = await Promise.all([
      sendChunkedAcrossDelete(
        'ingest',
        {
          gameId: 'g-race-del',
          matchOutcome: 'win',
          players: [
            { summonerName: '炫神', damage: 40000, damageTaken: 10000, gold: 12000, kills: 8, deaths: 3, assists: 9, healing: 0, pentakills: 0 },
            { summonerName: '龙神', damage: 30000, damageTaken: 10000, gold: 12000, kills: 5, deaths: 4, assists: 10, healing: 0, pentakills: 0 },
          ],
        },
        true
      ),
      sendChunkedAcrossDelete('join-seat', { name: '幽灵入座' }, false),
    ]);
    expect(ingestStatus).toBe(404);
    expect(seatStatus).toBe(404);
    expect(fs.existsSync(diskFile)).toBe(false);

    // Now immediately recreate the SAME roomCode and connect a NEW SSE client before closing the old socket
    const created2 = await createRemoteRoom(baseUrl, {
      room: { ...demo, name: 'Recreated Table' },
      roomCode: 'RAC222',
      pin: '1234',
    });
    expect(created2.ok).toBe(true);
    const newSse = connectSseClient(`${baseUrl}/api/rooms/RAC222/events?clientId=new_c&nickname=New`);
    try {
      await newSse.waitForEvent('snapshot', 1);
      oldSse.close();
      await new Promise((r) => setTimeout(r, 40));
      // Push an update to the recreated room — newSse MUST still receive room_updated!
      const pushed = await pushRemoteRoom(baseUrl, 'RAC222', {
        room: { ...demo, name: 'Recreated Table Updated' },
        baseVersion: 1,
        pin: '1234',
      });
      expect(pushed.ok).toBe(true);
      const updEvt = await newSse.waitForEvent('room_updated', 1);
      expect((updEvt.data as { room: { name: string } }).room.name).toBe('Recreated Table Updated');
    } finally {
      oldSse.close();
      newSse.close();
    }
  });

  it('returns HTTP 400 (never 500) on null entry in playerBreakdowns and preserves validated assistantSoloPayout on ingest', async () => {
    const { instance, baseUrl } = await startTestServer({});
    activeServers.push(instance);

    const demo = createDemoRoom();
    const malformedRoom = {
      ...demo,
      rounds: [
        {
          id: 'r_bad',
          roundNumber: 1,
          createdAt: new Date().toISOString(),
          matchOutcome: 'win',
          voidScope: 'none',
          variantTags: [],
          playerStats: [],
          ruleSnapshot: demo.defaultRules,
          persistentHookEntries: [],
          adhocHooks: [],
          bonusFines: [],
          sideBets: [],
          result: {
            transfers: [],
            playerBreakdowns: [null],
            mainAppliedMultiplier: 1,
            mainAppliedReasons: [],
            luckySplits: [],
            niuniuResults: [],
            jinhuaResults: [],
            persistentHookResults: [],
            zeroSumCheckCents: 0,
          },
        },
      ],
    };

    const badRes = await fetch(`${baseUrl}/api/rooms`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ room: malformedRoom }),
    });
    expect(badRes.status).toBe(400);

    const healthRes = await fetch(`${baseUrl}/api/health`);
    const health = (await healthRes.json()) as { metrics: { errors5xx: number } };
    expect(health.metrics.errors5xx).toBe(0);

    // Verify assistantSoloPayout passthrough & sanitization on /ingest
    const created = await createRemoteRoom(baseUrl, {
      room: demo,
      roomCode: 'SOLO3P',
      pin: '1234',
    });
    expect(created.ok).toBe(true);

    const ingRes = await fetch(`${baseUrl}/api/rooms/SOLO3P/ingest`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1234' },
      body: JSON.stringify({
        source: 'lcu',
        gameId: 'g-solo-3p-v262',
        queueName: '海克斯大乱斗',
        gameDurationSec: 810,
        matchOutcome: 'win',
        assistantMode: 'solo',
        assistantModeLabel: '个人赛',
        assistantSoloPayout: 'winner_all',
        players: [
          { summonerName: '阿乐', damage: 40000, damageTaken: 12000, gold: 13000, kills: 10, deaths: 3, assists: 12, healing: 0, pentakills: 0 },
          { summonerName: '小陈', damage: 25000, damageTaken: 14000, gold: 12000, kills: 6, deaths: 5, assists: 14, healing: 0, pentakills: 0 },
          { summonerName: '大飞', damage: 15000, damageTaken: 16000, gold: 11000, kills: 3, deaths: 7, assists: 11, healing: 0, pentakills: 0 },
        ],
      }),
    });
    expect(ingRes.status).toBe(201);
    const ingJson = (await ingRes.json()) as { ingest: { assistantSoloPayout?: string } };
    expect(ingJson.ingest.assistantSoloPayout).toBe('winner_all');

    // Updating an unconsumed duplicate gameId with a changed assistantSoloPayout (same solo mode,
    // without forceRepush) must replace the pending ingest rather than dropping it as duplicate.
    const ingUpdateRes = await fetch(`${baseUrl}/api/rooms/SOLO3P/ingest`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Room-Pin': '1234' },
      body: JSON.stringify({
        source: 'lcu',
        gameId: 'g-solo-3p-v262',
        queueName: '海克斯大乱斗',
        gameDurationSec: 810,
        matchOutcome: 'win',
        assistantMode: 'solo',
        assistantModeLabel: '个人赛',
        assistantSoloPayout: 'head_tail',
        players: [
          { summonerName: '阿乐', damage: 40000, damageTaken: 12000, gold: 13000, kills: 10, deaths: 3, assists: 12, healing: 0, pentakills: 0 },
          { summonerName: '小陈', damage: 25000, damageTaken: 14000, gold: 12000, kills: 6, deaths: 5, assists: 14, healing: 0, pentakills: 0 },
          { summonerName: '大飞', damage: 15000, damageTaken: 16000, gold: 11000, kills: 3, deaths: 7, assists: 11, healing: 0, pentakills: 0 },
        ],
      }),
    });
    expect(ingUpdateRes.status).toBe(200);
    const ingUpdateJson = (await ingUpdateRes.json()) as {
      duplicate: boolean;
      updated?: boolean;
      ingest: { assistantSoloPayout?: string };
    };
    expect(ingUpdateJson.duplicate).toBe(false);
    expect(ingUpdateJson.updated).toBe(true);
    expect(ingUpdateJson.ingest.assistantSoloPayout).toBe('head_tail');

    // Primitive defaultRules.main must return HTTP 400 cleanly (never 500)
    const primRes = await fetch(`${baseUrl}/api/rooms`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        room: { ...demo, defaultRules: { main: true, metric: true } },
      }),
    });
    expect(primRes.status).toBe(400);

    // Raw TCP client aborts & TCP RST mid-body must NOT trigger 5xx or crash sendJson
    const parsedUrl = new URL(baseUrl);
    const sendTruncatedAndAbort = (useRst: boolean) =>
      new Promise<void>((resolve) => {
        const sock = net.createConnection(
          { host: parsedUrl.hostname, port: Number(parsedUrl.port) },
          () => {
            sock.write(
              'POST /api/rooms HTTP/1.1\r\n' +
                `Host: ${parsedUrl.host}\r\n` +
                'Content-Type: application/json\r\n' +
                'Content-Length: 512\r\n\r\n' +
                '{"room":{"partial":'
            );
            setTimeout(() => {
              if (useRst) {
                sock.resetAndDestroy();
              } else {
                sock.destroy();
              }
              setTimeout(resolve, 120);
            }, 25);
          }
        );
        sock.on('error', () => {
          // expected on resetAndDestroy
        });
      });

    await sendTruncatedAndAbort(true);
    await sendTruncatedAndAbort(false);

    const healthAfter = await fetch(`${baseUrl}/api/health`);
    expect(healthAfter.status).toBe(200);
    const healthAfterJson = (await healthAfter.json()) as {
      ok: boolean;
      metrics: { errors5xx: number };
    };
    expect(healthAfterJson.ok).toBe(true);
    expect(healthAfterJson.metrics.errors5xx).toBe(0);
  });
});
