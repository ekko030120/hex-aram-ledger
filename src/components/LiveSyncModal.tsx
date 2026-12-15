import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Eye,
  Globe,
  Lock,
  QrCode,
  Radio,
  RefreshCw,
  Server,
  Smartphone,
  Unplug,
  Users,
  Wifi,
  WifiOff,
  X,
} from 'lucide-react';
import {
  buildInviteMessage,
  buildShareOriginCandidates,
  buildShareRoomUrl,
  extractJoinInfoFromInput,
  generateQrCodeDataUrl,
  isLoopbackOrigin,
  normalizeBaseUrl,
  parseSafeHttpOrigin,
} from '../sync/syncClient';
import {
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
  onJoinRoom: (opts: {
    roomCode: string;
    role?: SyncRole;
    pin?: string;
    baseUrl?: string;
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
}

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
  onJoinRoom,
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
}) => {
  const [confirmDeleteArm, setConfirmDeleteArm] = useState(false);
  const [hostPin, setHostPin] = useState('');
  const [hostVisibility, setHostVisibility] = useState<TableVisibility>('private');
  const [customRoomCode, setCustomRoomCode] = useState('');
  const [joinCode, setJoinCode] = useState('');
  const [joinRole, setJoinRole] = useState<SyncRole>('editor');
  const [joinPin, setJoinPin] = useState('');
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

  // Probe server & bind Escape when open; reset transient UI states cleanly on close or room switch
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
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      active = false;
      clearTimeout(timer);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [activeSessionCode, onClose, open, onProbeServer]);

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
      setLocalMsg('当前未检测到云端同步服务，请先点击「检测服务」或稍后再试。');
      return;
    }
    setBusy(true);
    setLocalMsg(null);
    const res = await onHostRoom({
      pin: hostPin.trim() || undefined,
      customRoomCode: customRoomCode.trim() || undefined,
      baseUrl: serverBaseUrl,
      visibility: hostVisibility,
    });
    setBusy(false);
    if (!res.ok) {
      setLocalMsg(res.error || '创建联机房间失败');
    }
  };

  const handleJoinSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const extracted = extractJoinInfoFromInput(joinCode);
    if (!extracted.roomCode) {
      setLocalMsg('请输入有效的 4~16 位房间码或邀请链接。');
      return;
    }
    setBusy(true);
    setLocalMsg(null);
    const res = await onJoinRoom({
      roomCode: extracted.roomCode,
      role: extracted.role ?? joinRole,
      pin: joinPin.trim() || undefined,
      baseUrl: extracted.syncServer ?? serverBaseUrl,
    });
    setBusy(false);
    if (!res.ok) {
      setLocalMsg(res.error || '加入联机房间失败');
    }
  };

  const handleMetaUpdate = async (patch: {
    status?: TableStatus;
    visibility?: TableVisibility;
  }) => {
    if (!onUpdateTableMeta || metaBusy) return;
    setMetaBusy(true);
    setLocalMsg(null);
    const res = await onUpdateTableMeta(patch);
    setMetaBusy(false);
    if (!res.ok) {
      setLocalMsg(res.error || '更新房间状态失败');
    }
  };

  const pinValue = sessionPinDraft ?? session?.pin ?? '';
  const needsPinForMeta = Boolean(
    session?.hasPin && !session?.pin && !session?.hostToken
  );
  const showConnDrawer = showAdvancedConn || serverOnline === false;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 backdrop-blur-md p-2.5 sm:p-5 overscroll-contain"
      role="dialog"
      aria-modal="true"
      aria-label="多人跨设备实时联机房间"
    >
      <div className="w-full max-w-3xl max-h-[calc(100dvh-1.25rem)] sm:max-h-[90dvh] flex flex-col rounded-2xl surface-card border-[#d8b56c]/30 shadow-2xl overflow-hidden">
        {/* Compact Modal Header */}
        <div className="shrink-0 px-4 sm:px-5 py-3.5 border-b border-white/[0.08] flex items-center justify-between gap-3 bg-[#11131a]/95">
          <div className="flex items-center gap-2.5 min-w-0">
            <Radio
              aria-hidden="true"
              className={`w-4 h-4 shrink-0 ${
                status === 'connected' ? 'text-emerald-400' : 'text-[#e5c886]'
              }`}
            />
            <h2 className="text-sm sm:text-base font-semibold text-[#f5efe0] truncate">
              {session ? `联机房间 · ${session.roomCode}` : '多人跨设备实时联机房间'}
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
            aria-label="关闭联机面板"
          >
            <X className="w-5 h-5" aria-hidden="true" />
          </button>
        </div>

        <div className="flex-1 min-h-0 p-4 sm:p-5 space-y-3.5 overflow-y-auto overscroll-contain text-xs">
          {/* Switch-back banner when user switched to a different local room */}
          {session && !isViewingSyncedRoom && onSwitchToSyncedRoom && (
            <div className="px-3.5 py-2.5 rounded-xl bg-[#d8b56c]/14 border border-[#d8b56c]/40 text-[#f2dfb0] flex flex-wrap items-center justify-between gap-2">
              <span>
                当前正在看其他本地房间，已联机的云端桌是「{activeRoomName}」。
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
                  以我本地账本强制覆盖服务器
                </button>
              </div>
            </div>
          )}

          {/* CONNECTED VIEW: Room Code + Invite + QR FIRST! */}
          {session ? (
            <div className="space-y-3.5">
              {/* Primary Invite Header */}
              <div className="p-3.5 sm:p-4 rounded-xl bg-emerald-500/[0.08] border border-emerald-500/30 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex flex-wrap items-center gap-2">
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
                        已结算封账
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
                          shareUrl: editShareUrl,
                          hasPin: session.hasPin,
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
                    {copiedKey === 'invite_msg' ? '已复制邀请文案' : '复制微信群邀请文案'}
                  </button>
                </div>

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
                          setPinVerifiedMsg('编辑口令验证通过，已解锁协作同步！');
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

              {/* QR Codes IMMEDIATELY visible */}
              <div className="space-y-2.5">
                {isLocalhostShare && (
                  <div className="px-3 py-2 rounded-lg bg-[#d8b56c]/12 border border-[#d8b56c]/35 text-[#f2dfb0] text-[11px]">
                    当前链接指向 <code>localhost/127.0.0.1</code>，异地好友无法访问。请使用公网域名（如 <code>https://hd.thewzy.com</code>）。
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
                  {/* Collaborator QR */}
                  <div className="p-3.5 rounded-xl surface-recessed border-emerald-400/25 flex items-center gap-3.5">
                    <div className="w-28 h-28 sm:w-32 sm:h-32 rounded-xl bg-white p-1.5 shrink-0 flex items-center justify-center">
                      {editQrDataUrl ? (
                        <img
                          src={editQrDataUrl}
                          alt="队友协作扫码二维码"
                          width={128}
                          height={128}
                          className="w-full h-full object-contain"
                        />
                      ) : (
                        <QrCode className="w-10 h-10 text-zinc-700" aria-hidden="true" />
                      )}
                    </div>
                    <div className="space-y-2 min-w-0 flex-1">
                      <div className="font-semibold text-emerald-300">
                        队友协作扫码（同看 + 同录）
                      </div>
                      <div
                        translate="no"
                        className="p-1.5 rounded-lg bg-[#0a0c10] text-[10px] font-mono text-zinc-400"
                      >
                        <div className="break-all line-clamp-2">{editShareUrl}</div>
                      </div>
                      <button
                        type="button"
                        onClick={() => void copyText('edit_url', editShareUrl)}
                        className="px-2.5 py-1 rounded-lg btn-ghost border-emerald-400/35 text-emerald-200 inline-flex items-center gap-1 cursor-pointer"
                      >
                        {copiedKey === 'edit_url' ? (
                          <Check className="w-3 h-3" aria-hidden="true" />
                        ) : (
                          <Copy className="w-3 h-3" aria-hidden="true" />
                        )}
                        {copiedKey === 'edit_url' ? '已复制' : '复制协作链接'}
                      </button>
                    </div>
                  </div>

                  {/* Viewer QR */}
                  <div className="p-3.5 rounded-xl surface-recessed border-[#d8b56c]/25 flex items-center gap-3.5">
                    <div className="w-28 h-28 sm:w-32 sm:h-32 rounded-xl bg-white p-1.5 shrink-0 flex items-center justify-center">
                      {viewQrDataUrl ? (
                        <img
                          src={viewQrDataUrl}
                          alt="观战只读扫码二维码"
                          width={128}
                          height={128}
                          className="w-full h-full object-contain"
                        />
                      ) : (
                        <QrCode className="w-10 h-10 text-zinc-700" aria-hidden="true" />
                      )}
                    </div>
                    <div className="space-y-2 min-w-0 flex-1">
                      <div className="font-semibold text-[#e8cb8a]">
                        观战/老板只读扫码（实时看账）
                      </div>
                      <div
                        translate="no"
                        className="p-1.5 rounded-lg bg-[#0a0c10] text-[10px] font-mono text-zinc-400"
                      >
                        <div className="break-all line-clamp-2">{viewShareUrl}</div>
                      </div>
                      <button
                        type="button"
                        onClick={() => void copyText('view_url', viewShareUrl)}
                        className="px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/35 text-[#f2dfb0] inline-flex items-center gap-1 cursor-pointer"
                      >
                        {copiedKey === 'view_url' ? (
                          <Check className="w-3 h-3" aria-hidden="true" />
                        ) : (
                          <Copy className="w-3 h-3" aria-hidden="true" />
                        )}
                        {copiedKey === 'view_url' ? '已复制' : '复制只读链接'}
                      </button>
                    </div>
                  </div>
                </div>
              </div>

              {/* Online Devices + Room Controls */}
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
                            {p.role === 'viewer' ? '观战' : '协作'}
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
                  <div className="inline-flex rounded-lg bg-[#0a0c11] p-0.5 border border-white/[0.08]">
                    <button
                      type="button"
                      onClick={() => onSwitchSessionRole('editor')}
                      className={`px-2.5 py-1 rounded-md cursor-pointer ${
                        session.role === 'editor'
                          ? 'bg-emerald-500/25 text-emerald-200 font-semibold'
                          : 'text-zinc-400'
                      }`}
                    >
                      协作同录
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
                      <Eye className="w-3 h-3" aria-hidden="true" /> 只读观战
                    </button>
                  </div>

                  {onUpdateTableMeta && session.role === 'editor' && (
                    <>
                      <button
                        type="button"
                        disabled={metaBusy || needsPinForMeta}
                        title={needsPinForMeta ? '请先验证编辑口令 PIN' : undefined}
                        onClick={() =>
                          void handleMetaUpdate({
                            visibility:
                              session.visibility === 'public' ? 'private' : 'public',
                          })
                        }
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg btn-ghost text-zinc-200 disabled:opacity-40 cursor-pointer"
                      >
                        {session.visibility === 'public' ? (
                          <>
                            <Globe className="w-3 h-3 text-[#e8cb8a]" aria-hidden="true" />
                            大厅公开
                          </>
                        ) : (
                          <>
                            <Lock className="w-3 h-3 text-emerald-300" aria-hidden="true" />
                            私密桌
                          </>
                        )}
                      </button>
                      <button
                        type="button"
                        disabled={metaBusy || needsPinForMeta}
                        title={needsPinForMeta ? '请先验证编辑口令 PIN' : undefined}
                        onClick={() =>
                          void handleMetaUpdate({
                            status: session.status === 'settled' ? 'open' : 'settled',
                          })
                        }
                        className="px-2.5 py-1 rounded-lg btn-ghost border-[#d8b56c]/35 text-[#f2dfb0] disabled:opacity-40 cursor-pointer"
                      >
                        {session.status === 'settled'
                          ? '重新开启记账'
                          : '标记本桌已结算封账'}
                      </button>
                    </>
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
            /* DISCONNECTED VIEW: Host or Join */
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3.5">
              <form
                onSubmit={handleHostSubmit}
                className="p-4 rounded-xl surface-recessed border-[#d8b56c]/25 space-y-3"
              >
                <div className="font-semibold text-[#e8cb8a] text-sm">
                  1. 房主发起联机（将当前桌发布为云端桌）
                </div>
                <p className="text-zinc-400">
                  当前桌：<strong className="text-zinc-100">{activeRoomName}</strong>
                </p>
                <div className="grid grid-cols-2 gap-2">
                  <button
                    type="button"
                    onClick={() => setHostVisibility('private')}
                    className={`py-1.5 rounded-lg border cursor-pointer ${
                      hostVisibility === 'private'
                        ? 'bg-emerald-500/18 border-emerald-400/45 text-emerald-200 font-medium'
                        : 'input-luxe text-zinc-400'
                    }`}
                  >
                    <Lock className="w-3.5 h-3.5 inline mr-1" aria-hidden="true" />
                    私密桌
                  </button>
                  <button
                    type="button"
                    onClick={() => setHostVisibility('public')}
                    className={`py-1.5 rounded-lg border cursor-pointer ${
                      hostVisibility === 'public'
                        ? 'bg-[#d8b56c]/16 border-[#d8b56c]/45 text-[#f5e3b3] font-medium'
                        : 'input-luxe text-zinc-400'
                    }`}
                  >
                    <Globe className="w-3.5 h-3.5 inline mr-1" aria-hidden="true" />
                    大厅公开
                  </button>
                </div>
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
                <button
                  type="submit"
                  disabled={busy || serverOnline === false}
                  className="w-full py-2.5 rounded-xl btn-gold disabled:opacity-45 font-semibold cursor-pointer"
                >
                  {busy
                    ? '正在创建联机房间…'
                    : serverOnline === false
                    ? '云端服务离线（暂无法联机）'
                    : '开启多人实时联机 & 生成二维码'}
                </button>
              </form>

              <form
                onSubmit={handleJoinSubmit}
                className="p-4 rounded-xl surface-recessed border-white/[0.1] space-y-3"
              >
                <div className="font-semibold text-[#e8cb8a] text-sm">
                  2. 队友输入房号加入
                </div>
                <input
                  type="text"
                  required
                  value={joinCode}
                  onChange={(e) => setJoinCode(e.target.value.toUpperCase())}
                  placeholder="输入 6 位房间码或粘贴邀请链接…"
                  aria-label="房间码"
                  className="w-full px-3 py-2 rounded-lg input-luxe text-[#f2dfb0] font-mono uppercase tracking-wider"
                />
                <div className="grid grid-cols-2 gap-2">
                  <select
                    aria-label="加入身份"
                    value={joinRole}
                    onChange={(e) => setJoinRole(e.target.value as SyncRole)}
                    className="w-full px-2.5 py-1.5 rounded-lg input-luxe"
                  >
                    <option value="editor">协作同录</option>
                    <option value="viewer">仅观战只读</option>
                  </select>
                  <input
                    type="password"
                    value={joinPin}
                    onChange={(e) => setJoinPin(e.target.value)}
                    placeholder="口令 PIN（若有）"
                    aria-label="房间口令 PIN"
                    className="w-full px-2.5 py-1.5 rounded-lg input-luxe"
                  />
                </div>
                <button
                  type="submit"
                  disabled={busy || !joinCode.trim() || serverOnline === false}
                  className="w-full py-2.5 rounded-xl bg-white/[0.1] hover:bg-white/[0.16] border border-white/[0.15] disabled:opacity-40 text-white font-semibold cursor-pointer transition-colors"
                >
                  {busy ? '正在连接房间…' : '加入联机房间'}
                </button>
              </form>
            </div>
          )}

          {/* Collapsible Connection & Nickname Footer (auto-open when offline) */}
          <div className="pt-2 border-t border-white/[0.07] space-y-2.5">
            <button
              type="button"
              onClick={() => setShowAdvancedConn((v) => !v)}
              className="w-full flex items-center justify-between text-[11px] text-zinc-400 hover:text-[#e8cb8a] cursor-pointer"
            >
              <span>
                显示昵称：{nickname || '队友'}
                {serverOnline && serverHealth
                  ? ` · 服务在线 (${serverHealth.activeRooms}桌)`
                  : ' · 连接与服务器设置'}
              </span>
              <span className="inline-flex items-center gap-1">
                {showConnDrawer ? '收起设置' : '高级设置'}
                {showConnDrawer ? (
                  <ChevronUp className="w-3.5 h-3.5" aria-hidden="true" />
                ) : (
                  <ChevronDown className="w-3.5 h-3.5" aria-hidden="true" />
                )}
              </span>
            </button>

            {showConnDrawer && (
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

                {serverOnline === false && (
                  <div className="p-2.5 rounded-lg bg-[#d8b56c]/14 border border-[#d8b56c]/35 text-[#f2dfb0] flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      <Server className="w-4 h-4 shrink-0" aria-hidden="true" />
                      <span>
                        未检测到同步后端。本地调试可运行{' '}
                        <code className="px-1.5 py-0.5 rounded bg-[#12151f] text-[#e8cb8a]">
                          npm run server
                        </code>
                      </span>
                    </div>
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
          </div>
        </div>
      </div>
    </div>
  );
};
