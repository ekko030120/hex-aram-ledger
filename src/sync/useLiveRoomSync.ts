import { useCallback, useEffect, useRef, useState } from 'react';
import { Room, Team10pSide } from '../engine/types';
import { findNewNightGame, isNightGame, isScoredByDesktop, readNightBoard } from './nightBoard';
import {
  buildRoomEventsUrl,
  checkServerHealth,
  consumeRemoteIngest,
  createRemoteRoom,
  deleteRemoteRoom,
  fetchDownloadsManifest,
  fetchNetworkInfo,
  fetchReleaseManifest,
  fetchRemoteRoom,
  isRoomGone,
  joinRemoteSeat,
  normalizeBaseUrl,
  parseJoinParamsFromSearch,
  pushRemoteRoom,
  updateRemoteTableMeta,
  verifyRoomPin,
} from './syncClient';
import {
  AssistantClientInfo,
  AssistantSetupPayload,
  DownloadArtifactInfo,
  LiveTelemetryPayload,
  MatchIngestPayload,
  NightBoard,
  RecentCloudTable,
  ReleaseManifest,
  RemoteRoomSnapshot,
  SyncConflictInfo,
  SyncConnectionStatus,
  SyncNetworkInfo,
  SyncParticipant,
  SyncRole,
  SyncServerHealth,
  TableStatus,
  TableVisibility,
} from './types';

const RECENT_TABLES_KEY = 'hex_aram_recent_cloud_tables_v1';
const HOST_TOKENS_KEY = 'hex_aram_host_tokens_v1';

function loadHostToken(roomCode: string): string {
  if (typeof window === 'undefined' || !roomCode) return '';
  try {
    const raw = window.localStorage.getItem(HOST_TOKENS_KEY);
    if (!raw) return '';
    const map = JSON.parse(raw) as Record<string, string>;
    return typeof map?.[roomCode] === 'string' ? map[roomCode] : '';
  } catch {
    return '';
  }
}

function saveHostToken(roomCode: string, token: string) {
  if (typeof window === 'undefined' || !roomCode || !token) return;
  try {
    const raw = window.localStorage.getItem(HOST_TOKENS_KEY);
    const map: Record<string, string> = raw ? (JSON.parse(raw) as Record<string, string>) : {};
    map[roomCode] = token;
    // Keep at most 30 recent host tokens
    const keys = Object.keys(map);
    if (keys.length > 30) {
      for (const k of keys.slice(0, keys.length - 30)) {
        delete map[k];
      }
    }
    window.localStorage.setItem(HOST_TOKENS_KEY, JSON.stringify(map));
  } catch {
    // ignore storage errors
  }
}

function removeHostToken(roomCode: string) {
  if (typeof window === 'undefined' || !roomCode) return;
  try {
    const raw = window.localStorage.getItem(HOST_TOKENS_KEY);
    if (!raw) return;
    const map = JSON.parse(raw) as Record<string, string>;
    delete map[roomCode];
    window.localStorage.setItem(HOST_TOKENS_KEY, JSON.stringify(map));
  } catch {
    // ignore
  }
}

