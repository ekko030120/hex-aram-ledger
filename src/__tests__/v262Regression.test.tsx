import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import { AssistantSetupStrip } from '../components/AssistantSetupStrip';
import { createDemoRoom } from '../engine/demoData';
import { calculateRoundSettlement } from '../engine/roundEngine';
import {
  adjustBaseStakeForModeSwitch,
  assistantMetric,
  assistantSetupToWebMainRule,
} from '../sync/assistantSetup';
import { renderNightBoardCard } from '../sync/nightBoardCard';
import { AssistantSetupPayload, MatchIngestPayload, NightBoard } from '../sync/types';

describe('v2.6.2 cross-end solo payout & resilience regressions', () => {
  it('shows zero mismatch on AssistantSetupStrip when 3p desktop solo keep_mid canonicalizes to head_tail', () => {
    const setup3p: AssistantSetupPayload = {
      active: true,
      mode: 'solo',
      modeLabel: '各自为战',
      ruleLabel: '三人场·1收2跑3出',
      soloPayout: 'head_tail',
      formula: '各自为战（1收2跑3出）· 共 3 人',
      groupsLocked: false,
      floorOrdered: false,
      rosterSource: 'manual',
      rev: 3,
      updatedAt: new Date().toISOString(),
      senderName: '阿乐',
      players: [
        { name: '阿乐', multiplier: 1, factorPct: 100, isHost: true, excluded: false },
        { name: '小陈', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
        { name: '大飞', multiplier: 1, factorPct: 100, isHost: false, excluded: false },
      ],
      hooks: [],
    };

    const alignedHtml = renderToStaticMarkup(
      <AssistantSetupStrip
        setup={setup3p}
        webMode="grab_2"
        webGrab2Variant="head_tail"
        playerCount={3}
        canAlign={true}
      />
    );
    expect(alignedHtml).not.toContain('不一致');

    const mismatchedHtml = renderToStaticMarkup(
      <AssistantSetupStrip
        setup={setup3p}
        webMode="grab_2"
        webGrab2Variant="keep3_paired"
        playerCount={3}
        canAlign={true}
      />
    );
    expect(mismatchedHtml).toContain('不一致');
  });

  it('maps desktop 3p solo ingest assistantSoloPayout from mode_212 to grab_2 with halved per-member stake and exact desktop parity', () => {
    const room = createDemoRoom();
    const players = room.players.slice(0, 3);

    const runImportPipeline = (payout: NonNullable<MatchIngestPayload['assistantSoloPayout']>) => {
      const prevMain = {
        ...room.defaultRules.main,
        mode: 'mode_212' as const,
        baseStakeCents: 20000, // 212 team stake = 2x per-member stake (10000)
        grab2Variant: 'keep3_paired' as const,
      };
      const mapped = assistantSetupToWebMainRule(
        { mode: 'solo', soloPayout: payout },
        prevMain.mode,
        prevMain.grab2Variant
      );
      const nextBaseStake = adjustBaseStakeForModeSwitch(
        prevMain.baseStakeCents,
        prevMain.mode,
        mapped.mode,
        prevMain.grab1PayoutStyle,
        prevMain.custom10pVariant
      );
      expect(nextBaseStake).toBe(10000);

      const ruleSnapshot = {
        ...room.defaultRules,
        main: {
          ...prevMain,
          mode: mapped.mode,
          grab2Variant: mapped.grab2Variant,
          baseStakeCents: nextBaseStake,
        },
        metric: assistantMetric(room.defaultRules.metric, false),
        winLoss: { ...room.defaultRules.winLoss, enabled: false },
        damageGapCrit: { ...room.defaultRules.damageGapCrit, enabled: false },
        niuniu: { ...room.defaultRules.niuniu, enabled: false },
        jinhua: { ...room.defaultRules.jinhua, enabled: false },
        damageDiff: { ...room.defaultRules.damageDiff, enabled: false },
        unitPresetSnapshot: room.unitPreset,
        persistentHooksSnapshot: [],
      };

      const res = calculateRoundSettlement(
        {
          id: `r_auto_${payout}`,
          roundNumber: 1,
          createdAt: new Date().toISOString(),
          matchOutcome: 'win',
          variantTags: [],
          note: '',
          voidScope: 'none',
          luckySeed: 1,
          ruleSnapshot,
          playerStats: [
            { playerId: players[0].id, damage: 40000, damageTaken: 10000, gold: 12000, kills: 10, deaths: 3, assists: 10, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
            { playerId: players[1].id, damage: 25000, damageTaken: 12000, gold: 11000, kills: 5, deaths: 5, assists: 12, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
            { playerId: players[2].id, damage: 15000, damageTaken: 14000, gold: 10000, kills: 2, deaths: 8, assists: 9, healing: 0, heartsteelStacks: 0, customScore: 0, pentakills: 0, forcedBottom: false },
          ],
          persistentHookEntries: [],
          adhocHooks: [],
          bonusFines: [],
          sideBets: [],
        },
        players,
        []
      );
      return { mapped, res };
    };

    const wta = runImportPipeline('winner_all');
    expect(wta.mapped).toEqual({ mode: 'grab_2', grab2Variant: 'winner_takes_all' });
    expect(wta.res.playerBreakdowns.map((b) => b.totalCents)).toEqual([20000, -10000, -10000]);

    const ht = runImportPipeline('head_tail');
    expect(ht.mapped).toEqual({ mode: 'grab_2', grab2Variant: 'head_tail' });
    expect(ht.res.playerBreakdowns.map((b) => b.totalCents)).toEqual([10000, 0, -10000]);
  });

  it('renders night board share card safely even when legacy board payload omits hooks', () => {
    const drawn: string[] = [];
    const fakeCtx = {
      scale: () => {},
      fillRect: () => {},
      beginPath: () => {},
      moveTo: () => {},
      lineTo: () => {},
      quadraticCurveTo: () => {},
      arcTo: () => {},
      closePath: () => {},
      fill: () => {},
      stroke: () => {},
      measureText: (txt: string) => ({ width: txt.length * 10 }),
      fillText: (txt: string) => drawn.push(txt),
      fillStyle: '',
      strokeStyle: '',
      lineWidth: 1,
      font: '',
      textAlign: 'left',
    };
    const fakeCanvas = {
      width: 0,
      height: 0,
      getContext: () => fakeCtx,
    } as unknown as HTMLCanvasElement;

    const legacyBoard = {
      date: '2026-12-27',
      unit: '分',
      ruleLabel: '三人场·2、3给1',
      rounds: 1,
      remakes: 0,
      lastGameAtMs: 0,
      people: [
        { name: '阿乐', games: 1, wins: 1, lasts: 0, net: 200, avgDamage: 40000, maxDamage: 40000 },
        { name: '小陈', games: 1, wins: 0, lasts: 0, net: -100, avgDamage: 25000, maxDamage: 25000 },
        { name: '大飞', games: 1, wins: 0, lasts: 1, net: -100, avgDamage: 15000, maxDamage: 15000 },
      ],
      transfers: [
        { from: '小陈', to: '阿乐', amount: 100 },
        { from: '大飞', to: '阿乐', amount: 100 },
      ],
      games: [],
      text: '',
      senderName: '阿乐',
      updatedAt: new Date().toISOString(),
    } as unknown as NightBoard;

    expect(() => renderNightBoardCard(fakeCanvas, legacyBoard)).not.toThrow();
    expect(drawn.some((s) => s.includes('三人场·2、3给1'))).toBe(true);
  });
});
