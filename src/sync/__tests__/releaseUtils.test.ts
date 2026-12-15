import { describe, expect, it } from 'vitest';
import {
  compareSemver,
  formatReleaseSizeMB,
  isNewerSemver,
  normalizeSemver,
  resolveDesktopDownloadHref,
} from '../releaseUtils';

describe('releaseUtils semver & download helpers', () => {
  it('compares semantic versions numerically including prereleases', () => {
    expect(normalizeSemver('v2.2.0')).toBe('2.2.0');
    expect(normalizeSemver(' 2.10.3+build1 ')).toBe('2.10.3');
    expect(normalizeSemver('bad')).toBe('');

    expect(compareSemver('2.10.0', '2.2.0')).toBe(1);
    expect(compareSemver('2.2.0', '2.2.0-rc.1')).toBe(1);
    expect(compareSemver('2.2.0-rc.2', '2.2.0-rc.1')).toBe(1);
    expect(compareSemver('2.2.0', '2.2.0')).toBe(0);
    expect(compareSemver('2.1.9', '2.2.0')).toBe(-1);

    expect(isNewerSemver('2.2.1', '2.2.0')).toBe(true);
    expect(isNewerSemver('2.2.0', '2.2.0')).toBe(false);
    expect(isNewerSemver('2.1.0', '2.2.0')).toBe(false);
    expect(isNewerSemver('', '2.2.0')).toBe(false);
  });

  it('formats sizes and builds cache-busted download URLs cleanly', () => {
    expect(formatReleaseSizeMB(8_634_880)).toBe('8.23 MB');
    expect(formatReleaseSizeMB(0)).toBe('');

    expect(
      resolveDesktopDownloadHref({
        desktopRelease: {
          available: true,
          version: '2.2.0',
          filename: 'HexAramAssistant.exe',
          size: 8_634_880,
          sha256: 'abcdef1234567890',
          publishedAt: '2026-12-15T10:00:00Z',
          updatedAt: '2026-12-15T10:00:00Z',
          url: '/downloads/HexAramAssistant.exe',
          downloadUrl: 'https://hd.thewzy.com/downloads/HexAramAssistant.exe?v=abcdef123456',
          notes: [],
        },
      })
    ).toBe('https://hd.thewzy.com/downloads/HexAramAssistant.exe?v=abcdef123456');

    expect(
      resolveDesktopDownloadHref({
        downloadArtifacts: [
          {
            filename: 'HexAramAssistant.exe',
            size: 1000,
            sha256: '1234567890abcdef',
            updatedAt: '2026-12-15T10:00:00Z',
            url: '/downloads/HexAramAssistant.exe',
          },
        ],
        baseUrl: 'https://hd.thewzy.com/',
      })
    ).toBe('https://hd.thewzy.com/downloads/HexAramAssistant.exe?v=1234567890ab');
  });
});
