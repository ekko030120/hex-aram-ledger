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
  /** Set by the desktop assistant: nickname the host uses for this player (e.g. streamer name). */
  displayName?: string;
  /** Set by the desktop assistant: group used for this round (A/B/C/OUT/BLUE/RED, none in 个人赛). */
  group?: AssistantGroupId;
  /** Group multiplier, e.g. 2 for the C-group solo player in 2+2+1. */
  groupMultiplier?: number;
  /** Personal factor in hundredths (115 = 1.15x). */
  factorPct?: number;
  /** In the game but not counted by the assistant (路人). */
  excluded?: boolean;
}

/** Desktop assistant modes: 2+2+1, 2+2 (with 场外把挂), 个人赛, 十人自定义. */
export type AssistantMode = '2+2+1' | '2+2' | 'solo' | 'custom10';
export type AssistantGroupId = 'A' | 'B' | 'C' | 'OUT' | 'BLUE' | 'RED';

export interface AssistantSetupPlayer {
  name: string;
  gameName?: string;
  tagLine?: string;
  profileIconId?: number;
  group?: AssistantGroupId;
  groupLabel?: string;
  floor?: number;
  multiplier: number;
  factorPct: number;
  isHost: boolean;
  excluded: boolean;
}

export interface AssistantSetupHook {
  playerA: string;
  playerB: string;
  ratioA: number;
  ratioB: number;
  ratioLabel: string;
  usePersonalFactor: boolean;
  singleRound?: boolean;
  active: boolean;
}

export type AssistantSoloPayout = 'grab_1' | 'head_tail' | 'winner_all' | 'keep_mid';

/** What the host currently picked in the desktop assistant, mirrored live to every viewer. */
export interface AssistantSetupPayload {
  active: boolean;
  mode: AssistantMode;
  modeLabel: string;
  ruleLabel?: string;
  soloPayout?: AssistantSoloPayout;
  formula: string;
  groupsLocked: boolean;
  floorOrdered?: boolean;
  rosterSource: string;
  /** 这个版本的助手打完一局会自己把总分推过来，网页不用逐局填入 */
  autoScore?: boolean;
  players: AssistantSetupPlayer[];
  hooks: AssistantSetupHook[];
  rev: number;
  senderName: string;
  updatedAt: string;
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
  version?: string;
  highlights?: string;
  notes?: string[];
  publishedAt?: string;
}

export interface WebReleaseInfo {
  buildId: string | null;
  updatedAt: string | null;
}

export interface DesktopReleaseInfo {
  available: boolean;
  version: string;
  filename: string;
  size: number;
  sha256: string;
  publishedAt: string;
  updatedAt: string;
  url: string;
  downloadUrl: string;
  sha256Url?: string;
  highlights?: string;
  notes: string[];
  releasePageUrl?: string;
  mirrors?: string[];
  minAutoUpdateVersion?: string;
}

export interface ReleaseNotice {
  id: string;
  level: 'info' | 'important';
  title: string;
  body: string;
  expiresAt?: string;
}

export interface ReleaseManifest {
  ok: boolean;
  serverTime: string;
  web: WebReleaseInfo;
  desktop: DesktopReleaseInfo;
  notice?: ReleaseNotice | null;
}

export interface AssistantClientInfo {
  version: string;
  isLegacy: boolean;
  outdated: boolean;
  latestVersion: string;
  senderName?: string;
  seenAt: string;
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
  /** Mode the desktop assistant settled this game with (absent for OCR / old assistants). */
  assistantMode?: AssistantMode;
  assistantModeLabel?: string;
  assistantSoloPayout?: AssistantSoloPayout;
  winnerLabels?: string[];
  consumed: boolean;
}

/**
 * 桌面助手算好的「今晚结果」。分值都以百分之一为单位（100 = 1），网页只负责显示，不再重算。
 */
export interface NightBoardPerson {
  name: string;
  games: number;
  wins: number;
  lasts: number;
  net: number;
  avgDamage: number;
  maxDamage: number;
}

export interface NightBoardTransfer {
  from: string;
  to: string;
  amount: number;
}

export interface NightBoardHook {
  a: string;
  b: string;
  winsA: number;
  winsB: number;
  draws: number;
  ratio: string;
}

export interface NightBoardGamePlayer {
  name: string;
  champion: string;
  group: AssistantGroupId | '';
  damage: number;
  /** 乘过系数 / 双倍之后的伤害，与原始伤害相同时省略 */
  score?: number;
  net: number;
  /** net 里来自单挑 / 把挂的部分 */
  hook?: number;
  win: boolean;
}

export interface NightBoardGame {
  no: number;
  gameId: string;
  time: string;
  durationSec: number;
  mode: AssistantMode;
  queueName: string;
  remake: boolean;
  winners: string[];
  note: string;
  players: NightBoardGamePlayer[];
}

export interface NightBoard {
  date: string;
  unit: string;
  ruleLabel?: string;
  rounds: number;
  remakes: number;
  lastGameAtMs: number;
  people: NightBoardPerson[];
  transfers: NightBoardTransfer[];
  hooks: NightBoardHook[];
  games: NightBoardGame[];
  text: string;
  senderName: string;
  updatedAt: string;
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
  nightBoard?: NightBoard | null;
  liveTelemetry?: LiveTelemetryPayload | null;
  assistantSetup?: AssistantSetupPayload | null;
  assistantClient?: AssistantClientInfo | null;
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
