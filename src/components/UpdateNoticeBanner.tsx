import React, { useEffect, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Copy,
  Download,
  ExternalLink,
  RefreshCw,
  ShieldCheck,
  Sparkles,
  X,
} from 'lucide-react';
import {
  compareSemver,
  formatReleaseSizeMB,
  isNewerSemver,
  isNoticeActive,
  resolveDesktopDownloadHref,
  resolveDesktopShareDownloadUrl,
} from '../sync/releaseUtils';
import {
  AssistantClientInfo,
  DesktopReleaseInfo,
  DownloadArtifactInfo,
  ReleaseNotice,
} from '../sync/types';
import { copyTextToClipboard } from '../utils/clipboard';

interface UpdateNoticeBannerProps {
  webUpdateAvailable?: boolean;
  onRefreshWeb?: () => void;
  desktopRelease?: DesktopReleaseInfo | null;
  notice?: ReleaseNotice | null;
  dismissedNoticeIds?: string[];
  onDismissNotice?: (noticeId: string) => void;
  downloadArtifacts?: DownloadArtifactInfo[];
  serverBaseUrl?: string;
  assistantClient?: AssistantClientInfo | null;
  isViewingSyncedRoom?: boolean;
  dismissedDesktopVersion?: string;
  onDismissDesktopVersion?: (version: string) => void;
  onOpenReleaseNotes?: () => void;
  onNotify?: (msg: string) => void;
  /** Suppresses the general new-release download banner (e.g. on the lobby where download CTA is already featured). */
  hideGeneralDesktopRelease?: boolean;
}

