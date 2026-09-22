import { beforeEach, describe, expect, test } from 'bun:test';
import type { BrowserAnnotation, WorkspaceId } from '@hearth/contracts';

import {
  clampFloatingPreviewPosition,
  clampFloatingPreviewSize,
  useBrowserWorkspaceState,
} from '../src/renderer/features/browser/browser-workspace-state';

const workspaceId = 'workspace-browser' as WorkspaceId;
const annotation = {
  id: 'annotation-1',
  pageUrl: 'https://example.com',
  pageTitle: 'Example',
  comment: 'Adjust this card',
  elements: [],
  regions: [{ id: 'region-1', rect: { x: 10, y: 20, width: 100, height: 80 } }],
  strokes: [],
  styleChanges: [],
  screenshot: null,
  createdAt: new Date(0).toISOString(),
} satisfies BrowserAnnotation;

describe('Browser Workspace state', () => {
  beforeEach(() =>
    useBrowserWorkspaceState.setState({
      pendingByWorkspace: {},
      floatingByWorkspace: {},
      screenshotByWorkspace: {},
    }),
  );

  test('keeps pending annotations run-scoped and removes only the consumed item', () => {
    const store = useBrowserWorkspaceState.getState();
    store.addPending({
      id: annotation.id,
      workspaceId,
      tabId: 'browser-1',
      tabTitle: 'Browser',
      annotation,
    });
    store.addPending({
      id: 'annotation-2',
      workspaceId,
      tabId: 'browser-1',
      tabTitle: 'Browser',
      annotation: { ...annotation, id: 'annotation-2' },
    });
    store.removePending(workspaceId, annotation.id);

    expect(
      useBrowserWorkspaceState.getState().pendingByWorkspace[workspaceId]?.map(({ id }) => id),
    ).toEqual(['annotation-2']);
  });

  test('owns one floating Browser per Workspace and releases it with its Tab', () => {
    const store = useBrowserWorkspaceState.getState();
    store.openFloating(workspaceId, 'browser-1');
    store.openFloating(workspaceId, 'browser-2');
    expect(useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]?.tabId).toBe(
      'browser-2',
    );

    useBrowserWorkspaceState.getState().removeTab(workspaceId, 'browser-2');
    expect(useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]).toBeUndefined();
  });

  test('clears only the matching screenshot feedback generation', () => {
    const store = useBrowserWorkspaceState.getState();
    store.showScreenshot(workspaceId, {
      id: 'capture-1',
      dataUrl: 'data:image/png;base64,AA==',
      createdAt: new Date(0).toISOString(),
    });
    store.showScreenshot(workspaceId, {
      id: 'capture-2',
      dataUrl: 'data:image/png;base64,Ag==',
      createdAt: new Date(1).toISOString(),
    });
    store.clearScreenshot(workspaceId, 'capture-1');

    expect(useBrowserWorkspaceState.getState().screenshotByWorkspace[workspaceId]?.id).toBe(
      'capture-2',
    );
  });

  test('clamps floating geometry inside the Workspace layout', () => {
    expect(
      clampFloatingPreviewSize({ width: 900, height: 700 }, { width: 640, height: 480 }),
    ).toEqual({ width: 608, height: 448 });
    expect(
      clampFloatingPreviewPosition(
        { x: 900, y: -20 },
        { width: 300, height: 200 },
        { width: 640, height: 480 },
      ),
    ).toEqual({ x: 324, y: 16 });
  });

  test('preserves state identity when floating geometry is unchanged', () => {
    const store = useBrowserWorkspaceState.getState();
    store.openFloating(workspaceId, 'browser-1');
    store.moveFloating(workspaceId, 'browser-1', { x: 16, y: 16 });
    const before = useBrowserWorkspaceState.getState();
    let notifications = 0;
    const unsubscribe = useBrowserWorkspaceState.subscribe(() => {
      notifications += 1;
    });

    before.resizeFloating(workspaceId, 'browser-1', { width: 384, height: 240 });
    before.moveFloating(workspaceId, 'browser-1', { x: 16, y: 16 });

    unsubscribe();
    expect(useBrowserWorkspaceState.getState()).toBe(before);
    expect(notifications).toBe(0);
  });
});
