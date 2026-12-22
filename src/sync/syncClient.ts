import QRCode from 'qrcode';
import { Room, Team10pSide } from '../engine/types';
import {
  DownloadArtifactInfo,
  JoinSeatResult,
  LobbyTablesResponse,
  MatchIngestPayload,
  ReleaseManifest,
  RemoteRoomSnapshot,
  SyncConflictInfo,
  SyncNetworkInfo,
  SyncRole,
  SyncServerHealth,
  TableStatus,
  TableVisibility,
} from './types';

export function normalizeBaseUrl(raw?: string): string {
  if (!raw) return '';
  return raw.trim().replace(/\/+$/, '');
}

export function isLoopbackOrigin(urlOrOrigin: string): boolean {
  try {
    const parsed = new URL(urlOrOrigin);
    const host = parsed.hostname.toLowerCase();
    return (
      host === 'localhost' ||
      host === '127.0.0.1' ||
      host === '::1' ||
      host === '[::1]'
    );
  } catch {
    return /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/|$)/i.test(
      urlOrOrigin.trim()
    );
  }
}

/**
 * Resolves the `syncServer` query param to embed inside a share URL.
 * Crucially prevents leaking a host PC's `localhost` / `127.0.0.1` address into
 * links or QR codes opened by remote teammates on other devices.
 */
export function resolveShareSyncServer(
  shareOrigin: string,
  sessionServerBaseUrl?: string
): string | undefined {
  const cleanOrigin = normalizeBaseUrl(shareOrigin);
  const cleanSync = normalizeBaseUrl(sessionServerBaseUrl);
  if (!cleanSync || cleanSync === cleanOrigin) {
    return undefined;
  }
  if (!isLoopbackOrigin(cleanOrigin) && isLoopbackOrigin(cleanSync)) {
    return undefined;
  }
  return cleanSync;
}

/**
 * Builds prioritized share origin candidates.
 * Public cloud domain (PUBLIC_ORIGIN or reverse-proxy domain) and non-loopback
 * browser origin ALWAYS take precedence over local LAN addresses.
 */
export function buildShareOriginCandidates(options: {
  currentOrigin: string;
  currentPort?: string;
  networkInfo?: SyncNetworkInfo | null;
}): Array<{ label: string; origin: string }> {
  const list: Array<{ label: string; origin: string }> = [];
  const seen = new Set<string>();
  const add = (label: string, origin: string) => {
    const clean = normalizeBaseUrl(origin);
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      list.push({ label, origin: clean });
    }
  };

  const { currentOrigin, currentPort = '', networkInfo } = options;
  const cleanCurrent = normalizeBaseUrl(currentOrigin);

  // 1. Explicit public cloud domain reported by server
  if (networkInfo?.publicOrigin && !isLoopbackOrigin(networkInfo.publicOrigin)) {
    add(`公网域名 (${networkInfo.publicOrigin})`, networkInfo.publicOrigin);
  }

  // 2. Non-loopback current browser origin (e.g. https://aram.example.com)
  if (cleanCurrent && !isLoopbackOrigin(cleanCurrent)) {
    add(`当前访问域名 (${cleanCurrent})`, cleanCurrent);
  }

  // 3. Local LAN addresses ONLY when NOT in cloud mode
  if (
    networkInfo &&
    networkInfo.mode !== 'cloud' &&
    networkInfo.lanAddresses.length > 0
  ) {
    for (const lan of networkInfo.lanAddresses) {
      if (currentPort && currentPort !== String(networkInfo.port)) {
        add(
          `局域网开发页 (${lan.name}: ${lan.address}:${currentPort})`,
          `http://${lan.address}:${currentPort}`
        );
      }
      add(
        `局域网同步服 (${lan.name}: ${lan.address}:${networkInfo.port})`,
        `http://${lan.address}:${networkInfo.port}`
      );
    }
  }

  // 4. Loopback fallback (local dev only)
  if (cleanCurrent) {
    add(`仅本机调试 (${cleanCurrent})`, cleanCurrent);
  }

  return list;
}

/**
 * Resolves the target server URL for Windows LCU companion CLI commands.
 * On public cloud domains (port 443 / empty port), uses the domain origin directly.
 */
