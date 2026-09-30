import { describe, expect, test } from 'bun:test';
import { createWorkspaceSession } from '@hearth/core';
import { WorkspaceIdSchema, WorkspaceTabGroupIdSchema } from '@hearth/contracts';
import {
  adjacentShortcutGroup,
  shortcutTabTarget,
} from '../src/renderer/features/shortcuts/shortcut-targets';

describe('shortcut targets', () => {
  test('uses the focused split header instead of a different last active tab', () => {
    const session = createWorkspaceSession(WorkspaceIdSchema.parse('fixture'));
    const second = WorkspaceTabGroupIdSchema.parse('second');
    session.tabs = ['one', 'two', 'sidebar'].map((id) => ({
      id,
      kind: 'chat',
      status: 'placeholder',
      title: id,
      createdAt: new Date().toISOString(),
    }));
    session.tabGroups[0]!.tabIds = ['one'];
    session.tabGroups[0]!.activeTabId = 'one';
    session.tabGroups.push({ id: second, tabIds: ['two'], activeTabId: 'two', previewTabId: null });
    session.activeTabId = 'one';
    session.sidebar.tabIds = ['sidebar'];
    expect(shortcutTabTarget(session, undefined, second)?.id).toBe('two');
    expect(shortcutTabTarget(session, 'sidebar', second)?.id).toBe('sidebar');
    expect(shortcutTabTarget(session)?.id).toBe('one');
    expect(shortcutTabTarget(undefined)).toBeUndefined();
  });
  test('selects perpendicular neighbors and does not jump diagonally across a grid', () => {
    const groups = [
      { id: 'a', left: 0, top: 0, right: 100, bottom: 100 },
      { id: 'b', left: 100, top: 0, right: 200, bottom: 100 },
      { id: 'c', left: 0, top: 100, right: 100, bottom: 200 },
      { id: 'd', left: 100, top: 100, right: 200, bottom: 200 },
    ];
    expect(adjacentShortcutGroup(groups, 'a', 'right')).toBe('b');
    expect(adjacentShortcutGroup(groups, 'a', 'down')).toBe('c');
    expect(adjacentShortcutGroup(groups, 'a', 'up')).toBeUndefined();
    expect(
      adjacentShortcutGroup(
        groups.filter((group) => group.id !== 'b'),
        'a',
        'right',
      ),
    ).toBeUndefined();
  });
});
