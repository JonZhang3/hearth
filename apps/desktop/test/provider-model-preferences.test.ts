import { describe, expect, test } from 'bun:test';

import {
  orderProviderModels,
  rankProviderModelMatches,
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
    expect(restoreProviderModelOrder(['a', 'c'], [], 'b')).toEqual([]);
  });

  test('places new models by Provider order around known saved models', () => {
    const models = [
      { id: 'gpt-6-astra' },
      { id: 'gpt-6-sol' },
      { id: 'gpt-6-luna' },
      { id: 'gpt-5.6-sol' },
      { id: 'gpt-5.6-terra' },
      { id: 'gpt-5.6-luna' },
      { id: 'gpt-5.5' },
    ];
    expect(
      orderProviderModels(models, {
        favoriteIds: [],
        orderedIds: [
          'gpt-6-astra',
          'gpt-5.6-sol',
          'gpt-5.6-terra',
          'gpt-5.6-luna',
          'gpt-5.5',
          'gpt-5.4-mini',
          'gpt-5.3-codex-spark',
          'gpt-5.4',
        ],
        hiddenIds: [],
      }).map(({ id }) => id),
    ).toEqual(models.map(({ id }) => id));
  });

  test('ignores stale persisted ids while inserting new models in Provider order', () => {
    const models = [{ id: 'a' }, { id: 'b' }];
    expect(
      orderProviderModels(models, {
        favoriteIds: ['missing'],
        orderedIds: ['missing', 'b'],
        hiddenIds: ['missing'],
      }).map(({ id }) => id),
    ).toEqual(['a', 'b']);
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

  test('ranks every Provider by the same search fields while preserving manual order on ties', () => {
    const rows = [
      { id: 'first', name: 'Alpha Code', provider: 'Codex' },
      { id: 'second', name: 'Alpha Chat', provider: 'Claude' },
      { id: 'alpha', name: 'Other', provider: 'Pi' },
    ];
    expect(
      rankProviderModelMatches(rows, 'alpha', (row) => [row.name, row.id, row.provider]).map(
        ({ id }) => id,
      ),
    ).toEqual(['alpha', 'first', 'second']);
    expect(rankProviderModelMatches(rows, '', (row) => [row.name])).toEqual(rows);
  });
});

import {
  ProviderModelSchema,
  type ProviderSettingsEntry,
  type ProviderInstanceId,
} from '@hearth/contracts';
import {
  beginChatSelection,
  rememberChatSelection,
  newChatSelection,
  restoreChatSelection,
} from '../src/renderer/features/chat/chat-selection-preferences';

/** Uses real model schemas while keeping unrelated Provider maintenance fields out of the fixture. */
function selectionEntry(id: string): ProviderSettingsEntry {
  return {
    config: { instanceId: id, enabled: true },
    snapshot: {
      status: 'ready',
      models: [
        ProviderModelSchema.parse({
          id: 'one',
          name: 'One',
          reasoningEfforts: ['low', 'high'],
          isDefault: true,
        }),
        ProviderModelSchema.parse({ id: 'two', name: 'Two' }),
      ],
      runtimeModes: ['codex-default', 'codex-full-access'],
      defaultRuntimeMode: 'codex-default',
      supportsAutoAcceptPermissions: true,
    },
  } as ProviderSettingsEntry;
}

function withSelectionStorage(run: (values: Map<string, string>) => void) {
  const previous = globalThis.window;
  const values = new Map<string, string>();
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      localStorage: {
        getItem: (key: string) => values.get(key) ?? null,
        setItem: (key: string, value: string) => values.set(key, value),
      },
    },
  });
  try {
    run(values);
  } finally {
    if (previous === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
  }
}

const remembered = (id: string) => ({
  providerInstanceId: id as ProviderInstanceId,
  modelId: 'one',
  modelOptions: { reasoningEffort: 'high' },
  runtimeMode: 'codex-full-access' as const,
  autoAcceptPermissions: true,
});

