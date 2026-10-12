import { describe, expect, test } from 'bun:test';
import type { BrowserTab, WorkspaceId } from '@hearth/contracts';

import {
  browserLocalServersEqual,
  browserPartition,
  readBrowserAnnotationTheme,
  readBrowserGuestId,
  resolveBrowserAddress,
  selectBrowserFaviconUrl,
} from '../src/renderer/features/browser/browser-tab-view';

const tab = {
  id: 'browser-tab',
  kind: 'browser',
  title: 'Browser',
  status: 'ready',
  workspaceId: 'workspace-browser' as WorkspaceId,
  url: 'about:blank',
  profileId: 'default',
  viewport: { mode: 'fill' },
  zoom: 1,
  colorScheme: 'system',
  createdAt: new Date(0).toISOString(),
} as BrowserTab;

describe('Browser tab state', () => {
  test('normalizes hosts and search queries without accepting arbitrary schemes', () => {
    expect(resolveBrowserAddress('example.com/docs')).toBe('https://example.com/docs');
    expect(resolveBrowserAddress('https://example.com')).toBe('https://example.com');
    expect(resolveBrowserAddress('localhost:5173')).toBe('http://localhost:5173');
    expect(resolveBrowserAddress('browser integration')).toBe(
      'https://www.google.com/search?q=browser%20integration',
    );
    expect(resolveBrowserAddress('javascript:alert(1)')).toBe(
      'https://www.google.com/search?q=javascript%3Aalert(1)',
    );
  });

  test('separates durable profiles from an ephemeral tab partition', () => {
    expect(browserPartition(tab)).toBe('persist:hearth-browser-default');
    expect(browserPartition({ ...tab, profileId: 'workspace' })).toBe(
      'persist:hearth-browser-workspace-workspace-browser',
    );
    expect(browserPartition({ ...tab, profileId: 'private' })).toBe(
      'hearth-browser-private-browser-tab',
    );
  });

  test('accepts only bounded HTTP favicon metadata', () => {
    expect(selectBrowserFaviconUrl(['/favicon.png'], 'https://example.com/docs')).toBe(
      'https://example.com/favicon.png',
    );
    expect(
      selectBrowserFaviconUrl(
        ['file:///tmp/favicon.png', 'https://cdn.example.com/favicon.svg'],
        'https://example.com',
      ),
    ).toBe('https://cdn.example.com/favicon.svg');
    expect(
      selectBrowserFaviconUrl(['data:image/png;base64,abc'], 'https://example.com'),
    ).toBeUndefined();
  });

  test('keeps equivalent local server snapshots referentially stable', () => {
    const servers = [
      {
        host: 'localhost',
        port: 5173,
        url: 'http://localhost:5173/',
        processName: 'node',
        pid: 42,
      },
    ];
    expect(browserLocalServersEqual(servers, [...servers])).toBeTrue();
    expect(browserLocalServersEqual(servers, [{ ...servers[0]!, pid: 43 }])).toBeFalse();
  });

  test('waits for a live Webview guest before reading its ID', () => {
    expect(readBrowserGuestId(undefined)).toBeUndefined();
    expect(
      readBrowserGuestId({
        getWebContentsId: () => {
          throw new Error('guest is not attached');
        },
      }),
    ).toBeUndefined();
    expect(readBrowserGuestId({ getWebContentsId: () => 0 })).toBeUndefined();
    expect(readBrowserGuestId({ getWebContentsId: () => 42 })).toBe(42);
  });

  test('passes the current semantic theme into the isolated annotation surface', () => {
    const values: Record<string, string> = {
      '--primary': 'oklch(0.553 0.195 38.402)',
      '--primary-foreground': 'oklch(0.98 0.016 73.684)',
      '--primary-hover': '#b83000',
      '--ui-font-size': '16px',
      '--ui-font-family': '"Arial", system-ui, sans-serif',
      '--unrelated': 'ignored',
    };
    expect(readBrowserAnnotationTheme({ getPropertyValue: (name) => values[name] ?? '' })).toEqual({
      '--primary': 'oklch(0.553 0.195 38.402)',
      '--primary-foreground': 'oklch(0.98 0.016 73.684)',
      '--primary-hover': '#b83000',
      '--ui-font-size': '16px',
      '--ui-font-family': '"Arial", system-ui, sans-serif',
    });
  });
});
