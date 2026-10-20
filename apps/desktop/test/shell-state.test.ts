import { describe, expect, test } from 'bun:test';

import {
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  MIN_SUBAGENT_SIDEBAR_WIDTH,
  MIN_WORKSPACE_MAIN_WIDTH,
  MIN_WORKSPACE_SIDEBAR_WIDTH,
  SIDEBAR_OPEN_STORAGE_KEY,
  SIDEBAR_WIDTH_STORAGE_KEY,
  WORKSPACE_SHELL_END_PADDING,
  WORKSPACE_SHELL_START_PADDING,
  clampSidebarWidth,
  clampWorkspaceSidebarWidth,
  isTerminalForegroundActive,
  macSidebarTriggerPositionClass,
  macTitlebarStartContentClass,
  readSidebarOpen,
  readSidebarWidth,
  resolveWorkspaceLayoutWidths,
  resizeSidebarFromKey,
  resizeWorkspaceSidebarFromKey,
  writeShellPreference,
} from '../src/renderer/features/shell/shell-state';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { WorkspaceIdSchema } from '@hearth/contracts';
import {
  reorderTabsById,
  prepareWorkspaceForWindowOpen,
  removeWorkspaceTab,
  workspaceSessionsEqual,
} from '../src/renderer/features/workspace/workspace-state';

function createStorage(initialValues: Record<string, string> = {}) {
  const values = new Map(Object.entries(initialValues));
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
  };
}

