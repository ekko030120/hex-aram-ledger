import React from 'react';
import {
  AlertTriangle,
  Download,
  Globe,
  Plus,
  Radio,
  Scale,
  Settings,
  Share2,
  Swords,
} from 'lucide-react';
import { Room } from '../engine/types';
import { resolveDesktopDownloadHref } from '../sync/releaseUtils';
import {
  DesktopReleaseInfo,
  DownloadArtifactInfo,
  SyncConnectionStatus,
  SyncRole,
} from '../sync/types';

export type AppTabKey =
  | 'lobby'
  | 'record'
  | 'ledger'
  | 'settings'
  | 'history'
  | 'rules';

interface HeaderBarProps {
  activeTab: AppTabKey;
  onTabChange: (tab: AppTabKey) => void;
  rooms: Room[];
  activeRoom: Room;
  onSelectRoom: (id: string) => void;
  /** Opens the lobby's 「开一桌」 form: the one place where tables are created. */
  onNewTable?: () => void;
  zeroSumOk: boolean;
  roundCount: number;
  /** Number of unconsumed post-game matches pushed from the desktop assistant. */
  pendingIngestCount?: number;
  liveSyncStatus?: SyncConnectionStatus;
  liveRoomCode?: string;
  liveOnlineCount?: number;
  liveRole?: SyncRole;
  liveTableSettled?: boolean;
  isViewingSyncedRoom?: boolean;
  /** 只看分的朋友、桌面助手自动算分的桌：换成更贴切的页签名 */
  tabLabels?: Partial<Record<AppTabKey, string>>;
  onOpenLiveSync?: () => void;
  downloadArtifacts?: DownloadArtifactInfo[];
  desktopRelease?: DesktopReleaseInfo | null;
  serverBaseUrl?: string;
}

const CORE_TABS: Array<{ key: AppTabKey; label: string; icon: React.ReactNode }> = [
  { key: 'lobby', label: '大厅', icon: <Globe className="w-3.5 h-3.5 shrink-0" aria-hidden="true" /> },
  { key: 'record', label: '记一局', icon: <Swords className="w-3.5 h-3.5 shrink-0" aria-hidden="true" /> },
  { key: 'ledger', label: '结算', icon: <Scale className="w-3.5 h-3.5 shrink-0" aria-hidden="true" /> },
  { key: 'settings', label: '设置', icon: <Settings className="w-3.5 h-3.5 shrink-0" aria-hidden="true" /> },
];

