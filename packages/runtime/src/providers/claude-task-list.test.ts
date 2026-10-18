import { expect, test } from 'bun:test';
import { claudeTaskListUpdate } from './claude-task-list';
import { applyChatTaskListUpdate } from '../chat-plan';

test('correlates the assigned ID with successful create/update/get/list results', () => {
  const create = claudeTaskListUpdate(
    'TaskCreate',
    { subject: 'Inspect' },
    { task: { id: '7', subject: 'Inspect' } },
    false,
  );
  const initial = applyChatTaskListUpdate(create)!;
  expect(initial).toEqual([{ id: '7', title: 'Inspect', status: 'pending' }]);
  for (const alias of ['taskId', 'task_id', 'id']) {
    const update = claudeTaskListUpdate(
      'TaskUpdate',
      { [alias]: '7', status: 'in_progress' },
      { success: true },
      false,
    );
    expect(applyChatTaskListUpdate(update, initial)).toEqual([
      { id: '7', title: 'Inspect', status: 'in-progress' },
    ]);
  }
  const rename = claudeTaskListUpdate(
    'TaskUpdate',
    { taskId: '7', subject: 'Verify' },
    { success: true },
    false,
  );
  expect(applyChatTaskListUpdate(rename, initial)?.[0]).toEqual({
    id: '7',
    title: 'Verify',
    status: 'pending',
  });
  const get = claudeTaskListUpdate(
    'TaskGet',
    {},
    { task: { id: '7', subject: 'Verify', status: 'completed' } },
    false,
  );
  expect(applyChatTaskListUpdate(get, initial)?.[0]?.status).toBe('completed');
  const list = claudeTaskListUpdate(
    'TaskList',
    {},
    { tasks: [{ id: '8', subject: 'Build', status: 'pending' }] },
    false,
  );
  expect(applyChatTaskListUpdate(list, initial)).toEqual([
    { id: '8', title: 'Build', status: 'pending' },
  ]);
  expect(
    applyChatTaskListUpdate(
      claudeTaskListUpdate('TaskUpdate', { id: '7', status: 'deleted' }, { success: true }, false),
      initial,
    ),
  ).toEqual([]);
});

test('preserves state on errors, malformed results and unknown patch IDs', () => {
  expect(claudeTaskListUpdate('TaskCreate', { subject: 'Inspect' }, {}, false)).toBeUndefined();
  expect(
    claudeTaskListUpdate(
      'TaskUpdate',
      { taskId: '1', status: 'completed' },
      { success: false },
      false,
    ),
  ).toBeUndefined();
  expect(
    claudeTaskListUpdate('TaskCreate', {}, { task: { id: '1', subject: 'Inspect' } }, true),
  ).toBeUndefined();
  expect(
    claudeTaskListUpdate('TaskList', {}, { tasks: [{ id: '1', status: 'unknown' }] }, false),
  ).toBeUndefined();
  expect(
    applyChatTaskListUpdate(
      { operation: 'upsert', step: { id: 'missing', status: 'completed' } },
      [],
    ),
  ).toBeUndefined();
});

test('legacy snapshots replace and clear without deriving state from text output', () => {
  const update = claudeTaskListUpdate(
    'TodoWrite',
    { todos: [{ content: 'Inspect', status: 'pending' }] },
    'Todos updated',
    false,
  );
  const initial = applyChatTaskListUpdate(update)!;
  expect(initial).toEqual([{ id: '0', title: 'Inspect', status: 'pending' }]);
  expect(applyChatTaskListUpdate(update, initial)).toEqual(initial);
  expect(
    applyChatTaskListUpdate(claudeTaskListUpdate('TodoWrite', { todos: [] }, {}, false), initial),
  ).toEqual([]);
  expect(claudeTaskListUpdate('TodoWrite', { todos: [] }, {}, true)).toBeUndefined();
  expect(claudeTaskListUpdate('Read', {}, { tasks: [] }, false)).toBeUndefined();
  expect(claudeTaskListUpdate('task_started', {}, {}, false)).toBeUndefined();
});