describe('Chat selection preferences', () => {
  test('persists validated preferences and keeps explicit model selection independent of permissions', () =>
    withSelectionStorage((values) => {
      const entry = selectionEntry('saved');
      rememberChatSelection(remembered('saved'), beginChatSelection());
      const stored = [...values.entries()];
      values.clear();
      for (const [key, value] of stored) values.set(key, value);
      expect(newChatSelection([entry])).toMatchObject({
        providerInstanceId: 'saved',
        modelId: 'one',
        modelOptions: { reasoningEffort: 'high' },
        runtimeMode: 'codex-full-access',
        autoAcceptPermissions: true,
        interactionMode: 'default',
      });
      expect(
        restoreChatSelection({ instanceId: entry.config.instanceId, model: 'two' }, entry),
      ).toEqual({
        selection: { instanceId: 'saved', model: 'two' },
        runtimeMode: 'codex-full-access',
        autoAcceptPermissions: true,
      });
      expect(
        restoreChatSelection(
          { instanceId: 'fresh' as ProviderInstanceId, model: 'one' },
          selectionEntry('fresh'),
        ),
      ).toMatchObject({
        runtimeMode: 'codex-default',
        autoAcceptPermissions: false,
      });
    }));

  test('keeps per-Provider choices and ignores out-of-order successful responses', () =>
    withSelectionStorage(() => {
      const older = beginChatSelection();
      const newer = beginChatSelection();
      rememberChatSelection(remembered('second'), newer);
      rememberChatSelection(remembered('first'), older);
      const entries = [selectionEntry('first'), selectionEntry('second')];
      expect(newChatSelection(entries)).toMatchObject({ providerInstanceId: 'second' });
      expect(
        restoreChatSelection(
          { instanceId: entries[0]!.config.instanceId, model: 'one' },
          entries[0]!,
        ),
      ).toMatchObject({ runtimeMode: 'codex-full-access' });
      const stale = beginChatSelection();
      rememberChatSelection(
        { ...remembered('second'), runtimeMode: 'codex-default' },
        beginChatSelection(),
      );
      rememberChatSelection(remembered('second'), stale);
      expect(newChatSelection(entries)).toMatchObject({ runtimeMode: 'codex-default' });
    }));

  test('normalizes capabilities and falls back without overwriting remembered selections', () =>
    withSelectionStorage(() => {
      rememberChatSelection(remembered('saved'), beginChatSelection());
      const entry = selectionEntry('saved');
      entry.snapshot!.models = [
        ProviderModelSchema.parse({ id: 'replacement', name: 'Replacement', isDefault: true }),
      ];
      entry.snapshot!.runtimeModes = ['codex-default'];
      entry.snapshot!.supportsAutoAcceptPermissions = false;
      expect(newChatSelection([entry])).toMatchObject({
        modelId: 'replacement',
        modelOptions: {},
        runtimeMode: 'codex-default',
        autoAcceptPermissions: false,
      });
      entry.config.enabled = false;
      expect(newChatSelection([entry])).toEqual({
        runtimeMode: 'provider-default',
        interactionMode: 'default',
      });
      expect(newChatSelection([selectionEntry('saved')])).toMatchObject({
        modelId: 'one',
        runtimeMode: 'codex-full-access',
      });
    }));

  test('tolerates corrupt and unavailable storage', () =>
    withSelectionStorage((values) => {
      rememberChatSelection(remembered('saved'), beginChatSelection());
      for (const key of values.keys()) values.set(key, '{broken');
      expect(newChatSelection([selectionEntry('saved')])).toEqual({
        runtimeMode: 'provider-default',
        interactionMode: 'default',
      });
      Object.defineProperty(window, 'localStorage', {
        get() {
          throw new Error('blocked');
        },
      });
      expect(() => rememberChatSelection(remembered('saved'), beginChatSelection())).not.toThrow();
      expect(newChatSelection([])).toEqual({
        runtimeMode: 'provider-default',
        interactionMode: 'default',
      });
    }));
});
