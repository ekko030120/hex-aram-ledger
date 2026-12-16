import React, { useMemo, useState } from 'react';
import {
  ArrowRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Copy,
  Download,
  Eye,
  Globe,
  Lock,
  PlusCircle,
  QrCode,
  Radio,
  RefreshCw,
  Search,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  Users,
  Wifi,
  WifiOff,
} from 'lucide-react';
import {
  DEFAULT_UNIT_PRESETS,
  HouseRuleProfile,
  Room,
} from '../engine/types';
import { resolveDesktopDownloadHref } from '../sync/releaseUtils';
import {
  buildInviteMessage,
  buildShareOriginCandidates,
  buildShareRoomUrl,
  extractJoinInfoFromInput,
  normalizeBaseUrl,
} from '../sync/syncClient';
import {
  DesktopReleaseInfo,
  DownloadArtifactInfo,
  LobbyStats,
  LobbyTableSummary,
  RecentCloudTable,
  SyncNetworkInfo,
  SyncRole,
  SyncServerHealth,
  TableStatus,
  TableVisibility,
} from '../sync/types';
import { LiveSyncSessionInfo } from '../sync/useLiveRoomSync';
import { copyTextToClipboard } from '../utils/clipboard';

export interface CreateCloudTableRequest {
  name: string;
  templateKey: string;
  rosterMode: 'wait_remote' | 'preset_roster';
  maxSeats: number;
  visibility: TableVisibility;
  pin?: string;
  customRoomCode?: string;
}

interface LobbyTabProps {
  nickname: string;
  onNicknameChange: (name: string) => void;
  onNicknameBlur?: () => void;
  serverOnline: boolean | null;
  serverHealth: SyncServerHealth | null;
  networkInfo: SyncNetworkInfo | null;
  session: LiveSyncSessionInfo | null;
  activeRoom: Room;
  syncedRoom?: Room;
  participantsCount: number;
  lobbyTables: LobbyTableSummary[];
  lobbyStats: LobbyStats | null;
  lobbyLoading: boolean;
  recentTables: RecentCloudTable[];
  houseRuleProfiles: HouseRuleProfile[];
  defaultHouseRuleProfileId: string;
  onRefreshLobby: (opts?: { status?: 'open' | 'settled' | 'all'; q?: string }) => Promise<boolean>;
  onProbeServer: () => Promise<boolean>;
  onCreateCloudTable: (
    req: CreateCloudTableRequest
  ) => Promise<{ ok: boolean; roomCode?: string; error?: string }>;
  onCreateLocalTable?: (req: CreateCloudTableRequest) => void;
  onJoinTable: (opts: {
    roomCode: string;
    role: SyncRole;
    pin?: string;
    baseUrl?: string;
  }) => Promise<{ ok: boolean; status?: TableStatus; error?: string }>;
  onRemoveRecentTable: (roomCode: string) => void;
  onDisconnect: () => void;
  onGoToTable: (tab: 'record' | 'ledger') => void;
  onOpenLiveSyncModal: () => void;
  downloadArtifacts?: DownloadArtifactInfo[];
  desktopRelease?: DesktopReleaseInfo | null;
  serverBaseUrl?: string;
  onOpenReleaseNotes?: () => void;
}

