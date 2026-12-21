import { createInitialAppState } from '../engine/demoData';
import { parseAndValidateImportJson } from '../engine/export';
import {
  AppStateV1,
  MetricType,
  PersistentHook,
  Room,
  SettlementPayment,
} from '../engine/types';

export const STORAGE_KEY = 'hex_aram_ledger_state_v1';

export interface InitialStateLoadResult {
  state: AppStateV1;
  loadedFromStorage: boolean;
}

/**
 * Loads persisted state from storage if valid; otherwise constructs a fresh demo state
 * and reports `loadedFromStorage: false` so the store persists it once.
 */
export function loadInitialAppStateFromStorage(
  storage?: Pick<Storage, 'getItem'> | null
): InitialStateLoadResult {
  try {
    const raw = storage?.getItem(STORAGE_KEY);
    if (raw) {
      const parsed = parseAndValidateImportJson(raw);
      if (parsed.ok) {
        return { state: parsed.state, loadedFromStorage: true };
      }
    }
  } catch {
    // Fallback to demo state if localStorage is unavailable or corrupted
  }
  return {
    state: createInitialAppState(),
    loadedFromStorage: false,
  };
}

/**
 * Replaces an existing room with matching id (or appends it if new), optionally selecting it.
 * Used for incoming real-time sync updates from remote devices without clobbering other local rooms.
 */
export function upsertRoomInAppState(
  state: AppStateV1,
  incomingRoom: Room,
  options?: { select?: boolean }
): AppStateV1 {
  const exists = state.rooms.some((r) => r.id === incomingRoom.id);
  const nextRooms = exists
    ? state.rooms.map((r) => (r.id === incomingRoom.id ? incomingRoom : r))
    : [...state.rooms, incomingRoom];
  return {
    ...state,
    activeRoomId: options?.select ? incomingRoom.id : state.activeRoomId,
    rooms: nextRooms,
  };
}

/**
 * Merges a cross-tab `localStorage` update into the current tab's state while preserving
 * any room that this tab is actively syncing with the cloud SSE server (`cloudSyncedRoomId`).
 * Prevents out-of-band `storage` events from mutating a cloud-synced room without bumping
 * `session.version` (which otherwise triggers spurious HTTP 409 conflicts on auto-push).
 */
export function mergeCrossTabStatePreservingCloudRoom(
  prevState: AppStateV1,
  syncedState: AppStateV1,
  cloudSyncedRoomId?: string | null
): AppStateV1 {
  if (!cloudSyncedRoomId) return syncedState;
  const localCloudRoom = prevState.rooms.find((r) => r.id === cloudSyncedRoomId);
  if (!localCloudRoom) return syncedState;

  const hasRoomInIncoming = syncedState.rooms.some(
    (r) => r.id === cloudSyncedRoomId
  );
  const mergedRooms = hasRoomInIncoming
    ? syncedState.rooms.map((r) =>
        r.id === cloudSyncedRoomId ? localCloudRoom : r
      )
    : [...syncedState.rooms, localCloudRoom];

  return {
    ...syncedState,
    // Keep this tab anchored on its actively connected cloud table
    activeRoomId:
      prevState.activeRoomId === cloudSyncedRoomId
        ? cloudSyncedRoomId
        : syncedState.activeRoomId,
    rooms: mergedRooms,
  };
}

/**
 * Checks whether an active persistent hook already exists for the unordered player pair (A, B).
 */
export function hasActiveHookForPair(
  hooks: PersistentHook[],
  playerAId: string,
  playerBId: string
): boolean {
  return hooks.some(
    (h) =>
      h.active &&
      ((h.playerAId === playerAId && h.playerBId === playerBId) ||
        (h.playerAId === playerBId && h.playerBId === playerAId))
  );
}

function pairKey(a: string, b: string): string {
  return a < b ? `${a}\0${b}` : `${b}\0${a}`;
}

/**
 * Applies mid-game checkout payments to a room.
 * When `deactivatePlayerId` is provided, marks that player inactive (`active: false`)
 * AND pauses any active persistent hooks involving that player while preserving
 * the hook definitions and historical H2H records.
 */
export function applyCheckoutPaymentsToRoom(
  room: Room,
  payments: SettlementPayment[],
  deactivatePlayerId?: string
): Room {
  return {
    ...room,
    settlementPayments: [...room.settlementPayments, ...payments],
    players: deactivatePlayerId
      ? room.players.map((p) =>
          p.id === deactivatePlayerId ? { ...p, active: false } : p
        )
      : room.players,
    persistentHooks: deactivatePlayerId
      ? room.persistentHooks.map((h) =>
          h.active &&
          (h.playerAId === deactivatePlayerId ||
            h.playerBId === deactivatePlayerId)
            ? { ...h, active: false }
            : h
        )
      : room.persistentHooks,
  };
}

export interface BuildBatchHooksOptions {
  stakeCents: number;
  metric: MetricType | 'inherit';
  note?: string;
  scoreRatioA?: number;
  scoreRatioB?: number;
  payoutRatioA?: number;
  payoutRatioB?: number;
  ignoreHandicap?: boolean;
  now?: string;
  idPrefix?: string;
}

export interface BuildBatchHooksResult {
  created: PersistentHook[];
  skippedOpponentIds: string[];
  eligibleOpponentIds: string[];
}

/**
 * Builds persistent hooks binding `challengerId` against all other active on-table players
 * (`role === 'player' && active`), skipping unordered pairs that already have an active hook.
 */
