import { DesktopReleaseInfo, DownloadArtifactInfo, ReleaseNotice } from './types';

const SEMVER_REGEX = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;
const DISMISSED_DESKTOP_VER_KEY = 'hex_aram_dismissed_desktop_release_v1';
const DISMISSED_NOTICE_IDS_KEY = 'hex_aram_dismissed_notice_ids_v1';

export function normalizeSemver(raw?: string | null): string {
  if (typeof raw !== 'string') return '';
  const m = raw.trim().match(SEMVER_REGEX);
  if (!m) return '';
  const base = `${Number(m[1])}.${Number(m[2])}.${Number(m[3])}`;
  return m[4] ? `${base}-${m[4]}` : base;
}

export function compareSemver(a?: string | null, b?: string | null): number {
  const ma = typeof a === 'string' ? a.trim().match(SEMVER_REGEX) : null;
  const mb = typeof b === 'string' ? b.trim().match(SEMVER_REGEX) : null;
  if (!ma && !mb) return 0;
  if (!ma) return -1;
  if (!mb) return 1;
  for (let i = 1; i <= 3; i++) {
    const na = Number(ma[i]);
    const nb = Number(mb[i]);
    if (na !== nb) return na > nb ? 1 : -1;
  }
  const preA = ma[4] || '';
  const preB = mb[4] || '';
  if (!preA && !preB) return 0;
  if (!preA) return 1;
  if (!preB) return -1;
  const partsA = preA.split('.');
  const partsB = preB.split('.');
  const len = Math.max(partsA.length, partsB.length);
  for (let i = 0; i < len; i++) {
    const pa = partsA[i];
    const pb = partsB[i];
    if (pa === undefined) return -1;
    if (pb === undefined) return 1;
    const numA = /^\d+$/.test(pa);
    const numB = /^\d+$/.test(pb);
    if (numA && numB) {
      const na = Number(pa);
      const nb = Number(pb);
      if (na !== nb) return na > nb ? 1 : -1;
    } else if (numA !== numB) {
      return numA ? -1 : 1;
    } else if (pa !== pb) {
      return pa > pb ? 1 : -1;
    }
  }
  return 0;
}

export function isNewerSemver(latest?: string | null, current?: string | null): boolean {
  const normLatest = normalizeSemver(latest);
  if (!normLatest) return false;
  const normCur = normalizeSemver(current);
  if (!normCur) return true;
  return compareSemver(normLatest, normCur) > 0;
}

export function formatReleaseSizeMB(bytes?: number | null): string {
  const n = Number(bytes);
  if (!Number.isFinite(n) || n <= 0) return '';
  return `${(n / (1024 * 1024)).toFixed(2)} MB`;
}

export function resolveDesktopDownloadHref(options: {
  desktopRelease?: DesktopReleaseInfo | null;
  downloadArtifacts?: DownloadArtifactInfo[];
  baseUrl?: string;
}): string {
  const cleanBase = (options.baseUrl || '').trim().replace(/\/+$/, '');
  const rel = options.desktopRelease;
  if (rel?.available) {
    if (rel.downloadUrl) {
      if (/^https?:\/\//i.test(rel.downloadUrl)) {
        return rel.downloadUrl;
      }
      return cleanBase ? `${cleanBase}${rel.downloadUrl}` : rel.downloadUrl;
    }
    const baseRel = rel.url || '/downloads/HexAramAssistant.exe';
    const suffix = rel.sha256 ? `?v=${rel.sha256.slice(0, 12)}` : '';
    return cleanBase ? `${cleanBase}${baseRel}${suffix}` : `${baseRel}${suffix}`;
  }
  const exe = (options.downloadArtifacts || []).find((f) =>
    f.filename.toLowerCase().endsWith('.exe')
  );
  const pathUrl = exe?.url || '/downloads/HexAramAssistant.exe';
  const suffix = exe?.sha256 ? `?v=${exe.sha256.slice(0, 12)}` : '';
  return cleanBase ? `${cleanBase}${pathUrl}${suffix}` : `${pathUrl}${suffix}`;
}

export function resolveDesktopShareDownloadUrl(href: string): string {
  if (/^https?:\/\//i.test(href)) return href;
  if (typeof window !== 'undefined' && window.location?.origin) {
    return `${window.location.origin.replace(/\/+$/, '')}${href.startsWith('/') ? href : `/${href}`}`;
  }
  return `https://hd.thewzy.com${href.startsWith('/') ? href : `/${href}`}`;
}

export function loadDismissedDesktopVersion(): string {
  if (typeof window === 'undefined') return '';
  try {
    return normalizeSemver(window.localStorage.getItem(DISMISSED_DESKTOP_VER_KEY) || '');
  } catch {
    return '';
  }
}

export function saveDismissedDesktopVersion(version: string): void {
  const norm = normalizeSemver(version);
  if (typeof window === 'undefined' || !norm) return;
  try {
    window.localStorage.setItem(DISMISSED_DESKTOP_VER_KEY, norm);
  } catch {
    // ignore storage errors
  }
}

export function isNoticeActive(
  notice?: ReleaseNotice | null,
  nowMs: number = Date.now()
): notice is ReleaseNotice {
  if (!notice || typeof notice !== 'object') return false;
  const id = typeof notice.id === 'string' ? notice.id.trim() : '';
  const title = typeof notice.title === 'string' ? notice.title.trim() : '';
  const body = typeof notice.body === 'string' ? notice.body.trim() : '';
  if (!id || (!title && !body)) return false;
  if (notice.expiresAt) {
    const parsed = Date.parse(notice.expiresAt);
    if (!Number.isFinite(parsed) || parsed <= nowMs) return false;
  }
  return true;
}

export function loadDismissedNoticeIds(): string[] {
  if (typeof window === 'undefined') return [];
  try {
    const raw = window.localStorage.getItem(DISMISSED_NOTICE_IDS_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed
      .map((item) => (typeof item === 'string' ? item.trim() : ''))
      .filter(Boolean);
  } catch {
    return [];
  }
}

export function saveDismissedNoticeId(id: string): string[] {
  const clean = id.trim();
  const prev = loadDismissedNoticeIds();
  if (!clean) return prev;
  const next = prev.includes(clean) ? prev : [...prev, clean].slice(-32);
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.setItem(DISMISSED_NOTICE_IDS_KEY, JSON.stringify(next));
    } catch {
      // ignore storage errors
    }
  }
  return next;
}
