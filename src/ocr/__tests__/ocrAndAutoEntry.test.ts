import { describe, expect, it } from 'vitest';
import { createDemoRoom } from '../../engine/demoData';
import { AMOUNT_SCALE, RoundPlayerStats } from '../../engine/types';
import { enhanceScoreboardPixels } from '../imagePreprocess';
import {
  applyMappedRowsToRoundStats,
  computeNameSimilarity,
  ingestPayloadToParsedScoreboard,
  matchRowsToRoomPlayers,
  normalizeSummonerBindingKey,
  parseLcuJsonText,
  parseScoreboardOcrText,
  parseStatNumber,
} from '../scoreboardParser';

describe('Screenshot OCR scoreboard parser & LCU JSON importer', () => {
  it('parses stat numbers with commas, spaces, k/w/万 suffixes, and common OCR letter typos', () => {
    expect(parseStatNumber('54,820')).toBe(54820);
    expect(parseStatNumber('54 820')).toBe(54820);
    expect(parseStatNumber('54.8k')).toBe(54800);
    expect(parseStatNumber('5.48万')).toBe(54800);
    expect(parseStatNumber('1.58w')).toBe(15800);
    expect(parseStatNumber('54,82O')).toBe(54820);
    expect(parseStatNumber('54 82O')).toBe(54820);
    expect(parseStatNumber('15,800g')).toBe(15800);
    expect(parseStatNumber('54，820')).toBe(54820);
    expect(parseStatNumber('l5,8OO')).toBe(15800);
    expect(parseStatNumber('')).toBeNull();
    expect(parseStatNumber('abc')).toBeNull();
  });

  it('parses Chinese LoL ARAM post-game scoreboard text accurately with level/CS noise', () => {
    const ocrSample = `
      胜利 极地大乱斗 18:42
      18 炫神 14 / 7 / 18 68 15,800 54,820 28,000
      18 龙神 11/O/22 52 14,900 49,315 31,000 五杀
      18 阿伟 6 / 8 / 27 41 13,200 21,111 46,500
      18 老陈 10/10/15 59 14,100 38,900 25,400 俯冲轰炸
      18 小胖 5 / 12 / 19 33 12,600 18,426 34,200
    `;

    const res = parseScoreboardOcrText(ocrSample, 'auto_smart');
    expect(res.matchOutcome).toBe('win');
    expect(res.rows).toHaveLength(5);

    expect(res.rows[0].rawName).toBe('炫神');
    expect(res.rows[0].kills).toBe(14);
    expect(res.rows[0].deaths).toBe(7);
    expect(res.rows[0].assists).toBe(18);
    expect(res.rows[0].gold).toBe(15800);
    expect(res.rows[0].damage).toBe(54820);
    expect(res.rows[0].damageTaken).toBe(28000);

    // OCR 'O' corrected to 0 deaths + pentakill detected
    expect(res.rows[1].deaths).toBe(0);
    expect(res.rows[1].pentakills).toBe(1);

    // Banned augment mention detected with REAL player name (not level "18") AND attached to row.augments!
    expect(res.detectedBannedAugments).toHaveLength(1);
    expect(res.detectedBannedAugments[0].rawName).toBe('老陈');
    expect(res.detectedBannedAugments[0].augmentId).toBe(1025);
    expect(res.detectedBannedAugments[0].cnName).toBe('俯冲轰炸');
    expect(res.rows[3].augments).toEqual([1025]);

    // End-to-end OCR -> match -> apply MUST generate banned-augment fine for 老陈!
    const demo = createDemoRoom();
    const mapped = matchRowsToRoomPlayers(res.rows, demo.players);
    const applied = applyMappedRowsToRoundStats([], mapped, demo.players, {
      matchOutcome: res.matchOutcome,
      defaultFineCents: 100 * AMOUNT_SCALE,
      autoFlagBannedAugments: true,
    });
    expect(applied.suggestedFines).toHaveLength(1);
    expect(applied.suggestedFines[0].actorId).toBe('demo_p4');
    expect(applied.suggestedFines[0].augmentId).toBe(1025);
  });

  it('parses English LoL scoreboard text with k/万 shorthand and respects explicit column orders', () => {
    const text = `
      DEFEAT
      Faker#KR1 18/3/12 58.4k 22.1k 16.2k
      Oner 9/6/21 3.12万 4.55万 1.41万
    `;
    const res = parseScoreboardOcrText(text, 'damage_taken_gold');
    expect(res.matchOutcome).toBe('loss');
    expect(res.rows).toHaveLength(2);
    expect(res.rows[0].damage).toBe(58400);
    expect(res.rows[0].damageTaken).toBe(22100);
    expect(res.rows[0].gold).toBe(16200);
    expect(res.rows[1].damage).toBe(31200);
    expect(res.rows[1].damageTaken).toBe(45500);
    expect(res.rows[1].gold).toBe(14100);

    const dmgOnly = parseScoreboardOcrText('炫神 61,200\n龙神 47,800', 'damage_only');
    expect(dmgOnly.rows).toHaveLength(2);
    expect(dmgOnly.rows[0].damage).toBe(61200);
    expect(dmgOnly.rows[1].damage).toBe(47800);
  });

  it('parses labeled WeGame-style text and handles empty/garbage input without crashing', () => {
    const labeled = `
      炫神 12/4/15 伤害: 51,200 承伤: 23,400 经济: 15,600 治疗: 3,200
    `;
    const res = parseScoreboardOcrText(labeled);
    expect(res.rows).toHaveLength(1);
    expect(res.rows[0].damage).toBe(51200);
    expect(res.rows[0].damageTaken).toBe(23400);
    expect(res.rows[0].gold).toBe(15600);
    expect(res.rows[0].healing).toBe(3200);

    const empty = parseScoreboardOcrText('');
    expect(empty.rows).toHaveLength(0);
    expect(empty.warnings.length).toBeGreaterThan(0);

    const garbage = parseScoreboardOcrText('你好世界\n毫无数字的一段乱码');
    expect(garbage.rows).toHaveLength(0);
    expect(garbage.warnings.length).toBeGreaterThan(0);

    // "承受伤害" MUST NOT hijack "伤害", and short date lines like "24/04/01" MUST be skipped
    const trickyLabeled = `
      24/04/01
      阿伟 6／8／27 承受伤害：46，500 伤害：21，111 经济：13，200
      小胖 4/11/19 承受伤害: 39,000 经济: 12,100
    `;
    const trickyRes = parseScoreboardOcrText(trickyLabeled);
    expect(trickyRes.rows).toHaveLength(2);
    expect(trickyRes.rows[0].damage).toBe(21111);
    expect(trickyRes.rows[0].damageTaken).toBe(46500);
    expect(trickyRes.rows[0].gold).toBe(13200);
    expect(trickyRes.rows[1].damage).toBe(0);
    expect(trickyRes.rows[1].damageTaken).toBe(39000);
    expect(trickyRes.rows[1].gold).toBe(12100);

    // Table-wide auto_smart voting aligns a low-damage tank/support (gold > damage) with teammates!
    const supportBoard = `
      胜利
      炫神 14/7/18 l5,8OO 54,820 28,000
      龙神 11/9/22 14,900 49,315 31,000
      阿伟 10/8/20 14,100 38,900 25,400
      老陈 8/10/15 13,500 32,000 36,000
      小胖 2/9/31 12,000 9,500 42,000
    `;
    const boardRes = parseScoreboardOcrText(supportBoard, 'auto_smart');
    expect(boardRes.rows).toHaveLength(5);
    // Leading OCR 'l' typo parsed cleanly
    expect(boardRes.rows[0].gold).toBe(15800);
    expect(boardRes.rows[0].damage).toBe(54820);
    // Low-damage support stays in (gold, damage, taken) order instead of flipping columns!
    expect(boardRes.rows[4].gold).toBe(12000);
    expect(boardRes.rows[4].damage).toBe(9500);
    expect(boardRes.rows[4].damageTaken).toBe(42000);
  });

  it('fuzzy-matches summoner names (including Riot #tags and seat prefixes) to room players', () => {
    expect(computeNameSimilarity('炫神#1234', '炫神')).toBe(1);
    expect(computeNameSimilarity('大飞', '1楼·大飞')).toBe(1);

    const demo = createDemoRoom();
    const parsed = parseScoreboardOcrText(`
      小胖#8888 4/11/20 12,000 22,000 31,000
      炫神#0001 16/5/14 16,500 61,000 24,000
      未知名路人 8/8/15 13,500 35,000 29,000
    `);
    const mapped = matchRowsToRoomPlayers(parsed.rows, demo.players);
    expect(mapped[0].targetPlayerId).toBe('demo_p5'); // 小胖
    expect(mapped[1].targetPlayerId).toBe('demo_p1'); // 炫神
    // Unmatched row falls back to first remaining active seat (demo_p2)
    expect(mapped[2].targetPlayerId).toBe('demo_p2');
  });

  it('parses both companion normalized JSON and native Riot LCU match history JSON with banned augment detection', () => {
    const rawRiot = JSON.stringify({
      participants: [
        {
          participantId: 1,
          teamId: 100,
          stats: {
            win: false,
            kills: 11,
            deaths: 9,
            assists: 18,
            totalDamageDealtToChampions: 48200,
            totalDamageTaken: 29500,
            goldEarned: 14800,
            totalHeal: 2100,
            pentaKills: 1,
            playerAugment1: 1310, // 小丑学院
          },
        },
      ],
      participantIdentities: [
        { participantId: 1, player: { gameName: '老陈' } },
      ],
    });

    const parsed = parseLcuJsonText(rawRiot);
    expect(parsed.ok).toBe(true);
    if (parsed.ok) {
      expect(parsed.parsed.matchOutcome).toBe('loss');
      expect(parsed.parsed.rows).toHaveLength(1);
      expect(parsed.parsed.rows[0].rawName).toBe('老陈');
      expect(parsed.parsed.rows[0].damage).toBe(48200);
      expect(parsed.parsed.rows[0].pentakills).toBe(1);
      expect(parsed.parsed.detectedBannedAugments).toEqual([
        { rawName: '老陈', augmentId: 1310, cnName: '小丑学院' },
      ]);
    }

    expect(parseLcuJsonText('{not-json').ok).toBe(false);
    expect(parseLcuJsonText('{"foo": 123}').ok).toBe(false);
  });

  it('applies mapped rows onto round stats while preserving handicaps and generating banned-augment fines', () => {
    const demo = createDemoRoom();
    const existingStats: RoundPlayerStats[] = demo.players
      .filter((p) => p.role === 'player')
      .map((p) => ({
        playerId: p.id,
        damage: 0,
        damageTaken: 0,
        gold: 0,
        kills: 0,
        deaths: 0,
        assists: 0,
        healing: 0,
        heartsteelStacks: 0,
        customScore: 0,
        pentakills: 0,
        forcedBottom: false,
        handicapMultiplier: p.id === 'demo_p5' ? 1.5 : 1,
        handicapBonus: 0,
      }));

    const applied = applyMappedRowsToRoundStats(
      existingStats,
      [
        {
          rowId: 'r1',
          sourceName: '老陈',
          targetPlayerId: 'demo_p4',
          matchScore: 1,
          kills: 10,
          deaths: 8,
          assists: 15,
          damage: 44444,
          damageTaken: 28000,
          gold: 14000,
          healing: 1500,
          pentakills: 0,
          augments: [2032], // 鲨鱼诱饵
        },
        {
          rowId: 'r_ignored',
          sourceName: '路人',
          targetPlayerId: '',
          matchScore: 0,
          kills: 1,
          deaths: 1,
          assists: 1,
          damage: 9999,
          damageTaken: 1000,
          gold: 1000,
          healing: 0,
          pentakills: 0,
        },
      ],
      demo.players,
      {
        matchOutcome: 'loss',
        defaultFineCents: 100 * AMOUNT_SCALE,
        autoFlagBannedAugments: true,
      }
    );

    expect(applied.importedCount).toBe(1);
    expect(applied.matchOutcome).toBe('loss');
    expect(
      applied.playerStats.find((s) => s.playerId === 'demo_p4')?.damage
    ).toBe(44444);
    // Preserves untouched player's handicap
    expect(
      applied.playerStats.find((s) => s.playerId === 'demo_p5')
        ?.handicapMultiplier
    ).toBe(1.5);
    expect(applied.suggestedFines).toHaveLength(1);
    expect(applied.suggestedFines[0].augmentId).toBe(2032);
    expect(applied.suggestedFines[0].actorId).toBe('demo_p4');
  });

  it('enhances dark LoL UI pixels by auto-inverting background while leaving bright UI uninverted', () => {
    // 4 dark background pixels (10,15,25) + 1 bright text pixel (245,245,245)
    const darkUi = new Uint8ClampedArray([
      10, 15, 25, 255,
      10, 15, 25, 255,
      10, 15, 25, 255,
      10, 15, 25, 255,
      245, 245, 245, 255,
    ]);
    const resDark = enhanceScoreboardPixels(darkUi, { autoInvertDark: true });
    expect(resDark.inverted).toBe(true);
    // Dark background became white (255), bright text became black (0)
    expect(darkUi[0]).toBe(255);
    expect(darkUi[16]).toBe(0);

    // Bright UI stays uninverted
    const lightUi = new Uint8ClampedArray([
      240, 240, 240, 255,
      240, 240, 240, 255,
      240, 240, 240, 255,
      20, 20, 20, 255,
    ]);
    const resLight = enhanceScoreboardPixels(lightUi, { autoInvertDark: true });
    expect(resLight.inverted).toBe(false);
    expect(lightUi[0]).toBe(255);
    expect(lightUi[12]).toBe(0);

    // Empty pixel array safe
    expect(enhanceScoreboardPixels(new Uint8ClampedArray([])).inverted).toBe(
      false
    );
  });

  it('prioritizes persistent summonerName->seat bindings and applies ChampSelect 1F-5F floors to 212 teams', () => {
    const demo = createDemoRoom();
    const parsed = ingestPayloadToParsedScoreboard({
      matchOutcome: 'win',
      players: [
        {
          summonerName: 'HideOnBush#KR1',
          championName: '杰斯',
          floor: 3,
          damage: 51000,
          damageTaken: 21000,
          gold: 15000,
          kills: 14,
          deaths: 5,
          assists: 12,
          healing: 1000,
          pentakills: 0,
        },
        {
          summonerName: 'RandomTop#CN1',
          championName: '墨菲特',
          floor: 1,
          damage: 32000,
          damageTaken: 45000,
          gold: 13200,
          kills: 6,
          deaths: 9,
          assists: 20,
          healing: 2100,
          pentakills: 0,
        },
        {
          summonerName: 'RandomBot#CN1',
          championName: '布隆',
          floor: 5,
          damage: 18000,
          damageTaken: 49000,
          gold: 12000,
          kills: 2,
          deaths: 8,
          assists: 29,
          healing: 4000,
          pentakills: 0,
        },
      ],
      bannedAugmentsDetected: [],
    });

    // Saved binding remembers HideOnBush -> demo_p4 even though names look nothing alike!
    const saved = {
      [normalizeSummonerBindingKey('HideOnBush#KR1')]: 'demo_p4',
    };
    const mapped = matchRowsToRoomPlayers(parsed.rows, demo.players, saved);
    expect(mapped[0].targetPlayerId).toBe('demo_p4');
    expect(mapped[0].floor).toBe(3);
    // Floor fallback maps 1F -> seat 1 (demo_p1) and 5F -> seat 5 (demo_p5)
    expect(mapped[1].targetPlayerId).toBe('demo_p1');
    expect(mapped[2].targetPlayerId).toBe('demo_p5');

    const applied = applyMappedRowsToRoundStats([], mapped, demo.players, {
      applyFloorTo212: true,
    });
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p1')?.team212).toBe('A'); // 1F
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p4')?.team212).toBe('B'); // 3F
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p5')?.team212).toBe('C'); // 5F
  });

  it('preserves user-configured 2+2 + OUT outside side-hook teams on LCU import', () => {
    const demo = createDemoRoom();
    const existing22Out: RoundPlayerStats[] = demo.players
      .filter((p) => p.role === 'player')
      .map((p, idx) => ({
        playerId: p.id,
        damage: 0,
        damageTaken: 0,
        gold: 0,
        kills: 0,
        deaths: 0,
        assists: 0,
        healing: 0,
        heartsteelStacks: 0,
        customScore: 0,
        pentakills: 0,
        forcedBottom: false,
        team212: idx < 2 ? 'A' : idx < 4 ? 'B' : 'OUT',
      }));
    const applied = applyMappedRowsToRoundStats(
      existing22Out,
      [
        {
          rowId: 'r1',
          sourceName: '炫神',
          targetPlayerId: 'demo_p1',
          matchScore: 1,
          floor: 1,
          kills: 10,
          deaths: 5,
          assists: 12,
          damage: 45000,
          damageTaken: 20000,
          gold: 14000,
          healing: 1000,
          pentakills: 0,
        },
        {
          rowId: 'r4',
          sourceName: '老陈',
          targetPlayerId: 'demo_p4',
          matchScore: 1,
          floor: 4, // floor 4 would normally map to 'C', MUST preserve 'B' in 2+2+OUT!
          kills: 8,
          deaths: 7,
          assists: 15,
          damage: 38000,
          damageTaken: 22000,
          gold: 13000,
          healing: 1000,
          pentakills: 0,
        },
        {
          rowId: 'r5',
          sourceName: '小胖',
          targetPlayerId: 'demo_p5',
          matchScore: 1,
          floor: 5, // floor 5 would normally map to 'C', MUST preserve 'OUT'!
          kills: 12,
          deaths: 4,
          assists: 18,
          damage: 61000,
          damageTaken: 19000,
          gold: 15000,
          healing: 1500,
          pentakills: 0,
        },
      ],
      demo.players,
      { applyFloorTo212: true }
    );
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p4')?.team212).toBe('B');
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p5')?.team212).toBe('OUT');
    expect(applied.playerStats.find((s) => s.playerId === 'demo_p5')?.damage).toBe(61000);
  });

  it('sorts raw Riot LCU match history participants by participantId ascending in Format B', () => {
    const rawJson = JSON.stringify({
      participantIdentities: [
        { participantId: 1, player: { gameName: '一号位' } },
        { participantId: 2, player: { gameName: '二号位' } },
        { participantId: 3, player: { gameName: '三号位' } },
        { participantId: 4, player: { gameName: '四号位' } },
        { participantId: 5, player: { gameName: '五号位' } },
      ],
      participants: [
        { participantId: 5, teamId: 100, stats: { win: true, totalDamageDealtToChampions: 50000 } },
        { participantId: 2, teamId: 100, stats: { win: true, totalDamageDealtToChampions: 20000 } },
        { participantId: 4, teamId: 100, stats: { win: true, totalDamageDealtToChampions: 40000 } },
        { participantId: 1, teamId: 100, stats: { win: true, totalDamageDealtToChampions: 10000 } },
        { participantId: 3, teamId: 100, stats: { win: true, totalDamageDealtToChampions: 30000 } },
      ],
    });
    const res = parseLcuJsonText(rawJson);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.parsed.rows.map((r) => r.rawName)).toEqual([
      '一号位',
      '二号位',
      '三号位',
      '四号位',
      '五号位',
    ]);
  });

  it('v2.5.8 BUG-3: drops unmapped zero-stat absent seats in grab_1/solo, custom_10p, non-assistant 212, and excludeUnmappedSeats mode', () => {
    const demo = createDemoRoom();
    const blank5: RoundPlayerStats[] = demo.players
      .filter((p) => p.role === 'player')
      .map((p, idx) => ({
        playerId: p.id,
        damage: 0,
        damageTaken: 0,
        gold: 0,
        kills: 0,
        deaths: 0,
        assists: 0,
        healing: 0,
        heartsteelStacks: 0,
        customScore: 0,
        pentakills: 0,
        forcedBottom: false,
        team212: idx < 2 ? 'A' : idx === 2 ? 'B' : 'C',
        team10p: idx < 3 ? 'blue' : 'red',
      }));

    // 1. Non-assistant grab_1/solo or custom_10p: 4 mapped players -> absent Seat 5 (demo_p5) dropped (never damage=0 loser!)
    const fourMapped = [
      { rowId: 'r1', sourceName: '炫神', targetPlayerId: 'demo_p1', matchScore: 1, kills: 10, deaths: 4, assists: 12, damage: 45000, damageTaken: 10000, gold: 12000, healing: 500, pentakills: 0 },
      { rowId: 'r2', sourceName: '龙神', targetPlayerId: 'demo_p2', matchScore: 1, kills: 8, deaths: 5, assists: 14, damage: 38000, damageTaken: 11000, gold: 11000, healing: 500, pentakills: 0 },
      { rowId: 'r3', sourceName: '阿伟', targetPlayerId: 'demo_p3', matchScore: 1, kills: 6, deaths: 6, assists: 16, damage: 32000, damageTaken: 12000, gold: 10500, healing: 500, pentakills: 0 },
      { rowId: 'r4', sourceName: '老陈', targetPlayerId: 'demo_p4', matchScore: 1, kills: 5, deaths: 7, assists: 18, damage: 29000, damageTaken: 13000, gold: 10000, healing: 500, pentakills: 0 },
    ];
    const soloApplied = applyMappedRowsToRoundStats(blank5, fourMapped, demo.players, {
      applyFloorTo212: false,
      useAssistantGroups: false,
    });
    expect(soloApplied.playerStats.map((s) => s.playerId)).toEqual([
      'demo_p1',
      'demo_p2',
      'demo_p3',
      'demo_p4',
    ]);

    // 2. Assistant 2+2 with excludeUnmappedSeats: true -> absent Seat 5 dropped cleanly while real OUT player stays!
    const four22WithOut = [
      { ...fourMapped[0], assistantGroup: 'A' as const },
      { ...fourMapped[1], assistantGroup: 'A' as const },
      { ...fourMapped[2], assistantGroup: 'B' as const },
      { ...fourMapped[3], assistantGroup: 'B' as const },
    ];
    const asstExcluded = applyMappedRowsToRoundStats(blank5, four22WithOut, demo.players, {
      applyFloorTo212: true,
      useAssistantGroups: true,
      excludeUnmappedSeats: true,
    });
    expect(asstExcluded.playerStats.map((s) => s.playerId)).toEqual([
      'demo_p1',
      'demo_p2',
      'demo_p3',
      'demo_p4',
    ]);

    // 3. Real 5th OUT player WITH real match stats stays in playerStats with team212='OUT'
    const fiveWithRealOut = [
      ...four22WithOut,
      { rowId: 'r5', sourceName: '小胖', targetPlayerId: 'demo_p5', matchScore: 1, kills: 9, deaths: 4, assists: 10, damage: 41000, damageTaken: 9000, gold: 12000, healing: 200, pentakills: 0, assistantGroup: 'OUT' as const },
    ];
    const withRealOut = applyMappedRowsToRoundStats(blank5, fiveWithRealOut, demo.players, {
      applyFloorTo212: true,
      useAssistantGroups: true,
      excludeUnmappedSeats: true,
    });
    expect(withRealOut.playerStats).toHaveLength(5);
    expect(withRealOut.playerStats.find((s) => s.playerId === 'demo_p5')).toMatchObject({
      team212: 'OUT',
      damage: 41000,
    });
  });
});
