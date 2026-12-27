import { describe, expect, it } from 'vitest';
import { createDemoRoom } from '../../engine/demoData';
import { parseAndValidateImportJson } from '../../engine/export';
import {
  findNewNightGame,
  formatNightPoints,
  isNightGame,
  isScoredByDesktop,
  nightClock,
  nightDateLabel,
  nightGroupLabel,
  nightModeLabel,
  readNightBoard,
} from '../nightBoard';
import { NightBoard, NightBoardGame } from '../types';

function game(no: number, over: Partial<NightBoardGame> = {}): NightBoardGame {
  return {
    no,
    gameId: `G${no}`,
    time: '21:35',
    durationSec: 900,
    mode: 'solo',
    queueName: '海克斯大乱斗',
    remake: false,
    winners: ['阿乐'],
    note: '',
    players: [],
    ...over,
  };
}

function board(games: NightBoardGame[], over: Partial<NightBoard> = {}): NightBoard {
  return {
    date: '2026-12-22',
    unit: '鸡',
    rounds: games.length,
    remakes: 0,
    lastGameAtMs: 0,
    people: [],
    transfers: [],
    hooks: [],
    games,
    text: '',
    senderName: '',
    updatedAt: '2026-12-22T13:35:00.000Z',
    ...over,
  };
}

describe('tonight result sent by the desktop assistant', () => {
  it('is ignored when missing, empty or from an older server', () => {
    expect(readNightBoard(undefined)).toBeNull();
    expect(readNightBoard(null)).toBeNull();
    expect(readNightBoard({ games: [game(1)] })).toBeNull();
    expect(readNightBoard(board([]))).toBeNull();
    expect(readNightBoard(board([game(1)]))?.rounds).toBe(1);
  });

  it('knows which pushed games it already covers', () => {
    const b = board([game(1), game(2)]);
    expect(isNightGame(b, 'G2')).toBe(true);
    expect(isNightGame(b, 'G3')).toBe(false);
    expect(isNightGame(b, '')).toBe(false);
    expect(isNightGame(null, 'G1')).toBe(false);
  });

  it('knows who keeps score, also before the first game', () => {
    const room = (scoreSource?: 'desktop' | 'web', rounds: unknown[] = []) => ({ scoreSource, rounds });
    const b = board([game(1)]);
    expect(isScoredByDesktop(room('desktop'), null, null)).toBe(true); // 助手刚开的房，名单还没出来
    expect(isScoredByDesktop(room('web'), b, { autoScore: true })).toBe(false); // 房主选了手记
    expect(isScoredByDesktop(room(), b, null)).toBe(true);
    expect(isScoredByDesktop(room(), null, { autoScore: true })).toBe(true); // 网页开的房，助手刚连上
    expect(isScoredByDesktop(room(undefined, [1]), null, { autoScore: true })).toBe(false); // 已经手记过
    expect(isScoredByDesktop(room(undefined, [1]), b, { autoScore: true })).toBe(false); // 旧手记房不被新推来的 board 劫持
    expect(isScoredByDesktop(room('desktop', [1]), b, null)).toBe(true); // 明确切回桌面自动后生效
    expect(isScoredByDesktop(room(), null, {})).toBe(false); // 旧版助手不会推总分
    expect(isScoredByDesktop(room(), null, null)).toBe(false);
  });

  it('announces a game once, and never for corrections or remakes', () => {
    const one = board([game(1)]);
    const two = board([game(1), game(2)]);
    expect(findNewNightGame(null, one)?.no).toBe(1);
    expect(findNewNightGame(one, two)?.no).toBe(2);
    expect(findNewNightGame(two, board([game(1), game(2, { winners: ['老陈'] })]))).toBeNull();
    expect(findNewNightGame(two, one)).toBeNull();
    expect(findNewNightGame(one, board([game(1), game(2, { remake: true })]))).toBeNull();
    expect(findNewNightGame(one, null)).toBeNull();
    // 手动录入的局没有对局 ID：同一天按局号认，换了一天就是新的一局
    const manual = board([game(1, { gameId: '' })]);
    expect(findNewNightGame(manual, manual)).toBeNull();
    expect(findNewNightGame(manual, { ...manual, date: '2026-12-23' })?.no).toBe(1);
  });

  it('writes points, dates and team names the way people read them', () => {
    expect(formatNightPoints(150)).toBe('1.5');
    expect(formatNightPoints(150, true)).toBe('+1.5');
    expect(formatNightPoints(-1225, true)).toBe('-12.25');
    expect(formatNightPoints(0, true)).toBe('0');
    expect(nightDateLabel('2026-12-02')).toBe('12月2日');
    expect(nightDateLabel('')).toBe('');
    expect(nightClock('')).toBe('');
    expect(nightClock('2026-12-22T13:35:00.000Z')).toMatch(/^\d{2}:35$/);
    expect(nightModeLabel('solo')).toBe('各自为战');
    expect(nightGroupLabel('2+2+1', 'B')).toBe('B 组 ×2');
    expect(nightGroupLabel('2+2', 'B')).toBe('B 组');
    expect(nightGroupLabel('solo', '')).toBe('');
  });

  it('normalizes missing hooks in older/partial nightBoard payloads and rejects null breakdown entries cleanly on JSON import', () => {
    const partial = { ...board([game(1)]) } as Record<string, unknown>;
    delete partial.hooks;
    const normalized = readNightBoard(partial);
    expect(normalized).not.toBeNull();
    expect(Array.isArray(normalized?.hooks)).toBe(true);
    expect(normalized?.hooks).toHaveLength(0);

    const demo = createDemoRoom();
    const badBackup = JSON.stringify({
      schemaVersion: 1,
      activeRoomId: demo.id,
      displayMode: 'both',
      rooms: [
        {
          ...demo,
          rounds: [
            {
              id: 'r1',
              roundNumber: 1,
              createdAt: new Date().toISOString(),
              matchOutcome: 'win',
              voidScope: 'none',
              variantTags: [],
              playerStats: [],
              ruleSnapshot: demo.defaultRules,
              persistentHookEntries: [],
              adhocHooks: [],
              bonusFines: [],
              sideBets: [],
              result: {
                transfers: [],
                playerBreakdowns: [null],
                mainAppliedMultiplier: 1,
                mainAppliedReasons: [],
                luckySplits: [],
                niuniuResults: [],
                jinhuaResults: [],
                persistentHookResults: [],
                zeroSumCheckCents: 0,
              },
            },
          ],
        },
      ],
    });
    const res = parseAndValidateImportJson(badBackup);
    expect(res.ok).toBe(false);
    if (!res.ok) {
      expect(res.error).toContain('非法分值');
    }
  });
});
