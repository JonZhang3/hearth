import { describe, expect, test } from 'bun:test';

import {
  orderProviderModels,
  reorderProviderModels,
  restoreProviderModelOrder,
  selectableProviderModels,
} from '../src/renderer/features/providers/provider-model-preferences';

describe('Provider model preferences', () => {
  test('keeps discovery order regardless of favorites', () => {
    const models = [{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }];
    expect(
      orderProviderModels(models, {
        favoriteIds: ['c'],
        orderedIds: [],
        hiddenIds: [],
      }).map(({ id }) => id),
    ).toEqual(['a', 'b', 'c', 'd']);
  });

  test('applies one explicit order across favorite and ordinary models', () => {
    const models = [{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }];
    expect(
      orderProviderModels(models, {
        favoriteIds: ['b', 'd'],
        orderedIds: ['d', 'c', 'b', 'a'],
        hiddenIds: [],
      }).map(({ id }) => id),
    ).toEqual(['d', 'c', 'b', 'a']);
  });

  test('reorders any visible model onto another visible model', () => {
    const models = [{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }];
    const preferences = { favoriteIds: ['b', 'd'], orderedIds: [], hiddenIds: [] };
    expect(reorderProviderModels(models, preferences, 'd', 'a')).toEqual(['d', 'a', 'b', 'c']);
    expect(reorderProviderModels(models, preferences, 'a', 'd')).toEqual(['b', 'c', 'd', 'a']);
  });

  test('keeps order unchanged for identical or unknown drag targets', () => {
    const models = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];
    const preferences = { favoriteIds: [], orderedIds: [], hiddenIds: [] };
    expect(reorderProviderModels(models, preferences, 'b', 'b')).toEqual(['a', 'b', 'c']);
    expect(reorderProviderModels(models, preferences, 'missing', 'c')).toEqual(['a', 'b', 'c']);
    expect(reorderProviderModels(models, preferences, 'b', 'missing')).toEqual(['a', 'b', 'c']);
  });

  test('restores a hidden model after visible models and retains stale preference ids', () => {
    expect(restoreProviderModelOrder(['a', 'c'], ['a', 'b', 'c', 'stale'], 'b')).toEqual([
      'a',
      'c',
      'b',
      'stale',
    ]);
  });

  test('ignores unknown persisted model ids when ordering the current catalog', () => {
    const models = [{ id: 'a' }, { id: 'b' }];
    expect(
      orderProviderModels(models, {
        favoriteIds: ['missing'],
        orderedIds: ['missing', 'b'],
        hiddenIds: ['missing'],
      }).map(({ id }) => id),
    ).toEqual(['b', 'a']);
  });

  test('omits hidden and unavailable models from selectable presentation surfaces', () => {
    const models = [
      { id: 'a', availability: 'available' },
      { id: 'b', availability: 'unavailable' },
      { id: 'c', availability: 'unknown' },
    ];
    expect(
      selectableProviderModels(models, {
        favoriteIds: [],
        orderedIds: [],
        hiddenIds: ['c'],
      }).map(({ id }) => id),
    ).toEqual(['a']);
  });
});