function formatRelativeTime(iso: string): string {
  const diffSec = Math.max(0, Math.floor((Date.now() - Date.parse(iso)) / 1000));
  if (!Number.isFinite(diffSec)) return '';
  if (diffSec < 60) return '刚刚';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}小时前`;
  return `${Math.floor(diffSec / 86400)}天前`;
}

export const LobbyTab: React.FC<LobbyTabProps> = ({
  nickname,
  onNicknameChange,
  onNicknameBlur,
  serverOnline,
  serverHealth,
  networkInfo,
  session,
  activeRoom,
  syncedRoom,
  participantsCount,
  lobbyTables,
  lobbyStats,
  lobbyLoading,
  recentTables,
  houseRuleProfiles,
  defaultHouseRuleProfileId,
  onRefreshLobby,
  onProbeServer,
  onCreateCloudTable,
  onCreateLocalTable,
  onJoinTable,
  onRemoveRecentTable,
  onDisconnect,
  onGoToTable,
  onOpenLiveSyncModal,
  downloadArtifacts = [],
  desktopRelease = null,
  serverBaseUrl = '',
  onOpenReleaseNotes,
}) => {
  const desktopExe = downloadArtifacts.find((f) =>
    f.filename.toLowerCase().endsWith('.exe')
  );
  const desktopVersion = desktopRelease?.version || desktopExe?.version || '';
  const desktopSha256 = desktopRelease?.sha256 || desktopExe?.sha256 || '';
  const desktopExeHref = resolveDesktopDownloadHref({
    desktopRelease,
    downloadArtifacts,
    baseUrl: serverBaseUrl,
  });
  const desktopSizeBytes = desktopRelease?.size || desktopExe?.size || 0;
  const desktopExeSizeMb = desktopSizeBytes > 0
    ? `${(desktopSizeBytes / (1024 * 1024)).toFixed(2)} MB`
    : '~8.3 MB';
  const defaultTemplateKey =
    houseRuleProfiles.length > 0
      ? `profile:${defaultHouseRuleProfileId || houseRuleProfiles[0].id}`
      : 'unit:friends_dec';

  const [tableName, setTableName] = useState('');
  const [selectedTemplateKey, setSelectedTemplateKey] = useState<string>('');
  const isTemplateValid =
    selectedTemplateKey.startsWith('unit:') ||
    (selectedTemplateKey.startsWith('profile:') &&
      houseRuleProfiles.some((p) => p.id === selectedTemplateKey.slice(8)));
  const templateKey = isTemplateValid ? selectedTemplateKey : defaultTemplateKey;
  const [rosterMode, setRosterMode] = useState<'wait_remote' | 'preset_roster'>(
    'preset_roster'
  );
  const [maxSeats, setMaxSeats] = useState<number>(5);
  const [visibility, setVisibility] = useState<TableVisibility>('private');
  const [hostPin, setHostPin] = useState('');
  const [customRoomCode, setCustomRoomCode] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [showCreateAdvanced, setShowCreateAdvanced] = useState(false);

  const [joinRawInput, setJoinRawInput] = useState('');
  const [joinRole, setJoinRole] = useState<SyncRole>('editor');
  const [joinPin, setJoinPin] = useState('');
  const [joinBusy, setJoinBusy] = useState(false);
  const [showJoinOptions, setShowJoinOptions] = useState(false);

  const [statusFilter, setStatusFilter] = useState<'all' | 'open' | 'settled'>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [feedbackError, setFeedbackError] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const currentOrigin =
    typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1:8787';
  const currentPort =
    typeof window !== 'undefined' && window.location.port ? window.location.port : '';

  const primaryShareOrigin = useMemo(() => {
    const candidates = buildShareOriginCandidates({
      currentOrigin,
      currentPort,
      networkInfo,
    });
    return candidates[0]?.origin ?? currentOrigin;
  }, [currentOrigin, currentPort, networkInfo]);

  const currentShareUrl = useMemo(() => {
    if (!session) return '';
    return buildShareRoomUrl({
      origin: primaryShareOrigin,
      roomCode: session.roomCode,
      role: 'editor',
      syncServer: normalizeBaseUrl(session.serverBaseUrl) || undefined,
    });
  }, [primaryShareOrigin, session]);

  const copyText = async (key: string, value: string) => {
    const ok = await copyTextToClipboard(value);
    if (ok) {
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1800);
    } else {
      onOpenLiveSyncModal();
    }
  };

  const handleCreateSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setFeedbackError(null);
    const nowLabel = new Date().toLocaleTimeString('zh-CN', {
      hour: '2-digit',
      minute: '2-digit',
    });
    const finalName =
      tableName.trim() || `${nickname.trim() || '车队'}的海斗桌 (${nowLabel})`;
    const req: CreateCloudTableRequest = {
      name: finalName,
      templateKey,
      rosterMode,
      maxSeats,
      visibility,
      pin: hostPin.trim() || undefined,
      customRoomCode: customRoomCode.trim() || undefined,
    };

    if (serverOnline === false && onCreateLocalTable) {
      onCreateLocalTable(req);
      setTableName('');
      return;
    }

    setCreateBusy(true);
    const res = await onCreateCloudTable(req);
    setCreateBusy(false);
    if (!res.ok) {
      setFeedbackError(res.error || '开桌失败，请重试或使用本地离线算分。');
    } else {
      setTableName('');
      setHostPin('');
      setCustomRoomCode('');
    }
  };

  const bannerRoom = syncedRoom ?? activeRoom;

  const handleQuickJoin = async (opts: {
    roomCode: string;
    role: SyncRole;
    pin?: string;
    baseUrl?: string;
  }) => {
    setJoinBusy(true);
    setFeedbackError(null);
    const res = await onJoinTable(opts);
    setJoinBusy(false);
    if (!res.ok) {
      setFeedbackError(res.error || `加入房间 ${opts.roomCode} 失败，请检查房号是否正确。`);
    }
  };

  const handleJoinSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const extracted = extractJoinInfoFromInput(joinRawInput);
    if (!extracted.roomCode) {
      setFeedbackError('请输入 4~16 位房号，或直接粘贴完整的群邀请链接。');
      return;
    }
    await handleQuickJoin({
      roomCode: extracted.roomCode,
      role: extracted.role ?? joinRole,
      pin: joinPin.trim() || undefined,
      baseUrl: extracted.syncServer,
    });
  };

  const filteredTables = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return lobbyTables.filter((t) => {
      if (statusFilter !== 'all' && t.status !== statusFilter) return false;
      if (q) {
        const hay = `${t.roomCode} ${t.name} ${t.hostNickname}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [lobbyTables, searchQuery, statusFilter]);

  const totalOpenRooms = lobbyStats?.openRooms ?? serverHealth?.openRooms ?? serverHealth?.activeRooms ?? 0;
  const totalOnline = lobbyStats?.onlineClients ?? serverHealth?.sseClients ?? 0;

  return (
    <div className="space-y-4">
      {/* Compact Top Bar: Title + Nickname + Online Status */}
      <section className="p-4 sm:p-5 rounded-2xl surface-hero space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base sm:text-lg font-semibold text-[#f5efe0]">
                云端多桌组局大厅
              </h2>
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-emerald-500/10 text-emerald-300 border border-emerald-400/25">
                <ShieldCheck className="w-3 h-3" aria-hidden="true" />
                仅做战绩统计与最少步数清分
              </span>
            </div>
            <p className="text-xs text-zinc-400">
              开一桌发链接给朋友，每局录伤害，散场自动算清最少步数清分方案。
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-xs">
            {serverOnline ? (
              <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full bg-emerald-500/10 border border-emerald-400/25 text-emerald-200 tabular-nums">
                <Wifi className="w-3.5 h-3.5 text-emerald-400" aria-hidden="true" />
                在线 · {totalOpenRooms}桌 · {totalOnline}人
              </span>
            ) : (
              <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full bg-[#d8b56c]/12 border border-[#d8b56c]/30 text-[#f2dfb0]">
                <WifiOff className="w-3.5 h-3.5" aria-hidden="true" />
                {serverOnline === null ? '连接云端中…' : '离线模式（可本地算分）'}
              </span>
            )}
            <button
              type="button"
              onClick={() => void onProbeServer()}
              aria-label="刷新云端状态"
              className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 flex items-center gap-1 cursor-pointer"
            >
              <RefreshCw
                aria-hidden="true"
                className={`w-3.5 h-3.5 ${lobbyLoading ? 'animate-spin' : ''}`}
              />
              刷新
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-3 border-t border-white/[0.07] text-xs">
          <label className="flex items-center gap-2">
            <span className="text-zinc-400 whitespace-nowrap">我的昵称</span>
            <input
              type="text"
              name="playerNickname"
              autoComplete="off"
              spellCheck={false}
              value={nickname}
              onChange={(e) => onNicknameChange(e.target.value)}
              onBlur={() => onNicknameBlur?.()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  onNicknameBlur?.();
                }
              }}
              placeholder="游戏 ID，如：大飞…"
              maxLength={24}
              className="w-44 sm:w-52 px-3 py-1.5 rounded-lg input-luxe text-zinc-100 focus:outline-none"
            />
          </label>
          <span className="text-[11px] text-zinc-500">
            开桌后自动作为 1 楼默认昵称
          </span>
        </div>
      </section>

      {/* Prominent Windows Desktop Assistant 1-Click Download Banner */}
      <section className="p-4 rounded-2xl surface-card border-[#d8b56c]/30 flex flex-wrap items-center justify-between gap-3">
        <div className="space-y-1 min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-semibold text-[#f5efe0]">
              Windows 桌面端 · 海克斯大乱斗伤害局助手
            </span>
            {desktopVersion && (
              <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-emerald-500/12 text-emerald-300 border border-emerald-400/30 tabular-nums">
                v{desktopVersion} · 自动更新
              </span>
            )}
            <span className="px-2 py-0.5 rounded-full text-[11px] font-medium bg-[#d8b56c]/15 text-[#f2dfb0] border border-[#d8b56c]/35 tabular-nums">
              单文件免安装 · {desktopExeSizeMb}
            </span>
            {desktopSha256 && (
              <span
                className="px-2 py-0.5 rounded-full text-[10px] font-mono bg-white/[0.05] text-zinc-400 border border-white/[0.08]"
                title={`SHA-256: ${desktopSha256}`}
              >
                SHA-256 {desktopSha256.slice(0, 12)}…
              </span>
            )}
          </div>
          <p className="text-xs text-zinc-400">
            自动读取本机 LOL 大厅与赛后精准伤害 · 2+2+1 / 个人赛 / 十人自定义 · 系数 &gt;2/3 投票 · 游戏内置顶 HUD · 内置新版本自动提醒与一键热更新
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2 max-w-full min-w-0">
          {onOpenReleaseNotes && (
            <button
              type="button"
              onClick={onOpenReleaseNotes}
              className="px-3 py-2 rounded-xl btn-ghost text-zinc-200 text-xs font-medium cursor-pointer"
            >
              更新日志
            </button>
          )}
          <a
            href={desktopExeHref}
            download={desktopRelease?.filename || desktopExe?.filename || 'HexAramAssistant.exe'}
            className="inline-flex items-center gap-2 px-3.5 py-2 rounded-xl btn-gold text-xs font-semibold max-w-full"
          >
            <Download className="w-4 h-4 shrink-0" aria-hidden="true" />
            <span className="truncate">
              下载 HexAramAssistant.exe{desktopVersion ? ` (v${desktopVersion})` : ''}
            </span>
          </a>
        </div>
      </section>

      {feedbackError && (
        <div
          role="alert"
          className="px-4 py-3 rounded-xl bg-rose-500/12 border border-rose-400/35 text-rose-200 text-xs"
        >
          {feedbackError}
        </div>
      )}

      {/* Currently Connected Cloud Table Banner */}
      {session && (
        <section className="p-4 rounded-2xl bg-emerald-500/[0.08] border border-emerald-400/30 flex flex-wrap items-center justify-between gap-3">
          <div className="space-y-1 min-w-0">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Radio className="w-4 h-4 text-emerald-400 shrink-0" aria-hidden="true" />
              <span className="font-semibold text-emerald-100 text-sm">
                当前桌：{bannerRoom.name}
              </span>
              <span
                translate="no"
                className="px-2 py-0.5 rounded-md bg-[#0a0c10] border border-[#d8b56c]/40 text-[#f2dfb0] font-mono font-semibold tracking-wider"
              >
                {session.roomCode}
              </span>
              <span className="text-zinc-400 tabular-nums">
                {participantsCount}台在线 · {bannerRoom.rounds.length}局
                {session.status === 'settled' ? ' · 已归档' : ''}
              </span>
            </div>
            <div className="text-[11px] text-zinc-400 truncate">
              邀请链接：
              <code translate="no" className="text-[#e8cb8a]">
                {currentShareUrl}
              </code>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <button
              type="button"
              onClick={() =>
                void copyText(
                  'active_invite',
                  buildInviteMessage({
                    roomName: bannerRoom.name,
                    roomCode: session.roomCode,
                    shareUrl: currentShareUrl,
                    hasPin: session.hasPin,
                  })
                )
              }
              className="px-3 py-1.5 rounded-lg btn-ghost text-[#f2dfb0] border-[#d8b56c]/30 font-medium flex items-center gap-1 cursor-pointer"
            >
              {copiedKey === 'active_invite' ? (
                <Check className="w-3.5 h-3.5 text-emerald-300" aria-hidden="true" />
              ) : (
                <Copy className="w-3.5 h-3.5" aria-hidden="true" />
              )}
              {copiedKey === 'active_invite' ? '已复制' : '复制邀请'}
            </button>
            <button
              type="button"
              onClick={onOpenLiveSyncModal}
              className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-200 flex items-center gap-1 cursor-pointer"
            >
              <QrCode className="w-3.5 h-3.5" aria-hidden="true" />
              二维码
            </button>
            <button
              type="button"
              onClick={() => onGoToTable('record')}
              className="px-3 py-1.5 rounded-lg btn-gold font-semibold cursor-pointer"
            >
              去算分
            </button>
            <button
              type="button"
              onClick={onDisconnect}
              className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-400 hover:text-rose-200 cursor-pointer"
            >
              退出
            </button>
          </div>
        </section>
      )}

      {/* Primary 2-Column Action Area: Create & Join */}
      <div className="grid grid-cols-1 lg:grid-cols-12 gap-4">
        {/* Card A: Create Table */}
        <form
          onSubmit={handleCreateSubmit}
          className="lg:col-span-7 p-5 rounded-2xl surface-card space-y-4 text-xs"
        >
          <div className="flex items-center justify-between gap-2">
            <h3 className="text-[15px] font-semibold text-[#f5efe0] flex items-center gap-1.5">
              <PlusCircle className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
              开一桌新局
            </h3>
            <button
              type="button"
              onClick={() => setShowCreateAdvanced((v) => !v)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg hover:bg-white/[0.05] text-zinc-400 hover:text-[#e5c886] transition-colors cursor-pointer"
            >
              <SlidersHorizontal className="w-3.5 h-3.5" aria-hidden="true" />
              {showCreateAdvanced ? '收起高级选项' : '高级选项'}
              {showCreateAdvanced ? (
                <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
              ) : (
                <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
              )}
            </button>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <label className="space-y-1 block">
              <span className="text-zinc-300 font-medium">桌名（可留空）</span>
              <input
                type="text"
                name="tableName"
                autoComplete="off"
                value={tableName}
                onChange={(e) => setTableName(e.target.value)}
                placeholder="如：周五晚 5 黑车…"
                maxLength={36}
                className="w-full px-3 py-2.5 rounded-xl input-luxe text-sm focus:outline-none"
              />
            </label>

            <label className="space-y-1 block">
              <span className="text-zinc-300 font-medium">玩法与规则预设</span>
              <select
                value={templateKey}
                onChange={(e) => setSelectedTemplateKey(e.target.value)}
                aria-label="选择开桌玩法模板"
                className="w-full px-3 py-2.5 rounded-xl input-luxe text-sm"
              >
                {houseRuleProfiles.length > 0 && (
                  <optgroup label="常用车队模板">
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
            </label>
          </div>

          {showCreateAdvanced && (
            <div className="space-y-3 pt-3 border-t border-white/[0.07]">
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1">
                  <span className="text-zinc-400 block">初始座位</span>
                  <div className="grid grid-cols-2 gap-2">
                    <button
                      type="button"
                      onClick={() => setRosterMode('preset_roster')}
                      className={`py-2 px-2.5 rounded-xl border text-center transition-colors cursor-pointer ${
                        rosterMode === 'preset_roster'
                          ? 'bg-[#d8b56c]/15 border-[#d8b56c]/45 text-[#f5e3b3] font-medium'
                          : 'surface-recessed text-zinc-400 hover:text-zinc-200'
                      }`}
                    >
                      默认5人直接记
                    </button>
                    <button
                      type="button"
                      onClick={() => setRosterMode('wait_remote')}
                      className={`py-2 px-2.5 rounded-xl border text-center transition-colors cursor-pointer ${
                        rosterMode === 'wait_remote'
                          ? 'bg-[#d8b56c]/15 border-[#d8b56c]/45 text-[#f5e3b3] font-medium'
                          : 'surface-recessed text-zinc-400 hover:text-zinc-200'
                      }`}
                    >
                      等队友自己报名
                    </button>
                  </div>
                </div>

                <div className="space-y-1">
                  <span className="text-zinc-400 block">可见性与人数</span>
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() => setVisibility('private')}
                      className={`flex-1 py-2 px-2 rounded-xl border flex items-center justify-center gap-1 transition-colors cursor-pointer ${
                        visibility === 'private'
                          ? 'bg-emerald-500/12 border-emerald-400/40 text-emerald-200 font-medium'
                          : 'surface-recessed text-zinc-400'
                      }`}
                    >
                      <Lock className="w-3.5 h-3.5" aria-hidden="true" /> 私密
                    </button>
                    <button
                      type="button"
                      onClick={() => setVisibility('public')}
                      className={`flex-1 py-2 px-2 rounded-xl border flex items-center justify-center gap-1 transition-colors cursor-pointer ${
                        visibility === 'public'
                          ? 'bg-[#d8b56c]/15 border-[#d8b56c]/45 text-[#f5e3b3] font-medium'
                          : 'surface-recessed text-zinc-400'
                      }`}
                    >
                      <Globe className="w-3.5 h-3.5" aria-hidden="true" /> 公开
                    </button>
                    <select
                      value={maxSeats}
                      onChange={(e) => setMaxSeats(Number(e.target.value))}
                      aria-label="计划人数"
                      className="px-2 py-2 rounded-xl input-luxe text-zinc-200"
                    >
                      <option value={4}>4人</option>
                      <option value={5}>5人</option>
                      <option value={6}>6人</option>
                      <option value={10}>10人</option>
                    </select>
                  </div>
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <label className="space-y-1 block">
                  <span className="text-zinc-400">编辑口令 PIN（可选）</span>
                  <input
                    type="text"
                    name="hostPin"
                    autoComplete="off"
                    spellCheck={false}
                    value={hostPin}
                    onChange={(e) => setHostPin(e.target.value)}
                    placeholder="留空免密协作…"
                    maxLength={16}
                    className="w-full px-3 py-2 rounded-xl input-luxe"
                  />
                </label>
                <label className="space-y-1 block">
                  <span className="text-zinc-400">自定义房号（可选）</span>
                  <input
                    type="text"
                    name="customRoomCode"
                    autoComplete="off"
                    spellCheck={false}
                    value={customRoomCode}
                    onChange={(e) => setCustomRoomCode(e.target.value.toUpperCase())}
                    placeholder="留空自动生成 6 位…"
                    maxLength={16}
                    className="w-full px-3 py-2 rounded-xl input-luxe font-mono uppercase"
                  />
                </label>
              </div>
            </div>
          )}

          <button
            type="submit"
            disabled={createBusy}
            className="w-full py-3 rounded-xl btn-gold disabled:opacity-45 font-semibold text-sm cursor-pointer"
          >
            {createBusy
              ? '正在创建房间…'
              : serverOnline === false && onCreateLocalTable
              ? '创建本地离线房间并开始算分'
              : '一键开桌并生成邀请链接'}
          </button>
        </form>

        {/* Card B: Join by Room Code */}
        <div className="lg:col-span-5 space-y-4">
          <form
            onSubmit={handleJoinSubmit}
            className="p-5 rounded-2xl surface-card space-y-3.5 text-xs"
          >
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-[15px] font-semibold text-[#f5efe0] flex items-center gap-1.5">
                <ArrowRight className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
                房号加入
              </h3>
              <button
                type="button"
                onClick={() => setShowJoinOptions((v) => !v)}
                className="px-2 py-1 rounded-lg hover:bg-white/[0.05] text-zinc-400 hover:text-[#e5c886] transition-colors cursor-pointer"
              >
                {showJoinOptions ? '收起' : '观战 / 口令'}
              </button>
            </div>

            <input
              type="text"
              name="joinCode"
              autoComplete="off"
              spellCheck={false}
              value={joinRawInput}
              onChange={(e) => setJoinRawInput(e.target.value)}
              placeholder="输入 6 位房号（如 AB34CD）或粘贴邀请链接…"
              aria-label="输入房间码或邀请链接"
              className="w-full px-3.5 py-2.5 rounded-xl input-luxe text-[#f2dfb0] font-mono text-sm tracking-wider focus:outline-none"
            />

            {showJoinOptions && (
              <div className="grid grid-cols-2 gap-2">
                <select
                  value={joinRole}
                  onChange={(e) => setJoinRole(e.target.value as SyncRole)}
                  aria-label="加入身份"
                  className="px-2.5 py-2 rounded-xl input-luxe text-zinc-200"
                >
                  <option value="editor">协作算分</option>
                  <option value="viewer">只读观战</option>
                </select>
                <input
                  type="password"
                  name="joinPin"
                  autoComplete="off"
                  value={joinPin}
                  onChange={(e) => setJoinPin(e.target.value)}
                  placeholder="口令 PIN（若有）…"
                  aria-label="房间编辑口令"
                  className="px-2.5 py-2 rounded-xl input-luxe"
                />
              </div>
            )}

            <button
              type="submit"
              disabled={joinBusy || !joinRawInput.trim()}
              className="w-full py-2.5 rounded-xl bg-white/[0.1] hover:bg-white/[0.16] border border-white/[0.15] disabled:opacity-40 text-white font-semibold text-sm cursor-pointer transition-colors"
            >
              {joinBusy ? '正在进入…' : '进入房间'}
            </button>
          </form>

          {/* Recent cloud tables — only displayed when user actually has history */}
          {recentTables.length > 0 && (
            <div className="p-4 rounded-2xl surface-card space-y-2.5 text-xs">
              <div className="font-medium text-zinc-300 flex items-center gap-1.5">
                <Clock className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
                最近参与 ({recentTables.length})
              </div>
              <div className="space-y-1.5 max-h-40 overflow-y-auto pr-1">
                {recentTables.map((rt) => (
                  <div
                    key={rt.roomCode}
                    className="px-3 py-2 rounded-xl surface-recessed flex items-center justify-between gap-2"
                  >
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        <span translate="no" className="font-mono font-semibold text-[#e5c886]">
                          {rt.roomCode}
                        </span>
                        <span className="text-zinc-200 truncate">{rt.name}</span>
                        {rt.status === 'settled' && (
                          <span className="px-1.5 py-0.2 rounded bg-white/[0.06] text-[#f2dfb0] text-[10px]">
                            已归档
                          </span>
                        )}
                      </div>
                      <div className="text-[10px] text-zinc-500 mt-0.5">
                        {rt.role === 'viewer' ? '观战' : '协作'} · {formatRelativeTime(rt.lastJoinedAt)}
                      </div>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <button
                        type="button"
                        disabled={joinBusy}
                        onClick={() =>
                          void handleQuickJoin({
                            roomCode: rt.roomCode,
                            role: rt.role,
                            baseUrl: rt.serverBaseUrl,
                          })
                        }
                        className="px-2.5 py-1 rounded-lg btn-ghost text-[#f2dfb0] disabled:opacity-40 cursor-pointer"
                      >
                        进入
                      </button>
                      <button
                        type="button"
                        aria-label={`移除最近记录 ${rt.name}`}
                        onClick={() => onRemoveRecentTable(rt.roomCode)}
                        className="p-1.5 rounded-lg hover:bg-rose-500/15 text-zinc-500 hover:text-rose-300 transition-colors cursor-pointer"
                      >
                        <Trash2 className="w-3 h-3" aria-hidden="true" />
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      </div>

      {/* Public Active Tables Directory (quiet 1-line strip when empty) */}
      {(() => {
        const hasActiveFilter = statusFilter !== 'all' || searchQuery.trim() !== '';
        const showControls = lobbyTables.length > 0 || hasActiveFilter;
        return (
          <section className="px-4 py-3 sm:px-5 sm:py-4 rounded-2xl surface-card space-y-3 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-sm font-semibold text-[#f5efe0] flex items-center gap-1.5">
                  <Users className="w-4 h-4 text-emerald-400" aria-hidden="true" />
                  公开组局桌 ({filteredTables.length})
                </h3>
                {!showControls && (
                  <span className="text-zinc-500">
                    开桌选「公开」会展示在这里，私密桌凭房号进入
                  </span>
                )}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                {showControls && (
                  <>
                    <div className="relative">
                      <Search
                        aria-hidden="true"
                        className="w-3.5 h-3.5 text-zinc-500 absolute left-2.5 top-1/2 -translate-y-1/2"
                      />
                      <input
                        type="text"
                        aria-label="搜索公开桌"
                        value={searchQuery}
                        onChange={(e) => setSearchQuery(e.target.value)}
                        placeholder="搜桌名 / 房号…"
                        className="pl-8 pr-2.5 py-1.5 rounded-lg input-luxe text-zinc-200 w-36 sm:w-44"
                      />
                    </div>
                    <div className="inline-flex rounded-lg bg-[#0d1016] p-0.5 border border-white/[0.08]">
                      {(
                        [
                          { key: 'all', label: '全部' },
                          { key: 'open', label: '进行中' },
                          { key: 'settled', label: '已归档' },
                        ] as const
                      ).map((tab) => (
                        <button
                          key={tab.key}
                          type="button"
                          onClick={() => setStatusFilter(tab.key)}
                          className={`px-2 py-1 rounded-md transition-colors cursor-pointer ${
                            statusFilter === tab.key
                              ? 'bg-[#d8b56c]/18 text-[#f2dfb0] font-medium'
                              : 'text-zinc-400 hover:text-zinc-200'
                          }`}
                        >
                          {tab.label}
                        </button>
                      ))}
                    </div>
                  </>
                )}
                <button
                  type="button"
                  onClick={() => void onRefreshLobby({ status: 'all', q: '' })}
                  className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-300 flex items-center gap-1 cursor-pointer"
                >
                  <RefreshCw
                    aria-hidden="true"
                    className={`w-3.5 h-3.5 ${lobbyLoading ? 'animate-spin' : ''}`}
                  />
                  刷新
                </button>
              </div>
            </div>

            {filteredTables.length === 0 && hasActiveFilter && (
              <div className="flex flex-wrap items-center justify-between gap-2 py-1 text-zinc-400">
                <span>当前筛选下没有匹配的公开桌。</span>
                <button
                  type="button"
                  onClick={() => {
                    setStatusFilter('all');
                    setSearchQuery('');
                  }}
                  className="px-2.5 py-1 rounded-lg btn-ghost text-[#f2dfb0] cursor-pointer"
                >
                  重置筛选
                </button>
              </div>
            )}

            {filteredTables.length > 0 && (
              <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
                {filteredTables.map((t) => (
                  <div
                    key={t.roomCode}
                    className={`p-3.5 rounded-xl border space-y-2.5 transition-colors ${
                      t.status === 'settled'
                        ? 'surface-recessed opacity-85'
                        : 'surface-recessed hover:border-[#d8b56c]/35'
                    }`}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="font-semibold text-zinc-100 text-sm truncate">
                          {t.name}
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5 mt-1">
                          <span
                            translate="no"
                            className="px-1.5 py-0.5 rounded bg-white/[0.05] border border-[#d8b56c]/30 text-[#f2dfb0] font-mono font-semibold"
                          >
                            {t.roomCode}
                          </span>
                          <span
                            className={`px-2 py-0.5 rounded-full text-[10px] font-medium ${
                              t.status === 'settled'
                                ? 'bg-white/[0.06] text-[#f2dfb0]'
                                : 'bg-emerald-500/15 text-emerald-300'
                            }`}
                          >
                            {t.status === 'settled' ? '已归档' : '进行中'}
                          </span>
                          {t.hasPin && (
                            <span className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-[#d8b56c]/12 text-[#f2dfb0] text-[10px]">
                              <Lock className="w-2.5 h-2.5" aria-hidden="true" /> 口令
                            </span>
                          )}
                        </div>
                      </div>
                      <span className="text-[11px] text-zinc-500 whitespace-nowrap">
                        {formatRelativeTime(t.updatedAt)}
                      </span>
                    </div>

                    <div className="flex items-center justify-between text-[11px] text-zinc-400 tabular-nums">
                      <span>
                        {t.playerCount}/{t.maxSeats}人 · {t.roundCount}局 · {t.onlineCount}台在线
                      </span>
                      <span className="truncate max-w-[120px]">{t.hostNickname || '桌长'}</span>
                    </div>

                    <div className="flex items-center gap-2 pt-0.5">
                      {t.status === 'open' ? (
                        <>
                          <button
                            type="button"
                            disabled={joinBusy}
                            onClick={() =>
                              void handleQuickJoin({ roomCode: t.roomCode, role: 'editor' })
                            }
                            className="flex-1 py-1.5 rounded-lg btn-gold disabled:opacity-45 font-semibold cursor-pointer"
                          >
                            上桌协作
                          </button>
                          <button
                            type="button"
                            disabled={joinBusy}
                            onClick={() =>
                              void handleQuickJoin({ roomCode: t.roomCode, role: 'viewer' })
                            }
                            className="px-3 py-1.5 rounded-lg btn-ghost disabled:opacity-45 text-zinc-200 flex items-center gap-1 cursor-pointer"
                          >
                            <Eye className="w-3.5 h-3.5" aria-hidden="true" /> 观战
                          </button>
                        </>
                      ) : (
                        <button
                          type="button"
                          disabled={joinBusy}
                          onClick={() =>
                            void handleQuickJoin({ roomCode: t.roomCode, role: 'viewer' })
                          }
                          className="w-full py-1.5 rounded-lg btn-ghost disabled:opacity-45 text-[#f2dfb0] font-medium flex items-center justify-center gap-1.5 cursor-pointer"
                        >
                          <CheckCircle2 className="w-3.5 h-3.5" aria-hidden="true" /> 查看最终结算
                        </button>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>
        );
      })()}
    </div>
  );
};
