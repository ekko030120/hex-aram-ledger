import { MainMode, MatchOutcome, Player, Room, Team10pSide } from '../engine/types';

export type SyncRole = 'editor' | 'viewer';

export type TableVisibility = 'private' | 'public';

export type TableStatus = 'open' | 'settled';

export type SyncConnectionStatus =
  | 'offline'
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'conflict'
  | 'error';

export interface SyncParticipant {
  clientId: string;
  nickname: string;
  role: SyncRole;
  connectedAt: string;
}

export interface IngestBannedAugment {
  summonerName: string;
  augmentId: number;
  cnName: string;
}

export interface MatchIngestPlayer {
  summonerName: string;
  championName?: string;
  championId?: number;
  floor?: number;
  team10p?: Team10pSide;
  damage: number;
  damageTaken: number;
  gold: number;
  kills: number;
  deaths: number;
  assists: number;
  healing: number;
  pentakills: number;
  augments?: number[];
}

export interface LiveTelemetryPlayer {
  summonerName: string;
  championName?: string;
  team10p?: Team10pSide;
  floor?: number;
  level: number;
  kills: number;
  deaths: number;
  assists: number;
  cs: number;
  itemGold: number;
  isDead: boolean;
  respawnTimerSec: number;
  pentakills: number;
  damageDealtToChampions?: number;
}

export interface LiveTelemetryEvent {
  eventName: string;
  eventTimeSec: number;
  killerName?: string;
  victimName?: string;
  killStreak?: number;
  summary: string;
}

export interface LiveTelemetryPayload {
  active: boolean;
  phase: string;
  source: 'liveclient' | 'lcu' | 'demo';
  gameMode: string;
  mapName: string;
  gameTimeSec: number;
  isDemo?: boolean;
  damageAvailable: boolean;
  activePlayerName?: string;
  senderName?: string;
  updatedAt: string;
  players: LiveTelemetryPlayer[];
  recentEvents: LiveTelemetryEvent[];
}

export interface DownloadArtifactInfo {
  filename: string;
  size: number;
  sha256: string;
  updatedAt: string;
  url: string;
}

export interface MatchIngestPayload {
  id: string;
  source: 'lcu' | 'ocr' | 'manual';
  gameId: string;
  queueName: string;
  gameDurationSec: number;
  matchOutcome: MatchOutcome;
  createdAt: string;
  players: MatchIngestPlayer[];
  bannedAugmentsDetected: IngestBannedAugment[];
  consumed: boolean;
}

export interface RemoteRoomSnapshot {
  roomCode: string;
  version: number;
  hasPin: boolean;
  hostToken?: string;
  visibility?: TableVisibility;
  status?: TableStatus;
  settledAt?: string | null;
  hostNickname?: string;
  maxSeats?: number;
  createdAt: string;
  updatedAt: string;
  room: Room;
  participants: SyncParticipant[];
  pendingIngests: MatchIngestPayload[];
  liveTelemetry?: LiveTelemetryPayload | null;
}

export interface LobbyTableSummary {
  roomCode: string;
  name: string;
  hostNickname: string;
  status: TableStatus;
  settledAt: string | null;
  visibility: TableVisibility;
  hasPin: boolean;
  playerCount: number;
  totalPlayers: number;
  maxSeats: number;
  roundCount: number;
  validRounds: number;
  onlineCount: number;
  unitLabel: string;
  mainMode: MainMode | string;
  createdAt: string;
  updatedAt: string;
}

export interface LobbyStats {
  totalRooms: number;
  openRooms: number;
  settledRooms: number;
  publicRooms: number;
  onlineClients: number;
}

export interface LobbyTablesResponse {
  tables: LobbyTableSummary[];
  stats: LobbyStats;
}

export interface RecentCloudTable {
  roomCode: string;
  name: string;
  role: SyncRole;
  serverBaseUrl: string;
  status: TableStatus;
  lastJoinedAt: string;
}

export interface JoinSeatResult {
  ok: true;
  alreadySeated: boolean;
  player: Player;
  version: number;
  updatedAt: string;
  room: Room;
}

export interface SyncServerHealth {
  ok: boolean;
  mode?: 'cloud' | 'local';
  publicOrigin?: string | null;
  activeRooms: number;
  openRooms?: number;
  settledRooms?: number;
  publicRooms?: number;
  sseClients: number;
  maxRooms?: number;
  uptimeSec: number;
}

export interface SyncNetworkInfo {
  mode?: 'cloud' | 'local';
  publicOrigin?: string | null;
  port: number;
  hostname: string;
  lanAddresses: Array<{ name: string; address: string }>;
  suggestedOrigins: string[];
}

export interface SyncConflictInfo {
  latestVersion: number;
  room: Room;
  updatedAt: string;
  message: string;
}