export function resolveLcuServerUrl(options: {
  syncServerBaseUrl?: string;
  publicOrigin?: string | null;
  windowOrigin?: string;
  windowPort?: string;
  serverPort?: number | string | null;
}): string {
  const explicit = normalizeBaseUrl(options.syncServerBaseUrl);
  if (explicit) return explicit;
  const pub = normalizeBaseUrl(options.publicOrigin || '');
  if (pub && !isLoopbackOrigin(pub)) return pub;
  const expectedPort =
    options.serverPort !== undefined &&
    options.serverPort !== null &&
    String(options.serverPort).trim() !== ''
      ? String(options.serverPort).trim()
      : '8787';
  const winOrigin = normalizeBaseUrl(options.windowOrigin);
  if (winOrigin) {
    if (!isLoopbackOrigin(winOrigin)) {
      return winOrigin;
    }
    const wp = (options.windowPort || '').trim();
    if (wp === expectedPort || wp === '8787' || (wp !== '' && wp !== '5173' && wp !== '4173')) {
      return winOrigin;
    }
  }
  if (pub) return pub;
  return `http://127.0.0.1:${expectedPort}`;
}

export function buildHexAramConnectUri(options: {
  serverUrl: string;
  roomCode: string;
  pin?: string;
}): string {
  const qs = new URLSearchParams();
  const cleanServer = normalizeBaseUrl(options.serverUrl);
  if (cleanServer) qs.set('server', cleanServer);
  const cleanCode = options.roomCode.trim().toUpperCase();
  if (cleanCode) qs.set('room', cleanCode);
  if (options.pin?.trim()) qs.set('pin', options.pin.trim());
  return `hexaram://connect?${qs.toString()}`;
}

