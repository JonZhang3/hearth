import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema, type BrowserTab } from '@hearth/contracts';
import { createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';

import {
  BROWSER_RETAIN_TTL_MS,
  BROWSER_TAB_RETAIN_LIMIT,
  browserRetentionTabIds,
  browserViewKey,
  projectRetainedBrowserViews,
  selectBrowserEvictions,
  type BrowserRetentionClock,
  type RetainedBrowserView,
} from '../src/renderer/features/browser/retained-browser-layer';

const NOW = 1_000_000;
const workspace = (id: string) => WorkspaceIdSchema.parse(id);
const view = (workspaceId: string, tabId: string): RetainedBrowserView => ({
  key: browserViewKey(workspace(workspaceId), tabId),
  recentEntries: [],
  tab: { id: tabId } as BrowserTab,
  workspaceId: workspace(workspaceId),
});
const clock = (ageMs: number, sequence: number): BrowserRetentionClock => ({
  hiddenSinceMs: NOW - ageMs,
  sequence,
});

describe('Browser hidden view retention', () => {
  test('projects a newly visible Browser during render before the retention effect runs', () => {
    const workspaceId = workspace('workspace-visible');
    const tab = {
      id: 'browser-visible',
      kind: 'browser',
      title: 'Visible',
      status: 'ready',
      workspaceId,
      url: 'about:blank',
      profileId: 'default',
      viewport: { mode: 'fill' },
      zoom: 1,
      colorScheme: 'system',
      createdAt: new Date(0).toISOString(),
    } as BrowserTab;
    const session = insertWorkspaceTab(createWorkspaceSession(workspaceId), tab);

    const projected = projectRetainedBrowserViews(new Map(), new Set([workspaceId]), session, [
      tab.id,
    ]);

    expect(projected.get(browserViewKey(workspaceId, tab.id))?.tab).toEqual(tab);
  });

  test('keeps a closing Browser mounted after it leaves the visible Tab set', () => {
    const workspaceId = workspace('workspace-closing');
    const retainedView = view(workspaceId, 'browser-closing');
    const session = createWorkspaceSession(workspaceId);

    const projected = projectRetainedBrowserViews(
      new Map([[retainedView.key, retainedView]]),
      new Set([workspaceId]),
      session,
      [],
      new Set([retainedView.tab.id]),
    );

    expect(projected.has(retainedView.key)).toBeTrue();
  });

  test('drops a closed Browser retained in an inactive Workspace', () => {
    const retainedView = view('workspace-closed', 'browser-closed');
    const activeWorkspaceId = workspace('workspace-active');

    const projected = projectRetainedBrowserViews(
      new Map([[retainedView.key, retainedView]]),
      new Set([retainedView.workspaceId, activeWorkspaceId]),
      createWorkspaceSession(activeWorkspaceId),
      [],
      new Set(),
      new Set([retainedView.tab.id]),
    );

    expect(projected.has(retainedView.key)).toBeFalse();
  });

  test('retains a floating Browser guest outside the regular visible Tab set', () => {
    expect(browserRetentionTabIds(['browser-main'], 'browser-floating')).toEqual([
      'browser-main',
      'browser-floating',
    ]);
    expect(browserRetentionTabIds(['browser-main'], 'browser-main')).toEqual(['browser-main']);
  });

  test('evicts a hidden guest after ten minutes', () => {
    const target = view('workspace-1', 'browser-1');
    const result = selectBrowserEvictions({
      clocks: new Map([[target.key, clock(BROWSER_RETAIN_TTL_MS, 1)]]),
      views: [target],
      visibleKeys: new Set(),
      nowMs: NOW,
    });
    expect(result.keys).toEqual(new Set([target.key]));
  });

  test('keeps only the newest hidden guests inside the four-tab soft limit', () => {
    const views = Array.from({ length: BROWSER_TAB_RETAIN_LIMIT + 1 }, (_, index) =>
      view('workspace-1', `browser-${index}`),
    );
    const clocks = new Map(
      views.map((candidate, index) => [candidate.key, clock(1_000, views.length - index)]),
    );
    const result = selectBrowserEvictions({ clocks, views, visibleKeys: new Set(), nowMs: NOW });
    expect(result.keys).toEqual(new Set([views.at(-1)!.key]));
  });

  test('never evicts a visible guest even when the soft limit is exceeded', () => {
    const views = Array.from({ length: BROWSER_TAB_RETAIN_LIMIT + 1 }, (_, index) =>
      view('workspace-1', `browser-${index}`),
    );
    const visibleKeys = new Set(views.map(({ key }) => key));
    const result = selectBrowserEvictions({
      clocks: new Map(),
      views,
      visibleKeys,
      activeWorkspaceId: workspace('workspace-1'),
      nowMs: NOW,
    });
    expect(result.keys.size).toBe(0);
  });

  test('evicts the least-recent hidden Workspace beyond the two-Workspace limit', () => {
    const views = [
      view('workspace-1', 'browser-1'),
      view('workspace-2', 'browser-2'),
      view('workspace-3', 'browser-3'),
    ];
    const clocks = new Map(
      views.map((candidate, index) => [candidate.key, clock(1_000, index + 1)]),
    );
    const result = selectBrowserEvictions({
      clocks,
      views,
      visibleKeys: new Set(),
      activeWorkspaceId: workspace('workspace-3'),
      nowMs: NOW,
    });
    expect(result.keys).toContain(views[0]!.key);
    expect(result.keys).not.toContain(views[1]!.key);
  });
});
