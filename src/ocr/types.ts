import { BonusFineItem, MatchOutcome, RoundPlayerStats, Team10pSide } from '../engine/types';

export type OcrColumnOrder =
  | 'auto_smart'
  | 'gold_damage_taken'
  | 'damage_taken_gold'
  | 'damage_only';

export interface ParsedScoreboardRow {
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

export interface MappedPlayerImportRow {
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