export async function fetchDownloadsManifest(
  baseUrl: string = ''
): Promise<DownloadArtifactInfo[]> {
  try {
    const res = await fetch(apiUrl(baseUrl, '/api/downloads'), {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) return [];
    const data = (await res.json()) as { files?: DownloadArtifactInfo[] };
    return Array.isArray(data.files) ? data.files : [];
  } catch {
    return [];
  }
}

export async function fetchReleaseManifest(
  baseUrl: string = ''
): Promise<ReleaseManifest | null> {
  try {
    const res = await fetch(apiUrl(baseUrl, '/api/release'), {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) return null;
    const data = (await res.json()) as ReleaseManifest;
    if (!data || typeof data !== 'object' || !data.desktop) return null;
    return data;
  } catch {
    return null;
  }
}

export function buildInviteMessage(options: {
  roomName: string;
  roomCode: string;
  shareUrl: string;
  hasPin?: boolean;
  unitLabel?: string;
  /** 朋友只要看分：链接改不了数据，文案也不提入座和口令 */
  viewOnly?: boolean;
}): string {
  if (options.viewOnly) {
    return [
      `【海克斯大乱斗今晚总分】${options.roomName}`,
      `看分链接：${options.shareUrl}`,
      `（点开就能看总分和清分方案，每局自动更新，不用登录）`,
    ].join('\n');
  }
  const lines = [
    `【海克斯大乱斗开桌统计】${options.roomName}`,
    `房号：${options.roomCode}${options.hasPin ? '（需编辑口令）' : ''}`,
  ];
  if (options.unitLabel) {
    lines.push(`换算口径：${options.unitLabel}`);
  }
  lines.push(`直达上桌链接：${options.shareUrl}`);
  lines.push(`（点链接直接入座同步算分，局末自动算最少步数清分）`);
  return lines.join('\n');
}

function apiUrl(baseUrl: string, path: string): string {
  const clean = normalizeBaseUrl(baseUrl);
  return `${clean}${path}`;
}

async function parseErrorMessage(res: Response): Promise<string> {
  try {
    const data = (await res.json()) as { message?: string; error?: string };
    return data.message || data.error || `HTTP ${res.status}`;
  } catch {
    return `HTTP ${res.status}`;
  }
}

export async function checkServerHealth(
  baseUrl: string = ''
): Promise<{ online: true; health: SyncServerHealth } | { online: false; error: string }> {
  try {
    const res = await fetch(apiUrl(baseUrl, '/api/health'), {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) {
      return { online: false, error: await parseErrorMessage(res) };
    }
    const health = (await res.json()) as SyncServerHealth;
    return { online: true, health };
  } catch (err) {
    return {
      online: false,
      error: err instanceof Error ? err.message : '无法连接到云端同步服务',
    };
  }
}

export async function fetchNetworkInfo(
  baseUrl: string = ''
): Promise<SyncNetworkInfo | null> {
  try {
    const res = await fetch(apiUrl(baseUrl, '/api/network-info'), {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) return null;
    return (await res.json()) as SyncNetworkInfo;
  } catch {
    return null;
  }
}

export async function fetchLobbyTables(
  baseUrl: string = '',
  options?: { status?: 'open' | 'settled' | 'all'; q?: string; limit?: number }
): Promise<{ ok: true; data: LobbyTablesResponse } | { ok: false; error: string }> {
  try {
    const qs = new URLSearchParams();
    if (options?.status && options.status !== 'all') qs.set('status', options.status);
    if (options?.q?.trim()) qs.set('q', options.q.trim());
    if (options?.limit) qs.set('limit', String(options.limit));
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    const res = await fetch(apiUrl(baseUrl, `/api/rooms${suffix}`), {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) {
      return { ok: false, error: await parseErrorMessage(res) };
    }
    const data = (await res.json()) as LobbyTablesResponse;
    return { ok: true, data };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '获取云端组局大厅列表失败',
    };
  }
}

export async function createRemoteRoom(
  baseUrl: string,
  payload: {
    room: Room;
    pin?: string;
    roomCode?: string;
    visibility?: TableVisibility;
    hostNickname?: string;
    maxSeats?: number;
  }
): Promise<
  | { ok: true; snapshot: RemoteRoomSnapshot }
  | { ok: false; error: string; networkError?: boolean; httpStatus?: number }
> {
  try {
    const res = await fetch(apiUrl(baseUrl, '/api/rooms'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      return {
        ok: false,
        error: await parseErrorMessage(res),
        networkError: false,
        httpStatus: res.status,
      };
    }
    const snapshot = (await res.json()) as RemoteRoomSnapshot;
    return { ok: true, snapshot };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '创建云端联机桌失败',
      networkError: true,
    };
  }
}

/**
 * 房间真的没了（过期或被解散）。只认自己服务器说「房间」没了的 404：
 * 服务器重启时，代理自己返回的 404 页面不算，过一会儿还能连上。
 */
export function isRoomGone(res: { httpStatus?: number; error: string }): boolean {
  return res.httpStatus === 404 && res.error.includes('房间');
}

export async function fetchRemoteRoom(
  baseUrl: string,
  roomCode: string
): Promise<
  | { ok: true; snapshot: RemoteRoomSnapshot }
  | { ok: false; error: string; networkError?: boolean; httpStatus?: number }
> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}`),
      { method: 'GET', cache: 'no-store' }
    );
    if (!res.ok) {
      return {
        ok: false,
        error: await parseErrorMessage(res),
        networkError: false,
        httpStatus: res.status,
      };
    }
    const snapshot = (await res.json()) as RemoteRoomSnapshot;
    return { ok: true, snapshot };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '拉取云端桌数据失败',
      networkError: true,
    };
  }
}

export type PushRemoteRoomResult =
  | { ok: true; version: number; updatedAt: string }
  | { ok: false; kind: 'conflict'; conflict: SyncConflictInfo }
  | { ok: false; kind: 'forbidden'; error: string }
  | { ok: false; kind: 'locked'; error: string }
  | { ok: false; kind: 'error'; error: string };

export async function pushRemoteRoom(
  baseUrl: string,
  roomCode: string,
  payload: {
    room: Room;
    baseVersion: number;
    clientId: string;
    nickname: string;
    pin?: string;
    force?: boolean;
  }
): Promise<PushRemoteRoomResult> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      'X-Client-Id': payload.clientId,
    };
    if (payload.pin?.trim()) {
      headers['X-Room-Pin'] = payload.pin.trim();
    }
    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}`),
      {
        method: 'PUT',
        headers,
        body: JSON.stringify(payload),
      }
    );
    if (res.status === 409) {
      const data = (await res.json()) as SyncConflictInfo;
      return { ok: false, kind: 'conflict', conflict: data };
    }
    if (res.status === 403) {
      return { ok: false, kind: 'forbidden', error: await parseErrorMessage(res) };
    }
    if (res.status === 423) {
      return { ok: false, kind: 'locked', error: await parseErrorMessage(res) };
    }
    if (!res.ok) {
      return { ok: false, kind: 'error', error: await parseErrorMessage(res) };
    }
    const data = (await res.json()) as { version: number; updatedAt: string };
    return { ok: true, version: data.version, updatedAt: data.updatedAt };
  } catch (err) {
    return {
      ok: false,
      kind: 'error',
      error: err instanceof Error ? err.message : '同步房间失败',
    };
  }
}

