import React, { useEffect, useState } from 'react';
import {
  AlertTriangle,
  Download,
  Globe,
  Plus,
  Radio,
  Scale,
  Settings,
  Swords,
} from 'lucide-react';
import {
  DEFAULT_UNIT_PRESETS,
  DisplayCurrencyMode,
  HouseRuleProfile,
  Room,
} from '../engine/types';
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
  | 'toolkit'
  | 'rules';

interface HeaderBarProps {
  activeTab: AppTabKey;
  onTabChange: (tab: AppTabKey) => void;
  rooms: Room[];
  activeRoom: Room;
  onSelectRoom: (id: string) => void;
  onCreateRoom: (name: string, presetId: string) => void;
  houseRuleProfiles?: HouseRuleProfile[];
  defaultHouseRuleProfileId?: string;
  onCreateRoomFromProfile?: (name: string, profileId: string) => void;
  displayMode: DisplayCurrencyMode;
  onDisplayModeChange: (mode: DisplayCurrencyMode) => void;
  zeroSumOk: boolean;
  roundCount: number;
  liveSyncStatus?: SyncConnectionStatus;
  liveRoomCode?: string;
  liveOnlineCount?: number;
  liveRole?: SyncRole;
  liveTableSettled?: boolean;
  isViewingSyncedRoom?: boolean;
  onOpenLiveSync?: () => void;
  downloadArtifacts?: DownloadArtifactInfo[];
  desktopRelease?: DesktopReleaseInfo | null;
}

const CORE_TABS: Array<{ key: AppTabKey; label: string; icon: React.ReactNode }> = [
  { key: 'lobby', label: '大厅', icon: <Globe className="w-3.5 h-3.5" aria-hidden="true" /> },
  { key: 'record', label: '记一局', icon: <Swords className="w-3.5 h-3.5" aria-hidden="true" /> },
  { key: 'ledger', label: '结算', icon: <Scale className="w-3.5 h-3.5" aria-hidden="true" /> },
  { key: 'settings', label: '设置', icon: <Settings className="w-3.5 h-3.5" aria-hidden="true" /> },
];

