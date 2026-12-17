import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { HistoryTab } from '../components/HistoryTab';
import { LedgerSettlementTab } from '../components/LedgerSettlementTab';
import { RecordRoundTab } from '../components/RecordRoundTab';
import { RoomSettingsTab } from '../components/RoomSettingsTab';
import { RulesEncyclopediaTab } from '../components/RulesEncyclopediaTab';
import { ToolkitTab } from '../components/ToolkitTab';
import { createDemoRoom, createDemoAppState } from '../engine/demoData';

describe('UI component render smoke tests (all 6 tabs)', () => {
  const state = createDemoAppState();
  const room = createDemoRoom();

  it('renders RecordRoundTab cleanly with demo room and editing round', () => {
    const htmlNew = renderToStaticMarkup(
      <RecordRoundTab
        room={room}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
      />
    );
    expect(htmlNew).toContain('本局主局玩法');
    expect(htmlNew).toContain('分数已对平');
    expect(htmlNew).not.toContain('零和守恒校验误差');
    // Less-used tools sit behind 「更多」 (collapsed by default)
    expect(htmlNew).toContain('更多');
    expect(htmlNew).not.toContain('截图识别伤害');
    expect(htmlNew).not.toContain('NaN');

    const htmlEdit = renderToStaticMarkup(
      <RecordRoundTab
        room={room}
        displayMode="ranch"
        editingRound={room.rounds[0]}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
      />
    );
    expect(htmlEdit).toContain('正在编辑历史第');
    expect(htmlEdit).not.toContain('NaN');
  });

  it('renders LedgerSettlementTab cleanly with the minimal-steps plan & leaderboard', () => {
    const html = renderToStaticMarkup(
      <LedgerSettlementTab
        state={state}
        room={room}
        displayMode="both"
        onRecordCheckout={() => {}}
        onDeletePayment={() => {}}
        onImportJson={() => ({ ok: true })}
      />
    );
    expect(html).toContain('散场清分方案');
    expect(html).toContain('最少');
    expect(html).not.toContain('Bitmask DP');
    expect(html).toContain('炫神');
    expect(html).not.toContain('NaN');
  });

  it('renders RoomSettingsTab cleanly with hooks, ranch units, and players', () => {
    const html = renderToStaticMarkup(
      <RoomSettingsTab
        room={room}
        rooms={state.rooms}
        displayMode="ranch"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    expect(html).toContain('把挂管理器');
    expect(html).toContain('鸡 / 羊 / 牛');
    expect(html).not.toContain('NaN');
  });

  it('renders HistoryTab cleanly with all 4 demo rounds', () => {
    const html = renderToStaticMarkup(
      <HistoryTab
        room={room}
        displayMode="both"
        onEditRound={() => {}}
        onSetVoidScope={() => {}}
        onDeleteRound={() => {}}
      />
    );
    expect(html).toContain('第 1 局');
    expect(html).toContain('第 4 局');
    expect(html).toContain('主局作废');
    expect(html).not.toContain('NaN');
  });

  it('renders ToolkitTab (212 draw + 马喽局 order) cleanly', () => {
    const html = renderToStaticMarkup(<ToolkitTab room={room} />);
    expect(html).toContain('212 抽签分队');
    expect(html).toContain('马喽局顺位');
    expect(html).toContain('炫神');
    expect(html).not.toContain('趣味随机分池模拟器');
    expect(html).not.toContain('NaN');
  });

  it('renders the short RulesEncyclopediaTab with the main modes and 3 banned Hextech augments', () => {
    const html = renderToStaticMarkup(
      <RulesEncyclopediaTab onQuickApplyRule={() => {}} />
    );
    expect(html).toContain('俯冲轰炸');
    expect(html).toContain('小丑学院');
    expect(html).toContain('鲨鱼诱饵');
    expect(html).toContain('4抓1');
    expect(html).toContain('212 分队');
    expect(html).toContain('把挂 / 单挑');
    expect(html).toContain('凑十 / 末三位');
    expect(html).toContain('套用 4抓1');
    expect(html).not.toContain('NaN');
  });
});
