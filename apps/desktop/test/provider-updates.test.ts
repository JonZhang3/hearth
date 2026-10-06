import { describe, expect, test } from 'bun:test';
import type { ProviderInstanceId, ProviderSettingsEntry } from '@hearth/contracts';
import {
  availableProviderUpdates,
  providerUpdateMethod,
} from '../src/renderer/features/providers/provider-updates';
import { useAppStore } from '../src/renderer/store/app-store';

function entry(id: string, direct = true): ProviderSettingsEntry {
  return {
    config: { instanceId: id, kind: 'codex', displayName: id, enabled: true },
    snapshot: { installed: true, version: '1.0.0' },
    maintenance: {
      updateAvailable: true,
      latestVersion: '2.0.0',
      checking: false,
      methods: [{ id: 'npm', actions: ['update'], direct }],
    },
  } as ProviderSettingsEntry;
}

describe('Provider update notice', () => {
  test('omits disabled and missing installations but keeps an in-flight refreshed update visible', () => {
    const active = entry('active');
    const disabled = entry('disabled');
    disabled.config.enabled = false;
    const missing = entry('missing');
    missing.snapshot!.installed = false;
    const finished = entry('finished');
    finished.maintenance.updateAvailable = false;
    expect(availableProviderUpdates([active, disabled, missing, finished])).toEqual([active]);
    expect(availableProviderUpdates([finished], [finished.config.instanceId])).toEqual([finished]);
  });

  test('prefers a direct update method over manual installation-channel guidance', () => {
    const provider = entry('provider', false);
    provider.maintenance.methods.push({
      id: 'native',
      packageManager: 'native',
      actions: ['update'],
      direct: true,
    });
    expect(providerUpdateMethod(provider)?.id).toBe('native');
    provider.maintenance.methods.pop();
    expect(providerUpdateMethod(provider)?.direct).toBeFalse();
  });

  test('updates all serially, shares global busy state and continues after an individual failure', async () => {
    const previous = useAppStore.getState();
    let finishFirst!: () => void;
    const first = new Promise<void>((resolve) => {
      finishFirst = resolve;
    });
    const calls: string[] = [];
    const providers = [entry('first'), entry('second'), entry('manual', false), entry('disabled')];
    providers[3]!.config.enabled = false;
    useAppStore.setState({
      providerEntries: providers,
      providersUpdatingAll: false,
      providerMaintainingIds: [],
      maintainProvider: async (input) => {
        calls.push(input.instanceId);
        if (input.instanceId === 'first') {
          await first;
          throw new Error('Injected failure');
        }
      },
    });
    try {
      const updating = useAppStore.getState().updateAllProviders();
      expect(useAppStore.getState().providersUpdatingAll).toBeTrue();
      expect(calls).toEqual(['first']);
      await useAppStore.getState().updateAllProviders();
      expect(calls).toEqual(['first']);
      finishFirst();
      await updating;
      expect(calls).toEqual(['first', 'second']);
      expect(useAppStore.getState().providersUpdatingAll).toBeFalse();
    } finally {
      finishFirst();
      useAppStore.setState(previous);
    }
  });

  test('rechecks a Provider that was removed or no longer needs updating during the batch', async () => {
    const previous = useAppStore.getState();
    const first = entry('first');
    const second = entry('second');
    const removed = entry('removed');
    const calls: ProviderInstanceId[] = [];
    useAppStore.setState({
      providerEntries: [first, second, removed],
      providersUpdatingAll: false,
      providerMaintainingIds: [],
      maintainProvider: async (input) => {
        calls.push(input.instanceId);
        useAppStore.setState({
          providerEntries: [
            first,
            { ...second, maintenance: { ...second.maintenance, updateAvailable: false } },
          ],
        });
      },
    });
    try {
      await useAppStore.getState().updateAllProviders();
      expect(calls).toEqual(['first' as ProviderInstanceId]);
    } finally {
      useAppStore.setState(previous);
    }
  });

  test('does not start a batch while a shared single-Provider operation is active', async () => {
    const previous = useAppStore.getState();
    let called = false;
    useAppStore.setState({
      providerEntries: [entry('first')],
      providerMaintainingIds: ['first' as ProviderInstanceId],
      providersUpdatingAll: false,
      maintainProvider: async () => {
        called = true;
      },
    });
    try {
      await useAppStore.getState().updateAllProviders();
      expect(called).toBeFalse();
      expect(useAppStore.getState().providersUpdatingAll).toBeFalse();
    } finally {
      useAppStore.setState(previous);
    }
  });
});