describe('desktop shell state', () => {
  test('moves the macOS Sidebar control into the space vacated in full screen', () => {
    expect(macSidebarTriggerPositionClass(false)).toBe('left-22');
    expect(macSidebarTriggerPositionClass(true)).toBe('left-3');
    expect(macTitlebarStartContentClass(false)).toBe('w-28');
    expect(macTitlebarStartContentClass(true)).toBe('w-10');
  });

  test('keeps Terminal layout retention separate from foreground visibility', () => {
    expect(isTerminalForegroundActive(true, true)).toBeTrue();
    expect(isTerminalForegroundActive(true, false)).toBeFalse();
    expect(isTerminalForegroundActive(false, true)).toBeFalse();
  });

  test('clamps stored and interactive widths to the supported range', () => {
    expect(clampSidebarWidth(MIN_SIDEBAR_WIDTH - 1)).toBe(MIN_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(MAX_SIDEBAR_WIDTH + 1)).toBe(MAX_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(Number.NaN)).toBe(DEFAULT_SIDEBAR_WIDTH);
  });

  test('reads valid preferences and rejects invalid values', () => {
    expect(readSidebarOpen(createStorage({ [SIDEBAR_OPEN_STORAGE_KEY]: 'false' }))).toBeFalse();
    expect(readSidebarOpen(createStorage({ [SIDEBAR_OPEN_STORAGE_KEY]: 'invalid' }))).toBeTrue();
    expect(readSidebarWidth(createStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: '360' }))).toBe(360);
    expect(readSidebarWidth(createStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: 'invalid' }))).toBe(
      DEFAULT_SIDEBAR_WIDTH,
    );
    expect(readSidebarWidth(createStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: '' }))).toBe(
      DEFAULT_SIDEBAR_WIDTH,
    );
  });

  test('falls back when local storage access fails', () => {
    const unavailableStorage = {
      getItem: () => {
        throw new Error('storage unavailable');
      },
      setItem: () => {
        throw new Error('storage unavailable');
      },
    };

    expect(readSidebarOpen(unavailableStorage)).toBeTrue();
    expect(readSidebarWidth(unavailableStorage)).toBe(DEFAULT_SIDEBAR_WIDTH);
    expect(() =>
      writeShellPreference(SIDEBAR_OPEN_STORAGE_KEY, 'false', unavailableStorage),
    ).not.toThrow();
  });

  test('supports bounded keyboard resizing', () => {
    expect(resizeSidebarFromKey(256, 'ArrowLeft')).toBe(248);
    expect(resizeSidebarFromKey(256, 'ArrowRight')).toBe(264);
    expect(resizeSidebarFromKey(256, 'Home')).toBe(MIN_SIDEBAR_WIDTH);
    expect(resizeSidebarFromKey(256, 'End')).toBe(MAX_SIDEBAR_WIDTH);
    expect(resizeSidebarFromKey(256, 'Enter')).toBe(256);
  });

  test('preserves the Workspace content minimum at the narrowest window width', () => {
    const widths = resolveWorkspaceLayoutWidths({
      containerWidth: 840,
      shellSidebarOpen: true,
      shellSidebarWidth: MAX_SIDEBAR_WIDTH,
      workspaceSidebarVisible: true,
      workspaceSidebarWidth: 1_000,
    });

    expect(widths.shellSidebarWidth).toBe(232);
    expect(widths.workspaceSidebarWidth).toBe(MIN_WORKSPACE_SIDEBAR_WIDTH);
    expect(
      840 - WORKSPACE_SHELL_END_PADDING - widths.shellSidebarWidth - widths.workspaceSidebarWidth,
    ).toBe(MIN_WORKSPACE_MAIN_WIDTH);
  });

  test('reserves both content insets when the shell Sidebar is closed', () => {
    const widths = resolveWorkspaceLayoutWidths({
      containerWidth: 840,
      shellSidebarOpen: false,
      shellSidebarWidth: MAX_SIDEBAR_WIDTH,
      workspaceSidebarVisible: true,
      workspaceSidebarWidth: 1_000,
    });

    expect(widths.shellSidebarWidth).toBe(0);
    expect(widths.workspaceSidebarWidth).toBe(464);
    expect(
      840 -
        WORKSPACE_SHELL_START_PADDING -
        WORKSPACE_SHELL_END_PADDING -
        widths.workspaceSidebarWidth,
    ).toBe(MIN_WORKSPACE_MAIN_WIDTH);
  });

  test('restores Sidebar preferences when the shell has enough space', () => {
    const widths = resolveWorkspaceLayoutWidths({
      containerWidth: 1200,
      shellSidebarOpen: true,
      shellSidebarWidth: 320,
      workspaceSidebarVisible: true,
      workspaceSidebarWidth: 400,
    });

    expect(widths.shellSidebarWidth).toBe(320);
    expect(widths.workspaceSidebarWidth).toBe(400);
  });

  test('allows the Workspace Sidebar to exceed the former static maximum', () => {
    const widths = resolveWorkspaceLayoutWidths({
      containerWidth: 1_600,
      shellSidebarOpen: true,
      shellSidebarWidth: 320,
      workspaceSidebarVisible: true,
      workspaceSidebarWidth: 900,
    });

    expect(widths.workspaceSidebarWidth).toBe(900);
    expect(widths.maxWorkspaceSidebarWidth).toBe(912);
  });

  test('limits left Sidebar dragging against the currently visible right width', () => {
    const widths = resolveWorkspaceLayoutWidths({
      containerWidth: 1100,
      shellSidebarOpen: true,
      shellSidebarWidth: 256,
      workspaceSidebarVisible: true,
      workspaceSidebarWidth: 320,
    });

    expect(widths.maxShellSidebarWidth).toBe(412);
  });

  test('releases right Sidebar space when Workspace tools are hidden', () => {
    const widths = resolveWorkspaceLayoutWidths({
      containerWidth: 840,
      shellSidebarOpen: true,
      shellSidebarWidth: MAX_SIDEBAR_WIDTH,
      workspaceSidebarVisible: false,
      workspaceSidebarWidth: 320,
    });

    expect(widths.shellSidebarWidth).toBe(MAX_SIDEBAR_WIDTH);
    expect(widths.workspaceSidebarWidth).toBe(0);
  });

  test('supports right-anchored keyboard resizing within the dynamic limit', () => {
    expect(resizeWorkspaceSidebarFromKey(320, 'ArrowLeft', 400)).toBe(328);
    expect(resizeWorkspaceSidebarFromKey(320, 'ArrowRight', 400)).toBe(312);
    expect(resizeWorkspaceSidebarFromKey(320, 'Home', 400)).toBe(MIN_WORKSPACE_SIDEBAR_WIDTH);
    expect(resizeWorkspaceSidebarFromKey(320, 'End', 400)).toBe(400);
    expect(resizeWorkspaceSidebarFromKey(320, 'Enter', 400)).toBe(320);
    expect(clampWorkspaceSidebarWidth(560, 360)).toBe(360);
  });

  test('keeps the subagent detail target wider than the generic Sidebar minimum', () => {
    expect(MIN_SUBAGENT_SIDEBAR_WIDTH).toBeGreaterThan(MIN_WORKSPACE_SIDEBAR_WIDTH);
  });
});

