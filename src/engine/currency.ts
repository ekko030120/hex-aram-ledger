import { AMOUNT_SCALE, DisplayCurrencyMode, RanchUnit, UnitPreset } from './types';

export function toCents(amount: number): number {
  if (!Number.isFinite(amount)) return 0;
  return Math.round(amount * AMOUNT_SCALE);
}

export function fromCents(cents: number): number {
  if (!Number.isFinite(cents)) return 0;
  return Math.round(cents) / AMOUNT_SCALE;
}

export function formatNumeric(
  cents: number,
  options?: { showSign?: boolean; suffix?: string }
): string {
  const safe = Number.isFinite(cents) ? Math.round(cents) : 0;
  const sign = safe < 0 ? '-' : safe > 0 && options?.showSign ? '+' : '';
  const abs = Math.abs(safe);
  const whole = Math.floor(abs / AMOUNT_SCALE);
  const frac = abs % AMOUNT_SCALE;
  const wholeStr = whole.toLocaleString('en-US');
  const numStr =
    frac === 0 ? wholeStr : `${wholeStr}.${frac.toString().padStart(2, '0')}`;
  const suffix = options?.suffix ? ` ${options.suffix}` : '';
  return `${sign}${numStr}${suffix}`;
}

export interface RanchDecomposition {
  sign: -1 | 0 | 1;
  parts: Array<{ unit: RanchUnit; count: number }>;
  remainderCents: number;
}

export function decomposeRanch(cents: number, preset: UnitPreset): RanchDecomposition {
  const safe = Number.isFinite(cents) ? Math.round(cents) : 0;
  if (safe === 0) {
    return { sign: 0, parts: [], remainderCents: 0 };
  }
  const sign: -1 | 1 = safe < 0 ? -1 : 1;
  let remaining = Math.abs(safe);

  const sortedUnits = [...preset.units]
    .filter((u) => Number.isFinite(u.valueCents) && u.valueCents > 0)
    .sort((a, b) => b.valueCents - a.valueCents);

  const parts: Array<{ unit: RanchUnit; count: number }> = [];
  for (const unit of sortedUnits) {
    const unitVal = Math.round(unit.valueCents);
    if (unitVal <= 0) continue;
    const count = Math.floor(remaining / unitVal);
    if (count > 0) {
      parts.push({ unit, count });
      remaining -= count * unitVal;
    }
  }

  return {
    sign,
    parts,
    remainderCents: remaining,
  };
}

export function formatRanch(
  cents: number,
  preset: UnitPreset,
  options?: { showSign?: boolean; withEmoji?: boolean }
): string {
  const safe = Number.isFinite(cents) ? Math.round(cents) : 0;
  if (safe === 0) return '0';

  const decomp = decomposeRanch(safe, preset);
  const prefix =
    decomp.sign < 0 ? '-' : options?.showSign && decomp.sign > 0 ? '+' : '';
  const withEmoji = options?.withEmoji ?? true;

  const tokens: string[] = decomp.parts.map((p) =>
    withEmoji ? `${p.count}${p.unit.emoji}${p.unit.name}` : `${p.count}${p.unit.name}`
  );

  if (decomp.remainderCents > 0) {
    const remStr = formatNumeric(decomp.remainderCents);
    const baseLabel = preset.baseUnitName ? preset.baseUnitName : '';
    tokens.push(`${remStr}${baseLabel}`);
  }

  return `${prefix}${tokens.join(' ')}`;
}

export function formatAmount(
  cents: number,
  preset: UnitPreset,
  mode: DisplayCurrencyMode,
  options?: { showSign?: boolean; withEmoji?: boolean }
): string {
  const safe = Number.isFinite(cents) ? Math.round(cents) : 0;
  if (safe === 0) return '0';

  if (mode === 'numeric') {
    return formatNumeric(safe, { showSign: options?.showSign });
  }
  if (mode === 'ranch') {
    return formatRanch(safe, preset, options);
  }
  // dual display
  const ranch = formatRanch(safe, preset, options);
  const num = formatNumeric(safe, { showSign: options?.showSign });
  return `${ranch} (${num})`;
}

/**
 * Deterministic Mulberry32 PRNG for reproducible virtual lucky red packets.
 */
export function createSeededRng(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * Splits an integer cent amount evenly across `count` buckets.
 * Exact zero-sum: sum(result) === Math.max(0, Math.round(totalCents)).
 * Remainder cents (+1 each) are given to the first `rem` buckets.
 */
export function splitEvenCents(totalCents: number, count: number): number[] {
  if (count <= 0) return [];
  const total = Math.max(0, Math.round(totalCents));
  const base = Math.floor(total / count);
  const rem = total - base * count;
  const result: number[] = [];
  for (let i = 0; i < count; i++) {
    result.push(base + (i < rem ? 1 : 0));
  }
  return result;
}

/**
 * Virtual lucky red packet split using the Double-Mean Algorithm (二倍均值法).
 * Strictly operates in integer cents and ALWAYS guarantees exact sum === totalCents.
 */
export function splitLuckyRedPacketCents(
  totalCents: number,
  count: number,
  rng: () => number = Math.random
): number[] {
  if (count <= 0) return [];
  const total = Math.max(0, Math.round(totalCents));
  if (count === 1) return [total];
  if (total === 0) return Array(count).fill(0);

  // Edge case: total cents < recipient count (e.g., 2 cents among 4 people)
  if (total < count) {
    const shares = Array<number>(count).fill(0);
    const indices = Array.from({ length: count }, (_, i) => i);
    for (let i = indices.length - 1; i > 0; i--) {
      const j = Math.floor(rng() * (i + 1));
      [indices[i], indices[j]] = [indices[j], indices[i]];
    }
    for (let k = 0; k < total; k++) {
      shares[indices[k]] = 1;
    }
    return shares;
  }

  const shares: number[] = [];
  let remaining = total;
  for (let i = 0; i < count - 1; i++) {
    const leftCount = count - i;
    const minShare = 1;
    const maxSafe = remaining - (leftCount - 1) * minShare;
    const doubleMean = Math.floor((remaining * 2) / leftCount);
    const upper = Math.max(minShare, Math.min(maxSafe, doubleMean));
    const span = upper - minShare + 1;
    const picked = minShare + Math.floor(rng() * span);
    shares.push(picked);
    remaining -= picked;
  }
  shares.push(remaining);

  // Shuffle so the last person doesn't have a systematically different variance profile
  for (let i = shares.length - 1; i > 0; i--) {
    const j = Math.floor(rng() * (i + 1));
    [shares[i], shares[j]] = [shares[j], shares[i]];
  }

  return shares;
}
