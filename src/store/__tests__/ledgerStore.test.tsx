import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { LedgerSettlementTab } from '../../components/LedgerSettlementTab';
import { RecordRoundTab } from '../../components/RecordRoundTab';
import { RoomSettingsTab } from '../../components/RoomSettingsTab';
import { createDemoRoom, createDemoAppState } from '../../engine/demoData';
import { exportAppStateJson } from '../../engine/export';
import { calculateRoundSettlement } from '../../engine/roundEngine';
import {
  buildMidGameCheckoutPayments,
  computeRoomLedger,
} from '../../engine/settlement';
import { AMOUNT_SCALE, PersistentHook, Room, RoundInput } from '../../engine/types';
import {
  STORAGE_KEY,
  appendPersistentHooksDeduplicated,
  applyCheckoutPaymentsToRoom,
  applyPersistentHookPatch,
  buildBatchHooksForChallenger,
  hasActiveHookForPair,
  loadInitialAppStateFromStorage,
  mergeCrossTabStatePreservingCloudRoom,
  parseCrossTabStorageEvent,
  subscribeToCrossTabSync,
} from '../ledgerHelpers';

describe('mid-game checkout pauses active persistent hooks', () => {
  it('pauses all active hooks involving the checked-out player (as A or B) while preserving H2H history and unrelated hooks', () => {
    const baseRoom = createDemoRoom();
    const extraHookAsB: PersistentHook = {
      id: 'hook_p3_p1',
      playerAId: 'demo_p3',
      playerBId: 'demo_p1',
      stakeCents: 100 * AMOUNT_SCALE,
      metric: 'inherit',
      active: true,
      createdAt: '2025-05-01T10:00:00.000Z',
      note: '阿伟挂炫神',
    };
    const unrelatedHook: PersistentHook = {
      id: 'hook_p2_p3',
      playerAId: 'demo_p2',
      playerBId: 'demo_p3',
      stakeCents: 100 * AMOUNT_SCALE,
      metric: 'inherit',
      active: true,
      createdAt: '2025-05-01T10:00:00.000Z',
      note: '龙伟把挂',
    };
    const alreadyPausedHook: PersistentHook = {
      id: 'hook_p1_p4_paused',
      playerAId: 'demo_p1',
      playerBId: 'demo_p4',
      stakeCents: 100 * AMOUNT_SCALE,
      metric: 'inherit',
      active: false,
      createdAt: '2025-05-01T10:00:00.000Z',
      note: '已暂停历史把挂',
    };

    const room: Room = {
      ...baseRoom,
      persistentHooks: [
        ...baseRoom.persistentHooks,
        extraHookAsB,
        unrelatedHook,
        alreadyPausedHook,
      ],
    };

    const ledgerBefore = computeRoomLedger(room);
    const xuanLongBefore = ledgerBefore.hookStats.find(
      (hs) => hs.hook.id === 'demo_hook_1'
    );
    expect(xuanLongBefore).toBeDefined();
    expect(xuanLongBefore!.roundsSettled).toBeGreaterThan(0);

    const payments = buildMidGameCheckoutPayments(room, 'demo_p1');
    expect(payments.length).toBeGreaterThan(0);

    const afterCheckout = applyCheckoutPaymentsToRoom(
      room,
      payments,
      'demo_p1'
    );

    // Departing player marked inactive; others stay active
    expect(afterCheckout.players.find((p) => p.id === 'demo_p1')?.active).toBe(
      false
    );
    expect(afterCheckout.players.find((p) => p.id === 'demo_p2')?.active).toBe(
      true
    );

    // All hooks involving demo_p1 (as playerAId or playerBId) are paused, not deleted
    expect(afterCheckout.persistentHooks).toHaveLength(
      room.persistentHooks.length
    );
    expect(
      afterCheckout.persistentHooks.find((h) => h.id === 'demo_hook_1')?.active
    ).toBe(false);
    expect(
      afterCheckout.persistentHooks.find((h) => h.id === 'hook_p3_p1')?.active
    ).toBe(false);
    expect(
      afterCheckout.persistentHooks.find((h) => h.id === 'hook_p1_p4_paused')
        ?.active
    ).toBe(false);
    // Unrelated hook remains active
    expect(
      afterCheckout.persistentHooks.find((h) => h.id === 'hook_p2_p3')?.active
    ).toBe(true);

    // Ledger balance cleared to 0, zero-sum preserved, H2H history intact
    const ledgerAfter = computeRoomLedger(afterCheckout);
    expect(
      ledgerAfter.players.find((p) => p.playerId === 'demo_p1')?.unsettledCents
    ).toBe(0);
    expect(ledgerAfter.unsettledZeroSumCents).toBe(0);
    expect(ledgerAfter.gameNetZeroSumCents).toBe(0);

    const xuanLongAfter = ledgerAfter.hookStats.find(
      (hs) => hs.hook.id === 'demo_hook_1'
    );
    expect(xuanLongAfter?.winsA).toBe(xuanLongBefore!.winsA);
    expect(xuanLongAfter?.winsB).toBe(xuanLongBefore!.winsB);
    expect(xuanLongAfter?.draws).toBe(xuanLongBefore!.draws);
    expect(xuanLongAfter?.netAtoBCents).toBe(xuanLongBefore!.netAtoBCents);
    expect(xuanLongAfter?.roundsSettled).toBe(xuanLongBefore!.roundsSettled);

    // Next round does not settle paused hooks, while unrelated active hook still settles
    const nextRound: RoundInput = {
      id: 'round_after_checkout',
      roundNumber: 5,
      createdAt: '2025-05-01T12:00:00.000Z',
      matchOutcome: 'win',
      variantTags: [],
      note: '',
      voidScope: 'none',
      luckySeed: 42,
      playerStats: [
        {
          playerId: 'demo_p1',
          damage: 50000,
          damageTaken: 10000,
          gold: 12000,
          kills: 10,
          deaths: 5,
          assists: 10,
          healing: 0,
          heartsteelStacks: 0,
          customScore: 0,
          pentakills: 0,
          forcedBottom: false,
        },
        {
          playerId: 'demo_p2',
          damage: 40000,
          damageTaken: 10000,
          gold: 12000,
          kills: 8,
          deaths: 5,
          assists: 10,
          healing: 0,
          heartsteelStacks: 0,
          customScore: 0,
          pentakills: 0,
          forcedBottom: false,
        },
        {
          playerId: 'demo_p3',
          damage: 30000,
          damageTaken: 10000,
          gold: 12000,
          kills: 6,
          deaths: 5,
          assists: 10,
          healing: 0,
          heartsteelStacks: 0,
          customScore: 0,
          pentakills: 0,
          forcedBottom: false,
        },
      ],
      ruleSnapshot: {
        ...afterCheckout.defaultRules,
        unitPresetSnapshot: afterCheckout.unitPreset,
        persistentHooksSnapshot: afterCheckout.persistentHooks,
      },
      persistentHookEntries: [],
      adhocHooks: [],
      bonusFines: [],
      sideBets: [],
    };
    const nextRes = calculateRoundSettlement(
      nextRound,
      afterCheckout.players,
      afterCheckout.persistentHooks
    );
    expect(nextRes.persistentHookResults.map((r) => r.hookId)).toEqual([
      'hook_p2_p3',
    ]);
    expect(nextRes.zeroSumCheckCents).toBe(0);
  });

  it('keeps player and hooks active when deactivatePlayerId is omitted', () => {
    const room = createDemoRoom();
    const payments = buildMidGameCheckoutPayments(room, 'demo_p1');
    const afterPartial = applyCheckoutPaymentsToRoom(room, payments);

    expect(afterPartial.players.find((p) => p.id === 'demo_p1')?.active).toBe(
      true
    );
    expect(
      afterPartial.persistentHooks.find((h) => h.id === 'demo_hook_1')?.active
    ).toBe(true);
    expect(
      computeRoomLedger(afterPartial).players.find(
        (p) => p.playerId === 'demo_p1'
      )?.unsettledCents
    ).toBe(0);
  });
});

