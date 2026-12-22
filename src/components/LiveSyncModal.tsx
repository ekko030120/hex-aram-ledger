import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  ExternalLink,
  Eye,
  Lock,
  Monitor,
  QrCode,
  RefreshCw,
  Server,
  Share2,
  Smartphone,
  Unplug,
  Users,
  Wifi,
  WifiOff,
  X,
} from 'lucide-react';
import {
  buildHexAramConnectUri,
  buildInviteMessage,
  buildShareOriginCandidates,
  buildShareRoomUrl,
  generateQrCodeDataUrl,
  isLoopbackOrigin,
  normalizeBaseUrl,
  parseSafeHttpOrigin,
  resolveLcuServerUrl,
} from '../sync/syncClient';
import {
  AssistantClientInfo,
  SyncConflictInfo,
  SyncConnectionStatus,
  SyncNetworkInfo,
  SyncParticipant,
  SyncRole,
  SyncServerHealth,
  TableStatus,
  TableVisibility,
} from '../sync/types';
import { LiveSyncSessionInfo } from '../sync/useLiveRoomSync';
import { copyTextToClipboard } from '../utils/clipboard';

interface LiveSyncModalProps {
  open: boolean;
  onClose: () => void;
  activeRoomName: string;
  nickname: string;
  onNicknameChange: (name: string) => void;
  serverBaseUrl: string;
  onServerBaseUrlChange: (url: string) => void;
  serverOnline: boolean | null;
  serverHealth: SyncServerHealth | null;
  networkInfo: SyncNetworkInfo | null;
  session: LiveSyncSessionInfo | null;
  status: SyncConnectionStatus;
  errorMessage: string | null;
  participants: SyncParticipant[];
  conflict: SyncConflictInfo | null;
  lastSyncedAt: string | null;
  onProbeServer: (customBase?: string) => Promise<boolean>;
  onHostRoom: (opts?: {
    pin?: string;
    customRoomCode?: string;
    baseUrl?: string;
    visibility?: TableVisibility;
  }) => Promise<{ ok: boolean; roomCode?: string; error?: string }>;
  onDisconnect: () => void;
  onResolveConflictKeepRemote: () => void;
  onResolveConflictForceLocal: () => Promise<void>;
  onUpdateSessionPin: (pin: string) => void;
  onVerifySessionPin?: (pin: string) => Promise<{ ok: boolean; error?: string }>;
  onRetryPushSync?: () => Promise<void>;
  onCommitNickname?: () => void;
  onSwitchSessionRole: (role: SyncRole) => void;
  onUpdateTableMeta?: (patch: {
    status?: TableStatus;
    visibility?: TableVisibility;
  }) => Promise<{ ok: boolean; error?: string }>;
  onDeleteRoom?: () => Promise<{ ok: boolean; error?: string }>;
  isViewingSyncedRoom?: boolean;
  onSwitchToSyncedRoom?: () => void;
  /** Live desktop assistant connection metadata for this cloud room, if recently seen. */
  assistantClient?: AssistantClientInfo | null;
  /** Whether a desktop assistant (or live setup/telemetry) is active on this cloud room. */
  assistantConnected?: boolean;
  /** 桌面助手在给这桌自动算分：每晚自己换新，不需要手动归档 */
  autoScored?: boolean;
  /** 朋友只要看分：主按钮复制只读链接 */
  inviteViewOnly?: boolean;
  /** Joining a friend's table lives in the lobby; this dialog only shares the current table. */
  onGoToLobby?: () => void;
}

/**
 * 「分享这桌」: publish the current table and hand out a view-only link (friends watch the
 * totals on their phone) or an edit link (they help record). Joining by room code is in the lobby.
 */