export function buildBatchHooksForChallenger(
  room: Pick<Room, 'players' | 'persistentHooks'>,
  challengerId: string,
  options: BuildBatchHooksOptions
): BuildBatchHooksResult {
  const challenger = room.players.find((p) => p.id === challengerId);
  if (!challenger || challenger.role !== 'player' || !challenger.active) {
    return {
      created: [],
      skippedOpponentIds: [],
      eligibleOpponentIds: [],
    };
  }

  const eligibleOpponents = room.players
    .filter((p) => p.role === 'player' && p.active && p.id !== challengerId)
    .sort((a, b) => a.seat - b.seat);

  const safeStakeCents = Number.isFinite(options.stakeCents)
    ? Math.max(1, Math.round(options.stakeCents))
    : 1;
  const now = options.now ?? new Date().toISOString();
  const idPrefix = options.idPrefix ?? `hook_${Date.now()}`;
  const trimmedNote = options.note?.trim() || undefined;

  const created: PersistentHook[] = [];
  const skippedOpponentIds: string[] = [];

  eligibleOpponents.forEach((opp, idx) => {
    if (hasActiveHookForPair(room.persistentHooks, challengerId, opp.id)) {
      skippedOpponentIds.push(opp.id);
      return;
    }
    created.push({
      id: `${idPrefix}_${idx}_${Math.random().toString(36).slice(2, 6)}`,
      playerAId: challengerId,
      playerBId: opp.id,
      stakeCents: safeStakeCents,
      metric: options.metric,
      active: true,
      createdAt: now,
      note: trimmedNote,
      ...(options.scoreRatioA ? { scoreRatioA: options.scoreRatioA } : {}),
      ...(options.scoreRatioB ? { scoreRatioB: options.scoreRatioB } : {}),
      ...(options.payoutRatioA ? { payoutRatioA: options.payoutRatioA } : {}),
      ...(options.payoutRatioB ? { payoutRatioB: options.payoutRatioB } : {}),
      ...(options.ignoreHandicap ? { ignoreHandicap: true } : {}),
    });
  });

  return {
    created,
    skippedOpponentIds,
    eligibleOpponentIds: eligibleOpponents.map((p) => p.id),
  };
}

/**
 * Appends incoming persistent hooks while skipping self-hooks and any incoming active hook
 * whose unordered player pair already has an active hook in `existingHooks` or earlier in `incomingHooks`.
 */
export function appendPersistentHooksDeduplicated(
  existingHooks: PersistentHook[],
  incomingHooks: PersistentHook[]
): PersistentHook[] {
  const activePairs = new Set<string>();
  for (const h of existingHooks) {
    if (h.active) {
      activePairs.add(pairKey(h.playerAId, h.playerBId));
    }
  }

  const accepted: PersistentHook[] = [];
  for (const h of incomingHooks) {
    if (!h.playerAId || !h.playerBId || h.playerAId === h.playerBId) {
      continue;
    }
    if (h.active) {
      const key = pairKey(h.playerAId, h.playerBId);
      if (activePairs.has(key)) {
        continue;
      }
      activePairs.add(key);
    }
    accepted.push(h);
  }

  return accepted.length > 0
    ? [...existingHooks, ...accepted]
    : existingHooks;
}

/**
 * Applies a patch to an existing persistent hook while enforcing the invariant that
 * at most one active persistent hook can exist for any unordered player pair (A, B)
 * and no hook can target the same player on both sides.
 */
export function applyPersistentHookPatch(
  hooks: PersistentHook[],
  hookId: string,
  patch: Partial<PersistentHook>
): PersistentHook[] {
  const target = hooks.find((h) => h.id === hookId);
  if (!target) return hooks;
  const next: PersistentHook = { ...target, ...patch };
  if (!next.playerAId || !next.playerBId || next.playerAId === next.playerBId) {
    return hooks;
  }
  if (next.active) {
    const targetPair = pairKey(next.playerAId, next.playerBId);
    const hasConflictingActive = hooks.some(
      (h) =>
        h.id !== hookId &&
        h.active &&
        pairKey(h.playerAId, h.playerBId) === targetPair
    );
    if (hasConflictingActive) {
      return hooks;
    }
  }
  return hooks.map((h) => (h.id === hookId ? next : h));
}

/**
 * Validates a cross-tab `StorageEvent` and returns the parsed `AppStateV1` if applicable.
 */
export function parseCrossTabStorageEvent(
  event: Pick<StorageEvent, 'key' | 'newValue' | 'storageArea'>,
  expectedKey: string = STORAGE_KEY,
  expectedStorageArea?: Storage | null
): AppStateV1 | null {
  if (
    expectedStorageArea &&
    event.storageArea &&
    event.storageArea !== expectedStorageArea
  ) {
    return null;
  }
  if (event.key !== expectedKey || !event.newValue) {
    return null;
  }
  const parsed = parseAndValidateImportJson(event.newValue);
  return parsed.ok ? parsed.state : null;
}

/**
 * Subscribes to cross-tab `storage` events on `win` and invokes `onSync`
 * whenever a valid state payload is written to `storageKey`.
 */
export function subscribeToCrossTabSync(
  win: Pick<Window, 'addEventListener' | 'removeEventListener'> & {
    localStorage?: Storage;
  },
  onSync: (nextState: AppStateV1) => void,
  storageKey: string = STORAGE_KEY
): () => void {
  const handleStorage = (event: Event) => {
    const storageEvent = event as StorageEvent;
    const synced = parseCrossTabStorageEvent(
      storageEvent,
      storageKey,
      win.localStorage
    );
    if (synced) {
      onSync(synced);
    }
  };
  win.addEventListener('storage', handleStorage);
  return () => {
    win.removeEventListener('storage', handleStorage);
  };
}
