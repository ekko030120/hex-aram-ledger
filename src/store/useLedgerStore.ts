import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createDemoRoom, createFreshRoom } from '../engine/demoData';
import { parseAndValidateImportJson } from '../engine/export';
import {
  applyHouseRuleProfileToRoom,
  buildHouseRuleProfileFromRoom,
  createDefaultHouseRuleProfiles,
  createRoomFromHouseRuleProfile,
} from '../engine/houseRules';
import { calculateRoundSettlement } from '../engine/roundEngine';
import {
  AppStateV1,
  DisplayCurrencyMode,
  HouseRuleProfile,
  PersistentHook,
  Player,
  Room,
  RoundInput,
  RoundRecord,
  SettlementPayment,
  SpecialPenaltyPreset,
  UnitPreset,
} from '../engine/types';
import {
  STORAGE_KEY,
  appendPersistentHooksDeduplicated,
  applyCheckoutPaymentsToRoom,
  applyPersistentHookPatch,
  loadInitialAppStateFromStorage,
  mergeCrossTabStatePreservingCloudRoom,
  subscribeToCrossTabSync,
  upsertRoomInAppState,
} from './ledgerHelpers';

export function useLedgerStore(options?: {
  cloudSyncedRoomIdRef?: { current: string | null };
}) {
  const cloudSyncedRoomIdRef = options?.cloudSyncedRoomIdRef;
  const [initialLoad] = useState(() =>
    loadInitialAppStateFromStorage(
      typeof window !== 'undefined' ? window.localStorage : null
    )
  );
  const [state, setState] = useState<AppStateV1>(initialLoad.state);
  const lastPersistedStateRef = useRef<AppStateV1 | null>(
    initialLoad.loadedFromStorage ? initialLoad.state : null
  );

  useEffect(() => {
    if (lastPersistedStateRef.current === state) {
      return;
    }
    try {
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify(state));
      lastPersistedStateRef.current = state;
    } catch {
      // Ignore storage quota errors cleanly
    }
  }, [state]);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    return subscribeToCrossTabSync(window, (syncedState) => {
      setState((prev) => {
        const merged = mergeCrossTabStatePreservingCloudRoom(
          prev,
          syncedState,
          cloudSyncedRoomIdRef?.current ?? null
        );
        lastPersistedStateRef.current = merged;
        return merged;
      });
    });
  }, [cloudSyncedRoomIdRef]);

  const activeRoom: Room =
    state.rooms.find((r) => r.id === state.activeRoomId) ?? state.rooms[0];

  const houseRuleProfiles: HouseRuleProfile[] = useMemo(
    () =>
      state.houseRuleProfiles && state.houseRuleProfiles.length > 0
        ? state.houseRuleProfiles
        : createDefaultHouseRuleProfiles(),
    [state.houseRuleProfiles]
  );

  const defaultHouseRuleProfileId: string =
    state.defaultHouseRuleProfileId &&
    houseRuleProfiles.some((p) => p.id === state.defaultHouseRuleProfileId)
      ? state.defaultHouseRuleProfileId
      : houseRuleProfiles[0]?.id ?? '';

  const updateActiveRoom = useCallback((updater: (room: Room) => Room) => {
    setState((prev) => {
      let changed = false;
      const nextRooms = prev.rooms.map((r) => {
        if (r.id !== prev.activeRoomId) return r;
        const updated = updater(r);
        if (updated === r) return r;
        changed = true;
        return { ...updated, updatedAt: new Date().toISOString() };
      });
      return changed ? { ...prev, rooms: nextRooms } : prev;
    });
  }, []);

  const setDisplayMode = useCallback((mode: DisplayCurrencyMode) => {
    setState((prev) =>
      prev.displayMode === mode ? prev : { ...prev, displayMode: mode }
    );
  }, []);

  const selectRoom = useCallback((roomId: string) => {
    setState((prev) =>
      prev.activeRoomId === roomId || !prev.rooms.some((r) => r.id === roomId)
        ? prev
        : { ...prev, activeRoomId: roomId }
    );
  }, []);

  const addFreshRoom = useCallback((name: string, presetId: string = 'friends_dec') => {
    const newRoom = createFreshRoom(name.trim() || '新建海斗桌', presetId);
    setState((prev) => ({
      ...prev,
      activeRoomId: newRoom.id,
      rooms: [...prev.rooms, newRoom],
    }));
    return newRoom;
  }, []);

  const addRoomFromHouseRuleProfile = useCallback(
    (name: string, profileId: string) => {
      const profile =
        houseRuleProfiles.find((p) => p.id === profileId) ??
        houseRuleProfiles[0];
      const newRoom = profile
        ? createRoomFromHouseRuleProfile(name.trim() || `${profile.name}桌`, profile)
        : createFreshRoom(name.trim() || '新建海斗桌', 'friends_dec');
      setState((prev) => ({
        ...prev,
        activeRoomId: newRoom.id,
        rooms: [...prev.rooms, newRoom],
      }));
      return newRoom;
    },
    [houseRuleProfiles]
  );

  const upsertHouseRuleProfile = useCallback((profile: HouseRuleProfile) => {
    setState((prev) => {
      const current =
        prev.houseRuleProfiles && prev.houseRuleProfiles.length > 0
          ? prev.houseRuleProfiles
          : createDefaultHouseRuleProfiles();
      const exists = current.some((p) => p.id === profile.id);
      const stamped: HouseRuleProfile = {
        ...JSON.parse(JSON.stringify(profile)),
        updatedAt: new Date().toISOString(),
      };
      const nextProfiles = exists
        ? current.map((p) => (p.id === profile.id ? stamped : p))
        : [...current, stamped];
      return {
        ...prev,
        houseRuleProfiles: nextProfiles,
        defaultHouseRuleProfileId:
          prev.defaultHouseRuleProfileId ?? nextProfiles[0]?.id,
      };
    });
  }, []);

  const deleteHouseRuleProfile = useCallback((profileId: string) => {
    setState((prev) => {
      const current =
        prev.houseRuleProfiles && prev.houseRuleProfiles.length > 0
          ? prev.houseRuleProfiles
          : createDefaultHouseRuleProfiles();
      if (current.length <= 1) return prev;
      const nextProfiles = current.filter((p) => p.id !== profileId);
      const nextDefault =
        prev.defaultHouseRuleProfileId === profileId
          ? nextProfiles[0]?.id
          : prev.defaultHouseRuleProfileId;
      return {
        ...prev,
        houseRuleProfiles: nextProfiles,
        defaultHouseRuleProfileId: nextDefault,
      };
    });
  }, []);

  const setDefaultHouseRuleProfile = useCallback((profileId: string) => {
    setState((prev) => {
      const current =
        prev.houseRuleProfiles && prev.houseRuleProfiles.length > 0
          ? prev.houseRuleProfiles
          : createDefaultHouseRuleProfiles();
      if (!current.some((p) => p.id === profileId)) return prev;
      return {
        ...prev,
        houseRuleProfiles: current,
        defaultHouseRuleProfileId: profileId,
      };
    });
  }, []);

  const applyHouseRuleProfileToActiveRoom = useCallback(
    (profileId: string, options?: { applyRosterIfEmpty?: boolean }) => {
      const profile = houseRuleProfiles.find((p) => p.id === profileId);
      if (!profile) return;
      updateActiveRoom((r) => applyHouseRuleProfileToRoom(r, profile, options));
    },
    [houseRuleProfiles, updateActiveRoom]
  );

  const saveCurrentRoomAsHouseRuleProfile = useCallback(
    (meta: { name: string; description?: string; includeRoster?: boolean }) => {
      const profile = buildHouseRuleProfileFromRoom(activeRoom, meta);
      upsertHouseRuleProfile(profile);
      return profile;
    },
    [activeRoom, upsertHouseRuleProfile]
  );

  const updateActiveRoomCustomPenalties = useCallback(
    (presets: SpecialPenaltyPreset[]) => {
      updateActiveRoom((r) => ({
        ...r,
        customPenaltyPresets: JSON.parse(JSON.stringify(presets)),
      }));
    },
    [updateActiveRoom]
  );

  const updateActiveRoomDefaultVariantTags = useCallback(
    (tags: string[]) => {
      updateActiveRoom((r) => ({
        ...r,
        defaultVariantTags: [...tags],
      }));
    },
    [updateActiveRoom]
  );

  const upsertSyncedRoom = useCallback(
    (incomingRoom: Room, options?: { select?: boolean }) => {
      setState((prev) => upsertRoomInAppState(prev, incomingRoom, options));
    },
    []
  );

  const loadDemoRoom = useCallback(() => {
    const demo = createDemoRoom();
    demo.id = `demo_${Date.now()}`;
    setState((prev) => ({
      ...prev,
      activeRoomId: demo.id,
      rooms: [...prev.rooms, demo],
    }));
  }, []);

  const deleteRoom = useCallback((roomId: string) => {
    setState((prev) => {
      if (prev.rooms.length <= 1) return prev;
      const remaining = prev.rooms.filter((r) => r.id !== roomId);
      const nextActive =
        prev.activeRoomId === roomId ? remaining[0].id : prev.activeRoomId;
      return {
        ...prev,
        activeRoomId: nextActive,
        rooms: remaining,
      };
    });
  }, []);

  const renameActiveRoom = useCallback(
    (name: string) => {
      const trimmed = name.trim();
      if (!trimmed) return;
      updateActiveRoom((r) => ({ ...r, name: trimmed }));
    },
    [updateActiveRoom]
  );

  const setActiveRoomScoreSource = useCallback(
    (source: 'desktop' | 'web') => {
      updateActiveRoom((r) => ({ ...r, scoreSource: source }));
    },
    [updateActiveRoom]
  );

  const updateUnitPreset = useCallback(
    (preset: UnitPreset) => {
      updateActiveRoom((r) => ({
        ...r,
        unitPreset: JSON.parse(JSON.stringify(preset)),
      }));
    },
    [updateActiveRoom]
  );

  const updateDefaultRules = useCallback(
    (updater: (rules: Room['defaultRules']) => Room['defaultRules']) => {
      updateActiveRoom((r) => ({
        ...r,
        defaultRules: updater(r.defaultRules),
      }));
    },
    [updateActiveRoom]
  );

  const upsertPlayer = useCallback(
    (player: Player) => {
      updateActiveRoom((r) => {
        const exists = r.players.some((p) => p.id === player.id);
        return {
          ...r,
          players: exists
            ? r.players.map((p) => (p.id === player.id ? player : p))
            : [...r.players, player],
        };
      });
    },
    [updateActiveRoom]
  );

  const removePlayer = useCallback(
    (playerId: string) => {
      updateActiveRoom((r) => ({
        ...r,
        players: r.players.filter((p) => p.id !== playerId),
        persistentHooks: r.persistentHooks.filter(
          (h) => h.playerAId !== playerId && h.playerBId !== playerId
        ),
      }));
    },
    [updateActiveRoom]
  );

  const addPersistentHook = useCallback(
    (hook: PersistentHook) => {
      updateActiveRoom((r) => {
        const nextHooks = appendPersistentHooksDeduplicated(r.persistentHooks, [
          hook,
        ]);
        if (nextHooks === r.persistentHooks) return r;
        return {
          ...r,
          persistentHooks: nextHooks,
        };
      });
    },
    [updateActiveRoom]
  );

  const addPersistentHooks = useCallback(
    (hooks: PersistentHook[]) => {
      if (hooks.length === 0) return;
      updateActiveRoom((r) => {
        const nextHooks = appendPersistentHooksDeduplicated(
          r.persistentHooks,
          hooks
        );
        if (nextHooks === r.persistentHooks) return r;
        return {
          ...r,
          persistentHooks: nextHooks,
        };
      });
    },
    [updateActiveRoom]
  );

  const updatePersistentHook = useCallback(
    (hookId: string, patch: Partial<PersistentHook>) => {
      updateActiveRoom((r) => {
        const nextHooks = applyPersistentHookPatch(
          r.persistentHooks,
          hookId,
          patch
        );
        if (nextHooks === r.persistentHooks) return r;
        return {
          ...r,
          persistentHooks: nextHooks,
        };
      });
    },
    [updateActiveRoom]
  );

  const deletePersistentHook = useCallback(
    (hookId: string) => {
      updateActiveRoom((r) => ({
        ...r,
        persistentHooks: r.persistentHooks.filter((h) => h.id !== hookId),
      }));
    },
    [updateActiveRoom]
  );

  const saveRound = useCallback(
    (input: RoundInput) => {
      updateActiveRoom((r) => {
        const playersById = new Map(r.players.map((p) => [p.id, p]));
        const exists = r.rounds.some((rd) => rd.id === input.id);
        const existingRound = exists
          ? r.rounds.find((rd) => rd.id === input.id)
          : undefined;

        // Freeze persistent hooks & per-player handicaps into the round snapshot for full immutability
        const frozenHooks = Array.isArray(input.ruleSnapshot.persistentHooksSnapshot)
          ? input.ruleSnapshot.persistentHooksSnapshot
          : Array.isArray(existingRound?.ruleSnapshot.persistentHooksSnapshot)
          ? existingRound!.ruleSnapshot.persistentHooksSnapshot
          : JSON.parse(JSON.stringify(r.persistentHooks));

        const frozenInput: RoundInput = {
          ...input,
          ruleSnapshot: {
            ...input.ruleSnapshot,
            persistentHooksSnapshot: frozenHooks,
          },
          playerStats: input.playerStats.map((s) => {
            const pl = playersById.get(s.playerId);
            return {
              ...s,
              handicapMultiplier:
                s.handicapMultiplier !== undefined
                  ? s.handicapMultiplier
                  : pl?.handicapMultiplier ?? 1,
              handicapBonus:
                s.handicapBonus !== undefined
                  ? s.handicapBonus
                  : pl?.handicapBonus ?? 0,
            };
          }),
        };

        const result = calculateRoundSettlement(
          frozenInput,
          r.players,
          frozenHooks
        );
        const record: RoundRecord = { ...frozenInput, result };
        return {
          ...r,
          rounds: exists
            ? r.rounds.map((rd) => (rd.id === input.id ? record : rd))
            : [...r.rounds, record],
        };
      });
    },
    [updateActiveRoom]
  );

  const setRoundVoidScope = useCallback(
    (roundId: string, voidScope: RoundInput['voidScope'], voidReason?: string) => {
      updateActiveRoom((r) => ({
        ...r,
        rounds: r.rounds.map((rd) => {
          if (rd.id !== roundId) return rd;
          const updatedInput: RoundInput = {
            ...rd,
            voidScope,
            voidReason: voidReason ?? rd.voidReason,
          };
          const hooksForRound = Array.isArray(
            updatedInput.ruleSnapshot.persistentHooksSnapshot
          )
            ? updatedInput.ruleSnapshot.persistentHooksSnapshot
            : r.persistentHooks;
          return {
            ...updatedInput,
            result: calculateRoundSettlement(
              updatedInput,
              r.players,
              hooksForRound
            ),
          };
        }),
      }));
    },
    [updateActiveRoom]
  );

  const deleteRound = useCallback(
    (roundId: string) => {
      updateActiveRoom((r) => ({
        ...r,
        rounds: r.rounds.filter((rd) => rd.id !== roundId),
      }));
    },
    [updateActiveRoom]
  );

  const recordCheckoutPayments = useCallback(
    (payments: SettlementPayment[], deactivatePlayerId?: string) => {
      updateActiveRoom((r) =>
        applyCheckoutPaymentsToRoom(r, payments, deactivatePlayerId)
      );
    },
    [updateActiveRoom]
  );

  const deleteSettlementPayment = useCallback(
    (paymentId: string) => {
      updateActiveRoom((r) => ({
        ...r,
        settlementPayments: r.settlementPayments.filter(
          (p) => p.id !== paymentId
        ),
      }));
    },
    [updateActiveRoom]
  );

  const importFullState = useCallback(
    (rawJson: string): { ok: boolean; error?: string } => {
      const parsed = parseAndValidateImportJson(rawJson);
      if (!parsed.ok) return { ok: false, error: parsed.error };
      setState(parsed.state);
      return { ok: true };
    },
    []
  );

  return {
    state,
    activeRoom,
    houseRuleProfiles,
    defaultHouseRuleProfileId,
    setDisplayMode,
    selectRoom,
    addFreshRoom,
    addRoomFromHouseRuleProfile,
    loadDemoRoom,
    deleteRoom,
    renameActiveRoom,
    setActiveRoomScoreSource,
    updateUnitPreset,
    updateDefaultRules,
    upsertHouseRuleProfile,
    deleteHouseRuleProfile,
    setDefaultHouseRuleProfile,
    applyHouseRuleProfileToActiveRoom,
    saveCurrentRoomAsHouseRuleProfile,
    updateActiveRoomCustomPenalties,
    updateActiveRoomDefaultVariantTags,
    upsertSyncedRoom,
    upsertPlayer,
    removePlayer,
    addPersistentHook,
    addPersistentHooks,
    updatePersistentHook,
    deletePersistentHook,
    saveRound,
    setRoundVoidScope,
    deleteRound,
    recordCheckoutPayments,
    deleteSettlementPayment,
    importFullState,
  };
}
