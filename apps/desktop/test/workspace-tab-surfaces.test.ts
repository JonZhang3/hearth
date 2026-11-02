import { describe, expect, test } from 'bun:test';
import { morphingTabsActiveItemWasRemoved } from '@hearth/ui/lib/morphing-tabs-state';

import {
  WORKSPACE_SURFACE_LAYERS,
  normalizeWorkspaceSurfaceGeometry,
  resolveWorkspaceSurfaceGeometry,
  selectWorkspaceSurfaceUpdates,
  visibleWorkspaceTabIds,
  workspaceSurfaceGeometryEqual,
} from '../src/renderer/features/shell/workspace-tab-surfaces';
import { workspaceTabRetainsMountedContent } from '../src/renderer/features/shell/workspace-tab-layout';

describe('Workspace retained surface geometry', () => {
  test('retains ready Chat content without retaining ordinary document views', () => {
    expect(
      workspaceTabRetainsMountedContent({ kind: 'chat', status: 'ready' } as never),
    ).toBeTrue();
    expect(
      workspaceTabRetainsMountedContent({ kind: 'chat', status: 'placeholder' } as never),
    ).toBeFalse();
    expect(
      workspaceTabRetainsMountedContent({ kind: 'file', status: 'ready' } as never),
    ).toBeFalse();
  });

  test('distinguishes an active Tab removal from a regular Tab switch', () => {
    expect(morphingTabsActiveItemWasRemoved('closed', ['remaining'])).toBeTrue();
    expect(morphingTabsActiveItemWasRemoved('first', ['first', 'second'])).toBeFalse();
  });

  test('excludes tabs hidden for background resource cleanup from visible surfaces', () => {
    const session = {
      tabGroups: [{ activeTabId: 'terminal-closing' }, { activeTabId: 'browser-visible' }],
      sidebar: { visible: true, activeTabId: 'browser-sidebar' },
    } as never;

    expect(
      visibleWorkspaceTabIds(session, true, new Set(['terminal-closing', 'browser-sidebar'])),
    ).toEqual(['browser-visible']);
  });

  test('normalizes insignificant sub-pixel jitter before comparing placement', () => {
    const first = normalizeWorkspaceSurfaceGeometry({
      height: 400.001,
      left: 12.004,
      top: 40,
      width: 799.999,
    });
    const second = normalizeWorkspaceSurfaceGeometry({
      height: 400.002,
      left: 12.003,
      top: 40.004,
      width: 800.001,
    });

    expect(first).toEqual({ height: 400, left: 12, top: 40, width: 800 });
    expect(workspaceSurfaceGeometryEqual(first, second)).toBe(true);
  });

  test('detects a material placement change', () => {
    const current = normalizeWorkspaceSurfaceGeometry({
      height: 400,
      left: 12,
      top: 40,
      width: 800,
    });
    const next = normalizeWorkspaceSurfaceGeometry({ height: 400, left: 13, top: 40, width: 800 });

    expect(workspaceSurfaceGeometryEqual(current, next)).toBe(false);
  });

  test('projects main and Sidebar anchors from the same Workspace root origin', () => {
    const root = { height: 900, left: 100, top: 50, width: 1400 };
    const main = resolveWorkspaceSurfaceGeometry(root, {
      height: 820,
      left: 120,
      top: 90,
      width: 900,
    });
    const sidebar = resolveWorkspaceSurfaceGeometry(root, {
      height: 820,
      left: 1024,
      top: 90,
      width: 456,
    });

    expect(main).toEqual({ height: 820, left: 20, top: 40, width: 900 });
    expect(sidebar).toEqual({ height: 820, left: 924, top: 40, width: 456 });
  });

  test('selects only surfaces with material geometry changes', () => {
    const cached = new Map([
      ['main', { height: 820, left: 20, top: 40, width: 900 }],
      ['sidebar', { height: 820, left: 924, top: 40, width: 456 }],
    ]);
    const updates = selectWorkspaceSurfaceUpdates(cached, [
      { tabId: 'main', geometry: { height: 820, left: 20, top: 40, width: 900 } },
      { tabId: 'sidebar', geometry: { height: 820, left: 900, top: 40, width: 480 } },
    ]);

    expect(updates).toEqual([
      { tabId: 'sidebar', geometry: { height: 820, left: 900, top: 40, width: 480 } },
    ]);
  });

  test('keeps interaction layers above retained surfaces', () => {
    expect(WORKSPACE_SURFACE_LAYERS.retained).toBeLessThan(WORKSPACE_SURFACE_LAYERS.resizeHandle);
    expect(WORKSPACE_SURFACE_LAYERS.resizeHandle).toBeLessThan(
      WORKSPACE_SURFACE_LAYERS.floatingSurface,
    );
    expect(WORKSPACE_SURFACE_LAYERS.floatingSurface).toBeLessThan(
      WORKSPACE_SURFACE_LAYERS.floatingChrome,
    );
    expect(WORKSPACE_SURFACE_LAYERS.floatingChrome).toBeLessThan(
      WORKSPACE_SURFACE_LAYERS.dropPreview,
    );
    expect(WORKSPACE_SURFACE_LAYERS.dropPreview).toBeLessThan(WORKSPACE_SURFACE_LAYERS.dragOverlay);
  });
});