export async function joinRemoteSeat(
  baseUrl: string,
  roomCode: string,
  payload: {
    name: string;
    role?: 'player' | 'spectator';
    team10p?: Team10pSide;
    replacePlayerId?: string;
    clientId?: string;
    nickname?: string;
    pin?: string;
  }
): Promise<JoinSeatResult | { ok: false; error: string; httpStatus?: number }> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (payload.clientId) headers['X-Client-Id'] = payload.clientId;
    if (payload.pin?.trim()) headers['X-Room-Pin'] = payload.pin.trim();

    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}/join-seat`),
      {
        method: 'POST',
        headers,
        body: JSON.stringify(payload),
      }
    );
    if (!res.ok) {
      return {
        ok: false,
        error: await parseErrorMessage(res),
        httpStatus: res.status,
      };
    }
    return (await res.json()) as JoinSeatResult;
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '报名入座失败',
    };
  }
}

export async function updateRemoteTableMeta(
  baseUrl: string,
  roomCode: string,
  payload: {
    status?: TableStatus;
    visibility?: TableVisibility;
    maxSeats?: number;
    hostNickname?: string;
    pin?: string;
    hostToken?: string;
  }
): Promise<{ ok: true; snapshot: RemoteRoomSnapshot } | { ok: false; error: string }> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (payload.pin?.trim()) headers['X-Room-Pin'] = payload.pin.trim();
    if (payload.hostToken?.trim()) headers['X-Host-Token'] = payload.hostToken.trim();

    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}/meta`),
      {
        method: 'PATCH',
        headers,
        body: JSON.stringify(payload),
      }
    );
    if (!res.ok) {
      return { ok: false, error: await parseErrorMessage(res) };
    }
    const snapshot = (await res.json()) as RemoteRoomSnapshot;
    return { ok: true, snapshot };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '更新桌状态失败',
    };
  }
}

export async function deleteRemoteRoom(
  baseUrl: string,
  roomCode: string,
  pin?: string,
  hostToken?: string
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (pin?.trim()) headers['X-Room-Pin'] = pin.trim();
    if (hostToken?.trim()) headers['X-Host-Token'] = hostToken.trim();
    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}`),
      {
        method: 'DELETE',
        headers,
        body: JSON.stringify({}),
      }
    );
    if (!res.ok) {
      return { ok: false, error: await parseErrorMessage(res) };
    }
    return { ok: true };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '解散房间失败',
    };
  }
}

export async function ingestMatchToRemoteRoom(
  baseUrl: string,
  roomCode: string,
  matchData: Omit<MatchIngestPayload, 'id' | 'createdAt' | 'consumed'>,
  pin?: string
): Promise<
  | { ok: true; ingest: MatchIngestPayload; duplicate: boolean }
  | { ok: false; error: string }
> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (pin?.trim()) {
      headers['X-Room-Pin'] = pin.trim();
    }
    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}/ingest`),
      {
        method: 'POST',
        headers,
        body: JSON.stringify(matchData),
      }
    );
    if (!res.ok) {
      return { ok: false, error: await parseErrorMessage(res) };
    }
    const data = (await res.json()) as {
      ingest: MatchIngestPayload;
      duplicate: boolean;
    };
    return { ok: true, ingest: data.ingest, duplicate: data.duplicate };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '推送战绩失败',
    };
  }
}

export async function verifyRoomPin(
  baseUrl: string,
  roomCode: string,
  pin: string
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (pin.trim()) {
      headers['X-Room-Pin'] = pin.trim();
    }
    const res = await fetch(
      apiUrl(baseUrl, `/api/rooms/${encodeURIComponent(cleanCode)}/verify-pin`),
      {
        method: 'POST',
        headers,
        body: JSON.stringify({}),
      }
    );
    if (!res.ok) {
      return { ok: false, error: await parseErrorMessage(res) };
    }
    return { ok: true };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '口令校验失败',
    };
  }
}

export async function consumeRemoteIngest(
  baseUrl: string,
  roomCode: string,
  ingestId: string,
  pin?: string
): Promise<{ ok: boolean; status?: number; error?: string }> {
  try {
    const cleanCode = roomCode.trim().toUpperCase();
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (pin?.trim()) {
      headers['X-Room-Pin'] = pin.trim();
    }
    const res = await fetch(
      apiUrl(
        baseUrl,
        `/api/rooms/${encodeURIComponent(cleanCode)}/ingest/${encodeURIComponent(
          ingestId
        )}/consume`
      ),
      {
        method: 'POST',
        headers,
        body: JSON.stringify({}),
      }
    );
    if (!res.ok) {
      return { ok: false, status: res.status, error: await parseErrorMessage(res) };
    }
    return { ok: true, status: res.status };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : '标记已消费失败',
    };
  }
}

export function buildRoomEventsUrl(
  baseUrl: string,
  roomCode: string,
  params: { clientId: string; nickname: string; role: SyncRole }
): string {
  const qs = new URLSearchParams({
    clientId: params.clientId,
    nickname: params.nickname,
    role: params.role,
  });
  return apiUrl(
    baseUrl,
    `/api/rooms/${encodeURIComponent(roomCode.trim().toUpperCase())}/events?${qs.toString()}`
  );
}

