import { beforeEach, describe, expect, test } from 'bun:test';
import type { BrowserAnnotation, ThreadId, WorkspaceId } from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';

import {
  clampFloatingPreviewPosition,
  clampFloatingPreviewSize,
  useBrowserWorkspaceState,
  resizeFloatingPreview,
  type FloatingResizeEdge,
  floatingBrowserReturnTabId,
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

describe('Floating Browser return Tab', () => {
  const session = createWorkspaceSession(workspaceId);
  const group = session.tabGroups[0]!;
  const withTabs = (tabIds: string[], activeTabId: string) => ({
    ...session,
    tabGroups: [{ ...group, tabIds, activeTabId }],
  });

  test('selects the Tab immediately to the left in the same group', () => {
    expect(
      floatingBrowserReturnTabId(withTabs(['chat', 'browser', 'file'], 'browser'), 'browser'),
    ).toBe('chat');
  });
  test('falls back to the right Tab when the Browser is first', () => {
    expect(floatingBrowserReturnTabId(withTabs(['browser', 'chat'], 'browser'), 'browser')).toBe(
      'chat',
    );
  });
  test('keeps the placeholder when the Browser is alone', () => {
    expect(floatingBrowserReturnTabId(withTabs(['browser'], 'browser'), 'browser')).toBeUndefined();
  });
  test('does not switch an unrelated active Tab', () => {
    expect(
      floatingBrowserReturnTabId(withTabs(['chat', 'browser'], 'chat'), 'browser'),
    ).toBeUndefined();
  });
  test('uses Sidebar Tab order without selecting a main-area Tab', () => {
    expect(
      floatingBrowserReturnTabId(
        {
          ...withTabs(['main'], 'main'),
          sidebar: { ...session.sidebar, tabIds: ['side-chat', 'browser'], activeTabId: 'browser' },
        },
        'browser',
      ),
    ).toBe('side-chat');
  });
});

describe('Browser Workspace state', () => {
  beforeEach(() =>
    useBrowserWorkspaceState.setState({
      pendingByWorkspace: {},
      floatingByWorkspace: {},
      screenshotByWorkspace: {},
      annotationEditByWorkspace: {},
    }),
  );

  test('keeps the floating guest present until its close animation finishes', () => {
    const store = useBrowserWorkspaceState.getState();
    store.openFloating(workspaceId, 'browser');
    store.closeFloating(workspaceId);
    const closing = useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]!;
    expect(closing.tabId).toBe('browser');
    expect(closing.closingId).toBeNumber();
    store.closeFloating(workspaceId);
    expect(useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]).toBe(closing);
    store.finishFloatingClose(workspaceId, closing.closingId!);
    expect(useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]).toBeUndefined();
  });

  test('ignores an obsolete animation completion after reopening and closing again', () => {
    const store = useBrowserWorkspaceState.getState();
    store.openFloating(workspaceId, 'browser');
    store.closeFloating(workspaceId);
    const firstId =
      useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]!.closingId!;
    store.openFloating(workspaceId, 'browser');
    expect(
      useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]!.closingId,
    ).toBeUndefined();
    store.closeFloating(workspaceId);
    const second = useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]!;
    store.finishFloatingClose(workspaceId, firstId);
    expect(useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]).toBe(second);
    store.finishFloatingClose(workspaceId, second.closingId!);
    expect(useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId]).toBeUndefined();
  });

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

  test('updates a saved annotation in place and clears only its Workspace queue', () => {
    const store = useBrowserWorkspaceState.getState();
    for (const id of ['annotation-1', 'annotation-2'])
      store.addPending({
        id,
        workspaceId,
        tabId: 'browser-1',
        tabTitle: 'Browser',
        annotation: { ...annotation, id },
      });
    store.addPending({
      id: 'annotation-1',
      workspaceId,
      tabId: 'browser-1',
      tabTitle: 'Browser',
      annotation: { ...annotation, id: 'annotation-1', comment: 'Updated' },
    });
    expect(
      useBrowserWorkspaceState
        .getState()
        .pendingByWorkspace[workspaceId]?.map((item) => [item.id, item.annotation.comment]),
    ).toEqual([
      ['annotation-1', 'Updated'],
      ['annotation-2', annotation.comment],
    ]);
    store.clearPending(workspaceId);
    expect(useBrowserWorkspaceState.getState().pendingByWorkspace[workspaceId]).toEqual([]);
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

  test('keeps Browser edit requests for their source tab and clears them when it closes', () => {
    const store = useBrowserWorkspaceState.getState();
    store.requestAnnotationEdit(workspaceId, {
      id: 'edit-1',
      tabId: 'browser-1',
      threadId: 'thread-1' as ThreadId,
      contextId: 'context-1',
      annotation: {
        id: annotation.id,
        sourceTabId: annotation.sourceTabId,
        pageUrl: annotation.pageUrl,
        pageTitle: annotation.pageTitle,
        comment: annotation.comment,
        elements: annotation.elements,
        regions: annotation.regions,
        strokes: annotation.strokes,
        styleChanges: annotation.styleChanges,
        createdAt: annotation.createdAt,
      },
    });
    store.clearAnnotationEdit(workspaceId, 'older-request');
    expect(useBrowserWorkspaceState.getState().annotationEditByWorkspace[workspaceId]?.id).toBe(
      'edit-1',
    );
    store.removeTab(workspaceId, 'browser-2');
    expect(useBrowserWorkspaceState.getState().annotationEditByWorkspace[workspaceId]?.id).toBe(
      'edit-1',
    );
    store.removeTab(workspaceId, 'browser-1');
    expect(
      useBrowserWorkspaceState.getState().annotationEditByWorkspace[workspaceId],
    ).toBeUndefined();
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

describe('Floating Browser edge resizing', () => {
  const rect = { x: 200, y: 200, width: 400, height: 300 };
  const bounds = { width: 1000, height: 800 };
  for (const edge of ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw'] as FloatingResizeEdge[]) {
    test(`moves only the ${edge} edges and fixes their opposites`, () => {
      const next = resizeFloatingPreview(rect, edge, { x: 40, y: 30 }, bounds);
      expect(next.x).toBe(edge.includes('w') ? 240 : 200);
      expect(next.y).toBe(edge.includes('n') ? 230 : 200);
      expect(next.x + next.width).toBe(edge.includes('e') ? 640 : 600);
      expect(next.y + next.height).toBe(edge.includes('s') ? 530 : 500);
    });
  }
  test('enforces minimum size without moving the opposite corner', () => {
    expect(resizeFloatingPreview(rect, 'nw', { x: 500, y: 500 }, bounds)).toEqual({
      x: 320,
      y: 320,
      width: 280,
      height: 180,
    });
    expect(resizeFloatingPreview(rect, 'se', { x: -500, y: -500 }, bounds)).toEqual({
      x: 200,
      y: 200,
      width: 280,
      height: 180,
    });
  });
  test('stops dragged edges at the application bounds', () => {
    expect(resizeFloatingPreview(rect, 'nw', { x: -500, y: -500 }, bounds)).toEqual({
      x: 16,
      y: 16,
      width: 584,
      height: 484,
    });
    expect(resizeFloatingPreview(rect, 'se', { x: 900, y: 900 }, bounds)).toEqual({
      x: 200,
      y: 200,
      width: 784,
      height: 584,
    });
    expect(
      clampFloatingPreviewSize({ width: 400, height: 300 }, { width: 240, height: 160 }),
    ).toEqual({ width: 208, height: 128 });
  });
  test('publishes a resized rectangle atomically and preserves identity on repetition', () => {
    const store = useBrowserWorkspaceState.getState();
    store.openFloating(workspaceId, 'browser-geometry');
    let updates = 0;
    const unsubscribe = useBrowserWorkspaceState.subscribe(() => updates++);
    store.resizeFloating(
      workspaceId,
      'browser-geometry',
      { width: 500, height: 400 },
      { x: 80, y: 90 },
    );
    const snapshot = useBrowserWorkspaceState.getState();
    expect(snapshot.floatingByWorkspace[workspaceId]).toEqual({
      tabId: 'browser-geometry',
      position: { x: 80, y: 90 },
      size: { width: 500, height: 400 },
    });
    store.resizeFloating(
      workspaceId,
      'browser-geometry',
      { width: 500, height: 400 },
      { x: 80, y: 90 },
    );
    expect(useBrowserWorkspaceState.getState()).toBe(snapshot);
    expect(updates).toBe(1);
    unsubscribe();
  });
});
