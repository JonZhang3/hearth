import type { ProviderInstanceId } from '@hearth/contracts';

/** Storage key shared by every Provider model presentation surface. */
const STORAGE_KEY = 'hearth-provider-model-preferences';
export const PROVIDER_MODEL_PREFERENCES_CHANGED = 'hearth-provider-model-preferences-changed';

export interface ProviderModelPreferences {
  favoriteIds: string[];
  orderedIds: string[];
  hiddenIds: string[];
}

type StoredPreferences = Record<string, ProviderModelPreferences>;

const EMPTY_PREFERENCES: ProviderModelPreferences = {
  favoriteIds: [],
  orderedIds: [],
  hiddenIds: [],
};

let preferencesCache: StoredPreferences | undefined;

/** Loads Renderer-owned model presentation preferences and migrates earlier favorite-only values. */
function storedPreferences(): StoredPreferences {
  if (preferencesCache) return preferencesCache;
  try {
    const parsed = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') as Record<
      string,
      Partial<Record<keyof ProviderModelPreferences, unknown>>
    >;
    preferencesCache = Object.fromEntries(
      Object.entries(parsed).map(([instanceId, value]) => [
        instanceId,
        {
          favoriteIds: stringArray(value.favoriteIds),
          orderedIds: stringArray(value.orderedIds),
          hiddenIds: stringArray(value.hiddenIds),
        },
      ]),
    );
  } catch {
    preferencesCache = {};
  }
  return preferencesCache;
}

/** Reads one Provider instance's model presentation preferences defensively. */
export function readProviderModelPreferences(
  instanceId: ProviderInstanceId,
): ProviderModelPreferences {
  const value = storedPreferences()[instanceId];
  return value
    ? {
        favoriteIds: [...value.favoriteIds],
        orderedIds: [...value.orderedIds],
        hiddenIds: [...value.hiddenIds],
      }
    : { ...EMPTY_PREFERENCES };
}

/** Merges and persists one preference patch without erasing unrelated presentation choices. */
export function writeProviderModelPreferences(
  instanceId: ProviderInstanceId,
  patch: Partial<ProviderModelPreferences>,
): void {
  const stored = storedPreferences();
  const current = stored[instanceId] ?? EMPTY_PREFERENCES;
  stored[instanceId] = {
    favoriteIds: uniqueStrings(patch.favoriteIds ?? current.favoriteIds),
    orderedIds: uniqueStrings(patch.orderedIds ?? current.orderedIds),
    hiddenIds: uniqueStrings(patch.hiddenIds ?? current.hiddenIds),
  };
  localStorage.setItem(STORAGE_KEY, JSON.stringify(stored));
  window.dispatchEvent(
    new CustomEvent(PROVIDER_MODEL_PREFERENCES_CHANGED, { detail: { instanceId } }),
  );
}

/** Applies the persisted presentation order without giving favorites sorting priority. */
export function orderProviderModels<T extends { id: string }>(
  models: readonly T[],
  preferences: ProviderModelPreferences,
): T[] {
  const ranks = new Map(preferences.orderedIds.map((id, index) => [id, index]));
  return models
    .map((model, discoveryIndex) => ({ model, discoveryIndex }))
    .sort((left, right) => {
      const leftRank = ranks.get(left.model.id);
      const rightRank = ranks.get(right.model.id);
      if (leftRank !== undefined || rightRank !== undefined) {
        if (leftRank === undefined) return 1;
        if (rightRank === undefined) return -1;
        if (leftRank !== rightRank) return leftRank - rightRank;
      }
      return left.discoveryIndex - right.discoveryIndex;
    })
    .map(({ model }) => model);
}

/** Returns available models in the shared presentation order. */
export function availableProviderModels<T extends { id: string; availability?: string }>(
  models: readonly T[],
  preferences: ProviderModelPreferences,
): T[] {
  return orderProviderModels(
    models.filter(({ availability }) => availability !== 'unavailable'),
    preferences,
  );
}

/** Returns the ordered models that presentation surfaces may offer for selection. */
export function selectableProviderModels<T extends { id: string; availability?: string }>(
  models: readonly T[],
  preferences: ProviderModelPreferences,
): T[] {
  const hidden = new Set(preferences.hiddenIds);
  return availableProviderModels(models, preferences).filter(({ id }) => !hidden.has(id));
}

/** Reorders one visible model onto another visible model without mutating the catalog. */
export function reorderProviderModels<T extends { id: string }>(
  models: readonly T[],
  preferences: ProviderModelPreferences,
  activeId: string,
  overId: string,
): string[] {
  const ordered = orderProviderModels(models, preferences);
  const ids = ordered.map(({ id }) => id);
  const activeIndex = ids.indexOf(activeId);
  const overIndex = ids.indexOf(overId);
  if (activeIndex < 0 || overIndex < 0 || activeIndex === overIndex) return ids;
  const [active] = ids.splice(activeIndex, 1);
  ids.splice(overIndex, 0, active!);
  return ids;
}

/** Restores a hidden model after all currently visible models while preserving stale preference IDs. */
export function restoreProviderModelOrder(
  visibleIds: readonly string[],
  orderedIds: readonly string[],
  restoredId: string,
): string[] {
  const restoredOrder = [...visibleIds.filter((id) => id !== restoredId), restoredId];
  const restoredIds = new Set(restoredOrder);
  return [...restoredOrder, ...orderedIds.filter((id) => !restoredIds.has(id))];
}

function uniqueStrings(values: readonly string[]): string[] {
  return [...new Set(values.filter((value) => value.length > 0))];
}

function stringArray(value: unknown): string[] {
  return Array.isArray(value)
    ? uniqueStrings(value.filter((entry): entry is string => typeof entry === 'string'))
    : [];
}
