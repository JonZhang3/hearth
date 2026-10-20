import type { WorkspaceSession } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { ProjectWithWorkspacesSchema } from '@hearth/contracts';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { applyTerminatedTerminalTabs } from '../src/renderer/features/resources/terminated-terminal-tabs';

import {
  projectRetainedTerminalViews,
  terminalViewKey,
} from '../src/renderer/features/terminal/retained-terminal-layer';
import {
  TERMINAL_COLD_PARK_DELAY_MS,
  TERMINAL_HOT_RETAIN_MS,
  selectTerminalParking,
  type TerminalRetentionClock,
  type TerminalRetentionView,
} from '../src/renderer/features/terminal/terminal-view-retention';

const NOW = 1_000_000;

function view(workspaceId: string, index: number, parkReady = true): TerminalRetentionView {
  return { key: `${workspaceId}:tab-${index}`, workspaceId, parkReady };
}

function clock(ageMs: number, lastActivatedSequence = 0): TerminalRetentionClock {
  return {
    hiddenSinceMs: NOW - ageMs,
    lastActivatedSequence,
  };
}

describe('Terminal hidden view retention', () => {
  test('preserves validated Terminal tab identity across retained view projections', () => {
    const createdAt = '2026-09-05T00:00:00.000Z';
    const project = ProjectWithWorkspacesSchema.parse({
      project: {
        id: 'project-1',
        name: 'Project',
        rootPath: '/workspace',
        vcs: 'git',
        createdAt,
        updatedAt: createdAt,
      },
      workspaces: [
        {
          id: 'workspace-1',
          projectId: 'project-1',
          path: '/workspace',
          branch: 'main',
          head: 'abc123',
          isMainWorktree: true,
          availability: 'available',
        },
      ],
    });
    const terminal = {
      id: 'terminal-1',
      kind: 'terminal',
      title: 'Terminal',
      customTitle: null,
      createdAt,
      activePaneId: 'pane-1',
      layout: { kind: 'leaf', paneId: 'pane-1' },
      panes: [
        {
          id: 'pane-1',
          target: { kind: 'local' },
          cwd: { kind: 'workspace' },
          createdAt,
        },
      ],
    } as const;
    const session = insertWorkspaceTab(createWorkspaceSession(project.workspaces[0]!.id), terminal);
    const tab = session.tabs[0]!;
    const key = terminalViewKey(session.workspaceId, tab.id);

    const first = projectRetainedTerminalViews(new Map(), [project], session, [tab.id]);
    const second = projectRetainedTerminalViews(first, [project], session, [tab.id]);

    expect(first.get(key)?.tab).toBe(tab);
    expect(second.get(key)?.tab).toBe(first.get(key)?.tab);

    const otherWorkspace = {
      ...project.workspaces[0]!,
      id: 'workspace-2' as typeof session.workspaceId,
    };
    const projects = [{ ...project, workspaces: [...project.workspaces, otherWorkspace] }];
    const active = createWorkspaceSession(otherWorkspace.id);
    const hidden = projectRetainedTerminalViews(first, projects, active, []);
    expect(hidden.has(key)).toBe(true);
    const closures = applyTerminatedTerminalTabs(
      { workspaceSession: active, closedTerminalViewKeys: {} },
      [{ workspaceId: session.workspaceId, tabId: tab.id }],
    );
    expect(closures.workspaceSession).toBe(active);
    const removed = projectRetainedTerminalViews(
      hidden,
      projects,
      active,
      [],
      new Set(),
      new Set(),
      closures.closedTerminalViewKeys,
    );
    expect(removed.has(key)).toBe(false);
    // A stale snapshot must not recreate the closed view during Runtime recovery.
    expect(
      projectRetainedTerminalViews(
        removed,
        projects,
        session,
        [tab.id],
        new Set(),
        new Set(),
        closures.closedTerminalViewKeys,
      ).has(key),
    ).toBe(false);
    const currentClosed = applyTerminatedTerminalTabs(
      { workspaceSession: session, closedTerminalViewKeys: {} },
      [{ workspaceId: session.workspaceId, tabId: tab.id }],
    );
    expect(currentClosed.workspaceSession?.tabs).toHaveLength(0);
  });

  test('keeps views mounted before the cold park delay', () => {
    const target = view('workspace-1', 1);
    const parking = selectTerminalParking({
      views: [target],
      clocks: {
        tabs: new Map([[target.key, clock(TERMINAL_COLD_PARK_DELAY_MS - 1)]]),
        workspaces: new Map(),
      },
      nowMs: NOW,
    });

    expect(parking.parkedKeys.size).toBe(0);
    expect(parking.nextDeadlineMs).toBe(NOW + 1);
  });

  test('parks an unstarted view once it is explicitly safe to discard', () => {
    const latest = view('workspace-1', 1);
    const unstarted = view('workspace-1', 2, true);
    const parking = selectTerminalParking({
      views: [latest, unstarted],
      clocks: {
        tabs: new Map([
          [latest.key, clock(TERMINAL_HOT_RETAIN_MS, 2)],
          [unstarted.key, clock(TERMINAL_HOT_RETAIN_MS + 1, 1)],
        ]),
        workspaces: new Map(),
      },
      nowMs: NOW,
    });

    expect(parking.parkedTabKeys).toEqual(new Set([unstarted.key]));
  });

  test('parks the oldest Terminal beyond the six-view hot limit', () => {
    const views = Array.from({ length: 7 }, (_, index) => view('workspace-1', index));
    const tabs = new Map(
      views.map((candidate, index) => [
        candidate.key,
        clock(TERMINAL_COLD_PARK_DELAY_MS + index, 7 - index),
      ]),
    );
    const parking = selectTerminalParking({
      views,
      clocks: { tabs, workspaces: new Map() },
      nowMs: NOW,
    });

    expect(parking.parkedTabKeys).toEqual(new Set([views[6]!.key]));
  });

  test('parks an aged Terminal but exempts the most recently hidden candidate', () => {
    const latest = view('workspace-1', 1);
    const aged = view('workspace-1', 2);
    const parking = selectTerminalParking({
      views: [latest, aged],
      clocks: {
        tabs: new Map([
          [latest.key, clock(TERMINAL_HOT_RETAIN_MS + 1, 2)],
          [aged.key, clock(TERMINAL_HOT_RETAIN_MS + 2, 1)],
        ]),
        workspaces: new Map(),
      },
      nowMs: NOW,
    });

    expect(parking.parkedTabKeys).toEqual(new Set([aged.key]));
  });

  test('uses activation order when multiple tabs become hidden together', () => {
    const older = view('workspace-1', 1);
    const latest = view('workspace-1', 2);
    const hiddenSinceMs = NOW - TERMINAL_HOT_RETAIN_MS;
    const parking = selectTerminalParking({
      views: [older, latest],
      clocks: {
        tabs: new Map([
          [older.key, { hiddenSinceMs, lastActivatedSequence: 1 }],
          [latest.key, { hiddenSinceMs, lastActivatedSequence: 2 }],
        ]),
        workspaces: new Map(),
      },
      nowMs: NOW,
    });

    expect(parking.parkedTabKeys).toEqual(new Set([older.key]));
  });

  test('parks the oldest Workspace beyond the four-Workspace hot limit', () => {
    const views = Array.from({ length: 5 }, (_, index) => view(`workspace-${index}`, 1));
    const workspaces = new Map(
      views.map((candidate, index) => [
        candidate.workspaceId,
        clock(TERMINAL_COLD_PARK_DELAY_MS + index, 5 - index),
      ]),
    );
    const parking = selectTerminalParking({
      views,
      clocks: { tabs: new Map(), workspaces },
      nowMs: NOW,
    });

    expect(parking.parkedWorkspaceIds).toEqual(new Set(['workspace-4']));
    expect(parking.parkedKeys).toContain(views[4]!.key);
  });

  test('does not park a Workspace while any retained Terminal is not recoverable', () => {
    const ready = view('workspace-1', 1);
    const pending = view('workspace-1', 2, false);
    const parking = selectTerminalParking({
      views: [ready, pending],
      clocks: {
        tabs: new Map([
          [ready.key, clock(TERMINAL_HOT_RETAIN_MS)],
          [pending.key, clock(TERMINAL_HOT_RETAIN_MS)],
        ]),
        workspaces: new Map([['workspace-1', clock(TERMINAL_HOT_RETAIN_MS)]]),
      },
      nowMs: NOW,
    });

    expect(parking.parkedWorkspaceIds.size).toBe(0);
    expect(parking.parkedKeys.has(pending.key)).toBeFalse();
  });
});

test('confirmed Terminal closures also update canonical inactive Workspace sessions', () => {
  const active = createWorkspaceSession('active' as WorkspaceSession['workspaceId']);
  const inactive = createWorkspaceSession('inactive' as WorkspaceSession['workspaceId']);
  const tab = createTerminalTab({ id: 'background-terminal', paneId: 'background-pane' });
  const session = { ...inactive, tabs: [tab] };
  const result = applyTerminatedTerminalTabs(
    {
      workspaceSession: active,
      workspaceSessions: { active, inactive: session },
      closedTerminalViewKeys: {},
    },
    [{ workspaceId: 'inactive', tabId: tab.id }],
  );
  expect(result.workspaceSession).toBe(active);
  expect(result.workspaceSessions?.inactive?.tabs).toHaveLength(0);
  expect(result.workspaceSessions?.active).toBe(active);
});
