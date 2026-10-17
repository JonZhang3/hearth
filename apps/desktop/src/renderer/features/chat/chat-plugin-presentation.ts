import { pluginInvocation } from '@hearth/core';
import { useSyncExternalStore } from 'react';
import type { PluginSummary } from '@hearth/contracts';

// Bundled presentation changes with Hearth updates, so PNG data never needs per-message storage.
let catalog: PluginSummary[] | undefined;
let pending: Promise<void> | undefined;
const listeners = new Set<() => void>();
const snapshot = () => catalog;

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  if (!catalog && !pending) {
    pending = window.hearth.plugins
      .list()
      .then((plugins) => {
        catalog = plugins;
        for (const notify of listeners) notify();
      })
      .catch(() => {
        // Keep ordinary Skill presentation when the catalog is temporarily unavailable.
      })
      .finally(() => {
        pending = undefined;
      });
  }
  return () => {
    listeners.delete(listener);
  };
}

/** Bundled artwork is window-local and shared; disabled plugins still label historical messages. */
export function useChatPluginPresentation(invocation: string): PluginSummary | undefined {
  const plugins = useSyncExternalStore(subscribe, snapshot, snapshot);
  return plugins?.find((plugin) =>
    plugin.components.some(
      (component) => pluginInvocation(plugin.name, component.invocation) === invocation,
    ),
  );
}