describe('one-click 1v4 persistent hook helper (buildBatchHooksForChallenger & deduplication)', () => {
  it('binds challenger against all other active on-table players while skipping existing active pairs in either direction, spectators, and inactive players', () => {
    const demo = createDemoRoom();
    // Mark demo_p5 inactive to verify inactive players are excluded
    const room: Room = {
      ...demo,
      players: demo.players.map((p) =>
        p.id === 'demo_p5' ? { ...p, active: false } : p
      ),
    };

    // Demo room already has active hook (demo_p1 vs demo_p2)
    const resFromP1 = buildBatchHooksForChallenger(room, 'demo_p1', {
      stakeCents: 200 * AMOUNT_SCALE,
      metric: 'damage',
      note: '  一人挂全场  ',
      now: '2025-05-01T11:00:00.000Z',
      idPrefix: 'batch_test',
    });

    // Eligible active non-spectator opponents: demo_p2, demo_p3, demo_p4 (excludes self, demo_p5[inactive], demo_spec[spectator])
    expect(resFromP1.eligibleOpponentIds).toEqual([
      'demo_p2',
      'demo_p3',
      'demo_p4',
    ]);
    expect(resFromP1.skippedOpponentIds).toEqual(['demo_p2']);
    expect(resFromP1.created).toHaveLength(2);
    expect(resFromP1.created.map((h) => h.playerBId)).toEqual([
      'demo_p3',
      'demo_p4',
    ]);
    expect(resFromP1.created.every((h) => h.playerAId === 'demo_p1')).toBe(
      true
    );
    expect(
      resFromP1.created.every(
        (h) =>
          h.stakeCents === 200 * AMOUNT_SCALE &&
          h.metric === 'damage' &&
          h.active === true &&
          h.note === '一人挂全场'
      )
    ).toBe(true);
    expect(new Set(resFromP1.created.map((h) => h.id)).size).toBe(2);

    // Reverse direction check: demo_p2 challenging also skips demo_p1 because (demo_p1, demo_p2) is active!
    const resFromP2 = buildBatchHooksForChallenger(room, 'demo_p2', {
      stakeCents: 100 * AMOUNT_SCALE,
      metric: 'inherit',
    });
    expect(resFromP2.skippedOpponentIds).toEqual(['demo_p1']);
    expect(resFromP2.created.map((h) => h.playerBId)).toEqual([
      'demo_p3',
      'demo_p4',
    ]);
  });

  it('creates all 4 hooks when existing pair is paused (active: false), and second click is idempotent', () => {
    const demo = createDemoRoom();
    const roomWithPausedHook: Room = {
      ...demo,
      persistentHooks: demo.persistentHooks.map((h) => ({
        ...h,
        active: false,
      })),
    };

    const first = buildBatchHooksForChallenger(roomWithPausedHook, 'demo_p1', {
      stakeCents: 0, // should clamp to >= 1 cent
      metric: 'inherit',
      note: '   ',
    });
    expect(first.eligibleOpponentIds).toEqual([
      'demo_p2',
      'demo_p3',
      'demo_p4',
      'demo_p5',
    ]);
    expect(first.skippedOpponentIds).toEqual([]);
    expect(first.created).toHaveLength(4);
    expect(first.created.every((h) => h.stakeCents === 1)).toBe(true);
    expect(first.created.every((h) => h.note === undefined)).toBe(true);

    const updatedHooks = appendPersistentHooksDeduplicated(
      roomWithPausedHook.persistentHooks,
      first.created
    );
    // 1 paused historical hook preserved + 4 new active hooks
    expect(updatedHooks).toHaveLength(5);
    expect(hasActiveHookForPair(updatedHooks, 'demo_p1', 'demo_p2')).toBe(true);

    // Second invocation creates 0 hooks and skips all 4
    const second = buildBatchHooksForChallenger(
      { ...roomWithPausedHook, persistentHooks: updatedHooks },
      'demo_p1',
      {
        stakeCents: 100 * AMOUNT_SCALE,
        metric: 'inherit',
      }
    );
    expect(second.created).toEqual([]);
    expect(second.skippedOpponentIds).toHaveLength(4);
  });

  it('rejects spectators, inactive/checked-out challengers, and invalid non-finite stakes', () => {
    const demo = createDemoRoom();
    const afterCheckout = applyCheckoutPaymentsToRoom(
      demo,
      buildMidGameCheckoutPayments(demo, 'demo_p1'),
      'demo_p1'
    );

    // Spectator cannot batch-bind 1vN hooks
    expect(
      buildBatchHooksForChallenger(demo, 'demo_spec', {
        stakeCents: 100 * AMOUNT_SCALE,
        metric: 'inherit',
      })
    ).toEqual({
      created: [],
      skippedOpponentIds: [],
      eligibleOpponentIds: [],
    });

    // Checked-out / inactive player cannot batch-bind 1vN hooks
    expect(
      buildBatchHooksForChallenger(afterCheckout, 'demo_p1', {
        stakeCents: 100 * AMOUNT_SCALE,
        metric: 'inherit',
      })
    ).toEqual({
      created: [],
      skippedOpponentIds: [],
      eligibleOpponentIds: [],
    });

    // Non-finite stakeCents (NaN / Infinity) clamps safely to 1 cent, never NaN
    const nanStakeRes = buildBatchHooksForChallenger(demo, 'demo_p3', {
      stakeCents: Number.NaN,
      metric: 'inherit',
    });
    expect(nanStakeRes.created).toHaveLength(4);
    expect(
      nanStakeRes.created.every(
        (h) => Number.isFinite(h.stakeCents) && h.stakeCents === 1
      )
    ).toBe(true);
  });

  it('deduplicates self-hooks and duplicate pairs within an incoming batch and handles invalid challengers', () => {
    const demo = createDemoRoom();
    expect(
      buildBatchHooksForChallenger(demo, 'nonexistent', {
        stakeCents: 100,
        metric: 'inherit',
      })
    ).toEqual({
      created: [],
      skippedOpponentIds: [],
      eligibleOpponentIds: [],
    });

    const dupBatch: PersistentHook[] = [
      {
        id: 'h_self',
        playerAId: 'demo_p1',
        playerBId: 'demo_p1',
        stakeCents: 100,
        metric: 'inherit',
        active: true,
        createdAt: '2025-05-01T10:00:00.000Z',
      },
      {
        id: 'h_existing_rev',
        playerAId: 'demo_p2',
        playerBId: 'demo_p1',
        stakeCents: 100,
        metric: 'inherit',
        active: true,
        createdAt: '2025-05-01T10:00:00.000Z',
      },
      {
        id: 'h_new_1',
        playerAId: 'demo_p1',
        playerBId: 'demo_p3',
        stakeCents: 100,
        metric: 'inherit',
        active: true,
        createdAt: '2025-05-01T10:00:00.000Z',
      },
      {
        id: 'h_new_1_rev_dup',
        playerAId: 'demo_p3',
        playerBId: 'demo_p1',
        stakeCents: 200,
        metric: 'inherit',
        active: true,
        createdAt: '2025-05-01T10:00:00.000Z',
      },
    ];

    const appended = appendPersistentHooksDeduplicated(
      demo.persistentHooks,
      dupBatch
    );
    expect(appended).toHaveLength(demo.persistentHooks.length + 1);
    expect(appended[appended.length - 1].id).toBe('h_new_1');

    // No-op append returns the exact same array reference
    const noop = appendPersistentHooksDeduplicated(appended, [
      dupBatch[0],
      dupBatch[1],
      dupBatch[3],
    ]);
    expect(noop).toBe(appended);
  });
});