describe('workspace Renderer state', () => {
  test('preserves an empty Workspace when opening a window', () => {
    const empty = createWorkspaceSession(WorkspaceIdSchema.parse(crypto.randomUUID()));
    const prepared = prepareWorkspaceForWindowOpen(empty);

    expect(prepared).toBe(empty);
    expect(prepared.tabs).toHaveLength(0);
    expect(prepared.activeTabId).toBeNull();
  });

  test('preserves existing Workspace layouts', () => {
    const empty = createWorkspaceSession(WorkspaceIdSchema.parse(crypto.randomUUID()));
    const terminal = createTerminalTab({ id: 'terminal-existing', paneId: 'pane-existing' });
    const existing = insertWorkspaceTab(empty, terminal);
    expect(prepareWorkspaceForWindowOpen(existing)).toBe(existing);
  });

  test('upgrades persisted Browser placeholders without changing tab identity', () => {
    const workspaceId = WorkspaceIdSchema.parse(crypto.randomUUID());
    const session = createWorkspaceSession(workspaceId);
    const legacy = insertWorkspaceTab(session, {
      id: 'browser-existing',
      kind: 'browser',
      title: 'New Browser',
      status: 'placeholder',
      createdAt: new Date(0).toISOString(),
    }) as WorkspaceSession;

    const prepared = prepareWorkspaceForWindowOpen(legacy);

    expect(prepared.tabs[0]).toMatchObject({
      id: 'browser-existing',
      kind: 'browser',
      status: 'ready',
      workspaceId,
      url: 'about:blank',
      profileId: 'default',
    });
    expect(prepared.activeTabId).toBe('browser-existing');
  });

  test('retains equivalent Runtime normalization results', () => {
    const session = createWorkspaceSession(WorkspaceIdSchema.parse(crypto.randomUUID()));
    expect(workspaceSessionsEqual(session, structuredClone(session))).toBeTrue();
    expect(
      workspaceSessionsEqual(session, {
        ...session,
        updatedAt: new Date(Date.now() + 1_000).toISOString(),
      }),
    ).toBeFalse();
  });

  test('rebases a completed close onto the latest tab snapshot', () => {
    const workspaceId = WorkspaceIdSchema.parse(crypto.randomUUID());
    const base = createWorkspaceSession(workspaceId);
    const closing = createTerminalTab({ id: 'terminal-closing', paneId: 'pane-closing' });
    const added = createTerminalTab({ id: 'terminal-added', paneId: 'pane-added' });
    const latest = insertWorkspaceTab(insertWorkspaceTab(base, closing), added);

    const result = removeWorkspaceTab(latest, closing.id);

    expect(result?.tabs).toEqual([added]);
    expect(result?.activeTabId).toBe(added.id);
  });
});

describe('workspace tab order', () => {
  const tabs = [{ id: 'chat' }, { id: 'terminal' }, { id: 'browser' }];

  test('applies an explicit order containing every current tab once', () => {
    expect(reorderTabsById(tabs, ['browser', 'chat', 'terminal'])).toEqual([
      tabs[2],
      tabs[0],
      tabs[1],
    ]);
  });

  test('rejects incomplete, duplicate, and unknown tab ids', () => {
    expect(reorderTabsById(tabs, ['chat', 'terminal'])).toBeUndefined();
    expect(reorderTabsById(tabs, ['chat', 'chat', 'browser'])).toBeUndefined();
    expect(reorderTabsById(tabs, ['chat', 'terminal', 'file'])).toBeUndefined();
  });
});