export function parseSafeHttpOrigin(raw?: string): string | null {
  if (!raw) return null;
  const trimmed = raw.trim().replace(/\/+$/, '');
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (
      (parsed.protocol === 'http:' || parsed.protocol === 'https:') &&
      parsed.hostname
    ) {
      return parsed.origin;
    }
    return null;
  } catch {
    return null;
  }
}

export function buildShareRoomUrl(options: {
  origin: string;
  roomCode: string;
  role?: SyncRole;
  syncServer?: string;
}): string {
  const safeOrigin = parseSafeHttpOrigin(options.origin);
  const cleanOrigin = safeOrigin ?? options.origin.replace(/\/+$/, '');
  let url: URL;
  try {
    url = new URL(`${cleanOrigin}/`);
  } catch {
    const qs = new URLSearchParams({
      join: options.roomCode.trim().toUpperCase(),
    });
    if (options.role === 'viewer') qs.set('mode', 'view');
    return `/?${qs.toString()}`;
  }
  url.searchParams.set('join', options.roomCode.trim().toUpperCase());
  if (options.role === 'viewer') {
    url.searchParams.set('mode', 'view');
  }
  const resolvedSync = resolveShareSyncServer(cleanOrigin, options.syncServer);
  if (resolvedSync) {
    url.searchParams.set('syncServer', resolvedSync);
  }
  return url.toString();
}

export function parseJoinParamsFromSearch(search: string): {
  roomCode: string;
  role: SyncRole;
  syncServer: string;
} | null {
  const params = new URLSearchParams(search);
  const code = params.get('join')?.trim().toUpperCase();
  if (!code || !/^[A-Z0-9]{4,16}$/.test(code)) return null;
  const role: SyncRole = params.get('mode') === 'view' ? 'viewer' : 'editor';
  const syncServer = normalizeBaseUrl(params.get('syncServer') || '');
  return { roomCode: code, role, syncServer };
}

/**
 * Extracts roomCode (and optional role/syncServer) from raw user input:
 * supports direct 4-16 char room codes, full share URLs, and pasted WeChat invite blocks
 * even when followed by Chinese/ASCII punctuation (e.g. "https://.../?join=AB34CD！").
 */
export function extractJoinInfoFromInput(raw: string): {
  roomCode: string;
  role?: SyncRole;
  syncServer?: string;
} {
  const trimmed = raw.trim();
  if (!trimmed) return { roomCode: '' };

  const urlMatches =
    trimmed.match(/https?:\/\/[A-Za-z0-9\-._~:/?#[\]@!$&'()*+,;=%]+/gi) || [];
  for (const rawUrl of urlMatches) {
    // Strip trailing ASCII punctuation commonly attached to URLs in chat messages
    const cleanUrl = rawUrl.replace(/[,.;!?)\]"'>]+$/g, '');
    try {
      const parsed = new URL(cleanUrl);
      const joinParam = parsed.searchParams.get('join');
      const cleanedCode = (joinParam || '')
        .replace(/[^A-Za-z0-9]/g, '')
        .toUpperCase();
      if (/^[A-Z0-9]{4,16}$/.test(cleanedCode)) {
        const modeParam = parsed.searchParams.get('mode');
        const syncServer = normalizeBaseUrl(parsed.searchParams.get('syncServer') || '');
        return {
          roomCode: cleanedCode,
          role: modeParam === 'view' ? 'viewer' : undefined,
          syncServer: syncServer || undefined,
        };
      }
    } catch {
      // Try next URL or fallback
    }
  }

  const codeField = trimmed.match(/房号[：:]\s*([A-Za-z0-9]{4,16})/);
  if (codeField) {
    return { roomCode: codeField[1].toUpperCase() };
  }

  // If user pasted a URL without a valid ?join= param, do NOT turn the domain name into a fake code
  if (/https?:\/\//i.test(trimmed)) {
    return { roomCode: '' };
  }

  const direct = trimmed.toUpperCase().replace(/[^A-Z0-9]/g, '');
  if (/^[A-Z0-9]{4,16}$/.test(direct)) {
    return { roomCode: direct };
  }
  return { roomCode: '' };
}

export async function generateQrCodeDataUrl(text: string): Promise<string> {
  return QRCode.toDataURL(text, {
    width: 240,
    margin: 2,
    errorCorrectionLevel: 'M',
    color: {
      dark: '#0f172a',
      light: '#ffffff',
    },
  });
}
