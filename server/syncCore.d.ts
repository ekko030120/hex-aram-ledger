import type http from 'node:http';
import type { NightBoard } from '../src/sync/types';

type NightBoardContent = Omit<NightBoard, 'updatedAt'>;

export interface SyncServerRateLimits {
  disabled?: boolean;
  createRoomPerHour?: number;
  writePerMin?: number;
  telemetryPerMin?: number;
  pinFailPer10Min?: number;
}

export interface SyncServerOptions {
  dataDir?: string | null;
  staticDir?: string | null;
  downloadsDir?: string | null;
  maxBodyBytes?: number;
  heartbeatMs?: number;
  deployMode?: 'cloud' | 'local';
  publicOrigin?: string | null;
  trustProxy?: boolean;
  maxRooms?: number;
  roomTtlMs?: number;
  settledRoomTtlMs?: number;
  maxSseClientsPerRoom?: number;
  maxTotalSseClients?: number;
  rateLimits?: SyncServerRateLimits;
  /** 另一台电脑接着算分之前，原来那台要安静多久（毫秒） */
  nightBoardHoldMs?: number;
}

export interface SyncServerInstance {
  server: http.Server;
  rooms: Map<string, unknown>;
  sweepExpiredRooms: (nowMs?: number) => number;
  closeAll: () => Promise<void>;
}

export function createSyncServer(options?: SyncServerOptions): SyncServerInstance;
export function normalizeRoomCode(raw: string): string;
export function isValidRoomCode(code: string): boolean;
export function generateRoomCode(existingSet?: Set<string>): string;
export function isPrivateOrLoopbackHost(host: string): boolean;
export function normalizePublicOrigin(raw?: string | null): string | null;
export function resolveRequestPublicOrigin(
  req: { headers?: Record<string, string | string[] | undefined> },
  configuredPublicOrigin?: string | null,
  trustProxy?: boolean
): string | null;
export function getClientIp(
  req: {
    headers?: Record<string, string | string[] | undefined>;
    socket?: { remoteAddress?: string };
  },
  trustProxy?: boolean
): string;
export function validateRoomPayload(room: unknown): { ok: true } | { ok: false; error: string };
export function validateMatchIngestPayload(raw: unknown): { ok: true; ingest: unknown } | { ok: false; error: string };
export function validateNightBoardPayload(raw: unknown, nowMs?: number):
  | { ok: true; source: string; cleared: boolean; takeOver: boolean; board: NightBoardContent }
  | { ok: false; error: string };
export function validateLiveTelemetryPayload(raw: unknown): { ok: true; telemetry: unknown } | { ok: false; error: string };
export function scoreLanInterface(name: string, address: string): number;
export function getLanIpv4Addresses(): Array<{ name: string; address: string }>;
export function parsePositiveInt(val: unknown, fallback: number, min?: number): number;
export function parseNonNegInt(val: unknown, fallback: number): number;
export function normalizeSemver(raw: unknown): string;
export function compareSemver(a: unknown, b: unknown): number;
export interface ReleaseNotice {
  id: string;
  level: 'info' | 'important';
  title: string;
  body: string;
  expiresAt?: string;
}
export function normalizeReleaseNotice(raw: unknown, nowMs?: number): ReleaseNotice | null;
