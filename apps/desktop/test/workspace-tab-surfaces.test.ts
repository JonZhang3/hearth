import fs from 'node:fs';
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

  test('scopes surface lookup to its owning application or Workspace root', () => {
    const surfaceSource = fs.readFileSync(
      new URL('../src/renderer/features/shell/workspace-tab-surfaces.tsx', import.meta.url),
      'utf8',
    );
    const rendererCss = fs.readFileSync(
      new URL('../src/renderer/index.css', import.meta.url),
      'utf8',
    );
    const layoutSource = fs.readFileSync(
      new URL('../src/renderer/features/shell/workspace-tab-layout.tsx', import.meta.url),
      'utf8',
    );
    const browserSource = fs.readFileSync(
      new URL('../src/renderer/features/browser/retained-browser-layer.tsx', import.meta.url),
      'utf8',
    );
    const terminalSource = fs.readFileSync(
      new URL('../src/renderer/features/terminal/retained-terminal-layer.tsx', import.meta.url),
      'utf8',
    );

    expect(surfaceSource).toContain(
      '[data-workspace-surface-root], [data-workspace-tab-layout-root]',
    );
    expect(surfaceSource).toContain('const surface = plane.querySelector');
    expect(surfaceSource).not.toContain('document.querySelector');
    expect(surfaceSource).toContain('new MutationObserver(scheduleUpdate)');
    expect(surfaceSource).toContain('mutationObserver.observe(plane, { childList: true })');
    expect(surfaceSource).toContain("surface.setAttribute('data-workspace-surface-placed', '')");
    expect(rendererCss).toContain(
      '[data-workspace-retained-surface]:not([data-workspace-surface-placed])',
    );
    expect(layoutSource).toContain('flex-col overflow-visible border-l');
    expect(layoutSource).toContain('flex-1 flex-col overflow-hidden');
    expect(browserSource).not.toContain('left-0 z-10 min-h-0');
    expect(terminalSource).not.toContain('left-0 z-10 min-h-0');
  });

  test('keeps the empty Tab create control out of the transformed draggable-region path', () => {
    const tabsSource = fs.readFileSync(
      new URL('../../../packages/ui/src/components/motion/morphing-tabs.tsx', import.meta.url),
      'utf8',
    );

    expect(tabsSource).toContain('tabEndContent && layoutCount === 0');
    expect(tabsSource).toContain('data-morphing-tabs-empty-end-control');
    expect(tabsSource).toContain('style={{ left: tabEndLeft }}');
    expect(tabsSource).toContain('animate={{ x: tabEndLeft }}');
    expect(tabsSource).toContain('onPointerMove={moveDrag}');
    expect(tabsSource).toContain('onPointerUp={(event) => finishDrag(event.pointerId)}');
  });

  test('stacks outgoing, active, and empty Tab panels without sharing horizontal layout space', () => {
    const tabsSource = fs.readFileSync(
      new URL('../../../packages/ui/src/components/motion/morphing-tabs.tsx', import.meta.url),
      'utf8',
    );

    expect(tabsSource.match(/className="absolute inset-0 flex min-h-0 min-w-0"/g)).toHaveLength(2);
    expect(tabsSource).toContain('key="__empty__"');
    expect(tabsSource).not.toContain('className="flex min-h-0 min-w-0 flex-1"');
  });

  test('renders the Workspace empty state as native large action blocks', () => {
    const shellSource = fs.readFileSync(
      new URL('../src/renderer/features/shell/workspace-shell.tsx', import.meta.url),
      'utf8',
    );
    const emptyActionsStart = shellSource.indexOf('function WorkspaceEmptyActions');
    const emptyActionsEnd = shellSource.indexOf('function resourceName', emptyActionsStart);
    const emptyActionsSource = shellSource.slice(emptyActionsStart, emptyActionsEnd);

    expect(emptyActionsStart).toBeGreaterThan(-1);
    expect(emptyActionsSource).toContain('src="./assets/logo-animated.svg"');
    expect(emptyActionsSource).toContain('max-w-[440px] grid-cols-2');
    expect(emptyActionsSource).toContain('min-h-24');
    expect(emptyActionsSource).toContain('text-[length:calc(var(--ui-font-size)*1.125)]');
    expect(emptyActionsSource).toContain('text-[length:var(--ui-font-size)] font-medium');
    expect(emptyActionsSource).toContain('<button');
    expect(emptyActionsSource).not.toContain('<Button');
    expect(emptyActionsSource).toContain("t('navigation.addProject')");
    expect(emptyActionsSource).toContain("'workspace.emptyActionPrompt'");
    expect(emptyActionsSource).toContain("'workspace.noActiveActionPrompt'");
    expect(emptyActionsSource).toContain('onCreate(action.kind)');
  });
});
