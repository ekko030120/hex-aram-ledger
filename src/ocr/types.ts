import { BonusFineItem, MatchOutcome, RoundPlayerStats, Team10pSide } from '../engine/types';
import type { AssistantGroupId } from '../sync/types';

/** Extra facts the desktop assistant (EXE) attaches to each pushed player. */
export interface AssistantRowInfo {
  /** Nickname the host uses for this player in the assistant (e.g. a streamer name). */
  displayName?: string;
  /** Group the assistant settled this player in: A/B/C/OUT (2+2+1, 2+2) or BLUE/RED (十人). */
  assistantGroup?: AssistantGroupId;
  /** Group multiplier (e.g. 2 for the 3F B-group solo player in 212). */
  assistantGroupMultiplier?: number;
  /** Personal factor in hundredths (115 = 1.15x). */
  assistantFactorPct?: number;
  /** In the game, but the host marked them as 路人 (not counted). */
  excluded?: boolean;
}

export type OcrColumnOrder =
  | 'auto_smart'
  | 'gold_damage_taken'
  | 'damage_taken_gold'
  | 'damage_only';

export interface ParsedScoreboardRow extends AssistantRowInfo {
  id: string;
  rawName: string;
  championName?: string;
  floor?: number;
  team10p?: Team10pSide;
  kills: number;
  deaths: number;
  assists: number;
  damage: number;
  damageTaken: number;
  gold: number;
  healing: number;
  pentakills: number;
  augments?: number[];
  confidence: 'high' | 'medium' | 'low';
  rawLine: string;
}

export interface DetectedAugmentViolation {
  rawName: string;
  augmentId: number;
  cnName: string;
}

export interface ParsedScoreboardResult {
  matchOutcome: MatchOutcome | null;
  rows: ParsedScoreboardRow[];
  detectedBannedAugments: DetectedAugmentViolation[];
  warnings: string[];
}

export interface MappedPlayerImportRow extends AssistantRowInfo {
  rowId: string;
  sourceName: string;
  championName?: string;
  floor?: number;
  targetPlayerId: string; // '' if ignored/unmapped
  matchScore: number; // 0..1 name similarity score
  kills: number;
  deaths: number;
  assists: number;
  damage: number;
  damageTaken: number;
  gold: number;
  healing: number;
  pentakills: number;
  team10p?: Team10pSide;
  augments?: number[];
}

export interface AutoEntryApplyResult {
  playerStats: RoundPlayerStats[];
  matchOutcome?: MatchOutcome;
  suggestedFines: BonusFineItem[];
  importedCount: number;
}
