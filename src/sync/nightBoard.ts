import { ASSISTANT_MODE_LABELS } from './assistantSetup';
import { AssistantGroupId, AssistantMode, NightBoard, NightBoardGame } from './types';

/** 服务器给的「今晚结果」。没有对局、或服务器版本较旧没有这个字段时返回 null。 */
export function readNightBoard(raw: unknown): NightBoard | null {
  const b = raw as Partial<NightBoard> | null | undefined;
  if (
    !b ||
    !Array.isArray(b.games) ||
    b.games.length === 0 ||
    !Array.isArray(b.people) ||
    !Array.isArray(b.transfers)
  ) {
    return null;
  }
  return Array.isArray(b.hooks)
    ? (b as NightBoard)
    : ({ ...(b as NightBoard), hooks: [] } as NightBoard);
}

/** 这一局是否已经算进桌面助手的总分（算过的就不用再请人填一遍）。 */
export function isNightGame(board: NightBoard | null, gameId: string | undefined): boolean {
  return Boolean(board && gameId && board.games.some((g) => g.gameId === gameId));
}

/** 这桌由桌面助手自动算分：明确选了它，或网页还没手记过且助手已推来结果或连着。 */
export function isScoredByDesktop(
  room: { scoreSource?: 'desktop' | 'web'; rounds: readonly unknown[] },
  board: NightBoard | null,
  setup: { autoScore?: boolean } | null
): boolean {
  if (room.scoreSource) return room.scoreSource === 'desktop';
  if (room.rounds.length > 0) return false;
  return board !== null || setup?.autoScore === true;
}

/** 两次更新之间新打完的那一局；改分队、改备注这类修正返回 null。 */
export function findNewNightGame(
  prev: NightBoard | null,
  next: NightBoard | null
): NightBoardGame | null {
  const last = next?.games[next.games.length - 1];
  if (!last || last.remake) return null;
  const known = prev?.games.some((g) =>
    last.gameId ? g.gameId === last.gameId : g.no === last.no && prev.date === next?.date
  );
  return known ? null : last;
}

/** 分值以百分之一为单位：150 → 1.5 */
export function formatNightPoints(value: number, withSign = false): string {
  const text = String(Number((Math.abs(value) / 100).toFixed(2)));
  if (value < 0) return `-${text}`;
  return withSign && value > 0 ? `+${text}` : text;
}

export function nightModeLabel(mode: AssistantMode): string {
  return ASSISTANT_MODE_LABELS[mode] ?? '';
}

const GROUP_LABELS: Record<AssistantGroupId, string> = {
  A: 'A 组',
  B: 'B 组',
  C: 'C 组',
  OUT: '场外',
  BLUE: '蓝队',
  RED: '红队',
};

export function nightGroupLabel(mode: AssistantMode, group: AssistantGroupId | ''): string {
  if (!group) return '';
  return mode === '2+2+1' && group === 'B' ? 'B 组 ×2' : GROUP_LABELS[group];
}

/** 2026-12-22 → 12月22日 */
export function nightDateLabel(date: string): string {
  const m = /^\d{4}-(\d{2})-(\d{2})$/.exec(date);
  return m ? `${Number(m[1])}月${Number(m[2])}日` : '';
}

/** 本机时区的 21:35 */
export function nightClock(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}
