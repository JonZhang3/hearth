import { describe, expect, test } from 'bun:test';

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
});
