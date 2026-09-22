import { describe, expect, test } from 'bun:test';
import {
  resolveWorkspaceDropPreviewRect,
  resolveWorkspaceTabDropZone,
  resolveWorkspaceTabInsertionFromTabTarget,
  type WorkspaceDropRect,
} from '../src/renderer/features/shell/workspace-tab-drop-preview';

const panelRect: WorkspaceDropRect = { left: 100, top: 50, width: 1000, height: 700 };
const bodyRect: WorkspaceDropRect = { left: 100, top: 100, width: 1000, height: 650 };

describe('workspace Tab drop preview', () => {
  test('keeps every Tab header position out of split and area targeting', () => {
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 120, y: 70 })).toBeNull();
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 600, y: 70 })).toBeNull();
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 1080, y: 70 })).toBeNull();
  });

  test('uses content-body horizontal edges for left and right splits', () => {
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 120, y: 400 })).toBe('left');
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 1080, y: 400 })).toBe('right');
  });

  test('uses content-body vertical edges for upper and lower splits', () => {
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 600, y: 110 })).toBe('up');
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 600, y: 740 })).toBe('down');
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 600, y: 400 })).toBe('center');
  });

  test('rejects points outside the complete Group panel', () => {
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 99, y: 400 })).toBeNull();
    expect(resolveWorkspaceTabDropZone(panelRect, bodyRect, { x: 600, y: 751 })).toBeNull();
  });

  test('creates half-panel split bounds that include the Tab header', () => {
    expect(resolveWorkspaceDropPreviewRect(panelRect, 'left')).toEqual({
      left: 100,
      top: 50,
      width: 500,
      height: 700,
    });
    expect(resolveWorkspaceDropPreviewRect(panelRect, 'right')).toEqual({
      left: 600,
      top: 50,
      width: 500,
      height: 700,
    });
    expect(resolveWorkspaceDropPreviewRect(panelRect, 'up')).toEqual({
      left: 100,
      top: 50,
      width: 1000,
      height: 350,
    });
    expect(resolveWorkspaceDropPreviewRect(panelRect, 'down')).toEqual({
      left: 100,
      top: 400,
      width: 1000,
      height: 350,
    });
    expect(resolveWorkspaceDropPreviewRect(panelRect, 'center')).toEqual(panelRect);
  });

  test('shows a neighboring boundary as soon as the pointer enters another Tab', () => {
    const tabs = [
      { tabId: 'a', index: 0, rect: { left: 100, top: 50, width: 100, height: 40 } },
      { tabId: 'b', index: 1, rect: { left: 204, top: 50, width: 100, height: 40 } },
    ];

    expect(resolveWorkspaceTabInsertionFromTabTarget(tabs, 'b', 'a', 190)).toMatchObject({
      anchorTabId: 'a',
      index: 1,
      side: 'right',
      rect: { left: 203, top: 54, width: 2, height: 32 },
    });
    expect(resolveWorkspaceTabInsertionFromTabTarget(tabs, 'b', 'a', 140)).toMatchObject({
      anchorTabId: 'a',
      index: 0,
      side: 'left',
      rect: { left: 99, top: 54, width: 2, height: 32 },
    });
  });

  test('does not show an insertion boundary while the collision target is the dragged Tab', () => {
    const tabs = [
      { tabId: 'a', index: 0, rect: { left: 100, top: 50, width: 100, height: 40 } },
      { tabId: 'b', index: 1, rect: { left: 204, top: 50, width: 100, height: 40 } },
    ];

    expect(resolveWorkspaceTabInsertionFromTabTarget(tabs, 'b', 'b', 220)).toBeNull();
  });

  test('uses the live collision rectangle when resolving the target midpoint', () => {
    const tabs = [
      { tabId: 'a', index: 0, rect: { left: 100, top: 50, width: 100, height: 40 } },
      { tabId: 'b', index: 1, rect: { left: 204, top: 50, width: 100, height: 40 } },
    ];

    expect(
      resolveWorkspaceTabInsertionFromTabTarget(tabs, 'b', 'a', 155, {
        left: 100,
        top: 50,
        width: 120,
        height: 40,
      }),
    ).toMatchObject({ anchorTabId: 'a', index: 0, side: 'left' });
  });
});
