import React, { useState } from 'react';
import { CheckCircle2, Lock, ShieldCheck, Unlock } from 'lucide-react';
import { TableStatus } from '../sync/types';

interface TableSealStripProps {
  liveRoomCode?: string;
  tableStatus?: TableStatus;
  canToggleTableSettled?: boolean;
  onToggleTableSettled?: (nextStatus: TableStatus) => Promise<void>;
}

/** 云端桌的「清分归档」条：散场后锁住结果，归档后也能重新打开。 */
export const TableSealStrip: React.FC<TableSealStripProps> = ({
  liveRoomCode,
  tableStatus,
  canToggleTableSettled = false,
  onToggleTableSettled,
}) => {
  const [settledBusy, setSettledBusy] = useState(false);
  if (!liveRoomCode || (tableStatus !== 'settled' && !canToggleTableSettled)) return null;
  return (
    <div
      className={`p-3.5 sm:p-4 rounded-2xl border flex flex-wrap items-center justify-between gap-3 text-xs ${
        tableStatus === 'settled'
          ? 'surface-hero text-[#f5efe0]'
          : 'surface-card border-emerald-400/25 text-zinc-200'
      }`}
    >
      <div className="flex flex-wrap items-center gap-2 font-medium">
        {tableStatus === 'settled' ? (
          <>
            <CheckCircle2 className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
            <span>云端桌 {liveRoomCode} 已清分归档，之后打的局不会更新进来</span>
          </>
        ) : (
          <>
            <ShieldCheck className="w-4 h-4 text-emerald-400" aria-hidden="true" />
            <span>云端桌 {liveRoomCode} · 散场清分后可点右侧归档锁定</span>
          </>
        )}
      </div>

      {canToggleTableSettled && onToggleTableSettled && (
        <button
          type="button"
          disabled={settledBusy}
          onClick={async () => {
            setSettledBusy(true);
            try {
              await onToggleTableSettled(tableStatus === 'settled' ? 'open' : 'settled');
            } finally {
              setSettledBusy(false);
            }
          }}
          className={`px-3.5 py-1.5 rounded-lg font-semibold flex items-center gap-1.5 cursor-pointer disabled:opacity-50 ${
            tableStatus === 'settled'
              ? 'btn-ghost border-[#d8b56c]/35 text-[#f2dfb0]'
              : 'btn-gold'
          }`}
        >
          {tableStatus === 'settled' ? (
            <>
              <Unlock className="w-3.5 h-3.5" aria-hidden="true" />
              {settledBusy ? '处理中…' : '重新开启算分'}
            </>
          ) : (
            <>
              <Lock className="w-3.5 h-3.5" aria-hidden="true" />
              {settledBusy ? '归档中…' : '清分归档'}
            </>
          )}
        </button>
      )}
    </div>
  );
};