export const HeaderBar: React.FC<HeaderBarProps> = ({
  activeTab,
  onTabChange,
  rooms,
  activeRoom,
  onSelectRoom,
  onNewTable,
  zeroSumOk,
  roundCount,
  pendingIngestCount = 0,
  liveSyncStatus = 'offline',
  liveRoomCode,
  liveOnlineCount = 0,
  liveRole,
  liveTableSettled = false,
  isViewingSyncedRoom = true,
  tabLabels = {},
  onOpenLiveSync,
  downloadArtifacts = [],
  desktopRelease = null,
  serverBaseUrl = '',
}) => {
  const desktopExe = downloadArtifacts.find((f) =>
    f.filename.toLowerCase().endsWith('.exe')
  );
  const desktopVersion = desktopRelease?.version || desktopExe?.version || '';
  const desktopExeHref = resolveDesktopDownloadHref({
    desktopRelease,
    downloadArtifacts,
    baseUrl: serverBaseUrl,
  });
  const desktopSizeBytes = desktopRelease?.size || desktopExe?.size || 0;
  const desktopExeSizeMb = desktopSizeBytes > 0
    ? `${(desktopSizeBytes / (1024 * 1024)).toFixed(1)}MB`
    : null;

  const normalizedTab: AppTabKey =
    activeTab === 'history'
      ? 'ledger'
      : activeTab === 'rules'
      ? 'settings'
      : activeTab;

  return (
    <header className="sticky top-0 z-30 border-b border-white/[0.08] bg-[#0a0c10]/95 backdrop-blur-md">
      <div className="max-w-5xl mx-auto px-3.5 sm:px-5 py-2 flex flex-col lg:flex-row lg:items-center lg:justify-between gap-2">
        {/* Top Row (on desktop lg+: left brand, right actions with nav centered in between) */}
        <div className="flex flex-wrap items-center justify-between gap-2 lg:contents">
          <div className="flex items-center gap-2 min-w-0 lg:order-1 lg:shrink-0">
            <div className="w-7 h-7 rounded-lg bg-[#171b26] border border-[#d8b56c]/35 flex items-center justify-center shrink-0">
              <svg
                className="w-4 h-4"
                viewBox="0 0 24 24"
                fill="none"
                aria-hidden="true"
              >
                <path
                  d="M12 3L20 12L12 21L4 12L12 3Z"
                  stroke="#e5c886"
                  strokeWidth="1.8"
                  strokeLinejoin="round"
                />
                <path d="M12 8L16 12L12 16L8 12L12 8Z" fill="#d8b56c" />
              </svg>
            </div>
            <h1 className="text-sm sm:text-[15px] font-semibold tracking-tight text-[#f5efe0] truncate">
              海克斯牧场算分
            </h1>
            {!zeroSumOk && (
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-medium bg-rose-500/15 text-rose-300 border border-rose-400/35">
                <AlertTriangle className="w-3 h-3" aria-hidden="true" />
                积分需核对
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5 w-full sm:w-auto justify-between sm:justify-end lg:order-3 lg:shrink-0">
            <a
              href={desktopExeHref}
              download={desktopExe?.filename || 'HexAramAssistant.exe'}
              className="hidden sm:inline-flex items-center gap-1.5 px-2.5 min-h-[32px] rounded-lg text-xs font-semibold border border-[#d8b56c]/40 bg-[#d8b56c]/14 text-[#f5e3b3] hover:bg-[#d8b56c]/24 transition-colors"
              title={
                desktopExe || desktopRelease?.available
                  ? `下载 Windows 桌面助手${desktopVersion ? ` v${desktopVersion}` : ''} (${desktopExeSizeMb || '免安装'} · 内置自动更新)`
                  : '下载 Windows 桌面助手 (HexAramAssistant.exe)'
              }
            >
              <Download className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
              <span>Windows 桌面版</span>
              {desktopVersion ? (
                <span className="hidden md:inline lg:hidden xl:inline text-[11px] opacity-90 tabular-nums">
                  v{desktopVersion}
                </span>
              ) : desktopExeSizeMb ? (
                <span className="hidden md:inline lg:hidden xl:inline text-[11px] opacity-85 tabular-nums">
                  {desktopExeSizeMb}
                </span>
              ) : null}
            </a>

            {onOpenLiveSync && (
              <button
                type="button"
                onClick={onOpenLiveSync}
                className={`inline-flex items-center gap-1.5 px-2.5 min-h-[32px] rounded-lg text-xs font-medium border transition-colors cursor-pointer ${
                  liveRoomCode && liveSyncStatus === 'conflict'
                    ? 'bg-rose-500/15 border-rose-400/45 text-rose-200'
                    : liveRoomCode && !isViewingSyncedRoom
                    ? 'bg-[#d8b56c]/15 border-[#d8b56c]/40 text-[#f2dfb0]'
                    : liveRoomCode && liveSyncStatus === 'connected'
                    ? 'bg-emerald-500/12 border-emerald-400/35 text-emerald-200 hover:bg-emerald-500/20'
                    : liveRoomCode
                    ? 'bg-[#d8b56c]/15 border-[#d8b56c]/40 text-[#f2dfb0]'
                    : 'btn-ghost text-zinc-200'
                }`}
                title="分享这桌：链接 / 二维码"
              >
                {liveRoomCode ? (
                  <>
                    <Radio className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                    <span className="font-mono tracking-wider font-semibold" translate="no">
                      {liveRoomCode}
                    </span>
                    <span className="text-[11px] opacity-90 tabular-nums">
                      · {liveOnlineCount}人在线
                      {!isViewingSyncedRoom
                        ? ' (其他桌)'
                        : liveTableSettled
                        ? ' · 已归档'
                        : liveRole === 'viewer'
                        ? ' · 观战'
                        : ''}
                    </span>
                  </>
                ) : (
                  <>
                    <Share2 className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                    <span>分享</span>
                  </>
                )}
              </button>
            )}

            <div className="flex items-center gap-0.5 bg-[#12151d] border border-white/[0.1] rounded-lg pl-2 pr-0.5 min-h-[32px] focus-within:border-[#d8b56c]/55">
              <select
                aria-label="切换房间"
                value={activeRoom.id}
                onChange={(e) => onSelectRoom(e.target.value)}
                className="bg-transparent text-xs text-zinc-100 font-medium focus:outline-none max-w-[130px] sm:max-w-[160px] lg:max-w-[120px] xl:max-w-[155px] truncate cursor-pointer py-1"
              >
                {rooms.map((r) => (
                  <option key={r.id} value={r.id} className="bg-[#12151d] text-zinc-100">
                    {r.name} ({r.id === activeRoom.id ? roundCount : r.rounds.length}局)
                  </option>
                ))}
              </select>
              {onNewTable && (
                <button
                  type="button"
                  aria-label="开一桌"
                  onClick={onNewTable}
                  className="w-7 h-7 flex items-center justify-center rounded-md hover:bg-white/[0.08] text-[#e5c886] transition-colors cursor-pointer shrink-0"
                  title="开一桌（去大厅）"
                >
                  <Plus className="w-3.5 h-3.5" aria-hidden="true" />
                </button>
              )}
            </div>
          </div>
        </div>

        {/* 4 Core Navigation Tabs (single row on lg+, full-width grid on mobile) */}
        <nav
          aria-label="主导航"
          className="grid grid-cols-4 sm:flex items-center gap-1 w-full sm:w-auto lg:order-2"
        >
          {CORE_TABS.map((t) => {
            const isActive = normalizedTab === t.key;
            return (
              <button
                key={t.key}
                type="button"
                aria-current={isActive ? 'page' : undefined}
                onClick={() => onTabChange(t.key)}
                className={`flex items-center justify-center sm:justify-start gap-1 sm:gap-1.5 px-1 sm:px-3 min-h-[34px] rounded-lg text-xs sm:text-[13px] font-medium whitespace-nowrap transition-colors cursor-pointer ${
                  isActive
                    ? 'bg-[#d8b56c]/18 text-[#f5e3b3] border border-[#d8b56c]/35'
                    : 'text-zinc-300 hover:text-white hover:bg-white/[0.05] border border-transparent'
                }`}
              >
                {t.icon}
                <span>{tabLabels[t.key] ?? t.label}</span>
                {t.key === 'record' && pendingIngestCount > 0 && (
                  <span
                    className="px-1 sm:px-1.5 py-0.2 rounded-full text-[10px] font-bold bg-emerald-400 text-[#0b0d12] tabular-nums shrink-0"
                    title={`收到 ${pendingIngestCount} 局桌面助手推送战绩待填入`}
                  >
                    {pendingIngestCount}
                  </span>
                )}
                {t.key === 'ledger' && roundCount > 0 && (
                  <span className="px-1 sm:px-1.5 py-0.2 rounded-full text-[10px] bg-white/[0.1] text-zinc-200 tabular-nums shrink-0">
                    {roundCount}
                  </span>
                )}
              </button>
            );
          })}
        </nav>
      </div>
    </header>
  );
};