function createSessionClientId(): string {
  if (typeof window !== 'undefined') {
    try {
      const existing = window.sessionStorage.getItem('hex_aram_sync_client_id');
      if (existing) return existing;
      const fresh = `dev_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
      window.sessionStorage.setItem('hex_aram_sync_client_id', fresh);
      return fresh;
    } catch {
      // Ignore storage access errors
    }
  }
  return `dev_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}

function getDefaultNickname(): string {
  if (typeof window !== 'undefined') {
    try {
      const saved = window.localStorage.getItem('hex_aram_sync_nickname');
      if (saved && saved.trim()) return saved.trim();
    } catch {
      // Ignore
    }
    const ua = window.navigator?.userAgent || '';
    if (/Mobile|Android|iPhone|iPad/i.test(ua)) return '手机玩家';
    // Remote teammates arriving via ?join=CODE should not collide with host default '桌长'
    if (parseJoinParamsFromSearch(window.location.search)) return '队友';
  }
  return '桌长';
}

function loadRecentTables(): RecentCloudTable[] {
  if (typeof window === 'undefined') return [];
  try {
    const raw = window.localStorage.getItem(RECENT_TABLES_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed
      .filter(
        (item) =>
          item &&
          typeof item.roomCode === 'string' &&
          typeof item.name === 'string'
      )
      .slice(0, 12);
  } catch {
    return [];
  }
}

function saveRecentTables(list: RecentCloudTable[]) {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(RECENT_TABLES_KEY, JSON.stringify(list.slice(0, 12)));
  } catch {
    // ignore storage quota errors
  }
}

function syncBrowserUrlWithSession(
  sess: { roomCode: string; role: SyncRole; serverBaseUrl: string } | null
) {
  if (typeof window === 'undefined' || !window.history?.replaceState) return;
  try {
    const url = new URL(window.location.href);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return;
    if (sess) {
      url.searchParams.set('join', sess.roomCode);
      if (sess.role === 'viewer') {
        url.searchParams.set('mode', 'view');
      } else {
        url.searchParams.delete('mode');
      }
      if (sess.serverBaseUrl) {
        url.searchParams.set('syncServer', sess.serverBaseUrl);
      } else {
        url.searchParams.delete('syncServer');
      }
    } else {
      url.searchParams.delete('join');
      url.searchParams.delete('mode');
      url.searchParams.delete('syncServer');
    }
    window.history.replaceState(null, '', `${url.pathname}${url.search}${url.hash}`);
  } catch {
    // ignore history errors in sandboxed iframes
  }
}

export interface LiveSyncSessionInfo {
  roomCode: string;
  localRoomId: string;
  serverBaseUrl: string;
  role: SyncRole;
  hasPin: boolean;
  pin: string;
  hostToken?: string;
  version: number;
  visibility?: TableVisibility;
  status?: TableStatus;
  settledAt?: string | null;
  hostNickname?: string;
  maxSeats?: number;
}

export interface UseLiveRoomSyncOptions {
  activeRoom: Room;
  onApplyRemoteRoom: (room: Room, options?: { select?: boolean }) => void;
  onNotify?: (message: string) => void;
  onAutoJoinSuccess?: (info: {
    roomCode: string;
    status: TableStatus;
    role: SyncRole;
    autoScored: boolean;
  }) => void;
  /** 分享链接打不开，或正看着的房间没了：gone = 已过期或被解散，否则是暂时连不上；成功连上新房时传 null 清除旧提示 */
  onRoomUnavailable?: (info: { roomCode: string; gone: boolean } | null) => void;
}

/**
 * Verifies an async cloud room operation (push / joinSeat / updateTableMeta) is still targeting
 * the currently active session after `await`, preventing stale in-flight responses from Room A
 * from mutating Room B's sync state.
 */
export function isSyncOperationCurrent(
  capturedOpSeq: number,
  currentOpSeq: number,
  capturedRoomCode: string,
  currentSession: Pick<LiveSyncSessionInfo, 'roomCode' | 'localRoomId'> | null,
  capturedLocalRoomId?: string
): boolean {
  if (capturedOpSeq !== currentOpSeq || !currentSession) return false;
  if (currentSession.roomCode !== capturedRoomCode) return false;
  if (capturedLocalRoomId !== undefined && currentSession.localRoomId !== capturedLocalRoomId) {
    return false;
  }
  return true;
}

/** Computes remaining milliseconds until a timestamped ephemeral presence record expires on the client. */
export function computeClientExpiryDelayMs(
  isoTimestamp: string | undefined,
  ttlMs: number,
  minDelayMs: number = 10_000,
  nowMs: number = Date.now()
): number {
  const parsedTs = Date.parse(isoTimestamp || '');
  return Number.isFinite(parsedTs)
    ? Math.max(minDelayMs, ttlMs - (nowMs - parsedTs))
    : ttlMs;
}

/** Restores an optimistically removed pending ingest at its original index without duplicating. */
export function restorePendingIngestAtIndex(
  list: MatchIngestPayload[],
  item: MatchIngestPayload,
  originalIndex: number
): MatchIngestPayload[] {
  if (list.some((x) => x.id === item.id)) return list;
  const insertAt =
    originalIndex >= 0 && originalIndex <= list.length
      ? originalIndex
      : list.length;
  return [...list.slice(0, insertAt), item, ...list.slice(insertAt)];
}

export function useLiveRoomSync({
  activeRoom,
  onApplyRemoteRoom,
  onNotify,
  onAutoJoinSuccess,
  onRoomUnavailable,
}: UseLiveRoomSyncOptions) {
  const [clientId] = useState<string>(() => createSessionClientId());
  const [nickname, setNicknameState] = useState<string>(() => getDefaultNickname());
  const [serverBaseUrl, setServerBaseUrl] = useState<string>('');
  const [serverOnline, setServerOnline] = useState<boolean | null>(null);
  const [serverHealth, setServerHealth] = useState<SyncServerHealth | null>(null);
  const [networkInfo, setNetworkInfo] = useState<SyncNetworkInfo | null>(null);

  const [recentTables, setRecentTables] = useState<RecentCloudTable[]>(() =>
    loadRecentTables()
  );

  const [session, setSession] = useState<LiveSyncSessionInfo | null>(null);
  const [status, setStatus] = useState<SyncConnectionStatus>('offline');
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [participants, setParticipants] = useState<SyncParticipant[]>([]);
  const [pendingIngests, setPendingIngests] = useState<MatchIngestPayload[]>([]);
  const pendingIngestsRef = useRef<MatchIngestPayload[]>([]);
  useEffect(() => {
    pendingIngestsRef.current = pendingIngests;
  }, [pendingIngests]);
  const [liveTelemetry, setLiveTelemetry] = useState<LiveTelemetryPayload | null>(null);
  // Mode / groups the host currently picked in the desktop assistant (EXE), mirrored live.
  const [assistantSetup, setAssistantSetupState] = useState<AssistantSetupPayload | null>(null);
  const assistantSetupRef = useRef<AssistantSetupPayload | null>(null);
  const setAssistantSetup = useCallback(
    (
      next:
        | AssistantSetupPayload
        | null
        | ((cur: AssistantSetupPayload | null) => AssistantSetupPayload | null)
    ) => {
      const resolved =
        typeof next === 'function' ? next(assistantSetupRef.current) : next;
      assistantSetupRef.current = resolved;
      setAssistantSetupState(resolved);
    },
    []
  );
  const [nightBoard, setNightBoardState] = useState<NightBoard | null>(null);
  const nightBoardRef = useRef<NightBoard | null>(null);
  const setNightBoard = useCallback((raw: unknown) => {
    nightBoardRef.current = readNightBoard(raw);
    setNightBoardState(nightBoardRef.current);
  }, []);
  const [assistantClient, setAssistantClient] = useState<AssistantClientInfo | null>(null);
  const [downloadArtifacts, setDownloadArtifacts] = useState<DownloadArtifactInfo[]>([]);
  const [releaseInfo, setReleaseInfo] = useState<ReleaseManifest | null>(null);
  const [webUpdateAvailable, setWebUpdateAvailable] = useState<boolean>(false);
  const [conflict, setConflict] = useState<SyncConflictInfo | null>(null);
  const [lastSyncedAt, setLastSyncedAt] = useState<string | null>(null);

  // Refs for echo suppression, conflict protection & serialized pushing
  const initialWebBuildIdRef = useRef<string | null>(null);
  const lastReleaseCheckAtRef = useRef<number>(0);
  const sessionRef = useRef<LiveSyncSessionInfo | null>(null);
  const statusRef = useRef<SyncConnectionStatus>('offline');
  const activeRoomRef = useRef<Room>(activeRoom);
  const syncedRoomRef = useRef<Room | null>(null);
  const hasReceivedInitialSnapshotRef = useRef<boolean>(false);
  const lastSyncedRoomJsonRef = useRef<string>('');
  const pushInFlightRef = useRef<boolean>(false);
  const pushRunIdRef = useRef<number>(0);
  const activePushIdRef = useRef<number>(0);
  const pendingRoomToPushRef = useRef<Room | null>(null);
  const pushDebounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const eventSourceRef = useRef<EventSource | null>(null);
  const opSeqRef = useRef<number>(0);
  const nicknameRef = useRef<string>(nickname);
  const onApplyRemoteRoomRef = useRef(onApplyRemoteRoom);
  const onNotifyRef = useRef(onNotify);
  const onAutoJoinSuccessRef = useRef(onAutoJoinSuccess);
  const onRoomUnavailableRef = useRef(onRoomUnavailable);
  // The room this page is dissolving right now: the server tells everyone about it, including us
  const dissolvingRef = useRef<string | null>(null);

  useEffect(() => {
    sessionRef.current = session;
  }, [session]);

  useEffect(() => {
    statusRef.current = status;
  }, [status]);

  useEffect(() => {
    activeRoomRef.current = activeRoom;
    if (sessionRef.current && activeRoom.id === sessionRef.current.localRoomId) {
      syncedRoomRef.current = activeRoom;
    }
  }, [activeRoom]);

  useEffect(() => {
    nicknameRef.current = nickname;
  }, [nickname]);

  useEffect(() => {
    onApplyRemoteRoomRef.current = onApplyRemoteRoom;
    onNotifyRef.current = onNotify;
    onAutoJoinSuccessRef.current = onAutoJoinSuccess;
    onRoomUnavailableRef.current = onRoomUnavailable;
  }, [onApplyRemoteRoom, onNotify, onAutoJoinSuccess, onRoomUnavailable]);

  const setStatusSynced = useCallback((next: SyncConnectionStatus) => {
    statusRef.current = next;
    setStatus(next);
  }, []);

  const updateSessionRefAndState = useCallback(
    (updater: (prev: LiveSyncSessionInfo | null) => LiveSyncSessionInfo | null) => {
      const next = updater(sessionRef.current);
      sessionRef.current = next;
      setSession(next);
      if (next) {
        onRoomUnavailableRef.current?.(null);
      }
    },
    []
  );

  const recordRecentTable = useCallback((entry: RecentCloudTable) => {
    setRecentTables((prev) => {
      const filtered = prev.filter((item) => item.roomCode !== entry.roomCode);
      const next = [entry, ...filtered].slice(0, 12);
      saveRecentTables(next);
      return next;
    });
  }, []);

  const removeRecentTable = useCallback((roomCode: string) => {
    setRecentTables((prev) => {
      const next = prev.filter((item) => item.roomCode !== roomCode);
      saveRecentTables(next);
      return next;
    });
  }, []);

  const setNickname = useCallback((next: string) => {
    const clean = next.slice(0, 24);
    setNicknameState(clean);
    if (typeof window !== 'undefined') {
      try {
        window.localStorage.setItem('hex_aram_sync_nickname', clean);
      } catch {
        // ignore
      }
    }
  }, []);

  const applyReleaseManifest = useCallback(
    (manifest: ReleaseManifest | null, sourceBase: string = '') => {
      if (!manifest) return;
      setReleaseInfo(manifest);
      const bid = manifest.web?.buildId ?? null;
      const cleanBase = normalizeBaseUrl(sourceBase);
      const currentOrigin =
        typeof window !== 'undefined' && window.location?.origin
          ? window.location.origin.replace(/\/+$/, '')
          : '';
      const isSameOrigin =
        !cleanBase || (Boolean(currentOrigin) && cleanBase === currentOrigin);
      if (bid && isSameOrigin) {
        if (initialWebBuildIdRef.current === null) {
          initialWebBuildIdRef.current = bid;
        } else if (initialWebBuildIdRef.current !== bid) {
          setWebUpdateAvailable(true);
        }
      }
    },
    []
  );

  const refreshReleaseInfo = useCallback(
    async (customBase?: string) => {
      const base = normalizeBaseUrl(
        customBase !== undefined ? customBase : serverBaseUrl
      );
      lastReleaseCheckAtRef.current = Date.now();
      const manifest = await fetchReleaseManifest(base);
      applyReleaseManifest(manifest, base);
      return manifest;
    },
    [applyReleaseManifest, serverBaseUrl]
  );

  const probeServer = useCallback(
    async (customBase?: string) => {
      const base = normalizeBaseUrl(
        customBase !== undefined ? customBase : serverBaseUrl
      );
      const res = await checkServerHealth(base);
      if (res.online) {
        setServerOnline(true);
        setServerHealth(res.health);
        const [net, downloads, release] = await Promise.all([
          fetchNetworkInfo(base),
          fetchDownloadsManifest(base),
          fetchReleaseManifest(base),
        ]);
        lastReleaseCheckAtRef.current = Date.now();
        setNetworkInfo(net);
        setDownloadArtifacts(downloads);
        applyReleaseManifest(release, base);
        return true;
      }
      setServerOnline(false);
      setServerHealth(null);
      return false;
    },
    [applyReleaseManifest, serverBaseUrl]
  );

  const clearPendingPushes = useCallback(() => {
    if (pushDebounceRef.current) {
      clearTimeout(pushDebounceRef.current);
      pushDebounceRef.current = null;
    }
    pendingRoomToPushRef.current = null;
    pushInFlightRef.current = false;
    activePushIdRef.current = 0;
  }, []);

  const disconnect = useCallback(() => {
    opSeqRef.current += 1;
    clearPendingPushes();
    if (eventSourceRef.current) {
      eventSourceRef.current.close();
      eventSourceRef.current = null;
    }
    sessionRef.current = null;
    syncedRoomRef.current = null;
    statusRef.current = 'offline';
    hasReceivedInitialSnapshotRef.current = false;
    pushInFlightRef.current = false;
    setSession(null);
    setStatus('offline');
    setParticipants([]);
    setPendingIngests([]);
    setLiveTelemetry(null);
    setAssistantSetup(null);
    setAssistantClient(null);
    setNightBoard(null);
    setConflict(null);
    setErrorMessage(null);
    syncBrowserUrlWithSession(null);
  }, [clearPendingPushes, setAssistantSetup, setNightBoard]);

  const openSseStream = useCallback(
    (sess: LiveSyncSessionInfo, options?: { selectOnSnapshot?: boolean }) => {
      if (typeof EventSource === 'undefined') {
        setStatusSynced('connected');
        return;
      }
      if (eventSourceRef.current) {
        eventSourceRef.current.close();
        eventSourceRef.current = null;
      }

      hasReceivedInitialSnapshotRef.current = !options?.selectOnSnapshot;

      const url = buildRoomEventsUrl(sess.serverBaseUrl, sess.roomCode, {
        clientId,
        nickname: nicknameRef.current.trim() || '队友',
        role: sess.role,
      });

      const es = new EventSource(url);
      eventSourceRef.current = es;

      const hasUnpushedLocalEdits = (incomingRoomJson: string): boolean => {
        const curSess = sessionRef.current;
        if (!curSess || curSess.role !== 'editor' || curSess.status === 'settled') {
          return false;
        }
        const curRoom = activeRoomRef.current;
        if (curRoom.id !== curSess.localRoomId) return false;
        const localJson = JSON.stringify(curRoom);
        return (
          localJson !== lastSyncedRoomJsonRef.current &&
          localJson !== incomingRoomJson
        );
      };

      es.addEventListener('open', () => {
        if (statusRef.current !== 'conflict') {
          setStatusSynced('connected');
        }
        setErrorMessage(null);
      });

      es.addEventListener('snapshot', (ev) => {
        try {
          const snap = JSON.parse((ev as MessageEvent).data) as RemoteRoomSnapshot;
          const snapJson = JSON.stringify(snap.room);
          setParticipants(snap.participants || []);
          setPendingIngests(snap.pendingIngests || []);
          setLiveTelemetry(snap.liveTelemetry ?? null);
          setAssistantSetup(snap.assistantSetup?.active ? snap.assistantSetup : null);
          setAssistantClient(snap.assistantClient ?? null);
          setNightBoard(snap.nightBoard);
          setLastSyncedAt(snap.updatedAt);

          const isInitialSnapshot = !hasReceivedInitialSnapshotRef.current;

          if (
            !isInitialSnapshot &&
            (statusRef.current === 'conflict' || hasUnpushedLocalEdits(snapJson))
          ) {
            const conflictInfo: SyncConflictInfo = {
              latestVersion: snap.version,
              room: snap.room,
              updatedAt: snap.updatedAt,
              message: `服务器当前版本已更新至 v${snap.version}，本地存在未同步修改，请在「联机面板」中选择保留哪一方。`,
            };
            setConflict(conflictInfo);
            setStatusSynced('conflict');
            setErrorMessage(conflictInfo.message);
            return;
          }

          lastSyncedRoomJsonRef.current = snapJson;
          syncedRoomRef.current = snap.room;
          activeRoomRef.current = snap.room;
          updateSessionRefAndState((prev) =>
            prev && prev.roomCode === snap.roomCode
              ? {
                  ...prev,
                  version: snap.version,
                  localRoomId: snap.room.id,
                  hasPin: snap.hasPin,
                  visibility: snap.visibility ?? prev.visibility,
                  status: snap.status ?? prev.status,
                  settledAt: snap.settledAt ?? null,
                  hostNickname: snap.hostNickname ?? prev.hostNickname,
                  maxSeats: snap.maxSeats ?? prev.maxSeats,
                }
              : prev
          );
          setConflict(null);
          setStatusSynced('connected');
          hasReceivedInitialSnapshotRef.current = true;
          onApplyRemoteRoomRef.current(
            snap.room,
            isInitialSnapshot ? { select: true } : undefined
          );
        } catch {
          // ignore malformed SSE event
        }
      });

      es.addEventListener('room_updated', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            roomCode: string;
            version: number;
            updatedAt: string;
            updatedByClientId?: string;
            updatedByNickname?: string;
            room: Room;
          };
          if (data.updatedByClientId === clientId) {
            const incomingJson = JSON.stringify(data.room);
            lastSyncedRoomJsonRef.current = incomingJson;
            syncedRoomRef.current = data.room;
            updateSessionRefAndState((prev) =>
              prev && prev.roomCode === data.roomCode
                ? { ...prev, version: Math.max(prev.version, data.version) }
                : prev
            );
            setLastSyncedAt(data.updatedAt);
            return;
          }
          const incomingJson = JSON.stringify(data.room);
          setLastSyncedAt(data.updatedAt);

          if (statusRef.current === 'conflict' || hasUnpushedLocalEdits(incomingJson)) {
            const conflictInfo: SyncConflictInfo = {
              latestVersion: data.version,
              room: data.room,
              updatedAt: data.updatedAt,
              message: `队友「${data.updatedByNickname || '其他设备'}」已将本桌更新至 v${data.version}，与本地未同步修改冲突。`,
            };
            setConflict(conflictInfo);
            setStatusSynced('conflict');
            setErrorMessage(conflictInfo.message);
            onNotifyRef.current?.(
              `同步冲突：队友已更新至 v${data.version}，请点顶部联机按钮选择保留方案！`
            );
            return;
          }

          lastSyncedRoomJsonRef.current = incomingJson;
          syncedRoomRef.current = data.room;
          activeRoomRef.current = data.room;
          updateSessionRefAndState((prev) =>
            prev && prev.roomCode === data.roomCode
              ? { ...prev, version: data.version, localRoomId: data.room.id }
              : prev
          );
          setConflict(null);
          setStatusSynced('connected');
          onApplyRemoteRoomRef.current(data.room);
          if (data.updatedByNickname) {
            onNotifyRef.current?.(`已同步「${data.updatedByNickname}」的最新算分/入座更新`);
          }
        } catch {
          // ignore
        }
      });

      es.addEventListener('meta_updated', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            roomCode: string;
            version: number;
            visibility: TableVisibility;
            status: TableStatus;
            settledAt: string | null;
            hostNickname?: string;
            maxSeats?: number;
            updatedAt: string;
          };
          setLastSyncedAt(data.updatedAt);
          updateSessionRefAndState((prev) =>
            prev && prev.roomCode === data.roomCode
              ? {
                  ...prev,
                  version: Math.max(prev.version, data.version),
                  visibility: data.visibility,
                  status: data.status,
                  settledAt: data.settledAt,
                  hostNickname: data.hostNickname ?? prev.hostNickname,
                  maxSeats: data.maxSeats ?? prev.maxSeats,
                }
              : prev
          );
          if (data.status === 'settled') {
            onNotifyRef.current?.('本桌已被标记为「已清分归档」（当前进入只读归档视图）');
          } else {
            onNotifyRef.current?.('本桌状态已更新，当前可继续协作算分');
          }
        } catch {
          // ignore
        }
      });

      es.addEventListener('room_closed', () => {
        if (dissolvingRef.current === sess.roomCode) return; // deleteCurrentRoom finishes it
        onRoomUnavailableRef.current?.({ roomCode: sess.roomCode, gone: true });
        disconnect();
      });

      es.addEventListener('presence', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            participants: SyncParticipant[];
          };
          setParticipants(data.participants || []);
        } catch {
          // ignore
        }
      });

      es.addEventListener('live_telemetry', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            telemetry: LiveTelemetryPayload | null;
          };
          setLiveTelemetry(data.telemetry && data.telemetry.active ? data.telemetry : null);
        } catch {
          // ignore
        }
      });

      es.addEventListener('assistant_setup', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            setup: AssistantSetupPayload | null;
          };
          setAssistantSetup(data.setup && data.setup.active ? data.setup : null);
        } catch {
          // ignore
        }
      });

      es.addEventListener('assistant_client', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            client: AssistantClientInfo | null;
          };
          setAssistantClient(data.client ?? null);
        } catch {
          // ignore
        }
      });

      es.addEventListener('night_board', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as { nightBoard: unknown };
          const prev = nightBoardRef.current;
          setNightBoard(data.nightBoard);
          const played = findNewNightGame(prev, nightBoardRef.current);
          const synced = syncedRoomRef.current ?? activeRoomRef.current;
          if (
            played &&
            isScoredByDesktop(synced, nightBoardRef.current, assistantSetupRef.current)
          ) {
            onNotifyRef.current?.(`第 ${played.no} 局已自动计入总分`);
          }
        } catch {
          // ignore
        }
      });

      es.addEventListener('match_ingested', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as {
            ingest: MatchIngestPayload;
          };
          if (data.ingest) {
            setLiveTelemetry(null);
            setPendingIngests((prev) =>
              prev.some((x) => x.id === data.ingest.id)
                ? prev.map((x) => (x.id === data.ingest.id ? data.ingest : x))
                : [
                    ...prev.filter(
                      (x) =>
                        !(
                          data.ingest.gameId &&
                          x.gameId &&
                          x.gameId === data.ingest.gameId
                        )
                    ),
                    data.ingest,
                  ]
            );
            // 桌面助手已经把这局算进总分，或自己只是来看分的，就不用请他填
            const synced = syncedRoomRef.current ?? activeRoomRef.current;
            const autoScored =
              isScoredByDesktop(synced, nightBoardRef.current, assistantSetupRef.current) &&
              isNightGame(nightBoardRef.current, data.ingest.gameId);
            if (!autoScored && sessionRef.current?.role === 'editor') {
              onNotifyRef.current?.(
                `收到桌面助手推来的战绩（${data.ingest.queueName} · ${data.ingest.players.length}人），可在「记一局」一键填入！`
              );
            }
          }
        } catch {
          // ignore
        }
      });

      es.addEventListener('ingest_consumed', (ev) => {
        try {
          const data = JSON.parse((ev as MessageEvent).data) as { ingestId: string };
          setPendingIngests((prev) => prev.filter((x) => x.id !== data.ingestId));
        } catch {
          // ignore
        }
      });

      es.onerror = () => {
        if (statusRef.current !== 'offline' && statusRef.current !== 'conflict') {
          setStatusSynced('reconnecting');
        }
      };
    },
    [clientId, disconnect, setAssistantSetup, setNightBoard, setStatusSynced, updateSessionRefAndState]
  );

  const hostCurrentRoom = useCallback(
    async (options?: {
      room?: Room;
      pin?: string;
      customRoomCode?: string;
      baseUrl?: string;
      visibility?: TableVisibility;
      maxSeats?: number;
      hostNickname?: string;
    }) => {
      const mySeq = ++opSeqRef.current;
      const hadActiveSession = Boolean(sessionRef.current);
      const targetRoom = options?.room ?? activeRoomRef.current;
      const base = normalizeBaseUrl(
        options?.baseUrl !== undefined ? options.baseUrl : serverBaseUrl
      );
      if (!hadActiveSession) {
        setServerBaseUrl(base);
        setStatusSynced('connecting');
        setErrorMessage(null);
      }

      const res = await createRemoteRoom(base, {
        room: targetRoom,
        pin: options?.pin?.trim() || undefined,
        roomCode: options?.customRoomCode?.trim() || undefined,
        visibility: options?.visibility ?? 'private',
        hostNickname: (options?.hostNickname ?? nicknameRef.current).trim() || '桌长',
        maxSeats: options?.maxSeats,
      });
      if (mySeq !== opSeqRef.current) {
        return { ok: false as const, error: '操作已被新请求取代。' };
      }
      if (!res.ok) {
        if (res.networkError) {
          setServerOnline(false);
        } else {
          setServerOnline(true);
        }
        if (!hadActiveSession) {
          setStatusSynced('error');
          setErrorMessage(res.error);
        }
        return { ok: false as const, error: res.error };
      }

      clearPendingPushes();
      if (eventSourceRef.current) {
        eventSourceRef.current.close();
        eventSourceRef.current = null;
      }
      setServerBaseUrl(base);
      setServerOnline(true);
      const [net, downloads, release] = await Promise.all([
        fetchNetworkInfo(base),
        fetchDownloadsManifest(base),
        fetchReleaseManifest(base),
      ]);
      if (mySeq !== opSeqRef.current) {
        return { ok: false as const, error: '操作已被新请求取代。' };
      }
      lastReleaseCheckAtRef.current = Date.now();
      setNetworkInfo(net);
      setDownloadArtifacts(downloads);
      applyReleaseManifest(release, base);

      if (res.snapshot.hostToken) {
        saveHostToken(res.snapshot.roomCode, res.snapshot.hostToken);
      }
      lastSyncedRoomJsonRef.current = JSON.stringify(res.snapshot.room);
      syncedRoomRef.current = res.snapshot.room;
      activeRoomRef.current = res.snapshot.room;
      const nextSess: LiveSyncSessionInfo = {
        roomCode: res.snapshot.roomCode,
        localRoomId: res.snapshot.room.id,
        serverBaseUrl: base,
        role: 'editor',
        hasPin: res.snapshot.hasPin,
        pin: options?.pin?.trim() || '',
        hostToken: res.snapshot.hostToken || undefined,
        version: res.snapshot.version,
        visibility: res.snapshot.visibility ?? options?.visibility ?? 'private',
        status: res.snapshot.status ?? 'open',
        settledAt: res.snapshot.settledAt ?? null,
        hostNickname: res.snapshot.hostNickname ?? nicknameRef.current,
        maxSeats: res.snapshot.maxSeats ?? options?.maxSeats ?? 5,
      };
      sessionRef.current = nextSess;
      setSession(nextSess);
      onRoomUnavailableRef.current?.(null);
      setParticipants(res.snapshot.participants);
      setPendingIngests(res.snapshot.pendingIngests);
      setLiveTelemetry(res.snapshot.liveTelemetry ?? null);
      setAssistantSetup(res.snapshot.assistantSetup?.active ? res.snapshot.assistantSetup : null);
      setAssistantClient(res.snapshot.assistantClient ?? null);
      setNightBoard(res.snapshot.nightBoard);
      setLastSyncedAt(res.snapshot.updatedAt);
      setConflict(null);
      setErrorMessage(null);
      syncBrowserUrlWithSession(nextSess);
      recordRecentTable({
        roomCode: nextSess.roomCode,
        name: res.snapshot.room.name,
        role: 'editor',
        serverBaseUrl: base,
        status: nextSess.status ?? 'open',
        lastJoinedAt: new Date().toISOString(),
      });
      openSseStream(nextSess, { selectOnSnapshot: false });
      onNotifyRef.current?.(`云端开桌成功！房号 ${nextSess.roomCode}，发链接给各地队友即可上桌`);
      return { ok: true as const, roomCode: nextSess.roomCode };
    },
    [
      applyReleaseManifest,
      clearPendingPushes,
      openSseStream,
      recordRecentTable,
      serverBaseUrl,
      setAssistantSetup,
      setNightBoard,
      setStatusSynced,
    ]
  );

  const joinRoom = useCallback(
    async (options: {
      roomCode: string;
      role?: SyncRole;
      pin?: string;
      baseUrl?: string;
    }) => {
      const cleanCode = options.roomCode.trim().toUpperCase();
      if (!cleanCode) {
        return { ok: false as const, error: '请输入房间码。' };
      }
      const mySeq = ++opSeqRef.current;
      const hadActiveSession = Boolean(sessionRef.current);
      const base = normalizeBaseUrl(
        options.baseUrl !== undefined ? options.baseUrl : serverBaseUrl
      );
      if (!hadActiveSession) {
        setServerBaseUrl(base);
        setStatusSynced('connecting');
        setErrorMessage(null);
      }

      const res = await fetchRemoteRoom(base, cleanCode);
      if (mySeq !== opSeqRef.current) {
        return { ok: false as const, error: '操作已被新请求取代。' };
      }
      if (!res.ok) {
        if (res.networkError) {
          setServerOnline(false);
        } else {
          setServerOnline(true);
        }
        if (!hadActiveSession) {
          setStatusSynced('error');
          setErrorMessage(res.error);
        }
        return {
          ok: false as const,
          error: res.error,
          reason: isRoomGone(res) ? ('gone' as const) : ('unreachable' as const),
        };
      }

      clearPendingPushes();
      if (eventSourceRef.current) {
        eventSourceRef.current.close();
        eventSourceRef.current = null;
      }
      setServerBaseUrl(base);
      setServerOnline(true);
      const [net, downloads, release] = await Promise.all([
        fetchNetworkInfo(base),
        fetchDownloadsManifest(base),
        fetchReleaseManifest(base),
      ]);
      if (mySeq !== opSeqRef.current) {
        return { ok: false as const, error: '操作已被新请求取代。' };
      }
      lastReleaseCheckAtRef.current = Date.now();
      setNetworkInfo(net);
      setDownloadArtifacts(downloads);
      applyReleaseManifest(release, base);

      lastSyncedRoomJsonRef.current = JSON.stringify(res.snapshot.room);
      syncedRoomRef.current = res.snapshot.room;
      activeRoomRef.current = res.snapshot.room;
      onApplyRemoteRoomRef.current(res.snapshot.room, { select: true });

      const tableStatus: TableStatus = res.snapshot.status ?? 'open';
      const savedHostToken = loadHostToken(res.snapshot.roomCode);
      const nextSess: LiveSyncSessionInfo = {
        roomCode: res.snapshot.roomCode,
        localRoomId: res.snapshot.room.id,
        serverBaseUrl: base,
        role: options.role ?? 'editor',
        hasPin: res.snapshot.hasPin,
        pin: options.pin?.trim() || '',
        hostToken: savedHostToken || undefined,
        version: res.snapshot.version,
        visibility: res.snapshot.visibility ?? 'private',
        status: tableStatus,
        settledAt: res.snapshot.settledAt ?? null,
        hostNickname: res.snapshot.hostNickname ?? '',
        maxSeats: res.snapshot.maxSeats ?? Math.max(5, res.snapshot.room.players.length),
      };
      sessionRef.current = nextSess;
      setSession(nextSess);
      onRoomUnavailableRef.current?.(null);
      setParticipants(res.snapshot.participants);
      setPendingIngests(res.snapshot.pendingIngests);
      setLiveTelemetry(res.snapshot.liveTelemetry ?? null);
      setAssistantSetup(res.snapshot.assistantSetup?.active ? res.snapshot.assistantSetup : null);
      setAssistantClient(res.snapshot.assistantClient ?? null);
      setNightBoard(res.snapshot.nightBoard);
      setLastSyncedAt(res.snapshot.updatedAt);
      setConflict(null);
      setErrorMessage(null);
      syncBrowserUrlWithSession(nextSess);
      recordRecentTable({
        roomCode: nextSess.roomCode,
        name: res.snapshot.room.name,
        role: nextSess.role,
        serverBaseUrl: base,
        status: tableStatus,
        lastJoinedAt: new Date().toISOString(),
      });
      openSseStream(nextSess, { selectOnSnapshot: true });

      if (tableStatus === 'settled') {
        onNotifyRef.current?.(
          `已进入云端桌 ${nextSess.roomCode}（本桌已清分归档，可查看最终榜单与清分方案）`
        );
      } else if (nextSess.hasPin && nextSess.role === 'editor' && !nextSess.pin) {
        onNotifyRef.current?.(
          `已加入房间 ${nextSess.roomCode}（请在下方输入编辑口令 PIN 解锁协作）`
        );
      } else {
        onNotifyRef.current?.(
          `已加入云端桌 ${nextSess.roomCode}（${
            nextSess.role === 'viewer' ? '只读观战' : '协作同录'
          }）`
        );
      }
      return {
        ok: true as const,
        roomCode: nextSess.roomCode,
        status: tableStatus,
        role: nextSess.role,
        autoScored:
          nightBoardRef.current !== null &&
          isScoredByDesktop(
            res.snapshot.room,
            nightBoardRef.current,
            assistantSetupRef.current
          ),
      };
    },
    [
      applyReleaseManifest,
      clearPendingPushes,
      openSseStream,
      recordRecentTable,
      serverBaseUrl,
      setAssistantSetup,
      setNightBoard,
      setStatusSynced,
    ]
  );

  const joinSeat = useCallback(
    async (payload: {
      name: string;
      role?: 'player' | 'spectator';
      team10p?: Team10pSide;
      replacePlayerId?: string;
      pin?: string;
    }): Promise<{ ok: true; alreadySeated: boolean } | { ok: false; error: string }> => {
      const currentSess = sessionRef.current;
      if (!currentSess) return { ok: false, error: '当前未加入云端房间。' };
      const reqOpSeq = opSeqRef.current;
      const reqRoomCode = currentSess.roomCode;
      const effectivePin = payload.pin?.trim() || currentSess.pin || undefined;
      const res = await joinRemoteSeat(currentSess.serverBaseUrl, reqRoomCode, {
        ...payload,
        clientId,
        nickname: nicknameRef.current.trim() || payload.name.trim(),
        pin: effectivePin,
      });
      if (
        !isSyncOperationCurrent(
          reqOpSeq,
          opSeqRef.current,
          reqRoomCode,
          sessionRef.current
        )
      ) {
        return { ok: false, error: '房间已切换，请在新房间重新入座。' };
      }
      if (!res.ok) {
        setErrorMessage(res.error);
        onNotifyRef.current?.(`入座失败：${res.error}`);
        return { ok: false, error: res.error };
      }
      lastSyncedRoomJsonRef.current = JSON.stringify(res.room);
      syncedRoomRef.current = res.room;
      activeRoomRef.current = res.room;
      updateSessionRefAndState((prev) =>
        prev && prev.roomCode === currentSess.roomCode
          ? {
              ...prev,
              version: Math.max(prev.version, res.version),
              ...(effectivePin && !prev.pin ? { pin: effectivePin } : {}),
            }
          : prev
      );
      setLastSyncedAt(res.updatedAt);
      setErrorMessage(null);
      if (statusRef.current === 'error') {
        setStatusSynced('connected');
      }
      onApplyRemoteRoomRef.current(res.room);
      onNotifyRef.current?.(
        res.alreadySeated
          ? `「${res.player.name}」已在桌内座位上`
          : `已成功报名入座：「${res.player.name}」`
      );
      return { ok: true, alreadySeated: res.alreadySeated };
    },
    [clientId, setStatusSynced, updateSessionRefAndState]
  );

  const updateTableMeta = useCallback(
    async (patch: {
      status?: TableStatus;
      visibility?: TableVisibility;
      maxSeats?: number;
    }): Promise<{ ok: true } | { ok: false; error: string }> => {
      const currentSess = sessionRef.current;
      if (!currentSess) return { ok: false, error: '当前未加入云端房间。' };
      if (currentSess.hasPin && !currentSess.pin && !currentSess.hostToken) {
        const msg = '请先输入编辑口令 PIN 验证后再修改房间状态。';
        setErrorMessage(msg);
        onNotifyRef.current?.(`操作失败：${msg}`);
        return { ok: false, error: msg };
      }
      const reqOpSeq = opSeqRef.current;
      const reqRoomCode = currentSess.roomCode;
      const res = await updateRemoteTableMeta(
        currentSess.serverBaseUrl,
        reqRoomCode,
        {
          ...patch,
          pin: currentSess.pin || undefined,
          hostToken: currentSess.hostToken || undefined,
        }
      );
      if (
        !isSyncOperationCurrent(
          reqOpSeq,
          opSeqRef.current,
          reqRoomCode,
          sessionRef.current
        )
      ) {
        return { ok: false, error: '房间已切换，操作已取消。' };
      }
      if (!res.ok) {
        setErrorMessage(res.error);
        onNotifyRef.current?.(`操作失败：${res.error}`);
        return { ok: false, error: res.error };
      }
      const snap = res.snapshot;
      const nextStatus: TableStatus = snap.status ?? currentSess.status ?? 'open';
      updateSessionRefAndState((prev) =>
        prev && prev.roomCode === currentSess.roomCode
          ? {
              ...prev,
              version: Math.max(prev.version, snap.version),
              visibility: snap.visibility ?? prev.visibility,
              status: nextStatus,
              settledAt: snap.settledAt ?? null,
              maxSeats: snap.maxSeats ?? prev.maxSeats,
            }
          : prev
      );
      setLastSyncedAt(snap.updatedAt);
      setErrorMessage(null);
      recordRecentTable({
        roomCode: currentSess.roomCode,
        name: snap.room.name,
        role: currentSess.role,
        serverBaseUrl: currentSess.serverBaseUrl,
        status: nextStatus,
        lastJoinedAt: new Date().toISOString(),
      });
      if (patch.status === 'settled') {
        onNotifyRef.current?.('本桌已标记「清分归档」，当前已锁定为最终只读统计视图！');
      } else if (patch.status === 'open') {
        onNotifyRef.current?.('已重新开启本桌协作算分！');
      }
      return { ok: true };
    },
    [recordRecentTable, updateSessionRefAndState]
  );

  const executePush = useCallback(
    async (roomToPush: Room, force: boolean = false) => {
      if (pushInFlightRef.current && !force) {
        pendingRoomToPushRef.current = roomToPush;
        return;
      }

      let currentRoom: Room | null = roomToPush;
      let currentForce = force;
      const myPushId = ++pushRunIdRef.current;
      activePushIdRef.current = myPushId;
      pushInFlightRef.current = true;
      try {
        while (currentRoom) {
          const currentSess = sessionRef.current;
          if (!currentSess || currentSess.role !== 'editor') return;
          if (currentSess.status === 'settled') return;
          if (currentSess.hasPin && !currentSess.pin) return;
          if (currentRoom.id !== currentSess.localRoomId) return;

          const serialized = JSON.stringify(currentRoom);
          if (!currentForce && serialized === lastSyncedRoomJsonRef.current) {
            return;
          }

          const reqOpSeq = opSeqRef.current;
          const reqRoomCode = currentSess.roomCode;
          const reqLocalRoomId = currentSess.localRoomId;
          const result = await pushRemoteRoom(
            currentSess.serverBaseUrl,
            reqRoomCode,
            {
              room: currentRoom,
              baseVersion: currentSess.version,
              clientId,
              nickname: nicknameRef.current.trim() || '队友',
              pin: currentSess.pin || undefined,
              force: currentForce,
            }
          );

          // Drop stale response if user disconnected, switched rooms, or a newer force-push superseded this run.
          if (
            activePushIdRef.current !== myPushId ||
            !isSyncOperationCurrent(
              reqOpSeq,
              opSeqRef.current,
              reqRoomCode,
              sessionRef.current,
              reqLocalRoomId
            )
          ) {
            return;
          }

          if (result.ok) {
            lastSyncedRoomJsonRef.current = serialized;
            syncedRoomRef.current = currentRoom;
            updateSessionRefAndState((prev) =>
              prev && prev.roomCode === reqRoomCode
                ? { ...prev, version: result.version }
                : prev
            );
            setLastSyncedAt(result.updatedAt);
            setConflict(null);
            setErrorMessage(null);
            setStatusSynced('connected');

            const queued = pendingRoomToPushRef.current;
            pendingRoomToPushRef.current = null;
            if (queued && queued.id === reqLocalRoomId && JSON.stringify(queued) !== serialized) {
              currentRoom = queued;
              currentForce = false;
            } else {
              currentRoom = null;
            }
          } else if (result.kind === 'conflict') {
            pendingRoomToPushRef.current = null;
            setConflict(result.conflict);
            setStatusSynced('conflict');
            setErrorMessage(result.conflict.message);
            onNotifyRef.current?.(
              `同步版本冲突（服务器 v${result.conflict.latestVersion}），请点击顶部联机按钮处理！`
            );
            return;
          } else if (result.kind === 'locked') {
            pendingRoomToPushRef.current = null;
            updateSessionRefAndState((prev) =>
              prev && prev.roomCode === reqRoomCode
                ? { ...prev, status: 'settled' }
                : prev
            );
            setErrorMessage(result.error);
            onNotifyRef.current?.(result.error);
            return;
          } else if (result.kind === 'forbidden') {
            pendingRoomToPushRef.current = null;
            setStatusSynced('error');
            setErrorMessage(result.error);
            onNotifyRef.current?.(
              `同步被拒：${result.error}（请点击顶部联机按钮输入正确 PIN 口令）`
            );
            return;
          } else {
            pendingRoomToPushRef.current = null;
            setStatusSynced('error');
            setErrorMessage(result.error);
            onNotifyRef.current?.(`同步失败：${result.error}`);
            return;
          }
        }
      } finally {
        if (activePushIdRef.current === myPushId) {
          pushInFlightRef.current = false;
        }
      }
    },
    [clientId, setStatusSynced, updateSessionRefAndState]
  );

  // Automatically push local changes when connected as editor on an open synced room
  useEffect(() => {
    if (!session || session.role !== 'editor' || session.status === 'settled') return;
    if (session.hasPin && !session.pin) return;
    if (activeRoom.id !== session.localRoomId) return;
    if (status === 'conflict' || status === 'error') return;

    const serialized = JSON.stringify(activeRoom);
    if (serialized === lastSyncedRoomJsonRef.current) return;

    if (pushDebounceRef.current) {
      clearTimeout(pushDebounceRef.current);
    }
    pushDebounceRef.current = setTimeout(() => {
      void executePush(activeRoom, false);
    }, 150);

    return () => {
      if (pushDebounceRef.current) {
        clearTimeout(pushDebounceRef.current);
      }
    };
  }, [activeRoom, executePush, session, status]);

  const resolveConflictKeepRemote = useCallback(() => {
    if (!conflict || !sessionRef.current) return;
    lastSyncedRoomJsonRef.current = JSON.stringify(conflict.room);
    syncedRoomRef.current = conflict.room;
    activeRoomRef.current = conflict.room;
    updateSessionRefAndState((prev) =>
      prev ? { ...prev, version: conflict.latestVersion } : prev
    );
    onApplyRemoteRoomRef.current(conflict.room, { select: true });
    setConflict(null);
    setErrorMessage(null);
    setStatusSynced('connected');
    onNotifyRef.current?.('已拉取服务器最新版本并解除冲突');
  }, [conflict, setStatusSynced, updateSessionRefAndState]);

  const resolveConflictForceLocal = useCallback(async () => {
    if (!sessionRef.current) return;
    await executePush(activeRoom, true);
  }, [activeRoom, executePush]);

  const updateSessionPin = useCallback(
    (nextPin: string) => {
      updateSessionRefAndState((prev) =>
        prev ? { ...prev, pin: nextPin.trim() } : prev
      );
    },
    [updateSessionRefAndState]
  );

  const verifyAndSetSessionPin = useCallback(
    async (candidatePin: string): Promise<{ ok: boolean; error?: string }> => {
      const currentSess = sessionRef.current;
      if (!currentSess) return { ok: false, error: '当前未加入联机房间。' };
      const reqOpSeq = opSeqRef.current;
      const reqRoomCode = currentSess.roomCode;
      const reqLocalRoomId = currentSess.localRoomId;
      const cleanPin = candidatePin.trim();
      const check = await verifyRoomPin(
        currentSess.serverBaseUrl,
        reqRoomCode,
        cleanPin
      );
      if (
        !isSyncOperationCurrent(
          reqOpSeq,
          opSeqRef.current,
          reqRoomCode,
          sessionRef.current,
          reqLocalRoomId
        )
      ) {
        return { ok: false, error: '房间已切换，口令验证已取消。' };
      }
      if (!check.ok) {
        setErrorMessage(check.error);
        return { ok: false, error: check.error };
      }
      updateSessionRefAndState((prev) =>
        prev && prev.roomCode === reqRoomCode ? { ...prev, pin: cleanPin } : prev
      );
      setErrorMessage(null);
      if (statusRef.current === 'error') {
        setStatusSynced('connected');
      }
      const latestSess = sessionRef.current;
      if (
        latestSess &&
        latestSess.roomCode === reqRoomCode &&
        latestSess.role === 'editor' &&
        latestSess.status !== 'settled' &&
        activeRoomRef.current.id === latestSess.localRoomId &&
        JSON.stringify(activeRoomRef.current) !== lastSyncedRoomJsonRef.current
      ) {
        await executePush(activeRoomRef.current, false);
      }
      if (
        !isSyncOperationCurrent(
          reqOpSeq,
          opSeqRef.current,
          reqRoomCode,
          sessionRef.current,
          reqLocalRoomId
        )
      ) {
        return { ok: false, error: '房间已切换，口令验证已取消。' };
      }
      onNotifyRef.current?.('编辑口令验证通过，已恢复实时协作同步！');
      return { ok: true };
    },
    [executePush, setStatusSynced, updateSessionRefAndState]
  );

  const retryPushSync = useCallback(async () => {
    if (!sessionRef.current) return;
    setErrorMessage(null);
    setStatusSynced('connected');
    await executePush(activeRoomRef.current, false);
  }, [executePush, setStatusSynced]);

  const commitNickname = useCallback(() => {
    const currentSess = sessionRef.current;
    if (!currentSess) return;
    openSseStream(currentSess, { selectOnSnapshot: false });
  }, [openSseStream]);

  const switchSessionRole = useCallback(
    (nextRole: SyncRole) => {
      if (!sessionRef.current) return;
      const updated: LiveSyncSessionInfo = {
        ...sessionRef.current,
        role: nextRole,
      };
      sessionRef.current = updated;
      setSession(updated);
      syncBrowserUrlWithSession(updated);
      openSseStream(updated, { selectOnSnapshot: false });
    },
    [openSseStream]
  );

  const dismissPendingIngest = useCallback(async (ingestId: string) => {
    const refIdx = pendingIngestsRef.current.findIndex((x) => x.id === ingestId);
    let removedItem: MatchIngestPayload | null =
      refIdx >= 0 ? pendingIngestsRef.current[refIdx] : null;
    let removedIndex = refIdx;
    setPendingIngests((prev) => {
      const idx = prev.findIndex((x) => x.id === ingestId);
      if (idx >= 0) {
        removedItem = prev[idx];
        removedIndex = idx;
        return [...prev.slice(0, idx), ...prev.slice(idx + 1)];
      }
      return prev;
    });
    const currentSess = sessionRef.current;
    if (!currentSess) return;
    const reqOpSeq = opSeqRef.current;
    const targetCode = currentSess.roomCode;
    const res = await consumeRemoteIngest(
      currentSess.serverBaseUrl,
      targetCode,
      ingestId,
      currentSess.pin || undefined
    );
    if (res.ok || res.status === 404) return;
    const stillSame = isSyncOperationCurrent(
      reqOpSeq,
      opSeqRef.current,
      targetCode,
      sessionRef.current
    );
    if (!stillSame) return;
    if (removedItem) {
      const itemToRestore = removedItem;
      const idxToRestore = removedIndex;
      setPendingIngests((prev) =>
        restorePendingIngestAtIndex(prev, itemToRestore, idxToRestore)
      );
    }
    onNotifyRef.current?.(
      `处理待导入战绩失败：${res.error || '请检查编辑口令或网络连接'}`
    );
  }, []);

  const deleteCurrentRoom = useCallback(async (): Promise<
    { ok: true } | { ok: false; error: string }
  > => {
    const currentSess = sessionRef.current;
    if (!currentSess) return { ok: false, error: '当前未加入云端房间。' };
    const reqOpSeq = opSeqRef.current;
    const deletedCode = currentSess.roomCode;
    dissolvingRef.current = deletedCode;
    const res = await deleteRemoteRoom(
      currentSess.serverBaseUrl,
      deletedCode,
      currentSess.pin || undefined,
      currentSess.hostToken || undefined
    );
    dissolvingRef.current = null;
    const stillSame = isSyncOperationCurrent(
      reqOpSeq,
      opSeqRef.current,
      deletedCode,
      sessionRef.current
    );
    if (!res.ok) {
      if (stillSame) {
        setErrorMessage(res.error);
        onNotifyRef.current?.(`解散失败：${res.error}`);
      }
      return { ok: false, error: res.error };
    }
    removeHostToken(deletedCode);
    removeRecentTable(deletedCode);
    if (stillSame) {
      disconnect();
      onNotifyRef.current?.(`已解散云端房间 ${deletedCode}（本地数据副本仍保留）`);
    }
    return { ok: true };
  }, [disconnect, removeRecentTable]);

  // Auto-probe server & auto-join via URL query (?join=CODE&mode=view|edit&syncServer=...) on mount.
  // React 19 StrictMode safe: only marks initCompletedRef inside the timer callback so double-mount
  // cleanup does not cancel and permanently skip initial probe / auto-join.
  const initCompletedRef = useRef(false);
  useEffect(() => {
    if (typeof window === 'undefined' || initCompletedRef.current) return;
    let cancelled = false;
    const joinParams = parseJoinParamsFromSearch(window.location.search);
    const timer = setTimeout(() => {
      if (cancelled || initCompletedRef.current) return;
      initCompletedRef.current = true;
      if (joinParams) {
        void joinRoom({
          roomCode: joinParams.roomCode,
          role: joinParams.role,
          baseUrl: joinParams.syncServer,
        }).then((res) => {
          if (res.ok) {
            onAutoJoinSuccessRef.current?.({
              roomCode: res.roomCode,
              status: res.status,
              role: res.role,
              autoScored: res.autoScored,
            });
          } else if (res.reason) {
            onRoomUnavailableRef.current?.({
              roomCode: joinParams.roomCode,
              gone: res.reason === 'gone',
            });
          }
        });
      } else {
        void probeServer();
      }
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [joinRoom, probeServer]);

  // Re-open a dropped live stream and catch up on everything missed meanwhile
  const resumeSession = useCallback(() => {
    const curSess = sessionRef.current;
    if (!curSess || statusRef.current === 'conflict') return;

    // Re-open SSE stream if mobile OS / reverse proxy dropped it while backgrounded
    if (
      typeof EventSource !== 'undefined' &&
      (!eventSourceRef.current ||
        eventSourceRef.current.readyState === EventSource.CLOSED ||
        statusRef.current === 'reconnecting')
    ) {
      openSseStream(curSess, { selectOnSnapshot: false });
    }

    void fetchRemoteRoom(curSess.serverBaseUrl, curSess.roomCode).then((res) => {
      const latestSess = sessionRef.current;
      if (!latestSess || latestSess.roomCode !== curSess.roomCode) return;
      if (!res.ok) {
        if (isRoomGone(res)) {
          onRoomUnavailableRef.current?.({ roomCode: curSess.roomCode, gone: true });
          disconnect();
        }
        return;
      }
      // An open stream (readyState 1) has already sent a newer list than this answer, with us in it
      if (eventSourceRef.current?.readyState !== 1) setParticipants(res.snapshot.participants);
      setPendingIngests(res.snapshot.pendingIngests);
      setLiveTelemetry(res.snapshot.liveTelemetry ?? null);
      setAssistantSetup(res.snapshot.assistantSetup?.active ? res.snapshot.assistantSetup : null);
      setAssistantClient(res.snapshot.assistantClient ?? null);
      setNightBoard(res.snapshot.nightBoard);
      setLastSyncedAt(res.snapshot.updatedAt);

      const incomingJson = JSON.stringify(res.snapshot.room);
      const localJson = JSON.stringify(activeRoomRef.current);
      const localDirty =
        latestSess.role === 'editor' &&
        latestSess.status !== 'settled' &&
        activeRoomRef.current.id === latestSess.localRoomId &&
        localJson !== lastSyncedRoomJsonRef.current &&
        localJson !== incomingJson;

      if (res.snapshot.version > latestSess.version) {
        if (localDirty) {
          const conflictInfo: SyncConflictInfo = {
            latestVersion: res.snapshot.version,
            room: res.snapshot.room,
            updatedAt: res.snapshot.updatedAt,
            message: `重新连上后发现服务器已更新至 v${res.snapshot.version}，与本地未同步修改冲突，请在「联机面板」中选择保留方案。`,
          };
          setConflict(conflictInfo);
          setStatusSynced('conflict');
          setErrorMessage(conflictInfo.message);
          updateSessionRefAndState((prev) =>
            prev && prev.roomCode === res.snapshot.roomCode
              ? {
                  ...prev,
                  status: res.snapshot.status ?? prev.status,
                  settledAt: res.snapshot.settledAt ?? null,
                  visibility: res.snapshot.visibility ?? prev.visibility,
                }
              : prev
          );
          return;
        }
        lastSyncedRoomJsonRef.current = incomingJson;
        syncedRoomRef.current = res.snapshot.room;
        activeRoomRef.current = res.snapshot.room;
        updateSessionRefAndState((prev) =>
          prev && prev.roomCode === res.snapshot.roomCode
            ? {
                ...prev,
                version: res.snapshot.version,
                status: res.snapshot.status ?? prev.status,
                settledAt: res.snapshot.settledAt ?? null,
                visibility: res.snapshot.visibility ?? prev.visibility,
              }
            : prev
        );
        onApplyRemoteRoomRef.current(res.snapshot.room);
      } else {
        updateSessionRefAndState((prev) =>
          prev && prev.roomCode === res.snapshot.roomCode
            ? {
                ...prev,
                status: res.snapshot.status ?? prev.status,
                settledAt: res.snapshot.settledAt ?? null,
                visibility: res.snapshot.visibility ?? prev.visibility,
              }
            : prev
        );
      }
    });
  }, [disconnect, openSseStream, setAssistantSetup, setNightBoard, setStatusSynced, updateSessionRefAndState]);

  // Recover seamlessly when mobile screen unlocks or browser tab returns to foreground
  useEffect(() => {
    if (typeof document === 'undefined') return;
    const onVisibilityChange = () => {
      if (document.visibilityState !== 'visible') return;
      if (Date.now() - lastReleaseCheckAtRef.current >= 60_000) {
        void refreshReleaseInfo(sessionRef.current?.serverBaseUrl);
      }
      resumeSession();
    };
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => document.removeEventListener('visibilitychange', onVisibilityChange);
  }, [refreshReleaseInfo, resumeSession]);

  // One error answer (the server restarting behind its proxy) makes the browser give up on the stream
  // for good. Pages that simply stay open would keep showing old scores, so they try again themselves.
  useEffect(() => {
    if (status !== 'reconnecting') return;
    const timer = setInterval(() => {
      if (eventSourceRef.current?.readyState === EventSource.CLOSED) resumeSession();
    }, 4_000 + Math.random() * 3_000);
    return () => clearInterval(timer);
  }, [resumeSession, status]);

  // Periodically check for newly deployed web builds & desktop releases (every 5 minutes)
  useEffect(() => {
    if (typeof window === 'undefined') return;
    const timer = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
      void refreshReleaseInfo(sessionRef.current?.serverBaseUrl);
    }, 5 * 60_000);
    return () => clearInterval(timer);
  }, [refreshReleaseInfo]);

  // Auto-expire stale live telemetry on the client if the desktop assistant drops mid-game
  useEffect(() => {
    if (!liveTelemetry || !liveTelemetry.active) return;
    const parsedTs = Date.parse(liveTelemetry.updatedAt || '');
    const remainingMs = Number.isFinite(parsedTs)
      ? Math.max(5_000, 125_000 - (Date.now() - parsedTs))
      : 125_000;
    const timer = setTimeout(() => {
      setLiveTelemetry((cur) =>
        cur && cur.updatedAt === liveTelemetry.updatedAt ? null : cur
      );
    }, remainingMs);
    return () => clearTimeout(timer);
  }, [liveTelemetry]);

  // Hide the assistant's setup if it stops re-sending it (assistant closed); it re-sends every 45s.
  useEffect(() => {
    if (!assistantSetup) return;
    const remainingMs = computeClientExpiryDelayMs(assistantSetup.updatedAt, 5 * 60_000, 10_000);
    const timer = setTimeout(() => {
      setAssistantSetup((cur) =>
        cur && cur.updatedAt === assistantSetup.updatedAt ? null : cur
      );
    }, remainingMs);
    return () => clearTimeout(timer);
  }, [assistantSetup, setAssistantSetup]);

  // Clear stale desktop-assistant presence if the EXE disappears without sending disconnect (matches server 30m TTL).
  useEffect(() => {
    if (!assistantClient) return;
    const remainingMs = computeClientExpiryDelayMs(assistantClient.seenAt, 30 * 60_000 + 10_000, 10_000);
    const timer = setTimeout(() => {
      setAssistantClient((cur) =>
        cur && cur.seenAt === assistantClient.seenAt ? null : cur
      );
    }, remainingMs);
    return () => clearTimeout(timer);
  }, [assistantClient]);

  // Cleanup SSE on unmount
  useEffect(() => {
    return () => {
      if (pushDebounceRef.current) clearTimeout(pushDebounceRef.current);
      if (eventSourceRef.current) {
        eventSourceRef.current.close();
        eventSourceRef.current = null;
      }
    };
  }, []);

  const isActiveRoomSynced = Boolean(session && session.localRoomId === activeRoom.id);
  const isReadOnlyView = Boolean(isActiveRoomSynced && session?.role === 'viewer');
  const isTableSettled = Boolean(isActiveRoomSynced && session?.status === 'settled');
  const needsPinVerification = Boolean(
    isActiveRoomSynced &&
      session?.role === 'editor' &&
      session?.hasPin &&
      !session?.pin
  );

  return {
    clientId,
    nickname,
    setNickname,
    serverBaseUrl,
    setServerBaseUrl,
    serverOnline,
    serverHealth,
    networkInfo,
    recentTables,
    removeRecentTable,
    session,
    status,
    errorMessage,
    participants,
    pendingIngests,
    liveTelemetry,
    assistantSetup,
    assistantClient,
    nightBoard,
    downloadArtifacts,
    releaseInfo,
    webUpdateAvailable,
    refreshReleaseInfo,
    conflict,
    lastSyncedAt,
    isActiveRoomSynced,
    isReadOnlyView,
    isTableSettled,
    needsPinVerification,
    isEffectiveReadOnly: isReadOnlyView || isTableSettled || needsPinVerification,
    probeServer,
    hostCurrentRoom,
    joinRoom,
    joinSeat,
    updateTableMeta,
    deleteCurrentRoom,
    disconnect,
    resolveConflictKeepRemote,
    resolveConflictForceLocal,
    updateSessionPin,
    verifyAndSetSessionPin,
    retryPushSync,
    commitNickname,
    switchSessionRole,
    dismissPendingIngest,
  };
}