describe('cross-tab localStorage sync validation and listener', () => {
  it('loads valid persisted state with loadedFromStorage=true and falls back cleanly on empty/corrupt/throwing storage', () => {
    const savedState = createDemoAppState();
    savedState.displayMode = 'numeric';
    savedState.rooms[0].name = '已持久化的房间';
    const raw = exportAppStateJson(savedState);

    const loadedValid = loadInitialAppStateFromStorage({
      getItem: (key) => (key === STORAGE_KEY ? raw : null),
    });
    expect(loadedValid.loadedFromStorage).toBe(true);
    expect(loadedValid.state.displayMode).toBe('numeric');
    expect(loadedValid.state.rooms[0].name).toBe('已持久化的房间');

    const loadedEmpty = loadInitialAppStateFromStorage({
      getItem: () => null,
    });
    expect(loadedEmpty.loadedFromStorage).toBe(false);
    expect(loadedEmpty.state.rooms.length).toBe(1);

    const loadedCorrupt = loadInitialAppStateFromStorage({
      getItem: () => '{broken-json',
    });
    expect(loadedCorrupt.loadedFromStorage).toBe(false);

    const loadedThrowing = loadInitialAppStateFromStorage({
      getItem: () => {
        throw new Error('storage blocked');
      },
    });
    expect(loadedThrowing.loadedFromStorage).toBe(false);
  });

  it('parses valid STORAGE_KEY updates and rejects wrong keys, empty values, wrong storageArea, or invalid/non-zero-sum JSON', () => {
    const validState = createDemoAppState();
    const validJson = exportAppStateJson(validState);
    const mockLocal = {} as Storage;
    const mockSession = {} as Storage;

    // Valid event
    const parsed = parseCrossTabStorageEvent(
      { key: STORAGE_KEY, newValue: validJson, storageArea: mockLocal },
      STORAGE_KEY,
      mockLocal
    );
    expect(parsed).not.toBeNull();
    expect(parsed?.rooms[0].id).toBe(validState.rooms[0].id);

    // Wrong key
    expect(
      parseCrossTabStorageEvent(
        { key: 'unrelated_key', newValue: validJson, storageArea: mockLocal },
        STORAGE_KEY,
        mockLocal
      )
    ).toBeNull();

    // Cleared / removed key
    expect(
      parseCrossTabStorageEvent(
        { key: null, newValue: null, storageArea: mockLocal },
        STORAGE_KEY,
        mockLocal
      )
    ).toBeNull();
    expect(
      parseCrossTabStorageEvent(
        { key: STORAGE_KEY, newValue: null, storageArea: mockLocal },
        STORAGE_KEY,
        mockLocal
      )
    ).toBeNull();

    // Wrong storageArea (e.g. sessionStorage)
    expect(
      parseCrossTabStorageEvent(
        { key: STORAGE_KEY, newValue: validJson, storageArea: mockSession },
        STORAGE_KEY,
        mockLocal
      )
    ).toBeNull();

    // Malformed JSON
    expect(
      parseCrossTabStorageEvent(
        { key: STORAGE_KEY, newValue: '{not-valid-json', storageArea: mockLocal },
        STORAGE_KEY,
        mockLocal
      )
    ).toBeNull();

    // Corrupted non-zero-sum payload rejected by parseAndValidateImportJson
    const corrupted = JSON.parse(validJson);
    corrupted.rooms[0].rounds[0].result.playerBreakdowns[0].totalCents += 500;
    expect(
      parseCrossTabStorageEvent(
        {
          key: STORAGE_KEY,
          newValue: JSON.stringify(corrupted),
          storageArea: mockLocal,
        },
        STORAGE_KEY,
        mockLocal
      )
    ).toBeNull();
  });

  it('subscribes to window storage events, delivers validated updates, and cleans up on unsubscribe', () => {
    const listeners = new Set<EventListenerOrEventListenerObject>();
    const mockLocal = {} as Storage;
    const fakeWindow = {
      localStorage: mockLocal,
      addEventListener: vi.fn(
        (type: string, cb: EventListenerOrEventListenerObject) => {
          if (type === 'storage') listeners.add(cb);
        }
      ),
      removeEventListener: vi.fn(
        (type: string, cb: EventListenerOrEventListenerObject) => {
          if (type === 'storage') listeners.delete(cb);
        }
      ),
    };

    const dispatchStorage = (payload: Partial<StorageEvent>) => {
      for (const listener of listeners) {
        if (typeof listener === 'function') {
          listener(payload as Event);
        }
      }
    };

    const onSync = vi.fn();
    const unsubscribe = subscribeToCrossTabSync(fakeWindow, onSync);

    expect(fakeWindow.addEventListener).toHaveBeenCalledTimes(1);

    const incomingState = createDemoAppState();
    incomingState.displayMode = 'ranch';
    incomingState.rooms[0].name = '跨标签页同步桌';

    // Invalid payload ignored
    dispatchStorage({
      key: STORAGE_KEY,
      newValue: '{"schemaVersion": 99}',
      storageArea: mockLocal,
    });
    expect(onSync).not.toHaveBeenCalled();

    // Valid payload delivered
    dispatchStorage({
      key: STORAGE_KEY,
      newValue: exportAppStateJson(incomingState),
      storageArea: mockLocal,
    });
    expect(onSync).toHaveBeenCalledTimes(1);
    expect(onSync.mock.calls[0][0].displayMode).toBe('ranch');
    expect(onSync.mock.calls[0][0].rooms[0].name).toBe('跨标签页同步桌');

    // Unsubscribe cleans up listener
    unsubscribe();
    expect(fakeWindow.removeEventListener).toHaveBeenCalledTimes(1);
    expect(listeners.size).toBe(0);

    dispatchStorage({
      key: STORAGE_KEY,
      newValue: exportAppStateJson(incomingState),
      storageArea: mockLocal,
    });
    expect(onSync).toHaveBeenCalledTimes(1);
  });

  it('preserves active cloud-synced room during cross-tab localStorage updates so stale baseVersion 409 conflicts cannot occur', () => {
    const cloudRoom = { ...createDemoRoom(), id: 'cloud_room_1', name: '云端桌 v1' };
    const offlineRoom = { ...createDemoRoom(), id: 'local_room_2', name: '本地旧名' };
    const prevState = {
      ...createDemoAppState(),
      activeRoomId: 'cloud_room_1',
      displayMode: 'both' as const,
      rooms: [cloudRoom, offlineRoom],
    };

    const tab2SyncedState = {
      ...prevState,
      activeRoomId: 'local_room_2',
      displayMode: 'ranch' as const,
      rooms: [
        { ...cloudRoom, name: 'Tab2 写入的云端桌 v2' },
        { ...offlineRoom, name: '本地新名' },
      ],
    };

    const merged = mergeCrossTabStatePreservingCloudRoom(
      prevState,
      tab2SyncedState,
      'cloud_room_1'
    );
    // Cloud-synced room remains untouched (SSE is sole authority for cloud room version)
    expect(merged.rooms.find((r) => r.id === 'cloud_room_1')?.name).toBe('云端桌 v1');
    expect(merged.activeRoomId).toBe('cloud_room_1');
    // Offline room and global display preferences still merge cleanly across tabs
    expect(merged.rooms.find((r) => r.id === 'local_room_2')?.name).toBe('本地新名');
    expect(merged.displayMode).toBe('ranch');
  });
});

