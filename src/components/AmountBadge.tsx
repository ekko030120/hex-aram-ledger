import React from 'react';
import { formatAmount } from '../engine/currency';
import { DisplayCurrencyMode, UnitPreset } from '../engine/types';

interface AmountBadgeProps {
  cents: number;
  preset: UnitPreset;
  displayMode: DisplayCurrencyMode;
  showSign?: boolean;
  withEmoji?: boolean;
  className?: string;
}

export const AmountBadge: React.FC<AmountBadgeProps> = ({
  cents,
  preset,
  displayMode,
  showSign = true,
  withEmoji = false,
  className = '',
}) => {
  const safe = Math.round(cents);
  const colorClass =
    safe > 0
      ? 'text-emerald-400'
      : safe < 0
      ? 'text-rose-400'
      : 'text-zinc-500';

  return (
    <span className={`tabular-nums font-semibold ${colorClass} ${className}`}>
      {formatAmount(safe, preset, displayMode, { showSign, withEmoji })}
    </span>
  );
};
