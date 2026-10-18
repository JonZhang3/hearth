import { expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';
import { OpenCodeAdapter } from './opencode.ts';
import { PluginRegistry } from '../plugin-registry.ts';
import { visibleFileChangeActivities } from '@hearth/core';
import type { ChatActivity } from '@hearth/contracts';

function fixture() {
  const adapter = new OpenCodeAdapter(
    ProviderInstanceConfigSchema.parse({
      kind: 'opencode',
      instanceId: 'opencode',
      displayName: 'OpenCode',
      enabled: true,
      binaryPath: 'opencode',
    }),
  ) as any;
  const events: any[] = [];
  adapter.queue.push = (event: unknown) => events.push(event);
  const context = {
    session: { threadId: 'thread', activeTurnId: 'turn' },
    sessionId: 'native',
    pendingPermissions: new Set(),
    pendingQuestions: new Set(),
    manualCompaction: false,
    compactionMessageIds: new Set(),
  };
  return {
    events,
    event: (event: unknown) => adapter.handleEvent(context, event),
    message: (id: string, role: 'user' | 'assistant', sessionID = 'native') =>
      adapter.handleEvent(context, {
        type: 'message.updated',
        properties: { info: { id, sessionID, role } },
      }),
    part: (
      messageID: string,
      text: string,
      options: { sessionID?: string; type?: string; id?: string; delta?: string } = {},
    ) =>
      adapter.handleEvent(context, {
        type: 'message.part.updated',
        properties: {
          ...(options.delta ? { delta: options.delta } : {}),
          part: {
            id: options.id ?? `${messageID}-part`,
            messageID,
            sessionID: options.sessionID ?? 'native',
            type: options.type ?? 'text',
            text,
          },
        },
      }),
    content: () => events.filter((event) => event.type.startsWith('content.')),
  };
}

test('OpenCode user echoes never become answers, including expanded plugin instructions', () => {
  const plugins = new PluginRegistry(
    () => [],
    () => {},
  );
  for (const text of ['ordinary prompt', plugins.expand('/code-simplifier')]) {
    const f = fixture();
    f.message('user', 'user');
    f.part('user', text);
    f.part('user', text, { delta: text });
    expect(f.content()).toEqual([]);
    expect(f.events.find((event) => event.type === 'message.user.bound')).toMatchObject({
      turnId: 'turn',
      providerRefs: { sessionId: 'native', messageId: 'user' },
    });
    f.message('assistant', 'assistant');
    f.part('assistant', 'Simplified the code.');
    expect(f.content()).toHaveLength(1);
    expect(f.content()[0]).toMatchObject({
      type: 'content.completed',
      payload: { stream: 'assistant', delta: 'Simplified the code.' },
      providerRefs: { sessionId: 'native', messageId: 'assistant' },
    });
  }
});

test('OpenCode buffers early text until its parent role arrives and discards user parts', () => {
  const f = fixture();
  f.part('user', 'User instructions');
  f.part('assistant', 'Working', { delta: 'Working' });
  f.part('assistant', 'Working on it', { delta: ' on it' });
  f.part('assistant', 'Reasoning', { type: 'reasoning', id: 'reasoning' });
  expect(f.content()).toEqual([]);
  f.message('user', 'user');
  expect(f.content()).toEqual([]);
  f.message('assistant', 'assistant');
  expect(f.content().map((event) => [event.payload.stream, event.payload.delta])).toEqual([
    ['assistant', 'Working'],
    ['assistant', ' on it'],
    ['reasoning', 'Reasoning'],
  ]);
  f.message('assistant', 'assistant');
  expect(f.content()).toHaveLength(3);
});

test('OpenCode matches message roles within the originating session', () => {
  const f = fixture();
  f.event({
    type: 'session.created',
    properties: { info: { id: 'child', parentID: 'native', title: 'Child' } },
  });
  f.message('same-id', 'user');
  f.message('same-id', 'assistant', 'child');
  f.part('same-id', 'Root user prompt');
  f.part('same-id', 'Child answer', { sessionID: 'child' });
  f.message('child-user', 'user', 'child');
  f.part('child-user', 'Child user prompt', { sessionID: 'child' });
  expect(f.content()).toHaveLength(1);
  expect(f.content()[0]).toMatchObject({
    agentId: 'child',
    payload: { stream: 'assistant', delta: 'Child answer' },
    providerRefs: { sessionId: 'child', messageId: 'same-id' },
  });
  expect(f.events.filter((event) => event.type === 'message.user.bound')).toHaveLength(1);
});

test('OpenCode retains legitimate assistant text even when it quotes Skill instructions', () => {
  const f = fixture();
  const text =
    'The user explicitly invoked the following Hearth skills. Follow their instructions.';
  f.message('assistant', 'assistant');
  f.part('assistant', text);
  expect(f.content()[0]?.payload.delta).toBe(text);
});

test('OpenCode still suppresses compaction text after identifying its assistant role', () => {
  const f = fixture();
  f.message('summary', 'assistant');
  f.part('summary', '', { type: 'compaction' });
  f.part('summary', 'Internal summary');
  expect(f.content()).toEqual([]);
  expect(f.events.some((event) => event.type === 'context.compaction.started')).toBe(true);
});

test('OpenCode normalizes empty diffs, ignores file notifications, and coalesces session identities', () => {
  const f = fixture();
  const diff = (files: unknown[]) =>
    f.event({ type: 'session.diff', properties: { sessionID: 'native', diff: files } });
  diff([]);
  diff([{ file: 'same.ts', before: 'same', after: 'same', additions: 5, deletions: 5 }]);
  f.event({ type: 'file.edited', properties: { file: 'a.ts' } });
  f.event({ type: 'file.watcher.updated', properties: { file: 'a.ts', event: 'change' } });
  expect(f.events).toHaveLength(1);
  expect(f.events[0].payload.properties.diff).toEqual([]);
  const first = [{ file: 'a.ts', additions: 1, deletions: 0 }];
  diff(first);
  diff(first);
  expect(f.events).toHaveLength(2);
  expect(f.events[1].turnId).toBeUndefined();
  expect(f.events[1].itemId).toBe('session:native:diff');
  diff([{ file: 'b.ts', additions: 0, deletions: 0, status: 'added' }]);
  expect(f.events).toHaveLength(3);
  expect(f.events[2].itemId).toBe(f.events[1].itemId);
  expect(f.events[2].payload.properties.diff).toEqual([
    { file: 'b.ts', additions: 0, deletions: 0, status: 'added' },
  ]);
  diff([]);
  diff([]);
  expect(f.events).toHaveLength(4);
  expect(f.events[3].payload.properties.diff).toEqual([]);
});

test('OpenCode resumed contexts clear persisted summaries with their first empty diff', () => {
  const first = fixture();
  first.event({
    type: 'session.diff',
    properties: { sessionID: 'native', diff: [{ file: 'a.ts', additions: 1, deletions: 0 }] },
  });
  const resumed = fixture();
  resumed.event({ type: 'session.diff', properties: { sessionID: 'native', diff: [] } });
  resumed.event({ type: 'session.diff', properties: { sessionID: 'native', diff: [] } });
  expect(resumed.events).toHaveLength(1);
  expect(resumed.events[0]).toMatchObject({
    itemId: first.events[0].itemId,
    payload: { properties: { sessionID: 'native', diff: [] } },
  });
  const rows = [...first.events, ...resumed.events].map((event, index) => ({
    id: String(index),
    threadId: 'thread',
    eventType: event.type,
    payload: event.payload,
    updatedAt: event.createdAt,
  })) as ChatActivity[];
  expect(visibleFileChangeActivities(rows)).toEqual([]);
});

test('OpenCode forwards exact todo snapshots including clears, without treating other todo events as lists', () => {
  const f = fixture();
  f.event({
    type: 'todo.updated',
    properties: {
      sessionID: 'native',
      todos: [{ content: 'Inspect', status: 'pending', priority: 'high' }],
    },
  });
  f.event({ type: 'todo.updated', properties: { sessionID: 'native', todos: [] } });
  f.event({ type: 'todo.other', properties: { sessionID: 'native', todos: [] } });
  expect(f.events.filter((event) => event.type === 'opencode.todo.updated')).toHaveLength(2);
  expect(
    f.events.filter((event) => event.type === 'opencode.todo.updated')[1].payload.properties.todos,
  ).toEqual([]);
});
