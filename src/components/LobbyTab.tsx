import React, { useMemo, useState } from 'react';
import {
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Clock,
  Copy,
  Download,
  ExternalLink,
  Monitor,
  PlusCircle,
  QrCode,
  Radio,
  RefreshCw,
  Share2,
  SlidersHorizontal,
  Sparkles,
  Swords,
  Trash2,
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
  buildHexAramConnectUri,
  buildInviteMessage,
  buildShareOriginCandidates,
  buildShareRoomUrl,
  extractJoinInfoFromInput,
  normalizeBaseUrl,
  resolveLcuServerUrl,
} from '../sync/syncClient';
import {
  AssistantClientInfo,
  DesktopReleaseInfo,
  DownloadArtifactInfo,
  RecentCloudTable,
  SyncNetworkInfo,
  SyncRole,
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
  networkInfo: SyncNetworkInfo | null;
  session: LiveSyncSessionInfo | null;
  activeRoom: Room;
  syncedRoom?: Room;
  /** 这桌已经算了几局：桌面助手自动算分时是它的局数，否则是网页手记的局数 */
  syncedRoundCount?: number;
  /** 朋友只要看分（桌面助手在算，或自己就是来看的）：邀请发只读链接 */
  inviteViewOnly?: boolean;
  participantsCount: number;
  recentTables: RecentCloudTable[];
  houseRuleProfiles: HouseRuleProfile[];
  defaultHouseRuleProfileId: string;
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
  /** Loads a ready-made example table (4 rounds) so first-time visitors can see how scoring looks. */
  onLoadDemo?: () => void;
  downloadArtifacts?: DownloadArtifactInfo[];
  desktopRelease?: DesktopReleaseInfo | null;
  assistantClient?: AssistantClientInfo | null;
  assistantConnected?: boolean;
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
  networkInfo,
  session,
  activeRoom,
  syncedRoom,
  syncedRoundCount,
  inviteViewOnly = false,
  participantsCount,
  recentTables,
  houseRuleProfiles,
  defaultHouseRuleProfileId,
  onProbeServer,
  onCreateCloudTable,
  onCreateLocalTable,
  onJoinTable,
  onRemoveRecentTable,
  onDisconnect,
  onGoToTable,
  onOpenLiveSyncModal,
  onLoadDemo,
  downloadArtifacts = [],
  desktopRelease = null,
  assistantClient = null,
  assistantConnected,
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
    : '';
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
  const [hostPin, setHostPin] = useState('');
  const [customRoomCode, setCustomRoomCode] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [showCreateAdvanced, setShowCreateAdvanced] = useState(false);

  const [joinRawInput, setJoinRawInput] = useState('');
  const [joinRole, setJoinRole] = useState<SyncRole>('editor');
  const [joinPin, setJoinPin] = useState('');
  const [joinBusy, setJoinBusy] = useState(false);
  const [showJoinOptions, setShowJoinOptions] = useState(false);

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
      role: inviteViewOnly ? 'viewer' : 'editor',
      syncServer: normalizeBaseUrl(session.serverBaseUrl) || undefined,
    });
  }, [inviteViewOnly, primaryShareOrigin, session]);

  const isAssistantOnline = assistantConnected ?? Boolean(assistantClient);
  const currentConnectUri = useMemo(() => {
    if (!session || session.role !== 'editor') return '';
    const srv = resolveLcuServerUrl({
      syncServerBaseUrl: session.serverBaseUrl || serverBaseUrl,
      publicOrigin: networkInfo?.publicOrigin,
      windowOrigin: currentOrigin,
      windowPort: currentPort,
      serverPort: networkInfo?.port,
    });
    return buildHexAramConnectUri({
      serverUrl: srv,
      roomCode: session.roomCode,
      pin: session.pin,
    });
  }, [currentOrigin, currentPort, networkInfo?.port, networkInfo?.publicOrigin, serverBaseUrl, session]);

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
    // Tables are always private: friends get in with the room code or the share link.
    const req: CreateCloudTableRequest = {
      name: finalName,
      templateKey,
      rosterMode,
      maxSeats,
      visibility: 'private',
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

  const isViewerSession = session?.role === 'viewer';

  const statusPill = serverOnline ? (
    <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs bg-emerald-500/10 border border-emerald-400/25 text-emerald-200 shrink-0">
      <Wifi className="w-3.5 h-3.5 text-emerald-400" aria-hidden="true" />
      云端在线
    </span>
  ) : (
    <button
      type="button"
      onClick={() => void onProbeServer()}
      title="重新检测云端服务"
      className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs bg-[#d8b56c]/12 border border-[#d8b56c]/30 text-[#f2dfb0] cursor-pointer shrink-0"
    >
      {serverOnline === null ? (
        <RefreshCw className="w-3.5 h-3.5 animate-spin" aria-hidden="true" />
      ) : (
        <WifiOff className="w-3.5 h-3.5" aria-hidden="true" />
      )}
      {serverOnline === null ? '连接云端中…' : '离线（可本机记分）· 点此重试'}
    </button>
  );

  const onboardingSection = (
    <section className="p-4 sm:p-5 rounded-2xl surface-hero space-y-3.5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1 min-w-0">
          <h2 className="text-base sm:text-lg font-semibold text-[#f5efe0]">
            三步上手
          </h2>
          <p className="text-xs text-zinc-400">
            开黑打完自动算分，散场一键出清分方案。纯虚拟积分，只做好友间的娱乐统计。
          </p>
        </div>
        {!session && statusPill}
      </div>

      <ol className="grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-xs">
        <li className="p-3.5 rounded-xl surface-recessed flex flex-col justify-between gap-2.5">
          <div className="space-y-1.5">
            <div className="flex items-center gap-2 font-semibold text-[#f5efe0] text-sm">
              <span className="w-5 h-5 rounded-full bg-[#d8b56c] text-[#0b0d12] text-[11px] font-bold flex items-center justify-center shrink-0">
                1
              </span>
              下载桌面助手
            </div>
            <p className="text-zinc-400 leading-relaxed">
              Windows 单文件免安装，开着英雄联盟客户端就能用，后续自动提醒更新。
            </p>
          </div>
          <div className="space-y-1.5">
            <a
              href={desktopExeHref}
              download={desktopRelease?.filename || desktopExe?.filename || 'HexAramAssistant.exe'}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg btn-gold font-semibold max-w-full"
            >
              <Download className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">下载 HexAramAssistant.exe</span>
            </a>
            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-zinc-500 tabular-nums">
              {desktopVersion && <span>v{desktopVersion}</span>}
              {desktopExeSizeMb && <span>{desktopExeSizeMb}</span>}
              {desktopSha256 && (
                <span className="font-mono" title={`SHA-256: ${desktopSha256}`}>
                  SHA-256 {desktopSha256.slice(0, 12)}…
                </span>
              )}
              {onOpenReleaseNotes && (
                <button
                  type="button"
                  onClick={onOpenReleaseNotes}
                  className="text-[#e8cb8a] hover:underline cursor-pointer"
                >
                  更新日志
                </button>
              )}
            </div>
          </div>
        </li>
        <li className="p-3.5 rounded-xl surface-recessed flex flex-col justify-between gap-2.5">
          <div className="space-y-1.5">
            <div className="flex items-center gap-2 font-semibold text-[#f5efe0] text-sm">
              <span className="w-5 h-5 rounded-full bg-[#d8b56c] text-[#0b0d12] text-[11px] font-bold flex items-center justify-center shrink-0">
                2
              </span>
              开黑时开着它
            </div>
            <p className="text-zinc-400 leading-relaxed">
              自动认出一起开黑的人和 1F-5F 楼层，换号不拆分；每局打完自动算分，路人不算，散场一键复制清分清单。
            </p>
          </div>
          <div className="text-[11px] text-zinc-500">
            纯单机也能用 · 不改任何游戏文件
          </div>
        </li>
        <li className="p-3.5 rounded-xl surface-recessed flex flex-col justify-between gap-2.5">
          <div className="space-y-1.5">
            <div className="flex items-center gap-2 font-semibold text-[#f5efe0] text-sm">
              <span className="w-5 h-5 rounded-full bg-[#d8b56c] text-[#0b0d12] text-[11px] font-bold flex items-center justify-center shrink-0">
                3
              </span>
              一键联动手机看分
            </div>
            <p className="text-zinc-400 leading-relaxed">
              在助手里点「手机同看 → 一键开云端房」，或在下面「开一桌」后点「连桌面助手」，再把
              <Share2 className="w-3 h-3 inline mx-0.5 -mt-0.5" aria-hidden="true" />
              链接发到群里，每局打完总分自动更新。
            </p>
          </div>
          <div className="text-[11px] text-zinc-500">
            朋友扫码即看 · 免登录免安装
          </div>
        </li>
      </ol>

      <div className="flex flex-wrap items-center justify-between gap-2 pt-2.5 border-t border-white/[0.07] text-xs text-zinc-400">
        <span>没装助手也能用：开一桌，每局在「记一局」手动填伤害。</span>
        {onLoadDemo && (
          <button
            type="button"
            onClick={onLoadDemo}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg btn-ghost text-[#f2dfb0] cursor-pointer"
          >
            <Sparkles className="w-3.5 h-3.5" aria-hidden="true" />
            第一次来？看一桌示例
          </button>
        )}
      </div>
    </section>
  );

  return (
    <div className="space-y-4">
      {!session && onboardingSection}

      {feedbackError && (
        <div
          role="alert"
          className="px-4 py-3 rounded-xl bg-rose-500/12 border border-rose-400/35 text-rose-200 text-xs"
        >
          {feedbackError}
        </div>
      )}

      {/* Currently Connected Cloud Table Banner (pinned to top when active) */}
      {session && (
        <section className="p-4 rounded-2xl bg-emerald-500/[0.08] border border-emerald-400/30 flex flex-col sm:flex-row sm:items-center justify-between gap-3">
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
                {participantsCount}台在线 · {syncedRoundCount ?? bannerRoom.rounds.length}局
                {session.status === 'settled' ? ' · 已归档' : ''}
              </span>
              {isAssistantOnline && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-emerald-500/15 border border-emerald-400/35 text-emerald-200">
                  <Monitor className="w-3 h-3" aria-hidden="true" />
                  助手已连{assistantClient?.version && !assistantClient.isLegacy ? ` v${assistantClient.version}` : ''}
                </span>
              )}
              {serverOnline === false && statusPill}
            </div>
            <div className="text-[11px] text-zinc-400 truncate">
              {inviteViewOnly ? '看分链接：' : '邀请链接：'}
              <code translate="no" className="text-[#e8cb8a]">
                {currentShareUrl}
              </code>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5 text-xs shrink-0">
            {currentConnectUri && !isAssistantOnline && session.status !== 'settled' && (
              <a
                href={currentConnectUri}
                className="hidden sm:inline-flex px-2.5 py-1.5 rounded-lg btn-ghost text-emerald-200 border-emerald-400/35 font-medium items-center gap-1"
                title="一键拉起 Windows 桌面助手并绑定本桌"
              >
                <ExternalLink className="w-3.5 h-3.5" aria-hidden="true" />
                连桌面助手
              </a>
            )}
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
                    viewOnly: inviteViewOnly,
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
              onClick={() => onGoToTable(isViewerSession ? 'ledger' : 'record')}
              className="px-3 py-1.5 rounded-lg btn-gold font-semibold cursor-pointer"
            >
              {isViewerSession ? '看总分' : '去算分'}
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

      {/* Two cards: open a table / join a friend's table */}
      <div className="grid grid-cols-1 lg:grid-cols-12 gap-4">
        {/* Card A: Create Table */}
        <form
          id="create-table"
          onSubmit={handleCreateSubmit}
          className="lg:col-span-7 p-5 rounded-2xl surface-card space-y-4 text-xs scroll-mt-28"
        >
          <div className="flex items-center justify-between gap-2">
            <h3 className="text-[15px] font-semibold text-[#f5efe0] flex items-center gap-1.5">
              <PlusCircle className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
              开一桌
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
              <span className="text-zinc-300 font-medium">玩法</span>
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

          <label className="flex flex-wrap items-center gap-2">
            <span className="text-zinc-300 font-medium whitespace-nowrap">我的昵称</span>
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
            <span className="text-[11px] text-zinc-500">开桌后作为 1 楼的名字</span>
          </label>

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

                <label className="space-y-1 block">
                  <span className="text-zinc-400 block">计划人数</span>
                  <select
                    value={maxSeats}
                    onChange={(e) => setMaxSeats(Number(e.target.value))}
                    aria-label="计划人数"
                    className="w-full px-2 py-2 rounded-xl input-luxe text-zinc-200"
                  >
                    <option value={4}>4人</option>
                    <option value={5}>5人</option>
                    <option value={6}>6人</option>
                    <option value={10}>10人</option>
                  </select>
                </label>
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
              : '开桌并生成分享链接'}
          </button>
        </form>

        {/* Card B: Join a friend's table by room code */}
        <div className="lg:col-span-5 space-y-4">
          <form
            onSubmit={handleJoinSubmit}
            className="p-5 rounded-2xl surface-card space-y-3.5 text-xs"
          >
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-[15px] font-semibold text-[#f5efe0] flex items-center gap-1.5">
                <ArrowRight className="w-4 h-4 text-[#e5c886]" aria-hidden="true" />
                进朋友的房间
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
                  <option value="editor">一起记分</option>
                  <option value="viewer">只看分（只读）</option>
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
              className="w-full py-2.5 rounded-xl bg-white/[0.1] hover:bg-white/[0.16] border border-white/[0.15] disabled:opacity-40 text-white font-semibold text-sm cursor-pointer transition-colors inline-flex items-center justify-center gap-1.5"
            >
              <Swords className="w-4 h-4" aria-hidden="true" />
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

      {/* When already inside a cloud table, keep the onboarding/download card tucked neatly below */}
      {session && (
        <details className="rounded-2xl surface-card overflow-hidden">
          <summary className="px-4 py-3 cursor-pointer select-none flex flex-wrap items-center justify-between gap-2 text-xs text-zinc-300 hover:text-[#f5efe0]">
            <span className="inline-flex items-center gap-2 font-medium">
              <Download className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
              三步上手与 Windows 桌面助手下载
              {desktopVersion && (
                <span className="text-[11px] text-zinc-500 tabular-nums">
                  v{desktopVersion}
                  {desktopExeSizeMb ? ` · ${desktopExeSizeMb}` : ''}
                </span>
              )}
            </span>
            <span className="text-[11px] text-zinc-500">点击展开</span>
          </summary>
          <div className="px-4 pb-4">{onboardingSection}</div>
        </details>
      )}
    </div>
  );
};
