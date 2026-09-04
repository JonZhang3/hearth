import { describe, expect, test } from 'bun:test';
import type { BrowserTab, WorkspaceId } from '@hearth/contracts';

import { browserPartition, resolveBrowserAddress } from '../src/renderer/features/browser/browser-tab-view';

const tab = {
  id: 'browser-tab', kind: 'browser', title: 'Browser', status: 'ready',
  workspaceId: 'workspace-browser' as WorkspaceId, url: 'about:blank', profileId: 'default',
  viewport: { mode: 'fill' }, zoom: 1, colorScheme: 'system', createdAt: new Date(0).toISOString(),
} as BrowserTab;

describe('Browser tab state', () => {
  test('normalizes hosts and search queries without accepting arbitrary schemes', () => {
    expect(resolveBrowserAddress('example.com/docs')).toBe('https://example.com/docs');
    expect(resolveBrowserAddress('https://example.com')).toBe('https://example.com');
    expect(resolveBrowserAddress('browser integration')).toBe('https://www.google.com/search?q=browser%20integration');
    expect(resolveBrowserAddress('javascript:alert(1)')).toBe('https://www.google.com/search?q=javascript%3Aalert(1)');
  });

  test('separates durable profiles from an ephemeral tab partition', () => {
    expect(browserPartition(tab)).toBe('persist:hearth-browser-default');
    expect(browserPartition({ ...tab, profileId: 'workspace' })).toBe('persist:hearth-browser-workspace-workspace-browser');
    expect(browserPartition({ ...tab, profileId: 'private' })).toBe('hearth-browser-private-browser-tab');
  });
});