export const UpdateNoticeBanner: React.FC<UpdateNoticeBannerProps> = ({
  webUpdateAvailable = false,
  onRefreshWeb,
  desktopRelease,
  notice,
  dismissedNoticeIds = [],
  onDismissNotice,
  downloadArtifacts = [],
  serverBaseUrl = '',
  assistantClient,
  isViewingSyncedRoom = true,
  dismissedDesktopVersion = '',
  onDismissDesktopVersion,
  onOpenReleaseNotes,
  onNotify,
  hideGeneralDesktopRelease = false,
}) => {
  const [roomAlertDismissedKey, setRoomAlertDismissedKey] = useState<string>('');
  const [copiedLink, setCopiedLink] = useState(false);

  const downloadHref = resolveDesktopDownloadHref({
    desktopRelease,
    downloadArtifacts,
    baseUrl: serverBaseUrl,
  });
  const shareDownloadUrl = resolveDesktopShareDownloadUrl(downloadHref);
  const latestVer = desktopRelease?.available ? desktopRelease.version : '';
  const sizeLabel = formatReleaseSizeMB(desktopRelease?.size);

  const effectiveLatestVer =
    assistantClient?.latestVersion && latestVer
      ? compareSemver(latestVer, assistantClient.latestVersion) > 0
        ? latestVer
        : assistantClient.latestVersion
      : latestVer || assistantClient?.latestVersion || '';
  const isAssistantOutdated = Boolean(
    isViewingSyncedRoom &&
      assistantClient &&
      (assistantClient.outdated ||
        (effectiveLatestVer &&
          (assistantClient.isLegacy ||
            isNewerSemver(effectiveLatestVer, assistantClient.version))))
  );
  const roomOutdatedKey = isAssistantOutdated && assistantClient
    ? `${assistantClient.version}->${effectiveLatestVer}`
    : '';
  const showRoomOutdated =
    Boolean(roomOutdatedKey) && roomAlertDismissedKey !== roomOutdatedKey;

  const showImportantNotice = Boolean(
    isNoticeActive(notice) &&
      notice.level === 'important' &&
      !dismissedNoticeIds.includes(notice.id)
  );

  const showDesktopReleaseNotice =
    !hideGeneralDesktopRelease &&
    !showRoomOutdated &&
    Boolean(latestVer) &&
    (!dismissedDesktopVersion || compareSemver(latestVer, dismissedDesktopVersion) > 0);

  if (!showImportantNotice && !webUpdateAvailable && !showRoomOutdated && !showDesktopReleaseNotice) {
    return null;
  }

  const handleCopyDownloadLink = async () => {
    const text = `海克斯大乱斗 Windows 桌面助手最新版 v${latestVer || '2.5.0'}（内置自动更新，单文件免安装）：\n${shareDownloadUrl}`;
    const ok = await copyTextToClipboard(text);
    if (ok) {
      setCopiedLink(true);
      onNotify?.('已复制电脑版下载链接，可发给好友或用电脑浏览器打开下载');
      setTimeout(() => setCopiedLink(false), 2000);
    }
  };

  return (
    <div className="mb-3.5 space-y-2.5 text-xs">
      {/* 0. Zero-footprint On-Demand Important Notice (only shown when active level='important') */}
      {showImportantNotice && notice && (
        <div
          role="status"
          aria-live="polite"
          aria-label="重要公告"
          className="px-3.5 py-2 rounded-xl bg-amber-500/12 border border-amber-400/40 text-amber-100 flex items-center justify-between gap-2.5"
        >
          <div
            className="min-w-0 flex-1 truncate"
            title={[notice.title, notice.body].filter(Boolean).join(' — ')}
          >
            {notice.title && <strong className="text-[#f5e3b3] mr-2">{notice.title}</strong>}
            {notice.body && <span className="text-amber-100/90">{notice.body}</span>}
          </div>
          <button
            type="button"
            aria-label={`关闭通知 ${notice.title || notice.id}`}
            onClick={() => onDismissNotice?.(notice.id)}
            className="p-1 rounded-lg hover:bg-white/[0.08] text-amber-200/80 hover:text-white shrink-0 cursor-pointer"
          >
            <X className="w-3.5 h-3.5" aria-hidden="true" />
          </button>
        </div>
      )}

      {/* 1. Web App New Version Deployed Notice */}
      {webUpdateAvailable && (
        <div
          role="status"
          aria-live="polite"
          className="px-3.5 py-2.5 rounded-xl bg-emerald-500/12 border border-emerald-400/40 text-emerald-100 flex flex-wrap items-center justify-between gap-2"
        >
          <div className="flex items-center gap-2 min-w-0">
            <RefreshCw className="w-4 h-4 text-emerald-300 shrink-0" aria-hidden="true" />
            <span className="font-medium">
              网页端已发布新版本，点击刷新即可加载最新功能（本地房间与战绩数据不受影响）。
            </span>
          </div>
          <button
            type="button"
            onClick={() => {
              if (onRefreshWeb) onRefreshWeb();
              else if (typeof window !== 'undefined') window.location.reload();
            }}
            className="px-3 py-1 rounded-lg btn-gold font-semibold shrink-0 cursor-pointer"
          >
            立即刷新
          </button>
        </div>
      )}

      {/* 2. Connected Room Has Legacy / Outdated Desktop Assistant Notice */}
      {showRoomOutdated && assistantClient && (
        <div
          role="alert"
          className="px-3.5 py-3 rounded-xl bg-amber-500/12 border border-amber-400/45 text-amber-100 flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2.5"
        >
          <div className="space-y-0.5 min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5 font-semibold text-[#f5e3b3]">
              <AlertTriangle className="w-4 h-4 text-amber-300 shrink-0" aria-hidden="true" />
              <span>
                {assistantClient.isLegacy
                  ? `检测到本桌电脑助手为旧版本（不支持自动更新），建议升级到 v${effectiveLatestVer}`
                  : `本桌电脑助手版本为 v${assistantClient.version}，已发布新版 v${effectiveLatestVer}`}
              </span>
            </div>
            <p className="text-[11px] text-amber-100/85 leading-relaxed">
              {assistantClient.isLegacy
                ? '旧版缺少内置自动更新器：请房主重新下载覆盖一次最新版；升级后以后再出新版本，桌面端会自动弹窗一键更新！'
                : '电脑端可直接在桌面助手弹窗内一键热更新，或点击右侧下载覆盖。'}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5 max-w-full min-w-0">
            <a
              href={downloadHref}
              download={desktopRelease?.filename || 'HexAramAssistant.exe'}
              className="px-3 py-1.5 rounded-lg btn-gold font-semibold inline-flex items-center gap-1"
            >
              <Download className="w-3.5 h-3.5" aria-hidden="true" />
              <span>下载 v{effectiveLatestVer}</span>
            </a>
            <button
              type="button"
              onClick={() => void handleCopyDownloadLink()}
              className="px-2.5 py-1.5 rounded-lg btn-ghost text-amber-100 border-amber-400/35 inline-flex items-center gap-1 cursor-pointer"
              title="手机看网页时可复制链接发到电脑下载"
            >
              {copiedLink ? (
                <Check className="w-3.5 h-3.5 text-emerald-300" aria-hidden="true" />
              ) : (
                <Copy className="w-3.5 h-3.5" aria-hidden="true" />
              )}
              <span>{copiedLink ? '已复制链接' : '复制电脑下载链接'}</span>
            </button>
            {onOpenReleaseNotes && (
              <button
                type="button"
                onClick={onOpenReleaseNotes}
                className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-200 cursor-pointer"
              >
                更新内容
              </button>
            )}
            <button
              type="button"
              aria-label="暂不提示此旧版助手提醒"
              onClick={() => setRoomAlertDismissedKey(roomOutdatedKey)}
              className="p-1.5 rounded-lg hover:bg-white/[0.08] text-amber-200/80 hover:text-white cursor-pointer"
            >
              <X className="w-3.5 h-3.5" aria-hidden="true" />
            </button>
          </div>
        </div>
      )}

      {/* 3. General Site-Wide Desktop Release Banner (reaches early v2.0.0 / v2.1.x downloaders visiting hd.thewzy.com) */}
      {showDesktopReleaseNotice && desktopRelease && (
        <div
          role="status"
          aria-label="桌面助手新版本提醒"
          className="px-3.5 py-3 rounded-xl surface-hero border-[#d8b56c]/40 flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2.5"
        >
          <div className="space-y-0.5 min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <Sparkles className="w-3.5 h-3.5 text-[#e5c886] shrink-0" aria-hidden="true" />
              <span className="font-semibold text-[#f5efe0]">
                桌面助手新版 v{latestVer} 已发布
              </span>
              <span className="px-1.5 py-0.5 rounded-full text-[10px] font-semibold bg-emerald-500/15 text-emerald-300 border border-emerald-400/30">
                支持桌面一键自动更新
              </span>
              {sizeLabel && (
                <span className="text-[11px] text-zinc-400 tabular-nums">{sizeLabel}</span>
              )}
            </div>
            <p className="text-[11px] text-zinc-300 leading-relaxed">
              {desktopRelease.highlights
                ? `${desktopRelease.highlights}。以前下载过旧版的同学请覆盖下载一次，以后新版本都会桌面自动提醒并一键更新！`
                : '以前下载过旧版的同学请覆盖下载一次；升级后以后再出新版本都会桌面自动提醒并一键热更新！'}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5 max-w-full min-w-0">
            <a
              href={downloadHref}
              download={desktopRelease.filename || 'HexAramAssistant.exe'}
              onClick={() => onDismissDesktopVersion?.(latestVer)}
              className="px-3 py-1.5 rounded-lg btn-gold font-semibold inline-flex items-center gap-1"
            >
              <Download className="w-3.5 h-3.5" aria-hidden="true" />
              <span>下载 v{latestVer}</span>
            </a>
            <button
              type="button"
              onClick={() => void handleCopyDownloadLink()}
              className="sm:hidden px-2.5 py-1.5 rounded-lg btn-ghost text-[#f2dfb0] border-[#d8b56c]/35 inline-flex items-center gap-1 cursor-pointer"
            >
              {copiedLink ? (
                <Check className="w-3.5 h-3.5 text-emerald-300" aria-hidden="true" />
              ) : (
                <Copy className="w-3.5 h-3.5" aria-hidden="true" />
              )}
              <span>{copiedLink ? '已复制' : '复制链接'}</span>
            </button>
            {onOpenReleaseNotes && (
              <button
                type="button"
                onClick={onOpenReleaseNotes}
                className="px-2.5 py-1.5 rounded-lg btn-ghost text-zinc-200 cursor-pointer"
              >
                更新内容
              </button>
            )}
            <button
              type="button"
              aria-label={`知道了，不再提醒 v${latestVer}`}
              onClick={() => onDismissDesktopVersion?.(latestVer)}
              className="px-2 py-1.5 rounded-lg hover:bg-white/[0.08] text-zinc-400 hover:text-zinc-100 inline-flex items-center gap-0.5 cursor-pointer"
              title="关闭此版本提醒（下次发新版时会再次提醒）"
            >
              <X className="w-3.5 h-3.5" aria-hidden="true" />
              <span className="hidden sm:inline text-[11px]">知道了</span>
            </button>
          </div>
        </div>
      )}
    </div>
  );
};

interface ReleaseNotesModalProps {
  open: boolean;
  onClose: () => void;
  desktopRelease?: DesktopReleaseInfo | null;
  notice?: ReleaseNotice | null;
  downloadArtifacts?: DownloadArtifactInfo[];
  serverBaseUrl?: string;
  onNotify?: (msg: string) => void;
}

export const ReleaseNotesModal: React.FC<ReleaseNotesModalProps> = ({
  open,
  onClose,
  desktopRelease,
  notice,
  downloadArtifacts = [],
  serverBaseUrl = '',
  onNotify,
}) => {
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose, open]);

  if (!open) return null;

  const downloadHref = resolveDesktopDownloadHref({
    desktopRelease,
    downloadArtifacts,
    baseUrl: serverBaseUrl,
  });
  const shareUrl = resolveDesktopShareDownloadUrl(downloadHref);
  const exeArtifact = downloadArtifacts.find((f) =>
    f.filename.toLowerCase().endsWith('.exe')
  );
  const version = desktopRelease?.version || exeArtifact?.version || '2.5.0';
  const sha256 = desktopRelease?.sha256 || exeArtifact?.sha256 || '';
  const sizeLabel = formatReleaseSizeMB(desktopRelease?.size || exeArtifact?.size);
  const notes =
    desktopRelease?.notes && desktopRelease.notes.length > 0
      ? desktopRelease.notes
      : exeArtifact?.notes || [];
  const mirrors = desktopRelease?.mirrors || [];

  const copyItem = async (key: string, value: string, okMsg: string) => {
    const ok = await copyTextToClipboard(value);
    if (ok) {
      setCopiedKey(key);
      onNotify?.(okMsg);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1800);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 backdrop-blur-md p-2.5 sm:p-5 overscroll-contain"
      role="dialog"
      aria-modal="true"
      aria-label="版本更新说明与下载通道"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="w-full max-w-xl max-h-[calc(100dvh-1.25rem)] sm:max-h-[88dvh] flex flex-col rounded-2xl surface-card border-[#d8b56c]/35 shadow-2xl overflow-hidden">
        <div className="shrink-0 px-4 sm:px-5 py-3.5 border-b border-white/[0.08] flex items-center justify-between gap-3 bg-[#11131a]/95">
          <div className="flex items-center gap-2 min-w-0">
            <Sparkles className="w-4 h-4 text-[#e5c886] shrink-0" aria-hidden="true" />
            <h2 className="text-sm sm:text-base font-semibold text-[#f5efe0] truncate">
              Windows 桌面助手 · v{version} 更新说明
            </h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭更新说明弹窗"
            className="p-1.5 rounded-lg hover:bg-white/[0.08] text-zinc-400 hover:text-zinc-100 cursor-pointer"
          >
            <X className="w-5 h-5" aria-hidden="true" />
          </button>
        </div>

        <div className="flex-1 min-h-0 p-4 sm:p-5 space-y-3.5 overflow-y-auto overscroll-contain text-xs">
          {isNoticeActive(notice) && notice.level === 'info' && (
            <div
              role="note"
              className="px-3.5 py-2.5 rounded-xl bg-[#d8b56c]/10 border border-[#d8b56c]/30 space-y-1"
            >
              {notice.title && (
                <div className="font-semibold text-[#f5e3b3]">{notice.title}</div>
              )}
              {notice.body && (
                <p className="text-zinc-300 leading-relaxed">{notice.body}</p>
              )}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <span className="px-2.5 py-0.5 rounded-full bg-[#d8b56c]/18 border border-[#d8b56c]/45 text-[#f5e3b3] font-semibold tabular-nums">
              最新版 v{version}
            </span>
            {sizeLabel && (
              <span className="px-2 py-0.5 rounded-full bg-white/[0.05] border border-white/[0.08] text-zinc-300 tabular-nums">
                单文件免安装 · {sizeLabel}
              </span>
            )}
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-emerald-500/12 border border-emerald-400/30 text-emerald-300">
              <ShieldCheck className="w-3 h-3" aria-hidden="true" />
              SHA-256 自动校验
            </span>
          </div>

          {desktopRelease?.highlights && (
            <p className="text-zinc-200 font-medium leading-relaxed">
              {desktopRelease.highlights}
            </p>
          )}

          {notes.length > 0 && (
            <div className="p-3.5 rounded-xl surface-recessed space-y-2">
              <div className="font-semibold text-[#e5c886]">本次更新内容</div>
              <ul className="list-disc pl-4 space-y-1.5 text-zinc-300 leading-relaxed">
                {notes.map((line, i) => (
                  <li key={i}>{line}</li>
                ))}
              </ul>
            </div>
          )}

          <div className="p-3 rounded-xl bg-emerald-500/[0.08] border border-emerald-400/25 text-emerald-100/90 leading-relaxed space-y-1">
            <div className="font-semibold text-emerald-300">关于旧版升级 & 以后自动更新</div>
            <p className="text-[11px]">
              · <strong>以前下载过 v2.0.0 / v2.1.x 旧版</strong>：旧版尚未内置自动更新器，重新下载本版覆盖运行一次即可（配置与战绩记录在系统数据目录中，不会丢失）。
            </p>
            <p className="text-[11px]">
              · <strong>升级到 v2.2.0 及以后</strong>：启动助手会自动检测新版本并弹窗，点「立即一键更新」即可自动校验 SHA-256、热替换并重启，也可勾选「空闲时自动更新」。
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <a
              href={downloadHref}
              download={desktopRelease?.filename || 'HexAramAssistant.exe'}
              className="px-4 py-2 rounded-xl btn-gold font-semibold inline-flex items-center gap-1.5"
            >
              <Download className="w-4 h-4" aria-hidden="true" />
              <span>官网高速直连下载 (.exe)</span>
            </a>
            <button
              type="button"
              onClick={() =>
                void copyItem(
                  'dl_url',
                  shareUrl,
                  '已复制下载链接，可在电脑浏览器直接打开下载'
                )
              }
              className="px-3 py-2 rounded-xl btn-ghost text-[#f2dfb0] border-[#d8b56c]/35 inline-flex items-center gap-1.5 cursor-pointer"
            >
              {copiedKey === 'dl_url' ? (
                <Check className="w-3.5 h-3.5 text-emerald-300" aria-hidden="true" />
              ) : (
                <Copy className="w-3.5 h-3.5" aria-hidden="true" />
              )}
              <span>{copiedKey === 'dl_url' ? '已复制链接' : '复制电脑下载链接'}</span>
            </button>
            {desktopRelease?.releasePageUrl && (
              <a
                href={desktopRelease.releasePageUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="px-3 py-2 rounded-xl btn-ghost text-zinc-300 inline-flex items-center gap-1"
              >
                <ExternalLink className="w-3.5 h-3.5" aria-hidden="true" />
                <span>GitHub Release</span>
              </a>
            )}
          </div>

          {mirrors.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 text-[11px] text-zinc-400">
              <span>备用镜像：</span>
              {mirrors.map((u, idx) => (
                <a
                  key={u}
                  href={u}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-[#e5c886] hover:underline"
                >
                  线路 {idx + 1}
                </a>
              ))}
            </div>
          )}

          {sha256 && (
            <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 rounded-lg bg-[#0a0c11]/85 border border-white/[0.08] text-[11px]">
              <span className="text-zinc-400 font-mono break-all">
                SHA-256: <span className="text-zinc-200">{sha256}</span>
              </span>
              <button
                type="button"
                onClick={() =>
                  void copyItem('sha', sha256, '已复制 SHA-256 校验码')
                }
                className="px-2 py-0.5 rounded btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer shrink-0"
              >
                {copiedKey === 'sha' ? (
                  <Check className="w-3 h-3 text-emerald-400" aria-hidden="true" />
                ) : (
                  <Copy className="w-3 h-3" aria-hidden="true" />
                )}
                <span>复制校验码</span>
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