export const HeaderBar: React.FC<HeaderBarProps> = ({
  activeTab,
  onTabChange,
  rooms,
  activeRoom,
  onSelectRoom,
  onCreateRoom,
  houseRuleProfiles,
  defaultHouseRuleProfileId,
  onCreateRoomFromProfile,
  displayMode,
  onDisplayModeChange,
  zeroSumOk,
  roundCount,
  liveSyncStatus = 'offline',
  liveRoomCode,
  liveOnlineCount = 0,
  liveRole,
  liveTableSettled = false,
  isViewingSyncedRoom = true,
  onOpenLiveSync,
  downloadArtifacts = [],
  desktopRelease = null,
}) => {
  const desktopExe = downloadArtifacts.find((f) =>
    f.filename.toLowerCase().endsWith('.exe')
  );
  const desktopVersion = desktopRelease?.version || desktopExe?.version || '';
  const desktopExeHref = desktopRelease?.available && desktopRelease.downloadUrl
    ? desktopRelease.downloadUrl
    : desktopExe
    ? `${desktopExe.url}${desktopExe.sha256 ? `?v=${desktopExe.sha256.slice(0, 12)}` : ''}`
    : '/downloads/HexAramAssistant.exe';
  const desktopSizeBytes = desktopRelease?.size || desktopExe?.size || 0;
  const desktopExeSizeMb = desktopSizeBytes > 0
    ? `${(desktopSizeBytes / (1024 * 1024)).toFixed(1)}MB`
    : null;
  const [showNewRoom, setShowNewRoom] = useState(false);
  const [newRoomName, setNewRoomName] = useState('');
  const [selectedTemplateKey, setSelectedTemplateKey] = useState<string>('');

  const defaultTemplateKey =
    houseRuleProfiles && houseRuleProfiles.length > 0 && onCreateRoomFromProfile
      ? `profile:${defaultHouseRuleProfileId || houseRuleProfiles[0].id}`
      : 'unit:friends_dec';

  const isSelectedValid =
    selectedTemplateKey.startsWith('unit:') ||
    (selectedTemplateKey.startsWith('profile:') &&
      Boolean(
        houseRuleProfiles?.some((p) => p.id === selectedTemplateKey.slice(8))
      ));

  const effectiveTemplateKey = isSelectedValid
    ? selectedTemplateKey
    : defaultTemplateKey;

  useEffect(() => {
    if (!showNewRoom) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setShowNewRoom(false);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [showNewRoom]);

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault();
    const finalName = newRoomName.trim() || `海斗桌 #${rooms.length + 1}`;
    if (
      effectiveTemplateKey.startsWith('profile:') &&
      onCreateRoomFromProfile
    ) {
      onCreateRoomFromProfile(finalName, effectiveTemplateKey.slice(8));
    } else {
      const unitId = effectiveTemplateKey.startsWith('unit:')
        ? effectiveTemplateKey.slice(5)
        : 'friends_dec';
      onCreateRoom(finalName, unitId);
    }
    setNewRoomName('');
    setSelectedTemplateKey('');
    setShowNewRoom(false);
  };

  const normalizedTab: AppTabKey =
    activeTab === 'history'
      ? 'ledger'
      : activeTab === 'toolkit' || activeTab === 'rules'
      ? 'settings'
      : activeTab;

  return (
    <header className="sticky top-0 z-30 border-b border-white/[0.08] bg-[#0a0c10]/95 backdrop-blur-md">
      <div className="max-w-5xl mx-auto px-3.5 sm:px-5 pt-2.5 pb-2 space-y-2">
        {/* Top Row: Brand + Essential Controls */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center justify-between w-full sm:w-auto gap-2 min-w-0">
            <div className="flex items-center gap-2 min-w-0">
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
                海克斯牧场账本
              </h1>
              {!zeroSumOk && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-medium bg-rose-500/15 text-rose-300 border border-rose-400/35">
                  <AlertTriangle className="w-3 h-3" aria-hidden="true" />
                  账本需核对
                </span>
              )}
            </div>

            {/* Mobile currency display toggle sits cleanly on Row 1 right */}
            <div
              className="sm:hidden inline-flex rounded-lg bg-[#12151d] p-0.5 border border-white/[0.08] text-[11px] shrink-0"
              role="group"
              aria-label="单位显示模式"
            >
              {(
                [
                  { key: 'ranch', label: '牧场' },
                  { key: 'numeric', label: '积分' },
                  { key: 'both', label: '双显' },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.key}
                  type="button"
                  onClick={() => onDisplayModeChange(opt.key)}
                  className={`px-2 min-h-[26px] rounded-md font-medium transition-colors cursor-pointer ${
                    displayMode === opt.key
                      ? 'bg-[#d8b56c]/20 text-[#f3dfb1]'
                      : 'text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5 w-full sm:w-auto justify-between sm:justify-end">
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
                <span className="hidden md:inline text-[11px] opacity-90 tabular-nums">
                  v{desktopVersion}
                </span>
              ) : desktopExeSizeMb ? (
                <span className="hidden md:inline text-[11px] opacity-85 tabular-nums">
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
                title="管理多人联机与二维码"
              >
                <Radio className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                {liveRoomCode ? (
                  <>
                    <span className="font-mono tracking-wider font-semibold" translate="no">
                      {liveRoomCode}
                    </span>
                    <span className="text-[11px] opacity-90 tabular-nums">
                      · {liveOnlineCount}人在线
                      {!isViewingSyncedRoom
                        ? ' (其他桌)'
                        : liveTableSettled
                        ? ' · 已封账'
                        : liveRole === 'viewer'
                        ? ' · 观战'
                        : ''}
                    </span>
                  </>
                ) : (
                  <span>云端联机</span>
                )}
              </button>
            )}

            <div className="flex items-center gap-0.5 bg-[#12151d] border border-white/[0.1] rounded-lg pl-2 pr-0.5 min-h-[32px] focus-within:border-[#d8b56c]/55">
              <select
                aria-label="切换房间"
                value={activeRoom.id}
                onChange={(e) => onSelectRoom(e.target.value)}
                className="bg-transparent text-xs text-zinc-100 font-medium focus:outline-none max-w-[110px] sm:max-w-[160px] truncate cursor-pointer py-1"
              >
                {rooms.map((r) => (
                  <option key={r.id} value={r.id} className="bg-[#12151d] text-zinc-100">
                    {r.name} ({r.rounds.length}局)
                  </option>
                ))}
              </select>
              <button
                type="button"
                aria-label="新建本地房间"
                onClick={() => setShowNewRoom((v) => !v)}
                className="w-7 h-7 flex items-center justify-center rounded-md hover:bg-white/[0.08] text-[#e5c886] transition-colors cursor-pointer shrink-0"
                title="新建本地空白房间"
              >
                <Plus className="w-3.5 h-3.5" aria-hidden="true" />
              </button>
            </div>
          </div>
        </div>

        {/* Inline new room creation drawer */}
        {showNewRoom && (
          <form
            onSubmit={handleCreate}
            className="p-3 rounded-xl surface-card border-[#d8b56c]/30 flex flex-wrap items-center gap-2"
          >
            <input
              type="text"
              name="newRoomName"
              autoComplete="off"
              value={newRoomName}
              onChange={(e) => setNewRoomName(e.target.value)}
              placeholder="输入新开黑桌名称（如：周五晚5黑）…"
              className="flex-1 min-w-[170px] px-3 py-1.5 rounded-lg input-luxe text-xs focus:outline-none"
            />
            <select
              value={effectiveTemplateKey}
              onChange={(e) => setSelectedTemplateKey(e.target.value)}
              aria-label="选择玩法模板或单位档位"
              className="px-2.5 py-1.5 rounded-lg input-luxe text-xs max-w-[220px]"
            >
              {houseRuleProfiles &&
                houseRuleProfiles.length > 0 &&
                onCreateRoomFromProfile && (
                  <optgroup label="车队家规预设">
                    {houseRuleProfiles.map((prof) => (
                      <option key={prof.id} value={`profile:${prof.id}`}>
                        {prof.id === defaultHouseRuleProfileId ? '★ ' : ''}
                        {prof.name}
                      </option>
                    ))}
                  </optgroup>
                )}
              <optgroup label="基础单位档位">
                {DEFAULT_UNIT_PRESETS.map((p) => (
                  <option key={p.id} value={`unit:${p.id}`}>
                    {p.name}
                  </option>
                ))}
              </optgroup>
            </select>
            <button
              type="submit"
              className="px-3 py-1.5 rounded-lg btn-gold text-xs font-semibold cursor-pointer"
            >
              创建
            </button>
            <button
              type="button"
              onClick={() => setShowNewRoom(false)}
              className="px-2.5 py-1.5 rounded-lg btn-ghost text-xs text-zinc-300 cursor-pointer"
            >
              取消
            </button>
          </form>
        )}

        {/* Second Row: 4 Core Navigation Tabs (always 100% visible on mobile!) + Desktop Currency Switch */}
        <div className="flex items-center justify-between gap-2">
          <nav
            aria-label="主导航"
            className="grid grid-cols-4 sm:flex items-center gap-1 w-full sm:w-auto"
          >
            {CORE_TABS.map((t) => {
              const isActive = normalizedTab === t.key;
              return (
                <button
                  key={t.key}
                  type="button"
                  aria-current={isActive ? 'page' : undefined}
                  onClick={() => onTabChange(t.key)}
                  className={`flex items-center justify-center sm:justify-start gap-1.5 px-2 sm:px-3.5 min-h-[34px] rounded-lg text-xs sm:text-[13px] font-medium whitespace-nowrap transition-colors cursor-pointer ${
                    isActive
                      ? 'bg-[#d8b56c]/18 text-[#f5e3b3] border border-[#d8b56c]/35'
                      : 'text-zinc-300 hover:text-white hover:bg-white/[0.05] border border-transparent'
                  }`}
                >
                  {t.icon}
                  <span>{t.label}</span>
                  {t.key === 'ledger' && roundCount > 0 && (
                    <span className="px-1.5 py-0.2 rounded-full text-[10px] bg-white/[0.1] text-zinc-200 tabular-nums">
                      {roundCount}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>

          {/* Desktop currency display toggle */}
          <div
            className="hidden sm:inline-flex rounded-lg bg-[#12151d] p-0.5 border border-white/[0.08] text-[11px] shrink-0"
            role="group"
            aria-label="单位显示模式"
          >
            {(
              [
                { key: 'ranch', label: '牧场' },
                { key: 'numeric', label: '积分' },
                { key: 'both', label: '双显' },
              ] as const
            ).map((opt) => (
              <button
                key={opt.key}
                type="button"
                onClick={() => onDisplayModeChange(opt.key)}
                className={`px-2 min-h-[26px] rounded-md font-medium transition-colors cursor-pointer ${
                  displayMode === opt.key
                    ? 'bg-[#d8b56c]/20 text-[#f3dfb1]'
                    : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                {opt.label}
              </button>
            ))}
          </div>
        </div>
      </div>
    </header>
  );
};