export const LiveSyncModal: React.FC<LiveSyncModalProps> = ({
  open,
  onClose,
  activeRoomName,
  nickname,
  onNicknameChange,
  serverBaseUrl,
  onServerBaseUrlChange,
  serverOnline,
  serverHealth,
  networkInfo,
  session,
  status,
  errorMessage,
  participants,
  conflict,
  lastSyncedAt,
  onProbeServer,
  onHostRoom,
  onDisconnect,
  onResolveConflictKeepRemote,
  onResolveConflictForceLocal,
  onUpdateSessionPin,
  onVerifySessionPin,
  onRetryPushSync,
  onCommitNickname,
  onSwitchSessionRole,
  onUpdateTableMeta,
  onDeleteRoom,
  isViewingSyncedRoom = true,
  onSwitchToSyncedRoom,
  assistantClient = null,
  assistantConnected,
  autoScored = false,
  inviteViewOnly = false,
  onGoToLobby,
}) => {
  const [confirmDeleteArm, setConfirmDeleteArm] = useState(false);
  const [hostPin, setHostPin] = useState('');
  const [customRoomCode, setCustomRoomCode] = useState('');
  const [showHostOptions, setShowHostOptions] = useState(false);
  const [sessionPinDraft, setSessionPinDraft] = useState<string | null>(null);
  const [pinCheckBusy, setPinCheckBusy] = useState(false);
  const [pinVerifiedMsg, setPinVerifiedMsg] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [metaBusy, setMetaBusy] = useState(false);
  const [localMsg, setLocalMsg] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const [customShareOrigin, setCustomShareOrigin] = useState('');
  const [showAdvancedConn, setShowAdvancedConn] = useState(false);
  const [editQrDataUrl, setEditQrDataUrl] = useState<string>('');
  const [viewQrDataUrl, setViewQrDataUrl] = useState<string>('');

  const activeSessionCode = session?.roomCode ?? '';

  // Probe the server once per open / room switch and reset transient UI states.
  // Keep `onClose` out of these deps: the parent passes a new inline function on every
  // render, and the probe itself re-renders the parent, which used to loop the probe
  // forever (hundreds of /api requests per second while this dialog stayed open).
  useEffect(() => {
    if (!open) return;
    let active = true;
    const timer = setTimeout(() => {
      if (active) {
        setLocalMsg(null);
        setPinVerifiedMsg(null);
        setConfirmDeleteArm(false);
        setSessionPinDraft(null);
        void onProbeServer();
      }
    }, 0);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [activeSessionCode, open, onProbeServer]);

  // Escape closes the dialog (re-binding a key listener on re-render costs nothing).
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose, open]);

  const currentOrigin =
    typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1:8787';

  const currentPort =
    typeof window !== 'undefined' && window.location.port
      ? window.location.port
      : '';

  const candidateOrigins = useMemo(
    () =>
      buildShareOriginCandidates({
        currentOrigin,
        currentPort,
        networkInfo,
      }),
    [currentOrigin, currentPort, networkInfo]
  );

  const effectiveShareOrigin = useMemo(() => {
    const safeCustom = parseSafeHttpOrigin(customShareOrigin);
    if (safeCustom) return safeCustom;
    return candidateOrigins[0]?.origin ?? currentOrigin;
  }, [candidateOrigins, currentOrigin, customShareOrigin]);

  const isLocalhostShare = isLoopbackOrigin(effectiveShareOrigin);
  // The `npm run server` hint only makes sense to someone running the page locally.
  const isLocalDevPage = isLoopbackOrigin(currentOrigin);

  const editShareUrl = useMemo(() => {
    if (!session) return '';
    return buildShareRoomUrl({
      origin: effectiveShareOrigin,
      roomCode: session.roomCode,
      role: 'editor',
      syncServer: normalizeBaseUrl(session.serverBaseUrl) || undefined,
    });
  }, [effectiveShareOrigin, session]);

  const viewShareUrl = useMemo(() => {
    if (!session) return '';
    return buildShareRoomUrl({
      origin: effectiveShareOrigin,
      roomCode: session.roomCode,
      role: 'viewer',
      syncServer: normalizeBaseUrl(session.serverBaseUrl) || undefined,
    });
  }, [effectiveShareOrigin, session]);

  const isAssistantOnline = assistantConnected ?? Boolean(assistantClient);
  const hexAramConnectUri = useMemo(() => {
    if (!session) return '';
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

  useEffect(() => {
    if (!open || !editShareUrl || !viewShareUrl) return;
    let cancelled = false;
    void Promise.all([
      generateQrCodeDataUrl(editShareUrl),
      generateQrCodeDataUrl(viewShareUrl),
    ]).then(([editUrl, viewUrl]) => {
      if (!cancelled) {
        setEditQrDataUrl(editUrl);
        setViewQrDataUrl(viewUrl);
      }
    });
    return () => {
      cancelled = true;
    };
  }, [open, editShareUrl, viewShareUrl]);

  if (!open) return null;

  const copyText = async (key: string, value: string) => {
    const ok = await copyTextToClipboard(value);
    if (ok) {
      setCopiedKey(key);
      setLocalMsg(null);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1800);
    } else {
      setLocalMsg('复制失败，请长按或手动选中上方链接复制。');
    }
  };

  const handleHostSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (serverOnline === false) {
      setLocalMsg('云端服务暂时连不上，请稍后再试。');
      return;
    }
    setBusy(true);
    setLocalMsg(null);
    const res = await onHostRoom({
      pin: hostPin.trim() || undefined,
      customRoomCode: customRoomCode.trim() || undefined,
      baseUrl: serverBaseUrl,
      visibility: 'private',
    });
    setBusy(false);
    if (!res.ok) {
      setLocalMsg(res.error || '生成分享链接失败');
    }
  };

  const handleStatusToggle = async (nextStatus: TableStatus) => {
    if (!onUpdateTableMeta || metaBusy) return;
    setMetaBusy(true);
    setLocalMsg(null);
    const res = await onUpdateTableMeta({ status: nextStatus });
    setMetaBusy(false);
    if (!res.ok) {
      setLocalMsg(res.error || '更新房间状态失败');
    }
  };

  const pinValue = sessionPinDraft ?? session?.pin ?? '';
  const needsPinForMeta = Boolean(
    session?.hasPin && !session?.pin && !session?.hostToken
  );

  const renderQrCard = (opts: {
    keyName: string;
    title: string;
    hint: string;
    url: string;
    qrDataUrl: string;
    copyLabel: string;
    accent: 'gold' | 'green';
  }) => (
    <div
      className={`p-3.5 rounded-xl surface-recessed flex items-center gap-3.5 ${
        opts.accent === 'gold' ? 'border-[#d8b56c]/30' : 'border-emerald-400/25'
      }`}
    >
      <div className="w-24 h-24 sm:w-32 sm:h-32 rounded-xl bg-white p-1.5 shrink-0 flex items-center justify-center">
        {opts.qrDataUrl ? (
          <img
            src={opts.qrDataUrl}
            alt={`${opts.title}二维码`}
            width={128}
            height={128}
            className="w-full h-full object-contain"
          />
        ) : (
          <QrCode className="w-10 h-10 text-zinc-700" aria-hidden="true" />
        )}
      </div>
      <div className="space-y-1.5 min-w-0 flex-1">
        <div
          className={`font-semibold text-sm ${
            opts.accent === 'gold' ? 'text-[#f2dfb0]' : 'text-emerald-300'
          }`}
        >
          {opts.title}
        </div>
        <p className="text-zinc-400">{opts.hint}</p>
        <div
          translate="no"
          className="p-1.5 rounded-lg bg-[#0a0c10] text-[10px] font-mono text-zinc-400"
        >
          <div className="break-all line-clamp-2">{opts.url}</div>
        </div>
        <button
          type="button"
          onClick={() => void copyText(opts.keyName, opts.url)}
          className={`px-2.5 py-1 rounded-lg btn-ghost inline-flex items-center gap-1 cursor-pointer ${
            opts.accent === 'gold'
              ? 'border-[#d8b56c]/35 text-[#f2dfb0]'
              : 'border-emerald-400/35 text-emerald-200'
          }`}
        >
          {copiedKey === opts.keyName ? (
            <Check className="w-3 h-3" aria-hidden="true" />
          ) : (
            <Copy className="w-3 h-3" aria-hidden="true" />
          )}
          {copiedKey === opts.keyName ? '已复制' : opts.copyLabel}
        </button>
      </div>
    </div>
  );

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 backdrop-blur-md p-2.5 sm:p-5 overscroll-contain"
      role="dialog"
      aria-modal="true"
      aria-label="分享这桌"
    >
      <div className="w-full max-w-3xl max-h-[calc(100dvh-1.25rem)] sm:max-h-[90dvh] flex flex-col rounded-2xl surface-card border-[#d8b56c]/30 shadow-2xl overflow-hidden">
        {/* Header */}
        <div className="shrink-0 px-4 sm:px-5 py-3.5 border-b border-white/[0.08] flex items-center justify-between gap-3 bg-[#11131a]/95">
          <div className="flex items-center gap-2.5 min-w-0">
            <Share2
              aria-hidden="true"
              className={`w-4 h-4 shrink-0 ${
                status === 'connected' ? 'text-emerald-400' : 'text-[#e5c886]'
              }`}
            />
            <h2 className="text-sm sm:text-base font-semibold text-[#f5efe0] truncate">
              {session ? `分享这桌 · ${session.roomCode}` : '分享这桌'}
            </h2>
            {serverOnline ? (
              <span className="hidden sm:inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 shrink-0">
                <Wifi className="w-3 h-3" aria-hidden="true" />
                在线
              </span>
            ) : (
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-white/[0.06] border border-white/[0.12] text-amber-300 shrink-0">
                <WifiOff className="w-3 h-3" aria-hidden="true" />
                离线
              </span>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg hover:bg-white/[0.08] text-zinc-400 hover:text-zinc-100 transition-colors cursor-pointer"
            aria-label="关闭分享面板"
          >
            <X className="w-5 h-5" aria-hidden="true" />
          </button>
        </div>

        <div className="flex-1 min-h-0 p-4 sm:p-5 space-y-3.5 overflow-y-auto overscroll-contain text-xs">
          {/* Switch-back banner when user switched to a different local room */}
          {session && !isViewingSyncedRoom && onSwitchToSyncedRoom && (
            <div className="px-3.5 py-2.5 rounded-xl bg-[#d8b56c]/14 border border-[#d8b56c]/40 text-[#f2dfb0] flex flex-wrap items-center justify-between gap-2">
              <span>
                当前正在看其他本地房间，正在分享的是「{activeRoomName}」。
              </span>
              <button
                type="button"
                onClick={() => {
                  onSwitchToSyncedRoom();
                  onClose();
                }}
                className="px-3 py-1 rounded-lg btn-gold font-semibold cursor-pointer"
              >
                切回已联机桌
              </button>
            </div>
          )}

          {/* Error & Retry banner */}
          {(errorMessage || localMsg) && (
            <div
              role="alert"
              className="px-3.5 py-2.5 rounded-xl bg-rose-500/15 border border-rose-500/40 text-rose-200 flex flex-wrap items-center justify-between gap-2"
            >
              <div className="flex items-center gap-2">
                <AlertTriangle className="w-4 h-4 shrink-0" aria-hidden="true" />
                <span>{localMsg || errorMessage}</span>
              </div>
              {session && status === 'error' && onRetryPushSync && !needsPinForMeta && (
                <button
                  type="button"
                  onClick={() => void onRetryPushSync()}
                  className="px-2.5 py-1 rounded-lg bg-rose-500/25 hover:bg-rose-500/35 border border-rose-400/50 text-rose-100 font-semibold cursor-pointer"
                >
                  重试同步
                </button>
              )}
            </div>
          )}

          {pinVerifiedMsg && (
            <div
              role="status"
              className="px-3.5 py-2 rounded-xl bg-emerald-500/15 border border-emerald-400/40 text-emerald-200 flex items-center gap-2"
            >
              <Check className="w-4 h-4 shrink-0" aria-hidden="true" />
              <span>{pinVerifiedMsg}</span>
            </div>
          )}

          {/* Conflict recovery banner */}
          {conflict && (
            <div className="p-3.5 rounded-xl bg-[#d8b56c]/16 border border-[#d8b56c]/38 text-[#f5e3b3] space-y-2">
              <div className="font-bold flex items-center gap-1.5">
                <AlertTriangle className="w-4 h-4 text-[#e8cb8a]" aria-hidden="true" />
                检测到多人同时编辑冲突（服务器已更新至 v{conflict.latestVersion}）
              </div>
              <p className="text-[#f2dfb0]">
                为防止覆盖队友刚录好的对局，请选择保留哪一方：
              </p>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  onClick={onResolveConflictKeepRemote}
                  className="px-3 py-1.5 rounded-lg btn-gold font-bold cursor-pointer"
                >
                  拉取服务器最新版本 (v{conflict.latestVersion})
                </button>
                <button
                  type="button"
                  onClick={() => void onResolveConflictForceLocal()}
                  className="px-3 py-1.5 rounded-lg bg-rose-500/25 hover:bg-rose-500/35 border border-rose-400/50 text-rose-100 font-semibold cursor-pointer"
                >
                  以我本地数据强制覆盖服务器
                </button>
              </div>
            </div>
          )}

          {session ? (
            <div className="space-y-3.5">
              {/* Room code + group invite */}
              <div className="p-3.5 sm:p-4 rounded-xl bg-emerald-500/[0.08] border border-emerald-500/30 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-zinc-400">房号</span>
                    <span
                      translate="no"
                      className="px-3 py-0.5 rounded-lg bg-[#0a0c11] border border-[#d8b56c]/45 text-[#e8cb8a] font-mono text-base font-bold tracking-widest"
                    >
                      {session.roomCode}
                    </span>
                    <button
                      type="button"
                      onClick={() => void copyText('room_code', session.roomCode)}
                      className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-200 inline-flex items-center gap-1 cursor-pointer"
                    >
                      {copiedKey === 'room_code' ? (
                        <Check className="w-3.5 h-3.5 text-emerald-400" aria-hidden="true" />
                      ) : (
                        <Copy className="w-3.5 h-3.5" aria-hidden="true" />
                      )}
                      {copiedKey === 'room_code' ? '已复制' : '复制房号'}
                    </button>
                    <span className="text-zinc-400 tabular-nums">
                      {activeRoomName} · {participants.length}台在线
                    </span>
                    {session.status === 'settled' && (
                      <span className="px-2 py-0.5 rounded-full bg-[#d8b56c]/15 text-[#f2dfb0] border border-[#d8b56c]/35">
                        已清分归档
                      </span>
                    )}
                  </div>

                  <button
                    type="button"
                    onClick={() =>
                      void copyText(
                        'invite_msg',
                        buildInviteMessage({
                          roomName: activeRoomName,
                          roomCode: session.roomCode,
                          shareUrl: inviteViewOnly ? viewShareUrl : editShareUrl,
                          hasPin: session.hasPin,
                          viewOnly: inviteViewOnly,
                        })
                      )
                    }
                    className="px-3 py-1.5 rounded-lg btn-gold font-semibold inline-flex items-center gap-1.5 cursor-pointer"
                  >
                    {copiedKey === 'invite_msg' ? (
                      <Check className="w-3.5 h-3.5" aria-hidden="true" />
                    ) : (
                      <Copy className="w-3.5 h-3.5" aria-hidden="true" />
                    )}
                    {copiedKey === 'invite_msg'
                      ? '已复制邀请文案'
                      : inviteViewOnly
                      ? '复制看分邀请'
                      : '复制开黑群邀请文案'}
                  </button>
                </div>

                {session.role === 'editor' && (
                  <div className="pt-2.5 border-t border-white/[0.08] flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-zinc-300">
                    <p className="flex items-start gap-1.5 min-w-0">
                      {isAssistantOnline ? (
                        <Monitor className="w-3.5 h-3.5 mt-0.5 shrink-0 text-emerald-400" aria-hidden="true" />
                      ) : (
                        <Download className="w-3.5 h-3.5 mt-0.5 shrink-0 text-[#e5c886]" aria-hidden="true" />
                      )}
                      <span>
                        {isAssistantOnline ? (
                          `桌面助手已连本桌${assistantClient?.version && !assistantClient.isLegacy ? `（v${assistantClient.version}）` : ''}，每局战绩会自动推过来。`
                        ) : (
                          <>
                            用桌面助手的话：
                            <span className="hidden sm:inline">点右侧一键拉起，或在</span>
                            <span className="sm:hidden">在电脑端</span>
                            助手右上「☁ 手机同看」（管理 → 云端多设备同步）填这个房号，每局战绩会自动推到这桌。
                          </>
                        )}
                      </span>
                    </p>
                    {hexAramConnectUri && !isAssistantOnline && (
                      <a
                        href={hexAramConnectUri}
                        className="hidden sm:inline-flex items-center gap-1 px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/35 text-[#f2dfb0] font-medium shrink-0"
                        title="已安装 Windows 桌面助手时，点击即可自动拉起并绑定本桌"
                      >
                        <ExternalLink className="w-3 h-3" aria-hidden="true" />
                        一键连桌面助手
                      </a>
                    )}
                  </div>
                )}

                {/* Inline PIN verification bar when room has PIN */}
                {session.hasPin && session.role === 'editor' && (
                  <form
                    onSubmit={async (e) => {
                      e.preventDefault();
                      const candidate = pinValue.trim();
                      if (!candidate) return;
                      if (onVerifySessionPin) {
                        setPinCheckBusy(true);
                        setLocalMsg(null);
                        setPinVerifiedMsg(null);
                        const res = await onVerifySessionPin(candidate);
                        setPinCheckBusy(false);
                        if (res.ok) {
                          setSessionPinDraft(null);
                          setPinVerifiedMsg('编辑口令验证通过，可以一起记分了！');
                        } else {
                          setLocalMsg(res.error || '编辑口令错误');
                        }
                      } else {
                        onUpdateSessionPin(candidate);
                      }
                    }}
                    className="pt-2.5 border-t border-white/[0.08] flex flex-wrap items-center gap-2"
                  >
                    <span className="inline-flex items-center gap-1 text-[#f2dfb0]">
                      <Lock className="w-3.5 h-3.5" aria-hidden="true" />
                      {session.pin ? '编辑口令已验证' : '需要编辑口令 PIN：'}
                    </span>
                    <input
                      type="password"
                      value={pinValue}
                      onChange={(e) => {
                        setSessionPinDraft(e.target.value);
                        setPinVerifiedMsg(null);
                      }}
                      placeholder="输入口令 PIN"
                      aria-label="房间编辑口令 PIN"
                      className="w-28 px-2.5 py-1 rounded-lg input-luxe border-[#d8b56c]/40 text-[#f2dfb0]"
                    />
                    <button
                      type="submit"
                      disabled={pinCheckBusy || !pinValue.trim()}
                      className="px-2.5 py-1 rounded-lg bg-[#d8b56c]/16 hover:bg-[#d8b56c]/24 border border-[#d8b56c]/38 text-[#f2dfb0] font-semibold cursor-pointer disabled:opacity-40"
                    >
                      {pinCheckBusy ? '验证中…' : '验证口令'}
                    </button>
                  </form>
                )}
              </div>

              {/* QR codes: watching first (what most friends want), then helping to record */}
              <div className="space-y-2.5">
                {isLocalhostShare && (
                  <div className="px-3 py-2 rounded-lg bg-[#d8b56c]/12 border border-[#d8b56c]/35 text-[#f2dfb0] text-[11px]">
                    当前链接指向 <code>localhost/127.0.0.1</code>，别的设备打不开。请用公网域名（如 <code>https://hd.thewzy.com</code>）打开本页再分享。
                  </div>
                )}

                {(!networkInfo || networkInfo.mode !== 'cloud') && candidateOrigins.length > 1 && (
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-zinc-400 inline-flex items-center gap-1">
                      <Smartphone className="w-3.5 h-3.5" aria-hidden="true" />
                      扫码地址：
                    </span>
                    <select
                      value={
                        candidateOrigins.some((c) => c.origin === effectiveShareOrigin)
                          ? effectiveShareOrigin
                          : '__custom__'
                      }
                      onChange={(e) => {
                        if (e.target.value !== '__custom__') {
                          setCustomShareOrigin(e.target.value);
                        }
                      }}
                      aria-label="选择扫码访问地址"
                      className="max-w-full min-w-0 px-2.5 py-1 rounded-lg input-luxe text-zinc-200 truncate"
                    >
                      {candidateOrigins.map((c) => (
                        <option key={c.origin} value={c.origin}>
                          {c.label}
                        </option>
                      ))}
                    </select>
                  </div>
                )}

                <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                  {renderQrCard({
                    keyName: 'view_url',
                    title: '朋友看分（只读）',
                    hint: '扫码直接看今晚总分和清分方案，改不了数据。',
                    url: viewShareUrl,
                    qrDataUrl: viewQrDataUrl,
                    copyLabel: '复制只读链接',
                    accent: 'gold',
                  })}
                  {renderQrCard({
                    keyName: 'edit_url',
                    title: '一起记分（能改）',
                    hint: '给帮忙录分的队友，能记一局、改名字。',
                    url: editShareUrl,
                    qrDataUrl: editQrDataUrl,
                    copyLabel: '复制协作链接',
                    accent: 'green',
                  })}
                </div>
              </div>

              {/* Online devices + table controls */}
              <div className="p-3.5 rounded-xl surface-recessed space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-zinc-400 inline-flex items-center gap-1 mr-1">
                      <Users className="w-3.5 h-3.5 text-[#e5c886]" aria-hidden="true" />
                      在线 ({participants.length})：
                    </span>
                    {participants.length === 0 ? (
                      <span className="text-zinc-500">同步中…</span>
                    ) : (
                      participants.map((p) => (
                        <span
                          key={p.clientId}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-[#12151d] border border-white/[0.08] text-zinc-200"
                        >
                          <span className="w-1.5 h-1.5 rounded-full bg-emerald-400" />
                          <span>{p.nickname}</span>
                          <span className="text-[10px] text-zinc-500">
                            {p.role === 'viewer' ? '看分' : '记分'}
                          </span>
                        </span>
                      ))
                    )}
                  </div>
                  {lastSyncedAt && (
                    <span className="text-[11px] text-zinc-500 tabular-nums">
                      v{session.version} · {new Date(lastSyncedAt).toLocaleTimeString('zh-CN')}
                    </span>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2 pt-2 border-t border-white/[0.07]">
                  <div
                    className="inline-flex rounded-lg bg-[#0a0c11] p-0.5 border border-white/[0.08]"
                    role="group"
                    aria-label="本机身份"
                  >
                    <button
                      type="button"
                      onClick={() => onSwitchSessionRole('editor')}
                      className={`px-2.5 py-1 rounded-md cursor-pointer ${
                        session.role === 'editor'
                          ? 'bg-emerald-500/25 text-emerald-200 font-semibold'
                          : 'text-zinc-400'
                      }`}
                    >
                      本机记分
                    </button>
                    <button
                      type="button"
                      onClick={() => onSwitchSessionRole('viewer')}
                      className={`px-2.5 py-1 rounded-md cursor-pointer inline-flex items-center gap-1 ${
                        session.role === 'viewer'
                          ? 'bg-[#d8b56c]/14 text-[#e8cb8a] font-semibold'
                          : 'text-zinc-400'
                      }`}
                    >
                      <Eye className="w-3 h-3" aria-hidden="true" /> 本机只看
                    </button>
                  </div>

                  {onUpdateTableMeta &&
                    session.role === 'editor' &&
                    (!autoScored || session.status === 'settled') && (
                    <button
                      type="button"
                      disabled={metaBusy || needsPinForMeta}
                      title={needsPinForMeta ? '请先验证编辑口令 PIN' : undefined}
                      onClick={() =>
                        void handleStatusToggle(
                          session.status === 'settled' ? 'open' : 'settled'
                        )
                      }
                      className="px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/35 text-[#f2dfb0] disabled:opacity-40 cursor-pointer"
                    >
                      {session.status === 'settled'
                        ? '重新开启算分'
                        : '标记本桌已清分归档'}
                    </button>
                  )}

                  <div className="flex items-center gap-1.5 ml-auto">
                    <button
                      type="button"
                      onClick={() => {
                        setConfirmDeleteArm(false);
                        setEditQrDataUrl('');
                        setViewQrDataUrl('');
                        onDisconnect();
                      }}
                      title="本机不再同步这桌（云端数据和别人的链接不受影响）"
                      className="px-2.5 py-1 rounded-lg btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Unplug className="w-3.5 h-3.5" aria-hidden="true" /> 断开联机
                    </button>
                    {onDeleteRoom &&
                      session.role === 'editor' &&
                      (Boolean(session.hostToken) ||
                        (session.hasPin && Boolean(session.pin))) && (
                        <button
                          type="button"
                          disabled={busy}
                          onClick={async () => {
                            if (!confirmDeleteArm) {
                              setConfirmDeleteArm(true);
                              setTimeout(() => setConfirmDeleteArm(false), 4000);
                              return;
                            }
                            setBusy(true);
                            setLocalMsg(null);
                            const res = await onDeleteRoom();
                            setBusy(false);
                            setConfirmDeleteArm(false);
                            if (!res.ok) {
                              setLocalMsg(res.error || '解散云端房间失败');
                            }
                          }}
                          className="px-2.5 py-1 rounded-lg bg-rose-500/20 hover:bg-rose-500/35 border border-rose-500/45 text-rose-200 cursor-pointer disabled:opacity-40"
                        >
                          {confirmDeleteArm ? '再次点击确认解散' : '解散云端桌'}
                        </button>
                      )}
                  </div>
                </div>
              </div>
            </div>
          ) : (
            /* NOT SHARED YET: one button */
            <div className="space-y-3">
              <form
                onSubmit={handleHostSubmit}
                className="p-4 rounded-xl surface-recessed border-[#d8b56c]/25 space-y-3"
              >
                <div className="font-semibold text-[#f5efe0] text-sm">
                  把「{activeRoomName}」发到云端，生成分享链接和二维码
                </div>
                <p className="text-zinc-400 leading-relaxed">
                  朋友扫码就能在手机上看今晚总分和清分方案；想帮忙记分的队友用协作链接。
                </p>

                {serverOnline === false && (
                  <div className="p-2.5 rounded-lg bg-[#d8b56c]/12 border border-[#d8b56c]/30 text-[#f2dfb0] space-y-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1.5">
                        <WifiOff className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                        云端服务暂时连不上，可以先在本机记分，稍后再分享。
                      </span>
                      <button
                        type="button"
                        onClick={() => void onProbeServer(serverBaseUrl)}
                        className="px-2 py-1 rounded btn-ghost text-[#e8cb8a] inline-flex items-center gap-1 cursor-pointer"
                      >
                        <RefreshCw className="w-3 h-3" aria-hidden="true" /> 重试
                      </button>
                    </div>
                    {isLocalDevPage && (
                      <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-[#d8b56c]/20">
                        <span className="inline-flex items-center gap-1.5">
                          <Server className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                          本地调试可运行{' '}
                          <code className="px-1.5 py-0.5 rounded bg-[#12151f] text-[#e8cb8a]">
                            npm run server
                          </code>
                        </span>
                        <button
                          type="button"
                          onClick={() => void copyText('cmd_server', 'npm run server')}
                          className="px-2 py-1 rounded btn-ghost text-[#e8cb8a] inline-flex items-center gap-1 cursor-pointer"
                        >
                          {copiedKey === 'cmd_server' ? (
                            <Check className="w-3 h-3" aria-hidden="true" />
                          ) : (
                            <Copy className="w-3 h-3" aria-hidden="true" />
                          )}
                          复制命令
                        </button>
                      </div>
                    )}
                  </div>
                )}

                <button
                  type="button"
                  onClick={() => setShowHostOptions((v) => !v)}
                  className="inline-flex items-center gap-1 text-zinc-400 hover:text-[#e8cb8a] cursor-pointer"
                >
                  {showHostOptions ? '收起' : '设编辑口令 / 自定义房号（可选）'}
                  {showHostOptions ? (
                    <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
                  ) : (
                    <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
                  )}
                </button>
                {showHostOptions && (
                  <div className="grid grid-cols-2 gap-2">
                    <input
                      type="text"
                      value={hostPin}
                      onChange={(e) => setHostPin(e.target.value)}
                      placeholder="编辑口令 PIN (可选)"
                      aria-label="编辑口令 PIN"
                      maxLength={16}
                      className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100"
                    />
                    <input
                      type="text"
                      value={customRoomCode}
                      onChange={(e) => setCustomRoomCode(e.target.value.toUpperCase())}
                      placeholder="自定义房号 (可选)"
                      aria-label="自定义房间码"
                      maxLength={16}
                      className="w-full px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100 font-mono uppercase"
                    />
                  </div>
                )}

                <button
                  type="submit"
                  disabled={busy || serverOnline === false}
                  className="w-full py-2.5 rounded-xl btn-gold disabled:opacity-45 font-semibold cursor-pointer"
                >
                  {busy
                    ? '正在生成分享链接…'
                    : serverOnline === false
                    ? '云端服务离线（暂无法分享）'
                    : '生成分享链接和二维码'}
                </button>
              </form>

              {onGoToLobby && (
                <div className="px-4 py-3 rounded-xl surface-recessed flex flex-wrap items-center justify-between gap-2">
                  <span className="text-zinc-400">要进朋友的房间？</span>
                  <button
                    type="button"
                    onClick={() => {
                      onGoToLobby();
                      onClose();
                    }}
                    className="px-3 py-1.5 rounded-lg btn-ghost text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
                  >
                    去大厅输入房号
                    <ArrowRight className="w-3.5 h-3.5" aria-hidden="true" />
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Collapsible connection & nickname settings */}
          <div className="pt-2 border-t border-white/[0.07] space-y-2.5">
            <button
              type="button"
              onClick={() => setShowAdvancedConn((v) => !v)}
              className="w-full flex items-center justify-between text-[11px] text-zinc-400 hover:text-[#e8cb8a] cursor-pointer"
            >
              <span>
                显示昵称：{nickname || '队友'}
                {serverOnline && serverHealth ? ' · 服务在线' : ' · 连接设置'}
              </span>
              <span className="inline-flex items-center gap-1">
                {showAdvancedConn ? '收起设置' : '高级设置'}
                {showAdvancedConn ? (
                  <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
                ) : (
                  <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
                )}
              </span>
            </button>

            {showAdvancedConn && (
              <div className="p-3 rounded-xl surface-recessed space-y-2.5">
                <div className="grid grid-cols-1 md:grid-cols-2 gap-2">
                  <label className="flex items-center gap-2">
                    <span className="text-zinc-400 whitespace-nowrap">我的昵称:</span>
                    <input
                      type="text"
                      value={nickname}
                      onChange={(e) => onNicknameChange(e.target.value)}
                      onBlur={() => onCommitNickname?.()}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          onCommitNickname?.();
                        }
                      }}
                      placeholder="如：大飞"
                      className="flex-1 px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100"
                    />
                  </label>
                  <div className="flex items-center gap-1.5">
                    <input
                      type="text"
                      value={serverBaseUrl}
                      onChange={(e) => onServerBaseUrlChange(e.target.value)}
                      placeholder="同步服务地址（默认留空）"
                      aria-label="同步服务地址"
                      className="flex-1 px-2.5 py-1.5 rounded-lg input-luxe text-zinc-100"
                    />
                    <button
                      type="button"
                      onClick={() => void onProbeServer(serverBaseUrl)}
                      className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-200 inline-flex items-center gap-1 cursor-pointer shrink-0"
                    >
                      <RefreshCw className="w-3 h-3" aria-hidden="true" /> 检测服务
                    </button>
                  </div>
                </div>

                {session && (
                  <label className="flex items-center gap-2">
                    <span className="text-zinc-400 whitespace-nowrap">自定义分享域名:</span>
                    <input
                      type="text"
                      value={customShareOrigin}
                      onChange={(e) => setCustomShareOrigin(e.target.value)}
                      placeholder={`默认 ${effectiveShareOrigin}`}
                      className="flex-1 px-2.5 py-1.5 rounded-lg input-luxe text-zinc-200"
                    />
                  </label>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