describe('UI render regression checks for 1v4 hook button & checked-out rooms', () => {
  it('renders one-click 1v4 hook button with accurate non-duplicate count in RoomSettingsTab', () => {
    const state = createDemoAppState();
    const demo = createDemoRoom();

    // Demo room: 5 active players, default hookA=demo_p1 already has 1 active hook with demo_p2 => +3
    const htmlDemo = renderToStaticMarkup(
      <RoomSettingsTab
        room={demo}
        rooms={state.rooms}
        displayMode="both"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onAddHooks={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    expect(htmlDemo).toContain('一人挂四家 (+3)');

    // When all 4 hooks are already active for demo_p1 => shows 已全挂
    const allBound = buildBatchHooksForChallenger(demo, 'demo_p1', {
      stakeCents: 100 * AMOUNT_SCALE,
      metric: 'inherit',
    });
    const fullRoom: Room = {
      ...demo,
      persistentHooks: appendPersistentHooksDeduplicated(
        demo.persistentHooks,
        allBound.created
      ),
    };
    const htmlFull = renderToStaticMarkup(
      <RoomSettingsTab
        room={fullRoom}
        rooms={state.rooms}
        displayMode="both"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onAddHooks={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    expect(htmlFull).toContain('一人挂四家 (已全挂)');

    // Non-4-opponent room (3 active players => 2 other active opponents, 0 hooks)
    const threePlayerRoom: Room = {
      ...demo,
      persistentHooks: [],
      players: demo.players.map((p) =>
        p.id === 'demo_p4' || p.id === 'demo_p5' ? { ...p, active: false } : p
      ),
    };
    const htmlThree = renderToStaticMarkup(
      <RoomSettingsTab
        room={threePlayerRoom}
        rooms={state.rooms}
        displayMode="both"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onAddHooks={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    expect(htmlThree).toContain('一键挂其余在场 (+2/2)');

    // When all players are inactive, fallback challenger is inactive => button shows 已下桌不可挂全场
    const allInactiveRoom: Room = {
      ...demo,
      players: demo.players.map((p) =>
        p.role === 'player' ? { ...p, active: false } : p
      ),
    };
    const htmlInactive = renderToStaticMarkup(
      <RoomSettingsTab
        room={allInactiveRoom}
        rooms={state.rooms}
        displayMode="both"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onAddHooks={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    expect(htmlInactive).toContain('已下桌不可挂全场');
  });

  it('renders RecordRoundTab and LedgerSettlementTab cleanly after mid-game checkout deactivates player & pauses hooks', () => {
    const demo = createDemoRoom();
    const payments = buildMidGameCheckoutPayments(demo, 'demo_p1');
    const afterCheckout = applyCheckoutPaymentsToRoom(
      demo,
      payments,
      'demo_p1'
    );

    const html = renderToStaticMarkup(
      <RecordRoundTab
        room={afterCheckout}
        displayMode="both"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
      />
    );
    expect(html).toContain('本局主局玩法');
    expect(html).toContain('第 5 局');
    expect(html).toContain('确认保存第 5 局');
    expect(html).not.toContain('NaN');

    const ledgerState = {
      ...createDemoAppState(),
      rooms: [afterCheckout],
      activeRoomId: afterCheckout.id,
    };
    const htmlLedger = renderToStaticMarkup(
      <LedgerSettlementTab
        state={ledgerState}
        room={afterCheckout}
        displayMode="both"
        onRecordCheckout={() => {}}
        onDeletePayment={() => {}}
        onImportJson={() => ({ ok: true })}
      />
    );
    expect(htmlLedger).toContain('已暂停');
    expect(htmlLedger).toContain('分数已对平');
    expect(htmlLedger).not.toContain('NaN');
  });

  it('v2.5.8 BUG-8 & BUG-7: blocks Pause->Create->Resume duplicate active hooks and defaults mode_212 hook stake to half team stake', () => {
    const h1: PersistentHook = {
      id: 'h1',
      playerAId: 'demo_p1',
      playerBId: 'demo_p2',
      stakeCents: 1000,
      metric: 'inherit',
      active: false, // paused
      createdAt: '2026-01-01T00:00:00.000Z',
    };
    const h2: PersistentHook = {
      id: 'h2',
      playerAId: 'demo_p2',
      playerBId: 'demo_p1', // reversed pair, active!
      stakeCents: 1000,
      metric: 'inherit',
      active: true,
      createdAt: '2026-01-01T00:05:00.000Z',
    };
    const hooks = [h1, h2];

    // Attempting to resume h1 while h2 is active for the same pair MUST be blocked!
    const blocked = applyPersistentHookPatch(hooks, 'h1', { active: true });
    expect(blocked).toBe(hooks);
    expect(blocked.filter((h) => h.active)).toHaveLength(1);

    // Pausing h2 first, then resuming h1 succeeds cleanly!
    const pausedH2 = applyPersistentHookPatch(hooks, 'h2', { active: false });
    const resumedH1 = applyPersistentHookPatch(pausedH2, 'h1', { active: true });
    expect(resumedH1.find((h) => h.id === 'h1')?.active).toBe(true);
    expect(resumedH1.find((h) => h.id === 'h2')?.active).toBe(false);

    // Self-hook patch blocked
    const selfBlocked = applyPersistentHookPatch(hooks, 'h1', { playerBId: 'demo_p1' });
    expect(selfBlocked).toBe(hooks);

    // RoomSettingsTab disables "恢复" button for conflicting paused hook AND defaults mode_212 hook stake to half team stake (1000 -> 10)
    const demo212: Room = {
      ...createDemoRoom(),
      defaultRules: {
        ...createDemoRoom().defaultRules,
        main: {
          ...createDemoRoom().defaultRules.main,
          mode: 'mode_212',
          baseStakeCents: 2000, // 20 per team => 10 per member
        },
      },
      persistentHooks: hooks,
    };
    const settingsHtml = renderToStaticMarkup(
      <RoomSettingsTab
        room={demo212}
        rooms={[demo212]}
        displayMode="numeric"
        onRenameRoom={() => {}}
        onDeleteRoom={() => {}}
        onLoadDemoRoom={() => {}}
        onUpdateUnitPreset={() => {}}
        onUpsertPlayer={() => {}}
        onRemovePlayer={() => {}}
        onAddHook={() => {}}
        onAddHooks={() => {}}
        onUpdateHook={() => {}}
        onDeleteHook={() => {}}
      />
    );
    expect(settingsHtml).toContain('该组玩家已有生效中的把挂，请先暂停或删除另一条');
    expect(settingsHtml).toContain('value="10"');

    // RecordRoundTab labels custom_10p dual_212 stake as "每队" (matching mode_212 team-stake unit)
    const demoDual212: Room = {
      ...createDemoRoom(),
      defaultRules: {
        ...createDemoRoom().defaultRules,
        main: {
          ...createDemoRoom().defaultRules.main,
          mode: 'custom_10p',
          custom10pVariant: 'dual_212',
          baseStakeCents: 2000,
        },
      },
    };
    const recordHtml = renderToStaticMarkup(
      <RecordRoundTab
        room={demoDual212}
        displayMode="numeric"
        editingRound={null}
        onCancelEdit={() => {}}
        onSaveRound={() => {}}
      />
    );
    expect(recordHtml).toContain('每队 ');
  });
});
