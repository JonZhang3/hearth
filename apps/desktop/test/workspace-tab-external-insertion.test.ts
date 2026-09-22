import { describe, expect, test } from 'bun:test';

import { createWorkspaceTabExternalInsertionStore } from '../src/renderer/features/shell/workspace-tab-external-insertion';

describe('Workspace Tab external insertion store', () => {
  test('notifies only the previous and next target headers', () => {
    const store = createWorkspaceTabExternalInsertionStore();
    const notifications = { first: 0, second: 0, unrelated: 0 };
    store.subscribe('group:first', () => {
      notifications.first += 1;
    });
    store.subscribe('group:second', () => {
      notifications.second += 1;
    });
    store.subscribe('group:unrelated', () => {
      notifications.unrelated += 1;
    });

    store.set({ key: 'group:first', insertion: { sessionId: 'drag-1', id: 'tab-a', index: 0 } });
    store.set({ key: 'group:first', insertion: { sessionId: 'drag-1', id: 'tab-a', index: 1 } });
    store.set({ key: 'group:second', insertion: { sessionId: 'drag-1', id: 'tab-a', index: 0 } });

    expect(notifications).toEqual({ first: 3, second: 1, unrelated: 0 });
    expect(store.getSnapshot('group:first')).toBeNull();
    expect(store.getSnapshot('group:second')).toEqual({
      sessionId: 'drag-1',
      id: 'tab-a',
      index: 0,
    });
  });

  test('ignores equivalent updates and stale session cleanup', () => {
    const store = createWorkspaceTabExternalInsertionStore();
    let notifications = 0;
    store.subscribe('sidebar', () => {
      notifications += 1;
    });
    const insertion = { sessionId: 'drag-2', id: 'tab-b', index: 3 };

    store.set({ key: 'sidebar', insertion });
    store.set({ key: 'sidebar', insertion: { ...insertion } });
    store.clear('drag-1');

    expect(notifications).toBe(1);
    expect(store.getSnapshot('sidebar')).toEqual(insertion);

    store.clear('drag-2');
    expect(notifications).toBe(2);
    expect(store.getSnapshot('sidebar')).toBeNull();
  });
});
